package sema

import "testing"

// Comprehensions and their scopes (PRD p2-10).
//
// A comprehension binds its element variables for its own clauses only, exactly
// as a `for` statement's pattern is bound for its body. checkComprehension used to
// define the variable in the *enclosing* scope instead, which had two
// consequences, both silent:
//
//   - The variable stayed visible after the comprehension. `let v = [x for x in
//     xs]` followed by `println(x)` type-checked, and the `x` it printed was the
//     loop variable of a loop that had already finished.
//   - A second comprehension reusing the name did not get its own variable.
//     Scope.Define refuses to overwrite a name, so the new LocalVar was created,
//     carried on the ComprehensionExpr and written by the emitter, while the
//     value expression still resolved to the *first* comprehension's variable -
//     whose slot held the last element of the first loop. `[x * 2 for x in [1, 2,
//     3]]` then `[x * 3 for x in [10, 20, 30]]` collected 9, 9, 9 instead of 30,
//     60, 90.
//
// Each `for` clause gets a scope of its own, nested inside the previous clause's,
// which is what makes `[.. for row in grid for cell in row]` resolve `row` in the
// inner clause's iterable and what stops an inner clause from shadowing by
// accident.
//
// The emitter half is pkg/e2e/e2e_comprehension_iterables_test.go and the
// executable half is tests/integration/test_comprehension_iterables.kova (whose
// two array comprehensions share the name `x` on purpose).

// comprehensionOf returns the ComprehensionExpr a `let` statement in `fn main`
// initializes, at statement index i.
func comprehensionOf(t *testing.T, prog *Program, i int) *ComprehensionExpr {
	t.Helper()
	fn := findFunction(t, prog, "main")
	if fn == nil || fn.Body == nil || len(fn.Body.Stmts) <= i {
		t.Fatalf("function main has no statement %d", i)
	}
	ls, ok := fn.Body.Stmts[i].(*LetStmt)
	if !ok {
		t.Fatalf("statement %d is %T, want *LetStmt", i, fn.Body.Stmts[i])
	}
	ce, ok := ls.Init.(*ComprehensionExpr)
	if !ok {
		t.Fatalf("statement %d initializes to %T, want *ComprehensionExpr", i, ls.Init)
	}
	return ce
}

// TestComprehensionRebindsItsVariablePerComprehension is the regression: two
// comprehensions that both bind `x` must own two different variables, and the
// second one's value expression must read the second one's variable.
func TestComprehensionRebindsItsVariablePerComprehension(t *testing.T) {
	prog, bag := analyze(t, `fn main() {
    let a = [x * 2 for x in [1, 2, 3]]
    let b = [x * 3 for x in [10, 20, 30]]
    println(len(a))
    println(len(b))
}
`)
	requireNoErrors(t, bag)
	first := comprehensionOf(t, prog, 0)
	second := comprehensionOf(t, prog, 1)
	fv, sv := first.Clauses[0].Var, second.Clauses[0].Var
	if fv == nil || sv == nil {
		t.Fatalf("a comprehension has no loop variable: %+v / %+v", fv, sv)
	}
	if fv == sv {
		t.Fatalf("both comprehensions bind the same LocalVar %q, so the second body "+
			"would read the first loop's slot", sv.Name)
	}
	// The value expression is `x * 3`, whose left operand is the variable the
	// body will read.
	bin, ok := second.Expr.(*BinaryExpr)
	if !ok {
		t.Fatalf("the value expression is %T, want *BinaryExpr", second.Expr)
	}
	ref, ok := bin.L.(*VarExpr)
	if !ok {
		t.Fatalf("the value expression's left operand is %T, want *VarExpr", bin.L)
	}
	if ref.Var != sv {
		got := "<nil>"
		if ref.Var != nil {
			got = ref.Var.Name
		}
		t.Fatalf("the second comprehension's body reads %s, not the variable it binds (%q)",
			got, sv.Name)
	}
}

// TestComprehensionVariableIsScopedToTheComprehension pins the other half: the
// element variable does not survive the comprehension.
func TestComprehensionVariableIsScopedToTheComprehension(t *testing.T) {
	_, bag := analyze(t, `fn main() {
    let a = [x for x in [1, 2, 3]]
    println(x)
}
`)
	if !bag.HasErrors() {
		t.Fatalf("the comprehension's loop variable leaked into the enclosing block: "+
			"`println(x)` after the comprehension was accepted, errors=%v", bag.All())
	}
}

// TestComprehensionNestedClauseScopes pins the clause scopes of a nested
// comprehension: each clause owns a variable, and a later clause resolves names in
// the scope the earlier clauses created - so the inner clause walks the outer
// clause's variable rather than something resolved before the loop started.
func TestComprehensionNestedClauseScopes(t *testing.T) {
	prog, bag := analyze(t, `fn main() {
    let grid = [[1, 2], [3, 4]]
    let flat = [cell * 2 for row in grid for cell in row if cell > 0]
    println(len(flat))
}
`)
	requireNoErrors(t, bag)
	ce := comprehensionOf(t, prog, 1)
	if len(ce.Clauses) != 2 {
		t.Fatalf("Clauses = %d, want 2", len(ce.Clauses))
	}
	outer, inner := ce.Clauses[0].Var, ce.Clauses[1].Var
	if outer == nil || inner == nil {
		t.Fatalf("a clause has no loop variable: %+v / %+v", outer, inner)
	}
	if outer == inner {
		t.Fatalf("both clauses bind the same LocalVar %q", inner.Name)
	}
	iter, ok := ce.Clauses[1].Iter.(*VarExpr)
	if !ok {
		t.Fatalf("the inner clause's iterable is %T, want *VarExpr", ce.Clauses[1].Iter)
	}
	if iter.Var != outer {
		t.Fatalf("the inner clause walks %q, not the outer clause's variable %q",
			iter.Var.Name, outer.Name)
	}
	if len(ce.Clauses[1].Filters) != 1 {
		t.Fatalf("the inner clause has %d filters, want 1", len(ce.Clauses[1].Filters))
	}
}

// TestComprehensionClauseCannotSeeLaterVariables pins the other direction: a
// clause is checked in the scope of the clauses *before* it, so a reference to a
// later clause's variable is an undefined name rather than a read of a slot that
// has not been written yet.
func TestComprehensionClauseCannotSeeLaterVariables(t *testing.T) {
	_, bag := analyze(t, `fn main() {
    let xs = [1, 2]
    let bad = [x + y for x in xs for y in xs]
    println(len(bad))
}
`)
	// `y` is fine there (it is the second clause's own variable, used in the
	// value expression); the rejected spelling names a variable no clause
	// binds.
	if bag.HasErrors() {
		t.Fatalf("a legal nested comprehension was rejected: errors=%v", bag.All())
	}
	_, bag2 := analyze(t, `fn main() {
    let xs = [1, 2]
    let bad = [x + y for x in ys2 for y in xs]
    println(len(bad))
}
`)
	if !bag2.HasErrors() {
		t.Fatalf("a clause read an undefined name and was accepted: errors=%v", bag2.All())
	}
}

// TestComprehensionFilterMustBeBool pins section 8's filter rule: a filter is a
// condition, so a non-bool filter is rejected like any other condition.
func TestComprehensionFilterMustBeBool(t *testing.T) {
	_, bag := analyze(t, `fn main() {
    let xs = [x for x in [1, 2] if x]
    println(len(xs))
}
`)
	if !bag.HasErrors() {
		t.Fatalf("a non-bool filter was accepted: errors=%v", bag.All())
	}
}
