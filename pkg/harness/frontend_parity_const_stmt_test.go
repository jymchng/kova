// Front-end parity, a `const` in statement position.
//
// A `const` is an item: it is registered in the module's symbol table before any
// body is lowered. A declaration inside a block has no item list to be
// registered in, so stage-0 reports E-PARSE-003 at the `const` token
// ("`const` declarations are only allowed at item level; use `let` for a local
// binding"), consumes the declaration for recovery and builds no statement at
// all - the block holds only the statements around it.
//
// compiler/parser.kova used to refuse the construct, so
// tests/integration/test_const_item_local.kova sat in the refusal column. The
// block loop now calls const_stmt_recover, which records the diagnostic through
// the @DIAG sink and consumes the declaration exactly as parseConstStmt does.
//
// The cases below pin the shapes a dump comparison can distinguish: the typed
// and untyped initialiser forms, a declaration with neither, one without a
// trailing `;` at the end of a block, one between two statements (so the
// recovery has to leave the cursor at the next statement) and one in a nested
// block. Each requires the whole `MODE both` block to match stage-0 byte for
// byte, then asserts the two things the byte diff cannot name: the diagnostic
// is E-PARSE-003 at the `const` token, and no ConstDecl node survives.
package harness

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kova/kova-compiler/pkg/frontdump"
)

// constStmtMessage is stage-0's text for E-PARSE-003 at a statement-position
// `const`, copied from pkg/parser/parser_declarations.go.
const constStmtMessage = "`const` declarations are only allowed at item level; use `let` for a local binding"

// constStmtCase is one program holding exactly one statement-position `const`,
// and how many statements the enclosing block keeps.
type constStmtCase struct {
	name string
	// why says what this case adds over the corpus fixture.
	why string
	src string
	// exprs is how many ExprStmt nodes the whole dump must hold: the const
	// builds none, so this is also what a recovery that leaked a node would
	// change.
	exprs int
}

var constStmtCases = []constStmtCase{
	{
		name: "typed_initializer",
		why:  "the corpus fixture's shape, `const N: i32 = 3;`",
		src: `fn main() {
    const N: i32 = 3;
    println(N)
}
`,
		exprs: 1,
	},
	{
		name: "untyped_initializer",
		why:  "the annotation is optional, like `let`'s: `const N = 3`",
		src: `fn main() {
    const N = 3;
    println(N)
}
`,
		exprs: 1,
	},
	{
		name: "no_initializer",
		why:  "stage-0's recovery accepts a missing type and a missing value, so `const N;` consumes only the name and the `;`",
		src: `fn main() {
    const N;
    println(1)
}
`,
		exprs: 1,
	},
	{
		name: "no_semicolon_at_end_of_block",
		why:  "the `;` is accepted rather than expected, so a declaration that ends the block parses",
		src: `fn main() {
    const N = 1
}
`,
		exprs: 0,
	},
	{
		name: "between_two_statements",
		why:  "the recovery has to leave the cursor on the next statement rather than swallowing it",
		src: `fn main() {
    println(1)
    const N = 2;
    println(3)
}
`,
		exprs: 2,
	},
	{
		name: "inside_a_nested_block",
		why:  "the block loop is the only caller that handles `const`, so a nested block must reach the same recovery",
		src: `fn main() {
    {
        const N = 4;
        println(N)
    }
}
`,
		exprs: 1,
	},
}

// TestFrontendParityConstInStatementPosition parses each case on both sides,
// requires the `MODE both` blocks to be byte-identical, and then names the
// diagnostic and the dropped node.
func TestFrontendParityConstInStatementPosition(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)
	dir := t.TempDir()

	for _, tc := range constStmtCases {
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
				t.Fatalf("the Kova parser refused a statement-position `const` (%v)\nwhy this case exists: %s\nstderr:\n%s",
					err, tc.why, stderr.String())
			}

			got := stdout.String()
			compareParity(t, paritySplitLines(want), paritySplitLines(got), 1)

			line := constDiagLine(t, tc.src)
			lines := constDiagLinesOf(got)
			if len(lines) != 1 || lines[0] != line {
				t.Errorf("want exactly one diagnostic line\n  %s\ngot %d:\n%s\nwhy this case exists: %s",
					line, len(lines), strings.Join(lines, "\n"), tc.why)
			}
			if n := strings.Count(got, "ExprStmt\n"); n != tc.exprs {
				t.Errorf("the dump holds %d ExprStmt node(s), want %d: the `const` recovery must build no statement%swhy this case exists: %s\n%s",
					n, tc.exprs, "\n", tc.why, got)
			}
			if strings.Contains(got, "ConstDecl") {
				t.Errorf("a ConstDecl survived the recovery; stage-0 returns nil from parseConstStmt:\n%s", got)
			}
		})
	}
}

// constDiagLinesOf returns the `d ` lines of a protocol block, in order.
func constDiagLinesOf(block string) []string {
	var out []string
	for _, line := range paritySplitLines(block) {
		if strings.HasPrefix(line, "d ") {
			out = append(out, line)
		}
	}
	return out
}

// constDiagLine renders the one @DIAG line stage-0 prints for a fixture with a
// single statement-position `const`: E-PARSE-003 over the `const` token itself.
func constDiagLine(t *testing.T, src string) string {
	t.Helper()
	start := strings.Index(src, "const")
	if start < 0 {
		t.Fatalf("the fixture no longer holds a `const`: %q", src)
	}
	end := start + len("const")
	sl, sc := constLineCol(t, src, start)
	el, ec := constLineCol(t, src, end)
	// The message is printed quoted and escaped, and it holds no byte the
	// protocol's escaping rewrites (no quote, backslash or control byte).
	return fmt.Sprintf("d E-PARSE-003 %d:%d-%d:%d@%d-%d %q",
		sl, sc, el, ec, start, end, constStmtMessage)
}

// constLineCol returns the 1-based line and column of byte offset off in src.
func constLineCol(t *testing.T, src string, off int) (int, int) {
	t.Helper()
	if off < 0 || off > len(src) {
		t.Fatalf("offset %d is outside a %d-byte program", off, len(src))
	}
	line, start := 1, 0
	for i := 0; i < off; i++ {
		if src[i] == '\n' {
			line++
			start = i + 1
		}
	}
	return line, off - start + 1
}
