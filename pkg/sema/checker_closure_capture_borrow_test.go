package sema

import (
	"strings"
	"testing"

	"github.com/kova/kova-compiler/pkg/diagnostics"
)

// Ownership of closure captures, pinned.
//
// PRD p1-07 section 8 says "`move` captures by value; default captures by
// reference where possible" and section 16 says "`move` must transfer ownership
// exactly once". Until these tests existed the borrow pass had no *ClosureExpr
// case at all (grep for "Closure" in borrow.go returned nothing), so neither
// rule was enforced:
//
//	let q = p            // p moved, later use is E-BORROW-MOVE
//	let f = move || p.x  // p NOT moved, later use compiled and printed 1
//
// The two spellings mean the same thing about `p`, so they must be diagnosed the
// same way. A `move` capture of a Copy value (`move || x` on an i32) stays a
// copy, exactly like `let q = x`, and a plain (non-`move`) capture only reads
// the variable - both are covered below so the fix cannot turn into "every
// capture moves".

// TestClosureMoveCaptureTakesOwnership covers the positive direction: after a
// `move` closure captures a non-Copy value, that value is gone.
func TestClosureMoveCaptureTakesOwnership(t *testing.T) {
	cases := []struct {
		name string
		// use is the line that must be rejected; closure is the line the
		// "moved here" note must point at.
		src     string
		use     string
		closure string
	}{
		{
			name: "field of a moved struct read after the capture",
			src: `struct P { x: i32 }
fn main() {
    let p = P { x: 1 }
    let f = move || p.x
    println(f())
    println(p.x)
}
`,
			use:     "println(p.x)",
			closure: "move || p.x",
		},
		{
			name: "the whole struct used after the capture",
			src: `struct P { x: i32 }
fn take(p: P) -> i32 { return p.x }
fn main() {
    let p = P { x: 1 }
    let f = move || p.x
    println(take(p))
    println(f())
}
`,
			use:     "take(p)",
			closure: "move || p.x",
		},
		{
			name: "a String captured by a move closure",
			src: `fn main() {
    let s = String::from_utf8("hi")
    let f = move || len(s)
    println(f())
    println(len(s))
}
`,
			use:     "println(len(s))",
			closure: "move || len(s)",
		},
		{
			// The coerced spelling: the closure is wrapped in a CoerceExpr that
			// turns the fat pointer into a plain function pointer. The borrow
			// pass deliberately does not walk into a CoerceExpr (a coercion
			// boxes a copy), so the closure case has to look through it or the
			// move would be missed exactly where it escapes as a `fn` value.
			name: "a move closure coerced to a fn pointer",
			src: `struct P { x: i32 }
fn main() {
    let p = P { x: 7 }
    let f: fn() -> i32 = move || p.x
    println(f())
    println(p.x)
}
`,
			use:     "println(p.x)",
			closure: "move || p.x",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			bag := checkCtorSrc(t, c.src)
			d, ok := findDiagnostic(bag, diagnostics.SeverityError, "use of moved value")
			if !ok {
				t.Fatalf("expected a use-after-move error, got: %v", bag.All())
			}
			if d.Code != diagnostics.EMove {
				t.Errorf("diagnostic code = %s, want %s", d.Code, diagnostics.EMove)
			}
			// The error must blame the *use*, not the closure: a user who reads
			// "use of moved value" on the `move` line would look in the wrong
			// place.
			assertLocatedOnLine(t, c.src, d, c.use)
			// And the note must point at the closure that took the value, which
			// is what makes the diagnostic actionable.
			if d.Related == nil {
				t.Fatalf("diagnostic %q has no related span: the move site is not reported", d.Message)
			}
			lines := strings.Split(c.src, "\n")
			line := d.Related.Start.Line
			if line < 1 || line > len(lines) {
				t.Fatalf("related span has no usable source location (line %d)", line)
			}
			if !strings.Contains(lines[line-1], c.closure) {
				t.Errorf("related span points at line %d (%q), which does not contain the closure %q",
					line, strings.TrimSpace(lines[line-1]), c.closure)
			}
			if d.RelatedNote == "" {
				t.Errorf("related span carries no note explaining the move")
			}
		})
	}
}

// TestClosureByRefCaptureOfMovedValueRejected covers the other direction: a
// closure without `move` captures by reference, so reading a binding that was
// already moved is an error at the capture, not a silent read of a dead value
// at call time.
func TestClosureByRefCaptureOfMovedValueRejected(t *testing.T) {
	const src = `struct P { x: i32 }
fn main() {
    let p = P { x: 1 }
    let q = p
    let f = || p.x
    println(f())
    println(q.x)
}
`
	bag := checkCtorSrc(t, src)
	d, ok := findDiagnostic(bag, diagnostics.SeverityError, "use of moved value")
	if !ok {
		t.Fatalf("expected a use-after-move error at the capture, got: %v", bag.All())
	}
	if d.Code != diagnostics.EMove {
		t.Errorf("diagnostic code = %s, want %s", d.Code, diagnostics.EMove)
	}
	assertLocatedOnLine(t, src, d, "|| p.x")
	if d.Related == nil {
		t.Fatalf("diagnostic %q has no related span: the earlier move is not reported", d.Message)
	}
	assertRelatedOnLine(t, src, d, "let q = p")
}

// TestClosureCaptureKeepsValueUsable covers what must NOT be an error: a
// by-reference capture is a read, and a `move` capture of a Copy value is a
// copy, so the variable stays usable in both cases. Without this, "capture
// moves the variable" would be a plausible - and wrong - way to make the
// rejection tests above pass.
func TestClosureCaptureKeepsValueUsable(t *testing.T) {
	cases := []struct {
		name string
		src  string
	}{
		{
			name: "by-reference capture, value used before and after the call",
			src: `struct P { x: i32 }
fn main() {
    let p = P { x: 1 }
    let f = || p.x
    println(p.x)
    println(f())
    println(p.x)
}
`,
		},
		{
			name: "move capture of a Copy i32, value still usable",
			src: `fn main() {
    let x = 5
    let f = move || x + 1
    println(f())
    println(x)
}
`,
		},
		{
			name: "move capture of a String, original used before the capture only",
			src: `fn main() {
    let s = String::from_utf8("hi")
    println(len(s))
    let f = move || len(s)
    println(f())
}
`,
		},
		{
			name: "non-capturing move closure",
			src: `fn main() {
    let f = move || 42
    println(f())
}
`,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			bag := checkCtorSrc(t, c.src)
			if bag.HasErrors() {
				t.Fatalf("expected no errors, got: %v", bag.All())
			}
		})
	}
}

// assertRelatedOnLine is assertLocatedOnLine for the second span of a
// diagnostic.
func assertRelatedOnLine(t *testing.T, src string, d diagnostics.Diagnostic, needle string) {
	t.Helper()
	if d.Related == nil {
		t.Fatalf("diagnostic %q has no related span", d.Message)
	}
	lines := strings.Split(src, "\n")
	line := d.Related.Start.Line
	if line < 1 || line > len(lines) {
		t.Fatalf("related span has no usable source location (line %d)", line)
	}
	if !strings.Contains(lines[line-1], needle) {
		t.Errorf("related span points at line %d (%q), which does not contain %q",
			line, strings.TrimSpace(lines[line-1]), needle)
	}
}

// TestReturnedClosureCannotCaptureByReference covers PRD p1-07 section 16's
// "captured references must not outlive their source". The environment struct is
// GC-allocated and survives the return, but a capture without `move` stores a
// pointer to the *declaring frame's* slot, so the returned closure reads a dead
// stack slot: `fn make() -> fn() -> i32 { let x = 5; return || x }` compiled and
// `println(make()())` printed 22404 in the run that found this.
//
// The rejection has to survive the wrappers the spelling actually appears in, so
// each form below is a separate case; `move` is the documented fix and must stay
// accepted (covered by TestMoveClosureMayBeReturned).
func TestReturnedClosureCannotCaptureByReference(t *testing.T) {
	cases := []struct {
		name string
		src  string
	}{
		{
			name: "returned directly",
			src: `fn make() -> fn() -> i32 {
    let x = 5
    return || x
}
fn main() { let f = make(); println(f()) }
`,
		},
		{
			name: "returned through an if/else",
			src: `fn make(c: bool) -> fn() -> i32 {
    let x = 5
    if c {
        return || x
    } else {
        return || x + 1
    }
}
fn main() { let f = make(true); println(f()) }
`,
		},
		{
			name: "returned through a block expression",
			src: `fn make() -> fn() -> i32 {
    let x = 5
    return { || x }
}
fn main() { let f = make(); println(f()) }
`,
		},
		{
			name: "capturing a parameter by reference",
			src: `fn make(x: i32) -> fn() -> i32 {
    return || x
}
fn main() { let f = make(9); println(f()) }
`,
		},
		{
			name: "capturing a struct field by reference",
			src: `struct P { x: i32 }
fn make() -> fn() -> i32 {
    let p = P { x: 5 }
    return || p.x
}
fn main() { let f = make(); println(f()) }
`,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			bag := checkCtorSrc(t, c.src)
			d, ok := findDiagnostic(bag, diagnostics.SeverityError, "captures")
			if !ok {
				t.Fatalf("expected a capture-escapes error, got: %v", bag.All())
			}
			if d.Code != diagnostics.EBorrow013 {
				t.Errorf("diagnostic code = %s, want %s", d.Code, diagnostics.EBorrow013)
			}
			// The message must name the variable and the fix, otherwise it says
			// "invalid capture" and leaves the reader to guess.
			for _, want := range []string{"by reference", "returned", "move"} {
				if !strings.Contains(d.Message, want) {
					t.Errorf("message %q does not mention %q", d.Message, want)
				}
			}
			assertLocatedOnLine(t, c.src, d, "return")
		})
	}
}

// TestMoveClosureMayBeReturned is the other half: the documented spelling -
// `move` - must stay accepted, and the closure must capture a local, a parameter
// and a struct field alike.
func TestMoveClosureMayBeReturned(t *testing.T) {
	cases := []struct{ name, src string }{
		{
			name: "local captured by value",
			src: `fn make() -> fn() -> i32 {
    let x = 5
    return move || x
}
fn main() { let f = make(); println(f()) }
`,
		},
		{
			name: "parameter captured by value",
			src: `fn make(x: i32) -> fn() -> i32 {
    return move || x
}
fn main() { let f = make(9); println(f()) }
`,
		},
		{
			name: "struct bound with a move closure, then returned",
			src: `struct Holder { f: fn() -> i32 }
fn make() -> Holder {
    let x = 5
    let h = Holder { f: move || x }
    return h
}
fn main() {
    let h = make()
    let g = h.f
    println(g())
}
`,
		},
		{
			name: "non-capturing closure",
			src: `fn make() -> fn() -> i32 {
    return || 5
}
fn main() { let f = make(); println(f()) }
`,
		},
		{
			name: "by-reference capture used in the same frame",
			src: `fn use_it() -> i32 {
    let x = 5
    let f = || x
    return f()
}
fn main() { println(use_it()) }
`,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			bag := checkCtorSrc(t, c.src)
			if bag.HasErrors() {
				t.Fatalf("expected no errors, got: %v", bag.All())
			}
		})
	}
}

// Which `return` expressions count as "the closure leaves this frame" is a
// judgement, and getting it wrong is a two-sided failure: too loose and the
// memory-unsafe program compiles, too tight and a working program is rejected.
//
// The first version of the check walked every expression a `return` mentions, so
// it rejected
//
//	return apply_n(|| x)          // apply_n calls the closure, returns an i32
//
// although the closure is only *called* inside apply_n and never leaves the
// frame - the shape PRD section 6 calls its target user. It also missed
//
//	let g = || x; return g        // the same escape, one binding later
//
// which compiled and read the dead slot the check exists to reject. The three
// tests below pin the boundary, in both directions.

// TestClosureEscapesThroughABinding covers the "one binding later" spelling: a
// closure stored in a local and then returned is the same escape as returning
// the closure expression, and used to compile to garbage.
func TestClosureEscapesThroughABinding(t *testing.T) {
	cases := []struct {
		name    string
		src     string
		closure string // the line the diagnostic must point at
	}{
		{
			name: "returned through one binding",
			src: `fn make() -> fn() -> i32 {
    let x = 5
    let g = || x
    return g
}
fn main() { let f = make(); println(f()) }
`,
			closure: "let g = || x",
		},
		{
			name: "returned through an alias",
			src: `fn make() -> fn() -> i32 {
    let x = 5
    let g = || x
    let h = g
    return h
}
fn main() { let f = make(); println(f()) }
`,
			closure: "let g = || x",
		},
		{
			name: "returned through a trait-object coercion",
			src: `fn make() -> fn() -> i32 {
    let x = 5
    let g: fn() -> i32 = || x
    return g
}
fn main() { let f = make(); println(f()) }
`,
			closure: "let g: fn() -> i32 = || x",
		},
		{
			name: "field of a struct bound then returned",
			src: `struct Holder { f: fn() -> i32 }
fn make() -> Holder {
    let x = 5
    let h = Holder { f: || x }
    return h
}
fn main() {
    let h = make()
    let g = h.f
    println(g())
}
`,
			closure: "let h = Holder { f: || x }",
		},
		{
			name: "assigned then returned",
			src: `fn make(c: bool) -> fn() -> i32 {
    let x = 5
    let mut g = || 1
    g = || x + 1
    return g
}
fn main() { let f = make(true); println(f()) }
`,
			closure: "g = || x + 1",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			bag := checkCtorSrc(t, c.src)
			d, ok := findDiagnostic(bag, diagnostics.SeverityError, "captures")
			if !ok {
				t.Fatalf("expected a capture-escapes error, got: %v", bag.All())
			}
			if d.Code != diagnostics.EBorrow013 {
				t.Errorf("diagnostic code = %s, want %s", d.Code, diagnostics.EBorrow013)
			}
			assertLocatedOnLine(t, c.src, d, c.closure)
		})
	}
}

// TestClosureConsumedInReturnExpressionIsAccepted is the other side: a closure
// that the returned expression *uses* - calls, passes to a callee that returns
// something else, or binds and drops inside a returned block - does not leave the
// frame and must not be reported. Rejecting these was the first version's false
// positive; each case below is a working program.
func TestClosureConsumedInReturnExpressionIsAccepted(t *testing.T) {
	cases := []struct{ name, src string }{
		{
			// The regression that motivated this test: apply_n only calls the
			// closure, so nothing outlives the frame.
			name: "passed to a callee that returns a non-callable",
			src: `fn apply_n(g: fn() -> i32) -> i32 {
    return g() + g()
}
fn f() -> i32 {
    let x = 5
    return apply_n(|| x)
}
fn main() { println(f()) }
`,
		},
		{
			name: "passed to a method that returns a non-callable",
			src: `struct Runner { pad: i32 }
impl Runner {
    fn twice(self, g: fn() -> i32) -> i32 {
        return g() + g()
    }
}
fn f() -> i32 {
    let x = 5
    let r = Runner { pad: 0 }
    return r.twice(|| x)
}
fn main() { println(f()) }
`,
		},
		{
			name: "bound to a local inside a returned block",
			src: `fn f() -> i32 {
    let c = 1
    return { let g = || c; 3 }
}
fn main() { println(f()) }
`,
		},
		{
			name: "bound to a local and called in the same frame",
			src: `fn f() -> i32 {
    let x = 5
    let g = || x
    return g()
}
fn main() { println(f()) }
`,
		},
		{
			name: "used in the condition of a returned if/else",
			src: `fn f() -> i32 {
    let x = 5
    let g = || x
    return if g() > 0 { 1 } else { 0 }
}
fn main() { println(f()) }
`,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			bag := checkCtorSrc(t, c.src)
			if bag.HasErrors() {
				t.Fatalf("expected no errors, got: %v", bag.All())
			}
		})
	}
}

// TestClosureCarriedByReturnedValueIsRejected is the soundness half of the same
// boundary: narrowing the walk must not open the hole again. A closure handed to
// a callee whose result is callable can be the value that comes back, and one
// placed in a returned aggregate comes back inside it.
func TestClosureCarriedByReturnedValueIsRejected(t *testing.T) {
	cases := []struct{ name, src string }{
		{
			name: "argument of a callee returning a callable",
			src: `fn id(g: fn() -> i32) -> fn() -> i32 {
    return g
}
fn f() -> fn() -> i32 {
    let x = 5
    return id(|| x)
}
fn main() { let g = f(); println(g()) }
`,
		},
		{
			name: "field of a returned struct",
			src: `struct Holder { f: fn() -> i32 }
fn make() -> Holder {
    let x = 5
    return Holder { f: || x }
}
fn main() {
    let h = make()
    let g = h.f
    println(g())
}
`,
		},
		{
			name: "element of a returned tuple",
			src: `fn make() -> (fn() -> i32, i32) {
    let x = 5
    return (|| x, 1)
}
fn main() {
    let p = make()
    println(p.1)
}
`,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			bag := checkCtorSrc(t, c.src)
			if _, ok := findDiagnostic(bag, diagnostics.SeverityError, "captures"); !ok {
				t.Fatalf("expected a capture-escapes error, got: %v", bag.All())
			}
		})
	}
}

// TestClosureEscapesThroughAFieldProjection covers the spelling the per-local map
// could not see. `closureOf` answers "does this local hold a closure anywhere?",
// which is enough for `return h` but not for `return h.f`: the pass knew that
// *some* field of `h` held a closure, not which one, so the projection fell
// through the walk and compiled to a read of a dead stack slot -
//
//	struct Holder { f: fn() -> i32, pad: i32 }
//	fn make() -> fn() -> i32 {
//	    let x = 5
//	    let h = Holder { f: || x, pad: 7 }
//	    return h.f            // printed 157392360 instead of 5
//	}
//
// The fix is a per-local, per-field map (closureIn) fed by recordLocalClosure, so
// the walk can resolve a projection to the closure the field was built with. The
// accepted half below is what keeps that precision honest: `return h.pad` reads a
// field with no closure and must keep compiling, or the fix would reject working
// programs instead of protecting them.
func TestClosureEscapesThroughAFieldProjection(t *testing.T) {
	cases := []struct {
		name    string
		src     string
		closure string // the line the diagnostic must point at
	}{
		{
			name: "returned directly through the field",
			src: `struct Holder { f: fn() -> i32, pad: i32 }
fn make() -> fn() -> i32 {
    let x = 5
    let h = Holder { f: || x, pad: 7 }
    return h.f
}
fn main() { println(make()()) }
`,
			closure: "let h = Holder { f: || x, pad: 7 }",
		},
		{
			name: "bound from the field, then returned",
			src: `struct Holder { f: fn() -> i32, pad: i32 }
fn make() -> fn() -> i32 {
    let x = 5
    let h = Holder { f: || x, pad: 7 }
    let g = h.f
    return g
}
fn main() { println(make()()) }
`,
			closure: "let h = Holder { f: || x, pad: 7 }",
		},
		{
			name: "through an alias of the struct",
			src: `struct Holder { f: fn() -> i32, pad: i32 }
fn make() -> fn() -> i32 {
    let x = 5
    let h = Holder { f: || x, pad: 7 }
    let h2 = h
    return h2.f
}
fn main() { println(make()()) }
`,
			closure: "let h = Holder { f: || x, pad: 7 }",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			bag := checkCtorSrc(t, c.src)
			d, ok := findDiagnostic(bag, diagnostics.SeverityError, "captures")
			if !ok {
				t.Fatalf("expected a capture-escapes error, got: %v", bag.All())
			}
			if d.Code != diagnostics.EBorrow013 {
				t.Errorf("diagnostic code = %s, want %s", d.Code, diagnostics.EBorrow013)
			}
			assertLocatedOnLine(t, c.src, d, c.closure)
		})
	}
}

// TestFieldProjectionThatCarriesNoClosureIsAccepted is the false-positive guard
// for the per-field rule: reading a field that holds no closure out of a struct
// whose *other* field does must keep compiling, and a field holding a `move`
// closure is owned by the value it was moved into, so returning it is fine.
func TestFieldProjectionThatCarriesNoClosureIsAccepted(t *testing.T) {
	cases := []struct{ name, src string }{
		{
			name: "field with no closure on a struct that has one",
			src: `struct Holder { f: fn() -> i32, pad: i32 }
fn make() -> i32 {
    let x = 5
    let h = Holder { f: || x, pad: 7 }
    return h.pad
}
fn main() { println(make()) }
`,
		},
		{
			name: "field holding a move closure",
			src: `struct Holder { f: fn() -> i32, pad: i32 }
fn make() -> fn() -> i32 {
    let x = 5
    let h = Holder { f: move || x, pad: 7 }
    return h.f
}
fn main() { println(make()()) }
`,
		},
		{
			name: "closure field only called inside the frame",
			src: `struct Holder { f: fn() -> i32, pad: i32 }
fn make() -> i32 {
    let x = 5
    let h = Holder { f: || x, pad: 7 }
    let g = h.f
    return g() + h.pad
}
fn main() { println(make()) }
`,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			bag := checkCtorSrc(t, c.src)
			if d, ok := findDiagnostic(bag, diagnostics.SeverityError, "captures"); ok {
				t.Fatalf("unexpected capture-escapes error: %s: %s", d.Code, d.Message)
			}
		})
	}
}
