package core_test

import (
	"context"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/joalavedra/handoff/internal/config"
	"github.com/joalavedra/handoff/internal/core"
	"github.com/joalavedra/handoff/internal/testutil"
)

// quietEnv has an agent set up but no workers, so take-ons stay queued for the test to count.
func quietEnv(t *testing.T, slug string, examples bool) (*env, *core.Principal) {
	t.Helper()
	base, _ := url.Parse("http://handoff.test")
	e := &env{s: core.New(testutil.DB(t), &config.Config{BaseURL: base, Secret: []byte("s")}), ctx: context.Background()}
	org, m, err := e.s.CreateOrg(e.ctx, core.NewOrg{Slug: slug, AdminEmail: "a@" + slug + ".test", AdminName: "Ada", Examples: examples})
	if err != nil {
		t.Fatal(err)
	}
	return e, again(t, e, &core.Principal{Org: org, Member: m})
}

// again loads the caller afresh, as the next request does.
func again(t *testing.T, e *env, p *core.Principal) *core.Principal {
	t.Helper()
	p, err := e.s.Principal(e.ctx, p.Org, p.Member.ID, "web")
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func enable(t *testing.T, e *env, admin *core.Principal, agent string) core.TriageOut {
	t.Helper()
	out, err := e.s.SetTriage(e.ctx, admin, core.SetTriageIn{Agent: agent, BaseURL: "http://127.0.0.1:1/v1", Model: "m", Credential: "k"})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func takeOns(t *testing.T, e *env, p *core.Principal, task string) (n int) {
	t.Helper()
	if err := e.s.DB.InOrg(e.ctx, p.Org.ID, func(tx pgx.Tx) error {
		return tx.QueryRow(e.ctx, `SELECT count(*) FROM chat_replies WHERE task_id = $1 AND kind = 'take_on'`, task).Scan(&n)
	}); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestRunAtInTheCreatorsTimezone(t *testing.T) {
	e, admin := quietEnv(t, "runat", false)
	bot := e.agent(t, admin, "Acme Bot", nil)
	enable(t, e, admin, "Acme Bot")
	for _, bad := range []string{"Mars/Olympus", ""} {
		if _, err := e.s.SetTimezone(e.ctx, admin, core.SetTimezoneIn{Timezone: bad}); !core.IsCode(err, core.ErrInvalid) {
			t.Fatalf("timezone %q: %v", bad, err)
		}
	}
	if _, err := e.s.SetTimezone(e.ctx, bot, core.SetTimezoneIn{Timezone: "UTC"}); !core.IsCode(err, core.ErrForbidden) {
		t.Fatalf("an agent set a timezone: %v", err)
	}
	if _, err := e.s.SetTimezone(e.ctx, admin, core.SetTimezoneIn{Timezone: "Europe/Madrid"}); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"8:00", "24:00", "08:60", "08:00:00"} {
		if _, err := e.s.CreateTasks(e.ctx, admin, core.CreateTasksIn{Tasks: []core.NewTask{{Title: "x", Repeat: "daily", RunAt: bad}}}); !core.IsCode(err, core.ErrInvalid) {
			t.Fatalf("run_at %q: %v", bad, err)
		}
	}
	id := e.create(t, admin, core.NewTask{Title: "Briefing", Assignee: "Acme Bot", Repeat: "daily", RunAt: "08:00", Due: "2999-01-01"})[0].ID
	// The clock can't be moved, so the due time is: set due date and time to what they'd be if it were now
	// one minute before, and then just after, 08:00 in Madrid.
	at := func(offset string) {
		t.Helper()
		if err := e.s.DB.InOrg(e.ctx, admin.Org.ID, func(tx pgx.Tx) error {
			_, err := tx.Exec(e.ctx, `UPDATE tasks SET due_at = date_trunc('day', (now() + $2::interval) AT TIME ZONE 'Europe/Madrid') AT TIME ZONE 'UTC',
				run_at = to_char((now() + $2::interval) AT TIME ZONE 'Europe/Madrid', 'HH24:MI') WHERE id = $1`, id, offset)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		e.s.DeliverWebhooks(e.ctx)
	}
	if d, _ := e.s.GetTask(e.ctx, admin, core.TaskIDIn{ID: id}); d.Task.RunAt != "08:00" || d.Task.Timezone != "Europe/Madrid" {
		t.Fatalf("schedule: %+v", d.Task)
	}
	at("2 minutes")
	if n := takeOns(t, e, admin, id); n != 0 {
		t.Fatalf("started before its time (%d)", n)
	}
	paused := true
	if _, err := e.s.UpdateTask(e.ctx, admin, core.UpdateTaskIn{ID: id, Paused: &paused}); err != nil {
		t.Fatal(err)
	}
	at("0 minutes")
	if n := takeOns(t, e, admin, id); n != 0 {
		t.Fatalf("started while paused (%d)", n)
	}
	paused = false
	if _, err := e.s.UpdateTask(e.ctx, admin, core.UpdateTaskIn{ID: id, Paused: &paused}); err != nil {
		t.Fatal(err)
	}
	e.s.DeliverWebhooks(e.ctx)
	e.s.DeliverWebhooks(e.ctx)
	if n := takeOns(t, e, admin, id); n != 1 {
		t.Fatalf("started %d times, want once", n)
	}
}

func TestNewWorkspaceHasExamples(t *testing.T) {
	e, admin := quietEnv(t, "examples", true)
	open := func() map[string]core.TaskOut {
		t.Helper()
		res, err := e.s.SearchTasks(e.ctx, admin, core.SearchTasksIn{})
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]core.TaskOut{}
		for _, tk := range res.Tasks {
			out[tk.Title] = tk
		}
		return out
	}
	got := open()
	dinner, crm := got["Plan a team dinner for Friday"], got["Research three CRM options"]
	if len(got) != 3 || dinner.TodoProgress == nil || dinner.TodoProgress.Total != 4 || crm.ID == "" || crm.Assignee != nil || got["Try @mentioning the agent"].ID == "" {
		t.Fatalf("examples: %+v", got)
	}
	if due, _ := time.Parse("2006-01-02", dinner.Due); due.Weekday() != time.Friday {
		t.Fatalf("Friday's dinner is on %s", dinner.Due)
	}
	if l, err := e.s.ListNotes(e.ctx, admin, core.ListNotesIn{}); err != nil || len(l.Notes) != 1 || l.Notes[0].Title != "How notes work" {
		t.Fatalf("notes: %+v %v", l.Notes, err)
	}

	// The first agent set up gets the example made for it, and one paused briefing.
	bot := e.agent(t, admin, "Acme Bot", nil)
	out := enable(t, e, admin, "Acme Bot")
	if out.Briefing == nil || !out.Briefing.Paused || out.Briefing.RunAt != "08:00" {
		t.Fatalf("briefing: %+v", out.Briefing)
	}
	if crm = open()["Research three CRM options"]; crm.Assignee == nil || crm.Assignee.ID != bot.Member.ID || takeOns(t, e, admin, crm.ID) != 1 {
		t.Fatalf("the agent's example: %+v", crm)
	}
	e.s.DeliverWebhooks(e.ctx)
	if n := takeOns(t, e, admin, out.Briefing.ID); n != 0 {
		t.Fatal("a paused briefing started")
	}
	// Again, after turning it off, and with the briefing trashed: never a second one.
	enable(t, e, admin, "Acme Bot")
	if _, err := e.s.DisableTriage(e.ctx, admin, struct{}{}); err != nil {
		t.Fatal(err)
	}
	if o := enable(t, e, admin, "Acme Bot"); o.Briefing == nil || o.Briefing.ID != out.Briefing.ID {
		t.Fatalf("briefing after a second set-up: %+v", o.Briefing)
	}
	if res, _ := e.s.SearchTasks(e.ctx, admin, core.SearchTasksIn{Repeating: true}); len(res.Tasks) != 1 {
		t.Fatalf("%d briefings", len(res.Tasks))
	}

	// Clearing takes the examples only: not the briefing, nor a person's task that has the label.
	e.create(t, admin, core.NewTask{Title: "Mine", Labels: []string{"Example"}})
	if _, err := e.s.ClearExamples(e.ctx, bot, struct{}{}); !core.IsCode(err, core.ErrForbidden) {
		t.Fatalf("an agent cleared the examples: %v", err)
	}
	if o, err := e.s.ClearExamples(e.ctx, admin, struct{}{}); err != nil || o.Cleared != 3 {
		t.Fatalf("clear: %+v %v", o, err)
	}
	if got := open(); len(got) != 2 || got["Mine"].ID == "" || got["Daily briefing"].ID == "" {
		t.Fatalf("left: %+v", got)
	}
	if o, err := e.s.ClearExamples(e.ctx, admin, struct{}{}); err != nil || o.Cleared != 0 {
		t.Fatalf("clear twice: %+v %v", o, err)
	}
}

// Turned on, the briefing posts, tells the person, and schedules tomorrow's.
func TestBriefingRunsEveryDay(t *testing.T) {
	model, reqs := scriptedModel(t, say("Nothing due. Enjoy the quiet."))
	e, admin, bot := assistantEnv(t, model, "briefing")
	tr, err := e.s.GetTriage(e.ctx, admin, struct{}{})
	if err != nil || tr.Briefing == nil {
		t.Fatalf("briefing: %+v %v", tr.Briefing, err)
	}
	id, on, early := tr.Briefing.ID, false, "00:00"
	if _, err := e.s.UpdateTask(e.ctx, admin, core.UpdateTaskIn{ID: id, Paused: &on, RunAt: &early}); err != nil {
		t.Fatal(err)
	}
	e.s.DeliverWebhooks(e.ctx)
	next := nextOf(t, e, admin, id)
	d, _ := e.s.GetTask(e.ctx, admin, core.TaskIDIn{ID: next})
	if tomorrow := time.Now().UTC().AddDate(0, 0, 1).Format("2006-01-02"); d.Task.Due != tomorrow || d.Task.RunAt != "00:00" || d.Task.Paused || d.Task.Assignee.ID != bot.Member.ID {
		t.Fatalf("tomorrow's: %+v", d.Task)
	}
	d, _ = e.s.GetTask(e.ctx, admin, core.TaskIDIn{ID: id})
	if len(d.Comments) != 1 || d.Comments[0].Body != "Nothing due. Enjoy the quiet." {
		t.Fatalf("chat: %+v", d.Comments)
	}
	in, _ := e.s.Inbox(e.ctx, admin, core.InboxIn{})
	if !slices.ContainsFunc(in.Notifications, func(n core.NotificationOut) bool { return n.Kind == "agent_done" && n.TaskID == id }) {
		t.Fatalf("not told: %+v", in.Notifications)
	}
	if user := reqs()[0].Messages[1]["content"].(string); !strings.Contains(user, "Waiting on me") {
		t.Fatalf("instructions: %s", user)
	}
	if tr, _ = e.s.GetTriage(e.ctx, admin, struct{}{}); tr.Briefing == nil || tr.Briefing.ID != next {
		t.Fatalf("current briefing: %+v", tr.Briefing)
	}
}

// A run that leaves todos open, or can't close tasks, stays for a person to finish.
func TestUnfinishedRunStaysOpen(t *testing.T) {
	model, _ := scriptedModel(t, say("Started."))
	e, admin, _ := assistantEnv(t, model, "unfinished")
	e.agent(t, admin, "Careful", &core.Permissions{Projects: []string{"*"}, Actions: []string{core.ActRead, core.ActUpdate}})
	if _, err := e.s.SetPersona(e.ctx, admin, core.SetPersonaIn{Agent: "Careful", Instructions: "x"}); err != nil {
		t.Fatal(err)
	}
	ts := e.create(t, admin, core.NewTask{Title: "steps", Assignee: "Acme Bot", Repeat: "daily", Todos: []string{"call them"}}, core.NewTask{Title: "no close", Assignee: "Careful", Repeat: "daily"})
	for _, tk := range ts {
		waitTriage(t, e, admin, tk.ID)
		runNow(t, e, admin, tk.ID)
		waitRuns(t, e, admin, tk.ID, 1)
		eventually(t, func() bool {
			d, _ := e.s.GetTask(e.ctx, admin, core.TaskIDIn{ID: tk.ID})
			return d.Task.ClaimedBy == nil
		})
		if d, _ := e.s.GetTask(e.ctx, admin, core.TaskIDIn{ID: tk.ID}); d.Task.Status != "open" {
			t.Fatalf("%s is %s", tk.Title, d.Task.Status)
		}
	}
}
