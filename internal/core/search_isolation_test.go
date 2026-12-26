package core_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/joalavedra/handoff/internal/core"
)

// bodies asks the search function directly, as the server's role, with app.org_id set to org.
func (e *env) bodies(t *testing.T, org, what, q string) []string {
	t.Helper()
	var ids []string
	err := pgx.BeginFunc(e.ctx, e.s.DB.Pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(e.ctx, `SELECT set_config('app.org_id', $1, true)`, org); err != nil {
			return err
		}
		rows, err := tx.Query(e.ctx, `SELECT search_bodies($1, $2)`, what, q)
		if err != nil {
			return err
		}
		ids, err = pgx.CollectRows(rows, pgx.RowTo[string])
		return err
	})
	if err != nil {
		t.Fatalf("%q: %v", q, err)
	}
	slices.Sort(ids)
	return ids
}

// The function that finds text past row-level security keeps to the workspace of the call.
func TestSearchBodiesKeepsToItsWorkspace(t *testing.T) {
	e := setup(t)
	acme, globex := e.org(t, "acme"), e.org(t, "globex")
	at := e.create(t, acme, core.NewTask{Title: "A", Body: "The merger with Initech closes in May"})[0].ID
	gt := e.create(t, globex, core.NewTask{Title: "G", Body: "Buy a merger handbook"})[0].ID
	note := func(p *core.Principal, body string) string {
		t.Helper()
		n, err := e.s.CreateNote(e.ctx, p, core.CreateNoteIn{Project: "Inbox", Title: "N", Body: body})
		if err != nil {
			t.Fatal(err)
		}
		return n.Note.ID
	}
	an, gn := note(acme, "merger terms"), note(globex, "merger recipes")
	for _, c := range []struct {
		org, what string
		want      []string
	}{{acme.Org.ID, "tasks", []string{at}}, {globex.Org.ID, "tasks", []string{gt}}, {acme.Org.ID, "notes", []string{an}}, {globex.Org.ID, "notes", []string{gn}},
		{"", "tasks", nil}, {"", "notes", nil}, {"00000000-0000-0000-0000-000000000000", "tasks", nil}, {acme.Org.ID, "members", nil}} {
		if got := e.bodies(t, c.org, c.what, "merger"); !slices.Equal(got, c.want) {
			t.Errorf("%s in %q: %v, want %v", c.what, c.org, got, c.want)
		}
	}
	if got := e.bodies(t, globex.Org.ID, "tasks", "initech"); len(got) != 0 {
		t.Errorf("globex found acme's text: %v", got)
	}
	if got := e.titles(t, globex, "initech"); len(got) != 0 {
		t.Errorf("globex's search found acme's text: %v", got)
	}
	// Within one workspace, a private project's text stays with those who see it.
	e.project(t, acme, "Board", "private")
	e.create(t, acme, core.NewTask{Title: "Quiet", Body: "Initech layoffs", Project: "Board"})
	bob := e.person(t, acme, "Bob")
	if got := e.titles(t, bob, "layoffs"); len(got) != 0 {
		t.Errorf("a private project's text leaked: %v", got)
	}
	if got := e.titles(t, acme, "layoffs"); !slices.Equal(got, []string{"Quiet"}) {
		t.Errorf("its owner's search: %v", got)
	}
	// Someone else's login to the database can't call it.
	var public bool
	if err := e.s.DB.Pool.QueryRow(e.ctx, `SELECT EXISTS (SELECT 1 FROM pg_proc, aclexplode(proacl) a WHERE proname = 'search_bodies' AND a.grantee = 0)`).Scan(&public); err != nil || public {
		t.Errorf("search_bodies is open to every role: %v %v", public, err)
	}
	// The index's entries are the workspace's own: the same word hashes apart.
	var shared int
	if err := e.s.DB.Pool.QueryRow(e.ctx, `SELECT count(*) FROM unnest(search_grams($1, 'merger terms')) a JOIN unnest(search_grams($2, 'merger terms')) b ON a = b`, acme.Org.ID, globex.Org.ID).Scan(&shared); err != nil || shared != 0 {
		t.Errorf("%d index entries shared between workspaces (%v)", shared, err)
	}
}

// Through the index or, for an owner held to row-level security, without it, the answer is the same and
// what reading every text gives.
func TestSearchBodiesFindsWhatReadingFinds(t *testing.T) {
	e := setup(t)
	joan, globex := e.org(t, "acme"), e.org(t, "globex")
	texts := []string{"Buy Halloween costumes", "HALLOWEEN party: 100% fun", "año nuevo en España", "el niño", "under_score and snake_case", "日本語のテキスト", "a b c", "", "x",
		"see https://x.test/a-b?c=1", "Straße", "it's 5 o'clock", "line one\nline two", "budget 2027", "rebudgeting", strings.Repeat("filler ", 2000) + "needle"}
	var ts []core.NewTask
	for _, b := range texts {
		ts = append(ts, core.NewTask{Title: "t", Body: b})
	}
	e.create(t, joan, ts...)
	e.create(t, globex, core.NewTask{Title: "t", Body: strings.Join(texts, " ")})
	queries := []string{"halloween", "allow", "hal", "costumes party", "100%", "%", "_", "año", "ño", "españa", "spañ", "niño", "score and", "日本", "本語の", "a b", "b", "x", "x.test/a-b", "straße", "aße",
		"o'clock", "one\nline", "budget", "budgeting", "2027", "027", "needle", "eedl", "nothing", "bu", "ud", "2", "\\", "'", "\"x"}
	reads := func(q string) []string {
		var ids []string
		if err := e.s.DB.InOrg(e.ctx, joan.Org.ID, func(tx pgx.Tx) error {
			rows, err := tx.Query(e.ctx, `SELECT id FROM tasks WHERE CASE WHEN $1 ~ '^[a-z0-9]{1,2}$' THEN lower(body) ~ ('(^|[^[:alnum:]])' || $1) ELSE strpos(lower(body), $1) > 0 END`, q)
			if err != nil {
				return err
			}
			ids, err = pgx.CollectRows(rows, pgx.RowTo[string])
			return err
		}); err != nil {
			t.Fatal(err)
		}
		slices.Sort(ids)
		return ids
	}
	found := 0
	for _, how := range []string{"by index", "held to row-level security"} {
		for _, q := range queries {
			want := reads(q)
			found += len(want)
			if got := e.bodies(t, joan.Org.ID, "tasks", q); !slices.Equal(got, want) {
				t.Errorf("%s, %q: %d found, want %d", how, q, len(got), len(want))
			}
		}
		e.asOwner(t, func(c *pgx.Conn) {
			var plan []string
			rows, err := c.Query(e.ctx, `EXPLAIN SELECT id FROM tasks WHERE search_grams(org_id, body) @> search_wanted($1, 'needle')`, joan.Org.ID)
			if err == nil {
				plan, err = pgx.CollectRows(rows, pgx.RowTo[string])
			}
			if err != nil || !strings.Contains(strings.Join(plan, "\n"), "tasks_body_search") {
				t.Errorf("the index isn't used: %v %v", plan, err)
			}
			if _, err := c.Exec(e.ctx, `ALTER FUNCTION search_bodies(text, text) OWNER TO handoff_app`); err != nil {
				t.Fatal(err)
			}
		})
	}
	if found < 60 {
		t.Errorf("only %d matches: the test finds too little to say much", found)
	}
}
