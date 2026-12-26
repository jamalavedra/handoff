package core

import (
	"testing"

	"github.com/joalavedra/handoff/internal/testutil"
)

// likely must never rule out a title that word_similarity would take.
func TestLikelyMissesNothing(t *testing.T) {
	d := testutil.DB(t)
	words := []string{"ab", "abc", "zebra", "banana", "aaaa", "invoice", "halloween", "migration", "x1", "2027", "report", "mississippi"}
	titles := []string{"zebra crossing", "zebar", "zbra", "bananas", "banan split", "a aa aaa", "invioce", "in voice", "hallo ween", "halowen", "migraton", "foo_x1_bar", "x12", "202", "20 27", "re-port", "misisipi", "missi", "abacus", "cab", "ab", "a b", ""}
	taken := 0
	for _, w := range words {
		re := likely(w)
		if re == "" {
			t.Fatalf("%s: no check", w)
		}
		for _, title := range titles {
			var similar, passes bool
			if err := d.Pool.QueryRow(t.Context(), `SELECT word_similarity($1, $2) >= 0.4, $2 ~ $3`, w, title, re).Scan(&similar, &passes); err != nil {
				t.Fatal(err)
			}
			if similar {
				taken++
			}
			if similar && !passes {
				t.Errorf("%q is like %q but was ruled out by %s", title, w, re)
			}
		}
	}
	if taken < 15 {
		t.Errorf("only %d similar pairs", taken)
	}
	for _, w := range []string{"a", "año", ""} {
		if re := likely(w); re != "" {
			t.Errorf("%q: %s", w, re)
		}
	}
}
