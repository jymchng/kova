package llvm

import (
	"strings"
	"testing"
)

// nonExhaustiveIR compiles a program whose `match n { 0 => .., 1 => .. }` has no
// arm matching n = 7 and returns the generated IR plus the panic message the
// emitter must have interned.
func nonExhaustiveIR(t *testing.T, src string) string {
	t.Helper()
	ir, _ := compileToIR(t, src)
	return ir
}

// TestEmitNonExhaustiveMatchTrap verifies that a match which cannot match its
// scrutinee traps instead of silently producing an arbitrary value.
//
// Before the fix the fall-through reached the end block with a phi filled from
// an uninitialized register: `classify(7)` printed 31469 and `choose(false)`
// printed 532815584. The IR for those programs contained a bare `unreachable`
// (undefined behaviour) and no call to the runtime's panic helper at all.
func TestEmitNonExhaustiveMatchTrap(t *testing.T) {
	ir := nonExhaustiveIR(t, `
fn classify(n: i32) -> i32 {
    match n {
        0 => 100,
        1 => 200,
    }
}
fn main() {
    println(classify(7))
}
`)
	if !strings.Contains(ir, "call void @kova_panic(i8* ") {
		t.Error("expected the unmatched-match path to call kova_panic; got no such call")
	}
	if !strings.Contains(ir, "@.str.trap.") {
		t.Error("expected an interned panic-message constant (@.str.trap.N)")
	}
	if !strings.Contains(ir, "non-exhaustive match at") {
		t.Error("expected the panic message to name the failing match")
	}
	// The result phi must only be fed by real arm blocks; the unmatched path
	// must terminate in the trap before (not at) the end block.
	if strings.Contains(ir, "mexpr.phi") && !strings.Contains(ir, "call void @exit(i32 1) noreturn") {
		t.Error("expected the trap to be a non-returning path (call void @exit(i32 1) noreturn)")
	}
}

// TestEmitNonExhaustiveBoolMatchTrap is the `bool` counterpart: `match b {
// true => 1 }` called with false used to yield 532815584.
func TestEmitNonExhaustiveBoolMatchTrap(t *testing.T) {
	ir := nonExhaustiveIR(t, `
fn choose(b: bool) -> i32 {
    match b {
        true => 1,
    }
}
fn main() {
    println(choose(false))
}
`)
	if !strings.Contains(ir, "@.str.trap.") {
		t.Error("expected a non-exhaustive bool match to intern a trap message")
	}
	if !strings.Contains(ir, "call void @kova_panic(i8* ") {
		t.Error("expected a non-exhaustive bool match to call kova_panic")
	}
}

// TestEmitNonExhaustiveMatchStmtTrap verifies the statement form of a match
// (whose value is discarded) traps as well: the missing arm must not be a
// silent no-op.
func TestEmitNonExhaustiveMatchStmtTrap(t *testing.T) {
	ir := nonExhaustiveIR(t, `
fn report(n: i32) {
    match n {
        0 => println("zero"),
        1 => println("one"),
    }
}
fn main() {
    report(5)
}
`)
	if !strings.Contains(ir, "call void @kova_panic(i8* ") {
		t.Error("expected a non-exhaustive match statement to trap")
	}
}

// TestEmitExhaustiveMatchHasNoTrap is the control: an exhaustive match (all
// Option variants, or a catch-all wildcard) must stay exactly as before, with
// no panic call and no interned trap message.
func TestEmitExhaustiveMatchHasNoTrap(t *testing.T) {
	cases := map[string]string{
		"all variants": `
fn f(o: Option<i32>) -> i32 {
    match o {
        Some(x) => x,
        None => 0,
    }
}
fn main() {
    println(f(None))
}
`,
		"wildcard catch-all": `
fn f(n: i32) -> i32 {
    match n {
        0 => 100,
        _ => 200,
    }
}
fn main() {
    println(f(7))
}
`,
		"enum all variants": `
enum E { A, B }
fn f(e: E) -> i32 {
    match e {
        E::A => 1,
        E::B => 2,
    }
}
fn main() {
    println(f(E::A))
}
`,
	}
	for name, src := range cases {
		t.Run(name, func(t *testing.T) {
			ir, _ := compileToIR(t, src)
			if strings.Contains(ir, "@.str.trap.") {
				t.Error("an exhaustive match must not intern a trap message")
			}
			if strings.Contains(ir, "call void @kova_panic") {
				t.Error("an exhaustive match must not call kova_panic")
			}
		})
	}
}
