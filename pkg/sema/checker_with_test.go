package sema

import (
	"strings"
	"testing"

	"github.com/kova/kova-compiler/pkg/diagnostics"
)

// Tests for `with` (PRD p3-09).
//
// The property most of these protect is the one the whole design turns on: a
// `with` is *lowered*, not given its own cleanup path. The checker rewrites it
// into `let` bindings plus a `try { .. } finally { .. }`, so the release runs on
// every exit edge because p3-08's already-tested `finally` machinery runs it -
// and because the synthesized `finally` lists the closes in reverse order, the
// release order is the reverse of acquisition without the emitter knowing what a
// context manager is.
//
// That makes the desugar itself worth pinning: if a later change reorders the
// closes, or starts acquiring lazily inside the body, the runtime guarantee in
// PRD section 8 breaks while every diagnostic test still passes. The tests below
// therefore inspect the lowered HIR, not only the diagnostics.

// withPrelude declares the protocol and one resource type whose `close` records
// what it released, so a test can tell which resources a block owns.
const withPrelude = `
trait ContextManager {
    fn close(self);
}

struct Res {
    tag: i32
}

impl ContextManager for Res {
    fn close(self) {
        println(f"close {self.tag}")
    }
}

struct Plain {
    v: i32
}
`

// withFuncBody returns the HIR body of the root module's function `name`.
func withFuncBody(t *testing.T, prog *Program, name string) *Block {
	t.Helper()
	for _, m := range prog.Modules {
		for _, fn := range m.Functions {
			if fn.Name == name {
				return fn.Body
			}
		}
	}
	t.Fatalf("function %s not found", name)
	return nil
}

// withLoweredWith returns the `try` a `with` statement was lowered to, which is
// the last statement of the block the checker synthesized for it.
func withLoweredWith(t *testing.T, body *Block) *TryCatch {
	t.Helper()
	if body == nil {
		t.Fatal("function has no body")
	}
	for _, s := range body.Stmts {
		es, ok := s.(*ExprStmt)
		if !ok {
			continue
		}
		be, ok := es.X.(*BlockExpr)
		if !ok || be.Block == nil {
			continue
		}
		if n := len(be.Block.Stmts); n > 0 {
			if tc, ok := be.Block.Stmts[n-1].(*TryCatch); ok {
				return tc
			}
		}
	}
	t.Fatal("no lowered `with` (an ExprStmt wrapping a BlockExpr ending in a TryCatch) found")
	return nil
}

// TestWithResourceIsAccepted is the baseline positive: a type with an
// `impl ContextManager` is a resource, and a `with` over it type-checks with
// nothing to report - not even the unused warning, because the body reads the
// binding.
func TestWithResourceIsAccepted(t *testing.T) {
	_, bag := analyze(t, withPrelude+`
fn main() {
    with r = Res { tag: 7 } {
        println(r.tag)
    }
}`)
	requireNoErrors(t, bag)
	if hasCode(bag, diagnostics.WWithUnused) {
		t.Errorf("W-WITH-UNUSED reported for a binding the body reads: %v", bag.All())
	}
}

// TestWithNonResourceIsRejected is PRD section 13's "a non-resource type is
// rejected": `Plain` has no impl, so there is no `close` to run and the cleanup
// the block promises could not exist.
func TestWithNonResourceIsRejected(t *testing.T) {
	_, bag := analyze(t, withPrelude+`
fn main() {
    with p = Plain { v: 1 } {
        println(p.v)
    }
}`)
	if !hasCode(bag, diagnostics.EWithTrait) {
		t.Fatalf("a `with` over a type with no ContextManager impl was accepted: %v", bag.All())
	}
	// The message asks the reader to paste the type into an `impl`, so it has
	// to name the type as they wrote it: the bare name, with no module
	// qualifier. (A root-module type's recorded path is `.::Plain`, and every
	// diagnostic that printed a type used to inherit that prefix; Type.String
	// now trims it - see displayTypePath - so the qualifier must not reappear.)
	if msg := bag.All()[0].Message; !strings.Contains(msg, "Plain") || strings.Contains(msg, ".::") {
		t.Errorf("E-WITH-TRAIT should name the type as `Plain`, got %q", msg)
	}
}

// TestWithWithoutProtocolNamesTheImport: a program that never loads
// `std::context` has no protocol type at all, so every resource is a
// non-resource in the same way - but the reader's fix is different, so the
// message names the import instead of repeating "does not implement".
func TestWithWithoutProtocolNamesTheImport(t *testing.T) {
	_, bag := analyze(t, `
fn main() {
    with x = 5 {
        println(x)
    }
}`)
	if !hasCode(bag, diagnostics.EWithTrait) {
		t.Fatalf("a `with` with no declared protocol was accepted: %v", bag.All())
	}
	if msg := bag.All()[0].Message; !strings.Contains(msg, "use std::context") {
		t.Errorf("E-WITH-TRAIT should name the import that supplies the protocol, got %q", msg)
	}
}

// TestWithEscapeByReturn is PRD section 13's "a resource reference cannot escape
// the block": returning the resource hands the caller a value whose `close`
// already ran.
func TestWithEscapeByReturn(t *testing.T) {
	_, bag := analyze(t, withPrelude+`
fn leak() -> Res {
    with r = Res { tag: 1 } {
        return r
    }
}`)
	if !hasCode(bag, diagnostics.EWithEscape) {
		t.Fatalf("returning a `with` resource was accepted: %v", bag.All())
	}
	if msg := bag.All()[0].Message; !strings.Contains(msg, "returned") {
		t.Errorf("E-WITH-ESCAPE should say it is returned, got %q", msg)
	}
}

// TestWithEscapeByOutwardStore: a store into a binding declared outside the
// block hands the resource to a slot that outlives the cleanup, which is the
// same mistake as returning it written differently.
func TestWithEscapeByOutwardStore(t *testing.T) {
	_, bag := analyze(t, withPrelude+`
fn main() {
    let mut out = Res { tag: 0 }
    with r = Res { tag: 1 } {
        out = r
    }
    println(out.tag)
}`)
	if !hasCode(bag, diagnostics.EWithEscape) {
		t.Fatalf("storing a `with` resource into an outer binding was accepted: %v", bag.All())
	}
}

// TestWithStoreIntoItselfIsNotAnEscape guards against the escape check firing on
// a legitimate mutation of the resource inside its own block.
func TestWithStoreIntoItselfIsNotAnEscape(t *testing.T) {
	_, bag := analyze(t, withPrelude+`
fn main() {
    with mut r = Res { tag: 0 } {
        r.tag = 5
        println(r.tag)
    }
}`)
	requireNoErrors(t, bag)
}

// TestWithUnusedBindingWarns: acquiring and releasing without touching the
// binding is legal - holding a lock for a region is the point - so it is a
// warning, not an error.
func TestWithUnusedBindingWarns(t *testing.T) {
	_, bag := analyze(t, withPrelude+`
fn main() {
    with r = Res { tag: 1 } {
        println("just holding it")
    }
}`)
	requireNoErrors(t, bag)
	if !hasCode(bag, diagnostics.WWithUnused) {
		t.Fatalf("an unused `with` binding did not warn: %v", bag.All())
	}
}

// TestWithLowersToTryFinallyInReverseOrder pins the desugar. Acquisition is the
// `let`s in source order; release is one `finally` whose calls run the other way
// round, so the last resource acquired is the first released (PRD section 8).
func TestWithLowersToTryFinallyInReverseOrder(t *testing.T) {
	prog, bag := analyze(t, withPrelude+`
fn main() {
    with a = Res { tag: 1 }, b = Res { tag: 2 }, c = Res { tag: 3 } {
        println(a.tag + b.tag + c.tag)
    }
}`)
	requireNoErrors(t, bag)
	tc := withLoweredWith(t, withFuncBody(t, prog, "main"))

	if tc.Finally == nil {
		t.Fatal("the lowered `with` has no `finally`, so nothing would release the resources")
	}
	if len(tc.Finally.Stmts) != 3 {
		t.Fatalf("the synthesized `finally` closes %d resources, want 3", len(tc.Finally.Stmts))
	}
	// Each statement must be a `close` call on the binding acquired in the
	// opposite position: a, b, c were acquired in that order, so the slightly
	// confusing but correct reading of the list below is c, b, a.
	wantOrder := []string{"c", "b", "a"}
	for i, stmt := range tc.Finally.Stmts {
		es, ok := stmt.(*ExprStmt)
		if !ok {
			t.Fatalf("finally statement %d is %T, want an expression statement", i, stmt)
		}
		call, ok := es.X.(*MethodCallExpr)
		if !ok {
			t.Fatalf("finally statement %d is not a method call", i)
		}
		if call.Method == nil || call.Method.Name != "close" {
			t.Fatalf("finally statement %d does not call `close`", i)
		}
		recv, ok := call.Recv.(*VarExpr)
		if !ok {
			t.Fatalf("finally statement %d does not call close on a local", i)
		}
		if recv.Var == nil || recv.Var.Name != wantOrder[i] {
			got := "<nil>"
			if recv.Var != nil {
				got = recv.Var.Name
			}
			t.Errorf("release order: position %d closes `%s`, want `%s` (reverse of acquisition)", i, got, wantOrder[i])
		}
	}

	// The acquires are the `let`s that precede the try, in source order.
	var lets []string
	for _, s := range withFuncBody(t, prog, "main").Stmts {
		es, ok := s.(*ExprStmt)
		if !ok {
			continue
		}
		be, ok := es.X.(*BlockExpr)
		if !ok || be.Block == nil {
			continue
		}
		for _, inner := range be.Block.Stmts {
			if ls, ok := inner.(*LetStmt); ok {
				lets = append(lets, ls.Name)
			}
		}
	}
	if strings.Join(lets, ",") != "a,b,c" {
		t.Errorf("acquisition order = %v, want a,b,c (source order)", lets)
	}
}

// TestWithBodyIsTheTryBodyAndRunsInsideIt: the desugared `try`'s body must be
// the block the user wrote, because that is what puts the emitter's frame around
// it - so a `?` in the body is lowered *inside* the region and the release runs
// on the escaping edge (pinned at run time by
// tests/integration/test_with_error_edge.kova).
//
// ErrTypes stays empty here, and that is correct rather than a gap: the
// synthesized try has no catch clauses, so there is no clause for the checker to
// select and nothing for E-TRY-TYPE to compare against. The union is only
// consumed when a clause exists.
func TestWithBodyIsTheTryBodyAndRunsInsideIt(t *testing.T) {
	prog, bag := analyze(t, withPrelude+`
struct E { code: i32 }

fn fallible() -> Result<i32, E> {
    return Err(E { code: 1 })
}

fn go() -> Result<i32, E> {
    with r = Res { tag: 4 } {
        let v: i32 = fallible()?
        println(v)
    }
    return Ok(0)
}`)
	requireNoErrors(t, bag)
	tc := withLoweredWith(t, withFuncBody(t, prog, "go"))
	if tc.Body == nil {
		t.Fatal("the lowered try has no body")
	}
	// The user's block is `let v = ..?` followed by `println(v)`; the `?` site
	// must be inside this block, not hoisted out of it.
	if len(tc.Body.Stmts) != 1 {
		t.Fatalf("the try body holds %d statement(s), want 1 (`let v = fallible()?`)", len(tc.Body.Stmts))
	}
	if _, ok := tc.Body.Stmts[0].(*LetStmt); !ok {
		t.Fatalf("the try body's first statement is %T, want the user's `let`", tc.Body.Stmts[0])
	}
	if len(tc.Catches) != 0 {
		t.Errorf("the synthesized try has %d catch clause(s), want none", len(tc.Catches))
	}
}

// TestWithMultiBindingAcquiresAllBeforeTheBody: an acquire expression that fails
// later must not leave an earlier resource acquired with nothing to release it,
// which is why every acquire is a `let` before the `try` rather than a lazy
// binding inside it.
func TestWithMultiBindingAcquiresAllBeforeTheBody(t *testing.T) {
	prog, bag := analyze(t, withPrelude+`
fn main() {
    with a = Res { tag: 1 }, b = Res { tag: 2 } {
        println(a.tag + b.tag)
    }
}`)
	requireNoErrors(t, bag)
	tc := withLoweredWith(t, withFuncBody(t, prog, "main"))
	if len(tc.Finally.Stmts) != 2 {
		t.Fatalf("finally closes %d resources, want 2", len(tc.Finally.Stmts))
	}
	// The body the user wrote is `println(a.tag + b.tag)`, which a block stores
	// as its trailing expression rather than as a statement, so both slots are
	// counted: what matters is that neither acquire is in here.
	bodyLen := len(tc.Body.Stmts)
	if tc.Body.Expr != nil {
		bodyLen++
	}
	if bodyLen != 1 {
		t.Fatalf("the try body holds %d item(s), want the 1 the user wrote (the acquires must not be inside it)", bodyLen)
	}
}

// TestWithMutBindingIsAccepted: PRD section 8 says "the resource binding is
// immutable unless declared `mut`", so the `mut` spelling must be accepted and
// the plain one must still reject a store.
func TestWithMutBindingIsAccepted(t *testing.T) {
	_, bag := analyze(t, withPrelude+`
fn main() {
    with mut r = Res { tag: 0 } {
        r.tag = 1
        println(r.tag)
    }
}`)
	requireNoErrors(t, bag)
}

// TestWithHasNoImmutableBindingCheck records a measured limit rather than a
// property: PRD section 8 asks that "the resource binding is immutable unless
// declared `mut`", and this compiler does not enforce that anywhere. `let x = 1;
// x = 2` is accepted too, and so is a field store through an immutable `let`
// (both confirmed against this tree while writing this test), so the rule is
// unchecked *compiler-wide* and p3-09 inherits the hole instead of creating one.
//
// The `mut` spelling is still parsed and carried (ast.WithBinding.IsMut,
// LocalVar.IsMut), so the day assignment checking lands, `with` already carries
// the bit it needs. PRD section 21 records the deviation and the open defect.
func TestWithHasNoImmutableBindingCheck(t *testing.T) {
	_, bag := analyze(t, withPrelude+`
fn main() {
    with r = Res { tag: 0 } {
        r = Res { tag: 1 }
        println(r.tag)
    }
}`)
	if bag.HasErrors() {
		t.Fatalf("the compiler grew an immutable-binding check: remove this test and the deviation it records (%v)", bag.All())
	}
}

// TestWithResourceIsNotVisibleAfterTheBlock: the binding is scoped to the body,
// so a later use is an undefined name rather than a use-after-release that only
// shows up at run time.
func TestWithResourceIsNotVisibleAfterTheBlock(t *testing.T) {
	_, bag := analyze(t, withPrelude+`
fn main() {
    with r = Res { tag: 1 } {
        println(r.tag)
    }
    println(r.tag)
}`)
	if !bag.HasErrors() {
		t.Fatal("a `with` binding stayed visible after its block")
	}
}
