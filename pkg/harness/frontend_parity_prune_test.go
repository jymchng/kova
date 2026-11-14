// The sweep's prune sentence, pinned on its own.
//
// TestFrontendParityWholeCorpus logs what happened to the names in
// testdata/parity_corpus_divergences.txt that no longer diverge, and that log
// line is the only place a maintainer learns a permit-list entry is stale. It
// used to print the count alone ("2 measured names now agree - prune them"),
// which is honest but not actionable, and which commit b5a3b2c's message then
// mis-read as the opposite of what the code does ("a listed name that starts
// agreeing fails the test"). This test pins the sentence so the next edit to it
// is a decision: it names the entries, it sorts them (so two runs over the same
// tree log the same bytes), and it says "progress, not a failure" so the
// direction cannot be described backwards again.
package harness

import (
	"strings"
	"testing"
)

func TestPruneNoteNamesTheStaleEntries(t *testing.T) {
	cases := []struct {
		name     string
		prunable []string
		want     string
	}{
		{
			name:     "nothing to prune is stated positively",
			prunable: nil,
			want:     "every listed name still diverges",
		},
		{
			name:     "one entry, singular",
			prunable: []string{"tests/integration/test_from_generic.kova"},
			want: "1 measured name now agrees - progress, not a failure - prune it: " +
				"tests/integration/test_from_generic.kova",
		},
		{
			name: "several entries are sorted, not map-ordered",
			prunable: []string{
				"tests/integration/test_gc_live_set.kova",
				"tests/acceptance/ergonomics_slicing/main.kova",
			},
			want: "2 measured names now agree - progress, not a failure - prune them: " +
				"tests/acceptance/ergonomics_slicing/main.kova, tests/integration/test_gc_live_set.kova",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := pruneNote(tc.prunable)
			if got != tc.want {
				t.Fatalf("pruneNote(%q)\n got: %s\nwant: %s", tc.prunable, got, tc.want)
			}
		})
	}
}

// The sentence must not be reworded into the claim b5a3b2c made about it. This
// guard is deliberately a substring check on the rendered sentence rather than a
// comment: the commit message that got this wrong was written by reading the
// code, and this sentence is the words that were misread.
func TestPruneNoteDoesNotCallAgreementAFailure(t *testing.T) {
	got := strings.ToLower(pruneNote([]string{"a.kova"}))
	for _, forbidden := range []string{"fails the test", "failure of the test", "must fail"} {
		if strings.Contains(got, forbidden) {
			t.Fatalf("the prune sentence reads as a failure (%q): %s", forbidden, got)
		}
	}
	if !strings.Contains(got, "progress, not a failure") {
		t.Fatalf("the prune sentence must say which direction is a failure, and that this is not it: %s", got)
	}
}
