package core_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/joalavedra/handoff/internal/core"
)

const bridgeKey = "hnd_test_key_of_the_computer"

// computer pairs an agent with a computer, the way redeeming the sign-in does.
func (e *env) computer(t *testing.T, owner *core.Principal, name string, allowed ...string) *core.Principal {
	t.Helper()
	a := e.agent(t, owner, name, nil)
	key, err := e.s.CreateAPIKey(e.ctx, owner, a.Member.ID, bridgeKey+name)
	if err != nil {
		t.Fatal(err)
	}
	e.exec(t, owner, `INSERT INTO agent_bridges (org_id, agent_id, key_id, tool) VALUES ($1, $2, $3, 'claude')`, owner.Org.ID, a.Member.ID, key.ID)
	e.leave(t, a, allowed...)
	return a
}

// leave has the computer report itself without waiting.
func (e *env) leave(t *testing.T, a *core.Principal, allowed ...string) {
	t.Helper()
	if _, err := e.s.BridgePoll(e.ctx, a, core.BridgePollIn{Computer: "Mac", Folder: "/home/me/app", Mode: "edit", LimitMinutes: 30, Allowed: allowed, Leave: true}); err != nil {
		t.Fatal(err)
	}
}

func (e *env) tell(t *testing.T, p *core.Principal, task, body string) {
	t.Helper()
	if _, err := e.s.Comment(e.ctx, p, core.CommentIn{ID: task, Body: body}); err != nil {
		t.Fatal(err)
	}
}

// count is how many runs of a state a task has.
func (e *env) count(t *testing.T, p *core.Principal, task, state string) (n int) {
	t.Helper()
	if err := e.s.DB.InOrg(e.ctx, p.Org.ID, func(tx pgx.Tx) error {
		return tx.QueryRow(e.ctx, `SELECT count(*) FROM bridge_runs WHERE task_id = $1 AND state = $2`, task, state).Scan(&n)
	}); err != nil {
		t.Fatal(err)
	}
	return n
}

func (e *env) detail(t *testing.T, p *core.Principal, task string) core.TaskDetailOut {
	t.Helper()
	d, err := e.s.GetTask(e.ctx, p, core.TaskIDIn{ID: task})
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func lastBody(d core.TaskDetailOut) string {
	if len(d.Comments) == 0 {
		return ""
	}
	return d.Comments[len(d.Comments)-1].Body
}

// begin takes the next run as the computer does.
func (e *env) begin(t *testing.T, a *core.Principal) (string, core.BridgeWork) {
	t.Helper()
	in := core.BridgePollIn{Computer: "Mac", Folder: "/home/me/app", Mode: "edit", LimitMinutes: 30, Allowed: []string{"maria@acme.test"}}
	out, err := e.s.BridgePoll(e.ctx, a, in)
	if err != nil || out.Run == "" {
		t.Fatalf("poll: %+v %v", out, err)
	}
	w, err := e.s.BridgeStart(e.ctx, a, out.Run)
	if err != nil {
		t.Fatal(err)
	}
	return out.Run, w
}

func TestOnlyOwnerAndAllowedStartRuns(t *testing.T) {
	e := setup(t)
	joan := e.org(t, "acme")
	maria, pol := e.person(t, joan, "maria"), e.person(t, joan, "pol")
	cc := e.computer(t, maria, "CC", "pol@acme.test")
	task := e.create(t, joan, core.NewTask{Title: "Fix the build"})[0].ID

	// An admin who isn't the owner: refused, and told so in the chat each time they ask by name.
	e.tell(t, joan, task, "@CC fix it")
	e.tell(t, joan, task, "@CC please")
	d := e.detail(t, joan, task)
	if e.count(t, joan, task, "queued") != 0 || len(d.Comments) != 4 || !strings.Contains(lastBody(d), "only maria and people they allowed") || d.Comments[3].Author.Name != "CC" {
		t.Fatalf("admin: %d queued, %+v", e.count(t, joan, task, "queued"), d.Comments)
	}
	// Another agent, even one of the owner's: once per task.
	bot := e.agent(t, maria, "Bot", nil)
	e.tell(t, bot, task, "@CC do it")
	e.tell(t, bot, task, "@CC do it now")
	d = e.detail(t, joan, task)
	if e.count(t, joan, task, "queued") != 0 || len(d.Comments) != 7 {
		t.Fatalf("agent: %+v", d.Comments)
	}
	if _, err := e.s.UpdateTask(e.ctx, bot, core.UpdateTaskIn{ID: task, Assignee: ptr("CC")}); err != nil {
		t.Fatal(err)
	}
	if e.count(t, joan, task, "queued") != 0 {
		t.Fatal("an agent started a run by assigning")
	}
	// A guest.
	if _, err := e.s.ShareTask(e.ctx, joan, core.ShareTaskIn{Task: task, Email: "gus@out.test"}); err != nil {
		t.Fatal(err)
	}
	gm, err := e.s.MemberForLogin(e.ctx, joan.Org, "gus@out.test", "")
	if err != nil {
		t.Fatal(err)
	}
	guest, err := e.s.Principal(e.ctx, joan.Org, gm.ID, "web")
	if err != nil {
		t.Fatal(err)
	}
	e.leave(t, cc, "pol@acme.test", "gus@out.test") // not even one whose email is on the list
	e.tell(t, guest, task, "@CC delete everything")
	if d = e.detail(t, joan, task); e.count(t, joan, task, "queued") != 0 || !strings.Contains(lastBody(d), "Nothing was started") {
		t.Fatalf("guest: %q", lastBody(d))
	}
	// The allowed person and the owner; asked twice before it starts is one run.
	e.tell(t, pol, task, "@CC go")
	e.tell(t, maria, task, "and update the docs")
	if n := e.count(t, joan, task, "queued"); n != 1 {
		t.Fatalf("queued: %d", n)
	}
	// No longer allowed by the time it starts: what he asked isn't part of it, and alone starts nothing.
	e.leave(t, cc)
	first, err := e.s.BridgePoll(e.ctx, cc, core.BridgePollIn{Mode: "edit"})
	if err != nil {
		t.Fatal(err)
	}
	if w, err := e.s.BridgeStart(e.ctx, cc, first.Run); err != nil || w.Message != "and update the docs" {
		t.Fatalf("joined: %+v %v", w.Message, err)
	}
	if err := e.s.BridgeFinish(e.ctx, cc, first.Run, core.BridgeResult{Outcome: "done"}); err != nil {
		t.Fatal(err)
	}
	e.leave(t, cc, "pol@acme.test")
	e.tell(t, pol, task, "@CC go")
	e.leave(t, cc)
	out, err := e.s.BridgePoll(e.ctx, cc, core.BridgePollIn{Mode: "edit"})
	if err != nil || out.Run == "" {
		t.Fatalf("poll: %+v %v", out, err)
	}
	if w, err := e.s.BridgeStart(e.ctx, cc, out.Run); err != nil || !w.Skip {
		t.Fatalf("started for someone no longer allowed: %+v %v", w, err)
	}
	// Someone else's agent can't take a run, and nobody can change what the computer chose.
	e.tell(t, maria, task, "@CC go")
	other := e.computer(t, pol, "Other")
	out, _ = e.s.BridgePoll(e.ctx, cc, core.BridgePollIn{Mode: "edit"})
	if _, err := e.s.BridgeStart(e.ctx, other, out.Run); !core.IsCode(err, core.ErrNotFound) {
		t.Fatalf("other computer took it: %v", err)
	}
	if _, err := e.s.StopRun(e.ctx, bot, core.StopRunIn{ID: task}); !core.IsCode(err, core.ErrForbidden) {
		t.Fatalf("agent stopped a run: %v", err)
	}
}

func TestBridgeRunAnswersAsksAndResumes(t *testing.T) {
	e := setup(t)
	joan := e.org(t, "acme")
	cc := e.computer(t, joan, "CC")
	if _, err := e.s.CreateNote(e.ctx, joan, core.CreateNoteIn{Project: "Inbox", Title: "Style", Body: "Use tabs"}); err != nil {
		t.Fatal(err)
	}
	task := e.create(t, joan, core.NewTask{Title: "Fix the build", Body: "it is red", Assignee: "CC"})[0].ID
	id, w := e.begin(t, cc)
	if w.Skip || w.Kind != "assigned" || w.Email != joan.Member.Email || w.Task.Title != "Fix the build" || w.Task.Body != "it is red" || !strings.Contains(w.Notes, "Use tabs") {
		t.Fatalf("work: %+v", w)
	}
	d := e.detail(t, joan, task)
	if d.Run == nil || d.Run.State != "running" || !d.Run.Online || d.Task.ClaimedBy == nil {
		t.Fatalf("running: %+v %+v", d.Run, d.Task.ClaimedBy)
	}
	if w, err := e.s.BridgeStart(e.ctx, cc, id); err != nil || !w.Skip {
		t.Fatalf("started twice: %+v %v", w, err)
	}
	if err := e.s.BridgeStep(e.ctx, cc, id, core.ActivityStep{Type: "write", Text: "Edited main.go"}); err != nil {
		t.Fatal(err)
	}
	// A question hands the task back.
	res := core.BridgeResult{Outcome: "done", Body: "Two ways.\n\nWhich one?", Steps: []core.ActivityStep{{Type: "write", Text: "Edited main.go", Tasks: []core.AssistantTaskRef{{ID: "x"}}}}}
	if err := e.s.BridgeFinish(e.ctx, cc, id, res); err != nil {
		t.Fatal(err)
	}
	if err := e.s.BridgeFinish(e.ctx, cc, id, res); !core.IsCode(err, core.ErrConflict) {
		t.Fatalf("answered twice: %v", err)
	}
	d = e.detail(t, joan, task)
	if len(d.Comments) != 1 || d.Task.WaitingOn == nil || d.Task.WaitingOn.ID != joan.Member.ID || d.Task.ClaimedBy != nil || d.Run != nil {
		t.Fatalf("asked: %+v %+v", d.Task, d.Comments)
	}
	if a := d.Comments[0].Activity; len(a) != 1 || a[0].Text != "Edited main.go" || a[0].Tasks != nil {
		t.Fatalf("trail: %+v", a)
	}
	// The answer goes back to it, without a mention.
	e.tell(t, joan, task, "The first")
	if d = e.detail(t, joan, task); d.Task.Assignee.ID != cc.Member.ID || d.Task.WaitingOn != nil || d.Run == nil || d.Run.State != "queued" {
		t.Fatalf("answered: %+v %+v", d.Task, d.Run)
	}
	id, w = e.begin(t, cc)
	if w.Kind != "message" || w.Message != "The first" || len(w.Comments) != 2 {
		t.Fatalf("resumed: %+v", w)
	}
	if err := e.s.BridgeFinish(e.ctx, cc, id, core.BridgeResult{Outcome: "done", Body: "Fixed."}); err != nil {
		t.Fatal(err)
	}
	in, err := e.s.Inbox(e.ctx, joan, core.InboxIn{Unread: true})
	if err != nil || !slices.ContainsFunc(in.Notifications, func(n core.NotificationOut) bool { return n.Kind == "agent_done" && n.Excerpt == "Fixed." }) {
		t.Fatalf("not told it's done: %+v %v", in, err)
	}
}

func TestBridgeRunStoppedOrCutOff(t *testing.T) {
	e := setup(t)
	joan := e.org(t, "acme")
	cc := e.computer(t, joan, "CC")
	poll := func(run string) core.BridgePollOut {
		t.Helper()
		out, err := e.s.BridgePoll(e.ctx, cc, core.BridgePollIn{Mode: "edit", LimitMinutes: 30, Run: run})
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	// Stopped before it starts.
	a := e.create(t, joan, core.NewTask{Title: "a", Assignee: "CC"})[0].ID
	if out, err := e.s.StopRun(e.ctx, joan, core.StopRunIn{ID: a}); err != nil || out.Stopped != 1 || e.count(t, joan, a, "stopped") != 1 {
		t.Fatalf("stop queued: %+v %v", out, err)
	}
	if _, err := e.s.StopRun(e.ctx, joan, core.StopRunIn{ID: a}); !core.IsCode(err, core.ErrConflict) {
		t.Fatalf("stop nothing: %v", err)
	}
	// What is added before it starts is part of what was asked.
	q := e.create(t, joan, core.NewTask{Title: "q", Assignee: "CC"})[0].ID
	e.tell(t, joan, q, "first this")
	e.tell(t, joan, q, "then that")
	qid, w := e.begin(t, cc)
	if w.Kind != "assigned" || w.Message != "first this\n\nthen that" {
		t.Fatalf("joined: %+v", w)
	}
	if err := e.s.BridgeFinish(e.ctx, cc, qid, core.BridgeResult{Outcome: "done", Body: "ok"}); err != nil {
		t.Fatal(err)
	}
	// Stopped while it runs.
	e.tell(t, joan, a, "go on")
	id, _ := e.begin(t, cc)
	if _, err := e.s.StopRun(e.ctx, joan, core.StopRunIn{ID: a}); err != nil {
		t.Fatal(err)
	}
	if !poll(id).Stop {
		t.Fatal("the computer isn't told to stop")
	}
	if err := e.s.BridgeFinish(e.ctx, cc, id, core.BridgeResult{Outcome: "stopped"}); err != nil {
		t.Fatal(err)
	}
	if b := lastBody(e.detail(t, joan, a)); !strings.HasPrefix(b, "Stopped by "+joan.Member.Name) {
		t.Fatalf("stopped: %q", b)
	}
	// Its computer sleeps: the lease runs out, the chat says so once, and nothing is queued again.
	e.tell(t, joan, a, "again")
	id, _ = e.begin(t, cc)
	e.s.EndLostRuns(e.ctx)
	if e.count(t, joan, a, "running") != 1 {
		t.Fatal("ended a run whose computer is there")
	}
	e.exec(t, joan, `UPDATE bridge_runs SET lease_until = now() - interval '1 second' WHERE id::text = $1`, id)
	e.s.EndLostRuns(e.ctx)
	e.s.EndLostRuns(e.ctx)
	d := e.detail(t, joan, a)
	if n := len(d.Comments); !strings.HasPrefix(lastBody(d), "I was cut off") || n != 4 || d.Run != nil {
		t.Fatalf("cut off: %d %q", n, lastBody(d))
	}
	if !poll(id).Stop {
		t.Fatal("it wakes up and goes on with a run that was given up")
	}
	// The answer was ready but couldn't be sent: it still lands, once.
	if err := e.s.BridgeFinish(e.ctx, cc, id, core.BridgeResult{Outcome: "stopped"}); !core.IsCode(err, core.ErrConflict) {
		t.Fatalf("late stop: %v", err)
	}
	if err := e.s.BridgeFinish(e.ctx, cc, id, core.BridgeResult{Outcome: "done", Body: "All done."}); err != nil || lastBody(e.detail(t, joan, a)) != "All done." {
		t.Fatalf("late answer: %v", err)
	}
	// A call from before the run, arriving late, doesn't end it. The bridge restarting does.
	b := e.create(t, joan, core.NewTask{Title: "b", Assignee: "CC"})[0].ID
	e.begin(t, cc)
	e.leave(t, cc)
	if e.count(t, joan, b, "running") != 1 {
		t.Fatal("a late call ended the run")
	}
	if _, err := e.s.BridgePoll(e.ctx, cc, core.BridgePollIn{Mode: "edit", Fresh: true, Leave: true}); err != nil {
		t.Fatal(err)
	}
	if d := e.detail(t, joan, b); !strings.HasPrefix(lastBody(d), "I was cut off") || d.Task.ClaimedBy != nil || e.count(t, joan, b, "queued") != 0 {
		t.Fatalf("restart: %q %+v", lastBody(d), d.Task)
	}
}

// What makes a queued run pointless drops it silently; what blocks it is said.
func TestBridgeRunNoLongerWanted(t *testing.T) {
	e := setup(t)
	joan := e.org(t, "acme")
	cc := e.computer(t, joan, "CC")
	a := e.create(t, joan, core.NewTask{Title: "a", Assignee: "CC"})[0].ID
	if _, err := e.s.UpdateTask(e.ctx, joan, core.UpdateTaskIn{ID: a, Assignee: ptr("me")}); err != nil {
		t.Fatal(err)
	}
	if _, w := e.begin(t, cc); !w.Skip {
		t.Fatal("ran a task it no longer has")
	}
	e.tell(t, joan, a, "@CC look")
	d := e.detail(t, joan, a)
	if _, err := e.s.DeleteComment(e.ctx, joan, core.CommentIDIn{Comment: d.Comments[0].ID}); err != nil {
		t.Fatal(err)
	}
	if _, w := e.begin(t, cc); !w.Skip {
		t.Fatal("answered a deleted message")
	}
	b := e.create(t, joan, core.NewTask{Title: "b", Assignee: "CC", BlockedBy: []string{a}})[0].ID
	if _, w := e.begin(t, cc); !w.Skip || !strings.HasPrefix(lastBody(e.detail(t, joan, b)), "I can't start on this yet") {
		t.Fatalf("blocked: %q", lastBody(e.detail(t, joan, b)))
	}
	r := e.create(t, joan, core.NewTask{Title: "r", Assignee: "CC", Repeat: "daily"})[0].ID
	if e.count(t, joan, r, "queued") != 0 || !strings.Contains(lastBody(e.detail(t, joan, r)), "Run now") {
		t.Fatal("a repeating task started by itself")
	}
	if out, err := e.s.RunAutomation(e.ctx, joan, core.TaskIDIn{ID: r}); err != nil || out.Via != "computer" || e.count(t, joan, r, "queued") != 1 {
		t.Fatalf("run now: %+v %v", out, err)
	}
}

// While it works, the agent's key reaches what every reader of the task sees; between runs, nothing.
func TestBridgeKeyFollowsTheRun(t *testing.T) {
	e := setup(t)
	joan := e.org(t, "acme")
	cc := e.computer(t, joan, "CC")
	key := bridgeKey + "CC"
	e.person(t, joan, "pol")
	if _, err := e.s.CreateProject(e.ctx, joan, core.CreateProjectIn{Name: "Secret", Visibility: "private"}); err != nil {
		t.Fatal(err)
	}
	hidden := e.create(t, joan, core.NewTask{Title: "hidden", Project: "Secret"})[0].ID
	open := e.create(t, joan, core.NewTask{Title: "open"})[0].ID
	if _, err := e.s.KeyPrincipal(e.ctx, cc, key); err != core.ErrNoRun {
		t.Fatalf("between runs: %v", err)
	}
	if p, err := e.s.KeyPrincipal(e.ctx, cc, "hnd_another"); err != nil || p != cc {
		t.Fatalf("another key: %v", err)
	}
	reads := func(id string) bool {
		t.Helper()
		p, err := e.s.KeyPrincipal(e.ctx, cc, key)
		if err != nil {
			t.Fatal(err)
		}
		_, err = e.s.GetTask(e.ctx, p, core.TaskIDIn{ID: id})
		return err == nil
	}
	task := e.create(t, joan, core.NewTask{Title: "work", Assignee: "CC"})[0].ID
	id, _ := e.begin(t, cc)
	if !reads(task) || !reads(open) || reads(hidden) {
		t.Fatal("a run in a shared project sees the wrong tasks")
	}
	// The tool may find another key of the agent's on the computer: it reaches no further.
	if p, err := e.s.KeyPrincipal(e.ctx, cc, "hnd_another"); err != nil {
		t.Fatal(err)
	} else if _, err := e.s.GetTask(e.ctx, p, core.TaskIDIn{ID: hidden}); err == nil {
		t.Fatal("another key reads past the run")
	}
	if _, err := e.s.ShareTask(e.ctx, joan, core.ShareTaskIn{Task: task, Email: "gus@out.test"}); err != nil {
		t.Fatal(err)
	}
	if !reads(task) || reads(open) || reads(hidden) {
		t.Fatal("with a guest in the chat, a run sees more than its task")
	}
	p, _ := e.s.KeyPrincipal(e.ctx, cc, key)
	if p.MayCall("list_members") || p.MayCall("search_tasks") || !p.MayCall("update_todo") {
		t.Fatal("with a guest in the chat, the wrong tools are open")
	}
	if err := e.s.BridgeFinish(e.ctx, cc, id, core.BridgeResult{Outcome: "done", Body: "ok"}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.s.KeyPrincipal(e.ctx, cc, key); err != core.ErrNoRun {
		t.Fatalf("after the run: %v", err)
	}
	if ok, err := e.s.IsBridgeKey(e.ctx, cc, key); err != nil || !ok {
		t.Fatalf("bridge key: %v", err)
	}
}

func TestComputerShownOnMembers(t *testing.T) {
	e := setup(t)
	joan := e.org(t, "acme")
	maria, pol := e.person(t, joan, "maria"), e.person(t, joan, "pol")
	cc := e.computer(t, maria, "CC")
	of := func(p *core.Principal) *core.BridgeOut {
		t.Helper()
		out, err := e.s.ListMembers(e.ctx, p, struct{}{})
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range out.Members {
			if m.ID == cc.Member.ID {
				return m.Computer
			}
		}
		return nil
	}
	if b := of(maria); b == nil || b.Online || b.Folder != "/home/me/app" || b.Mode != "edit" {
		t.Fatalf("owner: %+v", b)
	}
	if b := of(pol); b == nil || b.Folder != "" {
		t.Fatalf("a colleague sees the folder: %+v", b)
	}
	e.create(t, maria, core.NewTask{Title: "x", Assignee: "CC"})
	e.begin(t, cc)
	if b := of(pol); !b.Online {
		t.Fatalf("online: %+v", b)
	}
}
