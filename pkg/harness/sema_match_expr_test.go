// Sema parity, `match` expression half.
//
// A match is the one statement/expression form where stage-0's parser keeps
// going after reporting: `checkMatchArms` (pkg/sema/checker_match_arms.go)
// unifies the arms' result types, `checkMatchExhaustive`
// (checker_exhaustive.go) decides missing variants and unreachable arms, and a
// guard that is not a bool is E-MATCH-004. compiler/sema.kova carries the slice
// of that it can decide: it walks the subject, gives each arm its own pattern
// scope, walks the guard and the body, and reproduces E-MATCH-004. Everything
// it cannot decide - enum/Option/Result subjects, payload patterns, arms whose
// result types do not join - is refused by name, because an empty @DIAG body is
// exactly how stage-0 spells "no problem found".
//
// The three tests below pin the three outcomes, because any one alone is
// passable by a broken analyzer: the accepting programs would pass if the
// analyzer never checked anything, the guard fixtures would pass if it reported
// every guard, and the refusal would pass if it accepted the mismatch silently.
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

// TestSemaMatchExpressionAccepted pins a match expression the slice decides
// completely: a non-enumerable subject, a guard whose type is bool, a wildcard
// arm and arms of one type. Both sides must print an empty @DIAG body.
func TestSemaMatchExpressionAccepted(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	src := `fn pick(n: i32) -> i32 {
    return match n {
        0 if n > 0 => 1,
        0 => 2,
        _ => 3,
    }
}

fn main() {
    println(pick(0))
    println(pick(5))
}
`
	want, got := runSemaScopeFixture(t, root, driver, "match_expr_slice.kova", src)
	if len(want) != 0 {
		t.Fatalf("stage-0 reports %d diagnostic(s) for this match, so it is not the accepting shape it is meant to be:\n  %s",
			len(want), strings.Join(want, "\n  "))
	}
	if len(got) != 0 {
		t.Fatalf("the analyzer reports %d diagnostic(s) where stage-0 accepts the match:\n  %s",
			len(got), strings.Join(got, "\n  "))
	}
}

// TestSemaMatchExpressionGuardIsBool is the reporting half: a guard that is not
// a bool is E-MATCH-004 at the guard's own span, with stage-0's message. The
// expected line is spelled out rather than derived from stage-0, so a rule that
// moved the span or reworded the message would be caught even if both sides
// moved together.
func TestSemaMatchExpressionGuardIsBool(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	cases := []struct {
		fixture string
		line    string
	}{
		{"tests/integration/test_match_guard_not_bool.kova",
			`d error E-MATCH-004 11:14-11:16@458-460 "match guard must be bool, got i32"`},
		{"tests/integration/test_match_guard_not_bool_string.kova",
			`d error E-MATCH-004 12:14-12:19@546-551 "match guard must be bool, got &str"`},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(filepath.Base(filepath.Dir(tc.fixture)), func(t *testing.T) {
			abs := filepath.Join(root, filepath.FromSlash(tc.fixture))

			reference, err := semadump.Block(abs)
			if err != nil {
				t.Fatalf("stage-0 cannot analyze %s: %v", tc.fixture, err)
			}
			want, ok := semaDiagBody(reference, abs)
			if !ok {
				t.Fatalf("stage-0's block for %s is not @@FILE/@DIAG/@@END around a body:\n%s", tc.fixture, reference)
			}

			drive := runSemaDriver(root, driver, abs)
			if drive.err != nil {
				t.Fatalf("%s: the analyzer did not finish: %v\nstderr:\n%s", tc.fixture, drive.err, drive.stderr)
			}
			got, ok := semaDiagBody(drive.stdout, abs)
			if !ok {
				t.Fatalf("%s: the driver exited 0 without a well-formed @@FILE/@DIAG/@@END block:\n%s", tc.fixture, drive.stdout)
			}
			if !semaLinesEqual(want, got) {
				failSemaDivergence(t, tc.fixture, want, got)
			}
			if len(got) != 1 || got[0] != tc.line {
				t.Fatalf("%s: the guard diagnostic is not the one pinned here\n  want: %s\n  got:  %s",
					tc.fixture, tc.line, strings.Join(got, "\n        "))
			}
		})
	}
}

// TestSemaMatchExpressionRefusesUndecidedArmTypes is the boundary: stage-0
// reports E-MATCH-001 for arms that yield different types, and the slice does
// not model the join that decides it, so the driver refuses instead of printing
// an empty body. The stage-0 body is asserted non-empty first, so this fixture
// cannot turn into an ordinary accept without the test saying so.
func TestSemaMatchExpressionRefusesUndecidedArmTypes(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	src := `fn pick(n: i32) -> i32 {
    return match n {
        0 => 1,
        _ => "no",
    }
}
`
	dir := semaScopeTempDir(t)
	path := filepath.Join(dir, "match_expr_undecided_arms.kova")
	if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
		t.Fatalf("write the match fixture %s: %v", path, err)
	}

	reference, err := semadump.Block(path)
	if err != nil {
		t.Fatalf("stage-0 cannot analyze the undecided-arms fixture: %v\n%s", err, src)
	}
	want, ok := semaDiagBody(reference, path)
	if !ok {
		t.Fatalf("stage-0's block for the undecided-arms fixture is not @@FILE/@DIAG/@@END around a body:\n%s", reference)
	}
	if len(want) == 0 || !strings.Contains(strings.Join(want, "\n"), "E-MATCH-001") {
		t.Fatalf("stage-0 reports no E-MATCH-001 for arms of different types, so the fixture no longer tests the boundary:\n  %s",
			strings.Join(want, "\n  "))
	}

	drive := runSemaDriver(root, driver, path)
	if drive.err == nil {
		t.Fatalf("the analyzer accepted arms stage-0 rejects with E-MATCH-001; @DIAG:\n%s", drive.stdout)
	}
	var exitErr *exec.ExitError
	if !errors.As(drive.err, &exitErr) || exitErr.ExitCode() != 2 {
		t.Fatalf("the analyzer did not refuse with exit 2: %v\nstderr:\n%s", drive.err, drive.stderr)
	}
	if strings.TrimSpace(drive.stdout) != "" {
		t.Fatalf("the refusal printed a block; a refusal must print nothing:\n%s", drive.stdout)
	}
	if !strings.Contains(drive.stderr, "PARITY-SEMA.md") {
		t.Fatalf("the refusal does not name compiler/PARITY-SEMA.md:\n%s", drive.stderr)
	}
}
