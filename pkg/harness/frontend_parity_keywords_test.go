// Front-end parity, keyword-expression half.
//
// compiler/parser.kova dispatches expression position on a set of keywords that
// are easy to parse *almost* right: `move` and `await` are prefix operators,
// `Self`/`self` and the `nova` root are path heads, `try` is one node serving
// both statement and expression position, `comptime if`/`comptime for` are
// statements whose headers must not be mistaken for expressions, and
// `name!(...)` is a macro invocation that must be recognised *before* the
// identifier is consumed as a path.
//
// That last one is why this test exists. Parsing `foo!(1)` as a path does not
// fail: it dumps an `Ident` "foo" and leaks the `!(1)` into a second statement,
// so the file parsed with exit 0 while its AST diverged from stage-0 on every
// macro call. An exit-code check cannot see that, and neither could the corpus
// counts, which count a divergent file and a matching one the same way unless
// the dump is compared. This test compares the dump.
//
// The fixture writes `foo!(1)` *without* a matching `macro foo(...)`
// declaration. That is no longer a limit of the parser -- a declaration, its
// body and the `$name` substitutions inside it all parse now, and
// frontend_parity_macros_test.go pins that half -- but it is still deliberate
// here: this test pins the *invocation* form alone, so a failure names the
// invocation rather than the body, and stage-0 parses an undeclared invocation
// the same way, so the comparison is still exact.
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

// keywordGrammarProgram is the source both sides parse. It spells each keyword
// that reaches expression position once, plus the two `comptime` statement forms
// and both `try` positions, so a production that silently degrades (as the macro
// call did) changes the dump.
const keywordGrammarProgram = `// Keyword expressions, one of each form the expression parser dispatches on.
struct S { n: i32 }

impl S {
    fn get(self) -> i32 {
        self.n
    }
    fn zero() -> Self {
        Self { n: 0 }
    }
}

fn foo() -> i32 { 1 }

fn main() -> i32 {
    let s: String = "a"
    let moved = move s
    let awaited = await foo()
    let tried = try { 1 } catch e: i32 { 2 }
    try {
        let a = 1
    } catch e: i32 {
        let b = 2
    }
    comptime if true {
        let c = 3
    }
    comptime for i in 0..2 {
        let d = i
    }
    let from_nova = nova::len("abc")
    let called = foo!(1)
    let inst = S::zero()
    panic!("boom")
    return inst.get()
}
`

func TestFrontendParityKeywordExpressions(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	dir := t.TempDir()
	src := filepath.Join(dir, "keywords.kova")
	if err := os.WriteFile(src, []byte(keywordGrammarProgram), 0o644); err != nil {
		t.Fatalf("writing the keyword fixture failed: %v", err)
	}

	want, err := frontdump.Block("both", src)
	if err != nil {
		t.Fatalf("the reference front end cannot render the keyword fixture: %v", err)
	}

	cmd := exec.Command(driver)
	cmd.Stdin = strings.NewReader("MODE both\n" + src + "\n")
	cmd.Env = cleanEnv("KOVA_STD=" + filepath.Join(root, "std"))
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("the Kova parser refused the keyword fixture, which is inside the grammar it claims (%v)\nstderr:\n%s", err, stderr.String())
	}
	compareParity(t, paritySplitLines(want), paritySplitLines(stdout.String()), 1)

	// The dump must contain each production, so a change that collapsed one of
	// them into something simpler cannot pass by agreeing with itself.
	for _, node := range []string{"MoveExpr", "AwaitExpr", "TryCatch", "ComptimeIfStmt", "ComptimeForStmt", "MacroCallExpr"} {
		if !strings.Contains(stdout.String(), node) {
			t.Errorf("the dump has no %s, so the fixture is not exercising that production:\n%s", node, stdout.String())
		}
	}
	// Two macro invocations are written (`foo!(1)` and `panic!("boom")`). The
	// count is what caught the silent regression: parsed as paths they produce
	// zero MacroCallExpr and two extra statements, and the dump still compares
	// equal to itself.
	if got := strings.Count(stdout.String(), "MacroCallExpr"); got != 2 {
		t.Errorf("the dump has %d MacroCallExpr nodes, want 2 (one per written invocation)", got)
	}
	if !strings.Contains(stdout.String(), `Name: "foo"`) || !strings.Contains(stdout.String(), `Name: "panic"`) {
		t.Errorf("a macro invocation lost its name:\n%s", stdout.String())
	}
	// Both try positions are the same node, so two clauses of each kind must
	// appear across the statement and the expression form.
	if got := strings.Count(stdout.String(), "TryCatch"); got != 2 {
		t.Errorf("the dump has %d TryCatch nodes, want 2 (one statement, one expression)", got)
	}
	// `Self` and `self` are distinct path heads and must both survive: `Self`
	// in the return type of `zero`, `self` as the receiver of `get`.
	if !strings.Contains(stdout.String(), `Path: [1]`) || !strings.Contains(stdout.String(), "self") {
		t.Errorf("a `self`/`Self` path head is missing from the dump:\n%s", stdout.String())
	}
	// The `nova` root is a path head like an identifier, not a plain ident.
	if !strings.Contains(stdout.String(), `"nova"`) {
		t.Errorf("the `nova` path head is missing from the dump:\n%s", stdout.String())
	}
}
