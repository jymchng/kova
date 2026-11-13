// Front-end parity, angle-bracket type-argument half.
//
// `Ok::<i32, String>(42)` is the second spelling of an explicit type-argument
// list; the bracket form `Ok[i32, String](42)` was the one the slice carried
// first. stage-0 reads the angle form *inside its path loop*
// (pkg/parser/parser_expressions.go, parseAngleTypeArgs), because the list
// stands exactly where a path segment would: a `::` followed by `<` cannot be
// anything else, so no lookahead is needed and `a < b` is untouched. The list
// fills the same two AST fields the bracket form fills
// (`TurbofishTypeArgs` and the raw `TurbofishArgs`), which is what makes the
// argument-count check, the "that is not a type" check and monomorphization see
// one list however the program spelled it.
//
// This file pins the four things a byte diff of the corpus cannot separate:
//
//   - the arguments are actually *carried*, not dropped. The curated fixtures in
//     frontend_parity_ast_test.go compare byte for byte, and a parser that read
//     the list and discarded it would still agree with stage-0 on nothing but
//     the shape of an `Ident` - so the count is asserted here.
//   - a nested list's `>` and the enclosing list's arrive as one `>>` token.
//     A type's own close splits it (the parser pushes a synthetic `>` back for
//     the enclosing list); a `>>` that stands where the list's own terminator
//     belongs closes the list, exactly as stage-0's
//     `if !closed && p.check(OpShr) { p.advance() }` does.
//   - `Enum::<T>::Variant` keeps consuming the segments that follow the list,
//     and a `::` followed by `<` is never a comparison.
//   - three shapes are *refused* rather than ported, because stage-0 reports a
//     diagnostic for them and this parser has no diagnostic sink to reproduce
//     it with (see compiler/PARITY.md): an empty list (`E-PARSE-021`), two
//     lists on one path (`E-PARSE-021`), and a list after `self`/`Self`
//     (`E-PARSE-006`). Each case asserts the reference's diagnostic code as
//     well as the refusal, so the divergence stays *documented* instead of
//     drifting into an unexplained exit 2.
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

// angleListCase is one program plus the properties that decide whether its
// angle-bracket list was read at all.
type angleListCase struct {
	name string
	// why says what this case is the evidence for.
	why string
	// src is the program both sides parse. A front-end parity block is lexer
	// and parser output, so nothing here has to type-check.
	src string
	// want are substrings stage-0's dump must contain; missing are substrings it
	// must not contain. Both are checked against the driver's block too, by way
	// of the byte-for-byte comparison that comes first.
	want    []string
	missing []string
}

var angleListCases = []angleListCase{
	{
		name: "constructor_arguments_are_carried",
		why: "the smallest angle list: `Ok::<i32, String>(42)` has to fill " +
			"`TurbofishTypeArgs` with two types and `TurbofishArgs` with the same " +
			"two, because a parser that read the list and kept nothing would " +
			"build `Result[_, _]`",
		src: `fn main() {
    let a = Ok::<i32, String>(42)
    println(f"{a.unwrap()}")
}
`,
		want: []string{"TurbofishTypeArgs: [2]", "TurbofishArgs: [2]"},
	},
	{
		name: "unit_constructor_without_a_call",
		why: "`None::<i32>` has no argument list after the type list, so the " +
			"list is what tells the parser the path is finished - a `::<` is " +
			"never a path segment",
		src: `fn main() {
    let d = None::<i32>
    println(f"{d.unwrap_or(0 - 1)}")
}
`,
		want: []string{"TurbofishTypeArgs: [1]"},
	},
	{
		name: "nested_list_in_the_argument",
		why: "`Ok::<Vec<i32>>(1)`: the argument is itself an angle-parameterised " +
			"type, so the `>>` has to close `Vec<i32>` first and leave one `>` for " +
			"the enclosing list; a parser that stopped at the first `>` would " +
			"build a one-argument list holding a bare `Vec`",
		src: `fn main() {
    let a = Ok::<Vec<i32>>(1)
    println(f"{a}")
}
`,
		want:    []string{"TurbofishTypeArgs: [1]"},
		missing: []string{"TurbofishTypeArgs: [2]"},
	},
	{
		name: "merged_close_after_a_bracketed_list",
		why: "`Ok::<Vec[i32]>>(1)`: the bracket spelling leaves both `>` " +
			"characters to the angle list, so the terminator arrives as one `>>` " +
			"token and stage-0's `if !closed && p.check(OpShr) { p.advance() }` " +
			"swallows it - the one place its angle arm accepts a merged close " +
			"instead of leaving a synthetic `>` behind",
		src: `fn main() {
    let a = Ok::<Vec[i32]>>(1)
    println(f"{a}")
}
`,
		want: []string{"TurbofishTypeArgs: [1]"},
	},
	{
		name: "segments_after_the_list",
		why: "`Maybe::<i32>::Just(5)` keeps consuming the path segments that " +
			"follow the list, so the dump's `Path` holds both `Maybe` and `Just` " +
			"and the list hangs off the path rather than ending it",
		src: `enum Maybe[T] {
    Just(T),
    Nothing,
}

fn main() {
    let x: Maybe[i32] = Maybe::<i32>::Just(5)
    println(f"{x}")
}
`,
		want: []string{"Path: [2]", "\"Just\""},
	},
	{
		name: "comparison_is_untouched",
		why: "`a < b` is a comparison: the angle arm runs only after a `::`, so " +
			"a `<` in an ordinary expression never reaches the type-argument list",
		src: `fn main() {
    let a = 1
    let b = 2
    if a < b {
        println("lt")
    }
}
`,
		want:    []string{"BinaryExpr", "\"<\""},
		missing: []string{"TurbofishTypeArgs: [1]"},
	},
}

// angleListRefusal is one shape that is refused rather than ported: stage-0
// accepts the file, reports a diagnostic for it, and still dumps an AST the
// driver cannot reproduce without a diagnostic sink, so the driver exits 2.
type angleListRefusal struct {
	name string
	why  string
	src  string
	// wantSays is the part of the refusal's message that names the construct, so
	// a refusal for an unrelated reason cannot satisfy the case.
	wantSays string
	// refDiag is the code stage-0 reports for the same file; asserting it is
	// what keeps this a *documented* divergence.
	refDiag string
}

var angleListRefusals = []angleListRefusal{
	{
		name: "empty_list",
		why: "`Ok::<>(1)` is inside the grammar but stage-0 reports " +
			"E-PARSE-021 and leaves the list empty; dumping an empty `Ident` here " +
			"would claim agreement with a dump that also carries a diagnostic",
		src: `fn main() {
    let a = Ok::<>(1)
    println(f"{a.unwrap()}")
}
`,
		wantSays: "empty angle-bracket type-argument list",
		refDiag:  "E-PARSE-021",
	},
	{
		name: "two_lists_on_one_path",
		why: "`Ok::<i32>[i32](1)` carries both spellings; stage-0 reports " +
			"E-PARSE-021 (\"has two explicit type-argument lists\") and keeps the " +
			"first, which this parser cannot reproduce without preferring one " +
			"silently",
		src: `fn main() {
    let a = Ok::<i32>[i32](1)
    println(f"{a.unwrap()}")
}
`,
		wantSays: "two explicit type-argument lists",
		refDiag:  "E-PARSE-021",
	},
	{
		name: "after_self",
		why: "stage-0's `self`/`Self` branch has no angle arm - it expects a path " +
			"segment after every `::` - so `Self::<i32>(1)` is outside the grammar " +
			"on both sides and E-PARSE-006 is the reference's answer",
		src: `struct S { v: i32 }

impl S {
    fn make() -> i32 {
        let x = Self::<i32>(1)
        return x
    }
}

fn main() {
    println(S::make())
}
`,
		wantSays: "after `self`/`Self`",
		refDiag:  "E-PARSE-006",
	},
}

// TestFrontendParityAngleLists compares each angle-list program with stage-0's
// `MODE both` block byte for byte and then asserts the property the case exists
// for.
func TestFrontendParityAngleLists(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)
	dir := t.TempDir()

	for _, tc := range angleListCases {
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

			got := runAngleListDriver(t, driver, root, src)
			compareParity(t, paritySplitLines(want), paritySplitLines(got), 1)

			for _, s := range tc.want {
				if !strings.Contains(got, s) {
					t.Errorf("the dump has no %q; this case is the evidence that %s:\n%s", s, tc.why, got)
				}
			}
			for _, s := range tc.missing {
				if strings.Contains(got, s) {
					t.Errorf("the dump contains %q, so the list was read the wrong way; this case is the evidence that %s:\n%s", s, tc.why, got)
				}
			}
		})
	}
}

// TestFrontendParityAngleListRefusals pins the three shapes the slice declines.
// Each one is a file stage-0 accepts with a diagnostic, so the case checks both
// halves: the driver refuses it (exit 2, PARITY.md, no block on stdout, a
// message naming the construct) and stage-0 really does report a diagnostic,
// which is the reason the divergence is honest.
func TestFrontendParityAngleListRefusals(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)
	dir := t.TempDir()

	for _, tc := range angleListRefusals {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			src := filepath.Join(dir, "refusal_"+tc.name+".kova")
			if err := os.WriteFile(src, []byte(tc.src), 0o644); err != nil {
				t.Fatalf("writing the fixture failed: %v", err)
			}

			ref, err := frontdump.Block("both", src)
			if err != nil {
				t.Fatalf("the reference front end cannot render this case: %v", err)
			}
			if !strings.Contains(ref, tc.refDiag) {
				t.Fatalf("stage-0 reports no %s for this file, so refusing it is not "+
					"a diagnostic-sink divergence any more - re-check the shape "+
					"against pkg/parser. Reference block:\n%s", tc.refDiag, ref)
			}

			cmd := exec.Command(driver)
			cmd.Stdin = strings.NewReader("MODE both\n" + src + "\n")
			cmd.Env = cleanEnv("KOVA_STD=" + filepath.Join(root, "std"))
			var stdout, stderr bytes.Buffer
			cmd.Stdout = &stdout
			cmd.Stderr = &stderr
			err = cmd.Run()
			exitErr, ok := err.(*exec.ExitError)
			if !ok || exitErr.ExitCode() != 2 {
				t.Fatalf("the driver should refuse this shape with exit 2 (got %v): %s", err, tc.why)
			}
			if !strings.Contains(stderr.String(), tc.wantSays) {
				t.Errorf("the refusal should name %q, said:\n%s", tc.wantSays, stderr.String())
			}
			if !strings.Contains(stderr.String(), "PARITY.md") {
				t.Errorf("the refusal should point at compiler/PARITY.md, said:\n%s", stderr.String())
			}
			if stdout.Len() != 0 {
				t.Errorf("a refused file must print no block, printed:\n%s", stdout.String())
			}
		})
	}
}

// runAngleListDriver runs one file through the Kova driver in `MODE both` and
// returns its stdout, failing the test on a refusal or on any stderr text (the
// driver writes none on a clean run).
func runAngleListDriver(t *testing.T, driver, root, src string) string {
	t.Helper()
	cmd := exec.Command(driver)
	cmd.Stdin = strings.NewReader("MODE both\n" + src + "\n")
	cmd.Env = cleanEnv("KOVA_STD=" + filepath.Join(root, "std"))
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("the Kova parser refused a case that is inside the grammar it claims (%v)\nstderr:\n%s", err, stderr.String())
	}
	if strings.TrimSpace(stderr.String()) != "" {
		t.Fatalf("the Kova parser wrote to stderr on a clean run:\n%s", stderr.String())
	}
	return stdout.String()
}
