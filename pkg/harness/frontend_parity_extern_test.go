// Front-end parity, body-less declaration half.
//
// A declaration written without a body - `extern "C" fn write(...) -> isize;`,
// `extern fn open(...) -> i32;`, a trait or `impl` member `fn put(self, b: u8);`
// - is the same AST node as an ordinary function (`ast.FnDecl`), and stage-0
// gives it a *different* span: pkg/parser sets `fn.S = spanFrom(tokFn)` as soon
// as it has read the name and only re-spans the declaration once a body has been
// parsed, so a body-less `FnDecl` keeps `fn <name>` as its base - 23:16-23:24 for
// `extern "C" fn write(fd: i32, buf: *u8, n: usize) -> isize;`, i.e. from `fn` up
// to the `(` - while spanning the declaration would print the signature, the `;`
// and the newline after it.
//
// That rule is already in compiler/parser.kova: `parse_fn` captures
// `let head = base_from(start)` before it consumes the parameter list and returns
// that base on the `at(";")` path. It landed in 4b4bbe9 (the macro `$` commit),
// which measured 66 corpus files leaving the divergence column for it.
//
// This file exists because that landing is *undocumented by a test of its own*:
// pkg/harness pinned the macro productions from the same commit
// (frontend_parity_macros_test.go) but not the span rule, and the rule is the one
// thing about a body-less declaration that a dump comparison can see. The goal
// that asked for it - "fix the extern-declaration signature span that stage-1
// computes one token too long" - was filed on a measurement of a tree that never
// became a commit (goal #82's working tree, taken before the `head` capture was
// added to the same commit), so the premise is dead rather than unaddressed:
//
//	tests/integration/test_private_module_helpers.kova  SAME at md5 8a2ff0e1...
//	  stage-0 and this parser both dump `S: 23:16-23:24@1188-1196` for `write`
//	  and `S: 24:16-24:25@1251-1260` for `malloc`
//	tests/acceptance/... and every other extern-bearing corpus fixture  SAME
//
// and both observations hold with the pre-goal-#94 runtime as well (a driver built
// against a std copy whose gc.kova is HEAD's `malloc` still dumps the short
// spans), so this is a parser property and not a symptom of the wrong-node bug
// that was fixed alongside it.
//
// What the cases below add over the corpus sweep is shape coverage the corpus does
// not have: four declarations in a row (where a base that ran to the next item's
// first token would have to show), the same declarations inside an inline module
// (the goal's own fixture shape, indented, so the "too long" span ends at a
// non-zero column), an `extern` before *and* after a function with a body, a plain
// `extern fn` with no ABI string, an empty parameter list, and a trait member -
// which is not extern at all and pins that the rule belongs to the node kind.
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

// bodylessCase is one program and the body-less declarations in it whose spans
// are asserted.
type bodylessCase struct {
	name string
	// why says what this case adds over the corpus sweep.
	why string
	src string
	// decls are the function names whose declaration is written without a body.
	// Both the `fn <name>` span and the absence of the whole-declaration span are
	// checked for each of them.
	decls []string
}

var bodylessCases = []bodylessCase{
	{
		name: "externs_in_a_row",
		why: "four declarations one after another: a base that ran to the start of " +
			"the next item would print line 1 -> line 2, line 2 -> line 3 and so on, " +
			"so one comparison covers every boundary at once",
		src: `extern "C" fn write(fd: i32, buf: *u8, n: usize) -> isize;
extern "C" fn malloc(n: usize) -> *u8;
extern "C" fn getpid() -> i32;
extern "C" fn abort();
fn main() {
    println(1)
}
`,
		decls: []string{"write", "malloc", "getpid", "abort"},
	},
	{
		name: "private_externs_inside_an_inline_module",
		why: "the shape the goal was filed on, with the declarations indented: the " +
			"too-long span ends at 4:5 rather than 4:1, which is the span the goal " +
			"quoted (23:16-24:5)",
		src: `mod util {
    fn double(n: i32) -> i32 { return n + n }

    extern "C" fn write(fd: i32, buf: *u8, n: usize) -> isize;
    extern "C" fn malloc(n: usize) -> *u8;

    fn emit(b: u8) -> isize {
        let p = malloc(1)
        *p = b
        return write(1, p, 1)
    }
}

fn main() {
    println(1)
}
`,
		decls: []string{"write", "malloc"},
	},
	{
		name: "extern_before_and_after_a_function",
		why: "the declaration before a function with a body ends at that function's " +
			"`fn`, and the last declaration in the file has only EOF after its `;`, " +
			"so a span that ran to `peek()` would have nothing to end on there",
		src: `extern fn open(path: *u8, flags: i32) -> i32;
fn mid() -> i32 { return 0 }
extern "C" fn close(fd: i32) -> i32;
`,
		decls: []string{"open", "close"},
	},
	{
		name: "abi_string_and_empty_parameters",
		why: "the ABI string is not part of the node's span (`fn` is), and a " +
			"declaration with no parameters has its `(` immediately after the name",
		src: `extern "C" fn getpid() -> i32;
extern "C" fn abort();
extern "C" fn exit(code: i32);
`,
		decls: []string{"getpid", "abort", "exit"},
	},
	{
		name: "trait_member_without_a_body",
		why: "not extern at all: a trait member written `fn put(self, b: u8) -> " +
			"`isize;` is the same `FnDecl` node, so the rule has to be the node " +
			"kind's rather than `extern`'s - PARITY.md records that 66 corpus files " +
			"(traits, impls, where clauses, dyn-trait programs, From conversions) " +
			"were diverging on this span, not only extern declarations",
		src: `trait Sink {
    fn put(self, b: u8) -> isize;
    fn name(self) -> &str;
}
`,
		decls: []string{"put", "name"},
	},
}

// TestFrontendParityBodylessDeclarationSpans parses each case on both sides,
// requires the two `MODE both` blocks to be byte-identical, and then asserts the
// span rule directly in both directions: the `fn <name>` head must be present and
// the whole-declaration span must be absent. The byte comparison is what pins
// compiler/parser.kova; the span assertions are what name the defect when it
// fails, and they are derived from the fixture text so that editing a case
// recomputes them instead of leaving a stale literal behind.
func TestFrontendParityBodylessDeclarationSpans(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)
	dir := t.TempDir()

	for _, tc := range bodylessCases {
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
				t.Fatalf("the Kova parser refused a body-less declaration, which is inside the grammar it claims (%v)\nwhy this case exists: %s\nstderr:\n%s",
					err, tc.why, stderr.String())
			}

			compareParity(t, paritySplitLines(want), paritySplitLines(stdout.String()), 1)

			got := stdout.String()
			for _, name := range tc.decls {
				head := bodylessHeadSpan(t, tc.src, name)
				if !strings.Contains(got, head) {
					t.Errorf("`%s` has no FnDecl base spanning `fn %s` up to its `(` (%s); this case is the evidence that %s:\n%s",
						name, name, head, tc.why, got)
				}
				whole := bodylessWholeSpan(t, tc.src, name)
				if strings.Contains(got, whole) {
					t.Errorf("`%s` is spanned over its whole signature and `;` (%s), which is the one-token-too-long base the goal quoted; this case is the evidence that %s:\n%s",
						name, whole, tc.why, got)
				}
			}
		})
	}
}

// TestFrontendParityBodylessDeclarationSpanIsTheNodes pins the general rule on a
// node whose span cannot be confused with a signature at all: the same
// `fn <name>` base appears for an `extern` declaration inside a module, for one at
// file scope and for a trait member, so the three spellings agree with each other
// as well as with stage-0. A parser that special-cased `extern` (the fix the goal
// proposed) would pass the extern cases and fail the trait one.
func TestFrontendParityBodylessDeclarationSpanIsTheNodes(t *testing.T) {
	const src = `extern "C" fn write(fd: i32) -> isize;

trait Sink {
    fn put(self, b: u8) -> isize;
}

mod util {
    extern "C" fn malloc(n: usize) -> *u8;
    fn drain(self) -> isize;
}
`
	fixture := filepath.Join(t.TempDir(), "three_spellings.kova")
	if err := os.WriteFile(fixture, []byte(src), 0o644); err != nil {
		t.Fatalf("writing the fixture failed: %v", err)
	}

	want, err := frontdump.Block("both", fixture)
	if err != nil {
		t.Fatalf("the reference front end cannot render this fixture: %v", err)
	}

	cmd := exec.Command(frontendDriver(t))
	cmd.Stdin = strings.NewReader("MODE both\n" + fixture + "\n")
	cmd.Env = cleanEnv("KOVA_STD=" + filepath.Join(repoRoot(t), "std"))
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("the Kova parser refused one of the three body-less spellings (%v)\nstderr:\n%s", err, stderr.String())
	}

	compareParity(t, paritySplitLines(want), paritySplitLines(stdout.String()), 1)

	got := stdout.String()
	for _, name := range []string{"write", "put", "malloc", "drain"} {
		if head := bodylessHeadSpan(t, src, name); !strings.Contains(got, head) {
			t.Errorf("the body-less declaration of `%s` is not spanned `fn %s` -> `(` (%s); the rule belongs to the node kind, not to `extern`:\n%s",
				name, name, head, got)
		}
	}
}

// bodylessHeadSpan renders the base stage-0 prints for a body-less declaration:
// from the `fn` keyword to the `(` that opens its parameter list, i.e. to the
// start of the token that follows the name.
func bodylessHeadSpan(t *testing.T, src, name string) string {
	t.Helper()
	start, open := bodylessOffsets(t, src, name)
	sl, sc := bodylessLineCol(t, src, start)
	el, ec := bodylessLineCol(t, src, open)
	return fmt.Sprintf("S: %d:%d-%d:%d@%d-%d", sl, sc, el, ec, start, open)
}

// bodylessWholeSpan renders the base a declaration would get if it were spanned
// over its signature: from the `fn` keyword to the first token after its `;`.
// This is the shape the goal measured (`23:16-24:5`) and the one that must never
// appear again, so it is asserted absent rather than merely not asserted present.
func bodylessWholeSpan(t *testing.T, src, name string) string {
	t.Helper()
	start, open := bodylessOffsets(t, src, name)
	semi := strings.Index(src[open:], ";")
	if semi < 0 {
		t.Fatalf("the declaration of %q has no `;`, so it is not body-less", name)
	}
	end := bodylessNextToken(t, src, open+semi+1)
	sl, sc := bodylessLineCol(t, src, start)
	el, ec := bodylessLineCol(t, src, end)
	return fmt.Sprintf("S: %d:%d-%d:%d@%d-%d", sl, sc, el, ec, start, end)
}

// bodylessOffsets returns the byte offsets of the `fn` keyword and of the `(`
// that follows the name in the declaration of name.
func bodylessOffsets(t *testing.T, src, name string) (int, int) {
	t.Helper()
	needle := "fn " + name + "("
	start := strings.Index(src, needle)
	if start < 0 {
		t.Fatalf("the fixture no longer declares %q as `%s`", name, needle)
	}
	return start, start + len(needle) - 1
}

// bodylessNextToken returns the offset of the first byte at or after from that
// begins a token, skipping whitespace and `//` comments - enough for these
// fixtures, which carry no block comments between declarations. A declaration
// that ends the file has no next token, so the span then ends at EOF: a
// `peek()`-based base has nothing to point at there at all, which is one of the
// shapes the cases below deliberately contain.
func bodylessNextToken(t *testing.T, src string, from int) int {
	t.Helper()
	for i := from; i < len(src); i++ {
		switch {
		case src[i] == ' ' || src[i] == '\t' || src[i] == '\n' || src[i] == '\r':
			continue
		case src[i] == '/' && i+1 < len(src) && src[i+1] == '/':
			for i < len(src) && src[i] != '\n' {
				i++
			}
			continue
		default:
			return i
		}
	}
	return len(src)
}

// bodylessLineCol returns the 1-based line and column of byte offset off in src.
func bodylessLineCol(t *testing.T, src string, off int) (int, int) {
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
