package core_test

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/joalavedra/handoff/internal/core"
)

// layout is a sidebar by names: "pins: A | Clients: B, C | Projects: Inbox".
func layout(t *testing.T, e *env, p *core.Principal) string {
	t.Helper()
	sb, err := e.s.GetSidebar(e.ctx, p, struct{}{})
	if err != nil {
		t.Fatal(err)
	}
	ps, err := e.s.ListProjects(e.ctx, p, struct{}{})
	if err != nil {
		t.Fatal(err)
	}
	names := func(items []core.SidebarItem) string {
		var out []string
		for _, it := range items {
			i := slices.IndexFunc(ps.Projects, func(p core.ProjectOut) bool { return p.ID == it.ID })
			if i < 0 {
				t.Fatalf("sidebar has %q, which list_projects doesn't", it.ID)
			}
			out = append(out, ps.Projects[i].Name)
		}
		return strings.Join(out, ", ")
	}
	out := []string{"pins: " + names(sb.Pins)}
	for _, s := range sb.Sections {
		out = append(out, s.Name+": "+names(s.Items))
	}
	return strings.Join(out, " | ")
}

func TestSidebar(t *testing.T) {
	e := setup(t)
	joan := e.org(t, "acme")
	bob := e.person(t, joan, "bob@acme.test", "Bob")
	item := map[string]core.SidebarItem{}
	for _, n := range []string{"Acme Ltd", "Beta", "Gamma"} {
		p, err := e.s.CreateProject(e.ctx, joan, core.CreateProjectIn{Name: n})
		if err != nil {
			t.Fatal(err)
		}
		item[n] = core.SidebarItem{Kind: "project", ID: p.ID}
	}
	const plain = "pins:  | Projects: Inbox, Acme Ltd, Beta, Gamma"
	if got := layout(t, e, joan); got != plain {
		t.Fatalf("untouched: %s", got)
	}
	set := func(p *core.Principal, sb core.Sidebar) core.Sidebar {
		t.Helper()
		out, err := e.s.SetSidebar(e.ctx, p, sb)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	projects := core.SidebarSection{ID: "projects", Collapsed: true}
	clients := core.SidebarSection{ID: "s1", Name: " Clients ", Items: []core.SidebarItem{item["Gamma"], item["Acme Ltd"]}}
	saved := set(joan, core.Sidebar{Pins: []core.SidebarItem{item["Beta"], item["Gamma"]}, Sections: []core.SidebarSection{clients, projects}})
	if got := layout(t, e, joan); got != "pins: Beta, Gamma | Clients: Gamma, Acme Ltd | Projects: Inbox, Beta" {
		t.Fatalf("arranged: %s", got)
	}
	if !saved.Sections[1].Collapsed || saved.Sections[0].Collapsed {
		t.Fatalf("folding: %+v", saved.Sections)
	}
	// Reading it back gives what saving returned, and saving that again changes nothing.
	if again := set(joan, saved); !reflect.DeepEqual(again, saved) {
		t.Fatalf("round trip:\n%+v\n%+v", saved, again)
	}
	// Pickers follow it; it's each member's own.
	ps, _ := e.s.ListProjects(e.ctx, joan, struct{}{})
	var order []string
	for _, p := range ps.Projects {
		order = append(order, p.Name)
	}
	if !slices.Equal(order, []string{"Beta", "Gamma", "Acme Ltd", "Inbox"}) {
		t.Fatalf("list_projects: %q", order)
	}
	if got := layout(t, e, bob); got != plain {
		t.Fatalf("bob sees joan's arrangement: %s", got)
	}
	set(bob, core.Sidebar{Pins: []core.SidebarItem{item["Acme Ltd"]}})
	if got := layout(t, e, joan); !strings.HasPrefix(got, "pins: Beta, Gamma") {
		t.Fatalf("bob changed joan's: %s", got)
	}
	// Deleting a section gives its projects back.
	set(joan, core.Sidebar{Pins: []core.SidebarItem{item["Beta"]}, Sections: []core.SidebarSection{projects}})
	if got := layout(t, e, joan); got != "pins: Beta | Projects: Inbox, Acme Ltd, Beta, Gamma" {
		t.Fatalf("section deleted: %s", got)
	}

	for name, bad := range map[string]core.Sidebar{
		"no name":        {Sections: []core.SidebarSection{{ID: "x", Name: "  "}}},
		"long name":      {Sections: []core.SidebarSection{{ID: "x", Name: strings.Repeat("n", 81)}}},
		"no id":          {Sections: []core.SidebarSection{{Name: "x"}}},
		"same id twice":  {Sections: []core.SidebarSection{{ID: "x", Name: "x"}, {ID: "x", Name: "y"}}},
		"too many":       {Sections: make([]core.SidebarSection, 51)},
		"unknown kind":   {Pins: []core.SidebarItem{{Kind: "planet", ID: "mars"}}},
		"unknown inside": {Sections: []core.SidebarSection{{ID: "x", Name: "x", Items: []core.SidebarItem{{Kind: "", ID: "mars"}}}}},
	} {
		if _, err := e.s.SetSidebar(e.ctx, joan, bad); !core.IsCode(err, core.ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if got := layout(t, e, joan); !strings.HasPrefix(got, "pins: Beta |") {
		t.Fatalf("a refused layout stuck: %s", got)
	}
}

func TestSidebarDropsWhatYouCantSee(t *testing.T) {
	e := setup(t)
	joan := e.org(t, "acme")
	bob := e.person(t, joan, "bob@acme.test", "Bob")
	eve := e.person(t, joan, "eve@acme.test", "Eve")
	board, err := e.s.CreateProject(e.ctx, joan, core.CreateProjectIn{Name: "Board", Visibility: "private", Members: []string{"Bob"}})
	if err != nil {
		t.Fatal(err)
	}
	it := core.SidebarItem{Kind: "project", ID: board.ID}
	both := core.Sidebar{Pins: []core.SidebarItem{it, {Kind: "project", ID: "gone"}},
		Sections: []core.SidebarSection{{ID: "s", Name: "Mine", Items: []core.SidebarItem{it}}}}
	if _, err := e.s.SetSidebar(e.ctx, bob, both); err != nil {
		t.Fatal(err)
	}
	if got := layout(t, e, bob); got != "pins: Board | Mine: Board | Projects: Inbox" {
		t.Fatalf("bob: %s", got)
	}
	if out, err := e.s.SetSidebar(e.ctx, eve, both); err != nil || len(out.Pins) != 0 || len(out.Sections[0].Items) != 0 {
		t.Fatalf("eve pinned a hidden project: %+v %v", out, err)
	}
	e.exec(t, joan, `DELETE FROM project_members WHERE member_id = $1`, bob.Member.ID)
	if got := layout(t, e, bob); got != "pins:  | Mine:  | Projects: Inbox" {
		t.Fatalf("access taken away: %s", got)
	}
	bot := e.agent(t, joan, "Bot", nil)
	if ps, err := e.s.ListProjects(e.ctx, bot, struct{}{}); err != nil || len(ps.Projects) != 2 {
		t.Fatalf("agents still list projects: %+v %v", ps, err)
	}
}
