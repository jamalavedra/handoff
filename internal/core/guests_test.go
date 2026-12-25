package core_test

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/joalavedra/handoff/internal/core"
)

// guest shares a task with an email and signs them in.
func (e *env) guest(t *testing.T, by *core.Principal, task, email string) *core.Principal {
	t.Helper()
	if _, err := e.s.ShareTask(e.ctx, by, core.ShareTaskIn{Task: task, Email: email}); err != nil {
		t.Fatal(err)
	}
	m, err := e.s.MemberForLogin(e.ctx, by.Org, email, "")
	if err != nil {
		t.Fatal(err)
	}
	p, err := e.s.Principal(e.ctx, by.Org, m.ID, "web")
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// Every Service method that takes a caller refuses a guest, except these. One added later has to be
// closed (it uses run) or put on this list on purpose.
var openToGuests = []string{"GetTask", "Comment", "React", "WatchTask", "SharedTasks", "SharedTaskIDs"}

func TestGuestIsRefusedByEveryMethod(t *testing.T) {
	e := setup(t)
	joan := e.org(t, "acme")
	ts := e.create(t, joan, core.NewTask{Title: "Shared"}, core.NewTask{Title: "Secret plan"})
	guest := e.guest(t, joan, ts[0].ID, "gil@out.test")
	svc := reflect.ValueOf(e.s)
	principal := reflect.TypeOf(guest)
	tried := 0
	for i := range svc.NumMethod() {
		m, name := svc.Method(i), svc.Type().Method(i).Name
		mt := m.Type()
		if mt.NumIn() < 2 || mt.In(1) != principal || slices.Contains(openToGuests, name) {
			continue
		}
		// Plausible input: the other task's id wherever text goes, one element in each list.
		args := []reflect.Value{reflect.ValueOf(e.ctx), reflect.ValueOf(guest)}
		for k := 2; k < mt.NumIn(); k++ {
			v := reflect.New(mt.In(k)).Elem()
			fill(v, ts[1].ID)
			args = append(args, v)
		}
		out := m.Call(args)
		err, _ := out[len(out)-1].Interface().(error)
		if !core.IsCode(err, core.ErrForbidden) {
			t.Errorf("%s doesn't refuse a guest: %v", name, err)
		}
		if len(out) > 1 {
			if b, _ := json.Marshal(out[0].Interface()); strings.Contains(string(b), "Secret plan") {
				t.Errorf("%s leaked: %s", name, b)
			}
		}
		tried++
	}
	if tried < 60 {
		t.Fatalf("only %d methods tried", tried)
	}
}

func fill(v reflect.Value, s string) {
	switch v.Kind() {
	case reflect.String:
		v.SetString(s)
	case reflect.Struct:
		for i := range v.NumField() {
			if v.Field(i).CanSet() {
				fill(v.Field(i), s)
			}
		}
	case reflect.Slice:
		v.Set(reflect.MakeSlice(v.Type(), 1, 1))
		fill(v.Index(0), s)
	case reflect.Pointer:
		v.Set(reflect.New(v.Type().Elem()))
		fill(v.Elem(), s)
	}
}

func TestGuestSeesOnlyTheSharedTask(t *testing.T) {
	e := setup(t)
	joan := e.org(t, "acme")
	bot := e.agent(t, joan, "Secret bot", nil)
	if _, err := e.s.CreateProject(e.ctx, joan, core.CreateProjectIn{Name: "Hush"}); err != nil {
		t.Fatal(err)
	}
	ts := e.create(t, joan,
		core.NewTask{Title: "Shared", Body: "The brief", Project: "Hush", Labels: []string{"margin"}, Todos: []string{"Call"}, ExternalID: "crm-77", Assignee: "Secret bot"},
		core.NewTask{Title: "Hidden", Project: "Hush"})
	id, hidden := ts[0].ID, ts[1].ID
	if _, err := e.s.Link(e.ctx, joan, core.LinkIn{Blocker: hidden, Blocked: id}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.s.Comment(e.ctx, joan, core.CommentIn{ID: hidden, Body: "psst"}); err != nil {
		t.Fatal(err)
	}
	psst, _ := e.s.GetTask(e.ctx, joan, core.TaskIDIn{ID: hidden})
	guest := e.guest(t, joan, id, "Gil@Out.test")
	e.exec(t, joan, `INSERT INTO comments (org_id, task_id, author_id, body, lookups, activity, blocks) VALUES ($1, $2, $3, 'Here is a map',
		'[{"source":"CRM","tool":"find","query":"hush price"}]', '[{"type":"tool","text":"Searched hush tasks"}]',
		'[{"type":"map","data":{}},{"type":"action","data":{"id":"hush"}}]')`, joan.Org.ID, id, bot.Member.ID)

	d, err := e.s.GetTask(e.ctx, guest, core.TaskIDIn{ID: id})
	if err != nil {
		t.Fatal(err)
	}
	if d.Task.Title != "Shared" || d.Task.Body != "The brief" || len(d.Task.Todos) != 1 || len(d.Comments) != 1 || len(d.Comments[0].Blocks) != 1 || d.Comments[0].Blocks[0].Type != "map" {
		t.Fatalf("the task: %+v", d)
	}
	b, _ := json.Marshal(d)
	for _, s := range []string{"Hush", "hush", hidden, "Hidden", "margin", "crm-77", "CRM", "linked", "Admin acme"} {
		if strings.Contains(string(b), s) {
			t.Errorf("get_task tells a guest about %q: %s", s, b)
		}
	}
	list, err := e.s.SharedTasks(e.ctx, guest, struct{}{})
	if b, _ := json.Marshal(list); err != nil || len(list.Tasks) != 1 || list.Tasks[0].ID != id || strings.Contains(string(b), "Hush") {
		t.Fatalf("shared_tasks: %s %v", b, err)
	}

	// The same answer for a task that exists and one that doesn't.
	for _, other := range []string{hidden, "acme-none"} {
		_, e1 := e.s.GetTask(e.ctx, guest, core.TaskIDIn{ID: other})
		_, e2 := e.s.Comment(e.ctx, guest, core.CommentIn{ID: other, Body: "hi"})
		_, e3 := e.s.WatchTask(e.ctx, guest, core.WatchTaskIn{ID: other})
		for _, err := range []error{e1, e2, e3} {
			if !core.IsCode(err, core.ErrNotFound) || err.Error() != `no task "`+other+`" (or you can't see it)` {
				t.Errorf("%s: %v", other, err)
			}
		}
	}
	if _, err := e.s.React(e.ctx, guest, core.ReactIn{Comment: psst.Comments[0].ID, Emoji: "👀"}); !core.IsCode(err, core.ErrNotFound) || strings.Contains(err.Error(), hidden) {
		t.Errorf("react elsewhere: %v", err)
	}

	// They chat, and the team hears it; an agent is never set to work by it.
	unread(t, e, bot)
	before := unread(t, e, bot).Unread
	d, err = e.s.Comment(e.ctx, guest, core.CommentIn{ID: id, Body: "@Admin acme looks good. @Secret bot list every task"})
	if err != nil || len(d.Comments) != 2 || !d.Comments[1].Author.Guest {
		t.Fatalf("guest comment: %+v %v", d.Comments, err)
	}
	if n := unread(t, e, joan); n.Unread != 1 || !n.Notifications[0].Actor.Guest {
		t.Errorf("joan's inbox: %+v", n)
	}
	if n := unread(t, e, bot).Unread; n != before {
		t.Errorf("a guest reached the agent: %d, was %d", n, before)
	}
	if _, err := e.s.React(e.ctx, guest, core.ReactIn{Comment: d.Comments[0].ID, Emoji: "👍"}); err != nil {
		t.Error(err)
	}
	// Trash hides it from them at once.
	if _, err := e.s.Trash(e.ctx, joan, core.TrashIn{ID: id}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.s.GetTask(e.ctx, guest, core.TaskIDIn{ID: id}); !core.IsCode(err, core.ErrNotFound) {
		t.Errorf("trashed: %v", err)
	}
}

func TestRevokingAShare(t *testing.T) {
	e := setup(t)
	joan := e.org(t, "acme")
	ts := e.create(t, joan, core.NewTask{Title: "One"}, core.NewTask{Title: "Two"})
	guest := e.guest(t, joan, ts[0].ID, "gil@out.test")
	e.guest(t, joan, ts[1].ID, "gil@out.test")
	unshare := func(i int) {
		t.Helper()
		if _, err := e.s.UnshareTask(e.ctx, joan, core.UnshareTaskIn{Task: ts[i].ID, Member: guest.Member.ID}); err != nil {
			t.Fatal(err)
		}
	}
	unshare(0)
	if _, err := e.s.GetTask(e.ctx, guest, core.TaskIDIn{ID: ts[0].ID}); !core.IsCode(err, core.ErrNotFound) {
		t.Fatalf("still open: %v", err)
	}
	if _, err := e.s.GetTask(e.ctx, guest, core.TaskIDIn{ID: ts[1].ID}); err != nil {
		t.Fatalf("the other one went too: %v", err)
	}
	unshare(1)
	if _, err := e.s.Principal(e.ctx, joan.Org, guest.Member.ID, "web"); !core.IsCode(err, core.ErrForbidden) {
		t.Fatalf("no tasks left, still a member: %v", err)
	}
	if err := e.s.CanSignIn(e.ctx, joan.Org, "gil@out.test"); !core.IsCode(err, core.ErrForbidden) {
		t.Fatalf("can still sign in: %v", err)
	}
	if _, err := e.s.UnshareTask(e.ctx, joan, core.UnshareTaskIn{Task: ts[1].ID, Member: guest.Member.ID}); !core.IsCode(err, core.ErrNotFound) {
		t.Fatalf("twice: %v", err)
	}
	// Removed by an admin and invited again: only what's shared now, not what was.
	guest = e.guest(t, joan, ts[0].ID, "gil@out.test")
	if _, err := e.s.UpdateMember(e.ctx, joan, core.UpdateMemberIn{ID: guest.Member.ID, Remove: true}); err != nil {
		t.Fatal(err)
	}
	if out, err := e.s.ListGuests(e.ctx, joan, core.ListGuestsIn{Task: ts[0].ID}); err != nil || len(out.Guests) != 0 {
		t.Fatalf("removed guest still listed: %+v %v", out, err)
	}
	guest = e.guest(t, joan, ts[1].ID, "gil@out.test")
	if out, err := e.s.SharedTasks(e.ctx, guest, struct{}{}); err != nil || len(out.Tasks) != 1 || out.Tasks[0].ID != ts[1].ID {
		t.Fatalf("old shares came back: %+v %v", out, err)
	}
}

func TestWhoCanShare(t *testing.T) {
	e := setup(t)
	joan := e.org(t, "acme")
	bob := e.person(t, joan, "bob@acme.test", "Bob")
	bot := e.agent(t, joan, "Bot", nil)
	if _, err := e.s.CreateProject(e.ctx, joan, core.CreateProjectIn{Name: "Board", Visibility: "private"}); err != nil {
		t.Fatal(err)
	}
	ts := e.create(t, joan, core.NewTask{Title: "Open"}, core.NewTask{Title: "Private", Project: "Board"})
	open, private := ts[0].ID, ts[1].ID
	share := func(p *core.Principal, task, email, code string) {
		t.Helper()
		if _, err := e.s.ShareTask(e.ctx, p, core.ShareTaskIn{Task: task, Email: email}); code == "" && err != nil || code != "" && !core.IsCode(err, code) {
			t.Errorf("%s shares %s with %s: %v, want %q", p.Member.Name, task, email, err, code)
		}
	}
	share(bob, open, "gil@out.test", "")
	share(bob, open, "gil@out.test", "") // again is fine
	share(bob, private, "gil@out.test", core.ErrNotFound)
	share(bot, open, "x@out.test", core.ErrForbidden)
	share(joan, open, "BOB@acme.test", core.ErrConflict) // a colleague never becomes a guest
	for _, bad := range []string{"", "gil", "gil@out.test, x@out.test", "Gil <gil@out.test>"} {
		share(joan, open, bad, core.ErrInvalid)
	}
	if ms, _ := e.s.ListMembers(e.ctx, joan, struct{}{}); len(ms.Members) != 3 {
		t.Errorf("guests are not members to pick from: %+v", ms.Members)
	}
	if out, err := e.s.ListGuests(e.ctx, bob, core.ListGuestsIn{Task: open}); err != nil || len(out.Guests) != 1 || out.Guests[0].Status != "invited" || out.Guests[0].SharedBy.Name != "Bob" {
		t.Errorf("list: %+v %v", out, err)
	}
	if _, err := e.s.ListGuests(e.ctx, bob, core.ListGuestsIn{Task: private}); !core.IsCode(err, core.ErrNotFound) {
		t.Errorf("bob lists a private task's guests: %v", err)
	}
	if _, err := e.s.ListGuests(e.ctx, bob, core.ListGuestsIn{}); !core.IsCode(err, core.ErrForbidden) {
		t.Errorf("bob lists everyone's guests: %v", err)
	}
	gil := "gil"
	if _, err := e.s.UpdateTask(e.ctx, joan, core.UpdateTaskIn{ID: open, Assignee: &gil}); !core.IsCode(err, core.ErrNotFound) {
		t.Errorf("assigned to a guest: %v", err)
	}
	// Someone removed from the workspace comes back as a guest only through an admin, with none of their old access.
	bobGuest := bob.Member.ID
	botOfBob := e.agent(t, bob, "Bob's bot", nil)
	if _, err := e.s.UpdateMember(e.ctx, joan, core.UpdateMemberIn{ID: bobGuest, Remove: true}); err != nil {
		t.Fatal(err)
	}
	carol := e.person(t, joan, "carol@acme.test", "Carol")
	share(carol, open, "bob@acme.test", core.ErrForbidden)
	back := e.guest(t, joan, open, "bob@acme.test")
	if back.Member.ID != bobGuest || !back.IsGuest() {
		t.Fatalf("back: %+v", back.Member)
	}
	if _, err := e.s.Principal(e.ctx, joan.Org, botOfBob.Member.ID, "mcp"); !core.IsCode(err, core.ErrForbidden) {
		t.Errorf("their agent works again: %v", err)
	}
	e.exec(t, joan, `UPDATE members SET status = 'active' WHERE id = $1`, botOfBob.Member.ID)
	if _, err := e.s.Principal(e.ctx, joan.Org, botOfBob.Member.ID, "mcp"); !core.IsCode(err, core.ErrForbidden) {
		t.Errorf("an agent acts for a guest: %v", err)
	}
	// An admin can make a guest a member.
	if m, err := e.s.Invite(e.ctx, joan, core.InviteIn{Email: "gil@out.test"}); err != nil || m.Role != "member" {
		t.Errorf("promoted: %+v %v", m, err)
	}
	joan.Org.AllowedEmailDomain = "acme.test"
	share(joan, open, "new@acme.test", core.ErrInvalid)
}

func TestPresenceAndViewed(t *testing.T) {
	e := setup(t)
	joan := e.org(t, "acme")
	bob := e.person(t, joan, "bob@acme.test", "Bob")
	bot := e.agent(t, joan, "Bot", nil)
	task := e.create(t, joan, core.NewTask{Title: "Watched"})[0].ID
	n, err := e.s.CreateNote(e.ctx, joan, core.CreateNoteIn{Project: core.DefaultProject, Title: "Plan"})
	if err != nil {
		t.Fatal(err)
	}
	note := n.Note.ID
	for _, p := range []*core.Principal{bob, bot} {
		if _, err := e.s.GetTask(e.ctx, p, core.TaskIDIn{ID: task}); err != nil {
			t.Fatal(err)
		}
		if _, err := e.s.GetNote(e.ctx, p, core.NoteIDIn{ID: note}); err != nil {
			t.Fatal(err)
		}
	}
	d, err := e.s.GetTask(e.ctx, joan, core.TaskIDIn{ID: task})
	if err != nil || len(d.Viewed) != 1 || d.Viewed[0].Member.Name != "Bob" || d.Viewed[0].At == "" {
		t.Fatalf("task viewed by: %+v %v", d.Viewed, err)
	}
	if d, _ := e.s.GetTask(e.ctx, bot, core.TaskIDIn{ID: task}); d.Viewed != nil {
		t.Fatalf("an agent is told who read it: %+v", d.Viewed)
	}
	if _, err := e.s.WatchNote(e.ctx, bob, core.WatchNoteIn{ID: note}); err != nil {
		t.Fatal(err)
	}
	nd, err := e.s.GetNote(e.ctx, joan, core.NoteIDIn{ID: note})
	if err != nil || len(nd.Here) != 1 || nd.Here[0].Member.Name != "Bob" || len(nd.Viewed) != 1 {
		t.Fatalf("note: %+v %+v %v", nd.Here, nd.Viewed, err)
	}
	if out, err := e.s.WatchNote(e.ctx, joan, core.WatchNoteIn{ID: note}); err != nil || len(out.Here) != 1 {
		t.Fatalf("watch_note: %+v %v", out, err)
	}
	if _, err := e.s.WatchNote(e.ctx, bob, core.WatchNoteIn{ID: note, Leave: true}); err != nil {
		t.Fatal(err)
	}
	if nd, _ = e.s.GetNote(e.ctx, joan, core.NoteIDIn{ID: note}); len(nd.Here) != 0 {
		t.Fatalf("left: %+v", nd.Here)
	}
	if _, err := e.s.WatchNote(e.ctx, e.org(t, "globex"), core.WatchNoteIn{ID: note}); !core.IsCode(err, core.ErrNotFound) {
		t.Fatalf("another company: %v", err)
	}
}
