// Front-end parity, AST half: the first parser slice.
//
// compiler/PARITY.md defines the contract -- both sides print the same text for
// the same file, so parity is a byte diff -- and TestFrontendParityTokens holds
// the token half of it over the whole corpus. This file holds the *AST* half to
// the part of the grammar compiler/parser.kova actually implements today:
// a named, curated list of fixtures, each listed with the reason it is in the
// list, compared byte for byte through `MODE both` (tokens, then @AST) and
// through `MODE ast` (@AST alone).
//
// The list is curated rather than corpus-wide on purpose. The slice covers
// `fn`/`struct`/`use`/`mod`/`type`/`const`/`static` items, the primitive,
// named, reference, pointer, array and tuple types, the `let`/expression/
// `return`/`if`/`while`/assignment/block statements and the expression ladder
// through calls, field access, indexing and the unary operators; everything
// else (closures, f-string interpolation, comprehensions, `if let`, the array
// repeat form, byte strings, turbofish lists inside a pattern, and recovery
// diagnostics) is still refused with exit 2 naming PARITY.md. Running the whole corpus here would therefore be a
// test of the parser's unimplemented half; extending it to every fixture is the
// next parser goal, and this list is what has to keep passing meanwhile, so a
// regression in the slice fails one focused test instead of being lost in a
// corpus-wide refusal count.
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

// parityASTFixture is one corpus file plus the constructs that put it on the
// list, so a reader can see what the slice is being held to.
type parityASTFixture struct {
	Path string
	Why  string
}

// parityASTFixtures is the slice's proof. Every file here parses to the same
// AST stage-0 builds, byte for byte, in `MODE both` and in `MODE ast`.
var parityASTFixtures = []parityASTFixture{
	{"tests/integration/test_std_hello.kova",
		"the smallest program: `fn main` with an empty parameter list and a block body, and a call whose single argument is a string literal"},
	{"tests/integration/test_inline_mod_walk/app.kova",
		"`mod x;`, `use x::run;`, a declared return type (`-> i32`), an expression statement whose call has an argument, and `return 0;`"},
	{"tests/integration/test_walk_std_use/app.kova",
		"two `use` items bound from one module, and an `if` statement whose condition is a call"},
	{"tests/integration/test_shared_module_diamond/main.kova",
		"two `mod` declarations in the semicolon-free item form, and calls used as statements with no terminating semicolon"},
	{"tests/integration/test_enum_payload_xmod/main.kova",
		"`use` written after `mod` on one line (`mod shape use Shape`), the shorthand a single-item import takes"},
	{"tests/integration/use_tree_std/main.kova",
		"a grouped `use` with a path prefix: `use std::{io, string};` -- the one-level `{..}` form"},
	{"tests/integration/use_tree/facade.kova",
		"`pub use` with `as` aliases inside a group: `use nova::utils::{plus as increment, Widget as W};`"},
	{"tests/integration/test_inline_mod_shadow/main.kova",
		"nested qualified paths (`a::wrap::shout`), a value path (`a::wrap::N`) and several expression statements, each with a call and a `return 0`"},
	{"tests/integration/archetype_recursive.kova",
		"a `struct` item with typed named fields, including a field whose type is the struct itself"},
	{"tests/integration/test_static_owned_rejected.kova",
		"a `static` item with a type annotation and a string initializer, referenced from a body"},
	{"tests/integration/test_const_string_alias_not_constant.kova",
		"a `type` alias item plus a `pub const` with a type annotation and a literal initializer"},
	{"tests/acceptance/ergonomics_keyword_args/main.kova",
		"calls with named arguments (`describe(2, port: 443)`), which the call production has to accept as written"},
	{"tests/integration/test_trailing_return_string.kova",
		"a function whose declared return type is `String` and whose body's trailing expression is a string literal -- the block's trailing-expression position"},
	{"tests/integration/test_generic_ctor_angle_style.kova",
		"the `::<..>` spelling of explicit type arguments on a variant constructor: `Ok::<i32, String>(42)`, `Some::<i32>(7)` and the call-less unit constructor `None::<i32>` -- the list sits where a path segment would, so the path loop has to read it there"},
	{"tests/integration/test_generic_ctor_angle_style_nested.kova",
		"an angle list whose argument is itself generic (`Ok::<Option<i32>, String>(Some::<i32>(5))`): the inner `>` must close the inner list and leave the outer one open, and the arm it sits in has a `match` as its body"},
	{"tests/integration/test_generic_ctor_angle_style_arity.kova",
		"an angle list whose argument count is wrong: the front end still fills the same two AST fields, so the arity verdict is sema's and not the parser's"},
	{"tests/integration/test_generic_ctor_generic_fn.kova",
		"an angle list in non-`let` positions: as an argument to a generic function (`describe(Ok::<i32, String>(5))`), inside a nested call (`id(Err::<i32, String>(\"nope\"))`) and in an arm body"},
	{"tests/integration/test_generic_ctor_xmod/main.kova",
		"an angle list built in the importing module (`Ok::<i32, String>(7)`) alongside values built by the other module's own angle list"},
	{"tests/integration/test_generic_ctor_xmod/pair.kova",
		"the module side of the pair above -- a declaration file with no entry point, dumped on its own"},
	{"tests/acceptance/program1_generic_constructors_angle/main.kova",
		"the whole generic-constructor program written the angle way, end to end"},
	{"tests/acceptance/program1_generic_constructors_angle_arity.kova",
		"the angle spelling with a deliberately wrong argument count"},
	{"tests/integration/test_match_arm_block_if.kova",
		"a match arm whose body is a block finishing with an `if`: the arm's span ends at the *block's* end, not at the token the cursor sits on"},
	{"tests/integration/test_match_arm_block_if_no_value.kova",
		"the same arm shape with no value in the block's tail, so the arm span is the block's and the statement's separately"},
	{"tests/integration/test_io_eof_nested_match.kova",
		"an arm whose body *is* a `match`, which stage-0 synthesises a one-expression block around: the arm ends at the inner match's own end, not past its closing `}`"},
	{"tests/integration/test_byte_string_arg_as_str.kova",
		"a byte-string literal as a call argument -- `shout(b\"GET\")` -- which the slice refused until the ByteStringLit production landed, so the node kind, its three bytes and its span are held here now"},
	{"tests/integration/test_raw_and_byte_strings.kova",
		"every byte-string spelling the corpus writes in one file: `b\"GET / HTTP/1.1\\r\\n\"` with its escapes resolved, `b\"\\xFF\\x00\\x7F\"` keeping bytes no String can hold, and `br#\"\\x00\"#` resolving nothing at all"},
}

// TestFrontendParityASTFirstSlice compares the Kova parser's `MODE both` and
// `MODE ast` output
// against stage-0's for the curated list, byte for byte, and reports the first
// divergence with the file, the line inside its block and the construct.
//
// Both emitting modes are checked: `both` (tokens then @AST) and `ast` (@AST
// alone). They are separate code paths in the driver -- `ast` re-lexes for the
// record and then drops the protocol text -- and an @@FILE line that `both`
// writes but `ast` lost was invisible to the single-mode version of this test,
// which is why the modes are a table here rather than a constant.
func TestFrontendParityASTFirstSlice(t *testing.T) {
	for _, mode := range []string{"both", "ast"} {
		t.Run(mode, func(t *testing.T) { testASTFirstSliceInMode(t, mode) })
	}
}

func testASTFirstSliceInMode(t *testing.T, mode string) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	var want strings.Builder
	abs := make([]string, 0, len(parityASTFixtures))
	for _, f := range parityASTFixtures {
		if strings.TrimSpace(f.Why) == "" {
			t.Fatalf("fixture %s is listed without a reason; the list is meant to say what each file proves", f.Path)
		}
		p := filepath.Join(root, f.Path)
		if _, err := os.Stat(p); err != nil {
			t.Fatalf("curated fixture %s is missing: %v", f.Path, err)
		}
		block, err := frontdump.Block(mode, p)
		if err != nil {
			t.Fatalf("the reference front end cannot render %s: %v", f.Path, err)
		}
		want.WriteString(block)
		abs = append(abs, p)
	}

	cmd := exec.Command(driver)
	cmd.Stdin = strings.NewReader("MODE " + mode + "\n" + strings.Join(abs, "\n") + "\n")
	cmd.Env = cleanEnv("KOVA_STD=" + filepath.Join(root, "std"))
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("the Kova parser refused a fixture in the slice (%v)\nstderr:\n%s", err, stderr.String())
	}
	if strings.TrimSpace(stderr.String()) != "" {
		t.Fatalf("the Kova parser wrote to stderr on a clean run:\n%s", stderr.String())
	}

	compareParity(t, paritySplitLines(want.String()), paritySplitLines(stdout.String()), len(abs))
}

// TestFrontendParityRefusesOutsideSlice pins the other half of the contract's
// staged state: grammar the slice does not cover must be refused with exit 2
// naming compiler/PARITY.md and *no* block on stdout, so a partial AST can
// never diff clean against stage-0's full one.
//
// The fixture is one stage-0 parses happily, which is what makes the refusal
// meaningful: the driver is declining a file it could otherwise have printed
// half of. The guard has to name a construct the slice really does not cover, so
// it moves whenever a production lands: it named an enum with tuple-variant
// patterns until patterns were carried, then a closure, then the angle-bracket
// generic-argument spelling that `test_generic_ctor_angle_style` writes, then a
// **byte-string literal** -- `println(shout(b"GET"))` in
// `tests/integration/test_byte_string_arg_as_str.kova`, and now a
// **type-argument list in a pattern**: `Maybe::Just[i32](x)` in
// `tests/integration/test_turbofish_pattern.kova`. That last move is the rule
// working as intended: the byte-string production landed (goals #55 and #78),
// the file it named became one of the curated fixtures above, and this test
// failed on the *success* branch with a full dump on stdout rather than passing
// quietly.
//
// The closure fixture it named until the f-string landing was refused for the
// wrong reason, and this is the lesson worth keeping: `test_closure_basic.kova`
// also writes `println(f"result = {result}")`, so the driver was exiting 2 on the
// interpolation arm several tokens past the closure it was supposed to be
// declining. The test could not tell the two refusals apart, because a refusal
// is a refusal; it only failed when the f-string production landed and the file
// started parsing. A guard for "the slice does not cover X" therefore has to
// name a fixture whose *first* unparseable construct is X, which is a property
// of the fixture, not of the message.
func TestFrontendParityRefusesOutsideSlice(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)
	target := filepath.Join(root, "tests/integration/test_turbofish_pattern.kova")
	if _, err := os.Stat(target); err != nil {
		t.Fatalf("the refusal fixture is missing: %v", err)
	}
	for _, mode := range []string{"ast", "both"} {
		cmd := exec.Command(driver)
		cmd.Stdin = strings.NewReader("MODE " + mode + "\n" + target + "\n")
		var stdout, stderr bytes.Buffer
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr
		err := cmd.Run()
		if err == nil {
			t.Fatalf("MODE %s: expected a refusal for grammar outside the slice, got success\nstdout:\n%s", mode, stdout.String())
		}
		exitErr, ok := err.(*exec.ExitError)
		if !ok || exitErr.ExitCode() != 2 {
			t.Fatalf("MODE %s: a refusal must exit 2, got %v", mode, err)
		}
		if !strings.Contains(stderr.String(), "PARITY.md") {
			t.Fatalf("MODE %s: the refusal should point at compiler/PARITY.md, said:\n%s", mode, stderr.String())
		}
		if stdout.Len() != 0 {
			t.Fatalf("MODE %s: a refused file must print no block, printed:\n%s", mode, stdout.String())
		}
	}
}
