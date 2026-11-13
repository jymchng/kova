// Front-end parity, postfix-tail half: tuple-index chains, slice tails and the
// postfix `await`.
//
// The two productions this file pins were the last postfix refusals in the
// corpus, and they are two halves of one problem - what follows a `.` or a `[`:
//
//   - `c.0.0`. The lexer has no context for the second dot of a nested tuple
//     access, so the digits after it are scanned as a fraction and the parser
//     sees `c` `.` FLOAT("0.0"). stage-0 splits such a token into two tuple
//     indexes when both sides of its dot are plain decimal digit runs
//     (pkg/parser splitTupleIndexFloat), giving each index a span that covers
//     only its own digits, and leaves a genuine float (`0.5f32`, `0e3`) to the
//     ordinary "expected field or method name" diagnostic. Both halves matter:
//     the split is what reads the chain, and refusing the genuine float is what
//     keeps the split from swallowing a float literal in field position.
//   - `expr.await`. `await` is a keyword and also a usable field name, so the
//     postfix arm has to recognise it before the field arm; the node is an
//     AwaitExpr whose base is the `await` token's own span, and the postfix loop
//     continues, which is why `f().await.value` and `f().await.next()` parse.
//
// The slice and index tails are pinned here too. They were refused earlier in
// the port (`v[..]`, `v[..1]`, `v[1..]`, `v[0..=1]`, `v[1..3..2]`, `s[..0]` and
// a plain `v[i]`), and a byte diff of the corpus cannot tell a tail that parses
// from one that is read with the wrong halves - so each shape is a case whose
// `want` names the node and the field that distinguishes it.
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

// postfixCase is one program plus the properties that decide whether its
// postfix tail was read the way stage-0 reads it.
type postfixCase struct {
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
	// count maps a substring to the exact number of times it must occur, for
	// the cases whose point is how many nodes were built. Every case binds its
	// expression to a local rather than passing it to a call: stage-0 dumps a
	// call's argument twice (once in `Args` and once in `RawArgs` -> `CallArg`),
	// which would double every count and hide the node count being pinned.
	count map[string]int
}

var postfixCases = []postfixCase{
	{
		name: "tuple_index_chain",
		why: "`c.0.0` arrives as FLOAT(\"0.0\") and has to become two `TupleFieldExpr`s, " +
			"the inner one a receiver of the outer; a parser that read it as one field " +
			"name would build one node with a float name",
		src: `fn main() {
    let c = ((1, 2), 3)
    let y = c.0.0
}
`,
		want:  []string{"TupleFieldExpr", "Idx: 0"},
		count: map[string]int{"TupleFieldExpr": 2},
	},
	{
		name: "tuple_index_chain_three_deep",
		why: "`d.0.0.0` arrives as `d` `.` FLOAT(\"0.0\") `.` INT(0): the split must be " +
			"followed by another ordinary tuple index, so the chain is three nodes deep",
		src: `fn main() {
    let d = (((5, 6), 7), 8)
    let y = d.0.0.0
}
`,
		want:  []string{"TupleFieldExpr"},
		count: map[string]int{"TupleFieldExpr": 3},
	},
	{
		name: "tuple_index_after_index",
		why: "the receiver can be a subscript: `arr[0].0.1` splits the float *and* " +
			"keeps the IndexExpr in front of it",
		src: `fn main() {
    let arr = [((9, 8), 7)]
    let y = arr[0].0.1
}
`,
		want:  []string{"IndexExpr", "TupleFieldExpr"},
		count: map[string]int{"TupleFieldExpr": 2, "IndexExpr": 1},
	},
	{
		name: "slice_tails",
		why: "every slice form: `[..]` has no bounds, `[..1]` has only a hi, `[1..]` only " +
			"a lo, `[0..=1]` is inclusive and `[1..3..2]` carries a step - the five " +
			"tails are separate arms in the index parser, so a byte diff alone cannot " +
			"say which one was read",
		src: `fn main() {
    let v = [1, 2, 3]
    let a = v[..]
    let b = v[..1]
    let c = v[1..]
    let d = v[0..=1]
    let e = v[1..3..2]
}
`,
		want: []string{
			"SliceExpr",
			"Lo: nil",
			"Hi: nil",
			"Step: nil",
			"Inclusive: true",
		},
		count: map[string]int{"SliceExpr": 5},
	},
	{
		name: "index_and_slice_on_a_string",
		why: "`s[..0]` is the empty slice at the front and `s[i]` an index: the tail is " +
			"the same grammar on a string receiver, which is what the corpus files " +
			"named for this goal used",
		src: `fn main() {
    let s = "hello"
    let i = 1
    let a = s[..0]
    let b = s[i]
}
`,
		want:  []string{"SliceExpr", "IndexExpr"},
		count: map[string]int{"SliceExpr": 1, "IndexExpr": 1},
	},
	{
		name: "await_postfix",
		why: "`f().await` has to be an AwaitExpr, not a field access on the future; the " +
			"base is the `await` token's own span, which is why the byte comparison " +
			"covers the operator's position rather than the call's",
		src: `fn main() {
    let x = f().await
    println(x)
}
`,
		want: []string{"AwaitExpr", "Inner:"},
	},
	{
		name: "await_then_field",
		why: "the postfix loop continues after `.await`, so `f().await.value` is a field " +
			"access on the awaited value",
		src: `fn main() {
    let x = f().await.value
    println(x)
}
`,
		want: []string{"FieldExpr", "AwaitExpr"},
	},
	{
		name: "await_then_call",
		why: "`.await` also chains into a call: `f().await.next()` is a MethodCallExpr " +
			"whose receiver is the AwaitExpr",
		src: `fn main() {
    let x = f().await.next()
    println(x)
}
`,
		want: []string{"MethodCallExpr", "AwaitExpr"},
	},
}

// postfixRefusal is one shape that is refused rather than ported: stage-0
// accepts the file, reports a diagnostic for it, and still dumps an AST the
// driver cannot reproduce without a diagnostic sink, so the driver exits 2.
type postfixRefusal struct {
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

var postfixRefusals = []postfixRefusal{
	{
		name: "float_in_field_position",
		why: "`x.0.5f32` is a float literal, not two tuple indexes: its text carries a " +
			"suffix, so splitTupleIndexFloat declines it and stage-0 reports " +
			"E-PARSE-006 rather than guessing an index chain",
		src: `fn main() {
    let x = (1.5, 2.0)
    println(x.0.5f32)
}
`,
		wantSays: "this field access",
		refDiag:  "E-PARSE-006",
	},
	{
		name: "exponent_in_field_position",
		why: "`x.0e3` is a float too - its token text has no dot at all - so the split " +
			"must not fire; stage-0's answer is E-PARSE-006",
		src: `fn main() {
    let x = (1.5, 2.0)
    println(x.0e3)
}
`,
		wantSays: "this field access",
		refDiag:  "E-PARSE-006",
	},
}

// TestFrontendParityPostfixTails compares each postfix program with stage-0's
// `MODE both` block byte for byte and then asserts the property the case exists
// for.
func TestFrontendParityPostfixTails(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)
	dir := t.TempDir()

	for _, tc := range postfixCases {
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
					t.Errorf("the dump contains %q, so the tail was read the wrong way; this case is the evidence that %s:\n%s", s, tc.why, got)
				}
			}
			for s, n := range tc.count {
				if c := strings.Count(got, s); c != n {
					t.Errorf("the dump holds %d %q, want %d; this case is the evidence that %s:\n%s", c, s, n, tc.why, got)
				}
			}
		})
	}
}

// TestFrontendParityPostfixRefusals pins the two float shapes the split
// declines. Each is a file stage-0 accepts with a diagnostic, so the case checks
// both halves: the driver refuses it (exit 2, PARITY.md, no block on stdout, a
// message naming the construct) and stage-0 really does report a diagnostic,
// which is the reason the divergence is honest.
func TestFrontendParityPostfixRefusals(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)
	dir := t.TempDir()

	for _, tc := range postfixRefusals {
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
				t.Fatalf("stage-0 reports no %s for this file, so refusing it is not a "+
					"diagnostic-sink divergence any more - re-check the shape against "+
					"pkg/parser. Reference block:\n%s", tc.refDiag, ref)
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
