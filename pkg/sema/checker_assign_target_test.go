package sema

import (
	"strings"
	"testing"

	"github.com/kova/kova-compiler/pkg/diagnostics"
)

// What a plain `target = value` may write through.
//
// `*p = v` parses and checks (a dereference is a place), but nothing validated
// the target of a *plain* assignment: only the destructuring form did, through
// isAssignablePlace. So `*p + 1 = v` type-checked, codegen stored into a
// temporary that nothing ever read, and the program ran as if the statement had
// not been written - a silently discarded store, which is worse than a
// rejection. The parser deliberately still accepts the shape (its job is the
// syntax; `TestAssignmentTargetThatIsNotAPlaceStillParses` in pkg/parser pins
// that), and this is the rule that refuses it.

const assignPlacePrelude = `
extern "C" fn malloc(n: usize) -> *u8;
struct H { magic: u32, len: u32 }
`

func TestAssignmentTargetMayBeADereference(t *testing.T) {
	src := assignPlacePrelude + `
fn main() {
    let p: *u8 = malloc(16)
    *p = 1u8
    let h: *H = p as *H
    (*h).magic = 7u32
    *h = H { magic: 1u32, len: 2u32 }
    println((*h).magic as i64)
}
`
	if _, bag := analyze(t, src); len(bag.Errors()) != 0 {
		t.Fatalf("expected no errors, got: %v", bag.All())
	}
}

func TestAssignmentTargetMayBeAFieldOrAnElement(t *testing.T) {
	src := `
struct Pair { a: i32, b: i32 }
fn main() {
    let mut p: Pair = Pair { a: 1, b: 2 }
    p.a = 3
    let mut xs: [i32; 2] = [1, 2]
    xs[0] = 9
    println(p.a + xs[0])
}
`
	if _, bag := analyze(t, src); len(bag.Errors()) != 0 {
		t.Fatalf("expected no errors, got: %v", bag.All())
	}
}

func TestAssignmentTargetMustBeAPlace(t *testing.T) {
	cases := []struct {
		name string
		stmt string
		// text is what the diagnostic must name as the rejected target.
		text string
	}{
		{"sum of a dereference", `*p + 1 = 2u8`, "*p + 1"},
		{"literal", `1 = 1i32`, "1"},
		{"call result", `make() = 1i32`, "make(...)"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			src := assignPlacePrelude + `
fn make() -> i32 { return 1 }
fn main() {
    let p: *u8 = malloc(8)
    let n: i32 = 3
    ` + tc.stmt + `
    println(n)
}
`
			_, bag := analyze(t, src)
			var got diagnostics.Diagnostic
			found := false
			for _, e := range bag.Errors() {
				if e.Code == diagnostics.EType001 {
					got, found = e, true
					break
				}
			}
			if !found {
				t.Fatalf("%q was accepted: an assignment target that is not a place must be "+
					"reported, or the store is silently discarded. Errors: %v", tc.stmt, bag.All())
			}
			want := "cannot assign to this expression"
			if !strings.Contains(got.Message, want) {
				t.Errorf("message %q does not name the rule (%q)", got.Message, want)
			}
			if !strings.Contains(got.Message, "local, a field, an element or a dereference") {
				t.Errorf("message %q does not say what a target may be", got.Message)
			}
			if !strings.Contains(got.Message, tc.text) {
				t.Errorf("message %q does not name the rejected target %q", got.Message, tc.text)
			}
		})
	}
}

// TestDestructureTargetStillRejectsNonPlaces keeps the older, destructuring half
// of the same rule intact while the plain form is added: a destructuring target
// is checked by the same predicate (isAssignablePlace), so a dereference must now
// be accepted there too rather than only in a plain assignment.
func TestDestructureTargetAcceptsADereference(t *testing.T) {
	src := assignPlacePrelude + `
fn main() {
    let p: *u8 = malloc(16)
    (*p, (*(p + 1))) = (1u8, 2u8)
    println((*p) as i64)
}
`
	if _, bag := analyze(t, src); len(bag.Errors()) != 0 {
		t.Fatalf("expected no errors, got: %v", bag.All())
	}
}
