package core_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/joalavedra/handoff/internal/core"
)

// imports previews a file, checks nothing was made, then imports it.
func (e *env) imports(t *testing.T, p *core.Principal, in core.ImportIn) (preview, applied core.ImportOut) {
	t.Helper()
	count := func() int {
		r, _ := e.s.SearchTasks(e.ctx, p, core.SearchTasksIn{IncludeDone: true, Limit: 500})
		ps, _ := e.s.ListProjects(e.ctx, p, struct{}{})
		return len(r.Tasks) + 1000*len(ps.Projects)
	}
	before := count()
	preview, err := e.s.Import(e.ctx, p, in)
	if err != nil {
		t.Fatal(err)
	}
	if preview.Applied || count() != before {
		t.Fatal("the preview made something")
	}
	in.Apply = true
	if applied, err = e.s.Import(e.ctx, p, in); err != nil {
		t.Fatal(err)
	}
	if applied.New != preview.New || applied.Existed != preview.Existed {
		t.Fatalf("the preview said %d new, %d there; it made %d, found %d", preview.New, preview.Existed, applied.New, applied.Existed)
	}
	return preview, applied
}

// lines is a project's tasks as "status|section|due|labels|title".
func (e *env) lines(t *testing.T, p *core.Principal, project string) []string {
	t.Helper()
	r, err := e.s.SearchTasks(e.ctx, p, core.SearchTasksIn{Project: project, IncludeDone: true, Limit: 500})
	if err != nil {
		t.Fatal(err)
	}
	out := []string{}
	for _, x := range r.Tasks {
		sec, _ := x.Props["Section"].(string)
		out = append(out, strings.Join([]string{x.Status, sec, x.Due, strings.Join(x.Labels, ","), x.Title}, "|"))
	}
	slices.Sort(out)
	return out
}

func wantLines(t *testing.T, got []string, want ...string) {
	t.Helper()
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("got:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestImportCSV(t *testing.T) {
	e := setup(t)
	p := e.org(t, "impcsv")
	file := "\xEF\xBB\xBFName;Notes;Column;Due date;Tags;Completed At;Priority;Budget\r\n" +
		"Call Ana;\"two\nlines\";Now;25/12/2026;home, phone;;High;5\r\n" +
		"Call Ana;again;Now;;;;;\r\n" +
		"Pay rent;;Later;01/02/2027;;2026-12-01;;\r\n" +
		"Odd date;;;someday soon;;;;\r\n" +
		";no title;;;;;;\r\n"
	in := core.ImportIn{File: "My list.csv", Data: []byte(file)}
	pre, out := e.imports(t, p, in)
	if !pre.NewProject || pre.Project != "My list" || pre.New != 4 || pre.Done != 1 || pre.Dated != 2 || !slices.Equal(pre.Sections, []string{"Now", "Later"}) || !slices.Equal(pre.Labels, []string{"home", "phone"}) {
		t.Fatalf("preview: %+v", pre)
	}
	if n := strings.Join(pre.Notes, " "); !strings.Contains(n, "Budget") || !strings.Contains(n, "no title") || !strings.Contains(n, "due date can't be read") {
		t.Fatalf("notes: %v", pre.Notes)
	}
	want := []string{"open|Now|2026-12-25|home,phone|Call Ana", "open|Now|||Call Ana", "done|Later|2027-02-01||Pay rent", "open||||Odd date"}
	wantLines(t, e.lines(t, p, out.ProjectID), want...)
	done, _ := e.s.SearchTasks(e.ctx, p, core.SearchTasksIn{Project: out.ProjectID, Status: []string{"done"}})
	if !strings.HasPrefix(done.Tasks[0].ClosedAt, "2026-12-01") {
		t.Fatalf("completed at %s", done.Tasks[0].ClosedAt)
	}
	// Again: nothing twice, not even what was finished or deleted since; a new row is added.
	r, _ := e.s.SearchTasks(e.ctx, p, core.SearchTasksIn{Project: out.ProjectID, Query: "Odd"})
	if _, err := e.s.Trash(e.ctx, p, core.TrashIn{ID: r.Tasks[0].ID}); err != nil {
		t.Fatal(err)
	}
	in.Data = append(in.Data, "New one;;Third;;;;;\r\n"...)
	if _, again := e.imports(t, p, in); again.New != 1 || again.Existed != 4 || again.ProjectID != out.ProjectID || again.NewProject {
		t.Fatalf("again: %+v", again)
	}
	wantLines(t, e.lines(t, p, out.ProjectID), append(want[:3:3], "open|Third|||New one")...)

	// The new project is private; another member doesn't see it, and gets a copy of their own project's name refused.
	bob := e.person(t, p, "Bob")
	if ps, _ := e.s.ListProjects(e.ctx, bob, struct{}{}); strings.Contains(asJSON(ps), "My list") {
		t.Fatal("bob sees the project")
	}
	if _, err := e.s.Import(e.ctx, bob, core.ImportIn{File: "My list.csv", Data: in.Data, Apply: true}); !core.IsCode(err, core.ErrConflict) {
		t.Fatalf("bob imported into a project he can't see: %v", err)
	}
	if _, err := e.s.Import(e.ctx, e.agent(t, p, "Bot", nil), in); !core.IsCode(err, core.ErrForbidden) {
		t.Fatalf("agent: %v", err)
	}
	// Into a project that's there: an id column, a status that names columns, windows-1252 text.
	if _, out = e.imports(t, p, core.ImportIn{Project: "Inbox", Data: []byte("ID,Title,Status\n7,Caf\xe9,Doing\n8,Tea,Blocked by Ana\n9,Milk,Done\n")}); out.New != 3 {
		t.Fatalf("inbox: %+v", out)
	}
	wantLines(t, e.lines(t, p, "Inbox"), "in_progress||||Café", "open|Blocked by Ana|||Tea", "done||||Milk")
}

func TestImportRefusesOtherFiles(t *testing.T) {
	e := setup(t)
	p := e.org(t, "impbad")
	many := "Title\n" + strings.Repeat("x\n", 2001)
	for name, data := range map[string]string{"empty": " \n", "no title column": "a,b\n1,2", "only a header": "Title\n", "other json": `{"tasks":[]}`, "broken json": `{"lists":[`, "too many": many} {
		if _, err := e.s.Import(e.ctx, p, core.ImportIn{File: "x", Data: []byte(data), Apply: true}); !core.IsCode(err, core.ErrInvalid) && !core.IsCode(err, core.ErrTooLarge) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if ps, _ := e.s.ListProjects(e.ctx, p, struct{}{}); len(ps.Projects) != 1 {
		t.Fatalf("a refused file left a project: %+v", ps)
	}
}

func TestImportOutline(t *testing.T) {
	e := setup(t)
	p := e.org(t, "impout")
	next := time.Now().UTC().AddDate(0, 0, 40)
	file := "TYPE,CONTENT,DESCRIPTION,PRIORITY,INDENT,AUTHOR,RESPONSIBLE,DATE,DATE_LANG,TIMEZONE\n" +
		"meta,view_style=board,,,,,,,,\n" +
		"task,Write to ana@x.test @email @home,why,1,1,,,2026-12-31 @ 11:00,en,\n" +
		"note,See ![x](https://evil.test/x.png),,,,,,,,\n" +
		"section,Garden,,,,,,,,\n" +
		"task,Trees,,4,1,,,,,\n" +
		"task,Dig,,4,2,,,,,\n" +
		"task,Buy soil @shop,,4,2,,,,,\n" +
		"task,Compare,,4,3,,,,,\n" +
		"task,Water,,4,1,,,every day at 9am,en,\n" +
		"task,Prune,,4,1,,," + next.Format("2 Jan") + ",en,\n" +
		"task,Rake,,4,1,,,every 3rd friday,en,\n"
	pre, out := e.imports(t, p, core.ImportIn{File: "Home.csv", Data: []byte(file)})
	today := time.Now().UTC().Format("2006-01-02")
	wantLines(t, e.lines(t, p, out.ProjectID), "open||2026-12-31|email,home|Write to ana@x.test", "open|Garden|||Trees", "open|Garden||shop|Buy soil",
		"open|Garden|"+today+"||Water", "open|Garden|"+next.Format("2006-01-02")+"||Prune", "open|Garden|||Rake")
	if len(pre.Notes) != 1 {
		t.Fatalf("notes: %v", pre.Notes)
	}
	find := func(title string) core.TaskOut {
		r, _ := e.s.SearchTasks(e.ctx, p, core.SearchTasksIn{Project: out.ProjectID})
		for _, x := range r.Tasks {
			if x.Title == title {
				d, _ := e.s.GetTask(e.ctx, p, core.TaskIDIn{ID: x.ID})
				return d.Task
			}
		}
		t.Fatalf("no %q", title)
		return core.TaskOut{}
	}
	trees, soil := find("Trees"), find("Buy soil")
	if len(trees.Todos) != 1 || trees.Todos[0].Text != "Dig" || soil.Parent != trees.ID || len(soil.Todos) != 1 || soil.Todos[0].Text != "Compare" {
		t.Fatalf("steps: %+v\n%+v", trees, soil)
	}
	if w := find("Write to ana@x.test"); w.Priority != 0 || !strings.Contains(w.Body, "why") || !strings.Contains(w.Body, "See") || strings.Contains(w.Body, "![x](") {
		t.Fatalf("first: %+v", w)
	}
	if w := find("Water"); w.Repeat != "daily" {
		t.Fatalf("repeat: %q", w.Repeat)
	}
	if r := find("Rake"); !strings.Contains(r.Body, "every 3rd friday") {
		t.Fatalf("a date it can't read is lost: %q", r.Body)
	}
	if _, again := e.imports(t, p, core.ImportIn{File: "Home.csv", Data: []byte(file)}); again.New != 0 {
		t.Fatalf("again: %+v", again)
	}
}

func TestImportBoard(t *testing.T) {
	e := setup(t)
	p := e.org(t, "impboard")
	if _, err := e.s.SetTimezone(e.ctx, p, core.SetTimezoneIn{Timezone: "Europe/Madrid"}); err != nil {
		t.Fatal(err)
	}
	p, _ = e.s.Principal(e.ctx, p.Org, p.Member.ID, "web")
	file := `{"name":"Launch","lists":[{"id":"l2","name":"Doing","pos":2},{"id":"l1","name":"Next","pos":1},{"id":"l3","name":"Old","pos":3,"closed":true}],
		"cards":[{"id":"c1","name":"Site","desc":"text","idList":"l2","due":"2026-12-25T23:30:00.000Z","pos":1,"labels":[{"name":"web"},{"name":"","color":"red"}],"attachments":[{}]},
			{"id":"c2","name":"Plan","idList":"l1","dueComplete":true,"due":null,"labels":[]},{"id":"c3","name":"Gone","idList":"l1","closed":true,"labels":[]},
			{"id":"c4","name":"Buried","idList":"l3","labels":[]},{"id":"c5","name":"Plan","idList":"l1","labels":[]}],
		"checklists":[{"idCard":"c1","checkItems":[{"name":"Copy","state":"complete"},{"name":"Art","state":"incomplete"}]}],
		"actions":[{"type":"commentCard"},{"type":"createCard"}]}`
	pre, out := e.imports(t, p, core.ImportIn{File: "x.json", Data: []byte(file), Visibility: "company"})
	if pre.Project != "Launch" || !slices.Equal(pre.Sections, []string{"Next", "Doing", "Old"}) || len(pre.Notes) != 2 {
		t.Fatalf("preview: %+v", pre)
	}
	// The due date is the day it is where the person is.
	wantLines(t, e.lines(t, p, out.ProjectID), "open|Doing|2026-12-26|web,red|Site", "done|Next|||Plan", "cancelled|Next|||Gone", "cancelled|Old|||Buried", "open|Next|||Plan")
	r, _ := e.s.SearchTasks(e.ctx, p, core.SearchTasksIn{Project: out.ProjectID, Query: "Site"})
	d, _ := e.s.GetTask(e.ctx, p, core.TaskIDIn{ID: r.Tasks[0].ID})
	if td := d.Task.Todos; len(td) != 2 || !td[0].Done || td[1].Done || td[1].Text != "Art" {
		t.Fatalf("todos: %+v", td)
	}
	v, _ := e.s.ListViews(e.ctx, p, core.ListViewsIn{Project: out.ProjectID})
	if len(v.Views) != 1 || v.Views[0].Config.Layout != "board" {
		t.Fatalf("views: %+v", v)
	}
	if ps, _ := e.s.ListProjects(e.ctx, e.person(t, p, "Bob"), struct{}{}); !strings.Contains(asJSON(ps), "Launch") {
		t.Fatal("a company project isn't the company's")
	}
	// A card that was renamed since is the same card.
	if _, again := e.imports(t, p, core.ImportIn{File: "x.json", Data: []byte(strings.Replace(file, "Site", "Website", 1))}); again.New != 0 || again.Existed != 5 {
		t.Fatalf("again: %+v", again)
	}
}

func TestImportLarge(t *testing.T) {
	e := setup(t)
	p := e.org(t, "implarge")
	var b strings.Builder
	b.WriteString("Title,Section,Done\n")
	for i := range 2000 {
		fmt.Fprintf(&b, "Task %d,S%d,%v\n", i, i%5, i%2 == 0)
	}
	start := time.Now()
	out, err := e.s.Import(e.ctx, p, core.ImportIn{File: "big.csv", Data: []byte(b.String()), Apply: true})
	if err != nil || out.New != 2000 || out.Done != 1000 || len(out.Tasks) != 200 {
		t.Fatalf("%d new, %v", out.New, err)
	}
	t.Logf("2000 tasks in %s", time.Since(start))
}
