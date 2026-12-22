// An `enum` variant may carry a payload, and the analyzer models it instead of
// refusing the declaration.
//
// The claim under test: `decl_add_enum` in compiler/sema.kova records every
// variant's constructor name and payload field types in Decls, and the
// recursive-size walk follows those payloads the way it follows struct fields.
// Before this landing `enum Shape { Circle(i32) }` refused with "an `enum`
// variant with a payload" (51 corpus fixtures: 34 stage-0 accepts, 17 rejects),
// so nothing behind the declaration was ever analyzed.
//
// The three programs below are the three outcomes the model can produce, and
// each is compared byte for byte against stage-0:
//
//   - a payload declaration nothing constructs: both sides accept it;
//   - a payload that stores the enum by value (no indirection): both sides
//     report the same E-TYPE-027, which no corpus fixture pins because those
//     fixtures construct the enum and refuse at the constructor first;
//   - a payload behind Vec: both sides accept it, so the size rule cannot
//     reject a valid recursive type.

package harness

import (
	"strings"
	"testing"
)

// TestSemaEnumPayloadDeclarationAgrees pins the declaration model: unit, tuple,
// multi-field and struct variants in one enum, analyzed by both sides.
func TestSemaEnumPayloadDeclarationAgrees(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	src := `enum Message {
    Quit,
    Number(i32),
    Pair(i32, String),
    Rect { w: i32, h: i32 },
}

fn main() {
    println(0);
}
`
	want, got := runSemaUseTreeFixture(t, root, driver, "enum_payload_decl", src)
	if len(want) != 0 {
		t.Fatalf("stage-0 reports %d diagnostic(s) for a payload declaration, so this is not the accepting shape it is meant to be:\n  %s",
			len(want), strings.Join(want, "\n  "))
	}
	if len(got) != 0 {
		t.Fatalf("a payload declaration is modelled, but the analyzer reports %d diagnostic(s):\n  %s",
			len(got), strings.Join(got, "\n  "))
	}
}

// TestSemaEnumPayloadRecursiveSizeAgrees pins the enum half of the inline-size
// rule: a variant that stores its own enum by value is stage-0's E-TYPE-027,
// with the payload wording and the cycle path.
func TestSemaEnumPayloadRecursiveSizeAgrees(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	src := `enum Expr {
    Lit(i32),
    Neg(Expr),
}

fn main() {
    println(1);
}
`
	want, got := runSemaUseTreeFixture(t, root, driver, "enum_payload_recursive", src)
	if len(want) != 1 || !strings.Contains(want[0], "E-TYPE-027") {
		t.Fatalf("stage-0 was expected to report exactly one E-TYPE-027 for a self-storing enum, got:\n  %s",
			strings.Join(want, "\n  "))
	}
	if !strings.Contains(got[0], "recursive enum `Expr`") || !strings.Contains(got[0], "the payload of `Expr::Neg`") {
		t.Fatalf("the analyzer's line is not stage-0's enum-size message:\n  %s", got[0])
	}
}

// TestSemaEnumPayloadIndirectedIsAccepted is the guard the size rule needs: a
// payload behind Vec is one pointer wide, so the rule must not reject it.
func TestSemaEnumPayloadIndirectedIsAccepted(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	src := `enum Expr {
    Lit(i32),
    Sum(Vec[Expr]),
}

fn main() {
    println(1);
}
`
	want, got := runSemaUseTreeFixture(t, root, driver, "enum_payload_indirected", src)
	if len(want) != 0 {
		t.Fatalf("stage-0 reports %d diagnostic(s) for a Vec-indirected enum, so this is not the accepting shape it is meant to be:\n  %s",
			len(want), strings.Join(want, "\n  "))
	}
	if len(got) != 0 {
		t.Fatalf("a Vec payload is an indirection, but the analyzer reports %d diagnostic(s):\n  %s",
			len(got), strings.Join(got, "\n  "))
	}
}
