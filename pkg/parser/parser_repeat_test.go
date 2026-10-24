package parser

import (
	"strings"
	"testing"
	"time"

	"github.com/kova/kova-compiler/pkg/diagnostics"
	"github.com/kova/kova-compiler/pkg/source"
)

// This file pins the two properties of errorf's duplicate rule: a diagnostic
// that repeats an already-reported span+message is reported once (so a cascade
// of nested unclosed delimiters is one message, not one per nesting level), and
// no *distinct* diagnostic is lost in the process.
//
// The shapes below used to be bounded only by maxParseErrors: 2000 unclosed `{`
// in a function body reported `expected '}', found EOF` 999 times (once per
// unclosed brace as the recursion unwound) and 2000 unclosed `(` in a return
// expression reported `expected ')', found ;` once per level, each ending with
// the `too many syntax errors (1000); stopping` cap.

// parseWithin runs a parse on its own goroutine so a reintroduced
// non-terminating recovery loop fails the test by name instead of wedging the
// test binary, and returns the diagnostics it collected.
func parseWithin(t *testing.T, src string, limit time.Duration) *diagnostics.Bag {
	t.Helper()
	done := make(chan *diagnostics.Bag, 1)
	go func() {
		bag := diagnostics.NewBag()
		New(source.New("<test>", src), bag).ParseFile()
		done <- bag
	}()
	select {
	case bag := <-done:
		return bag
	case <-time.After(limit):
		t.Fatalf("parsing %d bytes did not terminate within %s (hang)", len(src), limit)
		return nil
	}
}

// repeatedRecoveryInputs are the two shapes that reported one identical
// diagnostic per nesting level. `want` is the message the user must still see,
// exactly once.
var repeatedRecoveryInputs = []struct {
	name string
	src  string
	want string
}{
	{
		"2000 unclosed braces in a function body",
		"fn main() { {" + strings.Repeat("{", 2000) + "}\n",
		"expected '}', found EOF",
	},
	{
		"2000 unclosed parens in a return expression",
		"fn main() -> i32 { return " + strings.Repeat("(", 2000) + "1; }\n",
		"expected ')', found ;",
	},
}

// TestRepeatedRecoveryDiagnosticIsReportedOnce is the regression test for the
// duplicate flood. Both inputs are deep enough to have exhausted the old
// maxParseErrors budget on the same message, so a regression fails on the
// count, on the cap message, or on the missing diagnostic.
func TestRepeatedRecoveryDiagnosticIsReportedOnce(t *testing.T) {
	for _, tc := range repeatedRecoveryInputs {
		t.Run(tc.name, func(t *testing.T) {
			bag := parseWithin(t, tc.src, 10*time.Second)
			got := bagMessages(bag)

			if !strings.Contains(got, tc.want) {
				t.Fatalf("expected a diagnostic containing %q, got:\n%s", tc.want, got)
			}
			if n := len(bag.Errors()); n != 1 {
				t.Fatalf("got %d diagnostics, want exactly 1 (the same message at the same span is one problem):\n%s", n, got)
			}
			if strings.Contains(got, "too many syntax errors") {
				t.Fatalf("the repeats spent the error budget instead of being reported once:\n%s", got)
			}
		})
	}
}

// TestRepeatedRecoveryKeepsDistinctDiagnostics pins the other half: dropping
// duplicates must not cost the user anything that is *not* a duplicate. A
// cascade of 500 unclosed braces is dropped to one message, and the two
// malformed declarations written after it - which are different messages at
// different spans - must still be reported.
//
// Before the duplicate rule the cascade itself spent 500 of the 1000-error
// budget, so this input was only one bad declaration away from the cap.
func TestRepeatedRecoveryKeepsDistinctDiagnostics(t *testing.T) {
	src := "fn main() { {" + strings.Repeat("{", 500) + "}\n" +
		"fn bad() -> i32 { return ; }\n" +
		"struct S { n: }\n"

	bag := parseWithin(t, src, 10*time.Second)
	got := bagMessages(bag)

	if strings.Contains(got, "too many syntax errors") {
		t.Fatalf("500 repeats of one message exhausted the budget:\n%s", got)
	}
	for _, want := range []string{
		"expected '}', found EOF",       // the cascade, reported once
		"expected expression, found ->", // `fn bad() -> i32` after it
		"expected expression, found struct",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("lost the distinct diagnostic %q, got:\n%s", want, got)
		}
	}
	if n := len(bag.Errors()); n > 10 {
		t.Errorf("got %d diagnostics for three problems, want a small bounded set:\n%s", n, got)
	}
}

// TestErrorfDropsOnlyExactRepeats is the white-box check on the rule itself: the
// duplicate key is span *and* message, so two different messages at one span and
// the same message at two spans are all kept.
func TestErrorfDropsOnlyExactRepeats(t *testing.T) {
	src := source.New("<test>", "fn main() {}\n")
	bag := diagnostics.NewBag()
	p := New(src, bag)

	first := diagnostics.Span{
		Start: diagnostics.Position{File: "<test>", Line: 1, Column: 1, Offset: 0},
		End:   diagnostics.Position{File: "<test>", Line: 1, Column: 2, Offset: 1},
	}
	second := diagnostics.Span{
		Start: diagnostics.Position{File: "<test>", Line: 1, Column: 5, Offset: 4},
		End:   diagnostics.Position{File: "<test>", Line: 1, Column: 6, Offset: 5},
	}

	p.errorf(diagnostics.EParse002, first, "boom %d", 1)
	p.errorf(diagnostics.EParse002, first, "boom %d", 1)  // dropped: same span, same message
	p.errorf(diagnostics.EParse002, first, "boom %d", 2)  // kept: same span, different message
	p.errorf(diagnostics.EParse002, second, "boom %d", 1) // kept: different span, same message

	if n := len(bag.Errors()); n != 3 {
		t.Fatalf("got %d diagnostics, want 3 (only the exact repeat is dropped):\n%s", n, bagMessages(bag))
	}
	if p.errCount != 3 {
		t.Errorf("errCount = %d, want 3: a dropped repeat must not spend the budget", p.errCount)
	}
	if p.repeatedErrors != 1 {
		t.Errorf("repeatedErrors = %d, want 1", p.repeatedErrors)
	}
}

// TestErrorfGivesUpAfterEndlessRepeats pins the termination half of the rule.
// Duplicates no longer spend maxParseErrors, so the repeats themselves are
// bounded: a parser that keeps reporting one diagnostic without progressing
// stops reporting and reports the give-up state through halted()/atEnd(), which
// is what every recovery loop consults.
func TestErrorfGivesUpAfterEndlessRepeats(t *testing.T) {
	src := source.New("<test>", "fn main() {}\n")
	bag := diagnostics.NewBag()
	p := New(src, bag)
	span := diagnostics.Span{
		Start: diagnostics.Position{File: "<test>", Line: 1, Column: 1, Offset: 0},
		End:   diagnostics.Position{File: "<test>", Line: 1, Column: 2, Offset: 1},
	}

	for i := 0; i < maxRepeatedErrors+10; i++ {
		p.errorf(diagnostics.EParse002, span, "same message, same span")
	}

	if !p.stalled {
		t.Fatalf("parser did not give up after %d repeats of one diagnostic", maxRepeatedErrors+10)
	}
	if !p.halted() {
		t.Errorf("halted() is false after the parser gave up, so recovery loops would keep running")
	}
	if n := len(bag.Errors()); n != 1 {
		t.Errorf("got %d diagnostics, want 1 (the repeats are one problem):\n%s", n, bagMessages(bag))
	}
	if strings.Contains(bagMessages(bag), "too many syntax errors") {
		t.Errorf("the repeats were reported through the budget cap:\n%s", bagMessages(bag))
	}
}

// TestRepeatedRecoveryStaysUnderTheBudgetForRealPrograms guards the chosen
// limit: a cascade that fits in the old budget must not stall the parser, so a
// file with a long-but-bounded duplicate run keeps reporting what follows it.
func TestRepeatedRecoveryStaysUnderTheBudgetForRealPrograms(t *testing.T) {
	if maxRepeatedErrors < maxParseErrors {
		t.Errorf("maxRepeatedErrors = %d < maxParseErrors = %d: a bounded cascade would stop reporting early",
			maxRepeatedErrors, maxParseErrors)
	}

	src := "fn main() { {" + strings.Repeat("{", 20) + "}\n" + "fn bad() -> i32 { return ; }\n"
	bag := parseWithin(t, src, 10*time.Second)
	if p := len(bag.Errors()); p == 0 {
		t.Fatalf("expected diagnostics for the malformed file, got none")
	}
	if strings.Contains(bagMessages(bag), "too many syntax errors") {
		t.Fatalf("a 20-brace cascade exhausted the budget:\n%s", bagMessages(bag))
	}
	if got := bagMessages(bag); !strings.Contains(got, "expected expression, found ->") {
		t.Errorf("the declaration after a 20-brace cascade was lost:\n%s", got)
	}
}
