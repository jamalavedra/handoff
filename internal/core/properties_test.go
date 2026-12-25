package core_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/joalavedra/handoff/internal/core"
)

// person adds a non-admin member to p's workspace.
func (e *env) person(t *testing.T, p *core.Principal, name string) *core.Principal {
	t.Helper()
	email := strings.ToLower(name) + "@" + p.Org.Slug + ".test"
	if _, err := e.s.Invite(e.ctx, p, core.InviteIn{Email: email, Name: name}); err != nil {
		t.Fatal(err)
	}
	m, err := e.s.MemberForLogin(e.ctx, p.Org, email, name)
	if err != nil {
		t.Fatal(err)
	}
	mp, err := e.s.Principal(e.ctx, p.Org, m.ID, "web")
	if err != nil {
		t.Fatal(err)
	}
	return mp
}

func (e *env) project(t *testing.T, p *core.Principal, name, visibility string) string {
	t.Helper()
	pr, err := e.s.CreateProject(e.ctx, p, core.CreateProjectIn{Name: name, Visibility: visibility})
	if err != nil {
		t.Fatal(err)
	}
	return pr.ID
}

func (e *env) property(t *testing.T, p *core.Principal, project, name, typ string, options ...string) core.PropertyOut {
	t.Helper()
	out, err := e.s.CreateProperty(e.ctx, p, core.CreatePropertyIn{Project: project, Name: name, Type: typ, Options: options})
	if err != nil {
		t.Fatal(err)
	}
	return out.Properties[len(out.Properties)-1]
}

func (e *env) set(p *core.Principal, id string, props map[string]any) (core.TaskOut, error) {
	r, err := e.s.UpdateTask(e.ctx, p, core.UpdateTaskIn{ID: id, Props: props})
	return r.Task, err
}

func propNames(ds []core.PropertyOut) string {
	out := []string{}
	for _, d := range ds {
		out = append(out, d.Name)
	}
	return strings.Join(out, " ")
}

func asJSON(v any) string { b, _ := json.Marshal(v); return string(b) }

func TestPropertyDefinitions(t *testing.T) {
	e := setup(t)
	acme := e.org(t, "acme")
	inv := e.project(t, acme, "Investors", "company")
	stage := e.property(t, acme, "Investors", " Stage ", "select", "Lead", "lead", " ", "Won")
	if stage.Name != "Stage" || !slices.Equal(stage.Options, []string{"Lead", "Won"}) {
		t.Fatalf("created: %+v", stage)
	}
	owner := e.property(t, acme, inv, "Owner", "person")
	e.property(t, acme, inv, "Next call", "date")

	for name, in := range map[string]core.CreatePropertyIn{
		"same name":         {Project: inv, Name: "STAGE", Type: "text"},
		"no name":           {Project: inv, Name: " ", Type: "text"},
		"long name":         {Project: inv, Name: strings.Repeat("x", 61), Type: "text"},
		"unknown type":      {Project: inv, Name: "Formula", Type: "formula"},
		"options on a text": {Project: inv, Name: "Site", Type: "text", Options: []string{"a"}},
		"no project":        {Name: "Site", Type: "text"},
		"unknown project":   {Project: "Nope", Name: "Site", Type: "text"},
	} {
		if _, err := e.s.CreateProperty(e.ctx, acme, in); err == nil {
			t.Errorf("%s accepted", name)
		}
	}

	// Rename and reorder; the values follow, as they're kept by id.
	task := e.create(t, acme, core.NewTask{Title: "Ann Capital", Project: inv, Props: map[string]any{"stage": "won"}})[0]
	zero, name := 0, "Lead owner"
	out, err := e.s.UpdateProperty(e.ctx, acme, core.UpdatePropertyIn{ID: owner.ID, Name: &name, Position: &zero})
	if err != nil || propNames(out.Properties) != "Lead owner Stage Next call" {
		t.Fatalf("rename and move: %+v %v", out, err)
	}
	pipeline := "Pipeline"
	if _, err := e.s.UpdateProperty(e.ctx, acme, core.UpdatePropertyIn{ID: stage.ID, Name: &pipeline, AddOption: "Lost"}); err != nil {
		t.Fatal(err)
	}
	got, err := e.s.GetTask(e.ctx, acme, core.TaskIDIn{ID: task.ID})
	if err != nil || asJSON(got.Task.Props) != `{"Pipeline":"Won"}` {
		t.Fatalf("after rename: %v %v", got.Task.Props, err)
	}
	// An option in use can't go; an unused one can, and adding one that's there changes nothing.
	if _, err := e.s.UpdateProperty(e.ctx, acme, core.UpdatePropertyIn{ID: stage.ID, Options: []string{"Lead"}}); !core.IsCode(err, core.ErrConflict) {
		t.Fatalf("option in use removed: %v", err)
	}
	out, err = e.s.UpdateProperty(e.ctx, acme, core.UpdatePropertyIn{ID: stage.ID, Options: []string{"Won", "Lost"}, AddOption: "won"})
	if err != nil || !slices.Equal(out.Properties[1].Options, []string{"Won", "Lost"}) {
		t.Fatalf("options: %+v %v", out, err)
	}

	// Agents learn the schema from list_projects and get_context, but only people change it.
	bot := e.agent(t, acme, "Bot", nil)
	ctx, err := e.s.GetContext(e.ctx, bot, struct{}{})
	if err != nil || propNames(ctx.Projects[len(ctx.Projects)-1].Properties) != "Lead owner Pipeline Next call" {
		t.Fatalf("get_context: %+v %v", ctx.Projects, err)
	}
	if _, err := e.s.CreateProperty(e.ctx, bot, core.CreatePropertyIn{Project: inv, Name: "X", Type: "text"}); !core.IsCode(err, core.ErrForbidden) {
		t.Fatalf("agent added a property: %v", err)
	}
	if _, err := e.s.DeleteProperty(e.ctx, bot, core.PropertyIDIn{ID: stage.ID}); !core.IsCode(err, core.ErrForbidden) {
		t.Fatalf("agent deleted a property: %v", err)
	}

	// Deleting one takes its values with it.
	if out, err = e.s.DeleteProperty(e.ctx, acme, core.PropertyIDIn{ID: stage.ID}); err != nil || propNames(out.Properties) != "Lead owner Next call" {
		t.Fatalf("delete: %+v %v", out, err)
	}
	if got, _ = e.s.GetTask(e.ctx, acme, core.TaskIDIn{ID: task.ID}); len(got.Task.Props) != 0 {
		t.Fatalf("value outlived its property: %v", got.Task.Props)
	}
	if _, err := e.s.DeleteProperty(e.ctx, acme, core.PropertyIDIn{ID: stage.ID}); !core.IsCode(err, core.ErrNotFound) {
		t.Fatalf("deleted twice: %v", err)
	}
}

func TestPropertiesOfAProjectYouCannotSee(t *testing.T) {
	e := setup(t)
	acme, globex := e.org(t, "acme"), e.org(t, "globex")
	bob := e.person(t, acme, "Bob")
	secret := e.project(t, acme, "Secret", "private")
	d := e.property(t, acme, secret, "Codename", "text")
	view, err := e.s.SaveView(e.ctx, acme, core.SaveViewIn{Project: secret, Name: ptr("Hush"), Shared: ptr(true)})
	if err != nil {
		t.Fatal(err)
	}
	for who, p := range map[string]*core.Principal{"a member outside the project": bob, "another workspace": globex} {
		if _, err := e.s.CreateProperty(e.ctx, p, core.CreatePropertyIn{Project: secret, Name: "X", Type: "text"}); !core.IsCode(err, core.ErrNotFound) {
			t.Errorf("%s created a property: %v", who, err)
		}
		if _, err := e.s.UpdateProperty(e.ctx, p, core.UpdatePropertyIn{ID: d.ID, Name: ptr("X")}); !core.IsCode(err, core.ErrNotFound) {
			t.Errorf("%s renamed a property: %v", who, err)
		}
		if _, err := e.s.DeleteProperty(e.ctx, p, core.PropertyIDIn{ID: d.ID}); !core.IsCode(err, core.ErrNotFound) {
			t.Errorf("%s deleted a property: %v", who, err)
		}
		if out, err := e.s.ListViews(e.ctx, p, core.ListViewsIn{}); err != nil || len(out.Views) != 0 {
			t.Errorf("%s lists its views: %+v %v", who, out, err)
		}
		if _, err := e.s.SaveView(e.ctx, p, core.SaveViewIn{ID: view.ID, Name: ptr("X")}); !core.IsCode(err, core.ErrNotFound) {
			t.Errorf("%s changed a view: %v", who, err)
		}
		if _, err := e.s.SaveView(e.ctx, p, core.SaveViewIn{Project: secret, Name: ptr("X")}); !core.IsCode(err, core.ErrNotFound) {
			t.Errorf("%s made a view: %v", who, err)
		}
		if _, err := e.s.DeleteView(e.ctx, p, core.ViewIDIn{ID: view.ID}); !core.IsCode(err, core.ErrNotFound) {
			t.Errorf("%s deleted a view: %v", who, err)
		}
		// Nor do the names show in the workspace's activity.
		act, err := e.s.Activity(e.ctx, p, core.ActivityIn{})
		if s := asJSON(act); err != nil || strings.Contains(s, "Codename") || strings.Contains(s, "Hush") {
			t.Errorf("%s reads it in activity: %s %v", who, s, err)
		}
	}
	if act, err := e.s.Activity(e.ctx, acme, core.ActivityIn{}); err != nil || !strings.Contains(asJSON(act), "Codename") {
		t.Fatalf("its own members don't: %+v %v", act, err)
	}
	// The tables themselves are closed without a workspace.
	for _, table := range []string{"property_defs", "views"} {
		var n int
		if err := e.s.DB.Pool.QueryRow(e.ctx, `SELECT count(*) FROM `+table).Scan(&n); err != nil || n != 0 {
			t.Errorf("unscoped query saw %d %s (%v)", n, table, err)
		}
	}
}

func TestPropertyValues(t *testing.T) {
	e := setup(t)
	acme, globex := e.org(t, "acme"), e.org(t, "globex")
	bot := e.agent(t, acme, "Bot", nil)
	inv := e.project(t, acme, "Investors", "company")
	for _, d := range [][]string{{"Stage", "select", "Lead", "Won"}, {"Tags", "multi_select", "EU", "US"}, {"Owner", "person"}, {"Call", "date"}, {"Site", "text"}, {"Check", "number"}} {
		e.property(t, acme, inv, d[0], d[1], d[2:]...)
	}
	task := e.create(t, bot, core.NewTask{Title: "Ann Capital", Project: "Investors", Props: map[string]any{"Stage": "lead", "Owner": "owner", "Call": ""}})[0]
	admin := asJSON(core.MemberRef{ID: acme.Member.ID, Name: acme.Member.Name, Kind: "human"})
	if got := asJSON(task.Props); got != `{"Owner":`+admin+`,"Stage":"Lead"}` {
		t.Fatalf("created with %s", got)
	}

	for name, props := range map[string]map[string]any{
		"an unknown option":            {"Stage": "Closed"},
		"an option that isn't text":    {"Stage": 3.0},
		"an unknown option in a list":  {"Tags": []any{"EU", "Mars"}},
		"an unknown member":            {"Owner": "nobody"},
		"another workspace's member":   {"Owner": globex.Member.ID},
		"a person that isn't text":     {"Owner": true},
		"a bad date":                   {"Call": "2026-02-30"},
		"a date with a time":           {"Call": "2026-02-03T10:00:00Z"},
		"text for a number":            {"Check": "a lot"},
		"a number for a text":          {"Site": 3.0},
		"a text that's too long":       {"Site": strings.Repeat("x", 2001)},
		"a property it doesn't have":   {"Mood": "good"},
		"a good value with a bad one":  {"Stage": "Won", "Call": "soon"},
		"a list for a single property": {"Stage": []any{"Lead"}},
	} {
		if _, err := e.set(bot, task.ID, props); !core.IsCode(err, core.ErrInvalid) && !core.IsCode(err, core.ErrNotFound) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := e.s.CreateTasks(e.ctx, acme, core.CreateTasksIn{Tasks: []core.NewTask{{Title: "x", Project: inv, Props: map[string]any{"Stage": "Closed"}}}}); !core.IsCode(err, core.ErrInvalid) {
		t.Errorf("created with an unknown option: %v", err)
	}
	if _, err := e.s.CreateTasks(e.ctx, acme, core.CreateTasksIn{Tasks: []core.NewTask{{Title: "x", Props: map[string]any{"Stage": "Lead"}}}}); err == nil || !strings.Contains(err.Error(), "it has none") {
		t.Errorf("a property of another project: %v", err)
	}

	// Setting some leaves the others.
	got, err := e.set(bot, task.ID, map[string]any{"Tags": []any{"us", "EU", "US"}, "Check": 25000.5, "Site": " ann.vc ", "Call": "2026-10-30"})
	if want := `{"Call":"2026-10-30","Check":25000.5,"Owner":` + admin + `,"Site":"ann.vc","Stage":"Lead","Tags":["US","EU"]}`; err != nil || asJSON(got.Props) != want {
		t.Fatalf("set: %s %v", asJSON(got.Props), err)
	}
	// null, an empty string or an empty list clears.
	if got, err = e.set(bot, task.ID, map[string]any{"Tags": []any{}, "Check": nil, "Site": "", "Owner": nil}); err != nil || asJSON(got.Props) != `{"Call":"2026-10-30","Stage":"Lead"}` {
		t.Fatalf("clear: %s %v", asJSON(got.Props), err)
	}

	// An agent that may only read can't set them.
	reader := e.agent(t, acme, "Reader", &core.Permissions{Projects: []string{"*"}, Actions: []string{"read"}})
	if _, err := e.set(reader, task.ID, map[string]any{"Stage": "Won"}); !core.IsCode(err, core.ErrForbidden) {
		t.Fatalf("a read-only agent set a property: %v", err)
	}
}

func TestPropertyHistoryAndRevert(t *testing.T) {
	e := setup(t)
	acme := e.org(t, "acme")
	inv := e.project(t, acme, "Investors", "company")
	stage := e.property(t, acme, inv, "Stage", "select", "Lead", "Won", "Lost")
	e.property(t, acme, inv, "Tags", "multi_select", "EU", "US")
	task := e.create(t, acme, core.NewTask{Title: "Ann", Project: inv, Props: map[string]any{"Stage": "Lead", "Tags": []any{"EU"}}})[0]
	last := func() core.EventOut {
		d, err := e.s.GetTask(e.ctx, acme, core.TaskIDIn{ID: task.ID})
		if err != nil {
			t.Fatal(err)
		}
		return d.Events[len(d.Events)-1]
	}
	// The same tags again are no change; only what changed is recorded, with its old value.
	if _, err := e.set(acme, task.ID, map[string]any{"Stage": "Won", "Tags": []any{"EU"}}); err != nil {
		t.Fatal(err)
	}
	won := last()
	if want := fmt.Sprintf(`[{"from":"Lead","id":%q,"name":"Stage","to":"Won","type":"select"}]`, stage.ID); asJSON(won.Data["props"]) != want {
		t.Fatalf("event: %s", asJSON(won.Data))
	}
	if _, err := e.set(acme, task.ID, map[string]any{"Tags": nil}); err != nil {
		t.Fatal(err)
	}
	cleared := last()
	// Undoing one change leaves the other.
	r, err := e.s.RevertChange(e.ctx, acme, core.RevertChangeIn{EventID: won.ID})
	if err != nil || asJSON(r.Task.Props) != `{"Stage":"Lead"}` || !slices.Equal(r.Reverted, []string{"props"}) {
		t.Fatalf("revert: %+v %v", r, err)
	}
	if _, err := e.s.RevertChange(e.ctx, acme, core.RevertChangeIn{EventID: won.ID}); !core.IsCode(err, core.ErrConflict) {
		t.Fatalf("reverted a change that's gone: %v", err)
	}
	if r, err = e.s.RevertChange(e.ctx, acme, core.RevertChangeIn{EventID: cleared.ID}); err != nil || asJSON(r.Task.Props) != `{"Stage":"Lead","Tags":["EU"]}` {
		t.Fatalf("revert a clear: %+v %v", r, err)
	}
	if _, err := e.set(acme, task.ID, map[string]any{"Stage": "Lost"}); err != nil {
		t.Fatal(err)
	}
	lost := last()

	// Moved away, its values don't show (nor can they be reverted there); moved back, they're all there.
	other := e.project(t, acme, "Other", "company")
	mv, err := e.s.UpdateTask(e.ctx, acme, core.UpdateTaskIn{ID: task.ID, Project: other})
	if err != nil || len(mv.Task.Props) != 0 {
		t.Fatalf("moved: %+v %v", mv.Task.Props, err)
	}
	moved := last()
	if _, err := e.s.RevertChange(e.ctx, acme, core.RevertChangeIn{EventID: lost.ID}); !core.IsCode(err, core.ErrConflict) {
		t.Fatalf("reverted a property its project doesn't have: %v", err)
	}
	if r, err = e.s.RevertChange(e.ctx, acme, core.RevertChangeIn{EventID: moved.ID}); err != nil || asJSON(r.Task.Props) != `{"Stage":"Lost","Tags":["EU"]}` {
		t.Fatalf("moved back: %+v %v", r, err)
	}
}

func TestPropertiesCarryToTheNextOccurrence(t *testing.T) {
	e := setup(t)
	acme := e.org(t, "acme")
	bob := e.person(t, acme, "Bob")
	inv := e.project(t, acme, "Investors", "company")
	e.property(t, acme, inv, "Owner", "person")
	task := e.create(t, acme, core.NewTask{Title: "Monthly update", Project: inv, Repeat: "monthly", Due: "2099-01-31", Props: map[string]any{"Owner": bob.Member.ID}})[0]
	// Someone who left can't be picked any more, but that doesn't stop the series.
	if _, err := e.s.UpdateMember(e.ctx, acme, core.UpdateMemberIn{ID: bob.Member.ID, Remove: true}); err != nil {
		t.Fatal(err)
	}
	out, err := e.s.CloseTask(e.ctx, acme, core.CloseTaskIn{ID: task.ID})
	if err != nil || out.Next == nil || !strings.Contains(asJSON(out.Next.Props), bob.Member.ID) {
		t.Fatalf("next: %+v %v", out.Next, err)
	}
}

func TestSearchByProperty(t *testing.T) {
	e := setup(t)
	acme := e.org(t, "acme")
	bot := e.agent(t, acme, "Bot", nil)
	inv := e.project(t, acme, "Investors", "company")
	for _, d := range [][]string{{"Stage", "select", "Lead", "Won", "Lost"}, {"Tags", "multi_select", "EU", "US"}, {"Owner", "person"}, {"Call", "date"}, {"Site", "text"}, {"Check", "number"}} {
		e.property(t, acme, inv, d[0], d[1], d[2:]...)
	}
	e.create(t, acme,
		core.NewTask{Title: "a", Project: inv, Props: map[string]any{"Stage": "Lead", "Tags": []any{"EU", "US"}, "Owner": "me", "Call": "2026-10-30"}},
		core.NewTask{Title: "b", Project: inv, Props: map[string]any{"Stage": "Won", "Tags": []any{"US"}, "Site": "Example.com", "Check": 5.0}},
		core.NewTask{Title: "c", Project: inv},
		core.NewTask{Title: "d"},
	)
	for want, props := range map[string]map[string]any{
		"a":     {"stage": "lead"},
		"a b":   {"Stage": []any{"Lead", "Won"}},
		"a b ":  {"Tags": "US"},
		"b":     {"Tags": "US", "Stage": "Won"},
		"a ":    {"Owner": "Admin acme"},
		"a  ":   {"Call": "2026-10-30"},
		"b ":    {"Site": "example"},
		"b  ":   {"Check": 5.0},
		"c":     {"Stage": nil},
		"a c":   {"Stage": []any{"", "Lead"}},
		"":      {"Stage": "Lost"},
		"a b c": {},
	} {
		out, err := e.s.SearchTasks(e.ctx, bot, core.SearchTasksIn{Project: "Investors", Props: props})
		got := []string{}
		for _, x := range out.Tasks {
			got = append(got, x.Title)
		}
		slices.Sort(got)
		if err != nil || strings.Join(got, " ") != strings.TrimSpace(want) {
			t.Errorf("%v: got %v, want %q (%v)", props, got, want, err)
		}
	}
	for name, in := range map[string]core.SearchTasksIn{
		"no project":          {Props: map[string]any{"Stage": "Lead"}},
		"an unknown option":   {Project: inv, Props: map[string]any{"Stage": "Nope"}},
		"an unknown property": {Project: inv, Props: map[string]any{"Mood": "good"}},
		"an empty list":       {Project: inv, Props: map[string]any{"Stage": []any{}}},
	} {
		if _, err := e.s.SearchTasks(e.ctx, bot, in); !core.IsCode(err, core.ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestViewsSharedAndPersonal(t *testing.T) {
	e := setup(t)
	acme := e.org(t, "acme")
	bob := e.person(t, acme, "Bob")
	inv := e.project(t, acme, "Investors", "company")
	stage := e.property(t, acme, inv, "Stage", "select", "Lead", "Won")
	names := func(p *core.Principal) string {
		out, err := e.s.ListViews(e.ctx, p, core.ListViewsIn{Project: "Investors"})
		if err != nil {
			t.Fatal(err)
		}
		ns := []string{}
		for _, v := range out.Views {
			ns = append(ns, v.Name)
		}
		return strings.Join(ns, " ")
	}
	cfg := core.ViewConfig{Layout: "board", GroupBy: stage.ID, Sort: "due", Visible: []string{stage.ID, "due"}, Columns: []string{"Won", "Lead"},
		Filter: core.ViewFilter{Status: []string{"open"}, Priority: []int{0, 1}, Due: []string{"overdue"}, Props: map[string][]string{stage.ID: {"Lead", ""}}}, ShowDone: true}
	mine, err := e.s.SaveView(e.ctx, acme, core.SaveViewIn{Project: inv, Name: ptr("Pipeline"), Config: &cfg})
	if err != nil || mine.Shared {
		t.Fatalf("save: %+v %v", mine, err)
	}
	plain, err := e.s.SaveView(e.ctx, bob, core.SaveViewIn{Project: inv, Name: ptr("Plain")})
	if err != nil || plain.Config.Layout != "list" || plain.Config.Visible != nil {
		t.Fatalf("defaults: %+v %v", plain, err)
	}
	// Hiding every property isn't the same as never choosing.
	if plain, err = e.s.SaveView(e.ctx, bob, core.SaveViewIn{ID: plain.ID, Config: &core.ViewConfig{Visible: []string{}}}); err != nil {
		t.Fatal(err)
	}
	if out, err := e.s.ListViews(e.ctx, bob, core.ListViewsIn{}); err != nil || !strings.Contains(asJSON(out), `"visible":[]`) {
		t.Fatalf("nothing visible: %s %v", asJSON(out), err)
	}
	// Someone's own view is theirs alone, whoever asks, admins included.
	if names(acme) != "Pipeline" || names(bob) != "Plain" {
		t.Fatalf("personal views: %q %q", names(acme), names(bob))
	}
	if _, err := e.s.SaveView(e.ctx, acme, core.SaveViewIn{ID: plain.ID, Name: ptr("X")}); !core.IsCode(err, core.ErrNotFound) {
		t.Fatalf("renamed someone else's view: %v", err)
	}
	if _, err := e.s.DeleteView(e.ctx, acme, core.ViewIDIn{ID: plain.ID}); !core.IsCode(err, core.ErrNotFound) {
		t.Fatalf("deleted someone else's view: %v", err)
	}
	if act, _ := e.s.Activity(e.ctx, bob, core.ActivityIn{}); strings.Contains(asJSON(act), "Pipeline") {
		t.Fatal("a personal view shows in the activity")
	}

	// Saved for everyone, the other member gets it as it was saved.
	if _, err := e.s.SaveView(e.ctx, acme, core.SaveViewIn{ID: mine.ID, Shared: ptr(true)}); err != nil {
		t.Fatal(err)
	}
	out, err := e.s.ListViews(e.ctx, bob, core.ListViewsIn{})
	if err != nil || len(out.Views) != 2 || !out.Views[0].Shared || asJSON(out.Views[0].Config) != asJSON(cfg) {
		t.Fatalf("shared view: %s %v", asJSON(out), err)
	}
	// They can rename it, which keeps how it looks, but not take it for themselves.
	re, err := e.s.SaveView(e.ctx, bob, core.SaveViewIn{ID: mine.ID, Name: ptr("Deals")})
	if err != nil || !re.Shared || asJSON(re.Config) != asJSON(cfg) || names(acme) != "Deals" {
		t.Fatalf("rename: %+v %v", re, err)
	}
	if _, err := e.s.SaveView(e.ctx, bob, core.SaveViewIn{ID: mine.ID, Shared: ptr(false)}); !core.IsCode(err, core.ErrInvalid) {
		t.Fatalf("took a shared view: %v", err)
	}

	for name, c := range map[string]core.ViewConfig{
		"layout":   {Layout: "gantt"},
		"sort":     {Sort: "random"},
		"status":   {Filter: core.ViewFilter{Status: []string{"nope"}}},
		"priority": {Filter: core.ViewFilter{Priority: []int{5}}},
		"due":      {Filter: core.ViewFilter{Due: []string{"someday"}}},
		"size":     {Columns: slices.Repeat([]string{"xxxxxxxxxx"}, 2000)},
	} {
		if _, err := e.s.SaveView(e.ctx, acme, core.SaveViewIn{Project: inv, Name: ptr("Bad"), Config: &c}); !core.IsCode(err, core.ErrInvalid) {
			t.Errorf("bad %s: %v", name, err)
		}
	}
	if _, err := e.s.SaveView(e.ctx, acme, core.SaveViewIn{Project: inv, Name: ptr(" ")}); !core.IsCode(err, core.ErrInvalid) {
		t.Errorf("no name: %v", err)
	}
	if _, err := e.s.SaveView(e.ctx, acme, core.SaveViewIn{Name: ptr("Nowhere")}); !core.IsCode(err, core.ErrInvalid) {
		t.Errorf("no project: %v", err)
	}
	bot := e.agent(t, acme, "Bot", nil)
	if _, err := e.s.SaveView(e.ctx, bot, core.SaveViewIn{ID: mine.ID, Name: ptr("X")}); !core.IsCode(err, core.ErrForbidden) {
		t.Errorf("an agent changed a view: %v", err)
	}
	if _, err := e.s.DeleteView(e.ctx, bob, core.ViewIDIn{ID: mine.ID}); err != nil || names(acme) != "" {
		t.Errorf("delete: %v, left %q", err, names(acme))
	}
}

func TestTriageFillsProperties(t *testing.T) {
	var auth atomic.Value
	srv := fakeModel(t, http.StatusOK, map[string]any{"title": "Call Ann about the round", "project": "Investors",
		"props": map[string]any{"Stage": "Won", "Owner": "Admin tri", "Tags": []string{"EU"}, "Call": "someday", "Mood": "good", "Site": nil}}, &auth)
	e := triageEnv(t, srv)
	admin := e.org(t, "tri")
	e.agent(t, admin, "Acme Bot", nil)
	inv := e.project(t, admin, "Investors", "company")
	for _, d := range [][]string{{"Stage", "select", "Lead", "Won"}, {"Tags", "multi_select", "EU"}, {"Owner", "person"}, {"Call", "date"}, {"Site", "text"}} {
		e.property(t, admin, inv, d[0], d[1], d[2:]...)
	}
	if _, err := e.s.SetTriage(e.ctx, admin, core.SetTriageIn{Agent: "Acme Bot", BaseURL: srv.URL + "/v1", Model: "m", Credential: "k"}); err != nil {
		t.Fatal(err)
	}
	owner := asJSON(core.MemberRef{ID: admin.Member.ID, Name: admin.Member.Name, Kind: "human"})

	// What someone set stays; what's unknown or invalid is left out.
	set := e.create(t, admin, core.NewTask{Title: "call ann about the round", Project: inv, Props: map[string]any{"Stage": "Lead"}})[0]
	d := waitTriage(t, e, admin, set.ID)
	if got := asJSON(d.Task.Props); d.Task.Triage != "done" || got != `{"Owner":`+owner+`,"Stage":"Lead","Tags":["EU"]}` {
		t.Fatalf("triaged: %s %q", got, d.Task.TriageError)
	}
	if req := lastModelRequest.Load().(string); !strings.Contains(req, "Stage (select, one of: Lead, Won)") || !strings.Contains(req, "Already set, leave these out: Stage") {
		t.Fatalf("the model wasn't told the properties: %s", req)
	}
	if note := d.Comments[0].Body; !strings.Contains(note, "set Tags to EU") || !strings.Contains(note, "set Owner to Admin tri") {
		t.Fatalf("note: %q", note)
	}
	// A task it files in the project gets that project's properties.
	moved := waitTriage(t, e, admin, e.create(t, admin, core.NewTask{Title: "call ann re round"})[0].ID)
	if got := asJSON(moved.Task.Props); moved.Task.Project != "Investors" || got != `{"Owner":`+owner+`,"Stage":"Won","Tags":["EU"]}` {
		t.Fatalf("filed: %s %s", moved.Task.Project, got)
	}
}
