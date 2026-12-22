// An interpolated f-string is text plus expressions, and each interpolation is
// checked in the scope the string is written in.
//
// The claim under test: `ast::Expr::InterpString` used to be one refusal arm in
// compiler/sema.kova ("an interpolated f-string", 26 corpus fixtures at
// `56f13d6`: 24 that stage-0 accepts and 2 that it rejects). stage-0's
// `checkInterp` (pkg/sema/checker_calls.go) checks every interpolation's
// expression with the ordinary expression checker and types the whole string as
// `String`; the text parts are literals.
//
// The analyzer now does the same, and refuses by name what it cannot decide:
// a format spec (`{x:04d}`) is validated against the expression's type by
// `checkInterpFormat`, which this slice does not model, so it stays a refusal
// instead of being ignored. Both directions are pinned here: the agreeing
// programs are compared byte for byte with stage-0, and a format spec has to
// refuse with no block on stdout.
package harness

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kova/kova-compiler/pkg/semadump"
)

// TestSemaInterpAgrees pins the modelled half: a plain interpolation, an
// expression inside one, and an undefined name that the interpolation reports
// exactly where stage-0 does.
func TestSemaInterpAgrees(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	cases := []struct {
		name  string
		why   string
		src   string
		codes []string
	}{
		{
			name: "plain_interpolation",
			why:  "text plus one interpolated local is accepted by both sides",
			src: `fn main() {
    let x = 1;
    println(f"x = {x}");
}
`,
		},
		{
			name: "expression_interpolation",
			why:  "an interpolation holds an ordinary expression, here a binary one",
			src: `fn main() {
    let x = 2;
    println(f"double = {x * 2}");
}
`,
		},
		{
			name: "undefined_name_in_interpolation",
			why:  "the interpolation is checked in the enclosing scope, so an undefined name is E-TYPE-035 at the name",
			src: `fn main() {
    println(f"missing = {nope}");
}
`,
			codes: []string{"E-TYPE-035"},
		},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			want, _ := runSemaUseTreeFixture(t, root, driver, tc.name, tc.src)
			body := strings.Join(want, "\n")
			for _, code := range tc.codes {
				if !strings.Contains(body, code) {
					t.Errorf("stage-0's body has no %s, so this case is not the evidence that %s:\n  %s",
						code, tc.why, body)
				}
			}
			if len(tc.codes) == 0 && len(want) != 0 {
				t.Errorf("stage-0 reports %d diagnostic(s) where this case is meant to be accepted:\n  %s",
					len(want), body)
			}
		})
	}
}

// TestSemaInterpFormatSpecRefused pins the refusing half: a format spec is a
// rule this slice does not model, so the driver exits 2 naming it, prints no
// block, and never answers with stage-0's diagnostics or with silence.
func TestSemaInterpFormatSpecRefused(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	cases := []struct {
		name      string
		src       string
		stageZero string
	}{
		{
			name: "valid_spec",
			src: `fn main() {
    let x = 1;
    println(f"{x:04d}");
}
`,
			// stage-0 accepts a valid spec: an empty body.
			stageZero: "",
		},
		{
			name: "invalid_spec",
			src: `fn main() {
    let x = 1;
    println(f"{x:f}");
}
`,
			// stage-0 rejects the spec itself; either way the analyzer refuses.
			stageZero: "E-FMT-SPEC",
		},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "interp_spec_"+tc.name+".kova")
			if err := os.WriteFile(path, []byte(tc.src), 0o644); err != nil {
				t.Fatalf("write %s: %v", path, err)
			}

			reference, err := semadump.Block(path)
			if err != nil {
				t.Fatalf("stage-0 cannot analyze the fixture: %v", err)
			}
			if tc.stageZero == "" && !strings.Contains(reference, "@DIAG\n@@END") {
				t.Fatalf("stage-0 was expected to accept this spec, but its block is not an empty @DIAG body:\n%s", reference)
			}
			if tc.stageZero != "" && !strings.Contains(reference, tc.stageZero) {
				t.Fatalf("stage-0 was expected to report %s, but its block does not:\n%s", tc.stageZero, reference)
			}

			drive := runSemaDriver(root, driver, path)
			var exitErr *exec.ExitError
			if !errors.As(drive.err, &exitErr) || exitErr.ExitCode() != 2 {
				t.Fatalf("a format spec is outside this slice and must refuse with exit 2, got %v (stdout: %s)", drive.err, drive.stdout)
			}
			if strings.TrimSpace(drive.stdout) != "" {
				t.Fatalf("a refusal must print no block on stdout, got:\n%s", drive.stdout)
			}
			for _, want := range []string{"compiler/PARITY-SEMA.md", "an f-string format spec"} {
				if !strings.Contains(drive.stderr, want) {
					t.Fatalf("the refusal should name %q, got stderr:\n%s", want, drive.stderr)
				}
			}
		})
	}
}
