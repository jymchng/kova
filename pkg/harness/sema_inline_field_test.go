// A struct field whose type is a declared type under an indirection is not an
// inline edge.
//
// The claim under test: the inline-size walk in compiler/sema.kova refused any
// field whose rendered type mentioned a declaration (`Vec[Item]`), even when
// the head is a heap container, a reference or a slice - one pointer wide, so
// the declaration is not stored inline. compiler/ast.kova's
// `Diagnostic.related: Vec[Span]` is the first field the self-sema run met.
//
// The three programs below are the three outcomes:
//
//   - a declaration behind Vec (and a String field): both sides accept it;
//   - a declaration behind Option, whose layout is inline, still refuses - the
//     honest answer, since the walk cannot follow Option and stage-0 accepts;
//   - a declaration stored directly: both sides report the same E-TYPE-027, so
//     the indirection test did not weaken the rule it guards.

package harness

import (
	"strings"
	"testing"
)

// TestSemaInlineFieldHeapContainerAccepted pins the accepting half.
func TestSemaInlineFieldHeapContainerAccepted(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	src := `struct Item {
    n: i32,
}

struct Holder {
    xs: Vec[Item],
    s: String,
}

fn main() {
    println(1);
}
`
	want, got := runSemaUseTreeFixture(t, root, driver, "inline_heap", src)
	if len(want) != 0 {
		t.Fatalf("stage-0 reports %d diagnostic(s) for a Vec field, so this is not the accepting shape it is meant to be:\n  %s",
			len(want), strings.Join(want, "\n  "))
	}
	if len(got) != 0 {
		t.Fatalf("a Vec field is an indirection, but the analyzer reports %d diagnostic(s):\n  %s",
			len(got), strings.Join(got, "\n  "))
	}
}

// TestSemaInlineFieldOptionRefused pins the other half: Option's layout is
// inline, so the field still refuses by name rather than being waved through.
func TestSemaInlineFieldOptionRefused(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	src := `struct Item {
    n: i32,
}

struct Holder {
    x: Option[Item],
}

fn main() {
    println(1);
}
`
	path := writeSemaUseTreeFixture(t, "inline_option.kova", src)
	drive := runSemaDriver(root, driver, path)
	if drive.err == nil {
		t.Fatalf("an Option field stores its type inline and the walk cannot follow it, so it must refuse, but the driver exited 0:\n%s", drive.stdout)
	}
	if strings.TrimSpace(drive.stdout) != "" {
		t.Fatalf("a refusal must print no block on stdout, got:\n%s", drive.stdout)
	}
	if !strings.Contains(drive.stderr, "a `struct` field whose type stores a declared type inline") {
		t.Fatalf("the refusal should name the arm, got stderr:\n%s", drive.stderr)
	}
}

// TestSemaInlineFieldDirectCycleStillReported is the control: the indirection
// test must not hide a real inline cycle.
func TestSemaInlineFieldDirectCycleStillReported(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	src := `struct Node {
    next: Node,
}

fn main() {
    println(1);
}
`
	want, got := runSemaUseTreeFixture(t, root, driver, "inline_cycle", src)
	if len(want) != 1 || !strings.Contains(want[0], "E-TYPE-027") {
		t.Fatalf("stage-0 was expected to report exactly one E-TYPE-027 for a self-storing struct, got:\n  %s",
			strings.Join(want, "\n  "))
	}
	if !strings.Contains(got[0], "recursive struct `Node`") || !strings.Contains(got[0], "field `Node.next`") {
		t.Fatalf("the analyzer's line is not stage-0's struct-size message:\n  %s", got[0])
	}
}
