package parser

import (
	"testing"

	"github.com/kova/kova-compiler/pkg/ast"
)

// TestArrayPatternParses pins the parse of a bracketed sequence pattern in a
// `let` (PRD p2-05): the written elements, the position of an optional `..` rest,
// and the name the rest binds. The rest position is recorded the same way the
// tuple pattern records it, so one mapping rule serves both.
func TestArrayPatternParses(t *testing.T) {
	cases := []struct {
		name      string
		pattern   string
		wantSubs  int
		wantRest  bool
		wantIndex int
		wantName  string
	}{
		{"fixed", "[a, b]", 2, false, -1, ""},
		{"trailing rest", "[head, ..tail]", 1, true, 1, "tail"},
		{"bare trailing rest", "[head, ..]", 1, true, 1, ""},
		{"leading rest", "[..head, last]", 1, true, 0, "head"},
		{"middle rest", "[a, ..mid, c]", 2, true, 1, "mid"},
		{"rest only", "[..]", 0, true, 0, ""},
		{"wildcards", "[_, _]", 2, false, -1, ""},
		{"nested tuple", "[(a, b), _]", 2, false, -1, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			src := "fn f(xs: [i32; 3]) { let " + tc.pattern + " = xs }"
			f, bag := parse(t, src)
			requireNoErrors(t, bag)
			fn, ok := firstItem(t, f).(*ast.FnDecl)
			if !ok {
				t.Fatalf("expected a function declaration, got %T", firstItem(t, f))
			}
			ls, ok := fn.Body.Stmts[0].(*ast.LetStmt)
			if !ok {
				t.Fatalf("expected a let statement, got %T", fn.Body.Stmts[0])
			}
			ap, ok := ls.Pattern.(*ast.ArrayPattern)
			if !ok {
				t.Fatalf("expected an array pattern, got %T", ls.Pattern)
			}
			if len(ap.Subs) != tc.wantSubs {
				t.Fatalf("subs = %d, want %d", len(ap.Subs), tc.wantSubs)
			}
			if ap.HasRest != tc.wantRest {
				t.Fatalf("HasRest = %v, want %v", ap.HasRest, tc.wantRest)
			}
			if ap.RestIndex != tc.wantIndex {
				t.Fatalf("RestIndex = %d, want %d", ap.RestIndex, tc.wantIndex)
			}
			if ap.RestName != tc.wantName {
				t.Fatalf("RestName = %q, want %q", ap.RestName, tc.wantName)
			}
		})
	}
}

// TestArrayPatternRejectsSecondRest: one pattern may contain one rest, and the
// diagnostic names the form.
func TestArrayPatternRejectsSecondRest(t *testing.T) {
	_, bag := parse(t, "fn f(xs: [i32; 3]) { let [a, .., ..] = xs }")
	if !bag.HasErrors() {
		t.Fatalf("expected an error for a second `..`")
	}
	for _, d := range bag.Errors() {
		if string(d.Code) == "E-PARSE-004" {
			return
		}
	}
	t.Fatalf("no E-PARSE-004 in: %v", bag.All())
}

// TestStatementMayStartWithParenOrBracket is the regression test for the
// statement boundary that made simultaneous assignment unspellable.
//
// The parser is whitespace-insensitive, so `let a = 1` followed by
// `(a, b) = (b, a)` used to parse as the single expression `1(a, b)` and then
// fail on the `=`. A call or an index now does not continue an expression across
// a line break, so a statement may begin with `(` or `[` - which is exactly how
// PRD p2-05 writes a swap and an array target list.
func TestStatementMayStartWithParenOrBracket(t *testing.T) {
	cases := []struct {
		name string
		src  string
	}{
		{
			name: "paren target after a let",
			src:  "fn main() {\n    let a = 1\n    (a) = 3\n}",
		},
		{
			name: "tuple target after a let",
			src:  "fn main() {\n    let a = 1\n    let b = 2\n    (a, b) = (b, a)\n}",
		},
		{
			name: "array target after a let",
			src:  "fn main() {\n    let a = 1\n    [a] = [3]\n}",
		},
		{
			// The statement before the target ends with `]`. A span's end is the
			// start of the token after the expression, so comparing the bracket
			// against the *span* made `[0, 0]` swallow the next line's `(s[0],
			// b)` as a call and left the `=` a syntax error; the comparison has
			// to be with the last consumed token.
			name: "paren target after an array let",
			src:  "fn main() {\n    let s = [0, 0]\n    let b = 0\n    (s[0], b) = (1, 2)\n}",
		},
		{
			name: "paren target after a call let",
			src:  "fn pick() -> i32 { return 1 }\nfn main() {\n    let n = pick()\n    let m = 0\n    (n, m) = (m, n)\n}",
		},
		{
			name: "array target after an array let",
			src:  "fn main() {\n    let s = [0, 0]\n    [s[0], s[1]] = [1, 2]\n}",
		},
		{
			name: "call result statement after a let",
			src:  "fn main() {\n    let a = 1\n    (a == 1).assert()\n}",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, bag := parse(t, tc.src)
			requireNoErrors(t, bag)
		})
	}
}

// TestCallStillContinuesOnTheSameLine guards the other side of that rule: a call
// or an index stays a postfix operator when its bracket is on the line of the
// callee, including a multi-line argument list.
func TestCallStillContinuesOnTheSameLine(t *testing.T) {
	cases := []string{
		"fn f(a: i32) -> i32 { return a }\nfn main() { let x = f(1) }",
		"fn f(a: i32, b: i32) -> i32 { return a }\nfn main() { let x = f(\n 1,\n 2) }",
		"fn main() { let xs = [1, 2]\n let v = xs[0] }",
		"fn main() { let xs = [[1], [2]]\n let v = xs[\n 0] }",
	}
	for _, src := range cases {
		_, bag := parse(t, src)
		requireNoErrors(t, bag)
	}
}
