package sema

import (
	"strings"
	"testing"

	"github.com/kova/kova-compiler/pkg/diagnostics"
)

// Tests for Python-style unpacking (PRD p2-05): destructuring `let` patterns and
// simultaneous assignment.
//
// Both are lowered by desugaring in the checker into a temporary binding of the
// whole value plus one ordinary statement per name or target, so these tests
// assert the *shape* that lowering produces: the temporaries, the projections,
// the binding types, and that the right-hand side is evaluated exactly once.

// unpackMain returns the lowered `main` of a source string.
func unpackMain(t *testing.T, src string) *Function {
	t.Helper()
	prog, bag := analyze(t, src)
	requireNoErrors(t, bag)
	for _, m := range prog.Modules {
		for _, fn := range m.Functions {
			if fn.Name == "main" {
				return fn
			}
		}
	}
	t.Fatalf("main not found")
	return nil
}

// countExprKind counts how many HIR expressions of a given shape a block
// contains, walking statements one level into lets and assignments.
func countCalls(b *Block) int {
	n := 0
	for _, s := range b.Stmts {
		if ls, ok := s.(*LetStmt); ok && ls.Init != nil {
			if _, isCall := ls.Init.(*CallExpr); isCall {
				n++
			}
		}
	}
	return n
}

// TestUnpackTupleBindsEveryElement: `let (a, b) = pair` introduces both names
// with the elements' types. Before p2-05 the pattern was accepted and bound
// nothing, so `println(a)` reported `undefined name a` while `let (a, b) = ...`
// itself looked fine.
func TestUnpackTupleBindsEveryElement(t *testing.T) {
	fn := unpackMain(t, `fn main() {
    let pair = (11, 22)
    let (a, b) = pair
    println(a)
    println(b)
}
`)
	// The block is: let pair, let __unpack1, let a, let b, println(a), println(b).
	var names []string
	for _, s := range fn.Body.Stmts {
		if ls, ok := s.(*LetStmt); ok {
			names = append(names, ls.Name)
		}
	}
	want := []string{"pair", "__unpack1", "a", "b"}
	if strings.Join(names, ",") != strings.Join(want, ",") {
		t.Fatalf("bindings = %v, want %v", names, want)
	}
	for _, s := range fn.Body.Stmts {
		ls, ok := s.(*LetStmt)
		if !ok || ls.Var == nil {
			continue
		}
		if ls.Name != "a" && ls.Name != "b" {
			continue
		}
		if ls.Var.Type == nil || ls.Var.Type.String() != "i32" {
			t.Fatalf("%s has type %v, want i32", ls.Name, ls.Var.Type)
		}
	}
}

// TestUnpackArrayRestIsASliceView: the `..rest` element of an array pattern
// binds a `&[T]` view (PRD p2-05 section 11), not a copy.
func TestUnpackArrayRestIsASliceView(t *testing.T) {
	fn := unpackMain(t, `fn main() {
    let xs = [1, 2, 3]
    let [head, ..tail] = xs
    println(head)
    println(len(tail))
}
`)
	var restTy *Type
	for _, s := range fn.Body.Stmts {
		ls, ok := s.(*LetStmt)
		if !ok {
			continue
		}
		if ls.Name == "tail" && ls.Var != nil {
			restTy = ls.Var.Type
		}
	}
	if restTy == nil {
		t.Fatalf("the rest element did not bind `tail`")
	}
	if restTy.Kind != TypeSlice {
		t.Fatalf("rest has type %v (kind %v), want a slice", restTy, restTy.Kind)
	}
	if restTy.Elem == nil || restTy.Elem.String() != "i32" {
		t.Fatalf("rest element type = %v, want i32", restTy.Elem)
	}
	// The rest is read with the slice lowering of PRD p2-04, which is where its
	// bounds guarantee comes from.
	foundSlice := false
	for _, s := range fn.Body.Stmts {
		ls, ok := s.(*LetStmt)
		if !ok || ls.Name != "tail" {
			continue
		}
		_, foundSlice = ls.Init.(*SliceExpr)
	}
	if !foundSlice {
		t.Fatalf("the rest binding is not lowered as a slice expression")
	}
}

// TestUnpackRuntimeLengthElementsAreChecked: a slice or a `Vec` knows its length
// only at run time, and an ordinary index (`xs[i]`) carries no run-time check for
// an array or a slice, so the elements a pattern names before its `..` are read
// through a *one-element slice view* - the checked p2-04 lowering. Without that,
// `let [first, ..rest] = emptyVec` dereferenced the Vec's data pointer before the
// rest got a chance to panic, and `let [a, b] = shortSlice` read past the end and
// printed stack garbage.
func TestUnpackRuntimeLengthElementsAreChecked(t *testing.T) {
	src := `fn main() {
    let xs = [1, 2, 3]
    let s = xs[..]
    let [first, second, ..rest] = s
    println(first)
    println(second)
    println(len(rest))
}
`
	fn := unpackMain(t, src)
	// Each named element must be `s[i..i+1][0]`: an index expression whose
	// receiver is a slice view of exactly that one element.
	checked := 0
	for _, s := range fn.Body.Stmts {
		ls, ok := s.(*LetStmt)
		if !ok || (ls.Name != "first" && ls.Name != "second") {
			continue
		}
		ie, ok := ls.Init.(*IndexExpr)
		if !ok {
			t.Fatalf("%s is not lowered as an index expression: %T", ls.Name, ls.Init)
		}
		if idx, ok := ie.Idx.(*IntLit); !ok || idx.Val != 0 {
			t.Fatalf("%s is not indexed at 0 of its one-element view", ls.Name)
		}
		view, ok := ie.Recv.(*SliceExpr)
		if !ok {
			t.Fatalf("%s reads through %T, not the checked one-element slice view", ls.Name, ie.Recv)
		}
		if view.Hi == nil {
			t.Fatalf("%s takes an open-ended slice, which cannot prove the element exists", ls.Name)
		}
		checked++
	}
	if checked != 2 {
		t.Fatalf("%d element bindings went through the checked view, want 2", checked)
	}

	// A fixed-size array's length is proven at compile time, so it keeps the
	// plain index and pays nothing for a check it cannot fail.
	fn = unpackMain(t, `fn main() {
    let xs = [1, 2, 3]
    let [a, b, ..rest] = xs
    println(a)
    println(b)
    println(len(rest))
}
`)
	for _, s := range fn.Body.Stmts {
		ls, ok := s.(*LetStmt)
		if !ok || (ls.Name != "a" && ls.Name != "b") {
			continue
		}
		if ie, ok := ls.Init.(*IndexExpr); !ok || ie.Recv == nil {
			t.Fatalf("%s on an array is not a plain index: %T", ls.Name, ls.Init)
		} else if _, isSlice := ie.Recv.(*SliceExpr); isSlice {
			t.Fatalf("%s on an array pays for a run-time check it cannot fail", ls.Name)
		}
	}
}

// TestUnpackSwapEvaluatesTheRightHandSideOnce: the value is bound to a temporary
// before any target is written, which is what makes a swap work and what makes
// `(a, b) = (b, a + b)` read the old values for both elements.
func TestUnpackSwapEvaluatesTheRightHandSideOnce(t *testing.T) {
	fn := unpackMain(t, `fn pair() -> (i32, i32) { return (1, 2) }
fn main() {
    let mut a = 1
    let mut b = 2
    (a, b) = pair()
}
`)
	calls := countCalls(fn.Body)
	if calls != 1 {
		t.Fatalf("the right-hand side is evaluated %d time(s), want exactly 1", calls)
	}
	// The temporary binding comes before both assignments.
	var order []string
	for _, s := range fn.Body.Stmts {
		switch v := s.(type) {
		case *LetStmt:
			order = append(order, "let "+v.Name)
		case *AssignStmt:
			order = append(order, "assign")
		}
	}
	want := "let a,let b,let __unpack1,assign,assign"
	if got := strings.Join(order, ","); got != want {
		t.Fatalf("lowering order = %q, want %q", got, want)
	}
}

// TestUnpackDiagnostics pins the code and wording of each way a destructuring
// statement can be wrong, so a later change cannot quietly re-code one.
func TestUnpackDiagnostics(t *testing.T) {
	cases := []struct {
		name string
		src  string
		code diagnostics.Code
		want string
	}{
		{
			name: "tuple arity",
			src:  "fn main() { let (a, b) = (1, 2, 3)\n println(a) }",
			code: diagnostics.EUnpackArity,
			want: "tuple pattern binds 2 element(s), but the value is a 3-tuple",
		},
		{
			name: "array arity",
			src:  "fn main() { let [a, b] = [1, 2, 3]\n println(a) }",
			code: diagnostics.EUnpackArity,
			want: "array pattern binds 2 element(s), but the value has 3",
		},
		{
			name: "duplicate binding",
			src:  "fn main() { let (a, a) = (1, 2)\n println(a) }",
			code: diagnostics.EUnpackDup,
			want: "duplicate binding `a`",
		},
		{
			name: "unknown field",
			src:  "struct P { x: i32 }\nfn main() { let P { y } = P { x: 1 }\n println(1) }",
			code: diagnostics.EUnpackField,
			want: "unknown field `y`",
		},
		{
			name: "struct field omitted without `..`",
			src:  "struct P { x: i32, y: i32 }\nfn main() { let P { x } = P { x: 1, y: 2 }\n println(x) }",
			code: diagnostics.EUnpackField,
			want: "write `..` to ignore the rest",
		},
		{
			name: "rest not last on a slice",
			src:  "fn main() { let xs = [1, 2]\n let [..r, last] = xs[..]\n println(last) }",
			code: diagnostics.EUnpackRest,
			want: "the `..` rest must come last",
		},
		{
			name: "slice pattern with no rest",
			src:  "fn main() { let xs = [1, 2]\n let [a, b] = xs[..]\n println(a) }",
			code: diagnostics.EUnpackRest,
			want: "a slice or `Vec` pattern needs a `..` rest",
		},
		{
			name: "Vec pattern with no rest",
			src:  "fn main() { let mut v: Vec<i32> = Vec::new[i32]()\n v.push(1)\n let [a] = v\n println(a) }",
			code: diagnostics.EUnpackRest,
			want: "a slice or `Vec` pattern needs a `..` rest",
		},
		{
			name: "duplicate assignment target",
			src:  "fn main() { let mut a = 1\n (a, a) = (1, 2) }",
			code: diagnostics.EUnpackDup,
			want: "duplicate target `a`",
		},
		{
			name: "non-place assignment target",
			src:  "fn main() { let mut b = 1\n (1, b) = (2, 3) }",
			code: diagnostics.EType001,
			want: "cannot assign to this expression",
		},
		{
			name: "refutable let pattern",
			src:  "fn main() { let x = 1\n let 1 = x }",
			code: diagnostics.EType001,
			want: "must be irrefutable",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, bag := analyze(t, tc.src)
			errs := bag.Errors()
			if len(errs) == 0 {
				t.Fatalf("expected a diagnostic, got none")
			}
			for _, e := range errs {
				if e.Code == tc.code && strings.Contains(e.Message, tc.want) {
					return
				}
			}
			t.Fatalf("no %s mentioning %q in: %v", tc.code, tc.want, errs)
		})
	}
}

// TestUnpackRejectedArityDoesNotCascade: a pattern that was already diagnosed
// still introduces its names, so the statements after it do not each report
// `undefined name` - one mistake reads as one diagnostic.
func TestUnpackRejectedArityDoesNotCascade(t *testing.T) {
	_, bag := analyze(t, `fn main() {
    let (a, b) = (1, 2, 3)
    println(a)
    println(b)
}
`)
	errs := bag.Errors()
	if len(errs) != 1 {
		t.Fatalf("expected exactly one diagnostic, got %d: %v", len(errs), errs)
	}
	if errs[0].Code != diagnostics.EUnpackArity {
		t.Fatalf("code = %s, want %s", errs[0].Code, diagnostics.EUnpackArity)
	}
}

// TestUnpackComptimeIsRefused: a `comptime let` binds a single name, and saying
// so is better than binding nothing.
func TestUnpackComptimeIsRefused(t *testing.T) {
	_, bag := analyze(t, `fn main() {
    comptime let (a, b) = (1, 2)
    println(a)
}
`)
	requireErrorContaining(t, bag, "`comptime let` binds a single name")
}

// TestArrayPatternInMatchNeedsASequence: an array pattern in a `match` arm is
// supported since p2-07, so what is left to report is a scrutinee that is not a
// sequence. Before p2-07 the arm form was refused outright ("it binds elements in
// a `let` or a destructuring assignment"); now only the *type* can be wrong, and
// the message names the three sequence types that work.
func TestArrayPatternInMatchNeedsASequence(t *testing.T) {
	_, bag := analyze(t, `fn main() {
    let xs = [1, 2]
    match xs[0] {
        [a, b] => println(a)
        _ => println(0)
    }
}
`)
	errs := bag.Errors()
	if len(errs) != 1 {
		t.Fatalf("expected exactly one diagnostic, got %d: %v", len(errs), errs)
	}
	if errs[0].Code != diagnostics.EUnpackArity {
		t.Fatalf("code = %s, want %s", errs[0].Code, diagnostics.EUnpackArity)
	}
	requireErrorContaining(t, bag, "array pattern requires an array, a slice or a `Vec`")
}

// TestArrayPatternInMatchIsAccepted: the shape p2-07 adds. An arm may fail, so a
// sequence pattern is a legal arm pattern over an array, a slice or a `Vec`, with
// or without a rest element, and it binds the elements it names.
func TestArrayPatternInMatchIsAccepted(t *testing.T) {
	_, bag := analyze(t, `fn main() {
    let xs = [1, 2]
    match xs {
        [a, b] => println(a + b)
        [only, ..] => println(only)
        _ => println(0)
    }
}
`)
	if errs := bag.Errors(); len(errs) != 0 {
		t.Fatalf("a sequence pattern in a match arm was rejected: %v", errs)
	}
}
