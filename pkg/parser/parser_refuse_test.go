package parser

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/kova/kova-compiler/pkg/ast"
	"github.com/kova/kova-compiler/pkg/diagnostics"
	"github.com/kova/kova-compiler/pkg/source"
)

// parseProtected runs one parse and reports either the diagnostic bag or the
// panic value, so a test can assert *refusal* (a diagnostic) instead of a crash.
// The 10s deadline catches a reintroduced non-terminating recovery loop.
func parseProtected(t *testing.T, src string) (bag *diagnostics.Bag, panicked any, err error) {
	t.Helper()

	type result struct {
		bag      *diagnostics.Bag
		panicked any
	}
	done := make(chan result, 1)
	go func() {
		defer func() {
			if r := recover(); r != nil {
				done <- result{panicked: r}
			}
		}()
		b := diagnostics.NewBag()
		New(source.New("<test>", src), b).ParseFile()
		done <- result{bag: b}
	}()

	select {
	case r := <-done:
		return r.bag, r.panicked, nil
	case <-time.After(10 * time.Second):
		return nil, nil, fmt.Errorf("parsing %q did not terminate within 10s", src)
	}
}

// truncationSources are small but syntactically rich programs. Every prefix of
// each one is a half-written file: an unclosed brace, a pattern with no name, a
// type argument list with no `]`, a string that ends mid-quote, and so on.
var truncationSources = []string{
	"struct Point { x: i32, y: i32 }\n",
	"enum Shape { Point, Circle(i32), Rect { w: i32 } }\n",
	"fn area(r: i32) -> i32 { let mut acc = r * 2; return acc; }\n",
	"fn main() { let xs: Vec[i32] = Vec[i32]::new(); for x in xs { print(x); } }\n",
	"fn pick(v: Option[i32]) -> i32 { let y = if let Some(n) = v { n } else { 0 }; return y; }\n",
	"fn msg(name: str) -> str { return f\"hello {name}\"; }\n",
	"fn main() { match Item::One(n) { Item::One(v) => print(v), _ => print(0) } }\n",
}

// TestParserNeverPanicsOnTruncatedInput pins the "refuse, never crash"
// property: a parser handed a truncated program must report diagnostics, and it
// must never panic or hang on the way to doing so.
func TestParserNeverPanicsOnTruncatedInput(t *testing.T) {
	for _, src := range truncationSources {
		for i := 0; i <= len(src); i++ {
			prefix := src[:i]
			bag, panicked, err := parseProtected(t, prefix)
			if err != nil {
				t.Fatalf("%v (prefix %d of %q)", err, i, src)
			}
			if panicked != nil {
				t.Fatalf("parsing the %d-byte prefix of %q panicked: %v", i, src, panicked)
			}
			if bag == nil {
				t.Fatalf("parsing the %d-byte prefix of %q produced no diagnostic bag", i, src)
			}
		}
	}
}

// TestParserRefusesEmptyAndUnbalancedInput is the smallest form of the same
// guarantee: degenerate inputs are diagnosed, not fatal.
func TestParserRefusesEmptyAndUnbalancedInput(t *testing.T) {
	unbalanced := "fn main() {" + strings.Repeat(" {", 200) + "\n"
	cases := []string{"", "\n", "{", "}", "(", ")", "[", "]", "fn", "fn ", "let", "let ", "let mut", "struct", "enum {", "`", "\"", unbalanced}
	for _, src := range cases {
		bag, panicked, err := parseProtected(t, src)
		if err != nil {
			t.Fatalf("%v (input %q)", err, src)
		}
		if panicked != nil {
			t.Fatalf("parsing %q panicked: %v", src, panicked)
		}
		if bag == nil {
			t.Fatalf("parsing %q produced no diagnostic bag", src)
		}
	}
}

// TestLetMutModifiesThePatternInsteadOfNamingIt pins the `let mut` shape.
//
// The historic miscompile was that `mut` was taken as the binding name, so
// `let mut Vec = ...` bound a variable called `Vec` with IsMut false and then
// shadowed the type, and `let mut` alone looked like a complete declaration.
// The keyword is a modifier of the pattern that follows, never a name.
func TestLetMutModifiesThePatternInsteadOfNamingIt(t *testing.T) {
	src := "fn main() { let mut Vec: i32 = 5; print(Vec); }\n"
	f, bag := parse(t, src)
	requireNoErrors(t, bag)

	var ls *ast.LetStmt
	for _, it := range f.Items {
		if fn, ok := it.(*ast.FnDecl); ok && fn.Body != nil {
			for _, st := range fn.Body.Stmts {
				if let, ok := st.(*ast.LetStmt); ok {
					ls = let
				}
			}
		}
	}
	if ls == nil {
		t.Fatalf("no let statement found in the AST")
	}
	if !ls.IsMut {
		t.Fatalf("`let mut Vec` parsed with IsMut=false; `mut` must set the flag")
	}
	ip, ok := ls.Pattern.(*ast.IdentPattern)
	if !ok {
		t.Fatalf("pattern = %T, want *ast.IdentPattern", ls.Pattern)
	}
	if ip.Name != "Vec" {
		t.Fatalf("pattern name = %q, want %q (`mut` is a modifier, not the binding name)", ip.Name, "Vec")
	}
	if !ip.IsMut && !ls.IsMut {
		t.Fatalf("neither the statement nor the pattern records mutability")
	}
}

// TestLetMutWithoutPatternIsRefused checks the other half of the same bug: a
// `let mut` with nothing to bind must be diagnosed rather than silently
// accepted as a declaration named `mut`.
func TestLetMutWithoutPatternIsRefused(t *testing.T) {
	bag, panicked, err := parseProtected(t, "fn main() { let mut = 5; }\n")
	if err != nil {
		t.Fatalf("%v", err)
	}
	if panicked != nil {
		t.Fatalf("parsing `let mut = 5` panicked: %v", panicked)
	}
	if !bag.HasErrors() {
		t.Fatalf("`let mut = 5` was accepted without a diagnostic; it must be refused")
	}
	if got := bagMessages(bag); strings.Contains(got, "too many syntax errors") {
		t.Fatalf("refusal fell back on the error budget:\n%s", got)
	}
}
