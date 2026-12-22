// Front-end parity, `try` without a handler.
//
// stage-0 does not refuse a `try` that has neither a `catch` clause nor a
// `finally` block: it builds the ordinary ast.TryCatch node and records
// E-PARSE-006 at the body block's span ("without one its errors are discarded
// rather than handled"). The Kova parser used to build the same node and print
// an empty @DIAG section, so tests/integration/test_try_catch_no_handler.kova
// diverged from stage-0 on exactly one line - the diagnostic - while its AST
// agreed byte for byte. That is why the fixture sat in
// testdata/parity_corpus_divergences.txt rather than being refused.
//
// compiler/parser.kova now records that diagnostic through `diag`, which writes
// the protocol's `d <CODE> <span> "<message>"` line into dumpio's buffer, and
// compiler/main.kova stashes it across the AST dump and prints it after the
// @DIAG header. The cases below pin both directions: a `try` with no handler
// must produce stage-0's diagnostic *and* keep the node (Catches: [0],
// Finally: nil), and a `try` with either handler must produce no diagnostic at
// all - a sink that emitted the line unconditionally would pass the first half
// and fail the second.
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

// tryCase is one program and how many E-PARSE-006 diagnostics stage-0 records
// for it.
type tryCase struct {
	name string
	// why says what this case adds over the corpus fixture.
	why string
	src string
	// diags is the number of `d ` lines the block must carry.
	diags int
}

var tryCases = []tryCase{
	{
		name: "no_handler_statement",
		why: "the corpus fixture's shape: the body parses, the node is built and " +
			"the only difference is the recorded diagnostic",
		src: `fn main() {
    try {
        println(1)
    }
}
`,
		diags: 1,
	},
	{
		name: "no_handler_expression",
		why: "value position goes through try_expr, which reuses the statement " +
			"production - a diagnostic recorded only on the statement path " +
			"would leave this spelling with an empty @DIAG",
		src: `fn f() -> i32 {
    let x = try {
        1
    }
    return x
}
`,
		diags: 1,
	},
	{
		name: "catch_only",
		why:  "a catch clause is a handler, so nothing is recorded",
		src: `fn main() {
    try {
        println(1)
    } catch e: i32 {
        println(e)
    }
}
`,
		diags: 0,
	},
	{
		name: "finally_only",
		why:  "a finally block is a handler, so nothing is recorded",
		src: `fn main() {
    try {
        println(1)
    } finally {
        println(2)
    }
}
`,
		diags: 0,
	},
	{
		name: "catch_and_finally",
		why:  "both handlers present: still no diagnostic",
		src: `fn main() {
    try {
        println(1)
    } catch _: i32 {
        println(2)
    } finally {
        println(3)
    }
}
`,
		diags: 0,
	},
	{
		name: "nested_unhandled_inside_a_handler",
		why: "the inner try has no handler and the outer one does, so exactly one " +
			"diagnostic is recorded - a count that a sink recording per try node " +
			"rather than per unhandled try would get wrong",
		src: `fn main() {
    try {
        try {
            println(1)
        }
    } catch e: i32 {
        println(e)
    }
}
`,
		diags: 1,
	},
}

// TestFrontendParityTryWithoutHandler parses each case on both sides, requires
// the `MODE both` blocks to be byte-identical, and then names the diagnostic:
// the E-PARSE-006 line, its message, and - for the unhandled cases - the node
// that survived it.
func TestFrontendParityTryWithoutHandler(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)
	dir := t.TempDir()

	for _, tc := range tryCases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			src := filepath.Join(dir, tc.name+".kova")
			if err := os.WriteFile(src, []byte(tc.src), 0o644); err != nil {
				t.Fatalf("writing the fixture failed: %v", err)
			}

			want, err := frontdump.Block("both", src)
			if err != nil {
				t.Fatalf("the reference front end cannot render this case: %v", err)
			}

			cmd := exec.Command(driver)
			cmd.Stdin = strings.NewReader("MODE both\n" + src + "\n")
			cmd.Env = cleanEnv("KOVA_STD=" + filepath.Join(root, "std"))
			var stdout, stderr bytes.Buffer
			cmd.Stdout = &stdout
			cmd.Stderr = &stderr
			if err := cmd.Run(); err != nil {
				t.Fatalf("the Kova parser refused a `try` it claims (%v)\nwhy this case exists: %s\nstderr:\n%s",
					err, tc.why, stderr.String())
			}

			compareParity(t, paritySplitLines(want), paritySplitLines(stdout.String()), 1)

			got := stdout.String()
			lines := diagLines(got)
			if len(lines) != tc.diags {
				t.Fatalf("got %d diagnostic line(s), want %d; this case is the evidence that %s\n%s",
					len(lines), tc.diags, tc.why, got)
			}
			if tc.diags > 0 {
				const msg = `"a ` + "`try`" + ` block must be followed by at least one ` + "`catch`" + ` clause or a ` + "`finally`" + ` block; without one its errors are discarded rather than handled"`
				if !strings.Contains(got, "d E-PARSE-006 ") || !strings.Contains(got, msg) {
					t.Errorf("the diagnostic is not stage-0's E-PARSE-006 with its message %s:\n%s", msg, got)
				}
				// The reference records it and keeps the node; a driver that
				// refused would have printed no block at all, and one that
				// rebuilt the try would show a different Catches/Finally.
				if !strings.Contains(got, "Catches: [0]") || !strings.Contains(got, "Finally: nil") {
					t.Errorf("the unhandled `try` is not dumped as the node stage-0 builds (Catches: [0], Finally: nil):\n%s", got)
				}
			}
			if len(diagLines(want)) != len(lines) {
				t.Errorf("stage-0 records %d diagnostic(s) and the driver %d", len(diagLines(want)), len(lines))
			}
		})
	}
}

// diagLines returns the `d ` lines of a protocol block, in order.
func diagLines(block string) []string {
	var out []string
	for _, line := range paritySplitLines(block) {
		if strings.HasPrefix(line, "d ") {
			out = append(out, line)
		}
	}
	return out
}
