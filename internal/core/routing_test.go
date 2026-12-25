package core_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/joalavedra/handoff/internal/core"
)

const ramble = "the launch moved to Wednesday, tell everyone, a customer says the connector is broken, and update the newsletter by Friday"

// triageModel answers triage by the task's title (a missing one gets "{}") and anything else with "On it."
// It returns the last triage message for a title.
func triageModel(t *testing.T, byTitle map[string]map[string]any) (*httptest.Server, func(title string) string) {
	t.Helper()
	var mu sync.Mutex
	seen := map[string]string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req chatReq
		_ = json.NewDecoder(r.Body).Decode(&req)
		content := "On it."
		if sys, _ := req.Messages[0]["content"].(string); strings.HasPrefix(sys, "You triage") {
			user, _ := req.Messages[1]["content"].(string)
			_, title, _ := strings.Cut(user, "\nTask title: ")
			title, _, _ = strings.Cut(title, "\n")
			mu.Lock()
			seen[title] = user
			mu.Unlock()
			b, _ := json.Marshal(byTitle[title])
			content = string(b)
			if byTitle[title] == nil {
				content = "{}"
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []map[string]any{{"message": map[string]any{"content": content}}}})
	}))
	t.Cleanup(srv.Close)
	return srv, func(title string) string {
		mu.Lock()
		defer mu.Unlock()
		return seen[title]
	}
}

// readBody reads a request's body and leaves it to be read again.
func readBody(r *http.Request) []byte {
	b, _ := io.ReadAll(r.Body)
	r.Body = io.NopCloser(bytes.NewReader(b))
	return b
}

func setRule(t *testing.T, e *env, p, agent *core.Principal, rule string) {
	t.Helper()
	if _, err := e.s.UpdateAgent(e.ctx, p, core.UpdateAgentIn{ID: agent.Member.ID, TakesOn: &rule}); err != nil {
		t.Fatal(err)
	}
}

func member(t *testing.T, e *env, admin *core.Principal, name string) *core.Principal {
	t.Helper()
	email := strings.ToLower(name) + "@people.test"
	if _, err := e.s.Invite(e.ctx, admin, core.InviteIn{Email: email}); err != nil {
		t.Fatal(err)
	}
	m, err := e.s.MemberForLogin(e.ctx, admin.Org, email, name)
	if err != nil {
		t.Fatal(err)
	}
	p, err := e.s.Principal(e.ctx, admin.Org, m.ID, "web")
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestTakesOnWhoMaySetIt(t *testing.T) {
	e := setup(t)
	admin := e.org(t, "takeson")
	bob, eve := member(t, e, admin, "Bob"), member(t, e, admin, "Eve")
	fixer := e.agent(t, bob, "Bug Fixer", nil)
	writer := e.agent(t, admin, "Writer", nil)
	set := func(p *core.Principal, rule string) error {
		_, err := e.s.UpdateAgent(e.ctx, p, core.UpdateAgentIn{ID: fixer.Member.ID, TakesOn: &rule})
		return err
	}
	for name, p := range map[string]*core.Principal{"another member": eve, "the agent itself": fixer, "another agent": writer} {
		if err := set(p, "Everything"); !core.IsCode(err, core.ErrForbidden) {
			t.Fatalf("%s set the rule: %v", name, err)
		}
	}
	if err := set(bob, strings.Repeat("é", 501)); !core.IsCode(err, core.ErrInvalid) {
		t.Fatalf("501 characters accepted: %v", err)
	}
	if err := set(bob, strings.Repeat("é", 500)); err != nil {
		t.Fatalf("500 characters refused: %v", err)
	}
	if err := set(admin, "  Bug reports\nand anything in Engineering "); err != nil {
		t.Fatal(err)
	}
	ms, err := e.s.ListMembers(e.ctx, eve, struct{}{})
	if err != nil || !slices.ContainsFunc(ms.Members, func(m core.MemberOut) bool {
		return m.Name == "Bug Fixer" && m.TakesOn == "Bug reports and anything in Engineering"
	}) {
		t.Fatalf("list_members: %+v %v", ms.Members, err)
	}
	// Other agents see it, to hand work over; an agent doesn't see its own.
	cx, err := e.s.GetContext(e.ctx, writer, struct{}{})
	if err != nil || len(cx.Agents) != 1 || cx.Agents[0].Name != "Bug Fixer" || cx.Agents[0].TakesOn != "Bug reports and anything in Engineering" {
		t.Fatalf("get_context for another agent: %+v %v", cx.Agents, err)
	}
	if cx, err = e.s.GetContext(e.ctx, fixer, struct{}{}); err != nil || len(cx.Agents) != 0 {
		t.Fatalf("get_context for itself: %+v %v", cx.Agents, err)
	}
	if err := set(bob, ""); err != nil {
		t.Fatal(err)
	}
	if cx, _ = e.s.GetContext(e.ctx, writer, struct{}{}); len(cx.Agents) != 0 {
		t.Fatalf("an empty rule is still listed: %+v", cx.Agents)
	}
}

func TestRoutingRules(t *testing.T) {
	bug := map[string]any{"hand_to": "Bug Fixer", "hand_why": "it takes bug reports", "work": "Have you tried turning it off?"}
	model, asked := triageModel(t, map[string]map[string]any{
		"login is broken": bug, "mine by choice": bug, "marta: login is broken": {"assignee": "Marta", "hand_to": "Bug Fixer"},
		"made up": {"hand_to": "Nobody Bot"}, "no rule": {"hand_to": "Quiet Bot"}, "wrong field": {"assignee": "Bug Fixer"},
		"secret bug": {"hand_to": "Outsider"}, "secret bug, wrong field": {"assignee": "Outsider"}, "moving bug": {"project": "Board", "hand_to": "Outsider"},
	})
	e, admin, triager := assistantEnv(t, model, "routing")
	marta := member(t, e, admin, "Marta")
	fixer := e.agent(t, admin, "Bug Fixer", nil)
	e.agent(t, admin, "Quiet Bot", nil)
	// Marta's agent sees what Marta sees, and the board isn't hers.
	outsider := e.agent(t, marta, "Outsider", nil)
	if _, err := e.s.CreateProject(e.ctx, admin, core.CreateProjectIn{Name: "Board", Visibility: "private"}); err != nil {
		t.Fatal(err)
	}
	setRule(t, e, admin, fixer, "Bug reports")
	setRule(t, e, marta, outsider, "Anything about the board")
	api, err := e.s.Principal(e.ctx, admin.Org, admin.Member.ID, "api")
	if err != nil {
		t.Fatal(err)
	}
	triage := func(p *core.Principal, nt core.NewTask) core.TaskDetailOut {
		t.Helper()
		return waitTriage(t, e, admin, e.create(t, p, nt)[0].ID)
	}
	owner := func(d core.TaskDetailOut) string {
		if d.Task.Assignee == nil {
			return ""
		}
		return d.Task.Assignee.Name
	}

	// A match, in the app (where a task is its creator's by default) and over the API (nobody's).
	for _, p := range []*core.Principal{admin, api} {
		d := triage(p, core.NewTask{Title: "login is broken"})
		if owner(d) != "Bug Fixer" {
			t.Fatalf("via %s: assigned to %q (triage %s %s)", p.Via, owner(d), d.Task.Triage, d.Task.TriageError)
		}
		if n := len(d.Comments); n != 1 || d.Comments[0].Body != "Handed to Bug Fixer: it takes bug reports." || d.Comments[0].Author.ID != triager.Member.ID {
			t.Fatalf("note: %+v", d.Comments)
		}
		i := slices.IndexFunc(d.Events, func(ev core.EventOut) bool { return ev.Kind == "updated" && ev.Data["assignee"] == "Bug Fixer" })
		if i < 0 || d.Events[i].Actor.ID != triager.Member.ID {
			t.Fatalf("history: %+v", d.Events)
		}
		// A person can undo it.
		out, err := e.s.RevertChange(e.ctx, admin, core.RevertChangeIn{EventID: d.Events[i].ID})
		if err != nil || (out.Task.Assignee != nil && out.Task.Assignee.Kind == "agent") {
			t.Fatalf("undo: %+v %v", out.Task, err)
		}
	}
	in, err := e.s.Inbox(e.ctx, fixer, core.InboxIn{})
	if err != nil || len(in.Notifications) != 2 || in.Notifications[0].Kind != "assigned" || in.Notifications[1].Kind != "assigned" {
		t.Fatalf("the agent's inbox: %+v %v", in.Notifications, err)
	}
	if msg := asked("login is broken"); !strings.Contains(msg, "- Bug Fixer: Bug reports\n") || !strings.Contains(msg, "in the Inbox project") || strings.Contains(msg, "- Quiet Bot:") {
		t.Fatalf("offered: %s", msg)
	}

	// A person named in the text wins over a rule.
	if d := triage(api, core.NewTask{Title: "marta: login is broken"}); owner(d) != "Marta" {
		t.Fatalf("named person: %q", owner(d))
	}
	// No match, a made-up agent, or one without a rule: nobody, or whose it already was.
	for _, title := range []string{"water the plants", "made up", "no rule"} {
		if d := triage(api, core.NewTask{Title: title}); owner(d) != "" {
			t.Fatalf("%s: assigned to %q", title, owner(d))
		}
		if d := triage(admin, core.NewTask{Title: title}); owner(d) != admin.Member.Name {
			t.Fatalf("%s in the app: assigned to %q", title, owner(d))
		}
	}
	// An assignee the creator chose stays, and no agents are offered.
	for _, who := range []string{"me", "Marta", "Quiet Bot"} {
		if d := triage(admin, core.NewTask{Title: "mine by choice", Assignee: who}); d.Task.Assignee == nil || owner(d) == "Bug Fixer" {
			t.Fatalf("chosen %s became %q", who, owner(d))
		}
	}
	if msg := asked("mine by choice"); strings.Contains(msg, "hand_to") {
		t.Fatalf("offered agents for a task with an owner: %s", msg)
	}
	// An agent the text doesn't name counts as a pick, so it's checked the same way.
	if d := triage(api, core.NewTask{Title: "wrong field"}); owner(d) != "Bug Fixer" {
		t.Fatalf("pick in the assignee field: %q", owner(d))
	}
	// An agent that can't see the task's project isn't offered, and is refused if picked anyway, also when
	// triage moves the task somewhere it can't see.
	for _, nt := range []core.NewTask{{Title: "secret bug", Project: "Board"}, {Title: "secret bug, wrong field", Project: "Board"}, {Title: "moving bug"}} {
		if d := triage(api, nt); owner(d) != "" || d.Task.Project != "Board" {
			t.Fatalf("%s: %q in %s", nt.Title, owner(d), d.Task.Project)
		}
	}
	if msg := asked("secret bug"); strings.Contains(msg, "- Outsider:") || !strings.Contains(msg, "- Bug Fixer:") {
		t.Fatalf("offered in a private project: %s", msg)
	}
	// A revoked agent is out.
	if _, err := e.s.UpdateAgent(e.ctx, admin, core.UpdateAgentIn{ID: fixer.Member.ID, Revoke: true}); err != nil {
		t.Fatal(err)
	}
	if d := triage(api, core.NewTask{Title: "login is broken"}); owner(d) != "" {
		t.Fatalf("handed to a revoked agent: %q", owner(d))
	}
}

func TestRoutingRespectsAChoiceMadeMeanwhile(t *testing.T) {
	var e *env
	var admin *core.Principal
	made := make(chan string, 1)
	inner, _ := triageModel(t, map[string]map[string]any{"login is broken": {"hand_to": "Bug Fixer"}})
	var once sync.Once
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		once.Do(func() {
			// The creator takes it on purpose while the model is thinking.
			me := "me"
			if _, err := e.s.UpdateTask(e.ctx, admin, core.UpdateTaskIn{ID: <-made, Assignee: &me}); err != nil {
				t.Error(err)
			}
		})
		inner.Config.Handler.ServeHTTP(w, r)
	}))
	t.Cleanup(model.Close)
	e, admin, _ = assistantEnv(t, model, "routingrace")
	setRule(t, e, admin, e.agent(t, admin, "Bug Fixer", nil), "Bug reports")
	id := e.create(t, admin, core.NewTask{Title: "login is broken"})[0].ID
	made <- id
	if d := waitTriage(t, e, admin, id); d.Task.Assignee == nil || d.Task.Assignee.ID != admin.Member.ID {
		t.Fatalf("taken from its owner: %+v", d.Task.Assignee)
	}
}

func TestRoutingToTheWorkspaceAgentStartsIt(t *testing.T) {
	model, _ := triageModel(t, map[string]map[string]any{"compare venues": {"hand_to": "Acme Bot", "hand_why": "it takes research"}})
	e, admin, bot := assistantEnv(t, model, "routingself")
	setRule(t, e, admin, bot, "Research")
	id := e.create(t, admin, core.NewTask{Title: "compare venues"})[0].ID
	d := waitComments(t, e, admin, id, 2)
	if d.Comments[0].Body != "Handed to Acme Bot: it takes research." || d.Comments[1].Body != "On it." || d.Comments[1].OnBehalfOf.ID != admin.Member.ID {
		t.Fatalf("take-on: %+v", d.Comments)
	}
}

// eventually polls until ok, for at most 10 seconds.
func eventually(t *testing.T, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); !ok(); time.Sleep(25 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting")
		}
	}
}

// waitComments polls until a task's chat has n messages.
func waitComments(t *testing.T, e *env, p *core.Principal, id string, n int) core.TaskDetailOut {
	t.Helper()
	var d core.TaskDetailOut
	eventually(t, func() bool {
		var err error
		if d, err = e.s.GetTask(e.ctx, p, core.TaskIDIn{ID: id}); err != nil {
			t.Fatal(err)
		}
		return len(d.Comments) >= n
	})
	return d
}

// rambleJobs is how a model reads the ramble: three jobs, each for someone else.
var rambleJobs = map[string]map[string]any{
	ramble: {"title": "Tell everyone the launch moved to Wednesday", "hand_to": "Announcer", "hand_why": "it takes announcements",
		"more": []string{"A customer says the connector is broken", "Update the newsletter by Friday"}},
	"Tell everyone the launch moved to Wednesday": {"hand_to": "Announcer"},
	"A customer says the connector is broken":     {"title": "Fix the broken connector", "hand_to": "Bug Fixer", "more": []string{"never split twice"}},
	"Fix the broken connector":                    {"hand_to": "Bug Fixer"},
	"Update the newsletter by Friday":             {"title": "Update the newsletter", "due": "2999-01-02"},
	"Update the newsletter":                       {},
}

func checkRamble(t *testing.T, e *env, admin *core.Principal) {
	t.Helper()
	owners := map[string]string{}
	eventually(t, func() bool {
		res, err := e.s.SearchTasks(e.ctx, admin, core.SearchTasksIn{})
		if err != nil {
			t.Fatal(err)
		}
		clear(owners)
		for _, tk := range res.Tasks {
			if tk.Triage == "pending" {
				return false
			}
			if tk.Repeat != "" {
				continue // the daily briefing that comes with the agent
			}
			owners[tk.Title] = ""
			if tk.Assignee != nil {
				owners[tk.Title] = tk.Assignee.Name
			}
		}
		return len(owners) >= 3
	})
	if len(owners) != 3 || owners["Tell everyone the launch moved to Wednesday"] != "Announcer" || owners["Fix the broken connector"] != "Bug Fixer" {
		t.Fatalf("tasks: %v", owners)
	}
	if who, ok := owners["Update the newsletter"]; !ok || (who != "" && who != admin.Member.Name) {
		t.Fatalf("tasks: %v", owners)
	}
}

// Typed or dictated as a new task, a message with several jobs becomes a task for each.
func TestRambleAsANewTask(t *testing.T) {
	model, _ := triageModel(t, rambleJobs)
	e, admin, _ := assistantEnv(t, model, "ramblenew")
	setRule(t, e, admin, e.agent(t, admin, "Bug Fixer", nil), "Bug reports")
	setRule(t, e, admin, e.agent(t, admin, "Announcer", nil), "Announcements")
	id := e.create(t, admin, core.NewTask{Title: ramble})[0].ID
	checkRamble(t, e, admin)
	d, _ := e.s.GetTask(e.ctx, admin, core.TaskIDIn{ID: id})
	want := "I tidied the title and split off “A customer says the connector is broken”, “Update the newsletter by Friday” as separate tasks.\n\nHanded to Announcer: it takes announcements."
	if len(d.Comments) != 1 || d.Comments[0].Body != want {
		t.Fatalf("note: %+v", d.Comments)
	}
}

// Said to the assistant, it creates the tasks itself and each is routed; without rules they're left as made.
func TestRambleToTheAssistant(t *testing.T) {
	routed, _ := triageModel(t, rambleJobs)
	var mu sync.Mutex
	turns := 0
	var prompt string
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw := readBody(r)
		var req chatReq
		_ = json.Unmarshal(raw, &req)
		sys, _ := req.Messages[0]["content"].(string)
		if strings.HasPrefix(sys, "You triage") {
			routed.Config.Handler.ServeHTTP(w, r)
			return
		}
		mu.Lock()
		defer mu.Unlock()
		prompt = sys
		reply := say("Done.")
		if turns++; turns%2 == 1 {
			reply = calls(toolCall("c1", "create_tasks", map[string]any{"tasks": []map[string]any{
				{"title": "Tell everyone the launch moved to Wednesday"}, {"title": "Fix the broken connector"}, {"title": "Update the newsletter"},
			}}))
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []map[string]any{{"message": reply}}})
	}))
	t.Cleanup(model.Close)
	e, admin, _ := assistantEnv(t, model, "rambleasst")
	fixer, announcer := e.agent(t, admin, "Bug Fixer", nil), e.agent(t, admin, "Announcer", nil)
	out, err := e.s.AssistantChat(e.ctx, admin, ask(ramble))
	if err != nil {
		t.Fatal(err)
	}
	for _, ref := range out.Steps[0].Tasks {
		if d, _ := e.s.GetTask(e.ctx, admin, core.TaskIDIn{ID: ref.ID}); d.Task.Triage != "" {
			t.Fatalf("triaged without rules: %+v", d.Task)
		}
		if _, err := e.s.Trash(e.ctx, admin, core.TrashIn{ID: ref.ID}); err != nil {
			t.Fatal(err)
		}
	}
	setRule(t, e, admin, fixer, "Bug reports")
	setRule(t, e, admin, announcer, "Announcements")
	if out, err = e.s.AssistantChat(e.ctx, admin, ask(ramble)); err != nil || len(out.Steps[0].Tasks) != 3 {
		t.Fatalf("assistant: %+v %v", out, err)
	}
	checkRamble(t, e, admin)
	mu.Lock()
	defer mu.Unlock()
	if !strings.Contains(prompt, "several separate jobs") {
		t.Fatal("the assistant isn't told to split a ramble")
	}
}
