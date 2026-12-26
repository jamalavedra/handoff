package core_test

import (
	"os"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/joalavedra/handoff/internal/core"
)

// manyTasks fills p's workspace with n tasks: six-word titles and bodies of about length words, from
// 3,000 made-up words of which some are common and most rare, as in real text.
func (e *env) manyTasks(t *testing.T, p *core.Principal, n, length int) {
	t.Helper()
	e.exec(t, p, `WITH v AS MATERIALIZED (SELECT i, translate(substr(md5(i::text), 1, 3 + i % 6), '0123456789', 'aeioulnrst') AS w FROM generate_series(1, 3000) i),
		s AS (SELECT x.i, string_agg(w, ' ' ORDER BY k) FILTER (WHERE k <= 6) AS title, string_agg(w, ' ' ORDER BY k) FILTER (WHERE k > 6) AS body FROM
			(SELECT i, k, 1 + floor(3000 * power(((hashint4(i * 31 + k * 7919) & 2147483647) % 100000) / 100000.0, 3))::int AS n
				FROM generate_series(1, $1::int) i, generate_series(1, 6 + $3::int) k) x JOIN v ON v.i = x.n GROUP BY 1)
		INSERT INTO tasks (org_id, id, project_id, title, body, created_by) SELECT p.org_id, 'bulk-' || s.i, p.id, initcap(title), body, $2 FROM s, projects p WHERE p.name = 'Inbox'`, n, p.Member.ID, length)
}

// asOwner runs fn on a connection with the login role, as migrations do.
func (e *env) asOwner(t *testing.T, fn func(c *pgx.Conn)) {
	t.Helper()
	cfg, err := pgx.ParseConfig(os.Getenv("HANDOFF_TEST_DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	if err := e.s.DB.Pool.QueryRow(e.ctx, `SELECT current_database()`).Scan(&cfg.Database); err != nil {
		t.Fatal(err)
	}
	c, err := pgx.ConnectConfig(e.ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close(e.ctx)
	fn(c)
}

// HANDOFF_SPEED=1 go test ./internal/core -run SearchSpeed -v
func TestSearchSpeed(t *testing.T) {
	if os.Getenv("HANDOFF_SPEED") == "" {
		t.Skip("set HANDOFF_SPEED=1 to measure")
	}
	e := setup(t)
	joan := e.org(t, "acme")
	e.manyTasks(t, joan, 10000, 300)
	e.asOwner(t, func(c *pgx.Conn) {
		if _, err := c.Exec(e.ctx, `VACUUM ANALYZE`); err != nil {
			t.Fatal(err)
		}
	})
	var common, rare string
	if err := e.s.DB.InOrg(e.ctx, joan.Org.ID, func(tx pgx.Tx) error {
		return tx.QueryRow(e.ctx, `SELECT min(w) FILTER (WHERE n > 200), min(w) FILTER (WHERE n = 3) FROM
			(SELECT w, count(*) n FROM tasks, regexp_split_to_table(lower(title), ' ') w WHERE length(w) > 4 GROUP BY w) x`).Scan(&common, &rare)
	}); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{common, rare, rare[1:] + "x", common[:3], common + " " + rare, "pricing roadmap review", "zebra", "bulk-77"} {
		var one, all []time.Duration
		for range 5 {
			start := time.Now()
			if _, err := e.s.SearchTasks(e.ctx, joan, core.SearchTasksIn{Query: q, Limit: 20}); err != nil {
				t.Fatal(err)
			}
			one = append(one, time.Since(start))
			start = time.Now()
			if _, err := e.s.Search(e.ctx, joan, core.SearchIn{Query: q}); err != nil {
				t.Fatal(err)
			}
			all = append(all, time.Since(start))
		}
		slices.Sort(one)
		slices.Sort(all)
		t.Logf("%-26q search_tasks %6.1f ms, everything %6.1f ms (medians)", q, one[2].Seconds()*1000, all[2].Seconds()*1000)
	}
}
