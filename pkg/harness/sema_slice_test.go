// Sema parity, slice-expression half.
//
// compiler/sema.kova types `recv[lo..hi]` for the slice it can decide: the
// receiver must be a sequence whose rendered type it can name, every bound must
// be an integer, no step (or the literal step 1) is allowed, constant bounds are
// judged against a known length, and a string cut that splits a UTF-8 code
// point is reported exactly as stage-0 reports it. A receiver that is not a
// sequence refuses by name instead of being accepted.
//
// The accepting test hides the trickiest part - the runtime-bound string slice
// is only valid when the cut is not known at check time - and the reporting test
// pins the one byte of a two-byte character that stage-0 rejects.
package harness

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestSemaSliceExpressionAccepts pins a slice of an array with literal bounds
// and a slice of a string with a variable bound; both must agree with stage-0.
func TestSemaSliceExpressionAccepts(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	src := `fn take(xs: &[i32]) {
    let s = xs[1..3]
    println(len(s))
}

fn main() {
    let text = "héllo"
    let cut = 2
    let wrong = text[0..cut]
    println(wrong)
}
`
	want, got := runSemaScopeFixture(t, root, driver, "slice_accepts.kova", src)
	if len(want) != 0 {
		t.Fatalf("stage-0 reports %d diagnostic(s) for this program, so it is not the accepting shape it is meant to be:\n  %s",
			len(want), strings.Join(want, "\n  "))
	}
	if len(got) != 0 {
		t.Fatalf("the analyzer reports %d diagnostic(s) where stage-0 accepts the program:\n  %s",
			len(got), strings.Join(got, "\n  "))
	}
}

// TestSemaSliceUTF8BoundaryReports pins the one E-SLICE-UTF8 line: "héllo"'s
// second byte is a continuation byte, so a cut at offset 2 is rejected at the
// slice's own span.
func TestSemaSliceUTF8BoundaryReports(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	src := `fn main() -> i32 {
    let wrong = "héllo"[0..2]
    println(wrong)
    return 0
}
`
	want, got := runSemaScopeFixture(t, root, driver, "slice_utf8_boundary.kova", src)
	const line = `d error E-SLICE-UTF8 2:25-2:26@43-44 "string slice cuts through a UTF-8 code point: byte 2 (the slice end) is a continuation byte"`
	if len(got) != 1 || got[0] != line {
		t.Fatalf("the slice diagnostic is not the one pinned here\n  want: %s\n  got:  %s",
			line, strings.Join(got, "\n        "))
	}
	if len(want) != len(got) {
		t.Fatalf("stage-0 reports %d line(s) and the analyzer %d", len(want), len(got))
	}
}

// TestSemaSliceOfNonSequenceRefuses pins the boundary: slicing a scalar is not
// accepted silently.
func TestSemaSliceOfNonSequenceRefuses(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	src := `fn main() {
    let n = 5
    let s = n[0..1]
}
`
	dir := semaScopeTempDir(t)
	path := filepath.Join(dir, "slice_non_sequence.kova")
	if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
		t.Fatalf("write the slice fixture %s: %v", path, err)
	}

	drive := runSemaDriver(root, driver, path)
	if drive.err == nil {
		t.Fatalf("the analyzer accepted a slice of an integer; @DIAG:\n%s", drive.stdout)
	}
	var exitErr *exec.ExitError
	if !errors.As(drive.err, &exitErr) || exitErr.ExitCode() != 2 {
		t.Fatalf("the analyzer did not refuse with exit 2: %v\nstderr:\n%s", drive.err, drive.stderr)
	}
	if strings.TrimSpace(drive.stdout) != "" {
		t.Fatalf("the refusal printed a block; a refusal must print nothing:\n%s", drive.stdout)
	}
	if !strings.Contains(drive.stderr, "a slice of a type this slice cannot see") {
		t.Fatalf("the refusal does not name the construct:\n%s", drive.stderr)
	}
	if !strings.Contains(drive.stderr, "PARITY-SEMA.md") {
		t.Fatalf("the refusal does not name compiler/PARITY-SEMA.md:\n%s", drive.stderr)
	}
}
