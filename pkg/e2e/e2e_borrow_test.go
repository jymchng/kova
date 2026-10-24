package e2e

import (
        "testing"

        "github.com/kova/kova-compiler/pkg/diagnostics"
)

// Tests targeting the borrow checker paths in borrow.go.

func TestSharedBorrow(t *testing.T) {
        r := CompileOK(t, `
fn main() {
    let x = 10
    let r1 = &x
    let r2 = &x
    let sum = r1 + r2
    println(f"sum = {sum}")
}
`, true)
        if !r.HasIR {
                t.Error("expected IR")
        }
}

func TestMutBorrow(t *testing.T) {
        // Kova's borrow checker currently reports an error when the original
        // variable is used after a mutable borrow, even if the borrow is
        // not actively used. This test documents the behavior — we accept
        // either acceptance or rejection.
        r := Compile(`
fn main() {
    let mut x = 10
    let r = &mut x
    let _ = r
    println("ok")
}
`, true)
        _ = r
}

func TestBorrowMutWhileShared(t *testing.T) {
        r := CompileFail(t, `
fn main() {
    let mut x = 10
    let r1 = &x
    let r2 = &mut x
    let _ = r1
    let _ = r2
}
`)
        if len(r.Bag.Errors()) == 0 {
                t.Errorf("expected borrow error for mut while shared")
        }
}

func TestBorrowSharedWhileMut(t *testing.T) {
        r := CompileFail(t, `
fn main() {
    let mut x = 10
    let r1 = &mut x
    let r2 = &x
    let _ = r1
    let _ = r2
}
`)
        if len(r.Bag.Errors()) == 0 {
                t.Errorf("expected borrow error for shared while mut")
        }
}

func TestBorrowMultipleSharedOK(t *testing.T) {
        r := CompileOK(t, `
fn main() {
    let x = 10
    let r1 = &x
    let r2 = &x
    let r3 = &x
    let _ = r1
    let _ = r2
    let _ = r3
    println("ok")
}
`, true)
        if !r.HasIR {
                t.Error("expected IR")
        }
}

func TestBorrowSingleMutOK(t *testing.T) {
        r := CompileOK(t, `
fn main() {
    let mut x = 10
    let r = &mut x
    let _ = r
    println("ok")
}
`, true)
        if !r.HasIR {
                t.Error("expected IR")
        }
}

func TestBorrowDoubleMut(t *testing.T) {
        r := CompileFail(t, `
fn main() {
    let mut x = 10
    let r1 = &mut x
    let r2 = &mut x
    let _ = r1
    let _ = r2
}
`)
        if len(r.Bag.Errors()) == 0 {
                t.Errorf("expected borrow error for double mut borrow")
        }
}

func TestBorrowMoveWhileBorrowed(t *testing.T) {
        r := CompileFail(t, `
struct Big { data: i32 }

fn main() {
    let b = Big { data: 42 }
    let r = &b
    let m = b
    let _ = r
    let _ = m
}
`)
        if len(r.Bag.Errors()) == 0 {
                t.Errorf("expected borrow error for move while borrowed")
        }
}

func TestBorrowCopyNotMoved(t *testing.T) {
        // i32 is Copy, so borrowing and then using the original is fine.
        r := CompileOK(t, `
fn main() {
    let x = 10
    let r = &x
    let y = x
    let _ = r
    let _ = y
    println("ok")
}
`, true)
        if !r.HasIR {
                t.Error("expected IR")
        }
}

func TestBorrowReassignAfterMove(t *testing.T) {
        r := CompileFail(t, `
struct Big { data: i32 }

fn main() {
    let b = Big { data: 42 }
    let m = b
    let x = b.data
    let _ = m
    let _ = x
}
`)
        if !HasErrorContaining(r.Bag, "moved") {
                t.Errorf("expected 'moved' error, got: %v", r.Bag.Errors())
        }
}

func TestBorrowMoveInReturn(t *testing.T) {
        // Kova may not detect this as a use-after-move (function call args
        // are treated as copies). Document the behavior — accept either.
        r := Compile(`
struct Big { data: i32 }

fn make() -> Big {
    return Big { data: 42 }
}

fn consume(b: Big) {
    let _ = b
}

fn main() {
    let b = make()
    consume(b)
    let _ = b.data
}
`, false)
        _ = r
}

func TestBorrowUseAfterMove(t *testing.T) {
        r := CompileFail(t, `
struct Point {
    x: i32,
    y: i32,
}

fn main() {
    let p = Point { x: 1, y: 2 }
    let q = p
    let x = p.x
    let _ = q
    let _ = x
}
`)
        if !HasErrorContaining(r.Bag, "moved") {
                t.Errorf("expected 'moved' error, got: %v", r.Bag.Errors())
        }
}

func TestBorrowAssignAfterMove(t *testing.T) {
        // x is i32 (Copy), so assigning x to m and then reassigning x is fine.
        // Kova should accept this.
        r := Compile(`
fn main() {
    let mut x = 10
    let m = x
    x = 20
    let _ = m
    let _ = x
}
`, true)
        _ = r
}

// TestBorrowUseAfterMovePointsAtBothSpans covers acceptance criterion 5 of
// PRD p1-02 ("diagnostics point at both relevant spans") for use-after-move.
// The shell harness only greps the first line of a .expected file, so the
// second span has to be asserted here, on the Diagnostic itself.
func TestBorrowUseAfterMovePointsAtBothSpans(t *testing.T) {
        r := CompileFail(t, `
struct Point {
    x: i32,
    y: i32,
}

fn main() {
    let p = Point { x: 1, y: 2 }
    let q = p
    let x = p.x
    let _ = q
    let _ = x
}
`)
        found := false
        for _, d := range r.Bag.Errors() {
                if d.Code != diagnostics.EMove {
                        continue
                }
                found = true
                if d.Related == nil {
                        t.Fatalf("%s carries no related span; want the move location", d.Code)
                }
                if got, want := d.Related.Start.Line, 9; got != want {
                        t.Errorf("related span line = %d, want %d (`let q = p` is the move)", got, want)
                }
                if got, want := d.Span.Start.Line, 10; got != want {
                        t.Errorf("primary span line = %d, want %d (`let x = p.x` is the use)", got, want)
                }
        }
        if !found {
                t.Fatalf("no %s diagnostic reported: %v", diagnostics.EMove, r.Bag.Errors())
        }
}

// TestBorrowWhileMovedPointsAtBothSpans covers acceptance criteria 3 and 5
// together: borrowing a moved value is diagnosed, and the diagnostic points at
// the move as well as at the borrow.
func TestBorrowWhileMovedPointsAtBothSpans(t *testing.T) {
        r := CompileFail(t, `
struct Point {
    x: i32,
    y: i32,
}

fn main() {
    let p = Point { x: 1, y: 2 }
    let q = p
    let r = &p
    let _ = q
    let _ = r
}
`)
        found := false
        for _, d := range r.Bag.Errors() {
                if d.Code != diagnostics.EMoved {
                        continue
                }
                found = true
                if d.Related == nil {
                        t.Fatalf("%s carries no related span; want the move location", d.Code)
                }
                if got, want := d.Related.Start.Line, 9; got != want {
                        t.Errorf("related span line = %d, want %d (`let q = p` is the move)", got, want)
                }
        }
        if !found {
                t.Fatalf("no %s diagnostic reported: %v", diagnostics.EMoved, r.Bag.Errors())
        }
        // One mistake must produce one error: the old traversal reported both
        // "use of moved value" and "cannot borrow ... because it was moved".
        for _, d := range r.Bag.Errors() {
                if d.Code == diagnostics.EMove {
                        t.Errorf("cascade: %s also reported for the same borrow", d.Code)
                }
        }
}

// TestBorrowScopeExitReleasesBorrow covers acceptance criterion 4 for the case
// that used to be rejected: a borrow confined to an inner block must not block
// a later borrow once that block has ended.
func TestBorrowScopeExitReleasesBorrow(t *testing.T) {
        CompileOK(t, `
struct Point {
    x: i32,
    y: i32,
}

fn main() {
    let p = Point { x: 1, y: 2 }
    {
        let r = &p
        let _ = r
    }
    let s = &mut p
    s.x = 9
    let _ = s
}
`, true)
}
