package core

import (
	"context"
	"errors"
	"net/mail"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// Guests are people from outside the workspace who were given single tasks. They are closed out by
// default, twice: run refuses them, so a Service method is open to a guest only if it calls runShared;
// and the tool registry refuses them, so a tool is open only if it says Guest. What is open reaches
// tasks through getTask, which for a guest finds only the shared ones, and answers through guestView,
// which copies the few fields a guest may have.

const roleGuest = "guest"

// ErrGuest is what a guest gets for anything but the tasks shared with them.
var ErrGuest = errf(ErrForbidden, "guests can only open the tasks shared with them")

// IsGuest reports whether the caller is a guest, or anything acting for one.
func (p *Principal) IsGuest() bool {
	return p != nil && (p.Member != nil && p.Member.Role == roleGuest || p.Owner != nil && p.Owner.Role == roleGuest)
}

// sharedTasks is what a guest can open now: not trashed, and not in an archived project.
func (c *call) sharedTasks() ([]string, error) {
	rows, err := c.tx.Query(c.ctx, `SELECT s.task_id FROM task_shares s JOIN tasks t ON t.org_id = s.org_id AND t.id = s.task_id
		JOIN projects p ON p.org_id = t.org_id AND p.id = t.project_id
		WHERE s.member_id = $1 AND s.revoked_at IS NULL AND t.deleted_at IS NULL AND p.archived_at IS NULL`, c.p.Member.ID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// guestTask is a task as a guest sees it: its text and steps, nothing about the workspace around it.
func guestTask(t TaskOut) TaskOut {
	return TaskOut{ID: t.ID, Title: t.Title, Body: t.Body, Status: t.Status, Priority: 2, Due: t.Due, Labels: []string{},
		CreatedAt: t.CreatedAt, UpdatedAt: t.UpdatedAt, ClosedAt: t.ClosedAt, BlockedBy: []string{}, Blocks: []string{},
		Todos: t.Todos, TodoProgress: t.TodoProgress, URL: t.URL}
}

// guestBlocks are the kinds that show public facts. The rest, like an action in someone's own app,
// stay with the workspace.
var guestBlocks = []string{imagesPlugin.kind, mapPlugin.kind, routePlugin.kind, reminderPlugin.kind}

// guestView is get_task's answer for a guest: the task and its chat, without history, without who
// else read it, and without what an agent looked up elsewhere to write a message.
func guestView(d TaskDetailOut) TaskDetailOut {
	out := TaskDetailOut{Task: guestTask(d.Task), Comments: []CommentOut{}, Events: []EventOut{}, Here: d.Here}
	for _, co := range d.Comments {
		g := CommentOut{ID: co.ID, Author: co.Author, Body: co.Body, CreatedAt: co.CreatedAt, EditedAt: co.EditedAt, Reactions: co.Reactions, ReplyTo: co.ReplyTo, Passage: co.Passage}
		for _, b := range co.Blocks {
			if slices.Contains(guestBlocks, b.Type) {
				g.Blocks = append(g.Blocks, b)
			}
		}
		out.Comments = append(out.Comments, g)
	}
	return out
}

// SharedTasks lists the tasks shared with the calling guest, last changed first.
func (s *Service) SharedTasks(ctx context.Context, p *Principal, _ struct{}) (TasksOut, error) {
	out := TasksOut{Tasks: []TaskOut{}}
	err := s.runShared(ctx, p, func(c *call) error {
		rs, err := c.queryTasks("t.id = ANY($1) ORDER BY t.updated_at DESC", c.shared)
		for _, r := range rs {
			out.Tasks = append(out.Tasks, guestTask(c.out(r, false)))
		}
		return err
	})
	return out, err
}

// SharedTaskIDs is what a guest's live updates are limited to.
func (s *Service) SharedTaskIDs(ctx context.Context, p *Principal) (map[string]bool, error) {
	out := map[string]bool{}
	err := s.runShared(ctx, p, func(c *call) error {
		for _, id := range c.shared {
			out[id] = true
		}
		return nil
	})
	return out, err
}

type GuestOut struct {
	Member    *MemberRef `json:"member"`
	Email     string     `json:"email"`
	Status    string     `json:"status" jsonschema:"invited until they first sign in, then active"`
	TaskID    string     `json:"task_id"`
	TaskTitle string     `json:"task_title"`
	SharedBy  *MemberRef `json:"shared_by"`
	SharedAt  string     `json:"shared_at"`
}

type GuestsOut struct {
	Guests []GuestOut `json:"guests"`
}

type ShareTaskIn struct {
	Task  string `json:"task" jsonschema:"task id"`
	Email string `json:"email"`
}

// ShareTask lets someone outside the workspace open one task, once they sign in with this email.
// Anyone who can see the task may share it.
func (s *Service) ShareTask(ctx context.Context, p *Principal, in ShareTaskIn) (GuestsOut, error) {
	var out GuestsOut
	err := s.run(ctx, p, func(c *call) error {
		if p.Member.IsAgent() {
			return errf(ErrForbidden, "only people can share a task")
		}
		r, err := c.getTask(in.Task, false, true)
		if err != nil {
			return err
		}
		email := strings.ToLower(strings.TrimSpace(in.Email))
		if a, err := mail.ParseAddress(email); err != nil || a.Address != email || len(email) > 254 {
			return errf(ErrInvalid, "enter one email address")
		}
		name, domain, _ := strings.Cut(email, "@")
		var m *Member
		for _, x := range c.members {
			if !x.IsAgent() && strings.EqualFold(x.Email, email) {
				m = x
			}
		}
		joining, err := domainJoining(c.ctx, c.tx, email)
		if err != nil {
			return err
		}
		switch {
		case m == nil && joining == "open":
			return errf(ErrInvalid, "anyone at %s can join the workspace; send them the task's link instead", domain)
		case m != nil && m.Status == "revoked" && m.Role != roleGuest && !p.IsAdmin():
			return errf(ErrForbidden, "%s was removed from the workspace; ask an admin to share this with them", email)
		}
		fresh := m == nil || m.Status == "revoked"
		// The condition keeps someone who is, or just became, a full member from being turned into a guest.
		m, err = scanMember(c.tx.QueryRow(c.ctx, `INSERT INTO members (org_id, kind, name, email, role, status)
			VALUES ($1, 'human', $2, $3, 'guest', 'invited')
			ON CONFLICT (org_id, lower(email)) WHERE kind = 'human' DO UPDATE SET role = 'guest',
				status = CASE WHEN members.status = 'revoked' THEN 'invited' ELSE members.status END
				WHERE members.status = 'revoked' OR members.role = 'guest'
			RETURNING `+memberCols, p.Org.ID, name, email))
		if errors.Is(err, pgx.ErrNoRows) {
			return errf(ErrConflict, "%s is already in this workspace; give them access to the project instead", email)
		}
		if err != nil {
			return err
		}
		c.members[m.ID] = m
		if fresh {
			// Coming back doesn't bring back what they could open before.
			if _, err := c.tx.Exec(c.ctx, `UPDATE task_shares SET revoked_at = now() WHERE member_id = $1 AND revoked_at IS NULL`, m.ID); err != nil {
				return err
			}
		}
		tag, err := c.tx.Exec(c.ctx, `INSERT INTO task_shares (org_id, task_id, member_id, invited_by) VALUES ($1, $2, $3, $4)
			ON CONFLICT (org_id, task_id, member_id) DO UPDATE SET revoked_at = NULL, invited_by = EXCLUDED.invited_by, created_at = now()
				WHERE task_shares.revoked_at IS NOT NULL`, p.Org.ID, r.ID, m.ID, p.Member.ID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() > 0 {
			if err := c.event(r.ID, "shared", map[string]any{"guest": m.Name}); err != nil {
				return err
			}
		}
		out.Guests, err = c.guests("s.task_id = $1", r.ID)
		return err
	})
	return out, err
}

type UnshareTaskIn struct {
	Task   string `json:"task" jsonschema:"task id"`
	Member string `json:"member" jsonschema:"the guest's member id"`
}

// UnshareTask takes a task back from a guest. One left with no task is signed out and can't sign in.
func (s *Service) UnshareTask(ctx context.Context, p *Principal, in UnshareTaskIn) (GuestsOut, error) {
	var out GuestsOut
	err := s.run(ctx, p, func(c *call) error {
		if p.Member.IsAgent() {
			return errf(ErrForbidden, "only people can change who a task is shared with")
		}
		r, err := c.getTask(in.Task, true, true)
		if err != nil {
			return err
		}
		// Changes to one guest's shares take turns, so the last one out really is the last.
		if _, err := c.tx.Exec(c.ctx, `SELECT 1 FROM members WHERE id::text = $1 FOR UPDATE`, in.Member); err != nil {
			return err
		}
		tag, err := c.tx.Exec(c.ctx, `UPDATE task_shares SET revoked_at = now() WHERE task_id = $1 AND member_id::text = $2 AND revoked_at IS NULL`, r.ID, in.Member)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return errf(ErrNotFound, "this task isn't shared with them")
		}
		for _, q := range []string{
			`UPDATE members m SET status = 'revoked' WHERE m.id::text = $1 AND m.role = 'guest' AND $2 <> ''
				AND NOT EXISTS (SELECT 1 FROM task_shares s WHERE s.org_id = m.org_id AND s.member_id = m.id AND s.revoked_at IS NULL)`,
			`DELETE FROM sessions s USING members m WHERE m.id = s.member_id AND m.id::text = $1 AND m.status = 'revoked' AND $2 <> ''`,
			`DELETE FROM devices d USING members m WHERE m.id = d.member_id AND m.id::text = $1 AND m.status = 'revoked' AND $2 <> ''`,
			`DELETE FROM presence WHERE member_id::text = $1 AND task_id = $2`,
		} {
			if _, err := c.tx.Exec(c.ctx, q, in.Member, r.ID); err != nil {
				return err
			}
		}
		if err := c.event(r.ID, "unshared", map[string]any{"guest": c.ref(in.Member).Name}); err != nil {
			return err
		}
		out.Guests, err = c.guests("s.task_id = $1", r.ID)
		return err
	})
	return out, err
}

type ListGuestsIn struct {
	Task string `json:"task,omitempty" jsonschema:"only this task's guests; admins may leave it out for everyone's"`
}

func (s *Service) ListGuests(ctx context.Context, p *Principal, in ListGuestsIn) (GuestsOut, error) {
	var out GuestsOut
	err := s.run(ctx, p, func(c *call) error {
		if strings.TrimSpace(in.Task) == "" {
			if !p.IsAdmin() {
				return errf(ErrForbidden, "only admins can list every guest")
			}
			var err error
			out.Guests, err = c.guests("t.project_id = ANY($1::uuid[])", c.visible)
			return err
		}
		r, err := c.getTask(in.Task, true, false)
		if err != nil {
			return err
		}
		out.Guests, err = c.guests("s.task_id = $1", r.ID)
		return err
	})
	return out, err
}

func (c *call) guests(where string, args ...any) ([]GuestOut, error) {
	rows, err := c.tx.Query(c.ctx, `SELECT m.id::text, m.email, m.status, t.id, t.title, s.invited_by::text, s.created_at
		FROM task_shares s JOIN members m ON m.org_id = s.org_id AND m.id = s.member_id JOIN tasks t ON t.org_id = s.org_id AND t.id = s.task_id
		WHERE s.revoked_at IS NULL AND m.role = 'guest' AND m.status <> 'revoked' AND `+where+` ORDER BY lower(m.email), s.created_at`, args...)
	if err != nil {
		return nil, err
	}
	out := []GuestOut{}
	var g GuestOut
	var id, by string
	var at time.Time
	_, err = pgx.ForEachRow(rows, []any{&id, &g.Email, &g.Status, &g.TaskID, &g.TaskTitle, &by, &at}, func() error {
		g.Member, g.SharedBy, g.SharedAt = c.ref(id), c.ref(by), ts(&at)
		out = append(out, g)
		return nil
	})
	return out, err
}
