// Front-end parity, malformed `where` recovery.
//
// stage-0 reports E-WHERE-PARSE and keeps parsing when a `where` clause states
// no constraint: the clause list it builds is what it is (empty when the keyword
// is followed by `{`, `;` or end of input, a target-only clause for `where T`)
// and the declaration after it is parsed normally. compiler/parser.kova built
// the same AST but had no diagnostic sink, so tests/integration/
// test_where_malformed.kova differed on the @DIAG half of its block alone - the
// AST was already byte-identical.
//
// This file pins the recovery in both halves and on both shapes: the whole
// block (tokens, AST and diagnostics) is compared byte for byte with stage-0's,
// and the exact `d E-WHERE-PARSE ...` line is required to be present, so a
// change that dropped the diagnostic could not pass by agreeing on nothing. The
// last two cases are the boundary: a `where` that *does* state a constraint
// must stay silent, because a diagnostic invented for a well-formed clause
// would fail the same byte diff in the other direction.
package harness

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kova/kova-compiler/pkg/frontdump"
)

// whereCase is one program plus the E-WHERE-PARSE lines stage-0's block must
// hold for it (empty when the clause is well formed).
type whereCase struct {
	name string
	// why says what this case is the evidence for.
	why string
	// src is the program both sides parse.
	src string
	// diags are the exact `d ...` lines stage-0 prints, in bag order.
	diags []string
}

var whereCases = []whereCase{
	{
		name: "target_without_a_constraint",
		why: "`where T` names a target but states no bound and no predicate: the " +
			"diagnostic points at the clause itself (`T`), not at the keyword",
		src: `fn f[T](x: T) -> i32 where T {
    return 1
}

fn main() {
    println(f(1))
}
`,
		diags: []string{
			`d E-WHERE-PARSE 1:28-1:29@27-28 "a where clause needs a bound (` + "`T: Trait`" + `) or a compile-time predicate (` + "`N > 0`" + `)"`,
		},
	},
	{
		name: "keyword_without_a_clause",
		why: "`where {` has no clause at all: the diagnostic points at the " +
			"`where` keyword and the body is still parsed",
		src: `fn f[T](x: T) -> i32 where {
    return 1
}

fn main() {
    println(f(1))
}
`,
		diags: []string{
			`d E-WHERE-PARSE 1:22-1:27@21-26 "a where clause needs a bound (` + "`T: Trait`" + `) or a compile-time predicate (` + "`N > 0`" + `)"`,
		},
	},
	{
		name: "second_clause_of_a_list_is_malformed",
		why: "the check is per clause, not per keyword: `where T: Clone, U` reports " +
			"the first clause as fine and the second as malformed, pointing at `U`",
		src: `fn f[T](x: T) -> i32 where T: Clone, U {
    return 1
}
`,
		diags: []string{
			`d E-WHERE-PARSE 1:38-1:39@37-38 "a where clause needs a bound (` + "`T: Trait`" + `) or a compile-time predicate (` + "`N > 0`" + `)"`,
		},
	},
	{
		name: "a_bound_is_not_malformed",
		why:  "`where T: Clone` states a constraint and must stay silent",
		src: `fn f[T](x: T) -> i32 where T: Clone {
    return 1
}
`,
	},
	{
		name: "a_comptime_predicate_is_not_malformed",
		why:  "`where N > 0` states a predicate and must stay silent",
		src: `fn g[comptime N: i32]() -> i32 where N > 0 {
    return N
}
`,
	},
}

// TestFrontendParityWhereRecovery compares each case's whole block with
// stage-0's byte for byte in both emitting modes (`both`: tokens, AST and
// diagnostics; `ast`: AST and diagnostics alone) and holds the diagnostic lines
// to the exact text expected.
func TestFrontendParityWhereRecovery(t *testing.T) {
	for _, mode := range []string{"both", "ast"} {
		t.Run(mode, func(t *testing.T) { testWhereRecoveryInMode(t, mode) })
	}
}

func testWhereRecoveryInMode(t *testing.T, mode string) {
	root := repoRoot(t)
	driver := frontendDriver(t)
	dir := t.TempDir()

	for _, tc := range whereCases {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(dir, tc.name+".kova")
			if err := os.WriteFile(path, []byte(tc.src), 0o644); err != nil {
				t.Fatalf("write fixture: %v", err)
			}
			want, err := frontdump.Block(mode, path)
			if err != nil {
				t.Fatalf("the reference front end cannot render %s: %v", tc.name, err)
			}
			got := runWhereDriver(t, driver, root, mode, path)

			// The reference block is the contract; the expected diagnostic
			// lines are asserted against it first so a case whose span was
			// mistyped fails as "this case is wrong", not as "the parser is".
			var wantDiags []string
			for _, line := range strings.Split(want, "\n") {
				if strings.HasPrefix(line, "d ") {
					wantDiags = append(wantDiags, line)
				}
			}
			if strings.Join(wantDiags, "\n") != strings.Join(tc.diags, "\n") {
				t.Fatalf("stage-0's diagnostics for %s changed\n  want: %q\n  got:  %q",
					tc.name, tc.diags, wantDiags)
			}

			compareParity(t, paritySplitLines(want), paritySplitLines(got), 1)
		})
	}
}

// runWhereDriver runs one fixture through the Kova driver in the given mode and
// returns its stdout, failing on a refusal or on any stderr text (the driver
// writes none on a clean run).
func runWhereDriver(t *testing.T, driver, root, mode, path string) string {
	t.Helper()
	cmd := exec.Command(driver)
	cmd.Stdin = strings.NewReader("MODE " + mode + "\n" + path + "\n")
	cmd.Env = cleanEnv("KOVA_STD=" + filepath.Join(root, "std"))
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("the Kova parser refused a malformed `where` it should recover from (%v)\nstderr:\n%s", err, stderr.String())
	}
	if strings.TrimSpace(stderr.String()) != "" {
		t.Fatalf("the Kova parser wrote to stderr on a clean run:\n%s", stderr.String())
	}
	return stdout.String()
}
