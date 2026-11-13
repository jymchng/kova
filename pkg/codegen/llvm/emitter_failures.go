package llvm

import (
	"fmt"
	"strings"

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
// is a compiler bug, and a compiler bug must stop the build. Every such
// expression is recorded here and turned into one error by Err, which the CLI
// reports as E-CG-001 before llc (or the linker) is ever reached. The report
// names the construct, the source position and the node kind, because "some
// expression had no type" is not actionable but "argument 1 of `println` at
// 4:5 is a CallExpr with no type" is.
//
// This is deliberately not a per-site audit. A dozen lowering paths consume an
// expression, and each one would have to remember to check; instead lowerExpr -
// the single function every expression goes through - records the failure, so a
// new path is covered the moment it lowers anything. A guard test
// (emitter_untyped_guard_test.go) then keeps a site from going back to a silent
// early return.

// loweringFailure is one expression the emitter refused to lower.
type loweringFailure struct {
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

func (f loweringFailure) String() string {
	var b strings.Builder
	b.WriteString(f.Construct)
	if f.Node != "" {
		b.WriteString(" (")
		b.WriteString(f.Node)
		b.WriteString(")")
	}
	if f.Span.Start.Line > 0 {
		fmt.Fprintf(&b, " at %d:%d", f.Span.Start.Line, f.Span.Start.Column)
	}
	b.WriteString(": ")
	b.WriteString(f.Detail)
	return b.String()
}

// reasonUntyped is the shared explanation for a nil type: the checker resolved
// no type, so the backend has no width, layout or instruction for the value.
const reasonUntyped = "the expression has no type, so the backend has no instruction to emit for it and the program would silently lose the value"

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

// failUntyped records an expression that reached the backend with no type.
// construct names what was being lowered, in the reader's terms.
func (e *Emitter) failUntyped(ex sema.Expr, construct string) {
	e.failLowering(construct, exprNodeName(ex), exprSpan(ex), reasonUntyped)
}

// failLowering records one lowering failure. Repeats of the same construct at
// the same position are folded, so a value lowered twice (an argument reused by
// two paths) reports once.
func (e *Emitter) failLowering(construct, node string, span diagnostics.Span, detail string) {
	f := loweringFailure{Construct: construct, Node: node, Span: span, Detail: detail}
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

// Err reports the expressions the emitter refused to lower, or nil when every
// expression it met had a type and produced an instruction. The CLI turns a
// non-nil answer into E-CG-001 and stops before llc, so a program can never be
// built from a module that silently dropped a value.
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

// Failed reports whether any expression was refused, without building the
// message.
func (e *Emitter) Failed() bool { return len(e.failures) > 0 }
