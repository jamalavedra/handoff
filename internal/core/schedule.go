package core

import (
	"context"
	"errors"
	"log/slog"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// When automations start: on their due date at run_at, in the timezone of the person they were made by or for.

// taskZone is the timezone a task (t) is scheduled in.
const taskZone = `coalesce((SELECT nullif(m.timezone, '') FROM members m WHERE m.org_id = t.org_id AND m.id = coalesce(t.on_behalf_of, t.created_by)), 'UTC')`

// startsNow matches tasks whose due date and time have come, unless they're paused.
const startsNow = `NOT t.paused AND t.due_at IS NOT NULL
	AND ((t.due_at AT TIME ZONE 'UTC')::date + coalesce(nullif(t.run_at, ''), '00:00')::time) AT TIME ZONE ` + taskZone + ` <= now()`

// notYetRun leaves out an occurrence that is running, that ran this period (it stays open when it needs
// someone), or that failed just now or three times today. trigger ” is a run from before the history.
const notYetRun = `NOT EXISTS (SELECT 1 FROM chat_replies r WHERE r.org_id = t.org_id AND r.task_id = t.id AND r.kind = 'take_on'
		AND (r.state = 'pending' OR r.trigger = ''))
	AND NOT EXISTS (SELECT 1 FROM automation_runs r WHERE r.org_id = t.org_id AND r.task_id = t.id AND r.trigger IN ('schedule', 'run_now')
		AND CASE WHEN r.status = 'failed' THEN r.ended_at > now() - interval '15 minutes'
			ELSE r.started_at > now() - CASE t.repeat WHEN 'weekly' THEN interval '6 days' WHEN 'biweekly' THEN interval '13 days'
				WHEN 'monthly' THEN interval '27 days' WHEN 'yearly' THEN interval '364 days' ELSE interval '20 hours' END END)
	AND (SELECT count(*) FROM automation_runs r WHERE r.org_id = t.org_id AND r.task_id = t.id AND r.status = 'failed'
		AND r.started_at > now() - interval '20 hours') < 3`

var clockTime = regexp.MustCompile(`^([01]\d|2[0-3]):[0-5]\d$`)

func parseRunAt(s string) (string, error) {
	s = strings.TrimSpace(s)
	if s != "" && !clockTime.MatchString(s) {
		return "", errf(ErrInvalid, "run_at must be a time like 08:00, or empty")
	}
	return s, nil
}

// now is the time where the member is.
func (m *Member) now() time.Time {
	if loc, err := time.LoadLocation(m.Timezone); err == nil {
		return time.Now().In(loc)
	}
	return time.Now().UTC()
}

type SetTimezoneIn struct {
	Timezone string `json:"timezone" jsonschema:"IANA name, e.g. Europe/Madrid"`
}

// SetTimezone sets the caller's own timezone.
func (s *Service) SetTimezone(ctx context.Context, p *Principal, in SetTimezoneIn) (SetTimezoneIn, error) {
	err := s.run(ctx, p, func(c *call) error {
		if p.Member.IsAgent() {
			return errf(ErrForbidden, "only people have a timezone")
		}
		// Postgres does the scheduling, so it has to know the zone.
		err := c.tx.QueryRow(c.ctx, `SELECT name FROM pg_timezone_names WHERE lower(name) = lower($1)`, strings.TrimSpace(in.Timezone)).Scan(&in.Timezone)
		if errors.Is(err, pgx.ErrNoRows) {
			return errf(ErrInvalid, "%q is not a timezone; use a name like Europe/Madrid", in.Timezone)
		}
		if err != nil {
			return err
		}
		_, err = c.tx.Exec(c.ctx, `UPDATE members SET timezone = $2 WHERE id = $1`, p.Member.ID, in.Timezone)
		return err
	})
	return in, err
}

// closeRun finishes an occurrence its agent ran to the end, which schedules the next one: nobody is there
// to tick it off every morning. One with open todos isn't finished, so it stays.
func (s *Service) closeRun(ctx context.Context, agent *Principal, task string) bool {
	if !agent.Can(ActClose) {
		return false
	}
	var closed bool
	err := s.run(context.WithoutCancel(ctx), agent, func(c *call) error {
		r, err := c.getTask(task, false, true)
		if err != nil {
			return err
		}
		if r.Repeat == "" || r.AssigneeID != agent.Member.ID || r.TodosDone < r.TodosTotal || r.Status == "done" || r.Status == "cancelled" {
			return nil
		}
		var today string
		if err := c.tx.QueryRow(c.ctx, `SELECT to_char(now() AT TIME ZONE `+taskZone+`, 'YYYY-MM-DD') FROM tasks t WHERE t.id = $1`, task).Scan(&today); err != nil {
			return err
		}
		closed = true
		return c.closeTask(CloseTaskIn{ID: task, Reason: "Ran", Today: today}, &CloseTaskOut{})
	})
	if err != nil {
		slog.Warn("automation: close", "task", task, "err", err)
		return false
	}
	return closed
}
