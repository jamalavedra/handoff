package core_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/joalavedra/handoff/internal/core"
)

type personaTurn struct{ model, system string }

// personaModel answers a persona's turn with its name's script (the last reply repeats), and keeps what
// each turn was asked with. Triage gets byTitle, as in triageModel.
func personaModel(t *testing.T, byTitle map[string]map[string]any, scripts map[string][]map[string]any) (*httptest.Server, func(agent string) []personaTurn) {
	t.Helper()
	triage, _ := triageModel(t, byTitle)
	var mu sync.Mutex
	got := map[string][]personaTurn{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			chatReq
			Model string `json:"model"`
		}
		body := readBody(r)
		_ = json.Unmarshal(body, &req)
		sys, _ := req.Messages[0]["content"].(string)
		if !strings.HasPrefix(sys, "You are ") {
			triage.Config.Handler.ServeHTTP(w, r)
			return
		}
		name, _, _ := strings.Cut(strings.TrimPrefix(sys, "You are "), ", the assistant")
		mu.Lock()
		n := len(got[name])
		got[name] = append(got[name], personaTurn{req.Model, sys})
		mu.Unlock()
		reply := say("Answer from " + name)
		if s := scripts[name]; len(s) > 0 {
			reply = s[min(n, len(s)-1)]
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []map[string]any{{"message": reply}}})
	}))
	t.Cleanup(srv.Close)
	return srv, func(agent string) []personaTurn {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(got[agent])
	}
}

func persona(t *testing.T, e *env, admin *core.Principal, name, instructions, model string, perms *core.Permissions) *core.Principal {
	t.Helper()
	p := e.agent(t, admin, name, perms)
	if _, err := e.s.SetPersona(e.ctx, admin, core.SetPersonaIn{Agent: name, Instructions: instructions, Model: model}); err != nil {
		t.Fatal(err)
	}
	return p
}

func comment(t *testing.T, e *env, p *core.Principal, id, body string) {
	t.Helper()
	if _, err := e.s.Comment(e.ctx, p, core.CommentIn{ID: id, Body: body}); err != nil {
		t.Fatal(err)
	}
}

func authors(d core.TaskDetailOut) []string {
	var out []string
	for _, c := range d.Comments {
		out = append(out, c.Author.Name)
	}
	return out
}

// requests counts the chat requests stored for a task.
func requests(t *testing.T, e *env, p *core.Principal, task string) (n int) {
	t.Helper()
	if err := e.s.DB.InOrg(e.ctx, p.Org.ID, func(tx pgx.Tx) error {
		return tx.QueryRow(e.ctx, `SELECT count(*) FROM chat_replies WHERE task_id = $1`, task).Scan(&n)
	}); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestPersonaSettings(t *testing.T) {
	e := setup(t)
	admin := e.org(t, "personaset")
	bob := member(t, e, admin, "Bob")
	bot := e.agent(t, bob, "Researcher", nil)
	e.agent(t, admin, "Reader", &core.Permissions{Projects: []string{"*"}, Actions: []string{core.ActRead}})
	emoji := "🔎"
	in := core.SetPersonaIn{Agent: "Researcher", Instructions: " Cite sources. ", Model: "big-model", Emoji: &emoji}
	// Not even its owner: what it runs with is the workspace's key.
	for _, p := range []*core.Principal{bob, bot} {
		if _, err := e.s.SetPersona(e.ctx, p, in); !core.IsCode(err, core.ErrForbidden) {
			t.Fatalf("%s set a persona: %v", p.Member.Name, err)
		}
		if _, err := e.s.DeletePersona(e.ctx, p, core.AgentIn{Agent: "Researcher"}); !core.IsCode(err, core.ErrForbidden) {
			t.Fatalf("%s removed a persona: %v", p.Member.Name, err)
		}
	}
	two := "🔎🔎"
	for name, bad := range map[string]core.SetPersonaIn{
		"no instructions": {Agent: "Researcher", Instructions: "  "}, "too long": {Agent: "Researcher", Instructions: strings.Repeat("é", 8001)},
		"a person": {Agent: "Bob", Instructions: "x"}, "can't update": {Agent: "Reader", Instructions: "x"},
		"long model": {Agent: "Researcher", Instructions: "x", Model: strings.Repeat("m", 201)}, "two emoji": {Agent: "Researcher", Instructions: "x", Emoji: &two},
	} {
		if _, err := e.s.SetPersona(e.ctx, admin, bad); !core.IsCode(err, core.ErrInvalid) {
			t.Fatalf("%s: %v", name, err)
		}
	}
	if _, err := e.s.SetPersona(e.ctx, admin, core.SetPersonaIn{Agent: "Researcher", Instructions: strings.Repeat("é", 8000)}); err != nil {
		t.Fatalf("8000 characters: %v", err)
	}
	if _, err := e.s.SetPersona(e.ctx, admin, in); err != nil {
		t.Fatal(err)
	}
	l, err := e.s.ListPersonas(e.ctx, bob, struct{}{})
	if err != nil || len(l.Personas) != 1 || l.Personas[0].Instructions != "Cite sources." || l.Personas[0].Model != "big-model" || l.Personas[0].Agent.Emoji != emoji {
		t.Fatalf("personas: %+v %v", l.Personas, err)
	}
	// Another workspace sees none of it.
	other := e.org(t, "personaother")
	if l, err := e.s.ListPersonas(e.ctx, other, struct{}{}); err != nil || len(l.Personas) != 0 {
		t.Fatalf("another workspace: %+v %v", l.Personas, err)
	}
	if out, err := e.s.DeletePersona(e.ctx, admin, core.AgentIn{Agent: "Researcher"}); err != nil || len(out.Personas) != 0 {
		t.Fatalf("remove: %+v %v", out, err)
	}
	if _, err := e.s.DeletePersona(e.ctx, admin, core.AgentIn{Agent: "Researcher"}); !core.IsCode(err, core.ErrNotFound) {
		t.Fatalf("remove twice: %v", err)
	}
}

func TestPersonasAnswerMentions(t *testing.T) {
	srv, turns := personaModel(t, nil, nil)
	e, admin, _ := assistantEnv(t, srv, "personaask")
	critic := persona(t, e, admin, "Critic", "Argue the other side.", "big-model", nil)
	persona(t, e, admin, "Researcher", "Cite sources.", "", nil)
	e.agent(t, admin, "Plain Bot", nil)
	id := e.create(t, admin, core.NewTask{Title: "Move to a four-day week"})[0].ID
	waitTriage(t, e, admin, id)

	comment(t, e, admin, id, "@Critic what do you think?")
	d := waitComments(t, e, admin, id, 2)
	if a := d.Comments[1]; a.Author.ID != critic.Member.ID || a.OnBehalfOf.ID != admin.Member.ID || a.Body != "Answer from Critic" {
		t.Fatalf("answer: %+v", a)
	}
	got := turns("Critic")
	if len(got) != 1 || got[0].model != "big-model" || !strings.Contains(got[0].system, "Argue the other side.") || strings.Contains(got[0].system, "Cite sources.") || !strings.Contains(got[0].system, "Projects:") {
		t.Fatalf("asked with: %+v", got)
	}
	// The member list says which agents Handoff runs.
	ms, err := e.s.ListMembers(e.ctx, admin, struct{}{})
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range ms.Members {
		if want := m.Kind == "agent" && m.Name != "Plain Bot"; m.Hosted != want {
			t.Fatalf("%s hosted: %v", m.Name, m.Hosted)
		}
	}
	// Two at once: both answer, each as itself, and without a model of its own one uses the workspace's.
	comment(t, e, admin, id, "@Critic and @Researcher, one line each")
	d = waitComments(t, e, admin, id, 5)
	if a := authors(d)[3:]; !slices.Contains(a, "Critic") || !slices.Contains(a, "Researcher") {
		t.Fatalf("two asked: %v", a)
	}
	if got := turns("Researcher"); len(got) != 1 || got[0].model != "m" || !strings.Contains(got[0].system, "Cite sources.") {
		t.Fatalf("asked with: %+v", got)
	}
	// Mentioned by an edit, it answers as it does for a new message.
	if _, err := e.s.Comment(e.ctx, admin, core.CommentIn{ID: id, Body: "one more thought"}); err != nil {
		t.Fatal(err)
	}
	if d, err = e.s.GetTask(e.ctx, admin, core.TaskIDIn{ID: id}); err != nil {
		t.Fatal(err)
	}
	said := d.Comments[len(d.Comments)-1].ID
	if _, err := e.s.EditComment(e.ctx, admin, core.EditCommentIn{Comment: said, Body: "@Researcher one more thought"}); err != nil {
		t.Fatal(err)
	}
	if d = waitComments(t, e, admin, id, 7); authors(d)[6] != "Researcher" {
		t.Fatalf("asked by an edit: %v", authors(d))
	}
	// A plain agent, an agent mentioning a persona, and a persona taken away: nothing runs.
	n := requests(t, e, admin, id)
	comment(t, e, admin, id, "@Plain Bot are you there?")
	comment(t, e, critic, id, "@Researcher your turn")
	if _, err := e.s.DeletePersona(e.ctx, admin, core.AgentIn{Agent: "Critic"}); err != nil {
		t.Fatal(err)
	}
	comment(t, e, admin, id, "@Critic still there?")
	if got := requests(t, e, admin, id); got != n {
		t.Fatalf("%d requests queued for agents Handoff doesn't run", got-n)
	}
}

func TestPersonaKeptToItsProjects(t *testing.T) {
	srv, turns := personaModel(t, nil, nil)
	e, admin, _ := assistantEnv(t, srv, "personascope")
	board, err := e.s.CreateProject(e.ctx, admin, core.CreateProjectIn{Name: "Board"})
	if err != nil {
		t.Fatal(err)
	}
	persona(t, e, admin, "Narrow", "Be brief.", "", &core.Permissions{Projects: []string{board.ID}, Actions: []string{core.ActRead, core.ActUpdate}})
	out := e.create(t, admin, core.NewTask{Title: "salary review"})[0].ID
	in := e.create(t, admin, core.NewTask{Title: "agenda", Project: "Board"})[0].ID
	waitTriage(t, e, admin, out)
	waitTriage(t, e, admin, in)
	comment(t, e, admin, out, "@Narrow thoughts?")
	comment(t, e, admin, in, "@Narrow thoughts?")
	waitComments(t, e, admin, in, 2)
	eventually(t, func() bool {
		var pending int
		_ = e.s.DB.InOrg(e.ctx, admin.Org.ID, func(tx pgx.Tx) error {
			return tx.QueryRow(e.ctx, `SELECT count(*) FROM chat_replies WHERE state = 'pending'`).Scan(&pending)
		})
		return pending == 0
	})
	if d, _ := e.s.GetTask(e.ctx, admin, core.TaskIDIn{ID: out}); len(d.Comments) != 1 || len(turns("Narrow")) != 1 {
		t.Fatalf("answered outside its projects: %+v, %d turns", d.Comments, len(turns("Narrow")))
	}
}

func TestPersonaTakesOnAndHandsBack(t *testing.T) {
	srv, _ := personaModel(t, map[string]map[string]any{"routed": {"hand_to": "Editor"}}, map[string][]map[string]any{
		"Editor": {calls(toolCall("c1", "ask_person", map[string]any{"options": []string{"Formal", "Casual"}})), say("Which tone?"), say("Casual it is.")},
	})
	e, admin, bot := assistantEnv(t, srv, "personatake")
	editor := persona(t, e, admin, "Editor", "Edit text.", "", nil)
	setRule(t, e, admin, editor, "Editing")
	id := e.create(t, admin, core.NewTask{Title: "newsletter"})[0].ID
	waitTriage(t, e, admin, id)
	// Handed to the workspace's agent and on to the persona at once: the persona still takes it on.
	for _, to := range []string{bot.Member.ID, editor.Member.ID} {
		if _, err := e.s.UpdateTask(e.ctx, admin, core.UpdateTaskIn{ID: id, Assignee: &to}); err != nil {
			t.Fatal(err)
		}
	}
	var d core.TaskDetailOut
	eventually(t, func() bool {
		d, _ = e.s.GetTask(e.ctx, admin, core.TaskIDIn{ID: id})
		return d.Task.WaitingOn != nil
	})
	q := d.Comments[len(d.Comments)-1]
	if q.Author.ID != editor.Member.ID || !slices.Equal(q.Options, []string{"Formal", "Casual"}) || d.Task.Assignee.ID != admin.Member.ID {
		t.Fatalf("handed back: %+v, assignee %+v", q, d.Task.Assignee)
	}
	// The answer goes to the persona that asked, without a mention.
	n := len(d.Comments)
	comment(t, e, admin, id, "Casual")
	d = waitComments(t, e, admin, id, n+2)
	if last := d.Comments[n+1]; last.Author.ID != editor.Member.ID || last.Body != "Casual it is." || d.Task.Assignee.ID != editor.Member.ID || d.Task.WaitingOn != nil {
		t.Fatalf("resumed: %+v, assignee %+v", last, d.Task.Assignee)
	}
	// A task triage routes to a persona starts it.
	routed := e.create(t, admin, core.NewTask{Title: "routed"})[0].ID
	d = waitComments(t, e, admin, routed, 2)
	if d.Comments[0].Author.ID != bot.Member.ID || d.Comments[1].Author.ID != editor.Member.ID {
		t.Fatalf("routed: %v", authors(d))
	}
}

func TestRunAutomationAsPersona(t *testing.T) {
	srv, _ := personaModel(t, nil, nil)
	e, admin, _ := assistantEnv(t, srv, "personarun")
	persona(t, e, admin, "Reporter", "Report.", "", nil)
	id := e.create(t, admin, core.NewTask{Title: "weekly report", Assignee: "Reporter", Repeat: "weekly", Due: "2999-01-01"})[0].ID
	waitTriage(t, e, admin, id)
	out, err := e.s.RunAutomation(e.ctx, admin, core.TaskIDIn{ID: id})
	if err != nil || out.Via != "agent" {
		t.Fatalf("run: %+v %v", out, err)
	}
	if d := waitComments(t, e, admin, id, 1); d.Comments[0].Author.Name != "Reporter" {
		t.Fatalf("run by %v", authors(d))
	}
}
