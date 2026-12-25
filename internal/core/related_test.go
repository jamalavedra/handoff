package core_test

import (
	"testing"

	"github.com/joalavedra/handoff/internal/core"
)

func TestRelatedTasks(t *testing.T) {
	e := setup(t)
	joan := e.org(t, "acme")
	bob := e.person(t, joan, "bob@acme.test", "Bob")
	if _, err := e.s.CreateProject(e.ctx, joan, core.CreateProjectIn{Name: "Board", Visibility: "private"}); err != nil {
		t.Fatal(err)
	}
	ts := e.create(t, joan, core.NewTask{Title: "Venue"}, core.NewTask{Title: "Catering"}, core.NewTask{Title: "Budget", Project: "Board"})
	venue, catering, budget := ts[0].ID, ts[1].ID, ts[2].ID
	link := func(p *core.Principal, a, b, kind string, remove bool) error {
		_, err := e.s.Link(e.ctx, p, core.LinkIn{Blocker: a, Blocked: b, Type: kind, Remove: remove})
		return err
	}
	see := func(p *core.Principal, id string) (titles string) {
		t.Helper()
		d, err := e.s.GetTask(e.ctx, p, core.TaskIDIn{ID: id})
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range d.Task.Related {
			titles += r.Title + ";"
		}
		return titles
	}
	for _, ab := range [][2]string{{catering, venue}, {venue, catering}, {venue, budget}} { // the same pair twice, either way round
		if err := link(joan, ab[0], ab[1], "related", false); err != nil {
			t.Fatal(err)
		}
	}
	if v, c := see(joan, venue), see(joan, catering); v != "Catering;Budget;" || c != "Venue;" {
		t.Fatalf("both ways: venue %q, catering %q", v, c)
	}
	// Neither waits on the other.
	d, _ := e.s.GetTask(e.ctx, joan, core.TaskIDIn{ID: catering})
	if !d.Task.Ready || len(d.Task.BlockedBy) != 0 {
		t.Fatalf("related became a dependency: %+v", d.Task)
	}
	n := 0
	for _, ev := range d.Events {
		if ev.Kind == "related" {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("%d related events for one link", n)
	}
	// A task in a project bob can't see isn't named, and he can't link to it.
	if v := see(bob, venue); v != "Catering;" {
		t.Fatalf("bob sees %q", v)
	}
	if err := link(bob, catering, budget, "related", false); !core.IsCode(err, core.ErrNotFound) {
		t.Fatalf("bob linked a hidden task: %v", err)
	}
	if err := link(joan, venue, venue, "related", false); !core.IsCode(err, core.ErrInvalid) {
		t.Fatalf("itself: %v", err)
	}
	if err := link(joan, venue, catering, "cousin", false); !core.IsCode(err, core.ErrInvalid) {
		t.Fatalf("unknown type: %v", err)
	}
	reader := e.agent(t, joan, "Reader", &core.Permissions{Projects: []string{"*"}, Actions: []string{core.ActRead}})
	if err := link(reader, venue, catering, "related", true); !core.IsCode(err, core.ErrForbidden) {
		t.Fatalf("read-only agent: %v", err)
	}
	for range 2 {
		if err := link(joan, venue, catering, "related", true); err != nil {
			t.Fatal(err)
		}
	}
	if v, c := see(joan, venue), see(joan, catering); v != "Budget;" || c != "" {
		t.Fatalf("removed: venue %q, catering %q", v, c)
	}
	if _, err := e.s.Trash(e.ctx, joan, core.TrashIn{ID: budget}); err != nil {
		t.Fatal(err)
	}
	if v := see(joan, venue); v != "" {
		t.Fatalf("trashed task still shown: %q", v)
	}
	// Dependencies work as before, with and without the type.
	if err := link(joan, venue, catering, "blocks", false); err != nil {
		t.Fatal(err)
	}
	if d, _ := e.s.GetTask(e.ctx, joan, core.TaskIDIn{ID: catering}); len(d.Task.BlockedBy) != 1 || d.Task.Related != nil && len(d.Task.Related) != 0 {
		t.Fatalf("blocks: %+v", d.Task)
	}
}
