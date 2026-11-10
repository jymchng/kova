package harness

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// Storing through a pointer is written `*p = v`. That sentence has now been true
// in three places at once - the type chapter where a dereference became an
// assignable place, the statement chapter where the line rule is stated, and the
// runtime ABI chapter where a runtime author reads it while porting C - and they
// did not agree: chapter 03 and chapter 05 documented the unparenthesised
// spelling while chapter 08 still told the reader that `*p = v` "is currently a
// parse error" and that the store "has to be parenthesised". A reader who
// believed chapter 08 wrote a workaround for a grammar gap that no longer
// existed.
//
// Documentation that contradicts the compiler is not caught by the compiler, so
// it is caught here, the same way the borrow-check residue guard catches its
// own family: every sentence that names both a pointer store and a parenthesis
// or a parse failure has to be a sentence about how it *used* to be.
//
// The guard is deliberately about claims, not about characters. `(*(buf + i)) = v`
// remains a legal and sometimes clearer spelling, so the parenthesis itself may
// appear anywhere; what may not appear is a present-tense requirement.

// pointerStoreMarkers name the subject: a sentence has to be about storing
// through a pointer before its wording is judged.
var pointerStoreMarkers = []string{
	"*p",
	"**p",
	"(**",
	"through a pointer",
	"pointer store",
	"dereference",
}

// parseFailureClaims present the unparenthesised store as something the parser
// refuses.
var parseFailureClaims = regexp.MustCompile(`(?i)(E-PARSE-016|parse error|does not parse|fails to parse|syntax error|cannot be parsed)`)

// parensOrRequirement catches the other half: a sentence that makes the
// parenthesised spelling mandatory, or the plain one unavailable.
var parensOrRequirement = regexp.MustCompile(`(?i)(parenthes|has to be written|must be written|only spelling|only form)`)

// correctiveWords make a sentence a statement about the past or about a choice
// rather than a requirement. They are the ones chapters 03, 05 and 08 use.
var correctiveWords = regexp.MustCompile(`(?i)\b(no|not|never|nor|needs|needed|either|was|were|used to|no longer|instead|choice|optional|preferred|works|work|accepted|means exactly)\b`)

// TestSpecDoesNotClaimPointerStoresNeedParens fails when a chapter tells the
// reader that a store through a pointer has to be parenthesised, or that the
// unparenthesised spelling does not parse.
func TestSpecDoesNotClaimPointerStoresNeedParens(t *testing.T) {
	root := repoRoot(t)
	chapters, err := filepath.Glob(filepath.Join(root, "spec", "*.md"))
	if err != nil {
		t.Fatalf("glob spec/: %v", err)
	}
	if len(chapters) < 12 {
		t.Fatalf("found %d spec chapters, expected at least 12", len(chapters))
	}
	judged := 0
	for _, path := range chapters {
		body, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		rel, _ := filepath.Rel(root, path)
		for _, claim := range sentencesOf(string(body)) {
			if !mentionsPointerStore(claim) {
				continue
			}
			judged++
			// A parse failure alone is not enough: chapters 02, 05 and 09 list
			// `E-PARSE-016` as a registry row, and a registry row is not a claim
			// about pointer stores. The sentence has to make the parenthesis
			// mandatory as well.
			if !parseFailureClaims.MatchString(claim) && !parensOrRequirement.MatchString(claim) {
				continue
			}
			if correctiveWords.MatchString(claim) {
				continue
			}
			t.Errorf("%s: presents parenthesising a pointer store as required (%s):\n  %s\n\n"+
				"A dereference is an assignment target like any other place, so `*p = v` parses and checks "+
				"at any depth (chapter 03 §4.5, chapter 05 §12.3-12.4). Say what a reader should write; "+
				"if the old restriction is worth recording, record it in the past tense.",
				filepath.ToSlash(rel), firstMatch(claim, parseFailureClaims, parensOrRequirement), strings.TrimSpace(claim))
		}
	}
	if judged < 3 {
		t.Fatalf("only %d spec sentences were about storing through a pointer; the walk is not reaching the chapters", judged)
	}
}

// TestSpecChaptersAgreeThatPointerStoresNeedNoParens is the positive half. A
// guard that only forbids the wrong sentence is satisfied by a chapter that has
// been emptied of the right one, and the three chapters that a runtime author
// reads in order - 03 for the type, 05 for the statement, 08 for the ABI - each
// have to spell the plain store and say the parenthesis is a choice.
func TestSpecChaptersAgreeThatPointerStoresNeedNoParens(t *testing.T) {
	root := repoRoot(t)
	choice := []string{
		"no parentheses",
		"needs no parentheses",
		"never required",
		"not required",
		"not a requirement",
		"either is accepted",
	}
	for _, chapter := range []string{"03-types.md", "05-items-and-statements.md", "08-runtime-abi.md"} {
		body, err := os.ReadFile(filepath.Join(root, "spec", chapter))
		if err != nil {
			t.Fatalf("read spec/%s: %v", chapter, err)
		}
		text := string(body)
		lower := strings.ToLower(text)
		if !strings.Contains(text, "`*p = v`") {
			t.Errorf("spec/%s never shows the plain store `*p = v`.", chapter)
		}
		found := false
		for _, phrase := range choice {
			if strings.Contains(lower, phrase) {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("spec/%s shows `*p = v` but never says the parenthesised spelling is optional "+
				"(one of %q would do). A reader who cannot tell whether the parenthesis is required "+
				"writes it everywhere, which is the workaround this guard exists to end.", chapter, choice)
		}
	}
}

// mentionsPointerStore reports whether a sentence is about storing through a
// pointer at all.
func mentionsPointerStore(sentence string) bool {
	lower := strings.ToLower(sentence)
	for _, marker := range pointerStoreMarkers {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

// firstMatch names the phrase that made a sentence a violation, so the failure
// says which wording to fix.
func firstMatch(sentence string, patterns ...*regexp.Regexp) string {
	for _, p := range patterns {
		if m := p.FindString(sentence); m != "" {
			return "matched " + m
		}
	}
	return "no direct match"
}
