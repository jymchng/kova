package sema

import (
	"strings"
	"testing"
)

// Tests for argument-type-directed resolution of static impl-method calls.
//
// `Symbols.Functions[Owner::method]` is a single slot, so when several impls of
// one trait for one owner type declare a method of the same name, the
// last-registered impl used to win every static call. `C::conv(A { x: 10 })`
// therefore ran the `Conv[B]` conversion (observed: both spellings printed the
// last impl's result). The call site now selects the candidate whose declared
// parameter types accept the argument types, and reports a real diagnostic when
// that is ambiguous or matches nothing. Pinned executably by
// tests/integration/test_static_overload_dispatch.kova (positive),
// test_static_overload_ambiguous.kova and test_static_overload_no_match.kova
// (negative), and test_static_overload_xmod/ (positive, cross-module).

const staticOverloadPrelude = `
trait Conv[T] { fn conv(v: T) -> i32; }
struct A { x: i32 }
struct B { x: i32 }
struct C { n: i32 }
impl Conv[A] for C { fn conv(v: A) -> i32 { return v.x + 1; } }
impl Conv[B] for C { fn conv(v: B) -> i32 { return v.x + 2; } }
`

// callsInExpr collects every CallExpr reachable inside e (a CallExpr itself, or
// the arguments of a builtin such as `println`).
func callsInExpr(e Expr, out *[]*CallExpr) {
	switch x := e.(type) {
	case *CallExpr:
		*out = append(*out, x)
	case *BuiltinExpr:
		for _, a := range x.Args {
			callsInExpr(a, out)
		}
	}
}

// bodyStaticCalls returns the CallExprs of the named function's body in source
// order. A `println(C::conv(...))` is an ExprStmt while more statements follow,
// and the body's trailing expression (Block.Expr) when it is last, so both are
// walked.
func bodyStaticCalls(t *testing.T, prog *Program, fnName string) []*CallExpr {
	t.Helper()
	fn := findFn(t, prog, fnName)
	if fn.Body == nil {
		t.Fatalf("function %q has no body", fnName)
	}
	var out []*CallExpr
	for _, st := range fn.Body.Stmts {
		if es, ok := st.(*ExprStmt); ok {
			callsInExpr(es.X, &out)
		}
	}
	if fn.Body.Expr != nil {
		callsInExpr(fn.Body.Expr, &out)
	}
	return out
}

func llvmName(ce *CallExpr) string {
	if ce == nil || ce.Callee == nil {
		return "<nil>"
	}
	return ce.Callee.LLVMName
}

// TestStaticOverloadSelectsByArgumentType: each spelling of the call resolves to
// the impl whose parameter type matches the argument, so the two calls produce
// the two different results.
func TestStaticOverloadSelectsByArgumentType(t *testing.T) {
	src := staticOverloadPrelude + `
fn main() {
    println(C::conv(A { x: 10 }))
    println(C::conv(B { x: 10 }))
}
`
	prog, bag := analyze(t, src)
	requireNoErrors(t, bag)

	calls := bodyStaticCalls(t, prog, "main")
	if len(calls) != 2 {
		t.Fatalf("expected 2 static calls, got %d", len(calls))
	}
	if calls[0].Callee == nil || !strings.Contains(calls[0].Callee.LLVMName, "Conv_A_") {
		t.Errorf("call #1 resolved to %v, want the Conv[A] impl", llvmName(calls[0]))
	}
	if calls[1].Callee == nil || !strings.Contains(calls[1].Callee.LLVMName, "Conv_B_") {
		t.Errorf("call #2 resolved to %v, want the Conv[B] impl", llvmName(calls[1]))
	}
	if calls[0].Callee == calls[1].Callee {
		t.Errorf("both calls resolved to the same impl method %v", llvmName(calls[0]))
	}
}

// TestStaticOverloadAmbiguousIsReported: when two candidates accept the same
// argument type, the call is rejected with a source-spanned ambiguity
// diagnostic instead of silently running one of them, and the message names
// both colliding impls (here they differ only in the implemented trait's type
// argument, so their declared parameter types render identically).
func TestStaticOverloadAmbiguousIsReported(t *testing.T) {
	src := `
trait Conv[T] { fn conv(v: A) -> i32; }
struct A { x: i32 }
struct B { y: i32 }
struct C { n: i32 }
impl Conv[A] for C { fn conv(v: A) -> i32 { return v.x + 1; } }
impl Conv[B] for C { fn conv(v: A) -> i32 { return v.x + 2; } }
fn main() { println(C::conv(A { x: 10 })) }
`
	_, bag := analyze(t, src)
	requireErrorContaining(t, bag, "ambiguous call to C::conv")
	requireErrorContaining(t, bag,
		"ambiguous call to C::conv: 2 impl methods accept the argument types (C::conv(.::A) [Conv[A]], C::conv(.::A) [Conv[B]]); the arguments do not select one")
}

// TestStaticOverloadAmbiguousLabelsIdentifyImpls is the regression guard for the
// diagnostic's teeth: the candidates must be told apart by the implemented trait
// with its type arguments, so the user can find which two impl methods collide.
// The declared parameter types alone render identically below.
func TestStaticOverloadAmbiguousLabelsIdentifyImpls(t *testing.T) {
	twoTraitImpls := `
trait Conv[T] { fn conv(v: A) -> i32; }
struct A { x: i32 }
struct B { y: i32 }
struct C { n: i32 }
impl Conv[A] for C { fn conv(v: A) -> i32 { return v.x + 1; } }
impl Conv[B] for C { fn conv(v: A) -> i32 { return v.x + 2; } }
fn main() { println(C::conv(A { x: 10 })) }
`
	_, bag := analyze(t, twoTraitImpls)
	requireErrorContaining(t, bag, "C::conv(.::A) [Conv[A]]")
	requireErrorContaining(t, bag, "C::conv(.::A) [Conv[B]]")
}

// TestStaticOverloadInherentMethodWins: an inherent (non-trait) method of a
// given name on the owner takes priority over a trait-impl method of the same
// name, matching Rust. Both declare the same parameter type, so argument-type
// matching alone would call the combination ambiguous. The inherent method is
// selected regardless of declaration order: the trait impl and the inherent impl
// are registered under the same `Owner::method` key, and
// Symbols.Functions[Owner::method] holds whichever was declared last.
func TestStaticOverloadInherentMethodWins(t *testing.T) {
	for _, tc := range []struct {
		name string
		src  string
	}{
		{"inherent_first", `
trait Conv[T] { fn conv(v: A) -> i32; }
struct A { x: i32 }
struct C { n: i32 }
impl C { fn conv(v: A) -> i32 { return v.x + 100; } }
impl Conv[A] for C { fn conv(v: A) -> i32 { return v.x + 1; } }
fn main() { println(C::conv(A { x: 10 })) }
`},
		{"inherent_last", `
trait Conv[T] { fn conv(v: A) -> i32; }
struct A { x: i32 }
struct C { n: i32 }
impl Conv[A] for C { fn conv(v: A) -> i32 { return v.x + 1; } }
impl C { fn conv(v: A) -> i32 { return v.x + 100; } }
fn main() { println(C::conv(A { x: 10 })) }
`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			prog, bag := analyze(t, tc.src)
			requireNoErrors(t, bag)
			calls := bodyStaticCalls(t, prog, "main")
			if len(calls) != 1 {
				t.Fatalf("expected 1 static call, got %d", len(calls))
			}
			name := llvmName(calls[0])
			if calls[0].Callee == nil || !strings.Contains(name, "C_conv") {
				t.Fatalf("call resolved to %v, want the inherent C::conv method", name)
			}
			if strings.Contains(name, "Conv_A_") {
				t.Errorf("call resolved to the trait impl %v, want the inherent method", name)
			}
		})
	}
}

// TestStaticOverloadNoMatchIsReported: a static call whose argument type matches
// no candidate is rejected, naming the argument type and the candidates (each
// labelled with its implementing trait).
func TestStaticOverloadNoMatchIsReported(t *testing.T) {
	src := staticOverloadPrelude + `
fn main() { println(C::conv(5)) }
`
	_, bag := analyze(t, src)
	requireErrorContaining(t, bag, "no impl method C::conv matches the argument types (i32)")
	requireErrorContaining(t, bag, "candidates are C::conv(.::A) [Conv[A]], C::conv(.::B) [Conv[B]]")
}

// TestStaticOverloadSingleCandidateUnaffected: an inherent impl method with a
// unique name still resolves through the ordinary path (no overload handling).
func TestStaticOverloadSingleCandidateUnaffected(t *testing.T) {
	src := `
struct A { x: i32 }
struct C { n: i32 }
impl C { fn conv(v: A) -> i32 { return v.x + 1; } }
fn main() { println(C::conv(A { x: 5 })) }
`
	prog, bag := analyze(t, src)
	requireNoErrors(t, bag)
	calls := bodyStaticCalls(t, prog, "main")
	if len(calls) != 1 {
		t.Fatalf("expected 1 static call, got %d", len(calls))
	}
	if calls[0].Callee == nil || !strings.Contains(calls[0].Callee.LLVMName, "C_conv") {
		t.Errorf("call resolved to %v, want the C::conv impl", llvmName(calls[0]))
	}
}
