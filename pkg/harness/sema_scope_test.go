// A scope must keep every name it is told about, however many there are.
//
// The claim under test: pkg/harness's sibling sema_parity_test.go measures the
// analyzer over the fixture corpus, but the corpus only exercises scopes with a
// handful of bindings, so "the scope list works" was never a property any test
// asserted - it was inferred from the fixtures that happen to pass. That gap is
// why goal #127 was filed with a concrete accusation: a scope holding three or
// more bindings loses names, so `fn main() { let v1 = 1; let v2 = 2;
// let v3 = 3; println(v1) }` is supposed to report `E-TYPE-035: undefined name
// v1`, with five bindings losing v1, v2 and v4, and the suspicion pointing at
// either `Scope`'s element-by-element copy (`bind`, which rebuilds both parallel
// vectors with `out.push(sc.names.get(i))`) or at Kova's own `Vec::push`
// reallocation.
//
// Measured at 031d2dd, with both sides built from the tree (`go build -o kova
// ./cmd/kova`, then `kova build compiler/main.kova -o kfront`) and stage-0's
// reference produced by `cmd/semadump`:
//
//   - three int-literal bindings, five int-literal bindings, and a mixed
//     int/`&str`/bool set of three: the analyzer prints an EMPTY `@DIAG` body,
//     exactly as stage-0 does. No `E-TYPE-035` is invented.
//   - the same three shapes inside an `if` block and after a `while` loop also
//     print empty bodies on both sides, so a nested block does not drop the
//     enclosing names either.
//   - the control that makes those empty bodies mean something: the five-binding
//     program with one genuinely undefined name (`println(missing);`) reports
//     exactly one diagnostic, `d error E-TYPE-035 9:13-9:20@138-145 "undefined
//     name missing"`, byte-identical to stage-0. The walker is therefore live on
//     these programs - the empty bodies are names being *found*, not statements
//     being skipped.
//
// So the premise does not reproduce at this commit, and the "either `bind`'s
// copy or `Vec::push`'s growth" question was measured directly rather than
// argued: a standalone Kova program that performs the same copy (`out.push(
// names.get(i))` over three elements, then two more pushes that cross the buffer's
// growth point) and then looks each name up with the same length-checked compare
// `name_index` uses prints `3 / 5 / 0 / 2 / 4 / -1` - both lengths right, `v1`
// -> 0, `v3` -> 2, `v5` -> 4 through the copied buffer, and an absent name -> -1.
// Neither layer loses an element, so there is nothing to fix; what was missing
// was a test, which is what this file is.
//
// The tests below pin both halves, because either alone is passable by a broken
// analyzer: the accepting half (1, 2, 3, 5 and 8 bindings, and names read from
// inside a nested block) would also pass if the analyzer never resolved anything,
// and the reporting half (one missing name among five) would also pass if the
// analyzer reported everything.
//
// They are not vacuous, measured the same way: in a scratch worktree at 031d2dd,
// deleting the one line in `bind` that appends the new name (`out.push(s)`,
// leaving `ot.push(ty)` in place) and rebuilding the driver makes the 8-binding
// program report `E-TYPE-035: undefined name v1` through `v8`, and turns the
// third fixture's single report into three (v1, v5 and `missing`). So both tests
// fail on exactly the symptom goal #127 describes. Two further measurements
// belong beside that one, because they place the filed pattern rather than
// leaving it unexplained: a `bind` that drops one *copied* element (skip index 1
// of the copy loop) loses names in the middle of the scope - three bindings
// report `undefined name v2`, five report `v2`, `v3`, `v4` - and the filed
// "3 bindings loses v1, 5 bindings loses v1, v2 and v4" pattern is what the
// driver prints at `d5ca9d3`, the one commit where the analyzer is reachable
// before `97285a3` fixed the element read's missing retain. So the claim was
// measured on a real tree; the layer it blamed - `bind`'s copy or `Vec::push`'s
// growth - is not the layer that was at fault, and the tests below are the pin
// that the fix keeps holding. compiler/PARITY-SEMA.md records that measurement
// under "The scope-list defect goal #127 filed: true at `d5ca9d3`, fixed at
// `97285a3`".

package harness

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kova/kova-compiler/pkg/semadump"
)

// TestSemaScopeKeepsEveryBinding fails when a scope of n bindings loses a name:
// each program binds n names and then reads every one, so a scope that drops or
// aliases a slot reports `undefined name vK` where stage-0 reports nothing.
func TestSemaScopeKeepsEveryBinding(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	for _, n := range []int{1, 2, 3, 5, 8} {
		n := n
		t.Run(fmt.Sprintf("%d_bindings", n), func(t *testing.T) {
			var src strings.Builder
			src.WriteString("fn main() {\n")
			for i := 1; i <= n; i++ {
				fmt.Fprintf(&src, "    let v%d = %d;\n", i, i)
			}
			for i := 1; i <= n; i++ {
				fmt.Fprintf(&src, "    println(v%d);\n", i)
			}
			src.WriteString("}\n")

			want, got := runSemaScopeFixture(t, root, driver, fmt.Sprintf("scope_%d_bindings.kova", n), src.String())
			if len(want) != 0 {
				t.Fatalf("stage-0 reports %d diagnostic(s) for a scope of %d bindings, so this fixture is not the accepting shape it is meant to be:\n  %s",
					len(want), n, strings.Join(want, "\n  "))
			}
			if len(got) != 0 {
				t.Fatalf("a scope of %d bindings lost a name: the analyzer reports %d diagnostic(s) where stage-0 accepts the program\n  %s\n\nEvery name is bound two lines before it is read, so a diagnostic here is the scope list dropping or aliasing an element.",
					n, len(got), strings.Join(got, "\n  "))
			}
		})
	}
}

// TestSemaScopeSurvivesNestedBlocks covers the other way a scope can lose names:
// a block binds its own names into a copy, and the enclosing scope must be
// unchanged when the block ends. The program reads three enclosing names inside
// an `if`, again inside a `while` body that also binds a loop counter, and once
// more after the loop.
func TestSemaScopeSurvivesNestedBlocks(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	src := `fn main() {
    let outer_a = 1;
    let outer_b = 2;
    let outer_c = 3;
    if true {
        println(outer_a);
        println(outer_b);
        println(outer_c);
    }
    let mut i = 0;
    while i < 2 {
        println(outer_c);
        i = i + 1;
    }
    println(outer_b);
}
`
	want, got := runSemaScopeFixture(t, root, driver, "scope_nested_blocks.kova", src)
	if len(want) != 0 {
		t.Fatalf("stage-0 reports %d diagnostic(s) for enclosing names read inside a nested block, so this fixture is not the accepting shape it is meant to be:\n  %s",
			len(want), strings.Join(want, "\n  "))
	}
	if len(got) != 0 {
		t.Fatalf("a nested block lost an enclosing name: the analyzer reports %d diagnostic(s) where stage-0 accepts the program\n  %s",
			len(got), strings.Join(got, "\n  "))
	}
}

// TestSemaScopeReportsOnlyTheMissingName is the control the two tests above need
// to mean anything: with five names bound and used, the one genuinely undefined
// name must be reported - with stage-0's code, span and message - and none of the
// five bound names may be. An analyzer that accepted everything, or that reported
// the wrong name, fails here rather than passing the accepting tests vacuously.
func TestSemaScopeReportsOnlyTheMissingName(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	src := `fn main() {
    let v1 = 1;
    let v2 = 2;
    let v3 = 3;
    let v4 = 4;
    let v5 = 5;
    println(v1);
    println(v5);
    println(missing);
}
`
	want, got := runSemaScopeFixture(t, root, driver, "scope_one_missing_name.kova", src)
	if len(got) != 1 {
		t.Fatalf("expected exactly one diagnostic (the undefined name `missing`) among five bound names, got %d:\n  %s",
			len(got), strings.Join(got, "\n  "))
	}
	if len(want) != 1 {
		t.Fatalf("stage-0 reports %d diagnostic(s) for this fixture, so it is not the one-missing-name shape it is meant to be:\n  %s",
			len(want), strings.Join(want, "\n  "))
	}
	if !strings.Contains(got[0], "E-TYPE-035") {
		t.Fatalf("the diagnostic for a missing name is not E-TYPE-035:\n  %s", got[0])
	}
	if !strings.Contains(got[0], "undefined name missing") {
		t.Fatalf("the diagnostic does not name the missing name:\n  %s", got[0])
	}
	for i := 1; i <= 5; i++ {
		if strings.Contains(got[0], fmt.Sprintf("undefined name v%d", i)) {
			t.Fatalf("bound name v%d is reported as undefined, so the scope lost it:\n  %s", i, got[0])
		}
	}
}

// runSemaScopeFixture writes src to a scratch file, analyzes it with stage-0 and
// with the driver, and returns both `@DIAG` bodies once both sides have produced
// a well-formed block.
//
// The comparison is stage-0's, never this file's expectation of it: a fixture
// whose reference body is non-empty is a fixture that no longer tests what its
// name says, and the caller says so instead of comparing the analyzer with
// itself.
func runSemaScopeFixture(t *testing.T, root, driver, name, src string) (want, got []string) {
	t.Helper()

	dir := semaScopeTempDir(t)
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
		t.Fatalf("write the scope fixture %s: %v\nTMPDIR=%q; the suite needs a writable scratch base and KOVA_TEST_TMPDIR redirects it",
			path, err, os.Getenv("TMPDIR"))
	}

	reference, err := semadump.Block(path)
	if err != nil {
		t.Fatalf("stage-0 cannot analyze %s: %v\n%s", name, err, src)
	}
	wantBody, ok := semaDiagBody(reference, path)
	if !ok {
		t.Fatalf("stage-0's block for %s is not @@FILE/@DIAG/@@END around a body:\n%s", name, reference)
	}

	drive := runSemaDriver(root, driver, path)
	if drive.err != nil {
		t.Fatalf("%s: the analyzer did not finish: %v\nstderr:\n%s\nsource:\n%s", name, drive.err, drive.stderr, src)
	}
	gotBody, ok := semaDiagBody(drive.stdout, path)
	if !ok {
		t.Fatalf("%s: the driver exited 0 without a well-formed @@FILE/@DIAG/@@END block:\n%s", name, drive.stdout)
	}
	if !semaLinesEqual(wantBody, gotBody) {
		failSemaDivergence(t, name, wantBody, gotBody)
	}
	return wantBody, gotBody
}

// semaScopeTempDir is t.TempDir with one concession: when the suite redirects
// its scratch base (KOVA_TEST_TMPDIR, the same variable tests/run_integration.sh
// honours), the fixtures go there. This host's /tmp is a full tmpfs, and a write
// failure there must not read as a scope defect - the caller reports it as the
// environment fault it is.
func semaScopeTempDir(t *testing.T) string {
	t.Helper()
	base := os.Getenv("KOVA_TEST_TMPDIR")
	if base == "" {
		return t.TempDir()
	}
	if err := os.MkdirAll(base, 0o777); err != nil {
		t.Fatalf("create KOVA_TEST_TMPDIR=%q: %v", base, err)
	}
	dir, err := os.MkdirTemp(base, "sema-scope-")
	if err != nil {
		t.Fatalf("create a scratch directory under KOVA_TEST_TMPDIR=%q: %v", base, err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return dir
}
