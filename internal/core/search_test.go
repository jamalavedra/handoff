package core_test

import (
	"slices"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/joalavedra/handoff/internal/core"
)

func (e *env) person(t *testing.T, admin *core.Principal, email, name string) *core.Principal {
	t.Helper()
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

func (e *env) exec(t *testing.T, p *core.Principal, sql string, args ...any) {
	t.Helper()
	if err := e.s.DB.InOrg(e.ctx, p.Org.ID, func(tx pgx.Tx) error { _, err := tx.Exec(e.ctx, sql, args...); return err }); err != nil {
		t.Fatal(err)
	}
}

func (e *env) titles(t *testing.T, p *core.Principal, q string) []string {
	t.Helper()
	out, err := e.s.SearchTasks(e.ctx, p, core.SearchTasksIn{Query: q})
	if err != nil {
		t.Fatalf("%q: %v", q, err)
	}
	ts := []string{}
	for _, x := range out.Tasks {
		ts = append(ts, x.Title)
	}
	return ts
}

func TestSearchFindsWhatYouMean(t *testing.T) {
	e := setup(t)
	joan := e.org(t, "acme")
	const costume = "Buy Halloween costume"
	e.create(t, joan, core.NewTask{Title: costume}, core.NewTask{Title: "Send the invoice"}, core.NewTask{Title: "Ask Brian about the lease"},
		core.NewTask{Title: "Party", Body: "Needs a costume for everyone"}, core.NewTask{Title: "Repair bike"}, core.NewTask{Title: "Discount of 100% (really)"},
		core.NewTask{Title: "Prepare Annual General Meeting"})
	for q, want := range map[string]string{
		"halowen costme":   costume, // typos
		"halloewen":        costume, // swapped letters
		"costmue":          costume,
		"buy costume":      costume, // a word left out
		"costume buy":      costume,
		"hallow":           costume, // still typing
		"bhc":              costume, // initials
		"BHC":              costume,
		"agm":              "Prepare Annual General Meeting", // initials inside the title
		"brain":            "Ask Brian about the lease",
		"invocie":          "Send the invoice",
		"100%":             "Discount of 100% (really)",
		"(really":          "Discount of 100% (really)",
		`\ .* [`:           "",
		"%":                "Discount of 100% (really)",
		"reprot":           "",
		"nothing like it":  "",
		"costume for ever": "Party", // the body, word for word
	} {
		got := e.titles(t, joan, q)
		if want == "" && len(got) != 0 || want != "" && (len(got) == 0 || got[0] != want) {
			t.Errorf("%q: got %q, want %q first", q, got, want)
		}
	}
	// The title beats the body, and both are found.
	if got := e.titles(t, joan, "costume"); !slices.Equal(got, []string{costume, "Party"}) {
		t.Errorf("title before body: %q", got)
	}
}

func TestSearchByID(t *testing.T) {
	e := setup(t)
	joan := e.org(t, "acme")
	id := e.create(t, joan, core.NewTask{Title: "The one"})[0].ID
	e.create(t, joan, core.NewTask{Title: "Mentions " + id}, core.NewTask{Title: "Other"})
	last := id[len("acme-"):]
	for _, q := range []string{id, "  ACME-" + last, last, "amce-" + last, "acme" + last, "acm-" + last, id + "x"} {
		if got := e.titles(t, joan, q); len(got) == 0 || got[0] != "The one" {
			t.Errorf("%q: %q", q, got)
		}
	}
	// The workspace's prefix and a wrong rest is no match for a title that has the prefix too.
	if got := e.titles(t, joan, "acme-zz9q8"); len(got) != 0 {
		t.Errorf("prefix alone matched %q", got)
	}
	// Ids of tasks someone can't see stay hidden, whole or in part.
	if _, err := e.s.CreateProject(e.ctx, joan, core.CreateProjectIn{Name: "Board", Visibility: "private"}); err != nil {
		t.Fatal(err)
	}
	hidden := e.create(t, joan, core.NewTask{Title: "Hidden salary plan", Project: "Board"})[0].ID
	bob := e.person(t, joan, "bob@acme.test", "Bob")
	for _, q := range []string{hidden, hidden[len("acme-"):], "salary", "hsp"} {
		if got := e.titles(t, bob, q); len(got) != 0 {
			t.Errorf("%q leaked %q", q, got)
		}
	}
}

func TestSearchTieGoesToWhatYouOpened(t *testing.T) {
	e := setup(t)
	joan := e.org(t, "acme")
	bob := e.person(t, joan, "bob@acme.test", "Bob")
	ts := e.create(t, joan, core.NewTask{Title: "Quarterly report A"}, core.NewTask{Title: "Quarterly report B"}, core.NewTask{Title: "Quarterly report C"})
	open := func(p *core.Principal, i int) {
		t.Helper()
		if _, err := e.s.GetTask(e.ctx, p, core.TaskIDIn{ID: ts[i].ID}); err != nil {
			t.Fatal(err)
		}
	}
	open(joan, 1)
	if got := e.titles(t, joan, "quarterly report"); got[0] != "Quarterly report B" {
		t.Errorf("joan opened B: %q", got)
	}
	if got := e.titles(t, bob, "quarterly report"); got[0] != "Quarterly report A" {
		t.Errorf("bob opened nothing, but got joan's order: %q", got)
	}
	// Opened long ago counts for less than just now, and often for more than once.
	open(joan, 2)
	e.exec(t, joan, `UPDATE task_seen SET seen_at = now() - interval '60 days' WHERE task_id = $1`, ts[1].ID)
	if got := e.titles(t, joan, "quarterly report"); got[0] != "Quarterly report C" {
		t.Errorf("recency: %q", got)
	}
	e.exec(t, joan, `UPDATE task_seen SET seen_at = now(), opens = CASE task_id WHEN $1 THEN 12 ELSE 1 END`, ts[1].ID)
	if got := e.titles(t, joan, "quarterly report"); got[0] != "Quarterly report B" {
		t.Errorf("frequency: %q", got)
	}
	// Habit never lifts a poor match over a good one.
	fuzzy := e.create(t, joan, core.NewTask{Title: "Quarterly reprot draft"})[0].ID
	e.exec(t, joan, `INSERT INTO task_seen (org_id, member_id, task_id, opens) VALUES ($1, $2, $3, 500)`, joan.Org.ID, joan.Member.ID, fuzzy)
	if got := e.titles(t, joan, "quarterly report"); got[len(got)-1] != "Quarterly reprot draft" {
		t.Errorf("boost outweighed the match: %q", got)
	}
}

func TestOpensCountVisitsNotPolls(t *testing.T) {
	e := setup(t)
	joan := e.org(t, "acme")
	id := e.create(t, joan, core.NewTask{Title: "Polled"})[0].ID
	opens := func() (n int) {
		t.Helper()
		if err := e.s.DB.InOrg(e.ctx, joan.Org.ID, func(tx pgx.Tx) error {
			return tx.QueryRow(e.ctx, `SELECT opens FROM task_seen WHERE task_id = $1`, id).Scan(&n)
		}); err != nil {
			t.Fatal(err)
		}
		return n
	}
	for range 3 {
		if _, err := e.s.GetTask(e.ctx, joan, core.TaskIDIn{ID: id}); err != nil {
			t.Fatal(err)
		}
	}
	if n := opens(); n != 1 {
		t.Fatalf("one visit counted %d times", n)
	}
	e.exec(t, joan, `UPDATE task_seen SET seen_at = now() - interval '5 minutes'`)
	if _, err := e.s.GetTask(e.ctx, joan, core.TaskIDIn{ID: id}); err != nil {
		t.Fatal(err)
	}
	if n := opens(); n != 2 {
		t.Fatalf("second visit: %d", n)
	}
}

func TestSearchGroups(t *testing.T) {
	e := setup(t)
	joan := e.org(t, "acme")
	bob := e.person(t, joan, "bob@acme.test", "Martina Halloway")
	if _, err := e.s.CreateProject(e.ctx, joan, core.CreateProjectIn{Name: "Halloween party"}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.s.CreateProject(e.ctx, joan, core.CreateProjectIn{Name: "Halloween secrets", Visibility: "private"}); err != nil {
		t.Fatal(err)
	}
	e.create(t, joan, core.NewTask{Title: "Buy Halloween costume"}, core.NewTask{Title: "Halloween bonus", Project: "Halloween secrets"})
	for project, title := range map[string]string{"Halloween party": "Halloween playlist", "Halloween secrets": "Halloween budget"} {
		if _, err := e.s.CreateNote(e.ctx, joan, core.CreateNoteIn{Project: project, Title: title}); err != nil {
			t.Fatal(err)
		}
	}
	out, err := e.s.Search(e.ctx, bob, core.SearchIn{Query: "haloween"})
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Tasks) != 1 || out.Tasks[0].Title != "Buy Halloween costume" || len(out.Notes) != 1 || out.Notes[0].Title != "Halloween playlist" ||
		len(out.Projects) != 1 || out.Projects[0].Name != "Halloween party" {
		t.Fatalf("groups, without what bob can't see: %+v", out)
	}
	if out, err = e.s.Search(e.ctx, joan, core.SearchIn{Query: "martna"}); err != nil || len(out.People) != 1 || out.People[0].ID != bob.Member.ID {
		t.Fatalf("people: %+v %v", out.People, err)
	}
	if out, err = e.s.Search(e.ctx, joan, core.SearchIn{Query: "bob@acme"}); err != nil || len(out.People) != 1 {
		t.Fatalf("by email: %+v %v", out.People, err)
	}
	if _, err := e.s.Search(e.ctx, joan, core.SearchIn{Query: "  "}); !core.IsCode(err, core.ErrInvalid) {
		t.Fatalf("empty query: %v", err)
	}
	globex := e.org(t, "globex")
	if out, err = e.s.Search(e.ctx, globex, core.SearchIn{Query: "halloween"}); err != nil || len(out.Tasks)+len(out.Notes)+len(out.People)+len(out.Projects) != 0 {
		t.Fatalf("another company: %+v %v", out, err)
	}
}
