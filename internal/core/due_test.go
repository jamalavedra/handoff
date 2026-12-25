package core_test

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/joalavedra/handoff/internal/core"
)

func TestSearchByDueDate(t *testing.T) {
	e := setup(t)
	acme := e.org(t, "acme")
	bot := e.agent(t, acme, "Bot", nil)
	// Counted from the server's own day, as the ranges are.
	now := time.Now().UTC()
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	day := func(n int) string { return today.AddDate(0, 0, n).Format("2006-01-02") }
	for n, title := range []string{"yesterday", "today", "tomorrow", "in two days"} {
		e.create(t, acme, core.NewTask{Title: title, Due: day(n - 1)})
	}
	e.create(t, acme, core.NewTask{Title: "undated"})
	due := func(r string) core.SearchTasksIn { return core.SearchTasksIn{DueRange: core.DueRange{Due: r}} }
	for want, in := range map[string]core.SearchTasksIn{
		"tomorrow, in two days": {DueAfter: day(0)},
		"today":                 {DueAfter: day(-1), DueBefore: day(1)},
		"":                      {DueAfter: day(2)},
		"yesterday, today":      due("today"),
		"tomorrow":              due("tomorrow"),
		"yesterday":             due("overdue"),
		"undated":               due("none"),
		"yesterday, today, tomorrow, in two days, undated": {},
		// The caller's own day, when theirs has already turned.
		"yesterday, today, tomorrow": {DueRange: core.DueRange{Due: "today", Today: day(1)}},
	} {
		out, err := e.s.SearchTasks(e.ctx, bot, in)
		got := []string{}
		for _, x := range out.Tasks {
			got = append(got, x.Title)
		}
		// They share a priority, so they come by due date.
		if err != nil || strings.Join(got, ", ") != want {
			t.Errorf("%+v: got %q, want %q (%v)", in, got, want, err)
		}
	}
	for _, in := range []core.SearchTasksIn{{DueAfter: "soon"}, due("week"), {DueRange: core.DueRange{Due: "this_week", WeekStart: "friday"}}} {
		if _, err := e.s.SearchTasks(e.ctx, bot, in); !core.IsCode(err, core.ErrInvalid) {
			t.Errorf("%+v accepted: %v", in, err)
		}
	}
}

func TestSidebarPages(t *testing.T) {
	e := setup(t)
	acme, globex := e.org(t, "acme"), e.org(t, "globex")
	bob := e.person(t, acme, "Bob")
	secret := e.project(t, acme, "Secret", "private")
	next := core.ViewConfig{Filter: core.ViewFilter{Due: []string{"next_week"}}}
	page := func(p *core.Principal, project, name string) core.ViewOut {
		t.Helper()
		v, err := e.s.SaveView(e.ctx, p, core.SaveViewIn{Project: project, Name: &name, Page: true, Config: &next})
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	mine := page(acme, "", "My next week")
	inProject := page(acme, "Secret", "Secret next week")
	if !mine.Page || mine.Shared || mine.ProjectID != "" || inProject.ProjectID != secret {
		t.Fatalf("saved: %+v %+v", mine, inProject)
	}
	names := func(p *core.Principal) []string {
		out, err := e.s.ListViews(e.ctx, p, core.ListViewsIn{})
		if err != nil {
			t.Fatal(err)
		}
		ns := []string{}
		for _, v := range out.Views {
			if !v.Page || !slices.Equal(v.Config.Filter.Due, []string{"next_week"}) {
				t.Errorf("listed as %+v", v)
			}
			ns = append(ns, v.Name)
		}
		slices.Sort(ns)
		return ns
	}
	// It's the member's, wherever they sign in, and nobody else's.
	if got := names(acme); !slices.Equal(got, []string{"My next week", "Secret next week"}) {
		t.Fatalf("pages: %v", got)
	}
	for _, p := range []*core.Principal{bob, globex} {
		if got := names(p); len(got) != 0 {
			t.Errorf("%s sees %v", p.Member.Name, got)
		}
		if _, err := e.s.SaveView(e.ctx, p, core.SaveViewIn{ID: mine.ID, Name: ptr("X")}); !core.IsCode(err, core.ErrNotFound) {
			t.Errorf("%s renamed it: %v", p.Member.Name, err)
		}
		if _, err := e.s.DeleteView(e.ctx, p, core.ViewIDIn{ID: mine.ID}); !core.IsCode(err, core.ErrNotFound) {
			t.Errorf("%s deleted it: %v", p.Member.Name, err)
		}
	}
	if _, err := e.s.SaveView(e.ctx, bob, core.SaveViewIn{Project: secret, Name: ptr("X"), Page: true}); !core.IsCode(err, core.ErrNotFound) {
		t.Errorf("a page of a project they can't see: %v", err)
	}
	// Renaming keeps it a page; a page can't be shared.
	if v, err := e.s.SaveView(e.ctx, acme, core.SaveViewIn{ID: mine.ID, Name: ptr("Soon")}); err != nil || !v.Page || v.Name != "Soon" {
		t.Errorf("rename: %+v %v", v, err)
	}
	if _, err := e.s.SaveView(e.ctx, acme, core.SaveViewIn{ID: mine.ID, Shared: ptr(true)}); !core.IsCode(err, core.ErrInvalid) {
		t.Errorf("shared a page: %v", err)
	}
	if _, err := e.s.SaveView(e.ctx, acme, core.SaveViewIn{Name: ptr("Nowhere")}); !core.IsCode(err, core.ErrInvalid) {
		t.Errorf("a view that isn't a page needs a project: %v", err)
	}
	if _, err := e.s.DeleteView(e.ctx, acme, core.ViewIDIn{ID: mine.ID}); err != nil || !slices.Equal(names(acme), []string{"Secret next week"}) {
		t.Errorf("delete: %v %v", err, names(acme))
	}
}
