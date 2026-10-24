package sema

import (
	"strings"
	"testing"

	"github.com/kova/kova-compiler/pkg/ast"
	"github.com/kova/kova-compiler/pkg/diagnostics"
	"github.com/kova/kova-compiler/pkg/parser"
	"github.com/kova/kova-compiler/pkg/source"
)

// Tests for the pattern-form fallback at the end of checkPattern.
//
// checkPattern used to end in a silent `return &WildPat{}`: every ast.Pattern
// kind it did not lower was turned into an *irrefutable* wildcard with no
// diagnostic at all. The arm then matched every value and silently swallowed
// the arms after it at run time, while the exhaustiveness pass counted it as a
// catch-all - the exact defect goal #18 removed from the other side, where a
// *rejected* pattern was read as a catch-all.
//
// The only kind that can reach that branch today is *ast.RangePattern
// (`1..=5 => ...`), which the parser does not produce. The form is *rejected*
// rather than implemented: Kova expresses a range with an arm guard
// (`n if n >= 1 && n <= 5 => ...`), which the language already supports. These
// tests therefore build the ast.RangePattern node directly, which is also why
// they pin the *latent* contract: whatever form is added to ast.Pattern next
// must produce a diagnostic instead of being accepted as a catch-all.

// rangeSpan is the span the tests attach to a `1..=5` pattern. It is not the
// zero span, so the diagnostic can be shown to point at the pattern.
var rangeSpan = diagnostics.Span{
	Start: diagnostics.Position{File: "<pattern-test>", Line: 4, Column: 9, Offset: 41},
	End:   diagnostics.Position{File: "<pattern-test>", Line: 4, Column: 14, Offset: 46},
}

func testRangePattern() *ast.RangePattern {
	return &ast.RangePattern{
		Base:      ast.Base{S: rangeSpan},
		Lo:        &ast.IntLit{Base: ast.Base{S: rangeSpan}, Raw: "1", Value: 1},
		Hi:        &ast.IntLit{Base: ast.Base{S: rangeSpan}, Raw: "5", Value: 5},
		Inclusive: true,
	}
}

// testPatternChecker returns the minimum checker the unsupported-pattern path
// touches: a diagnostic bag and the program that owns it. Only the bag is used
// there, so no symbol or type has to be registered.
func testPatternChecker(bag *diagnostics.Bag) *checker {
	prog := &Program{Bag: bag, Types: NewTypeTable(), Symbols: NewSymbolTable()}
	return newChecker(prog)
}

// TestUnsupportedRangePatternIsRejectedWithSpan is the goal's direct
// regression test: a range pattern must be *rejected* with a diagnostic at the
// pattern's own span. Before the fix the call returned a plain `&WildPat{}` and
// put nothing in the bag, i.e. the pattern was accepted as an irrefutable
// catch-all.
func TestUnsupportedRangePatternIsRejectedWithSpan(t *testing.T) {
	bag := diagnostics.NewBag()
	c := testPatternChecker(bag)

	got := c.checkPattern(testRangePattern(), c.prog.Types.I32)

	errs := bag.Errors()
	if len(errs) != 1 {
		t.Fatalf("expected exactly one diagnostic for a range pattern, got %d: %v", len(errs), bag.All())
	}
	if !strings.Contains(errs[0].Message, "unsupported pattern form") {
		t.Errorf("expected an \"unsupported pattern form\" diagnostic, got %q", errs[0].Message)
	}
	if !strings.Contains(errs[0].Message, "range pattern") {
		t.Errorf("expected the diagnostic to name the range pattern, got %q", errs[0].Message)
	}
	if dSpan := errs[0].Span; dSpan != rangeSpan {
		t.Errorf("expected the diagnostic at the pattern's span %+v, got %+v", rangeSpan, dSpan)
	}
	if warns := bag.Warnings(); len(warns) != 0 {
		t.Errorf("an unsupported pattern form must not warn, got %v", warns)
	}

	// The lowered placeholder must not be a catch-all: that is precisely the
	// bug. It is the same `WildPat{Rejected: true}` the enum/builtin/struct
	// rejections use.
	wp, ok := got.(*WildPat)
	if !ok {
		t.Fatalf("expected the rejected placeholder *WildPat, got %T", got)
	}
	if !wp.Rejected {
		t.Fatalf("expected WildPat{Rejected: true}; a plain WildPat is treated as a catch-all")
	}
	if patternCoverage(got, c.prog.Types.I32, matchDomain{}, map[string]bool{}).irrefutable {
		t.Errorf("a rejected range pattern must not count as an irrefutable catch-all")
	}
	if !patternHasRejection(got) {
		t.Errorf("patternHasRejection must recognise the rejected placeholder")
	}
}

// TestRangePatternArmEmitsNoDerivedDiagnostics runs the whole front end over a
// real match whose first arm has been replaced by a range pattern (the parser
// cannot produce one), and asserts that the arm yields exactly the
// unsupported-pattern error - no bogus `unreachable match arm` warning for the
// arms that follow it, and no bogus missing-variant error. Before the fix this
// program type-checked with no error at all and reported the *second* arm as
// dead code.
func TestRangePatternArmEmitsNoDerivedDiagnostics(t *testing.T) {
	src := `enum Shape { Circle(i32), Point }

fn f(s: Shape) -> i32 {
    match s {
        Shape::Circle(_) => 1,
        Shape::Point => 0,
    }
}
`
	bag := diagnostics.NewBag()
	sf := source.New("<pattern-test>", src)
	p := parser.New(sf, bag)
	f := p.ParseFile()
	if bag.HasErrors() {
		t.Fatalf("test source must parse cleanly, got: %v", bag.All())
	}

	arms := matchArmsOfFirstFunction(t, f)
	if len(arms) != 2 {
		t.Fatalf("expected the parsed match to have 2 arms, got %d", len(arms))
	}
	// The first arm becomes the unparsable-in-source range pattern.
	arms[0].Pattern = testRangePattern()

	Analyze([]*ast.File{f}, bag)

	errs := bag.Errors()
	if len(errs) != 1 {
		t.Fatalf("expected exactly the unsupported-pattern error, got %d: %v", len(errs), bag.All())
	}
	if !strings.Contains(errs[0].Message, "unsupported pattern form") {
		t.Fatalf("expected an \"unsupported pattern form\" diagnostic, got %q", errs[0].Message)
	}
	if warns := bag.Warnings(); len(warns) != 0 {
		t.Fatalf("the rejected range arm must not produce dead-arm warnings, got %v", warns)
	}
	for _, d := range bag.All() {
		if strings.Contains(d.Message, "non-exhaustive match") {
			t.Fatalf("the rejected range arm must not produce a missing-variant error, got %q", d.Message)
		}
	}
}

// TestPlainWildPatIsStillACatchAll is the control: the fix must only change
// what an *unsupported* pattern means. A real `_` arm is still irrefutable, so
// it still makes a following arm dead code.
func TestPlainWildPatIsStillACatchAll(t *testing.T) {
	src := `enum Shape { Circle(i32), Point }

fn f(s: Shape) -> i32 {
    match s {
        _ => 1,
        Shape::Point => 0,
    }
}
`
	_, bag := analyze(t, src)
	requireNoErrors(t, bag)
	warns := bag.Warnings()
	if len(warns) != 1 || !strings.Contains(warns[0].Message, "unreachable match arm") {
		t.Fatalf("a genuine wildcard arm must still make the following arm dead code, got: %v", bag.All())
	}
}

// matchArmsOfFirstFunction returns the arms of the first match statement in the
// first function's body.
func matchArmsOfFirstFunction(t *testing.T, f *ast.File) []ast.MatchArm {
	t.Helper()
	for _, item := range f.Items {
		fn, ok := item.(*ast.FnDecl)
		if !ok || fn.Body == nil {
			continue
		}
		for _, st := range fn.Body.Stmts {
			if m, ok := st.(*ast.MatchStmt); ok {
				return m.Arms
			}
		}
	}
	t.Fatalf("no match statement found in the first function body")
	return nil
}
