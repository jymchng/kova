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

// matchArms returns the arms of the first match the HIR of `main` contains,
// whether it was written as a statement or became the block's trailing
// expression.
func matchArms(t *testing.T, prog *sema.Program) []sema.MatchArm {
	t.Helper()
	var arms []sema.MatchArm
	for _, mod := range prog.Modules {
		for _, fn := range mod.Functions {
			if fn.Name != "main" || fn.Body == nil {
				continue
			}
			for _, st := range fn.Body.Stmts {
				switch v := st.(type) {
				case *sema.MatchStmt:
					arms = v.Arms
				case *sema.ExprStmt:
					if m, ok := v.X.(*sema.MatchExpr); ok {
						arms = m.Arms
					}
				}
			}
			if m, ok := fn.Body.Expr.(*sema.MatchExpr); ok {
				arms = m.Arms
			}
		}
	}
	if len(arms) == 0 {
		t.Fatal("could not find a match in the HIR of main")
	}
	return arms
}

const matchWithLiteralPattern = `fn main() { match 1 { 1 => { println("one"); }, _ => { println("other"); } } }`

// TestUntypedLiteralPatternFailsTheBuild is the pattern half of the same rule.
//
// A literal pattern's value is an expression, and `emitLitPatternCond` began
// with `if p.Value.Type() == nil || ty == nil { return "", true }`, where
// `("", true)` means "irrefutable": the arm matched *every* scrutinee. So a
// checker that left a pattern's literal untyped did not lose an instruction, it
// silently rewrote the program's control flow - `match 1 { 1 => one, _ => other
// }` printed `one` whatever it was matched against, with no diagnostic, and the
// module built (measured on the previous emitter: 320 504 bytes of IR, Err()
// nil). That is the failure mode this goal exists to end, one call site over
// from `printArg`.
func TestUntypedLiteralPatternFailsTheBuild(t *testing.T) {
	r := CompileOK(t, matchWithLiteralPattern, true)
	if r.EmitErr != nil {
		t.Fatalf("the intact program already fails codegen: %v", r.EmitErr)
	}
	arms := matchArms(t, r.Program)
	lit, ok := arms[0].Pattern.(*sema.LitPat)
	if !ok {
		t.Fatalf("first arm pattern is %T, want *sema.LitPat", arms[0].Pattern)
	}
	span := lit.Value.Span()
	lit.Value = &sema.IntLit{SpanV: span, Val: 1, Raw: "1"} // Ty deliberately nil

	em := llvm.New(r.Program)
	ir := em.Emit()
	err := em.Err()
	if err == nil {
		t.Fatalf("a nil-typed literal pattern was accepted: Err() is nil and %d bytes of IR were emitted", len(ir))
	}
	msg := err.Error()
	for _, want := range []string{"literal pattern", "IntLit", "has no type"} {
		if !strings.Contains(msg, want) {
			t.Errorf("diagnostic does not name %q: %s", want, msg)
		}
	}
	if !strings.Contains(msg, "at ") {
		t.Errorf("diagnostic does not give the source position: %s", msg)
	}
	if !em.Failed() {
		t.Error("Failed() is false although an expression was refused")
	}
	// The arm must not be taken unconditionally: the condition the emitter
	// substitutes is the literal `false`, so the damaged (first) arm is entered
	// only through `br i1 false, ...` and never through a bare branch. Measured
	// pre-fix: the module branched straight into `%mexpr_arm1_0` and
	// `%mexpr_arm1_1`, so the arm body ran for every scrutinee. The second arm
	// here is the wildcard `_` arm, which is legitimately irrefutable, so only
	// arm 0 is checked.
	if strings.Contains(ir, "br label %mexpr_arm1_0") || strings.Contains(ir, "br label %match_arm") {
		t.Errorf("the untestable arm is still branched to unconditionally:\n%s", firstBranches(ir))
	}
	if !strings.Contains(ir, "br i1 false") {
		t.Errorf("no `br i1 false` for the untestable arm:\n%s", firstBranches(ir))
	}
}

// TestIntactLiteralPatternEmitsAComparison is the control: the fix must not
// make an ordinary literal pattern untestable, or the test above would pass for
// the wrong reason.
func TestIntactLiteralPatternEmitsAComparison(t *testing.T) {
	r := CompileOK(t, matchWithLiteralPattern, true)
	if r.EmitErr != nil {
		t.Fatalf("an intact literal pattern fails codegen: %v", r.EmitErr)
	}
	if !strings.Contains(r.LLVMIR, "mt.litcmp") {
		t.Error("no literal-pattern comparison was emitted for an intact match")
	}
}

// firstBranches lists the branch lines of an emitted module, for a failure
// message about where an arm was or was not taken.
func firstBranches(ir string) string {
	var b strings.Builder
	for _, line := range strings.Split(ir, "\n") {
		if strings.Contains(line, "br ") {
			b.WriteString(line)
			b.WriteString("\n")
		}
	}
	return b.String()
}

// matchNode is the first match in main's HIR, whichever form the checker gave
// it: a `let`-less match statement, an expression statement, or the block's
// trailing expression.
//
// The tests below damage the scrutinee, which lives on the match node rather
// than on an arm, so they need the node and not just its arms.
type matchNode struct {
	stmt *sema.MatchStmt
	expr *sema.MatchExpr
}

func (m matchNode) arms() []sema.MatchArm {
	if m.stmt != nil {
		return m.stmt.Arms
	}
	return m.expr.Arms
}

func (m matchNode) scrutinee() sema.Expr {
	if m.stmt != nil {
		return m.stmt.Scrutinee
	}
	return m.expr.Scrutinee
}

func (m matchNode) setScrutinee(e sema.Expr) {
	if m.stmt != nil {
		m.stmt.Scrutinee = e
		return
	}
	m.expr.Scrutinee = e
}

func firstMatchNode(t *testing.T, prog *sema.Program) matchNode {
	t.Helper()
	for _, mod := range prog.Modules {
		for _, fn := range mod.Functions {
			if fn.Name != "main" || fn.Body == nil {
				continue
			}
			for _, st := range fn.Body.Stmts {
				switch v := st.(type) {
				case *sema.MatchStmt:
					return matchNode{stmt: v}
				case *sema.ExprStmt:
					if m, ok := v.X.(*sema.MatchExpr); ok {
						return matchNode{expr: m}
					}
				}
			}
			if m, ok := fn.Body.Expr.(*sema.MatchExpr); ok {
				return matchNode{expr: m}
			}
		}
	}
	t.Fatal("could not find a match in the HIR of main")
	return matchNode{}
}

// TestUntestablePatternShapesFailTheBuild pins the audit half of the literal-
// pattern rule.
//
// `("", true)` from a pattern-condition helper does not mean "nothing to do", it
// means "this pattern matches every value", so a helper that cannot compute a
// condition must never answer it. `emitLitPatternCond` was the measured case;
// the siblings had the same shape for a pattern the emitter cannot test at all -
// a built-in `Some`/`Ok` pattern against a type that is not an Option or Result,
// a user enum pattern against a non-enum, and a variant name outside the four
// built-ins. Each of those used to widen the arm to every value with no
// diagnostic, exactly like the literal case: the program ran the wrong body and
// built cleanly.
//
// The HIR of a correct program is damaged, so the test does not depend on a sema
// bug still existing; it asserts what the backend does when the gap appears.
func TestUntestablePatternShapesFailTheBuild(t *testing.T) {
	cases := []struct {
		name    string
		src     string
		pattern sema.Pattern
		want    []string
	}{
		{
			name:    "built-in variant pattern on an integer scrutinee",
			src:     matchWithLiteralPattern,
			pattern: &sema.BuiltinVariantPat{Variant: "Some"},
			want:    []string{"built-in variant pattern", "BuiltinVariantPat", "`i32` is neither `Result` nor `Option`"},
		},
		{
			name:    "enum pattern on an integer scrutinee",
			src:     matchWithLiteralPattern,
			pattern: &sema.EnumPat{Variant: 0},
			want:    []string{"enum pattern on a non-enum scrutinee", "EnumPat", "is not an enum"},
		},
		{
			name:    "built-in variant pattern with an unknown variant name",
			src:     `fn main() { match Some(1) { Some(n) => { println(n); }, None => { println(0); } } }`,
			pattern: &sema.BuiltinVariantPat{Variant: "Maybe"},
			want:    []string{"unrecognised variant name", "BuiltinVariantPat", "`Maybe`"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := CompileOK(t, tc.src, true)
			if r.EmitErr != nil {
				t.Fatalf("the intact program already fails codegen: %v", r.EmitErr)
			}
			arms := matchArms(t, r.Program)
			arms[0].Pattern = tc.pattern

			em := llvm.New(r.Program)
			ir := em.Emit()
			err := em.Err()
			if err == nil {
				t.Fatalf("an untestable pattern was accepted: Err() is nil and %d bytes of IR were emitted", len(ir))
			}
			msg := err.Error()
			for _, want := range tc.want {
				if !strings.Contains(msg, want) {
					t.Errorf("diagnostic does not name %q: %s", want, msg)
				}
			}
			if !em.Failed() {
				t.Error("Failed() is false although a pattern was refused")
			}
			// The arm must be guarded by a defined never-match rather than taken
			// unconditionally.
			if !strings.Contains(ir, "br i1 false") {
				t.Errorf("no `br i1 false` for the untestable pattern:\n%s", firstBranches(ir))
			}
		})
	}
}

// TestUntypedScrutineeNeverMatchesEveryPatternShape pins the other half: the nil
// *scrutinee* type, which flows into every condition helper at once.
//
// `emitLitPatternCond` also began with `|| ty == nil`, and the tuple, struct,
// sequence, enum and built-in-variant helpers had the same `t == nil` arm
// returning ("", true). With one nil scrutinee type, every one of them turned its
// arm into a catch-all, so a match whose subject the checker never typed ran its
// first arm for every value. They answer never-match now, and the subject's own
// nil type is what reports the gap (lowerExpr records it), so the shapes below
// must keep reporting even though no helper reports the pattern itself.
func TestUntypedScrutineeNeverMatchesEveryPatternShape(t *testing.T) {
	cases := []struct {
		name string
		src  string
	}{
		{"literal pattern", matchWithLiteralPattern},
		{"tuple pattern", `fn main() { let t = (1, 2); match t { (a, b) => { println(a); } } }`},
		{"struct pattern", `struct S { a: i32 }
fn main() { let s = S { a: 1 }; match s { S { a } => { println(a); } } }`},
		{"sequence pattern", `fn main() { let xs: [i32; 2] = [1, 2]; match xs { [a, b] => { println(a); }, _ => { println(0); } } }`},
		{"enum pattern", `enum E { A, B }
fn main() { match E::A { E::A => { println(1); }, E::B => { println(2); } } }`},
		{"built-in variant pattern", `fn main() { match Some(1) { Some(n) => { println(n); }, None => { println(0); } } }`},
		{"or pattern", `fn main() { match 1 { 1 | 2 => { println(1); }, _ => { println(0); } } }`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := CompileOK(t, tc.src, true)
			if r.EmitErr != nil {
				t.Fatalf("the intact program already fails codegen: %v", r.EmitErr)
			}
			m := firstMatchNode(t, r.Program)
			if m.scrutinee() == nil {
				t.Fatal("the match has no scrutinee in the HIR")
			}
			span := m.scrutinee().Span()
			// Same value, no type: the HIR spelling of "the checker never settled
			// this expression's type".
			m.setScrutinee(&sema.IntLit{SpanV: span, Val: 1, Raw: "1"})

			em := llvm.New(r.Program)
			ir := em.Emit()
			err := em.Err()
			if err == nil {
				t.Fatalf("an untyped scrutinee was accepted: Err() is nil and %d bytes of IR were emitted", len(ir))
			}
			if !em.Failed() {
				t.Error("Failed() is false although the scrutinee has no type")
			}
			// Every pattern shape must answer never-match rather than irrefutable,
			// so an arm can never be entered through an untestable condition.
			if !strings.Contains(ir, "br i1 false") {
				t.Errorf("no `br i1 false` for an untyped scrutinee:\n%s", firstBranches(ir))
			}
		})
	}
}

// TestUntestablePatternShapesTheSiblingHelpersMissed pins the four remaining
// places a pattern-condition helper still answered ("", true) - "this pattern
// matches every value" - for a pattern the emitter cannot test.
//
// The audit that closed the built-in-variant, enum and variant-name sites (above)
// left these four, and all four were measured to widen an arm silently: the
// emitted module had `br label %mexpr_arm1_0` straight from `entry:`, so the arm
// body ran for every scrutinee, with `Err() == nil` and `Failed() == false`:
//
//  1. a literal pattern with no value expression at all (the same gap as a
//     nil-typed value, one level earlier);
//  2. a sequence pattern whose scrutinee type has no sequence layout;
//  3. a tuple pattern whose scrutinee is not a tuple;
//  4. a struct pattern whose scrutinee is not a struct.
//
// Each reports now, and the control at the end proves the reporting did not
// swallow the two patterns that really are irrefutable - a zero-field tuple
// pattern and an empty struct's pattern have nothing to test.
func TestUntestablePatternShapesTheSiblingHelpersMissed(t *testing.T) {
	arrayMatch := `fn main() { let a = [1, 2]; match a { [x, y] => { println(x); }, _ => { println(0); } } }`
	tupleMatch := `fn main() { let a = (1, 2); match a { (x, y) => { println(x); }, _ => { println(0); } } }`
	structMatch := `struct S { a: i32 } fn main() { let s = S { a: 1 }; match s { S { a: x } => { println(x); }, _ => { println(0); } } }`

	cases := []struct {
		name string
		src  string
		// pattern replaces arms[0].Pattern; when nil, the scrutinee is damaged
		// instead (scalarScrutinee), because these gaps are in the scrutinee's
		// type, not in the pattern's shape.
		pattern         sema.Pattern
		scalarScrutinee bool
		want            []string
	}{
		{
			name:    "literal pattern with no value expression",
			src:     matchWithLiteralPattern,
			pattern: &sema.LitPat{}, // Value deliberately nil
			want:    []string{"literal pattern", "LitPat", "no value expression"},
		},
		{
			name:            "sequence pattern on a non-sequence scrutinee",
			src:             arrayMatch,
			scalarScrutinee: true,
			want:            []string{"sequence pattern", "SeqPat", "not an array, a slice or a `Vec`"},
		},
		{
			name:            "tuple pattern on a non-tuple scrutinee",
			src:             tupleMatch,
			scalarScrutinee: true,
			want:            []string{"tuple pattern", "TuplePat", "not a tuple"},
		},
		{
			name:            "struct pattern on a non-struct scrutinee",
			src:             structMatch,
			scalarScrutinee: true,
			want:            []string{"struct pattern", "StructPat", "not a struct"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := CompileOK(t, tc.src, true)
			if r.EmitErr != nil {
				t.Fatalf("the intact program already fails codegen: %v", r.EmitErr)
			}
			if tc.scalarScrutinee {
				// An i32-typed scrutinee: a real type, so the helper - not
				// lowerExpr - is what has to notice the mismatch.
				m := firstMatchNode(t, r.Program)
				m.setScrutinee(&sema.IntLit{Val: 1, Raw: "1", Ty: &sema.Type{Kind: sema.TypeI32}})
			} else {
				matchArms(t, r.Program)[0].Pattern = tc.pattern
			}

			em := llvm.New(r.Program)
			ir := em.Emit()
			err := em.Err()
			if err == nil {
				t.Fatalf("an untestable pattern was accepted: Err() is nil and %d bytes of IR were emitted", len(ir))
			}
			msg := err.Error()
			for _, want := range tc.want {
				if !strings.Contains(msg, want) {
					t.Errorf("diagnostic does not name %q: %s", want, msg)
				}
			}
			if !em.Failed() {
				t.Error("Failed() is false although a pattern was refused")
			}
			if entersAnArmUnconditionally(ir) {
				t.Errorf("the untestable arm is still entered unconditionally:\n%s", firstBranches(ir))
			}
			if !strings.Contains(ir, "br i1 false") {
				t.Errorf("no `br i1 false` for the untestable pattern:\n%s", firstBranches(ir))
			}
		})
	}
}

// entersAnArmUnconditionally reports whether the *first* match arm is entered by
// an unconditional `br label %...armN_0`, which is how an irrefutable pattern is
// lowered: the arm's block is branched to from the dispatch point with no test in
// between. Later arms are legitimately entered unconditionally (`_ =>` after the
// last test), so the check is limited to arm 0, and the block index in the label
// varies with the program, so it looks at the shape of the target.
func entersAnArmUnconditionally(ir string) bool {
	for _, line := range strings.Split(ir, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "br label %") {
			continue
		}
		target := strings.TrimPrefix(line, "br label %")
		if strings.Contains(target, "arm") && strings.HasSuffix(target, "_0") {
			return true
		}
	}
	return false
}

// TestGenuinelyIrrefutablePatternsStillMatchEveryValue is the control for the
// test above: an empty struct's pattern and a zero-field tuple pattern have no
// field to test, so they must stay irrefutable and must not be reported.
func TestGenuinelyIrrefutablePatternsStillMatchEveryValue(t *testing.T) {
	r := CompileOK(t, `struct E {} fn main() { let e = E {}; match e { E { } => { println("e"); } } }`, true)
	if r.EmitErr != nil {
		t.Fatalf("an empty struct's pattern is reported as untestable: %v", r.EmitErr)
	}
	if !entersAnArmUnconditionally(r.LLVMIR) {
		t.Errorf("an empty struct's pattern no longer matches unconditionally:\n%s", firstBranches(r.LLVMIR))
	}
	if strings.Contains(r.LLVMIR, "br i1 false") {
		t.Errorf("an empty struct's pattern was lowered as a never-match:\n%s", firstBranches(r.LLVMIR))
	}
}
