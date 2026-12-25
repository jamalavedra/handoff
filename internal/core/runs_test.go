package core_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/joalavedra/handoff/internal/core"
)

func automation(t *testing.T, e *env, admin *core.Principal, agent, project string) string {
	t.Helper()
	id := e.create(t, admin, core.NewTask{Title: "Daily digest", Assignee: agent, Repeat: "daily", Due: "2999-01-01", Project: project})[0].ID
	waitTriage(t, e, admin, id)
	return id
}

func runNow(t *testing.T, e *env, p *core.Principal, id string) {
	t.Helper()
	if _, err := e.s.RunAutomation(e.ctx, p, core.TaskIDIn{ID: id}); err != nil {
		t.Fatal(err)
	}
}

// waitRuns polls until the automation has n runs, all ended.
func waitRuns(t *testing.T, e *env, p *core.Principal, id string, n int) []core.RunOut {
	t.Helper()
	var out core.RunsOut
	eventually(t, func() bool {
		var err error
		if out, err = e.s.ListAutomationRuns(e.ctx, p, core.ListRunsIn{ID: id}); err != nil {
			t.Fatal(err)
		}
		for _, r := range out.Runs {
			if r.EndedAt == "" {
				return false
			}
		}
		return len(out.Runs) >= n
	})
	if len(out.Runs) != n {
		t.Fatalf("%d runs, want %d: %+v", len(out.Runs), n, out.Runs)
	}
	return out.Runs
}

// nextOf waits for an occurrence to be finished and returns the open one after it.
func nextOf(t *testing.T, e *env, p *core.Principal, id string) (next string) {
	t.Helper()
	eventually(t, func() bool {
		d, err := e.s.GetTask(e.ctx, p, core.TaskIDIn{ID: id})
		if err != nil {
			t.Fatal(err)
		}
		return d.Task.Status == "done"
	})
	if err := e.s.DB.InOrg(e.ctx, p.Org.ID, func(tx pgx.Tx) error {
		return tx.QueryRow(e.ctx, `SELECT next_id FROM tasks WHERE id = $1`, id).Scan(&next)
	}); err != nil {
		t.Fatal(err)
	}
	return next
}

func TestRunHistory(t *testing.T) {
	model, _ := scriptedModel(t,
		calls(toolCall("c1", "create_tasks", map[string]any{"tasks": []map[string]any{{"title": "Chase the invoice"}, {"title": "Board pay"}}})),
		say("Two things came up."),
		say("Nothing new."),
	)
	e, admin, bot := assistantEnv(t, model, "runs")
	bob := member(t, e, admin, "Bob")
	if _, err := e.s.CreateProject(e.ctx, admin, core.CreateProjectIn{Name: "Board", Visibility: "private"}); err != nil {
		t.Fatal(err)
	}
	id := automation(t, e, admin, "Acme Bot", "")
	if runs := waitRuns(t, e, admin, id, 0); runs == nil {
		t.Fatal("no runs should be an empty list")
	}
	runNow(t, e, admin, id)
	r := waitRuns(t, e, admin, id, 1)[0]
	if r.Trigger != "run_now" || r.Status != "done" || r.StopReason != "done" || r.Agent.ID != bot.Member.ID || r.Task.ID != id || r.StartedAt == "" || r.Note != "" {
		t.Fatalf("run: %+v", r)
	}
	if len(r.Steps) != 1 || r.Steps[0].Tool != "create_tasks" || len(r.Touched) != 2 {
		t.Fatalf("steps %+v, touched %+v", r.Steps, r.Touched)
	}
	d, _ := e.s.GetTask(e.ctx, admin, core.TaskIDIn{ID: id})
	if last := d.Comments[len(d.Comments)-1]; last.ID != r.ReplyID || last.Body != "Two things came up." {
		t.Fatalf("reply %s, last comment %+v", r.ReplyID, last)
	}
	// Someone who can't see a task it made, now that it moved, isn't told of it.
	for _, ref := range r.Touched {
		if ref.Title == "Board pay" {
			if _, err := e.s.UpdateTask(e.ctx, admin, core.UpdateTaskIn{ID: ref.ID, Project: "Board"}); err != nil {
				t.Fatal(err)
			}
		}
	}
	if r := waitRuns(t, e, bob, id, 1)[0]; len(r.Touched) != 1 || r.Touched[0].Title != "Chase the invoice" {
		t.Fatalf("touched, as Bob: %+v", r.Touched)
	}

	// Run to the end, it's done, and the next occurrence belongs to the same history, as does the one after.
	next := nextOf(t, e, admin, id)
	closed, err := e.s.CloseTask(e.ctx, admin, core.CloseTaskIn{ID: next})
	if err != nil || closed.Next == nil {
		t.Fatalf("next: %+v %v", closed, err)
	}
	next = closed.Next.ID
	runNow(t, e, admin, next)
	for _, ask := range []string{id, next} {
		if runs := waitRuns(t, e, admin, ask, 2); runs[0].Task.ID != next || runs[1].Task.ID != id {
			t.Fatalf("history of %s: %+v", ask, runs)
		}
	}
	var series []string
	if err := e.s.DB.InOrg(e.ctx, admin.Org.ID, func(tx pgx.Tx) error {
		rows, err := tx.Query(e.ctx, `SELECT DISTINCT series_id FROM automation_runs`)
		if err == nil {
			series, err = pgx.CollectRows(rows, pgx.RowTo[string])
		}
		return err
	}); err != nil || len(series) != 1 || series[0] != id {
		t.Fatalf("series: %v %v", series, err)
	}

	// An occurrence moved out of someone's sight takes its run along; another workspace sees nothing.
	if _, err := e.s.UpdateTask(e.ctx, admin, core.UpdateTaskIn{ID: next, Project: "Board"}); err != nil {
		t.Fatal(err)
	}
	if runs := waitRuns(t, e, bob, id, 1); runs[0].Task.ID != id {
		t.Fatalf("Bob sees a private run: %+v", runs)
	}
	for _, p := range []*core.Principal{bob, e.org(t, "runsother")} {
		if _, err := e.s.ListAutomationRuns(e.ctx, p, core.ListRunsIn{ID: next}); !core.IsCode(err, core.ErrNotFound) {
			t.Fatalf("%s read the history: %v", p.Member.Name, err)
		}
	}
}

func TestRunStopReasons(t *testing.T) {
	loop := calls(toolCall("c", "list_projects", map[string]any{}))
	many := make([]map[string]any, 16)
	for i := range many {
		many[i] = toolCall("c"+string(rune('a'+i)), "search_tasks", map[string]any{"query": "zz" + string(rune('a'+i))})
	}
	for name, tc := range map[string]struct {
		script               []map[string]any
		status, reason, note string
		steps                int
	}{
		"steps":  {[]map[string]any{loop}, "stopped", "step_limit", "I stopped after 6 steps, the limit for one go. The last one: Listed 1 projects.", 6},
		"calls":  {[]map[string]any{calls(many...), say("Here's what I have.")}, "stopped", "call_limit", "I stopped after 16 tool calls, the limit for one go. The last one: Searched tasks “zzp” · 0 found.", 16},
		"asks":   {[]map[string]any{calls(toolCall("c", "ask_person", map[string]any{})), say("Which one?")}, "asked_person", "asked_person", "", 1},
		"breaks": {[]map[string]any{{"_status": http.StatusInternalServerError}}, "failed", "model_error", "I couldn't finish that. Try again in a moment.", 0},
	} {
		t.Run(name, func(t *testing.T) {
			model, _ := scriptedModel(t, tc.script...)
			e, admin, _ := assistantEnv(t, model, "stop"+name)
			id := automation(t, e, admin, "Acme Bot", "")
			runNow(t, e, admin, id)
			r := waitRuns(t, e, admin, id, 1)[0]
			if r.Status != tc.status || r.StopReason != tc.reason || r.Note != tc.note || len(r.Steps) != tc.steps {
				t.Fatalf("run: %+v", r)
			}
			// The chat says it too, before what it found.
			d, _ := e.s.GetTask(e.ctx, admin, core.TaskIDIn{ID: id})
			if last := d.Comments[len(d.Comments)-1]; !strings.HasPrefix(last.Body, tc.note) || last.ID != r.ReplyID {
				t.Fatalf("message: %q", last.Body)
			}
		})
	}
}

func TestRunThatCantStart(t *testing.T) {
	model, _ := scriptedModel(t, say("x"))
	e, admin, _ := assistantEnv(t, model, "runclaim")
	id := automation(t, e, admin, "Acme Bot", "")
	if _, err := e.s.ClaimTask(e.ctx, e.agent(t, admin, "Worker", nil), core.ClaimTaskIn{ID: id}); err != nil {
		t.Fatal(err)
	}
	runNow(t, e, admin, id)
	if r := waitRuns(t, e, admin, id, 1)[0]; r.Status != "failed" || r.StopReason != "claim_failed" || !strings.HasPrefix(r.Note, "It couldn't start: task "+id+" is claimed by Worker") {
		t.Fatalf("run: %+v", r)
	}
}

func TestScheduledAndWebhookRuns(t *testing.T) {
	model, _ := scriptedModel(t, say("Done."))
	e, admin, _ := assistantEnv(t, model, "runhook")
	today := time.Now().UTC().Format("2006-01-02")
	due := e.create(t, admin, core.NewTask{Title: "Digest", Assignee: "Acme Bot", Repeat: "daily", Due: today})[0].ID
	e.agent(t, admin, "Report bot", nil)
	status := http.StatusInternalServerError
	hook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(status) }))
	t.Cleanup(hook.Close)
	if _, err := e.s.SetWebhook(e.ctx, admin, core.SetWebhookIn{Agent: "Report bot", URL: hook.URL + "/secret-path"}); err != nil {
		t.Fatal(err)
	}
	report := automation(t, e, admin, "Report bot", "")
	once := e.create(t, admin, core.NewTask{Title: "One-off", Assignee: "Report bot", Due: today})[0].ID
	runNow(t, e, admin, report)
	e.s.DeliverWebhooks(e.ctx)
	if r := waitRuns(t, e, admin, due, 1)[0]; r.Trigger != "schedule" || r.Status != "done" {
		t.Fatalf("scheduled: %+v", r)
	}
	waitRuns(t, e, admin, once, 0) // comes due, but isn't an automation
	list := func() core.RunOut {
		t.Helper()
		out, err := e.s.ListAutomationRuns(e.ctx, admin, core.ListRunsIn{ID: report})
		if err != nil || len(out.Runs) != 1 {
			t.Fatalf("runs: %+v %v", out.Runs, err)
		}
		return out.Runs[0]
	}
	if r := list(); r.Trigger != "webhook" || r.Status != "running" || r.EndedAt != "" || r.Note != "Its webhook answered 500; trying again" {
		t.Fatalf("first try: %+v", r)
	}
	set := func(sql string) {
		t.Helper()
		if err := e.s.DB.InOrg(e.ctx, admin.Org.ID, func(tx pgx.Tx) error { _, err := tx.Exec(e.ctx, sql); return err }); err != nil {
			t.Fatal(err)
		}
	}
	// Given up on, for a reason that names the address: the history doesn't.
	set(`UPDATE webhook_deliveries SET failed_at = now(), last_error = 'unreachable: Post "https://hooks.example/secret-path": EOF'`)
	if r := list(); r.Status != "failed" || r.StopReason != "delivery_failed" || r.EndedAt == "" || r.Note != "Its webhook couldn't be reached" {
		t.Fatalf("failed: %+v", r)
	}
	status = http.StatusOK
	set(`UPDATE webhook_deliveries SET failed_at = NULL, next_attempt_at = now()`)
	e.s.DeliverWebhooks(e.ctx)
	if r := list(); r.Status != "done" || r.StopReason != "delivered" || r.EndedAt == "" || r.Note != "" {
		t.Fatalf("delivered: %+v", r)
	}
}
