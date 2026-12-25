package core

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// Run history: every time an agent runs an occurrence of an automation, why it started, what it did, and
// where and why it stopped. An agent Handoff runs records its own; another agent's run is the call to its
// webhook, recorded when that is queued (webhookTick).

// Why an agent's turn ended.
const (
	stopDone        = "done"
	stopAskedPerson = "asked_person"
	stopStepLimit   = "step_limit"
	stopCallLimit   = "call_limit"
	stopModelError  = "model_error"
	stopClaimFailed = "claim_failed"
)

var stopStatus = map[string]string{stopDone: "done", stopAskedPerson: "asked_person", stopStepLimit: "stopped", stopCallLimit: "stopped",
	stopModelError: "failed", stopClaimFailed: "failed"}

type RunOut struct {
	ID         string             `json:"id"`
	Task       AssistantTaskRef   `json:"task" jsonschema:"the occurrence it ran"`
	Agent      *MemberRef         `json:"agent"`
	Trigger    string             `json:"trigger" jsonschema:"schedule, run_now, assigned (someone handed it to the agent) or webhook (the agent's webhook was called)"`
	StartedAt  string             `json:"started_at"`
	EndedAt    string             `json:"ended_at,omitempty"`
	Status     string             `json:"status" jsonschema:"running, done, asked_person, stopped (at a limit) or failed"`
	StopReason string             `json:"stop_reason,omitempty" jsonschema:"done, asked_person, step_limit, call_limit, model_error, claim_failed, or for webhooks delivered or delivery_failed"`
	Note       string             `json:"note,omitempty" jsonschema:"where and why it stopped"`
	Steps      []ActivityStep     `json:"steps"`
	Touched    []AssistantTaskRef `json:"touched" jsonschema:"tasks it created or changed, that you can see"`
	ReplyID    string             `json:"reply_id,omitempty" jsonschema:"its message in the occurrence's chat"`
}

type ListRunsIn struct {
	ID    string `json:"id" jsonschema:"any task of the automation: every occurrence shares one history"`
	Limit int    `json:"limit,omitempty" jsonschema:"default 20, max 100"`
}

type RunsOut struct {
	Runs []RunOut `json:"runs" jsonschema:"newest first"`
}

// ListAutomationRuns is the history of an automation, limited to occurrences the caller can see.
func (s *Service) ListAutomationRuns(ctx context.Context, p *Principal, in ListRunsIn) (RunsOut, error) {
	out := RunsOut{Runs: []RunOut{}}
	err := s.run(ctx, p, func(c *call) error {
		r, err := c.getTask(in.ID, true, false)
		if err != nil {
			return err
		}
		rows, err := c.tx.Query(c.ctx, `SELECT r.id::text, t.id, t.title, r.agent_id::text, r.trigger, r.started_at,
				coalesce(r.ended_at, d.delivered_at, d.failed_at), r.status, r.stop_reason, r.note, r.steps, r.touched_task_ids, coalesce(r.reply_comment_id::text, ''),
				d.delivered_at IS NOT NULL, d.failed_at IS NOT NULL, coalesce(d.last_error, '')
			FROM automation_runs r JOIN tasks t ON t.org_id = r.org_id AND t.id = r.task_id
			LEFT JOIN webhook_deliveries d ON d.org_id = r.org_id AND d.notification_id = r.notification_id
			WHERE r.series_id = (SELECT coalesce(series_id, id) FROM tasks WHERE id = $1) AND t.project_id = ANY($2::uuid[])
			ORDER BY r.started_at DESC LIMIT $3`, r.ID, c.visible, clampLimit(in.Limit, 20, 100))
		if err != nil {
			return err
		}
		defer rows.Close()
		var touched [][]string
		for rows.Next() {
			var o RunOut
			var agent, lastError string
			var started time.Time
			var ended *time.Time
			var ids []string
			var delivered, undelivered bool
			if err := rows.Scan(&o.ID, &o.Task.ID, &o.Task.Title, &agent, &o.Trigger, &started, &ended, &o.Status, &o.StopReason, &o.Note,
				&o.Steps, &ids, &o.ReplyID, &delivered, &undelivered, &lastError); err != nil {
				return err
			}
			o.Agent, o.StartedAt, o.EndedAt, o.Touched = c.ref(agent), ts(&started), ts(ended), []AssistantTaskRef{}
			switch {
			case delivered:
				o.Status, o.StopReason = "done", "delivered"
			case undelivered:
				o.Status, o.StopReason, o.Note = "failed", "delivery_failed", deliveryNote(lastError)
			case lastError != "":
				o.Note = deliveryNote(lastError) + "; trying again"
			}
			out.Runs, touched = append(out.Runs, o), append(touched, ids)
		}
		if err := rows.Err(); err != nil {
			return err
		}
		return c.nameTouched(out.Runs, touched)
	})
	return out, err
}

// nameTouched fills in each run's touched tasks, leaving out the ones the caller can't see.
func (c *call) nameTouched(runs []RunOut, touched [][]string) error {
	rows, err := c.tx.Query(c.ctx, `SELECT id, title FROM tasks WHERE id = ANY($1) AND project_id = ANY($2::uuid[]) AND deleted_at IS NULL`, slices.Concat(touched...), c.visible)
	if err != nil {
		return err
	}
	refs, err := pgx.CollectRows(rows, pgx.RowToStructByPos[AssistantTaskRef])
	if err != nil {
		return err
	}
	for i, ids := range touched {
		for _, ref := range refs {
			if slices.Contains(ids, ref.ID) {
				runs[i].Touched = append(runs[i].Touched, ref)
			}
		}
	}
	return nil
}

// deliveryNote says why a webhook call failed without its address, which only the agent's owner may see.
func deliveryNote(lastError string) string {
	if strings.HasPrefix(lastError, "endpoint answered ") {
		return "Its webhook answered " + strings.TrimPrefix(lastError, "endpoint answered ")
	}
	return "Its webhook couldn't be reached"
}

// limitNote says that a turn stopped at a limit, and at what: "I stopped after 6 steps, the limit for one
// go. The last one: Web · venues."
func limitNote(reason string, steps []AssistantStep) string {
	n := "I stopped after " + fmt.Sprintf("%d steps", assistantMaxSteps)
	if reason == stopCallLimit {
		n = "I stopped after " + fmt.Sprintf("%d tool calls", assistantMaxCalls)
	}
	n += ", the limit for one go."
	for i := len(steps) - 1; i >= 0; i-- {
		if steps[i].Type != "thought" {
			return n + " The last one: " + strings.TrimRight(clip(oneLine(steps[i].Summary), 160), ".") + "."
		}
	}
	return n
}

// touchedTasks are the tasks a turn's writes created or changed, other than the one it ran.
func touchedTasks(steps []AssistantStep, own string) []string {
	out := []string{}
	for _, st := range steps {
		if st.Type != "write" || st.Error != "" {
			continue
		}
		for _, t := range st.Tasks {
			if t.ID != own && !slices.Contains(out, t.ID) {
				out = append(out, t.ID)
			}
		}
	}
	return out
}

// startRun records that a take-on of an automation started. A retry of the same request is the same run.
func (s *Service) startRun(ctx context.Context, j replyJob, task, agent, trigger string) {
	s.saveRun(ctx, j, `INSERT INTO automation_runs (org_id, id, series_id, task_id, agent_id, trigger)
		SELECT org_id, $1, coalesce(series_id, id), id, $3, coalesce(nullif($4, ''), 'assigned') FROM tasks WHERE id = $2
		ON CONFLICT (org_id, id) DO NOTHING`, j.id, task, agent, trigger)
}

// endRun records how it ended. Only the first ending counts, and a request that recorded no run has none.
func (s *Service) endRun(ctx context.Context, j replyJob, task, reason, note string, steps []AssistantStep, reply string) {
	b, _ := json.Marshal(activity(steps))
	s.saveRun(ctx, j, `UPDATE automation_runs SET ended_at = now(), status = $2, stop_reason = $3, note = $4, steps = $5, touched_task_ids = $6,
		reply_comment_id = nullif($7, '')::uuid WHERE id = $1 AND ended_at IS NULL`, j.id, stopStatus[reason], reason, note, b, touchedTasks(steps, task), reply)
}

// pauseOrphan stops an automation whose maker has left: an agent works for a person, and nobody else asked
// for this. Its history says why.
func (s *Service) pauseOrphan(ctx context.Context, j replyJob, task, agent, trigger string) {
	var paused bool
	err := s.DB.InOrg(ctx, j.org, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE tasks SET paused = true, updated_at = now() WHERE id = $1 AND repeat <> ''`, task)
		paused = err == nil && tag.RowsAffected() > 0
		return err
	})
	if err != nil {
		slog.Error("automation run: pause", "task", task, "err", err)
	}
	if paused {
		s.startRun(ctx, j, task, agent, trigger)
		s.endRun(ctx, j, task, stopClaimFailed, "Paused: the person who set this up has left. Make a new automation to go on.", nil, "")
	}
}

func (s *Service) saveRun(ctx context.Context, j replyJob, sql string, args ...any) {
	ctx = context.WithoutCancel(ctx)
	if err := s.DB.InOrg(ctx, j.org, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, sql, args...)
		return err
	}); err != nil {
		slog.Error("automation run", "request", j.id, "err", err)
	}
}
