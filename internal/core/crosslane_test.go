package core_test

import (
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/joalavedra/handoff/internal/core"
)

// settle waits until no agent has anything left to do.
func settle(t *testing.T, e *env, p *core.Principal) {
	t.Helper()
	eventually(t, func() bool {
		var n int
		err := e.s.DB.InOrg(e.ctx, p.Org.ID, func(tx pgx.Tx) error {
			return tx.QueryRow(e.ctx, `SELECT count(*) FROM chat_replies WHERE state = 'pending'`).Scan(&n)
		})
		return err == nil && n == 0
	})
}

func (e *env) runs(t *testing.T, p *core.Principal, id string) []core.RunOut {
	t.Helper()
	out, err := e.s.ListAutomationRuns(e.ctx, p, core.ListRunsIn{ID: id})
	if err != nil {
		t.Fatal(err)
	}
	return out.Runs
}

func (e *env) task(t *testing.T, p *core.Principal, id string) core.TaskDetailOut {
	t.Helper()
	d, err := e.s.GetTask(e.ctx, p, core.TaskIDIn{ID: id})
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// In a chat others read, an agent can't use what only the person asking sees: not in what it looks up,
// not in what it writes, and so not in its reply, its steps or its run history.
func TestAgentInASharedChatKeepsPrivateWorkOut(t *testing.T) {
	model, reqs := scriptedModel(t,
		calls(toolCall("c1", "search_tasks", map[string]any{"assignee": "me"})),
		calls(toolCall("c2", "create_tasks", map[string]any{"tasks": []map[string]any{{"title": "Fire the CFO", "project": "Board"}}})),
		say("That's all."))
	e, admin, _ := assistantEnv(t, model, "audience")
	bob := e.person(t, admin, "Bob")
	e.project(t, admin, "Board", "private")
	for _, nt := range []core.NewTask{{Title: "Sell the company", Project: "Board", Assignee: "me"}, {Title: "Order chairs", Assignee: "me"}} {
		waitTriage(t, e, admin, e.create(t, admin, nt)[0].ID)
	}
	tr, err := e.s.GetTriage(e.ctx, admin, struct{}{})
	if err != nil {
		t.Fatal(err)
	}
	runNow(t, e, admin, tr.Briefing.ID)
	settle(t, e, admin)
	asked := asJSON(reqs()[len(reqs())-1].Messages)
	if !strings.Contains(asked, "Order chairs") || strings.Contains(asked, "Sell the company") || strings.Contains(asked, "- Board") {
		t.Fatalf("the model saw: %s", asked)
	}
	r := e.runs(t, bob, tr.Briefing.ID)[0]
	for _, st := range r.Steps {
		if len(st.Tasks) > 0 {
			t.Errorf("a step names %+v", st.Tasks)
		}
	}
	found, err := e.s.SearchTasks(e.ctx, admin, core.SearchTasksIn{Project: "Board"})
	if err != nil || len(found.Tasks) != 1 || len(r.Touched) != 0 {
		t.Fatalf("wrote in a private project: %+v %+v %v", found.Tasks, r.Touched, err)
	}
}

// While a guest can read the chat, the agent has that task and nothing else.
func TestAgentInAGuestsChatHasOnlyThatTask(t *testing.T) {
	replies := make([]map[string]any, 4)
	model, reqs := scriptedModel(t, replies...)
	e, admin, _ := assistantEnv(t, model, "guestchat")
	secret := e.create(t, admin, core.NewTask{Title: "Sell the company"})[0].ID
	id := e.create(t, admin, core.NewTask{Title: "Vendor contract", Todos: []string{"Read it"}})[0].ID
	waitTriage(t, e, admin, secret)
	waitTriage(t, e, admin, id)
	if _, err := e.s.AddAttachment(e.ctx, admin, core.Upload{FileParent: core.FileParent{Task: id}, Name: "margins.csv", Data: []byte("our,margins")}); err != nil {
		t.Fatal(err)
	}
	e.guest(t, admin, id, "gil@out.test")
	todo := e.task(t, admin, id).Task.Todos[0].ID
	replies[0] = calls(toolCall("1", "search_tasks", map[string]any{"query": "company"}), toolCall("2", "get_task", map[string]any{"id": secret}))
	replies[1] = calls(toolCall("3", "get_task", map[string]any{"id": id}))
	replies[2] = calls(toolCall("4", "update_todo", map[string]any{"id": todo, "done": true}))
	replies[3] = say("Read it.")
	comment(t, e, admin, id, "@Acme Bot read the contract, and what else is open?")
	settle(t, e, admin)
	rs := reqs()
	last := rs[len(rs)-1]
	if got := asJSON(last.Messages); strings.Contains(got, "Sell the company") || strings.Contains(got, "margins") || !strings.Contains(got, "Vendor contract") {
		t.Fatalf("the model saw: %s", got)
	}
	for _, tool := range []string{"search_tasks", "list_notes", "list_memory", "read_attachment", "list_members"} {
		if strings.Contains(asJSON(last.Tools), `"`+tool+`"`) {
			t.Errorf("offered %s", tool)
		}
	}
	d := e.task(t, admin, id)
	if !d.Task.Todos[0].Done || d.Comments[len(d.Comments)-1].Body != "Read it." {
		t.Fatalf("its own task still works: %+v %+v", d.Task.Todos, d.Comments)
	}
}

func TestFailedRunIsTriedAgain(t *testing.T) {
	model, _ := scriptedModel(t, map[string]any{"_status": http.StatusInternalServerError}, say("fine now"))
	e, admin, _ := assistantEnv(t, model, "runretry")
	yesterday := time.Now().UTC().AddDate(0, 0, -1).Format("2006-01-02")
	id := e.create(t, admin, core.NewTask{Title: "Daily digest", Assignee: "Acme Bot", Repeat: "daily", Due: yesterday})[0].ID
	waitTriage(t, e, admin, id)
	tick := func(want ...string) {
		t.Helper()
		e.s.DeliverWebhooks(e.ctx)
		settle(t, e, admin)
		var got []string
		for _, r := range e.runs(t, admin, id) {
			got = append(got, r.Status)
		}
		if strings.Join(got, " ") != strings.Join(want, " ") {
			t.Fatalf("runs, newest first: %v, want %v", got, want)
		}
	}
	tick("failed")
	tick("failed") // not at once
	e.exec(t, admin, `UPDATE automation_runs SET ended_at = now() - interval '16 minutes'`)
	tick("done", "failed")
	if d := e.task(t, admin, id); d.Task.Status != "done" {
		t.Fatalf("after a good run: %s", d.Task.Status)
	}
}

func TestFailingRunGivesUpForTheDay(t *testing.T) {
	model, _ := scriptedModel(t, map[string]any{"_status": http.StatusInternalServerError})
	e, admin, _ := assistantEnv(t, model, "rungiveup")
	yesterday := time.Now().UTC().AddDate(0, 0, -1).Format("2006-01-02")
	id := e.create(t, admin, core.NewTask{Title: "Daily digest", Assignee: "Acme Bot", Repeat: "daily", Due: yesterday})[0].ID
	waitTriage(t, e, admin, id)
	tick := func(want int) {
		t.Helper()
		e.s.DeliverWebhooks(e.ctx)
		settle(t, e, admin)
		if got := len(e.runs(t, admin, id)); got != want {
			t.Fatalf("%d runs, want %d", got, want)
		}
		e.exec(t, admin, `UPDATE automation_runs SET ended_at = ended_at - interval '16 minutes'`)
	}
	for _, want := range []int{1, 2, 3, 3} {
		tick(want)
	}
	e.exec(t, admin, `UPDATE automation_runs SET started_at = started_at - interval '1 day'`)
	tick(4)
}

// Giving an automation to an agent leaves it to its schedule.
func TestAssigningAnAutomationDoesntRunIt(t *testing.T) {
	model, _ := scriptedModel(t, say("ran"))
	e, admin, bot := assistantEnv(t, model, "runassign")
	id := e.create(t, admin, core.NewTask{Title: "Daily digest", Repeat: "daily", Due: "2999-01-01", RunAt: "08:00", Paused: true, Assignee: "me"})[0].ID
	waitTriage(t, e, admin, id)
	if _, err := e.s.UpdateTask(e.ctx, admin, core.UpdateTaskIn{ID: id, Assignee: &bot.Member.ID}); err != nil {
		t.Fatal(err)
	}
	e.s.DeliverWebhooks(e.ctx)
	settle(t, e, admin)
	if rs := e.runs(t, admin, id); len(rs) != 0 {
		t.Fatalf("paused and not due, but ran: %+v", rs)
	}
	on, day, at := false, time.Now().UTC().AddDate(0, 0, -1).Format("2006-01-02"), "00:00"
	if _, err := e.s.UpdateTask(e.ctx, admin, core.UpdateTaskIn{ID: id, Paused: &on, Due: &day, RunAt: &at}); err != nil {
		t.Fatal(err)
	}
	e.s.DeliverWebhooks(e.ctx)
	settle(t, e, admin)
	if rs := e.runs(t, admin, id); len(rs) != 1 || rs[0].Trigger != "schedule" || rs[0].Status != "done" {
		t.Fatalf("when its time came: %+v", rs)
	}
}

func TestAutomationOfSomeoneWhoLeftPauses(t *testing.T) {
	model, _ := scriptedModel(t, say("ran"))
	e, admin, _ := assistantEnv(t, model, "runorphan")
	bob := e.person(t, admin, "Bob")
	id := e.create(t, bob, core.NewTask{Title: "Bob's digest", Assignee: "Acme Bot", Repeat: "daily", Due: time.Now().UTC().AddDate(0, 0, -1).Format("2006-01-02")})[0].ID
	waitTriage(t, e, admin, id)
	e.exec(t, admin, `UPDATE members SET status = 'revoked' WHERE id = $1`, bob.Member.ID)
	e.s.DeliverWebhooks(e.ctx)
	settle(t, e, admin)
	rs := e.runs(t, admin, id)
	if len(rs) != 1 || rs[0].Status != "failed" || !strings.Contains(rs[0].Note, "has left") || !e.task(t, admin, id).Task.Paused {
		t.Fatalf("runs: %+v", rs)
	}
}

// A task that left a private project keeps its history, without that project's property values.
func TestMovedTaskKeepsItsOldPropertiesPrivate(t *testing.T) {
	e := setup(t)
	admin := e.org(t, "propmove")
	bob := e.person(t, admin, "Bob")
	board := e.project(t, admin, "Board", "private")
	e.property(t, admin, board, "Acquisition price", "text")
	id := e.create(t, admin, core.NewTask{Title: "Deal", Project: "Board"})[0].ID
	if _, err := e.set(admin, id, map[string]any{"Acquisition price": "4m"}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.s.UpdateTask(e.ctx, admin, core.UpdateTaskIn{ID: id, Project: "Inbox"}); err != nil {
		t.Fatal(err)
	}
	if got := asJSON(e.task(t, admin, id).Events); !strings.Contains(got, "4m") {
		t.Fatalf("admin lost the history: %s", got)
	}
	activity, err := e.s.Activity(e.ctx, bob, core.ActivityIn{})
	if err != nil {
		t.Fatal(err)
	}
	if got := asJSON(e.task(t, bob, id).Events) + asJSON(activity); strings.Contains(got, "4m") || strings.Contains(got, "Acquisition") {
		t.Fatalf("bob reads: %s", got)
	}
}

// What the agent noticed in a message goes with the message; what the rest of the chat says stays.
func TestDeletedMessageIsUnlearned(t *testing.T) {
	model, _ := scriptedModel(t, say("ok"))
	e, admin, bot := assistantEnv(t, model, "unlearn")
	setCapture(t, `{"add":[{"scope":"project","text":"The door code is 4711"}]}`)
	id := e.create(t, admin, core.NewTask{Title: "office", Assignee: bot.Member.Name})[0].ID
	waitTriage(t, e, admin, id)
	for i := range captureBurstN {
		comment(t, e, admin, id, fmt.Sprintf("The door code is 4711 (%d)", i))
	}
	waitFact(t, e, admin, "The door code is 4711")
	settle(t, e, admin)
	setCapture(t, `{"add":[{"scope":"project","text":"The office has a door"}]}`)
	for _, c := range e.task(t, admin, id).Comments {
		if strings.Contains(c.Body, "4711") {
			if _, err := e.s.DeleteComment(e.ctx, admin, core.CommentIDIn{Comment: c.ID}); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, f := range factList(t, e, admin) {
		if strings.Contains(f.Text, "4711") {
			t.Fatalf("still remembered: %+v", f)
		}
	}
	e.exec(t, admin, `UPDATE agent_jobs SET due_at = now() WHERE state = 'pending'`)
	waitFact(t, e, admin, "The office has a door")
}

// An agent Handoff runs starts on a task made for it, whether it was picked or named, once and after triage.
func TestPersonaStartsOnANewTask(t *testing.T) {
	srv, turns := personaModel(t, map[string]map[string]any{"ask Editor to fix the newsletter": {"assignee": "Editor", "work": "I did it already"}}, nil)
	e, admin, triager := assistantEnv(t, srv, "personanew")
	editor := persona(t, e, admin, "Editor", "Edit.", "", nil)
	api, err := e.s.Principal(e.ctx, admin.Org, admin.Member.ID, "api")
	if err != nil {
		t.Fatal(err)
	}
	picked := e.create(t, admin, core.NewTask{Title: "newsletter", Assignee: "Editor"})[0].ID
	named := e.create(t, api, core.NewTask{Title: "ask Editor to fix the newsletter"})[0].ID
	for _, id := range []string{picked, named} {
		waitTriage(t, e, admin, id)
		settle(t, e, admin)
		d := e.task(t, admin, id)
		var by, did int
		for _, c := range d.Comments {
			if c.Author.ID == editor.Member.ID {
				by++
			}
			if strings.Contains(c.Body, "already") {
				did++
			}
		}
		if by != 1 || did != 0 || d.Task.Triage != "done" {
			t.Fatalf("%q: %d answers, triage %s %s, %d turns, comments %v", d.Task.Title, by, d.Task.Triage, d.Task.TriageError, len(turns("Editor")), authors(d))
		}
	}
	// An agent giving a persona work by itself doesn't start it.
	n := len(turns("Editor"))
	if n != 2 {
		t.Fatalf("%d turns for two tasks", n)
	}
	id := e.create(t, triager, core.NewTask{Title: "loop", Assignee: "Editor"})[0].ID
	settle(t, e, admin)
	if len(turns("Editor")) != n {
		t.Fatalf("an agent started a persona on %s", id)
	}
}

// Each occurrence has its own copy of the files its text shows.
func TestNextOccurrenceKeepsItsFiles(t *testing.T) {
	e := setup(t)
	admin := e.org(t, "repeatfiles")
	id := e.create(t, admin, core.NewTask{Title: "Weekly report", Repeat: "weekly", Due: "2999-01-01"})[0].ID
	up := func(name string) string {
		f, err := e.s.AddAttachment(e.ctx, admin, core.Upload{FileParent: core.FileParent{Task: id}, Name: name, Data: []byte(name)})
		if err != nil {
			t.Fatal(err)
		}
		return f.ID
	}
	shown, _ := up("template.txt"), up("aside.txt")
	body := "Use [it](/api/files/" + shown + "), again: /api/files/" + shown + " and /api/files/00000000-0000-0000-0000-000000000000"
	if _, err := e.s.UpdateTask(e.ctx, admin, core.UpdateTaskIn{ID: id, Body: &body}); err != nil {
		t.Fatal(err)
	}
	c, err := e.s.CloseTask(e.ctx, admin, core.CloseTaskIn{ID: id})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.s.Trash(e.ctx, admin, core.TrashIn{ID: id}); err != nil {
		t.Fatal(err)
	}
	next := e.task(t, admin, c.Next.ID).Task
	ids := regexp.MustCompile(`/api/files/([0-9a-f-]{36})`).FindAllStringSubmatch(next.Body, -1)
	if len(ids) != 3 || ids[0][1] == shown || ids[0][1] != ids[1][1] {
		t.Fatalf("text: %s", next.Body)
	}
	if f, err := e.s.GetFile(e.ctx, admin, ids[0][1]); err != nil || string(f.Data) != "template.txt" {
		t.Fatalf("the copy: %+v %v", f, err)
	}
	files, err := e.s.ListAttachments(e.ctx, admin, core.FileParent{Task: next.ID})
	if err != nil || len(files.Attachments) != 1 {
		t.Fatalf("files: %+v %v", files, err)
	}
}
