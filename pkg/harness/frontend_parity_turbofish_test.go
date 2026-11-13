// Front-end parity, turbofish-versus-index half.
//
// `Name[...]` is ambiguous: after a capitalised path, `[...]` can be a list of
// type arguments (`Vec::new[i32]()`, `Box2[i32] { v: 1 }`, `None[i32]`) or an
// ordinary index expression (`A[0]` where `A` is a static array). Stage-0
// settles it with parseTurbofishMaybe (pkg/parser/parser_expressions.go:684),
// and compiler/parser.kova ports that decision in two steps: a pre-screen
// (tf_commit_ahead) that refuses to hand a bracket to the type parser when its
// contents could not be a type list, and then stage-0's own commit rule after
// the list parses.
//
// This file pins the decision in both directions, because only one direction is
// visible from a count: a parser that treated every bracket as an index would
// lose every turbofish, and a parser that treated every bracket after an
// upper-case path as a type list would turn `A[0]` into an `Ident` with one type
// argument - which is what goal #66 was filed about.
//
// Two measurements are recorded here rather than in a commit message only,
// because they are the reason this goal needed a *pin* and not a fix:
//
//   - The goal's premise is already satisfied at the commit this file landed on.
//     `static A: [i32; 2] = [7, 8]; println(A[0])` dumps an `IndexExpr` whose
//     receiver is `Ident A`, and tests/integration/test_static_folded_init.kova
//     and tests/integration/test_static_struct_fields.kova are already
//     byte-identical to stage-0 (scripts/parity-corpus.py --rebuild at b5a3b2c:
//     same=707 diverge=87 refused=63 crash=0, both files in the same set). The
//     guard that makes `A[0]` an index landed with goal #46's slice in 5590179,
//     which commits the two constructor-shaped clauses only when the bracket
//     held at least one *type* argument - `0` in `A[0]` is a comptime value, so
//     `types.len() == 0` and the list is empty. The goal's "measured this turn"
//     repro describes an older driver, the same stale-binary trap goal #57
//     documented for the corpus counts.
//
//   - The mechanism the goal proposes would break parity, not restore it. It
//     asks for "the proof stage-0 requires - a following `(`, or a
//     constructor-shaped path in front of a struct literal or a further
//     `::segment`". Stage-0 requires no such thing: its third clause commits the
//     list when the path is constructor-shaped and the next token is *anything*
//     other than `{`, `.`, or `::` plus a non-identifier - its own comment calls
//     this the form that supports the parenthesised-less unit constructor
//     `None[i32]`, where the next token is `;` or `)`. Implementing the goal's
//     sentence literally turns `let m: Maybe[i32] = None[i32];` into an index
//     expression and diverges from stage-0. This test therefore pins the
//     constructor-without-call form explicitly, so a future "tightening" of that
//     clause fails here with a case named `unit_constructor`.
//
//   - The third shape the goal names, `A[0](x)`, is not an index expression in
//     stage-0 either: its first clause commits any bracket that is followed by
//     `(`, whatever the bracket holds, so `A[0](3)` dumps an `Ident` carrying one
//     raw (comptime) type argument. The port reproduces that on purpose and the
//     case `index_then_call_is_a_turbofish_in_stage_0` pins it, because reading
//     the bracket as an index there would be the divergence.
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

// turbofishCase is one program and the dump properties that decide which way
// its brackets were read.
type turbofishCase struct {
	name string
	// why says what this case is the evidence for.
	why string
	// src is the program both sides parse. It only has to parse - a front-end
	// parity block is lexer and parser output, so nothing here type-checks.
	src string
	// want are substrings stage-0's dump must contain; missing are substrings it
	// must not contain. Both are checked against the driver's block too, by way
	// of the byte-for-byte comparison that comes first.
	want    []string
	missing []string
}

var turbofishCases = []turbofishCase{
	{
		name: "index_on_a_capitalised_path",
		why: "goal #66's repro: the bracket holds a value, so this is an index " +
			"expression, not a one-argument type list",
		src: `static A: [i32; 2] = [7, 8]

fn main() {
    println(A[0])
}
`,
		want:    []string{"IndexExpr"},
		missing: []string{"TurbofishArgs: [1]", "TurbofishTypeArgs: [1]"},
	},
	{
		name: "index_then_call_is_a_turbofish_in_stage_0",
		why: "stage-0's first clause commits *any* bracket followed by `(`, " +
			"even one holding only a comptime value, so `A[0](3)` dumps an " +
			"`Ident` with one raw type argument and no `IndexExpr` at all - a " +
			"wart this port reproduces on purpose, because reading it as an " +
			"index would diverge from stage-0",
		src: `static A: [i32; 2] = [7, 8]

fn main() {
    println(A[0](3))
}
`,
		want:    []string{"CallExpr", "TurbofishArgs: [1]"},
		missing: []string{"IndexExpr", "TurbofishTypeArgs: [1]"},
	},
	{
		name: "index_key_is_a_call",
		why: "`v[pick(1)]` must never be offered to the type parser: a call " +
			"shape inside the brackets would make the speculative parse refuse",
		src: `fn pick(n: i32) -> i32 {
    return n
}

fn main() {
    let v: Vec[i32] = Vec::new[i32]()
    println(v[pick(1)])
}
`,
		want:    []string{"IndexExpr"},
		missing: []string{"TurbofishArgs: [2]"},
	},
	{
		name: "turbofish_call",
		why: "`Vec::new[i32]()` - the clause that made the whole feature work: " +
			"a bracket followed by `(` is a type-argument list",
		src: `fn id[T](x: T) -> T {
    return x
}

fn main() {
    let n: i32 = id[i32](1)
    println(n)
}
`,
		want: []string{"TurbofishTypeArgs: [1]"},
	},
	{
		name: "turbofish_struct_literal",
		why: "`Box2[i32] { v: 1 }` - a constructor-shaped path in front of a " +
			"struct literal the lookahead recognises",
		src: `struct Box2[T] {
    v: T,
}

fn main() {
    let b = Box2[i32] { v: 1 }
    println(b.v)
}
`,
		want: []string{"StructLit", "TurbofishTypeArgs: [1]"},
	},
	{
		name: "turbofish_enum_variant",
		why: "`Maybe[i32]::None` - a further `::segment` after the list belongs " +
			"to the enum, so the list is committed and the path extended",
		src: `enum Maybe[T] {
    None,
    Some(T),
}

fn main() {
    let m: Maybe[i32] = Maybe[i32]::None
    return
}
`,
		want: []string{"TurbofishTypeArgs: [1]"},
	},
	{
		name: "unit_constructor",
		why: "`None[i32]` with no call and no `::segment` after it: stage-0's " +
			"third clause commits on any token that cannot continue an index, " +
			"which is exactly what the goal's proposed tightening would remove",
		src: `enum Maybe[T] {
    None,
    Some(T),
}

fn main() {
    let m: Maybe[i32] = None[i32]
    return
}
`,
		want: []string{"TurbofishTypeArgs: [1]"},
	},
}

// TestFrontendParityTurbofishVsIndex parses each case on both sides, requires
// the two `MODE both` blocks to be byte-identical, and then asserts the dump
// really recorded the reading the case is named for. The byte comparison is
// what pins compiler/parser.kova; the substring assertions are what stop the
// case from passing by agreeing with itself if stage-0 ever changed its mind
// about a shape (the reference side would otherwise be the only witness).
func TestFrontendParityTurbofishVsIndex(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)
	dir := t.TempDir()

	for _, tc := range turbofishCases {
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
				t.Fatalf("the Kova parser refused a case that is inside the grammar it claims (%v), so this is the disambiguation regressing into a refusal\ncase: %s\nstderr:\n%s",
					err, tc.why, stderr.String())
			}

			compareParity(t, paritySplitLines(want), paritySplitLines(stdout.String()), 1)

			got := stdout.String()
			for _, s := range tc.want {
				if !strings.Contains(got, s) {
					t.Errorf("the dump has no %q; this case is the evidence that %s:\n%s", s, tc.why, got)
				}
			}
			for _, s := range tc.missing {
				if strings.Contains(got, s) {
					t.Errorf("the dump contains %q, so a bracket was read the wrong way; this case is the evidence that %s:\n%s", s, tc.why, got)
				}
			}
		})
	}
}
