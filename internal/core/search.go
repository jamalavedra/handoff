package core

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"unicode"

	"github.com/jackc/pgx/v5"
)

// Search ranks by how well the title matches, then by what the searcher opens. A match scores 0 to
// about 1.2 and only counts from matchMin; the boost for someone's own visits adds at most 0.15, so
// it orders close matches and never lifts a poor one over a good one.
//
//	1.1   the title contains the whole query as typed
//	1.0   per word found in the title, averaged over the query's words. A misspelt word scores its
//	      trigram similarity (from 0.4; less is chance), or 0.75 when one edit (a wrong, missing, extra
//	      or swapped letter) fixes it
//	0.8   the query starts the title's initials ("bhc"); 0.6 when it is only part of them
//	0.6   a word, or the whole query, is only in the body (a note's text, a person's email…)
//	      (one or two letters only count there at the start of a word)
//	+0.1  × similarity of the whole title, so a short exact title beats a long one that mentions it
//
// A task's or note's own id goes above all of it: typed whole (3), its last part only (2.5), or with
// one typo (2).
const (
	matchMin  = 0.58 // every word at least in the body; one word of two isn't enough
	maxQWords = 8

	// How recently (halving in about ten days) and how often the searcher opened it.
	seenBoost = `coalesce((SELECT 0.1 * exp(-extract(epoch FROM now() - s.seen_at) / (14 * 86400)) + 0.05 * least(s.opens, 20) / 20.0
		FROM %[1]s_seen s WHERE s.org_id = %[2]s.org_id AND s.%[1]s_id = %[2]s.id
			AND s.member_id::text = current_setting('app.member_id', true)), 0)`
)

// typos are regular expressions for the words one edit away from w, leaving its first from letters alone.
func typos(w string, from int) string {
	r := []rune(w)
	var out []string
	for i := from; i <= len(r); i++ {
		out = append(out, string(r[:i])+"."+string(r[i:])) // a letter is missing
		if i == len(r) {
			break
		}
		out = append(out, string(r[:i])+"."+string(r[i+1:]), string(r[:i])+string(r[i+1:])) // wrong, extra
		if i+1 < len(r) {
			out = append(out, string(r[:i])+string(r[i+1])+string(r[i])+string(r[i+2:])) // swapped
		}
	}
	return strings.Join(out, "|")
}

// initials is a regular expression for consecutive words starting with w's letters.
func initials(w string) string {
	return `[^[:alnum:]]*` + strings.Join(strings.Split(w, ""), `\S*\s+[^[:alnum:]]*`)
}

// likely is a regular expression that a title must match for word_similarity with w to reach 0.4, or ""
// when there is none to give. That takes 0.4 of w's trigrams, so of any set of them that leaves out
// fewer than that, one is there. Checking first saves comparing w with every title.
func likely(w string) string {
	if len(w) < 2 || strings.ContainsFunc(w, func(r rune) bool { return (r < 'a' || r > 'z') && (r < '0' || r > '9') }) {
		return ""
	}
	n := len(w)
	// The most telling first: inside the word, then its edges.
	var grams []string
	for i := 0; i+3 <= n; i++ {
		grams = append(grams, w[i:i+3])
	}
	grams = append(grams, `(^|[^[:alnum:]])`+w[:2], w[n-2:]+`([^[:alnum:]]|$)`)
	slices.Sort(grams[:max(n-2, 0)])
	grams = slices.Compact(grams)
	all := len(grams) + 1 // and the first letter's, which says too little
	return strings.Join(grams[:min(all-(all*2+4)/5+1, len(grams))], "|")
}

// matchScore is SQL for how well a row answers q, to compare with matchMin, by its title (already in
// lower case) and, unless id is empty, its id column. inBody is the condition that its body has the text
// in a placeholder, and arg adds a query argument and returns its placeholder.
func matchScore(q string, arg func(any) string, id, title string, inBody func(string) string) string {
	q = strings.ToLower(strings.TrimSpace(q))
	whole := arg(q) + "::text"
	words := strings.FieldsFunc(q, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	words = words[:min(len(words), maxQWords)]
	when := func(cond, score string) string { return "(CASE WHEN " + cond + " THEN " + score + " ELSE 0 END)" }
	matches := func(re string) string { return title + " ~ " + arg(re) + "::text" }
	var best []string
	if len(words) != 1 || words[0] != q {
		best = append(best, when(inBody(whole), "0.6")) // one plain word is looked for below
	}
	var each []string
	for _, w := range words {
		a := arg(w) + "::text"
		similar := fmt.Sprintf("word_similarity(%s, %s)", a, title)
		cond := similar + " >= 0.4"
		if re := likely(w); re != "" {
			cond = matches(re) + " AND " + cond
		}
		s := []string{when(cond, similar), when(inBody(a), "0.6")}
		// Shorter words are one edit from too many others.
		if len([]rune(w)) >= 4 {
			s = append(s, when(matches(`\m(`+typos(w, 1)+`)\M`), "0.75"))
		}
		each = append(each, fmt.Sprintf("(CASE WHEN strpos(%s, %s) > 0 THEN 1 ELSE greatest(%s) END)", title, a, strings.Join(s, ", ")))
	}
	if len(each) > 0 {
		best = append(best, fmt.Sprintf("(%s) / %d", strings.Join(each, " + "), len(each)))
	}
	if n := len([]rune(q)); len(words) == 1 && words[0] == q && n >= 2 {
		best = append(best, when(matches("^"+initials(q)), "0.8"))
		if n >= 3 {
			best = append(best, when(matches(`\s`+initials(q)), "0.6"))
		}
	}
	match := fmt.Sprintf("(CASE WHEN strpos(%s, %s) > 0 THEN 1.1 ELSE greatest(%s) END)", title, whole, strings.Join(best, ", "))
	if id == "" || strings.ContainsFunc(q, func(r rune) bool { return r != '-' && (r < '0' || r > '9') && (r < 'a' || r > 'z') }) {
		return match
	}
	idTypo := "false"
	if len(q) >= 6 {
		idTypo = fmt.Sprintf("%s ~ %s::text", id, arg("^("+typos(q, 0)+")$"))
	}
	return fmt.Sprintf(`(CASE WHEN %[1]s = %[2]s THEN 3 WHEN right(%[1]s, length(%[2]s) + 1) = '-' || %[2]s THEN 2.5 WHEN %[3]s THEN 2 ELSE %[4]s END)`,
		id, whole, idTypo, match)
}

// bestMatches is the ids of the tasks or notes (table, aliased a) that where leaves and q finds, best
// first (unless byScore is false), then by order. Each is scored once, by title and id alone; what the bodies hold comes from an
// index (search_bodies). shortcut: titles are compared one by one, a few hundredths of a second for
// 10,000 of them; index them too if a workspace grows well past that.
func (c *call) bestMatches(table, a, q, where string, byScore bool, order string, args []any, limit, offset int) ([]string, error) {
	arg := func(v any) string {
		args = append(args, v)
		return fmt.Sprintf("$%d", len(args))
	}
	score := matchScore(q, arg, "s.id", "s.title", func(p string) string {
		return fmt.Sprintf("s.id IN (SELECT search_bodies('%s', %s))", table, p)
	})
	if byScore {
		order = fmt.Sprintf("score + 0.1 * similarity(%s.title, %s::text) + %s DESC, %s", a, arg(strings.ToLower(strings.TrimSpace(q))),
			fmt.Sprintf(seenBoost, strings.TrimSuffix(table, "s"), a), order)
	}
	// OFFSET 0 keeps the lower-cased title, and MATERIALIZED the score, from being worked out over and over.
	rows, err := c.tx.Query(c.ctx, fmt.Sprintf(`WITH scored AS MATERIALIZED (SELECT s.id, %[1]s AS score
			FROM (SELECT %[2]s.id, lower(%[2]s.title) AS title FROM %[3]s %[2]s WHERE %[4]s OFFSET 0) s)
		SELECT %[2]s.id FROM scored JOIN %[3]s %[2]s ON %[2]s.id = scored.id WHERE score >= %[5]v
		ORDER BY %[6]s LIMIT %[7]d OFFSET %[8]d`, score, a, table, where, matchMin, order, limit, offset), args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

type SearchIn struct {
	Query string `json:"query"`
	Limit int    `json:"limit,omitempty" jsonschema:"per group, default 6, max 20"`
}

type SearchOut struct {
	Tasks    []TaskOut    `json:"tasks"`
	Notes    []NoteOut    `json:"notes"`
	People   []MemberRef  `json:"people" jsonschema:"people and agents"`
	Projects []ProjectOut `json:"projects"`
}

// Search finds tasks, notes, people and projects at once, each group best match first.
func (s *Service) Search(ctx context.Context, p *Principal, in SearchIn) (SearchOut, error) {
	out := SearchOut{Tasks: []TaskOut{}, Notes: []NoteOut{}, People: []MemberRef{}, Projects: []ProjectOut{}}
	if strings.TrimSpace(in.Query) == "" {
		return out, errf(ErrInvalid, "query is required")
	}
	limit := clampLimit(in.Limit, 6, 20)
	tasks, err := s.SearchTasks(ctx, p, SearchTasksIn{Query: in.Query, Limit: limit})
	if err != nil {
		return out, err
	}
	notes, err := s.ListNotes(ctx, p, ListNotesIn{Query: in.Query, Limit: limit})
	if err != nil {
		return out, err
	}
	out.Tasks, out.Notes = tasks.Tasks, notes.Notes
	err = s.run(ctx, p, func(c *call) error {
		ids, err := c.matching("members", "coalesce(email, '')", "status <> 'revoked' AND role <> 'guest'", in.Query, limit)
		if err != nil {
			return err
		}
		for _, id := range ids {
			out.People = append(out.People, *c.ref(id))
		}
		if ids, err = c.matching("projects", "description", "id::text = ANY($1)", in.Query, limit, c.visible); err != nil {
			return err
		}
		all, err := c.projectOuts()
		if err != nil {
			return err
		}
		for _, id := range ids {
			i := slices.IndexFunc(all, func(p ProjectOut) bool { return p.ID == id })
			out.Projects = append(out.Projects, all[i])
		}
		return nil
	})
	return out, err
}

// matching is the ids of a table's rows whose name (or body) matches q, best first.
func (c *call) matching(table, body, where, q string, limit int, args ...any) ([]string, error) {
	arg := func(v any) string {
		args = append(args, v)
		return fmt.Sprintf("$%d", len(args))
	}
	match := matchScore(q, arg, "", "lower(name)", func(p string) string { return fmt.Sprintf("strpos(lower(%s), %s) > 0", body, p) })
	rows, err := c.tx.Query(c.ctx, fmt.Sprintf(`SELECT id::text FROM %s WHERE %s AND %s >= %v ORDER BY %s + 0.1 * similarity(name, %s::text) DESC, lower(name) LIMIT %d`,
		table, where, match, matchMin, match, arg(strings.ToLower(strings.TrimSpace(q))), limit), args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}
