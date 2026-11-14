// Front-end parity, repeated-dump half: one driver process, the same file more
// than once, every block stage-0's.
//
// Every other parity test in this package feeds a path once, so a dump that is
// wrong because the driver *reused* memory is visible only if that memory
// happened to matter on that one cold parse. That is how the wrong-node
// substitution lived through the whole parser port:
// `tests/acceptance/ergonomics_slicing/main.kova` dumped the `Ident` of a
// `Vec::new[i32]` written thirty lines later in the slot of the `X` of an
// `ExprStmt` for `println(head)`, and
// `tests/integration/test_compound_assign_deref.kova` dumped the `FieldExpr` for
// `(*h).len` in the slot of the `CallExpr` for `println((*h).magic as i64)` two
// statements earlier. Both nodes were well-formed and re-synchronised on the
// next line, so nothing but a byte diff against stage-0 could see them.
//
// The cause is in the runtime, not in the parser: `gc_alloc`
// (std/runtime/gc.kova) returned uninitialised `malloc` memory while
// `gc_child_count` walks a strided payload by *capacity* (`size / stride`, since
// the buffer object carries no length), so `gc_free_object` released the stale
// pointers sitting in element slots the program had never written. Those
// spurious releases decremented the count of whatever live object lived at that
// address, freed it early, and a later allocation handed the same bytes to
// another `Vec` - which is why neither AddressSanitizer (the bytes read belong
// to a live object) nor a warm re-parse could attribute the defect. Zeroing the
// block `gc_alloc` hands out makes every unwritten slot read null, which the
// child walk skips.
//
// The same defect is why two fixtures used to flap between runs rather than dump
// one wrong thing, so this file pins both halves:
//
//   - it feeds one path parityRepeatRuns times to one driver process, so blocks
//     two and three are *warm* parses, and requires every one of them to be
//     stage-0's block byte for byte;
//   - it requires the blocks to be equal to each other, which is the property
//     the flapping fixtures violated even when each block was well framed.
//
// The reduced programs in this list exist because they show the same defect in
// 13 and 14 lines instead of 1 500: the first is the slice/`Vec::new` shape the
// slicing fixture was cut down to, the second the pointer-store shape the
// compound-assign fixture was cut down to.
//
// Measured load-bearing, and measured *not* load-bearing in the same way, which
// is why the numbers below are per case rather than one sentence for the file.
// Two drivers were built from one compiler against two std trees that differ in
// exactly one file - `std_wt` is the working tree, `std_head` is the working tree
// with `git show HEAD:std/runtime/gc.kova` (the `malloc` version) written over
// it - and each case's path was fed parityRepeatRuns times to one process, every
// block compared byte for byte against `frontdump`'s block for the same path.
// One trial says little about a flapping fixture, so each trial was repeated
// eight times per session and the session four times; a trial's entry is one
// letter per block, `T` when that block is stage-0's:
//
//	case                   std_head (malloc gc.kova)                std_wt (zeroed)
//	slicing_reducer        F F F  every trial, 4 sessions x 8      T T T  8 of 8
//	pointer_slot_reducer   F F F  every trial, 4 sessions x 8      T T T  8 of 8
//	ergonomics_slicing     F F F  every trial, 4 sessions x 8      T T T  8 of 8
//	compound_assign_deref  F F F  every trial, 4 sessions x 8      T T T  8 of 8
//	vec_algorithms         flapped, 6 to 8 of 8 trials differed    T T T  8 of 8
//	program2_user_enums    flapped, 3 to 5 of 8 trials differed    T T T  8 of 8
//
// Which pattern a flapping case produces is not a function of the source. Across
// those four sessions `vec_algorithms` produced `F T T`, `F T F`, `T T F`,
// `T F F`, `F F T`, `F F F` and `T T T`, and `program2_user_enums` produced
// `F T T` and `T T T`, and the per-pattern counts moved in every session (7/8,
// 6/8, 8/8 and 7/8 of the trials differing for the first; 4/8, 3/8, 4/8 and 4/8
// for the second). So the two facts that repeat about a flapper are that some
// block differed and that some block agreed - never a count.
//
// The four deterministic cases are what this file's claim rests on: they dump a
// node built later in the file in an earlier slot in *every* repetition, so on
// the malloc tree this test fails on every trial for those four and passes on the
// tree that zeroes the allocation. The two flapping fixtures are not monotone -
// their first block is right on some runs and wrong on others, and in the same
// process their blocks need not even equal one another (that is the `F T T`
// rows, where block 1 differs from blocks 2 and 3) - so on the malloc tree this
// test fails on most trials but never on all of them (6 to 8 of 8 for
// `vec_algorithms`, 3 to 5 of 8 for `program2_user_enums`) and passes on the
// rest. Reporting "every case diverges in every repetition" would have been the
// one sentence the runs do not support, and reporting the flap as such is also
// why the test compares the blocks to each other and not only to stage-0.
//
// The flap is clearest across processes, where every run starts from nothing:
// eight separate single-path runs under `std_head` gave 5 or 6 distinct dumps for
// `tests/integration/test_vec_algorithms.kova`, 3 or 4 of the eight equal to
// stage-0's `968adeeb...`, and 4 to 8 distinct dumps for
// `tests/acceptance/program2_user_enums/main.kova`, 1 to 5 of the eight equal to
// stage-0's `01c7b155...` (ranges over those four sessions; one session's counts
// do not repeat), while the same eight runs under `std_wt` produced stage-0's
// dump 8 of 8 for both. So zeroing the allocation is load-bearing for all six
// cases, but it is only *monotonically* observable on four of them, and this file
// therefore pins the four by requiring stage-0's block and the two flappers by
// requiring the blocks to agree with each other as well.
//
// Reproduce the table with one compiler and two std trees (pass KOVA_STD absolute
// paths: a KOVA_STD that does not exist silently falls back to this repository's
// `std`, which would measure the working tree twice):
//
//	cd "$(git rev-parse --show-toplevel)"
//	go build -buildvcs=false -o "$TMPDIR/kova" ./cmd/kova
//	go build -buildvcs=false -o "$TMPDIR/frontdump" ./cmd/frontdump
//	cp -r std "$TMPDIR/std_wt"; cp -r std "$TMPDIR/std_head"
//	git show HEAD:std/runtime/gc.kova > "$TMPDIR/std_head/runtime/gc.kova"
//	for t in std_wt std_head; do
//	  KOVA_STD="$TMPDIR/$t" "$TMPDIR/kova" build compiler/main.kova -o "$TMPDIR/kfront_$t"
//	done
//	f=$PWD/tests/integration/test_vec_algorithms.kova
//	printf 'MODE both\n%s\n' "$f" | "$TMPDIR/frontdump" > "$TMPDIR/ref.block"
//	for i in 1 2 3; do echo "$f"; done |
//	  sed '1i MODE both' | "$TMPDIR/kfront_std_head" > "$TMPDIR/head.blocks"
//
// then split `head.blocks` on `@@END` and `cmp` each block with `ref.block`.
//
// This is still the only test in this package that would have caught the class
// from the *runtime* side, because every other parity test builds its driver once
// and parses each file once.
package harness

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kova/kova-compiler/pkg/frontdump"
)

// parityRepeatRuns is how many times one path is fed to one driver process. One
// run would repeat the other parity tests; two is the smallest number that
// compares a cold parse with a warm one; three leaves a warm block that was
// produced after the first reuse rather than by it.
const parityRepeatRuns = 3

// repeatDumpCase is one file parsed parityRepeatRuns times in one process.
type repeatDumpCase struct {
	name string
	// why says what this case is the evidence for.
	why string
	// rel is a repository-relative fixture; src, when set, is written to a
	// temporary file instead, so a reduced program does not join the corpus the
	// other parity counts are measured over.
	rel string
	src string
}

var repeatDumpCases = []repeatDumpCase{
	{
		name: "slicing_reducer",
		why: "the 13-line cut-down of `ergonomics_slicing/main.kova` that put the " +
			"`Ident` of a later `Vec::new[i32]` in the slot of the `CallExpr` for " +
			"`println(head)`",
		src: `fn main() -> i32 {
    let payload = "header|1,2,3;4,5;6"
    let head = payload[..6]
    let body = after_separator(payload, 6)
    println(head)
    println(byte_len(body))
    println(total(samples[0..=1]))
    let everyOther = 0
    for i in 0..6..2 { }
    println(everyOther)
    let grown = Vec::new[i32]()
}
`,
	},
	{
		name: "pointer_slot_reducer",
		why: "the 14-line cut-down of `test_compound_assign_deref.kova` that put the " +
			"`FieldExpr` for `(*h).len` in the slot of the `CallExpr` for " +
			"`println((*h).magic as i64)`",
		src: `struct Header {
}

fn main() {
    let p: *u8 = malloc(16)
    *p = 65u8
    *p += 1u8
    println((*p) as i32)
    let h: *Header = p as *Header
    (*h).magic = 1u32
    (*h).magic += 41u32
    println((*h).magic as i64)
    (*h).len += 2u32
    println((*h).len as i64)
}
`,
	},
	{
		name: "ergonomics_slicing",
		why: "the corpus fixture whose `ExprStmt` slot read a `Vec::new[i32]` Ident " +
			"written thirty lines later (goal #87 diagnosed it, goal #99 fixed it)",
		rel: "tests/acceptance/ergonomics_slicing/main.kova",
	},
	{
		name: "compound_assign_deref",
		why: "the corpus fixture whose `println((*h).magic as i64)` slot read the " +
			"`(*h).len` field access written on the next line",
		rel: "tests/integration/test_compound_assign_deref.kova",
	},
	{
		name: "vec_algorithms",
		why: "the fixture that flapped between runs (a `Method: \"get\"` becoming " +
			"`\"acc\"`, an `Op: \"==\"` becoming `\"ac\"`) rather than dumping one wrong " +
			"node; here the run-to-run half is what is pinned",
		rel: "tests/integration/test_vec_algorithms.kova",
	},
	{
		name: "program2_user_enums",
		why: "the second flapping fixture: eight separate runs produced five distinct " +
			"dumps before the allocation was zeroed",
		rel: "tests/acceptance/program2_user_enums/main.kova",
	},
}

// TestFrontendParityRepeatDump parses each case parityRepeatRuns times inside one
// driver process and requires all three blocks to be identical to each other and
// to stage-0's.
func TestFrontendParityRepeatDump(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)
	dir := t.TempDir()

	for _, tc := range repeatDumpCases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			path := ""
			switch {
			case tc.src != "":
				path = filepath.Join(dir, tc.name+".kova")
				if err := os.WriteFile(path, []byte(tc.src), 0o644); err != nil {
					t.Fatalf("writing the reduced program failed: %v", err)
				}
			case tc.rel != "":
				path = filepath.Join(root, tc.rel)
			default:
				t.Fatalf("case %q names neither a fixture nor a program", tc.name)
			}

			want, err := frontdump.Block("both", path)
			if err != nil {
				t.Fatalf("the reference front end cannot render %s: %v", path, err)
			}
			wantLines := paritySplitLines(want)

			// The same path, in one process, in one stream: block i+1 is parsed
			// with the lexer's and the parser's statics already populated by
			// blocks 1..i.
			paths := make([]string, parityRepeatRuns)
			for i := range paths {
				paths[i] = path
			}
			stdout, stderr, err := runParityRound(t, driver, root, paths)
			if err != nil {
				t.Fatalf("the driver refused or died on %s, which it claims (%v)\nstderr:\n%s",
					tc.name, err, stderr)
			}
			if strings.TrimSpace(stderr) != "" {
				t.Fatalf("the driver wrote to stderr on a clean file:\n%s", stderr)
			}

			blocks := splitParityBlocks(t, stdout)
			if len(blocks) != parityRepeatRuns {
				t.Fatalf("%d blocks for %d runs of %s: the comparison would be over the wrong files",
					len(blocks), parityRepeatRuns, tc.name)
			}
			for i, block := range blocks {
				if header := block[0]; header != "@@FILE "+path {
					t.Fatalf("run %d's block belongs to %q, not to %s: the driver and this test disagree on the stream's order",
						i+1, header, tc.name)
				}
			}

			// Run-to-run first: it is the only check that separates "this dump is
			// wrong" from "this dump is wrong *differently* every time", and the
			// flapping fixtures were the second shape.
			for i := 1; i < len(blocks); i++ {
				if linesEqual(blocks[0], blocks[i]) {
					continue
				}
				line, first, other := repeatDumpFirstDiff(blocks[0], blocks[i])
				t.Fatalf("run %d of %s differs from run 1 in the same process, so the dump is not a "+
					"function of the source (line %d of the block)\n  run 1: %q\n  run %d: %q\n  this case is the evidence that %s",
					i+1, tc.name, line, first, i+1, other, tc.why)
			}

			// Then stage-0: a warm parse that is stable is not the same thing as a
			// warm parse that is right.
			for i, block := range blocks {
				if linesEqual(wantLines, block) {
					continue
				}
				t.Errorf("run %d of %d of %s is not stage-0's block; this case is the evidence that %s",
					i+1, parityRepeatRuns, tc.name, tc.why)
				compareParity(t, wantLines, block, 1)
			}
		})
	}
}

// repeatDumpFirstDiff names the first line two blocks of one file disagree on, so
// a flap is reported by the line that moved rather than as "the blocks differ".
// It returns a 1-based line number, the line from a, and the line from b; when
// one block is a prefix of the other the missing line is spelled out.
func repeatDumpFirstDiff(a, b []string) (int, string, string) {
	for i := 0; i < len(a) && i < len(b); i++ {
		if a[i] != b[i] {
			return i + 1, a[i], b[i]
		}
	}
	if len(a) == len(b) {
		return 0, "", ""
	}
	if len(a) > len(b) {
		return len(b) + 1, a[len(b)], fmt.Sprintf("<nothing: the block ends after %d lines>", len(b))
	}
	return len(a) + 1, fmt.Sprintf("<nothing: the block ends after %d lines>", len(a)), b[len(a)]
}
