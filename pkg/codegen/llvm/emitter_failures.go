package llvm

import (
	"fmt"
	"strings"
	"sync/atomic"

	"github.com/kova/kova-compiler/pkg/diagnostics"
	"github.com/kova/kova-compiler/pkg/sema"
)

// Failing loudly when an expression has no type.
//
// A lowering path that meets something it cannot handle has three options: emit
// an instruction, emit nothing, or stop. Emitting nothing is the worst of the
// three, because the program still compiles, still links and still runs - it
// just quietly loses a value. That is exactly what happened to a print
// argument whose type the checker had left unresolved:
//
//	printArg(arg, stream) {
//	    ty := arg.Type()
//	    if ty == nil {
//	        return          // no instruction at all
//	    }
//	    ...
//	}
//
// so `println(a::x)`, where a cross-module static's declared type had not been
// resolved, printed just the newline - no diagnostic, no error, exit status 0.
// The bug stayed invisible until an unrelated change made llc reject a
// different program, because nothing in the pipeline distinguished "this value
// prints nothing" from "this value was dropped".
//
// The rule is therefore: an expression that reaches the backend without a type
// is a compiler bug, and a compiler bug must stop the build - with one
// exception, which this file spells out in intentionallyUntyped: a unit
// expression carries no type because it carries no value, and dropping it loses
// nothing. Every *other* such expression is recorded here and turned into one
// error by Err, which the CLI reports as E-CG-001 before llc (or the linker) is
// ever reached. The report names the construct, the source position and the node
// kind, because "some expression had no type" is not actionable but "argument 1
// of `println` at 4:5 is a CallExpr with no type" is.
//
// This is deliberately not a per-site audit. A dozen lowering paths consume an
// expression, and each one would have to remember to check; instead lowerExpr -
// the single function every expression goes through - records the failure, so a
// new path is covered the moment it lowers anything. A guard test
// (emitter_untyped_guard_test.go) then keeps a site from going back to a silent
// early return.

// Failure is one expression the emitter refused to lower.
//
// It is exported because the driver reports each refusal as its own diagnostic
// with its own span - the reader of `argument 1 of \`println\` (UnitLit) at
// 1:20` has somewhere to look, while the same twelve refusals folded into one
// message leave them with a sentence and no source. Err still folds them for
// callers that want a single error (the tests and any embedder).
type Failure struct {
	// Construct says what was being lowered, in the reader's terms: "argument
	// 1 of `println`", "an interpolated f-string expression".
	Construct string
	// Node names the HIR node kind, since the construct alone may be shared by
	// several nodes.
	Node string
	Span diagnostics.Span
	// Detail explains why no instruction could be emitted.
	Detail string
}

// naming spells the construct and the node, which is the part of the message a
// reader can act on even without the position.
func (f Failure) naming() string {
	var b strings.Builder
	b.WriteString(f.Construct)
	if f.Node != "" {
		b.WriteString(" (")
		b.WriteString(f.Node)
		b.WriteString(")")
	}
	return b.String()
}

// String states the failure with its position, for a folded report.
func (f Failure) String() string {
	var b strings.Builder
	b.WriteString(f.naming())
	if f.Span.Start.Line > 0 {
		fmt.Fprintf(&b, " at %d:%d", f.Span.Start.Line, f.Span.Start.Column)
	}
	b.WriteString(": ")
	b.WriteString(f.Detail)
	return b.String()
}

// Message states the failure without the position, because the diagnostic bag
// carries the span itself and renders it with a source snippet.
func (f Failure) Message() string {
	return f.naming() + ": " + f.Detail +
		" - this is a compiler bug, not a program error: the checker accepted the program but left a type unresolved"
}

// reasonUntyped is the shared explanation for a nil type: the checker resolved
// no type, so the backend has no width, layout or instruction for the value.
const reasonUntyped = "the expression has no type, so the backend has no instruction to emit for it and the program would silently lose the value"

// intentionallyUntyped reports whether an expression's missing type is the
// HIR's spelling of "this expression has no value" rather than "the checker
// never settled this expression's type".
//
// The two are spelled the same way, which is what made the first version of
// this check wrong. pkg/sema/hir.go's UnitLit.Type returns nil, because a unit
// expression carries no type: it carries no value. The emitter has always read
// that nil as "emit nothing", and reading it as a sema gap instead turned seven
// programs that build at 93a9677 into E-CG-001 - `println(())`,
// `let x: () = ();`, `let y: () = x`,
// `let u: () = if true { () } else { () }`, `match 1 { 1 => (), _ => () }`,
// `fn f() -> () { () }` and a call to it. None of them lost a value: printing a
// unit prints nothing, which is what it means.
//
// So the node kind decides. A nil type on any *other* node is still a checker
// gap, and that is what stops the build. TestNilTypedExpressionsAreDeclared
// keeps the list honest by scanning pkg/sema/hir.go for every expression type
// whose Type returns a literal nil and requiring each to be named here, so a
// new no-value node cannot quietly inherit the exemption - or be reported as a
// compiler bug.
func intentionallyUntyped(ex sema.Expr) bool {
	// exprNodeName is nil-safe: an absent expression names nothing and so
	// matches nothing, which reports it rather than exempting it.
	return untypedByDesign[exprNodeName(ex)]
}

// untypedByDesign names the HIR expression types whose `Type` method returns a
// literal nil, keyed by the node name exprNodeName produces. Being keyed by name
// rather than by Go type is deliberate: it is the same spelling the test reads
// out of pkg/sema/hir.go, so the exemption list and the property it claims to
// describe cannot drift apart, and a node deleted from the HIR fails the test
// instead of lingering here. A name that matches nothing exempts nothing, which
// errs towards reporting - the visible failure, not the silent one.
//
// A type that returns a *field* (`func (e *CallExpr) Type() *Type { return
// e.Ty }`) must never be added here even though the field is nil until the
// checker fills it in: that nil is exactly the unresolved type this report
// exists to catch.
var untypedByDesign = map[string]bool{
	"UnitLit": true, // unit carries no value, so it carries no type
}

// loweringFault, when positive, makes the next n expressions the emitter lowers
// be refused. It exists because the failure path this file implements is
// otherwise unreachable from a test: reaching it for real needs a checker that
// leaves a type unresolved, and a real sema gap is a bug, not a fixture. The
// alternative - an untested three-line guard in the driver - is what let the
// module reach llc in the first place. Nothing in the compiler sets it.
var loweringFault atomic.Int64

// FailNextLoweringForTest makes the emitter refuse the next n expressions it
// lowers, through the same record a real failure uses, so tests can drive the
// whole path (emitter -> Err -> driver diagnostic) for real.
func FailNextLoweringForTest(n int) { loweringFault.Store(int64(n)) }

// ClearLoweringFaultForTest undoes FailNextLoweringForTest.
func ClearLoweringFaultForTest() { loweringFault.Store(0) }

// takeLoweringFault consumes one injected failure, if any are pending.
func takeLoweringFault() bool {
	for {
		n := loweringFault.Load()
		if n <= 0 {
			return false
		}
		if loweringFault.CompareAndSwap(n, n-1) {
			return true
		}
	}
}

// exprNodeName names an HIR expression for a diagnostic: the Go type without its
// package qualifier (`*sema.CallExpr` -> `CallExpr`), which is the name the
// compiler's own sources use.
func exprNodeName(ex sema.Expr) string {
	if ex == nil {
		return ""
	}
	name := fmt.Sprintf("%T", ex)
	name = strings.TrimPrefix(name, "*")
	name = strings.TrimPrefix(name, "sema.")
	return name
}

// patternNodeName names an HIR pattern for a diagnostic, the same way
// exprNodeName names an expression: the Go type without its package qualifier
// (`*sema.OrPat` -> `OrPat`).
//
// A pattern is not an expression, so a pattern whose *shape* the emitter cannot
// test has nothing to point at in the source; naming the node kind is what keeps
// the report actionable instead of anonymous.
func patternNodeName(pat sema.Pattern) string {
	if pat == nil {
		return ""
	}
	name := fmt.Sprintf("%T", pat)
	name = strings.TrimPrefix(name, "*")
	name = strings.TrimPrefix(name, "sema.")
	return name
}

// failUntyped records an expression that reached the backend with no type.
// construct names what was being lowered, in the reader's terms.
func (e *Emitter) failUntyped(ex sema.Expr, construct string) {
	e.failLowering(construct, exprNodeName(ex), exprSpan(ex), reasonUntyped)
}

// failLowering records one lowering failure. Repeats of the same construct at
// the same position are folded, so a value lowered twice (an argument reused by
// two paths) reports once.
func (e *Emitter) failLowering(construct, node string, span diagnostics.Span, detail string) {
	f := Failure{Construct: construct, Node: node, Span: span, Detail: detail}
	key := f.String()
	if e.failedOnce == nil {
		e.failedOnce = make(map[string]bool)
	}
	if e.failedOnce[key] {
		return
	}
	e.failedOnce[key] = true
	e.failures = append(e.failures, f)
}

func exprSpan(ex sema.Expr) diagnostics.Span {
	if ex == nil {
		return diagnostics.Span{}
	}
	return ex.Span()
}

// Err reports the expressions the emitter refused to lower as one error, or nil
// when every expression it met had a type and produced an instruction. The
// driver reports Failures() one diagnostic each, and stops before llc either
// way, so a program can never be built from a module that silently dropped a
// value.
func (e *Emitter) Err() error {
	if len(e.failures) == 0 {
		return nil
	}
	var b strings.Builder
	fmt.Fprintf(&b, "could not lower %d expression(s): ", len(e.failures))
	for i, f := range e.failures {
		if i > 0 {
			b.WriteString("; ")
		}
		b.WriteString(f.String())
	}
	b.WriteString(" - this is a compiler bug, not a program error: the checker accepted the program but left a type unresolved")
	return fmt.Errorf("%s", b.String())
}

// Failures returns the expressions the emitter refused to lower, in the order it
// met them. Each one carries the construct, the node kind, the span and the
// reason, so the driver can report them where they appear.
func (e *Emitter) Failures() []Failure {
	out := make([]Failure, len(e.failures))
	copy(out, e.failures)
	return out
}

// Failed reports whether any expression was refused, without building the
// message.
func (e *Emitter) Failed() bool { return len(e.failures) > 0 }
