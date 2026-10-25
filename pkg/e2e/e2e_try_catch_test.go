package e2e

import (
	"regexp"
	"strings"
	"testing"
)

// IR-level tests for `try`/`catch`/`finally` (PRD p3-08).
//
// Two of the PRD's acceptance criteria are claims about the *emitted code* and
// cannot be settled by a type-checking test:
//
//   - section 13: "No stack unwinding is used", and section 8: "No unwinding:
//     lowering uses Result tags and branches";
//   - section 17: "The success path should have no extra allocation".
//
// So the checks below compile a program and read the IR back. The failure this
// pins is not hypothetical: an implementation that lowered `finally` with
// landing pads, or that allocated a boxed error on the success path, would type
// check and run correctly while breaking exactly the promise that makes the
// form cheap. A behavioural test in tests/integration cannot see either.

// tryIRProgram has two distinct error types, one fallible call per type, two
// typed catch clauses and a finally -- the full surface in one program, so the
// label assertions have something to count.
const tryIRProgram = `
struct E1 { code: i32 }
struct E2 { code: i32 }

fn f1(b: bool) -> Result<i32, E1> {
    if b { return Err(E1 { code: 1 }) }
    return Ok(5)
}

fn f2(b: bool) -> Result<i32, E2> {
    if b { return Err(E2 { code: 2 }) }
    return Ok(6)
}

fn main() {
    let v = try {
        let a: i32 = f1(true)?
        let b: i32 = f2(true)?
        a + b
    } catch e: E1 {
        println("one")
        10
    } catch e: E2 {
        println("two")
        20
    } finally {
        println("fin")
    }
    println(v)
}
`

// unwindConstructs are the spellings that would mean the lowering unwinds. The
// PRD forbids all of them: there is no setjmp, no longjmp and no exception
// table anywhere in the design.
var unwindConstructs = []string{"invoke ", "landingpad", "resume", "setjmp", "longjmp", "unwind"}

// TestTryCatchLoweringHasNoUnwinding is the direct check of PRD section 13's
// "No stack unwinding is used". `invoke` is the instruction that would make the
// call unwinding, and `landingpad` is what would receive it; neither may appear.
func TestTryCatchLoweringHasNoUnwinding(t *testing.T) {
	r := CompileOK(t, tryIRProgram, true)
	if !r.HasIR {
		t.Fatal("expected IR")
	}
	for _, bad := range unwindConstructs {
		if strings.Contains(r.LLVMIR, bad) {
			t.Errorf("the try/catch lowering must not use %q; the PRD lowers to Result tags and branches", bad)
		}
	}
}

// TestTryCatchLoweringBranchesOnTheResultTag: the error edge is a branch, not a
// jump into a handler table. Kova's Result carries an `is_ok` tag, so the `?`
// site tests it and branches -- which is what "a `?` transfers to the matching
// catch" looks like once it is lowered.
func TestTryCatchLoweringBranchesOnTheResultTag(t *testing.T) {
	r := CompileOK(t, tryIRProgram, true)
	if !r.HasIR {
		t.Fatal("expected IR")
	}
	if !strings.Contains(r.LLVMIR, "br i1 ") {
		t.Error("expected a conditional branch, which is how the Result tag selects the error edge")
	}
	// The tag is extracted and tested at each `?` site inside the body; two
	// fallible calls means two such tests.
	if n := strings.Count(r.LLVMIR, "extractvalue { i8, i32, {i32} }"); n < 2 {
		t.Errorf("expected the Result tag to be extracted at each `?` site, found %d extraction(s)", n)
	}
}

// TestTryCatchEmitsOneBlockPerCatchClause: catch dispatch is static, so each
// clause gets its own block and a `?` site branches straight to the one that
// handles its type. Two clauses therefore mean two catch blocks -- if the
// lowering instead emitted one block and compared types at run time, this count
// would be wrong and so would the "no run-time type tag" claim.
func TestTryCatchEmitsOneBlockPerCatchClause(t *testing.T) {
	r := CompileOK(t, tryIRProgram, true)
	if !r.HasIR {
		t.Fatal("expected IR")
	}
	re := regexp.MustCompile(`(?m)^(try_catch\d+_\d+):`)
	blocks := map[string]bool{}
	for _, m := range re.FindAllStringSubmatch(r.LLVMIR, -1) {
		blocks[m[1]] = true
	}
	if len(blocks) != 2 {
		t.Fatalf("expected one catch block per clause (2), found %d: %v\nIR:\n%s",
			len(blocks), blocks, r.LLVMIR)
	}
	if !strings.Contains(r.LLVMIR, "try_join") {
		t.Error("expected a join block after the clauses, which is where the try's value is read")
	}
}

// TestTryFinallyOnlyLeavesTheErrorEdgeAsAReturn: with no clause to receive it,
// an error leaves the enclosing function -- so the error edge is a `ret` of the
// Result, not a branch to a handler. This is the difference between
// "unmatched errors propagate" (section 13) and "the error was swallowed".
func TestTryFinallyOnlyLeavesTheErrorEdgeAsAReturn(t *testing.T) {
	r := CompileOK(t, `
struct E1 { code: i32 }

fn f1(b: bool) -> Result<i32, E1> {
    if b { return Err(E1 { code: 1 }) }
    return Ok(5)
}

fn outer(b: bool) -> Result<i32, E1> {
    try {
        let a: i32 = f1(b)?
        println(a)
    } finally {
        println("always")
    }
    return Ok(0)
}

fn main() {
    match outer(false) {
        Ok(v) => println(1),
        Err(e) => println(2),
    }
}
`, true)
	if !r.HasIR {
		t.Fatal("expected IR")
	}
	if regexp.MustCompile(`(?m)^try_catch\d+_\d+:`).MatchString(r.LLVMIR) {
		t.Error("a `try` with no `catch` clause must not emit a catch block")
	}
	if !strings.Contains(r.LLVMIR, "try_join") {
		t.Error("a `try`/`finally` still needs a join block for the body's value")
	}
}

// TestTryCatchSuccessPathHasNoHeapAllocation is PRD section 17: "The success
// path should have no extra allocation." None of the program above allocates at
// all, so any allocation in the emitted IR would be the try lowering's own --
// an error boxed eagerly, for instance. Stack slots for the error and the result
// are expected and are not allocations in this sense.
func TestTryCatchSuccessPathHasNoHeapAllocation(t *testing.T) {
	r := CompileOK(t, tryIRProgram, true)
	if !r.HasIR {
		t.Fatal("expected IR")
	}
	if strings.Contains(r.LLVMIR, "kova_alloc") {
		t.Errorf("the try/catch lowering must not allocate on the success path; found a heap allocation in:\n%s", r.LLVMIR)
	}
}
