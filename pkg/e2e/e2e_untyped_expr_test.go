package e2e

import (
	"strings"
	"testing"

	"github.com/kova/kova-compiler/pkg/codegen/llvm"
	"github.com/kova/kova-compiler/pkg/sema"
)

// An expression with no type must fail the build, not vanish from it.
//
// `printArg` used to begin with `ty := arg.Type(); if ty == nil { return }`, so
// an argument the checker had left untyped emitted no instruction at all: the
// program compiled, linked, ran, and printed the newline of `println(a::x)` -
// the cross-module static whose declared type had not been resolved - with no
// diagnostic and exit status 0. Nothing downstream could tell that case apart
// from a value that legitimately prints nothing, which is why it survived until
// an unrelated program made llc reject a different module.
//
// These tests pin the replacement behaviour at the level it has to hold: the
// emitter, handed a real HIR with one deliberately untyped expression, reports
// it (E-CG-001 through Emitter.Err) instead of emitting nothing. The program is
// a correct one whose HIR is then damaged, so the test cannot be satisfied by a
// program that never reaches codegen, and it does not depend on a sema bug still
// existing to reproduce: it asserts what the backend does when a sema gap
// happens, which is the property the goal needs.

// untypedPrintArg compiles `fn main() { println(7) }` and returns its main
// BuiltinExpr together with the emitter's verdict for the intact program.
func untypedPrintArg(t *testing.T) (*sema.Program, *sema.BuiltinExpr) {
	t.Helper()
	r := CompileOK(t, `fn main() { println(7) }`, true)
	if r.EmitErr != nil {
		t.Fatalf("the intact program already fails codegen: %v", r.EmitErr)
	}
	if !r.HasIR {
		t.Fatal("the intact program produced no IR")
	}
	var call *sema.BuiltinExpr
	for _, mod := range r.Program.Modules {
		for _, fn := range mod.Functions {
			if fn.Name != "main" || fn.Body == nil {
				continue
			}
			// `println(7)` is the block's trailing expression (a call
			// statement with no semicolon types as unit and becomes Body.Expr),
			// so both positions are searched.
			exprs := []sema.Expr{}
			if fn.Body.Expr != nil {
				exprs = append(exprs, fn.Body.Expr)
			}
			for _, st := range fn.Body.Stmts {
				if es, ok := st.(*sema.ExprStmt); ok {
					exprs = append(exprs, es.X)
				}
			}
			for _, ex := range exprs {
				b, ok := ex.(*sema.BuiltinExpr)
				if ok && b.Name == "println" && len(b.Args) == 1 {
					call = b
				}
			}
		}
	}
	if call == nil {
		t.Fatal("could not find the println call in the HIR of main")
	}
	return r.Program, call
}

// TestUntypedPrintArgFailsTheBuild replaces the println argument with a
// nil-typed literal - exactly the HIR shape a sema gap leaves behind - and
// requires the emitter to report it rather than drop it.
func TestUntypedPrintArgFailsTheBuild(t *testing.T) {
	prog, call := untypedPrintArg(t)

	span := call.Args[0].Span()
	call.Args[0] = &sema.IntLit{SpanV: span, Val: 7, Raw: "7"} // Ty deliberately nil

	em := llvm.New(prog)
	ir := em.Emit()
	err := em.Err()
	if err == nil {
		t.Fatalf("an untyped print argument was accepted: Err() is nil and %d bytes of IR were emitted", len(ir))
	}
	msg := err.Error()
	for _, want := range []string{"argument 1 of `println`", "IntLit", "has no type"} {
		if !strings.Contains(msg, want) {
			t.Errorf("diagnostic does not name %q: %s", want, msg)
		}
	}
	if !strings.Contains(msg, ":1:") && !strings.Contains(msg, "at ") {
		t.Errorf("diagnostic does not give the source position: %s", msg)
	}
	// The run-time symptom this replaces: the module was still produced, so
	// "IR is non-empty" must not be read as success.
	if !em.Failed() {
		t.Error("Failed() is false although an expression was refused")
	}
}

// TestUntypedPrintArgIsReportedOncePerSite pins the deduplication: an argument
// lowered twice (a builtin that inspects its argument before lowering it) must
// not multiply the same report, or a single sema gap would read as a dozen.
func TestUntypedPrintArgIsReportedOncePerSite(t *testing.T) {
	prog, call := untypedPrintArg(t)
	span := call.Args[0].Span()
	call.Args[0] = &sema.IntLit{SpanV: span, Val: 7, Raw: "7"}

	em := llvm.New(prog)
	em.Emit()
	err := em.Err()
	if err == nil {
		t.Fatal("expected a failure")
	}
	if n := strings.Count(err.Error(), "argument 1 of `println`"); n != 1 {
		t.Fatalf("the same site is reported %d times: %s", n, err.Error())
	}
}

// TestCleanProgramsHaveNoLoweringFailures is the control: the new check must not
// fire on programs the compiler builds today, or the whole suite would fail
// rather than catch a sema gap.
func TestCleanProgramsHaveNoLoweringFailures(t *testing.T) {
	for _, src := range []string{
		`fn main() { println(7) }`,
		`fn main() { println("x", 1, 2.5) }`,
		`fn main() { let v: Vec[i32] = Vec::new[i32](); v.push(3); println(len(v)) }`,
		`fn main() { let n: i32 = 3; println(f"n={n}") }`,
	} {
		r := CompileOK(t, src, true)
		if r.EmitErr != nil {
			t.Errorf("%s: unexpected codegen failure: %v", src, r.EmitErr)
		}
		if !r.HasIR {
			t.Errorf("%s: no IR emitted", src)
		}
	}
}

// TestUnitExpressionsAreNotLoweringFailures pins the boundary the E-CG-001 check
// had to draw, and the seven programs that draw it.
//
// A unit expression carries no type in the HIR - pkg/sema/hir.go's
// UnitLit.Type returns nil - and nil is also exactly how a type the checker
// never settled looks. The first version of this check read every nil as a gap,
// so `println(())` became "this is a compiler bug, not a program error". All
// seven of these programs build at 93a9677, and none of them loses a value:
// printing a unit prints nothing, which is what unit means.
//
// The distinction is by node kind (emitter_failures.go's intentionallyUntyped),
// so an unresolved type on any other node still fails. This test is the half
// that must never regress; TestUntypedPrintArgFailsTheBuild above is the other.
func TestUnitExpressionsAreNotLoweringFailures(t *testing.T) {
	programs := []string{
		`fn main() { println(()) }`,
		`fn main() { let x: () = (); println(x) }`,
		`fn main() { let x: () = (); }`,
		`fn main() { let x: () = (); let y: () = x; }`,
		`fn main() { let u: () = if true { () } else { () }; }`,
		`fn main() { match 1 { 1 => (), _ => () } }`,
		`fn f() -> () { () }
		 fn main() { f(); }`,
	}
	for _, src := range programs {
		r := CompileOK(t, src, true)
		if r.EmitErr != nil {
			// The message matters: it claimed "the checker accepted the program
			// but left a type unresolved", which was not true of a unit.
			t.Errorf("%s: a unit expression is not a lowering failure: %v", firstLine(src), r.EmitErr)
		}
		if !r.HasIR {
			t.Errorf("%s: no IR emitted", firstLine(src))
		}
	}
}

// firstLine names a one-program fixture in a failure message.
func firstLine(src string) string {
	if i := strings.IndexByte(src, '\n'); i >= 0 {
		return strings.TrimSpace(src[:i])
	}
	return strings.TrimSpace(src)
}
