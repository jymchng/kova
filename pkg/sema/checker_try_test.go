package sema

import (
	"strings"
	"testing"

	"github.com/kova/kova-compiler/pkg/diagnostics"
)

// Tests for `try`/`catch`/`finally` (PRD p3-08).
//
// The property these tests are here to protect is the one that makes the whole
// design work: catch dispatch is *static*. A Kova error is an ordinary value --
// a struct, an enum, a String -- with no run-time type tag, so nothing could
// compare it against a clause's type at run time. What saves the design is that
// a `?` site's error type is known when the body is checked: the checker picks
// the clause that handles it then and there, and the emitter branches to it.
// That is what lets a handled `?` avoid a `ret`, and therefore what lets the
// form keep PRD section 8's "no unwinding" promise.
//
// The other decision pinned below is what the *union* is. A try body's error
// union is the set of error types its own `?` sites can produce, which makes
// both "this clause can never run" questions -- E-TRY-TYPE (a type the body
// cannot produce) and W-TRY-NOERR (no type at all) -- decidable without
// running anything.

// tryPrelude declares two distinct error types and one fallible function per
// type, so a test can put either error into a body by choosing the callee.
const tryPrelude = `
struct E1 { code: i32 }
struct E2 { code: i32 }

fn f1(b: bool) -> Result<i32, E1> {
    if b {
        return Err(E1 { code: 1 })
    }
    return Ok(5)
}

fn f2(b: bool) -> Result<i32, E2> {
    if b {
        return Err(E2 { code: 2 })
    }
    return Ok(6)
}
`

// TestHandledQuestionMarkIsLegalInAnInfallibleFunction is the central positive
// of PRD section 8: "a `?` or failing expression transfers to the matching
// catch". `main` here is not fallible -- it returns nothing -- and that must
// stay legal, because the `?` does not leave the function; it leaves the try
// block. Before the clause was consulted, this program was rejected with
// E-CONV-002 ("? operator error type ... does not match the enclosing
// function's error type"), so this test fails if the Catch selection is ever
// removed from the `?` path.
func TestHandledQuestionMarkIsLegalInAnInfallibleFunction(t *testing.T) {
	_, bag := analyze(t, tryPrelude+`
fn main() {
    let v = try {
        let a: i32 = f1(false)?
        a
    } catch e: E1 {
        0
    }
    println(v)
}
`)
	if bag.HasErrors() {
		t.Fatalf("a `?` handled by a `catch` clause must not require the enclosing function to be fallible; got: %v", bag.All())
	}
}

// TestCatchClauseOutsideTheErrorUnionIsReported pins E-TRY-TYPE: the body can
// only fail with E1, so a clause written for E2 is dead code.
func TestCatchClauseOutsideTheErrorUnionIsReported(t *testing.T) {
	_, bag := analyze(t, tryPrelude+`
fn main() {
    let v = try {
        let a: i32 = f1(false)?
        a
    } catch e: E2 {
        0
    }
    println(v)
}
`)
	if !hasCode(bag, diagnostics.ETryType) {
		t.Fatalf("a clause naming a type the body cannot fail with must report E-TRY-TYPE, got: %v", bag.All())
	}
}

// TestCatchTypeDiagnosticNamesBothSides: the message has to say what the clause
// binds *and* what the body can actually produce, otherwise the reader is left
// to guess the spelling they should have used. errUnionLabel and typeLabel are
// what make that happen, so both halves are asserted.
func TestCatchTypeDiagnosticNamesBothSides(t *testing.T) {
	_, bag := analyze(t, tryPrelude+`
fn main() {
    let v = try {
        let a: i32 = f1(false)?
        a
    } catch e: E2 {
        0
    }
    println(v)
}
`)
	msg := messageOfCode(bag, diagnostics.ETryType)
	if msg == "" {
		t.Fatalf("no E-TRY-TYPE was produced: %v", bag.All())
	}
	if !strings.Contains(msg, "E2") {
		t.Errorf("the message must name the type the clause binds (E2); got %q", msg)
	}
	if !strings.Contains(msg, "E1") {
		t.Errorf("the message must name the body's error union (E1); got %q", msg)
	}
}

// TestRepeatedCatchClauseIsUnreachable pins E-TRY-UNREACH. Two clauses of the
// same type mean the second can never run: the first already catches it. The
// check runs before the body is checked, so the dead clause cannot be the one a
// `?` selects.
func TestRepeatedCatchClauseIsUnreachable(t *testing.T) {
	_, bag := analyze(t, tryPrelude+`
fn main() {
    let v = try {
        let a: i32 = f1(true)?
        a
    } catch e: E1 {
        1
    } catch e: E1 {
        2
    }
    println(v)
}
`)
	if !hasCode(bag, diagnostics.ETryUnreach) {
		t.Fatalf("a clause an earlier clause already shadows must report E-TRY-UNREACH, got: %v", bag.All())
	}
}

// TestFinallyCannotReturn pins E-TRY-FINALLY on the `return` edge. `finally`
// runs on every exit of the try, so a `return` inside it would replace the
// result the try was delivering -- the PRD's "does not change the result unless
// it fails" turned into a silent overwrite.
func TestFinallyCannotReturn(t *testing.T) {
	_, bag := analyze(t, tryPrelude+`
fn main() {
    let v = try {
        let a: i32 = f1(false)?
        a
    } catch e: E1 {
        0
    } finally {
        return
    }
    println(v)
}
`)
	if !hasCode(bag, diagnostics.ETryFinally) {
		t.Fatalf("a `return` in `finally` must report E-TRY-FINALLY, got: %v", bag.All())
	}
}

// TestFinallyCannotBreakOrContinue: the same rule for the loop exits, which
// would leave the loop the try sits in.
func TestFinallyCannotBreakOrContinue(t *testing.T) {
	for _, jump := range []string{"break", "continue"} {
		_, bag := analyze(t, tryPrelude+`
fn main() {
    let mut i = 0
    while i < 3 {
        try {
            let a: i32 = f1(false)?
            println(a)
        } catch e: E1 {
            println(0)
        } finally {
            `+jump+`
        }
        i = i + 1
    }
}
`)
		if !hasCode(bag, diagnostics.ETryFinally) {
			t.Errorf("a `%s` in `finally` must report E-TRY-FINALLY, got: %v", jump, bag.All())
		}
	}
}

// TestFinallyCannotYieldAValue: a block's trailing expression is its value, so
// `finally { 1 }` would look like it produced the try's result. Only a value
// that could actually be mistaken for that result is a mistake, so the
// unit-valued trailing expression in the next test stays legal.
func TestFinallyCannotYieldAValue(t *testing.T) {
	_, bag := analyze(t, tryPrelude+`
fn main() {
    let v = try {
        let a: i32 = f1(false)?
        a
    } catch e: E1 {
        0
    } finally {
        1
    }
    println(v)
}
`)
	if !hasCode(bag, diagnostics.ETryFinally) {
		t.Fatalf("a `finally` block yielding a non-unit value must report E-TRY-FINALLY, got: %v", bag.All())
	}
}

// TestFinallyWithAUnitTrailingCallIsAccepted is the near-miss: `println(...)`
// is technically a trailing expression of type `()`, and rejecting it would
// break the most natural way to write a cleanup block.
func TestFinallyWithAUnitTrailingCallIsAccepted(t *testing.T) {
	_, bag := analyze(t, tryPrelude+`
fn main() {
    let v = try {
        let a: i32 = f1(false)?
        a
    } catch e: E1 {
        0
    } finally {
        println("done")
    }
    println(v)
}
`)
	if bag.HasErrors() {
		t.Fatalf("a unit-valued trailing expression in `finally` must stay legal; got: %v", bag.All())
	}
}

// TestTryWhoseBodyCannotFailWarns pins W-TRY-NOERR. A body with no `?` cannot
// fail, so every clause is dead. It is a warning rather than an error because
// the code still does what it says and the clause becomes live the moment a
// fallible call is added.
//
// Note that this warning and E-TRY-TYPE always fire together: if the union is
// empty then *no* clause type can be in it, so each clause is also outside the
// union. The warning is the explanation of why the errors are there, which is
// why it is worth emitting separately.
func TestTryWhoseBodyCannotFailWarns(t *testing.T) {
	_, bag := analyze(t, `
fn main() {
    let v = try {
        1
    } catch e: i32 {
        0
    }
    println(v)
}
`)
	found := ""
	for _, d := range bag.Warnings() {
		if d.Code == diagnostics.WTryNoErr {
			found = d.Message
		}
	}
	if found == "" {
		t.Fatalf("a `try` whose body contains no `?` must warn W-TRY-NOERR, got: %v", bag.All())
	}
	if !strings.Contains(found, "cannot fail") {
		t.Errorf("the warning must say the block cannot fail; got %q", found)
	}
}

// TestInnerTryShadowsOuterForWhatItCatches is the nesting rule from PRD section
// 14. The inner try catches E1, so E1 never escapes it: the outer try's union is
// empty and its own E1 clause is dead. If catchFor stopped recording at the
// innermost scope, or if it let a caught error keep travelling outwards, the
// outer clause would be considered live and this test would fail.
func TestInnerTryShadowsOuterForWhatItCatches(t *testing.T) {
	_, bag := analyze(t, tryPrelude+`
fn main() {
    let v = try {
        let x: i32 = try {
            let p: i32 = f1(false)?
            p
        } catch e: E1 {
            1
        }
        x
    } catch e: E1 {
        0
    }
    println(v)
}
`)
	if !hasCode(bag, diagnostics.ETryType) {
		t.Fatalf("an error the inner `try` catches must not reach the outer union, so the outer E1 clause is dead and must report E-TRY-TYPE; got: %v", bag.All())
	}
}

// TestErrorNoClauseNamesEscapesToTheCaller is the positive side of the same
// rule, and PRD section 13's "unmatched errors propagate": the body can fail
// with E1 and E2, only E1 is caught, so E2 leaves the try and the enclosing
// function is allowed to be `Result<i32, E2>`.
func TestErrorNoClauseNamesEscapesToTheCaller(t *testing.T) {
	_, bag := analyze(t, tryPrelude+`
fn outer(b: bool) -> Result<i32, E2> {
    let v = try {
        let a: i32 = f1(false)?
        let c: i32 = f2(b)?
        a + c
    } catch e: E1 {
        0
    }
    return Ok(v + 100)
}

fn main() {
    match outer(false) {
        Ok(v) => println(1),
        Err(e) => println(2),
    }
}
`)
	if bag.HasErrors() {
		t.Fatalf("an error no clause names must propagate to the caller instead of being rejected; got: %v", bag.All())
	}
}

// TestErrorRaisedInsideACatchBlockPropagatesOutwards: catch bodies are checked
// outside the try region, so a failing `?` in one is not handled by a sibling
// clause. Without that, `catch a: E1 { f2(true)? }` would silently transfer to
// its own `catch b: E2` neighbour and the two clauses would form a loop of
// handlers rather than two alternatives.
func TestErrorRaisedInsideACatchBlockPropagatesOutwards(t *testing.T) {
	_, bag := analyze(t, tryPrelude+`
fn outer(b: bool) -> Result<i32, E2> {
    let v = try {
        let a: i32 = f1(b)?
        a
    } catch e: E1 {
        let c: i32 = f2(b)?
        c
    }
    return Ok(v)
}

fn main() {
    match outer(false) {
        Ok(v) => println(1),
        Err(e) => println(2),
    }
}
`)
	if bag.HasErrors() {
		t.Fatalf("a failing `?` inside a catch block must propagate to the enclosing function, not to a sibling clause; got: %v", bag.All())
	}
}

// TestTryValueComesFromBodyOrCatch: the try's value type is the body's when the
// body yields one, and a catch block that disagrees is reported rather than
// silently converted. E-TYPE-002 is the shared "inconsistent types" code; no
// p3-08-specific code is registered for it because it is the same condition.
func TestTryValueComesFromBodyOrCatch(t *testing.T) {
	_, bag := analyze(t, tryPrelude+`
fn main() {
    let v = try {
        let a: i32 = f1(false)?
        a
    } catch e: E1 {
        "not an int"
    }
    println(v)
}
`)
	if !hasCode(bag, diagnostics.EType002) {
		t.Fatalf("a catch block whose value disagrees with the body's must report E-TYPE-002, got: %v", bag.All())
	}
}

// TestTryCatchWithWildcardBindingCompiles: `catch _: T` catches without naming
// the error, which is the spelling for "handle it, do not inspect it".
func TestTryCatchWithWildcardBindingCompiles(t *testing.T) {
	_, bag := analyze(t, tryPrelude+`
fn main() {
    let v = try {
        let a: i32 = f1(true)?
        a
    } catch _: E1 {
        7
    }
    println(v)
}
`)
	if bag.HasErrors() {
		t.Fatalf("`catch _: T` must be accepted; got: %v", bag.All())
	}
}
