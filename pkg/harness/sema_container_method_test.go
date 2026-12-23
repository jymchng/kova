// The builtin containers' methods are answered from the generated table.
//
// The claim under test: `method_result` knew only String methods, so
// `path.push(name)` - a method on a `Vec<String>` - refused as "a method call
// this slice does not model", which is where the self-sema ratchet stopped in
// compiler/ast_selftest.kova. cmd/semagen now transcribes stage-0's
// per-container dispatch into `sema_names`, and the receiver's rendered type
// supplies the element types the markers are rendered against.
//
// Three outcomes are pinned, each against stage-0:
//
//   - the methods whose result follows from the receiver agree (empty body);
//   - an unknown method is stage-0's E-CALL-116, byte for byte;
//   - a method stage-0 declares but whose result this slice cannot state
//     (a closure argument, two return shapes) refuses by name instead of
//     being answered.

package harness

import (
	"strings"
	"testing"

	"github.com/kova/kova-compiler/pkg/semadump"
)

// TestSemaContainerMethodsAgree pins the accepting half.
func TestSemaContainerMethodsAgree(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	src := `fn main() {
    let v: Vec[i32] = Vec::new[i32]();
    v.push(1);
    let n: usize = v.len();
    let x: i32 = v.get(0);
    let e: bool = v.is_empty();
    let f: Option[i32] = v.first();
    let m: HashMap[i32, bool] = HashMap::new[i32, bool]();
    m.insert(1, true);
    let b: bool = m.get(1);
    println(0);
}
`
	want, got := runSemaUseTreeFixture(t, root, driver, "container_methods", src)
	if len(want) != 0 {
		t.Fatalf("stage-0 reports %d diagnostic(s) for container methods, so this is not the accepting shape it is meant to be:\n  %s",
			len(want), strings.Join(want, "\n  "))
	}
	if len(got) != 0 {
		t.Fatalf("container methods are modelled, but the analyzer reports %d diagnostic(s):\n  %s",
			len(got), strings.Join(got, "\n  "))
	}
}

// TestSemaUnknownContainerMethodAgrees pins E-CALL-116: the method does not
// exist on the receiver, and both sides print the same line.
func TestSemaUnknownContainerMethodAgrees(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	src := `fn main() {
    let v: Vec[i32] = Vec::new[i32]();
    v.nope();
}
`
	path := writeSemaUseTreeFixture(t, "container_unknown_method.kova", src)
	reference, err := semadump.Block(path)
	if err != nil {
		t.Fatalf("stage-0 cannot analyze the unknown method: %v", err)
	}
	if !strings.Contains(reference, "E-CALL-116") {
		t.Fatalf("stage-0 was expected to report E-CALL-116, got:\n%s", reference)
	}

	drive := runSemaDriver(root, driver, path)
	if drive.err != nil {
		t.Fatalf("an unknown container method is a diagnostic, not a refusal: %v\nstderr:\n%s",
			drive.err, drive.stderr)
	}
	want, ok := semaDiagBody(reference, path)
	if !ok {
		t.Fatalf("stage-0's block is not @@FILE/@DIAG/@@END around a body:\n%s", reference)
	}
	got, ok := semaDiagBody(drive.stdout, path)
	if !ok {
		t.Fatalf("the driver exited 0 without a well-formed block:\n%s", drive.stdout)
	}
	if !semaLinesEqual(want, got) {
		failSemaDivergence(t, "unknown container method", want, got)
	}
}

// TestSemaAmbiguousContainerMethodRefuses pins the boundary: `contains` has
// two success shapes in stage-0's table (bool for a Vec, i64 for its index
// sibling), so the slice refuses rather than picking one.
func TestSemaAmbiguousContainerMethodRefuses(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	src := `fn main() {
    let v: Vec[i32] = Vec::new[i32]();
    v.contains(1);
}
`
	path := writeSemaUseTreeFixture(t, "container_ambiguous_method.kova", src)
	drive := runSemaDriver(root, driver, path)
	if drive.err == nil {
		t.Fatalf("an ambiguous container method must refuse, but the driver exited 0:\n%s",
			drive.stdout)
	}
	if strings.TrimSpace(drive.stdout) != "" {
		t.Fatalf("a refusal must print no block on stdout, got:\n%s", drive.stdout)
	}
	if !strings.Contains(drive.stderr,
		"a container method whose result type this slice cannot see") {
		t.Fatalf("the refusal should name the arm, got stderr:\n%s", drive.stderr)
	}
}
