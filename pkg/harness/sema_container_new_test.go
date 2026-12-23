// The builtin containers' `new` is modelled: `Vec::new[String]()` is a call
// through a qualified name with a written type argument, and both the walk and
// the expression's type now know it.
//
// The claim under test: before this, `walk_call` refused every multi-segment
// callee that was not an enum variant or a module-bound import, and `call_ty`
// had no type for it - so `let path: Vec[String] = Vec::new[String]()` was
// never analyzable, which is the first refusal of compiler/ast_selftest.kova.

package harness

import (
	"strings"
	"testing"
)

// TestSemaContainerNewAgrees pins the accepting half: each container's
// constructor with its written type arguments analyzes clean on both sides.
func TestSemaContainerNewAgrees(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	src := `fn main() {
    let v: Vec[String] = Vec::new[String]();
    let s: Set[i32] = Set::new[i32]();
    let m: HashMap[i32, bool] = HashMap::new[i32, bool]();
    println(0);
}
`
	want, got := runSemaUseTreeFixture(t, root, driver, "container_new", src)
	if len(want) != 0 {
		t.Fatalf("stage-0 reports %d diagnostic(s) for container constructors, so this is not the accepting shape it is meant to be:\n  %s",
			len(want), strings.Join(want, "\n  "))
	}
	if len(got) != 0 {
		t.Fatalf("container constructors are modelled, but the analyzer reports %d diagnostic(s):\n  %s",
			len(got), strings.Join(got, "\n  "))
	}
}
