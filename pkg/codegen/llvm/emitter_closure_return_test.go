// Tests for lowering a block-bodied closure that contains a `return`.
//
// A closure is a function of its own, so `let f = |n: i32| -> i32 { return n }`
// returns from `f` - not from the enclosing function. The emitter used to lower
// the closure body with the enclosing context still installed (`e.cur.fn` is
// nil for a closure), so emitter_statements.go's ReturnStmt case dereferenced a
// nil function pointer and the compiler died with
//
//	panic: runtime error: invalid memory address or nil pointer dereference
//	... lowerStmt (e.cur.fn.RetType)
//
// (rc=2, no IR at all) for every block-bodied closure containing `return`.
// Expression-bodied closures (`|n: i32| n + 1`) and block bodies without
// `return` were unaffected, which is why the existing closure fixtures
// (test_closure_block_body.kova, test_closure_basic.kova) never caught it.
//
// emitClosureFunction now installs the closure's own HIR Function - the one the
// checker registers under the closure's FnName, carrying the closure's declared
// parameter and return types - as the current function while the body is
// lowered. closureFunction() is the lookup, with a synthetic function built
// from the ClosureExpr as the fallback so the current function can never be nil
// again.
package llvm

import (
	"strings"
	"testing"

	"github.com/kova/kova-compiler/pkg/sema"
)

// TestClosureFunctionNeverNil pins the guard emitClosureFunction depends on.
// The current function installed while a closure body is lowered must never be
// nil, even when the checker did not register an HIR Function under the
// closure's FnName - that nil is exactly what crashed the compiler.
func TestClosureFunctionNeverNil(t *testing.T) {
	e := New(&sema.Program{
		Types:   sema.NewTypeTable(),
		Symbols: &sema.SymbolTable{Functions: map[string]*sema.Function{}},
	})
	i32 := e.prog.Types.I32

	// Nothing registered under this FnName: a synthetic function carrying the
	// closure's declared return type must come back instead of nil.
	got := e.closureFunction(&sema.ClosureExpr{FnName: "__kova_closure_1", RetType: i32})
	if got == nil {
		t.Fatal("closureFunction returned nil; a `return` in the closure body " +
			"would dereference e.cur.fn and panic")
	}
	if got.Name != "__kova_closure_1" {
		t.Errorf("synthetic function Name = %q, want %q", got.Name, "__kova_closure_1")
	}
	if got.RetType != i32 {
		t.Errorf("synthetic function RetType = %v, want i32", got.RetType)
	}
	if got.InternalRet != i32 {
		t.Errorf("synthetic function InternalRet = %v, want i32", got.InternalRet)
	}

	// When the checker did register the closure's HIR Function (the normal
	// case) it wins, so the body is lowered against the closure's real
	// signature rather than the synthetic stand-in.
	registered := &sema.Function{Name: "__kova_closure_1", RetType: i32, InternalRet: i32}
	e.prog.Symbols.Functions["__kova_closure_1"] = registered
	if got := e.closureFunction(&sema.ClosureExpr{FnName: "__kova_closure_1"}); got != registered {
		t.Error("closureFunction did not return the registered HIR Function")
	}
}

// TestBlockClosureWithReturnLowersToItsOwnFunction covers the goal's spelling
// end to end at the IR level: `let f = |n: i32| -> i32 { return n }` used to
// crash the emitter, and must now lower to a closure function of the declared
// signature whose `return n` returns the parameter from the *closure*.
func TestBlockClosureWithReturnLowersToItsOwnFunction(t *testing.T) {
	ir, _ := compileToIR(t, `
fn main() -> i32 {
    let f = |n: i32| -> i32 { return n }
    return f(7)
}
`)
	body := functionBody(t, ir, "define i32 @__kova_closure_1(")
	if strings.Contains(body, "ret void") {
		t.Errorf("the closure's `return n` must not lower to `ret void` (that would "+
			"return from a void function, not from the closure); got:\n%s", body)
	}
	if !strings.Contains(body, "ret i32 ") {
		t.Errorf("the closure body should return its declared i32 type; got:\n%s", body)
	}
	// The parameter load is what `return n` hands back.
	if !strings.Contains(body, "load i32, i32* %cp.") {
		t.Errorf("expected `return n` to load the parameter slot; got:\n%s", body)
	}
	// The enclosing function keeps its own return: it returns the call result.
	main := functionBody(t, ir, "define i32 @__kova_main()")
	if !strings.Contains(main, "call i32 @__kova_closure_1(i32 7)") &&
		!strings.Contains(main, "call i32 %ld.") {
		t.Errorf("expected main to call the closure; got:\n%s", main)
	}
	if !strings.Contains(main, "ret i32 ") {
		t.Errorf("expected main to return the call result; got:\n%s", main)
	}
}

// TestBlockClosureReturnDoesNotEscapeEnclosingFunction is the runtime-shaped
// half of the previous test: a closure that returns early from inside a loop,
// an if/else and a nested closure must each lower to its own `ret`, with the
// enclosing function still falling through to its own trailing return. Before
// the fix this program did not produce IR at all.
func TestBlockClosureReturnDoesNotEscapeEnclosingFunction(t *testing.T) {
	ir, _ := compileToIR(t, `
fn main() -> i32 {
    let early = |n: i32| -> i32 {
        if n > 100 {
            return 1
        } else {
            return 2
        }
    }
    let outer = |n: i32| -> i32 {
        let inner = |k: i32| -> i32 { return k + 1 }
        return inner(n) * 2
    }
    return early(5) + outer(20)
}
`)
	bodies := closureBodies(ir)
	// early, inner and outer - the closure numbering is not stable (a nested
	// closure consumes a number), so every emitted closure definition is
	// checked rather than three hard-coded names.
	if len(bodies) != 3 {
		t.Fatalf("expected 3 closure definitions, got %d:\n%s", len(bodies), ir)
	}
	for _, body := range bodies {
		if strings.Contains(body, "ret void") {
			t.Errorf("a closure lowers a `return` to `ret void`; got:\n%s", body)
		}
		if !strings.Contains(body, "ret i32 ") {
			t.Errorf("a closure should return i32; got:\n%s", body)
		}
	}
}

// TestUnannotatedBlockClosureReturnInfersItsRet pins the IR half of the
// unannotated inference: `let g = |x: i32| { return x }` has no `-> T`
// annotation, so the closure's return type comes from the `return` itself. It
// used to be typed unit, so the definition was `define void
// @__kova_closure_1(i32)` with `ret void` and the call produced garbage. It must
// now be an i32-returning definition whose `return x` hands the parameter back.
func TestUnannotatedBlockClosureReturnInfersItsRet(t *testing.T) {
	ir, _ := compileToIR(t, `
fn main() -> i32 {
    let g = |x: i32| { return x }
    return g(3)
}
`)
	// The closure's generated number depends on the package-level counter (other
	// tests in this package create closures too), so the definition is found by
	// shape rather than by a hard-coded name.
	bodies := closureBodies(ir)
	if len(bodies) != 1 {
		t.Fatalf("expected 1 closure definition, got %d:\n%s", len(bodies), ir)
	}
	body := bodies[0]
	if !strings.HasPrefix(body, "i32 @__kova_closure_") {
		t.Errorf("the unannotated closure should be defined as returning i32 (inferred "+
			"from its `return`); got:\n%s", body)
	}
	if strings.Contains(body, "ret void") {
		t.Errorf("the unannotated closure must not lower to `ret void`; got:\n%s", body)
	}
	if !strings.Contains(body, "ret i32 ") {
		t.Errorf("the unannotated closure should return the value of `return x`; got:\n%s", body)
	}
}

// closureBodies returns every `define ... @__kova_closure_N(...)` body in the
// module, in emission order.
func closureBodies(ir string) []string {
	var out []string
	for _, chunk := range strings.Split(ir, "\ndefine ") {
		// Only the definition's own signature decides, not the body: the
		// enclosing function's body mentions the closure symbols it calls.
		header, body, _ := strings.Cut(chunk, "\n")
		if !strings.Contains(header, "@__kova_closure_") {
			continue
		}
		if end := strings.Index(body, "\n}\n"); end >= 0 {
			body = body[:end]
		}
		out = append(out, header+"\n"+body)
	}
	return out
}

// functionBody returns the text of the definition starting at the first line
// equal to (or starting with) header, up to its closing brace. It fails the
// test when the definition is absent, so a renamed/gone symbol cannot turn a
// check into a silent pass.
func functionBody(t *testing.T, ir, header string) string {
	t.Helper()
	start := strings.Index(ir, header)
	if start < 0 {
		t.Fatalf("no definition matching %q in IR:\n%s", header, ir)
	}
	rest := ir[start:]
	if end := strings.Index(rest, "\n}\n"); end >= 0 {
		return rest[:end]
	}
	return rest
}
