package parser

import (
	"testing"

	"github.com/kova/kova-compiler/pkg/ast"
)

// The shapes an assignment statement may write through, at the parse level.
//
// `*p = v` used to be `E-PARSE-016` ("expected expression, found =") while
// `(*p) = v` and `*p += v` parsed, because the leading `*` of a statement was
// taken for the start of a multiplication whose left operand was missing. The
// unary branch of parseUnary now consumes it as a DerefExpr, so the plain
// spelling - the one every header write of the ported runtime wants - reaches
// parseExprStmt's assignment detection like any other target.
//
// These cases pin the AST, not just "it parsed": the assignment must keep the
// dereference as its Target (with Op "=" for the plain form and "+=" for the
// compound one), because a rewrite that folded `*p` into a temporary would
// silently turn a store into a no-op. Whether a target is *assignable* is a
// static rule checked in sema (`isAssignablePlace`); `p[i] = v` therefore
// parses here even though indexing a raw pointer is `E-CALL-077` there, since
// the parser's job is the shape.
func TestAssignmentThroughEveryPlaceShape(t *testing.T) {
	// want describes the Target the statement must carry.
	type want func(t *testing.T, target ast.Expr)
	deref := func(levels int) want {
		return func(t *testing.T, target ast.Expr) {
			t.Helper()
			cur := target
			for i := 0; i < levels; i++ {
				d, ok := cur.(*ast.DerefExpr)
				if !ok {
					t.Fatalf("level %d of the target is %T, want *ast.DerefExpr", i, cur)
				}
				cur = d.Inner
			}
			if _, ok := cur.(*ast.Ident); !ok {
				t.Fatalf("innermost target is %T, want *ast.Ident", cur)
			}
		}
	}
	field := func(t *testing.T, target ast.Expr) {
		t.Helper()
		f, ok := target.(*ast.FieldExpr)
		if !ok {
			t.Fatalf("target is %T, want *ast.FieldExpr", target)
		}
		if _, ok := f.Recv.(*ast.DerefExpr); !ok {
			t.Fatalf("field receiver is %T, want the parenthesised *ast.DerefExpr", f.Recv)
		}
	}
	index := func(t *testing.T, target ast.Expr) {
		t.Helper()
		if _, ok := target.(*ast.IndexExpr); !ok {
			t.Fatalf("target is %T, want *ast.IndexExpr", target)
		}
	}

	cases := []struct {
		name string
		stmt string
		op   string
		want want
	}{
		{"bare dereference", `*p = v;`, "=", deref(1)},
		{"two dereferences", `**p = v;`, "=", deref(2)},
		{"parenthesised dereference", `(*p) = v;`, "=", deref(1)},
		{"field of a dereference", `(*h).f = v;`, "=", field},
		{"element of an indexable", `p[i] = v;`, "=", index},
		{"compound assign through a dereference", `*p += v;`, "+=", deref(1)},
		{"structured value assigned through a dereference", `*p = H { a: 1 };`, "=", deref(1)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f, bag := parse(t, "fn f() { "+tc.stmt+" }")
			requireNoErrors(t, bag)
			fn, ok := firstItem(t, f).(*ast.FnDecl)
			if !ok {
				t.Fatalf("first item is %T, want *ast.FnDecl", firstItem(t, f))
			}
			as, ok := fn.Body.Stmts[0].(*ast.AssignStmt)
			if !ok {
				t.Fatalf("%q parsed as %T, want *ast.AssignStmt", tc.stmt, fn.Body.Stmts[0])
			}
			if as.Op != tc.op {
				t.Errorf("%q parsed with Op %q, want %q", tc.stmt, as.Op, tc.op)
			}
			tc.want(t, as.Target)
		})
	}
}

// TestAssignmentTargetThatIsNotAPlaceStillParses pins the *parse* half of the
// other side: `*p + 1 = v` is syntactically an assignment whose target is a sum,
// so the parser accepts it and sema is what rejects it
// (`TestAssignmentTargetMustBeAPlace` in pkg/sema). The two halves are pinned
// together so neither can drift into claiming the other's rule.
func TestAssignmentTargetThatIsNotAPlaceStillParses(t *testing.T) {
	f, bag := parse(t, `fn f() { *p + 1 = v; }`)
	requireNoErrors(t, bag)
	fn, ok := firstItem(t, f).(*ast.FnDecl)
	if !ok {
		t.Fatalf("first item is %T, want *ast.FnDecl", firstItem(t, f))
	}
	as, ok := fn.Body.Stmts[0].(*ast.AssignStmt)
	if !ok {
		t.Fatalf("statement is %T, want *ast.AssignStmt", fn.Body.Stmts[0])
	}
	if _, ok := as.Target.(*ast.BinaryExpr); !ok {
		t.Fatalf("target is %T, want the *ast.BinaryExpr the source wrote", as.Target)
	}
}

// A `*` that starts a line begins a statement when that line carries an
// assignment, and continues the expression above it otherwise.
//
// Newlines do not terminate statements in Kova - a statement ends where the next
// token cannot continue it - and `*` can always continue one, so `*p = v` written
// under a semicolon-less `let` used to be glued to the statement above it
// (`malloc(16) * p`) and then rejected at its `=` with E-PARSE-016. The
// disambiguation has to be made somewhere; here it is made only for a `*` that
// starts a line, and only in favour of the statement reading when an assignment
// operator appears later on that same line. These cases pin both directions, so
// the rule cannot be "fixed" by breaking multi-line products.
func TestDerefAssignmentStartsAStatementOnItsOwnLine(t *testing.T) {
	src := `fn f() {
    let p: *u8 = malloc(16)
    *p = 1u8
    **p = 2u8
    println((*p) as i32)
}`
	f, bag := parse(t, src)
	requireNoErrors(t, bag)
	fn, ok := firstItem(t, f).(*ast.FnDecl)
	if !ok {
		t.Fatalf("first item is %T, want *ast.FnDecl", firstItem(t, f))
	}
	if len(fn.Body.Stmts) != 4 {
		t.Fatalf("body has %d statements, want 4 (a `let` and three more); "+
			"a `*` on its own line must not be swallowed by the statement above it",
			len(fn.Body.Stmts))
	}
	for i, wantLevels := range map[int]int{1: 1, 2: 2} {
		as, ok := fn.Body.Stmts[i].(*ast.AssignStmt)
		if !ok {
			t.Fatalf("statement %d is %T, want *ast.AssignStmt", i, fn.Body.Stmts[i])
		}
		cur := as.Target
		for levels := 0; levels < wantLevels; levels++ {
			d, ok := cur.(*ast.DerefExpr)
			if !ok {
				t.Fatalf("statement %d: target level %d is %T, want *ast.DerefExpr", i, levels, cur)
			}
			cur = d.Inner
		}
	}
}

// TestMultiLineProductStaysAProduct is the other half: a `*` moved to the next
// line, with no assignment operator on it, is still a multiplication.
func TestMultiLineProductStaysAProduct(t *testing.T) {
	src := `fn f() -> i32 {
    let a: i32 = 2
    let x: i32 = a
        * 3
    let y: i32 = a
        * 4; let z: i32 = 5
    return x + y + z
}`
	f, bag := parse(t, src)
	requireNoErrors(t, bag)
	fn, ok := firstItem(t, f).(*ast.FnDecl)
	if !ok {
		t.Fatalf("first item is %T, want *ast.FnDecl", firstItem(t, f))
	}
	// `let a = 2`, the two products, `let z = 5` and the `return`.
	if len(fn.Body.Stmts) != 5 {
		t.Fatalf("body has %d statements, want 5: a product split over two lines must "+
			"not be cut in two by the new rule", len(fn.Body.Stmts))
	}
	for _, i := range []int{1, 2} {
		ls, ok := fn.Body.Stmts[i].(*ast.LetStmt)
		if !ok {
			t.Fatalf("statement %d is %T, want *ast.LetStmt", i, fn.Body.Stmts[i])
		}
		if _, ok := ls.Init.(*ast.BinaryExpr); !ok {
			t.Fatalf("initializer of statement %d is %T, want the *ast.BinaryExpr product",
				i, ls.Init)
		}
	}
}
