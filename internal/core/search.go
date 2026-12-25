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
//	+0.1  × similarity of the whole title, so a short exact title beats a long one that mentions it
//
// A task's or note's own id goes above all of it: typed whole (3), its last part only (2.5), or with
// one typo (2).
const (
	matchMin  = 0.58 // every word at least in the body; one word of two isn't enough
	maxQWords = 8
	matchBody = `(CASE WHEN strpos(lower(%[1]s), %[2]s) > 0 THEN 0.6 ELSE 0 END)`
	matchWord = `(CASE WHEN word_similarity(%[2]s, %[1]s) >= 0.4 THEN word_similarity(%[2]s, %[1]s) ELSE 0 END)`
	matchTypo = `(CASE WHEN lower(%[1]s) ~ %[2]s THEN 0.75 ELSE 0 END)`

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

// matchScore is SQL for how well a row answers q (match, to compare with matchMin) and for the order of
// those that do (rank), by its title and body columns and, unless id is
// empty, its id column. arg adds a query argument and returns its placeholder. Words the title has as
// typed skip the fuzzy work, so sorting the matches by score again is cheap.
// shortcut: every open task is compared, a few tenths of a second for 10,000 of them; keep a trigram
// table per workspace if one grows well past that.
func matchScore(q string, arg func(any) string, id, title, body string) (match, rank string) {
	q = strings.ToLower(strings.TrimSpace(q))
	whole := arg(q) + "::text"
	words := strings.FieldsFunc(q, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	words = words[:min(len(words), maxQWords)]
	var best []string
	if len(words) != 1 || words[0] != q {
		best = append(best, fmt.Sprintf(matchBody, body, whole)) // one plain word is looked for below
	}
	var each []string
	for _, w := range words {
		a := arg(w) + "::text"
		s := []string{fmt.Sprintf(matchWord, title, a), fmt.Sprintf(matchBody, body, a)}
		// Shorter words are one edit from too many others.
		if len([]rune(w)) >= 4 {
			s = append(s, fmt.Sprintf(matchTypo, title, arg(`\m(`+typos(w, 1)+`)\M`)+"::text"))
		}
		each = append(each, fmt.Sprintf("(CASE WHEN strpos(lower(%s), %s) > 0 THEN 1 ELSE greatest(%s) END)", title, a, strings.Join(s, ", ")))
	}
	if len(each) > 0 {
		best = append(best, fmt.Sprintf("(%s) / %d", strings.Join(each, " + "), len(each)))
	}
	if n := len([]rune(q)); len(words) == 1 && words[0] == q && n >= 2 {
		best = append(best, fmt.Sprintf("(CASE WHEN lower(%s) ~ %s::text THEN 0.8 ELSE 0 END)", title, arg("^"+initials(q))))
		if n >= 3 {
			best = append(best, fmt.Sprintf("(CASE WHEN lower(%s) ~ %s::text THEN 0.6 ELSE 0 END)", title, arg(`\s`+initials(q))))
		}
	}
	match = fmt.Sprintf("(CASE WHEN strpos(lower(%s), %s) > 0 THEN 1.1 ELSE greatest(%s) END)", title, whole, strings.Join(best, ", "))
	similar := fmt.Sprintf(" + 0.1 * similarity(%s, %s)", title, whole)
	if id == "" || strings.ContainsFunc(q, func(r rune) bool { return r != '-' && (r < '0' || r > '9') && (r < 'a' || r > 'z') }) {
		return match, match + similar
	}
	idTypo := "false"
	if len(q) >= 6 {
		idTypo = fmt.Sprintf("%s ~ %s::text", id, arg("^("+typos(q, 0)+")$"))
	}
	match = fmt.Sprintf(`(CASE WHEN %[1]s = %[2]s THEN 3 WHEN right(%[1]s, length(%[2]s) + 1) = '-' || %[2]s THEN 2.5 WHEN %[3]s THEN 2 ELSE %[4]s END)`,
		id, whole, idTypo, match)
	return match, match + similar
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
	match, rank := matchScore(q, arg, "", "name", body)
	rows, err := c.tx.Query(c.ctx, fmt.Sprintf(`SELECT id::text FROM %s WHERE %s AND %s >= %v ORDER BY %s DESC, lower(name) LIMIT %d`,
		table, where, match, matchMin, rank, limit), args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}
