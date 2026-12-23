// Sema parity, an attributed `enum` declaration.
//
// The enum declaration used to refuse every attribute in one arm. It now uses
// the struct declaration's rule: `@annotation` marks an annotation schema and
// generates nothing, so it is accepted; `@derive` (which generates impls that
// are checked as code) and every other attribute refuse by name.
//
// stage-0 accepts `@annotation` on an enum with no diagnostic, so that case is
// compared byte for byte. It is also silent about `@derive` on an enum, which is
// exactly why the analyzer refuses it rather than accepting: a derive generates
// code this slice does not check, and silence is not evidence that it checked
// nothing.
package harness

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestSemaAttributedEnumAcceptsAnnotation pins the one attribute that is
// modelled.
func TestSemaAttributedEnumAcceptsAnnotation(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	src := `@annotation
enum E {
    A,
    B,
}
`
	want, got := runSemaScopeFixture(t, root, driver, "attributed_enum_annotation.kova", src)
	if len(want) != 0 {
		t.Fatalf("stage-0 reports %d diagnostic(s) for this program, so it is not the accepting shape it is meant to be:\n  %s",
			len(want), strings.Join(want, "\n  "))
	}
	if len(got) != 0 {
		t.Fatalf("the analyzer reports %d diagnostic(s) where stage-0 accepts the program:\n  %s",
			len(got), strings.Join(got, "\n  "))
	}
}

// TestSemaAttributedEnumRefusesOthers pins the two named refusals. `@derive`
// is the one stage-0 is silent about, so it is the one that must not be
// accepted silently.
func TestSemaAttributedEnumRefusesOthers(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	cases := []struct {
		name string
		src  string
		msg  string
	}{
		{"attributed_enum_derive.kova",
			"@derive\nenum E {\n    A,\n}\n",
			"a `@derive` attribute"},
		{"attributed_enum_other.kova",
			"@nonsense\nenum E {\n    A,\n}\n",
			"an enum attribute other than `@annotation`"},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			dir := semaScopeTempDir(t)
			path := filepath.Join(dir, tc.name)
			if err := os.WriteFile(path, []byte(tc.src), 0o644); err != nil {
				t.Fatalf("write the attributed-enum fixture %s: %v", path, err)
			}

			drive := runSemaDriver(root, driver, path)
			if drive.err == nil {
				t.Fatalf("the analyzer accepted an attribute it does not model; @DIAG:\n%s", drive.stdout)
			}
			var exitErr *exec.ExitError
			if !errors.As(drive.err, &exitErr) || exitErr.ExitCode() != 2 {
				t.Fatalf("the analyzer did not refuse with exit 2: %v\nstderr:\n%s", drive.err, drive.stderr)
			}
			if strings.TrimSpace(drive.stdout) != "" {
				t.Fatalf("the refusal printed a block; a refusal must print nothing:\n%s", drive.stdout)
			}
			if !strings.Contains(drive.stderr, tc.msg) {
				t.Fatalf("the refusal does not name %q:\n%s", tc.msg, drive.stderr)
			}
			if !strings.Contains(drive.stderr, "PARITY-SEMA.md") {
				t.Fatalf("the refusal does not name compiler/PARITY-SEMA.md:\n%s", drive.stderr)
			}
		})
	}
}
