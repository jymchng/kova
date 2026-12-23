// A `match` statement: the scrutinee, each arm's pattern binding, its guard and
// its body are checked, and the diagnostics this slice can decide are
// reproduced.
//
// The claim under test: `walk_match_stmt` in compiler/sema.kova checks the
// statement form the way stage-0 does as far as this slice can decide - the
// scrutinee is walked and typed, a literal or identifier pattern is bound
// against it (`_` binds nothing), a guard must be `bool` (E-MATCH-004), and the
// arm body is walked in the arm's scope. Before this landing the form refused
// with "a `match` statement".
//
// A scrutinee of a named type refuses, because exhaustiveness (E-MATCH-003) is
// a rule for enumerable scrutinees and this slice cannot enumerate one; an arm
// that came from `if let` sugar refuses because its `else` carries
// W-LET-EXHAUST. Both are pinned as refusals below.

package harness

import (
	"strings"
	"testing"
)

// TestSemaMatchStatementAgrees pins the accepting shape and the guard rule
// byte for byte against stage-0.
func TestSemaMatchStatementAgrees(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	cases := []struct {
		name  string
		src   string
		count int
		want  []string
	}{
		{
			name: "match_statement_ok",
			src: `fn report(n: i32) {
    match n {
        0 => println("zero"),
        1 => println("one"),
    }
}

fn main() {
    report(0)
    println("done")
}
`,
			count: 0,
		},
		{
			name: "match_statement_guard_ok",
			src: `fn report(n: i32) {
    match n {
        0 if n > 0 => println("positive zero"),
        other => println("other"),
    }
}

fn main() {
    report(0)
    println("done")
}
`,
			count: 0,
		},
		{
			name: "match_statement_guard_not_bool",
			src: `fn report(n: i32) {
    match n {
        0 if n => println("zero"),
        _ => println("other"),
    }
}

fn main() {
    report(0)
    println("done")
}
`,
			count: 1,
			want: []string{
				"E-MATCH-004",
				"match guard must be bool, got i32",
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			want, got := runSemaUseTreeFixture(t, root, driver, tc.name, tc.src)
			if len(want) != tc.count {
				t.Fatalf("stage-0 reports %d diagnostic(s), want %d:\n  %s",
					len(want), tc.count, strings.Join(want, "\n  "))
			}
			text := strings.Join(got, "\n")
			for _, needle := range tc.want {
				if !strings.Contains(text, needle) {
					t.Errorf("the analyzer's diagnostics do not hold %q:\n  %s",
						needle, text)
				}
			}
		})
	}
}

// TestSemaMatchStatementRefuses pins the guard: a match the slice cannot decide
// refuses by name rather than answering "exhaustive" for a match that is not.
func TestSemaMatchStatementRefuses(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	cases := []struct {
		name string
		src  string
		arm  string
	}{
		{
			name: "match_named_scrutinee",
			src: `struct P {
    v: i32,
}

fn f(p: P) {
    match p {
        _ => println(0),
    }
}

fn main() {
    println(0)
}
`,
			arm: "a `match` whose exhaustiveness this slice cannot decide",
		},
		{
			name: "match_if_let_sugar",
			src: `fn main() {
    let x = 5
    if let y = x {
        println(0)
    } else {
        println(1)
    }
}
`,
			arm: "a `match` arm from `if let`/`while let` sugar",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := writeSemaUseTreeFixture(t, tc.name+".kova", tc.src)
			drive := runSemaDriver(root, driver, path)
			if drive.err == nil {
				t.Fatalf("%s must refuse, but the driver exited 0:\n%s", tc.arm, drive.stdout)
			}
			if strings.TrimSpace(drive.stdout) != "" {
				t.Fatalf("a refusal must print no block on stdout, got:\n%s", drive.stdout)
			}
			if !strings.Contains(drive.stderr, "compiler/PARITY-SEMA.md") {
				t.Fatalf("a refusal must name compiler/PARITY-SEMA.md, got stderr:\n%s", drive.stderr)
			}
			if !strings.Contains(drive.stderr, tc.arm) {
				t.Fatalf("the refusal should name the arm %q, got stderr:\n%s", tc.arm, drive.stderr)
			}
		})
	}
}
