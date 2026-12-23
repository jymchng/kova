// `if let` sugar: the match it stands for, walked by the match rules.
//
// The claim under test: the desugared arms were refused as
// `a `match` arm from `if let`/`while let` sugar`, so no `if let` was analyzed.
// The parser already desugars `if let PAT = e { A } else { B }` into
// `match e { PAT => A, _ => B }` (the else arm carries ArmLetElse), so the
// analyzer walks the arms like any other match and adds the one rule that is
// about the sugar: an irrefutable pattern makes the `else` dead, which stage-0
// reports as W-LET-EXHAUST whatever the scrutinee's type is.
//
// `while let` stays a refusal by name: its desugared body needs `break`, which
// this slice's match walk does not model.
package harness

import (
	"errors"
	"os/exec"
	"strings"
	"testing"
)

// TestSemaIfLetAgrees pins a refutable and an irrefutable `if let`, and the
// `while let` refusal.
func TestSemaIfLetAgrees(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	cases := []struct {
		name  string
		src   string
		codes []string
	}{
		{
			name: "refutable_pattern",
			src: `fn main() {
    let x = 5
    if let 0 = x {
        println(1)
    } else {
        println(0)
    }
}
`,
		},
		{
			name: "irrefutable_pattern_makes_the_else_dead",
			src: `fn main() {
    let x = 5
    if let y = x {
        println(y)
    } else {
        println(0)
    }
}
`,
			codes: []string{"W-LET-EXHAUST"},
		},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			want, _ := runSemaUseTreeFixture(t, root, driver, tc.name, tc.src)
			body := strings.Join(want, "\n")
			for _, code := range tc.codes {
				if !strings.Contains(body, code) {
					t.Errorf("stage-0's body has no %s, so this case is not the evidence it is meant to be:\n  %s",
						code, body)
				}
			}
			if len(tc.codes) == 0 && len(want) != 0 {
				t.Errorf("stage-0 reports %d diagnostic(s) where this case is meant to be accepted:\n  %s",
					len(want), body)
			}
		})
	}
}

// TestSemaWhileLetRefusesByName pins the half the card allows to stay a
// refusal: exit 2, no block on stdout, and a message naming the contract.
func TestSemaWhileLetRefusesByName(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	src := `fn main() {
    let mut xs = [1, 2, 3]
    while let [h, ..rest] = xs {
        println(h)
        xs = rest
    }
}
`
	path := writeSemaUseTreeFixture(t, "while_let.kova", src)
	drive := runSemaDriver(root, driver, path)
	var exitErr *exec.ExitError
	if !errors.As(drive.err, &exitErr) || exitErr.ExitCode() != 2 {
		t.Fatalf("`while let` is outside this slice and must refuse with exit 2, got %v (stdout: %s)", drive.err, drive.stdout)
	}
	if strings.TrimSpace(drive.stdout) != "" {
		t.Fatalf("a refusal must print no block on stdout, got:\n%s", drive.stdout)
	}
	if !strings.Contains(drive.stderr, "compiler/PARITY-SEMA.md") {
		t.Fatalf("the refusal should name compiler/PARITY-SEMA.md, got:\n%s", drive.stderr)
	}
}
