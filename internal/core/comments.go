package core

import (
	"context"
	"errors"
	"regexp"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
)

// messageDeleted stands in for a deleted message where a reply still points at it.
const messageDeleted = "Message deleted"

// changedComment joins an event to the message it announced, once that was edited or deleted: events
// are never rewritten, so the excerpt they carry is replaced when they're read. The two were written
// in one transaction, so they share their timestamp.
const changedComment = `LEFT JOIN LATERAL (SELECT cm.id, CASE WHEN cm.deleted_at IS NULL THEN cm.body END AS body FROM comments cm
		WHERE e.kind = 'commented' AND cm.org_id = e.org_id AND cm.task_id = e.task_id AND cm.author_id = e.actor_id
			AND cm.created_at = e.created_at AND (cm.edited_at IS NOT NULL OR cm.deleted_at IS NOT NULL) LIMIT 1) cm ON true`

type commentRow struct{ id, taskID, author, body string }

// getComment locks a message in a live task the caller can see.
func (c *call) getComment(id string) (*commentRow, error) {
	id = strings.TrimSpace(id)
	var r commentRow
	err := c.tx.QueryRow(c.ctx, `SELECT id::text, task_id, author_id::text, body FROM comments
		WHERE id::text = $1 AND deleted_at IS NULL FOR UPDATE`, id).Scan(&r.id, &r.taskID, &r.author, &r.body)
	if err == nil {
		_, err = c.getTask(r.taskID, false, false)
	}
	if errors.Is(err, pgx.ErrNoRows) || IsCode(err, ErrNotFound) {
		return nil, errf(ErrNotFound, "no comment %q", id)
	}
	return &r, err
}

type EditCommentIn struct {
	Comment string `json:"comment" jsonschema:"comment id"`
	Body    string `json:"body" jsonschema:"the whole new text"`
}

// EditComment replaces the text of the caller's own message.
func (s *Service) EditComment(ctx context.Context, p *Principal, in EditCommentIn) (TaskDetailOut, error) {
	var taskID string
	err := s.run(ctx, p, func(c *call) error {
		if err := p.require(ActUpdate); err != nil {
			return err
		}
		r, err := c.getComment(in.Comment)
		if err != nil {
			return err
		}
		taskID = r.taskID
		if r.author != p.Member.ID {
			return errf(ErrForbidden, "you can only edit your own messages")
		}
		body, err := cleanComment(in.Body)
		if err != nil || body == r.body {
			return err
		}
		if _, err := c.tx.Exec(c.ctx, `UPDATE comments SET body = $2, edited_at = now() WHERE id = $1::uuid`, r.id, body); err != nil {
			return err
		}
		if err := c.requote(r.id, body); err != nil {
			return err
		}
		if err := c.renotify(r, body); err != nil {
			return err
		}
		if err := c.unlearn(r); err != nil {
			return err
		}
		return c.event(r.taskID, "comment_edited", map[string]any{"comment_id": r.id})
	})
	if err != nil {
		return TaskDetailOut{}, err
	}
	return s.GetTask(ctx, p, TaskIDIn{ID: taskID})
}

// requote drops the quotes of replies to a message that no longer says what they quote: those replies
// show the start of the message instead.
func (c *call) requote(id, body string) error {
	rows, err := c.tx.Query(c.ctx, `SELECT id::text, quote FROM comments WHERE reply_to = $1::uuid AND quote IS NOT NULL`, id)
	if err != nil {
		return err
	}
	type reply struct{ id, quote string }
	replies, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (reply, error) {
		var x reply
		return x, r.Scan(&x.id, &x.quote)
	})
	if err != nil {
		return err
	}
	text := unmarked(body)
	var gone []string
	for _, r := range replies {
		if !strings.Contains(text, unmarked(strings.TrimSuffix(r.quote, "…"))) {
			gone = append(gone, r.id)
		}
	}
	_, err = c.tx.Exec(c.ctx, `UPDATE comments SET quote = NULL WHERE id = ANY($1::uuid[])`, gone)
	return err
}

var (
	mdLink  = regexp.MustCompile(`!?\[([^\]]*)\]\([^)]*\)`)
	mdMarks = regexp.MustCompile("[#*_`>~]")
)

// unmarked is a message without its markdown marks, on one line (as the web app's snippet): quotes are
// taken from the message as it reads, not as it was typed.
func unmarked(s string) string {
	return oneLine(mdMarks.ReplaceAllString(mdLink.ReplaceAllString(s, "$1"), ""))
}

// renotify updates the previews of an edited message and notifies the people the edit newly mentions.
func (c *call) renotify(r *commentRow, body string) error {
	if _, err := c.tx.Exec(c.ctx, `UPDATE notifications SET excerpt = CASE kind WHEN 'agent_done' THEN $2 ELSE $3 END
		WHERE comment_id = $1::uuid`, r.id, excerpt(firstLine(body)), excerpt(body)); err != nil {
		return err
	}
	rows, err := c.tx.Query(c.ctx, `SELECT member_id::text FROM notifications WHERE comment_id = $1::uuid AND kind <> 'followed'`, r.id)
	if err != nil {
		return err
	}
	told, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	hosted, err := c.hosted()
	if err != nil {
		return err
	}
	bridged, err := c.bridged()
	if err != nil {
		return err
	}
	before := c.mentioned(r.body)
	for _, m := range c.mentioned(body) {
		if slices.Contains(before, m) || slices.Contains(told, m.ID) {
			continue
		}
		if err := c.notifyComment(m, "mention", r.taskID, r.id, body); err != nil {
			return err
		}
		if bridged[m.ID] {
			if _, err := c.askBridge(m, bridgeAsk{task: r.taskID, kind: "message", comment: &r.id, explicit: true}); err != nil {
				return err
			}
		}
		// An agent Handoff runs answers people who mention it, as it does for a new message.
		if hosted[m.ID] && !c.p.Member.IsAgent() {
			if err := c.requestAgent(agentRequest{kind: "reply", task: r.taskID, agent: m.ID, author: c.p.Member, comment: &r.id}); err != nil {
				return err
			}
		}
	}
	return nil
}

type CommentIDIn struct {
	Comment string `json:"comment" jsonschema:"comment id"`
}

// DeleteComment hides a message for good: its author can, and so can an admin.
func (s *Service) DeleteComment(ctx context.Context, p *Principal, in CommentIDIn) (TaskDetailOut, error) {
	var taskID string
	err := s.run(ctx, p, func(c *call) error {
		if err := p.require(ActUpdate); err != nil {
			return err
		}
		r, err := c.getComment(in.Comment)
		if err != nil {
			return err
		}
		taskID = r.taskID
		if r.author != p.Member.ID && !p.IsAdmin() {
			return errf(ErrForbidden, "only its author or an admin can delete a message")
		}
		for _, q := range []string{
			`UPDATE comments SET deleted_at = now() WHERE id = $1::uuid`,
			`DELETE FROM notifications WHERE comment_id = $1::uuid`,
			// Nobody waits for an answer to it any more.
			`UPDATE chat_replies SET state = 'done', claim_until = NULL WHERE comment_id = $1::uuid AND state = 'pending'`,
		} {
			if _, err := c.tx.Exec(c.ctx, q, r.id); err != nil {
				return err
			}
		}
		if err := c.unlearn(r); err != nil {
			return err
		}
		return c.event(r.taskID, "comment_deleted", map[string]any{"comment_id": r.id})
	})
	if err != nil {
		return TaskDetailOut{}, err
	}
	return s.GetTask(ctx, p, TaskIDIn{ID: taskID})
}

func cleanComment(s string) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" || len(s) > 20000 {
		return "", errf(ErrInvalid, "comment must be 1-20000 characters")
	}
	return s, nil
}
