// The annotated `let` whose initialiser is a known call, pinned one shape at a
// time.
//
// `let x: T = v` resolves T and compares it with v's type by stage-0's
// assignment rule (E-TYPE-014). That only means something when v's type is
// known: a call the slice resolves - a function declared in this file, a std
// function, or a builtin whose result the generated table carries - has one,
// and a call it cannot resolve must refuse by name instead of guessing.
//
// Every case below is compared with stage-0's own body through
// runSemaScopeFixture (sema_scope_test.go), so the mismatch message and span
// are measured rather than written here twice. The refusal half exits 2 naming
// compiler/PARITY-SEMA.md with no block at all: an empty @DIAG body would read
// exactly like stage-0's acceptance.
package harness

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestSemaAnnotatedLetKnownCallAccepted is the agreeing shape: a call whose
// result type is the annotation.
func TestSemaAnnotatedLetKnownCallAccepted(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	src := `fn first() -> i32 {
    return 1
}

fn main() {
    let x: i32 = first()
    println(x)
}
`
	want, got := runSemaScopeFixture(t, root, driver, "annotated_let_call_ok.kova", src)
	if len(want) != 0 || len(got) != 0 {
		t.Fatalf("a call whose result type is the annotation must be accepted by both sides; stage-0: %v, analyzer: %v", want, got)
	}
}

// TestSemaAnnotatedLetDeclaredCallMismatch is the reporting half for a declared
// function: `wide()` returns i64 where the annotation says i32, which is
// stage-0's E-TYPE-014 at the whole binding.
func TestSemaAnnotatedLetDeclaredCallMismatch(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	src := `fn wide() -> i64 {
    return 9000000000
}

fn main() {
    let x: i32 = wide()
    println(x)
}
`
	want, got := runSemaScopeFixture(t, root, driver, "annotated_let_call_wide.kova", src)
	if len(got) != 1 || len(want) != 1 {
		t.Fatalf("expected exactly one diagnostic on both sides, got stage-0 %d and analyzer %d:\n  stage-0: %v\n  analyzer: %v",
			len(want), len(got), want, got)
	}
	if !strings.Contains(got[0], "E-TYPE-014") || !strings.Contains(got[0], "cannot assign i64 to i32") {
		t.Fatalf("the narrowing initialiser is not reported as E-TYPE-014:\n  %s", got[0])
	}
}

// TestSemaAnnotatedBuiltinCallMismatch is the same rule through a builtin: the
// generated result table says `len` is usize, the annotation says i32, and
// stage-0 prints the same "cannot assign usize to i32".
func TestSemaAnnotatedBuiltinCallMismatch(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	src := `fn main() {
    let x: i32 = len("abc")
    println(x)
}
`
	want, got := runSemaScopeFixture(t, root, driver, "annotated_let_call_len.kova", src)
	if len(got) != 1 || len(want) != 1 {
		t.Fatalf("expected exactly one diagnostic on both sides, got stage-0 %d and analyzer %d:\n  stage-0: %v\n  analyzer: %v",
			len(want), len(got), want, got)
	}
	if !strings.Contains(got[0], "E-TYPE-014") || !strings.Contains(got[0], "cannot assign usize to i32") {
		t.Fatalf("the builtin's result is not compared with the annotation as E-TYPE-014:\n  %s", got[0])
	}
}

// TestSemaAnnotatedLetUnknownInitialiserRefuses holds the refusal half: the
// constructor call's result type needs inference this slice does not model, so
// the driver must refuse cleanly rather than print an empty body.
func TestSemaAnnotatedLetUnknownInitialiserRefuses(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	src := `fn main() {
    let x: i32 = Some(1)
    println(x)
}
`
	dir := semaScopeTempDir(t)
	path := filepath.Join(dir, "annotated_let_call_some.kova")
	if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
		t.Fatalf("write the annotated-let fixture %s: %v", path, err)
	}
	drive := runSemaDriver(root, driver, path)
	if drive.err == nil {
		t.Fatalf("a constructor call's result type is inferred by stage-0 and not modelled here, so this must refuse, not accept:\n%s", drive.stdout)
	}
	if drive.stdout != "" {
		t.Fatalf("refused but still printed a block; a refusal must print nothing:\n%s", drive.stdout)
	}
	if !strings.Contains(drive.stderr, "PARITY-SEMA.md") ||
		!strings.Contains(drive.stderr, "an annotated binding whose initialiser type the slice cannot see") {
		t.Fatalf("the refusal does not name the annotated-binding arm and compiler/PARITY-SEMA.md:\n%s", drive.stderr)
	}
}
