package core

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
)

// When someone leaves. An automation runs for the person who made it, and an agent acts for its owner,
// so both stop when that person is removed, unless they're handed to someone else in the same step. An
// automation left behind can still be taken over later, by anyone who can see it.

// HandedOut is what someone who left handed over.
type HandedOut struct {
	To          *MemberRef `json:"to"`
	Agents      int        `json:"agents"`
	Automations int        `json:"automations"`
	Hidden      int        `json:"hidden" jsonschema:"automations left behind, in projects the new person can't see"`
}

// handOver gives a leaving person's agents and automations to another.
func (c *call) handOver(from *Member, id string) (*HandedOut, error) {
	to := c.members[id]
	if to == nil || to.IsAgent() || to.Status != "active" || to.Role == roleGuest || to.ID == from.ID {
		return nil, errf(ErrInvalid, "hand_to must be another person who is in the workspace")
	}
	out := &HandedOut{To: to.ref()}
	for _, a := range c.members {
		if a.OwnerID != from.ID || a.Status == "revoked" {
			continue
		}
		for _, q := range []string{
			`UPDATE members SET owner_id = $2 WHERE id = $1`,
			// Whoever left may still have these; the new owner makes new ones.
			`UPDATE api_keys SET revoked_at = now() WHERE member_id = $1 AND revoked_at IS NULL AND $2 <> ''`,
			`UPDATE oauth_tokens SET revoked_at = now() WHERE member_id = $1 AND revoked_at IS NULL AND $2 <> ''`,
			// It may be their server that hears of the new owner's tasks.
			`DELETE FROM agent_webhooks WHERE agent_id = $1 AND $2 <> ''`,
		} {
			if _, err := c.tx.Exec(c.ctx, q, a.ID, to.ID); err != nil {
				return nil, err
			}
		}
		if err := c.dropRuns(a.ID); err != nil {
			return nil, err
		}
		a.OwnerID = to.ID // so they aren't revoked with the rest
		out.Agents++
		if err := c.event("", "agent_handed_over", map[string]any{"agent_id": a.ID, "name": a.Name, "to": to.Name}); err != nil {
			return nil, err
		}
	}
	const theirs = ` FROM tasks WHERE repeat <> '' AND deleted_at IS NULL AND status NOT IN ('done', 'cancelled') AND (created_by = $1 OR on_behalf_of = $1)`
	rows, err := c.tx.Query(c.ctx, `SELECT id, project_id::text`+theirs+` ORDER BY id FOR UPDATE`, from.ID)
	if err != nil {
		return nil, err
	}
	var task, project string
	var tasks []string
	if _, err := pgx.ForEachRow(rows, []any{&task, &project}, func() error {
		if seesProject(c.projects[project], to, to) {
			tasks = append(tasks, task)
		} else {
			out.Hidden++
		}
		return nil
	}); err != nil {
		return nil, err
	}
	for _, t := range tasks {
		if _, err := c.tx.Exec(c.ctx, `UPDATE tasks SET created_by = $2, on_behalf_of = NULL, updated_at = now() WHERE id = $1`, t, to.ID); err != nil {
			return nil, err
		}
		if err := c.event(t, "automation_handed_over", map[string]any{"from": from.Name, "to": to.Name}); err != nil {
			return nil, err
		}
	}
	out.Automations = len(tasks)
	return out, nil
}

// orphaned: an open automation an agent runs, whose maker (or, for an agent, its owner) has left.
func (c *call) orphaned(r *taskRow) bool {
	if a := c.members[r.AssigneeID]; r.Repeat == "" || r.DeletedAt != nil || r.Status == "done" || r.Status == "cancelled" || a == nil || !a.IsAgent() {
		return false
	}
	maker := c.members[r.CreatedBy]
	if maker != nil && maker.IsAgent() && maker.Status == "active" {
		maker = c.members[maker.OwnerID]
	}
	return maker == nil || maker.Status != "active"
}

// TakeOverAutomation makes an automation whose maker left the caller's own, and turns it on again. It
// runs for them from then on: with what they can see, in their timezone.
func (s *Service) TakeOverAutomation(ctx context.Context, p *Principal, in TaskIDIn) (TaskResult, error) {
	var out TaskResult
	err := s.run(ctx, p, func(c *call) error {
		if p.Member.IsAgent() {
			return errf(ErrForbidden, "only people can take over an automation")
		}
		r, err := c.getTask(in.ID, false, true)
		if err != nil {
			return err
		}
		if !c.orphaned(r) {
			return errf(ErrConflict, "this automation still runs for the person who set it up")
		}
		agent := r.AssigneeID
		if c.members[agent].Status != "active" {
			// Its agent went with them: the workspace's own agent does the work instead.
			err := c.tx.QueryRow(c.ctx, `SELECT agent_id::text FROM triage_settings`).Scan(&agent)
			if errors.Is(err, pgx.ErrNoRows) {
				return errf(ErrInvalid, "%s is gone too; assign this to another agent first", c.ref(r.AssigneeID).Name)
			}
			if err != nil {
				return err
			}
		}
		if _, err := c.tx.Exec(c.ctx, `UPDATE tasks SET created_by = $2, on_behalf_of = NULL, assignee_id = $3, paused = false, updated_at = now() WHERE id = $1`,
			r.ID, p.Member.ID, agent); err != nil {
			return err
		}
		if err := c.event(r.ID, "automation_taken_over", map[string]any{"from": c.ref(r.CreatedBy).Name}); err != nil {
			return err
		}
		if r, err = c.getTask(r.ID, false, false); err != nil {
			return err
		}
		out.Task = c.out(r, true)
		return nil
	})
	return out, err
}
