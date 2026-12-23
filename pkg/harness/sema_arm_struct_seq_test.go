// Struct and sequence patterns in a `match` arm, the alternatives or-patterns
// are made of.
//
// The claim under test: after or-pattern unification, `test_match_or_patterns`
// still refused because an alternative was a struct pattern, and the sequence
// arm patterns refused too. `bind_match_pattern` now binds both:
//
//   - a struct pattern binds each named field against its declared type (an
//     unknown field, a short pattern without `..` and a long one with `..` are
//     stage-0's E-UNPACK-FIELD / E-CALL-102 / E-CALL-103);
//   - a sequence pattern binds each element against the element type and a
//     `..name` rest as a `&[T]` view, with a fixed array's static arity checked.
//
// Two kinds of assertion here, because the corpus fixtures are still one rule
// short of agreeing: one program is compared byte for byte with stage-0, and
// for the fixtures this landing unblocked, the refusal is required to be *past*
// the pattern binder (anything but `this pattern`). That second assertion is
// the regression pin: if the binder stopped accepting these arms, the refusal
// would be `this pattern` again.
package harness

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestSemaArmSequenceRestAgrees pins the accepted shape: a slice pattern with a
// rest in an arm binds the head and the tail.
func TestSemaArmSequenceRestAgrees(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	src := `fn first(xs: &[i32]) -> i32 {
    let r = match xs {
        [h, ..] => h,
        _ => -1,
    }
    return r
}
`
	runSemaUseTreeFixture(t, root, driver, "arm_sequence_rest", src)
}

// TestSemaArmPatternsArePastTheBinder pins the two fixtures this landing moved
// out of the `this pattern` arm, without pinning the arm they moved to: the
// assertion is only that the binder accepted every pattern of the file.
func TestSemaArmPatternsArePastTheBinder(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	for _, rel := range []string{
		"tests/integration/test_match_or_patterns.kova",
		"tests/integration/test_match_sequence_patterns.kova",
	} {
		rel := rel
		t.Run(filepath.Base(rel), func(t *testing.T) {
			src := filepath.Join(root, rel)
			if _, err := os.Stat(src); err != nil {
				t.Fatalf("fixture is missing: %v", err)
			}
			cmd := exec.Command(driver)
			cmd.Stdin = strings.NewReader("MODE sema\n" + src + "\n")
			cmd.Env = cleanEnv("KOVA_STD=" + filepath.Join(root, "std"))
			var stdout, stderr strings.Builder
			cmd.Stdout = &stdout
			cmd.Stderr = &stderr
			err := cmd.Run()

			var exitErr *exec.ExitError
			if !errors.As(err, &exitErr) || exitErr.ExitCode() != 2 {
				t.Fatalf("%s: expected a clean refusal (exit 2), got %v\nstdout:\n%s", rel, err, stdout.String())
			}
			if strings.TrimSpace(stdout.String()) != "" {
				t.Fatalf("%s: a refusal must print no block, got:\n%s", rel, stdout.String())
			}
			if !strings.Contains(stderr.String(), "compiler/PARITY-SEMA.md") {
				t.Fatalf("%s: the refusal should name compiler/PARITY-SEMA.md, said:\n%s", rel, stderr.String())
			}
			if strings.Contains(stderr.String(), "this pattern") {
				t.Fatalf("%s: the arm binder refused a pattern again - this landing's struct and sequence arm patterns regressed:\n%s", rel, stderr.String())
			}
		})
	}
}
