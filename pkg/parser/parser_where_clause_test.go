package parser

import (
	"testing"

	"github.com/kova/kova-compiler/pkg/ast"
	"github.com/kova/kova-compiler/pkg/diagnostics"
)

// `where` clause lists (PRD p3-01).
//
// Section 4 asks for "multiple where predicates with commas", and before p3-01
// the parser read exactly one predicate per declaration: the clause parser
// stopped at the first comma, the caller then wanted `{` or `;`, and a list was
// a syntax error ("expected function body or ';'"). A constraint that fails to
// parse is worse than one that fails to check, because the compiler never gets
// as far as knowing what the user asked for - so the list is pinned here, in the
// package that decides it, as well as end to end in
// tests/integration/test_where_clause.kova.

// fnDeclOf returns the single function declaration a source parses to.
func fnDeclOf(t *testing.T, src string) (*ast.FnDecl, *diagnostics.Bag) {
	t.Helper()
	f, bag := parse(t, src)
	for _, item := range f.Items {
		if fn, ok := item.(*ast.FnDecl); ok {
			return fn, bag
		}
	}
	t.Fatalf("no function declaration among %d item(s)", len(f.Items))
	return nil, bag
}

// TestParseWhereClauseList parses two predicates in one `where` and checks that
// the list is preserved in order: the parser is the only place that knows the
// user wrote two constraints on one line, so dropping one here would silently
// weaken the declaration.
func TestParseWhereClauseList(t *testing.T) {
	fn, bag := fnDeclOf(t, `trait Read {}
trait Debug {}
fn process[T, U](a: T, b: U) -> i32 where T: Read, U: Debug {
    return 1
}`)
	requireNoErrors(t, bag)
	if len(fn.WhereClauses) != 2 {
		t.Fatalf("expected 2 where predicates, got %d", len(fn.WhereClauses))
	}
	first := fn.WhereClauses[0]
	if got := typeNameOf(first.Target); got != "T" {
		t.Errorf("first predicate target = %q, want T", got)
	}
	if len(first.Bounds) != 1 || typeNameOf(first.Bounds[0]) != "Read" {
		t.Errorf("first predicate bounds = %v, want [Read]", first.Bounds)
	}
	second := fn.WhereClauses[1]
	if got := typeNameOf(second.Target); got != "U" {
		t.Errorf("second predicate target = %q, want U", got)
	}
	if len(second.Bounds) != 1 || typeNameOf(second.Bounds[0]) != "Debug" {
		t.Errorf("second predicate bounds = %v, want [Debug]", second.Bounds)
	}
}

// TestParseWhereClauseListWithPlusBounds covers the two axes of one list at
// once: several `+`-joined bounds per predicate and several predicates.
func TestParseWhereClauseListWithPlusBounds(t *testing.T) {
	fn, bag := fnDeclOf(t, `trait Read {}
trait Debug {}
trait Write {}
trait Clone {}
fn process[T, U](a: T, b: U) -> i32
where
    T: Read + Debug,
    U: Write + Clone,
{
    return 1
}`)
	requireNoErrors(t, bag)
	if len(fn.WhereClauses) != 2 {
		t.Fatalf("expected 2 where predicates, got %d", len(fn.WhereClauses))
	}
	if len(fn.WhereClauses[0].Bounds) != 2 {
		t.Errorf("first predicate bounds = %d, want 2", len(fn.WhereClauses[0].Bounds))
	}
	if len(fn.WhereClauses[1].Bounds) != 2 {
		t.Errorf("second predicate bounds = %d, want 2", len(fn.WhereClauses[1].Bounds))
	}
}

// TestParseWhereClauseEachPredicateHasItsOwnSpan pins that a diagnostic about
// the second predicate can point at the second predicate. Sharing the `where`
// token's span would send every message about a list to its first word.
func TestParseWhereClauseEachPredicateHasItsOwnSpan(t *testing.T) {
	fn, bag := fnDeclOf(t, `trait Read {}
trait Debug {}
fn process[T](a: T) -> i32 where T: Read, T: Debug {
    return 1
}`)
	requireNoErrors(t, bag)
	if len(fn.WhereClauses) != 2 {
		t.Fatalf("expected 2 where predicates, got %d", len(fn.WhereClauses))
	}
	first, second := fn.WhereClauses[0].Span.Start, fn.WhereClauses[1].Span.Start
	if first.Offset == second.Offset {
		t.Fatalf("both predicates share offset %d: a diagnostic cannot name which one is wrong",
			first.Offset)
	}
	if second.Offset < first.Offset {
		t.Fatalf("second predicate starts at offset %d, before the first at %d", second.Offset, first.Offset)
	}
}

// TestParseWhereClauseOnImplList covers the impl spelling, which is a different
// production in the parser: a list there has to parse as well as on a function.
func TestParseWhereClauseOnImplList(t *testing.T) {
	f, bag := parse(t, `trait Show {}
trait Read {}
struct Box[T] { v: T }
impl[T] Show for Box[T] where T: Read, T: Read {
    fn show(self) -> i32 { return 1 }
}`)
	requireNoErrors(t, bag)
	var impl *ast.ImplDecl
	for _, item := range f.Items {
		if id, ok := item.(*ast.ImplDecl); ok {
			impl = id
		}
	}
	if impl == nil {
		t.Fatal("no impl declaration parsed")
	}
	if len(impl.WhereClauses) != 2 {
		t.Fatalf("expected 2 impl where predicates, got %d", len(impl.WhereClauses))
	}
}

// TestParseWhereClauseMixOfPredicateAndBound pins that the compile-time
// predicate form (`N > 0`) and the trait-bound form live in the same list.
func TestParseWhereClauseMixOfPredicateAndBound(t *testing.T) {
	fn, bag := fnDeclOf(t, `trait Read {}
fn scale[comptime N: i32, T](x: T) -> i32 where N > 0, T: Read {
    return N
}`)
	requireNoErrors(t, bag)
	if len(fn.WhereClauses) != 2 {
		t.Fatalf("expected 2 predicates, got %d", len(fn.WhereClauses))
	}
	if !fn.WhereClauses[0].IsPredicate {
		t.Errorf("first clause should be a compile-time predicate, got bounds %v", fn.WhereClauses[0].Bounds)
	}
	if fn.WhereClauses[1].IsPredicate {
		t.Errorf("second clause should be a trait bound")
	}
}

// TestParseWhereClauseWithoutAConstraint pins E-WHERE-PARSE: `where T` states
// nothing, and accepting it would mean the declaration says it has a constraint
// while the checker has nothing to enforce.
func TestParseWhereClauseWithoutAConstraint(t *testing.T) {
	_, bag := parse(t, `fn f[T](x: T) -> i32 where T {
    return 1
}`)
	if !hasParseCode(bag, diagnostics.EWhereParse) {
		t.Fatalf("expected %s, got %v", diagnostics.EWhereParse, bag.All())
	}
}

// TestParseWhereClauseEmpty pins the other shape of the same mistake: the
// keyword with no clause at all.
func TestParseWhereClauseEmpty(t *testing.T) {
	_, bag := parse(t, `fn f[T](x: T) -> i32 where {
    return 1
}`)
	if !hasParseCode(bag, diagnostics.EWhereParse) {
		t.Fatalf("expected %s, got %v", diagnostics.EWhereParse, bag.All())
	}
}

// typeNameOf renders the last path segment of a type reference, which is all
// these tests need: they check which name was written, not how it resolves.
func typeNameOf(t ast.Type) string {
	switch v := t.(type) {
	case *ast.NamedType:
		if len(v.Path) == 0 {
			return ""
		}
		return v.Path[len(v.Path)-1]
	case *ast.PrimitiveType:
		return v.Name
	}
	return ""
}

// hasParseCode reports whether the bag holds a diagnostic with the given code.
func hasParseCode(bag *diagnostics.Bag, code diagnostics.Code) bool {
	for _, d := range bag.All() {
		if d.Code == code {
			return true
		}
	}
	return false
}
