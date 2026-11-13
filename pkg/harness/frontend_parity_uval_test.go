// The unsigned scalar field, end to end: the generated dumper prints
// IntLit.UVal through `dunum`, so a magnitude above i64::MAX reads as itself.
//
// cmd/astgen decides a mirrored field's printer from the field's Kova type, and
// frontdump's reflection prints a uint64 unsigned, so `scalarStyle` routes
// u8/u16/u32/u64/usize through dunum and leaves the signed spellings on dnum.
// TestScalarStyleSeparatesSignedFromUnsigned pins that choice, but it pins the
// generator, not the program: the two halves only meet in a dump, and a
// regenerated compiler/dump.kova that prints the field through dnum still
// satisfies the freshness guard (generator and committed file would agree on the
// wrong spelling). This test is where they meet -- the driver's own block for a
// fixture whose literal is u64::MAX, compared with stage-0's byte for byte.
//
// The fixture is tests/integration/test_array_annotated_unsigned.kova, for two
// reasons. Its `let d: [usize; 2] = [1, 18446744073709551615]` and
// `let q: [u64; 1] = [18446744073709551615]` put two over-i64 literals in the
// AST, and the whole file sits inside the parser's slice, so a divergence here
// is about the printer rather than about a construct the parser does not read.
// Its .expected holds the same two numbers, so one fixture ties the dump, the
// checker and the emitted program to a single spelling.
//
// The regression signature is one line wide and easy to overlook in a byte
// diff, so the test names it: dnum reads the field as int64 and prints
// `UVal: -1`. The over-i64 count is asserted on both sides too, because a
// fixture that stopped holding a large literal would still pass a byte diff and
// would then prove nothing.
package harness

import (
	"bytes"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kova/kova-compiler/pkg/frontdump"
)

// uvalFixture is the corpus file this test holds the dumper to, and uvalValue
// is the magnitude that does not fit an int64 -- the whole point of the field.
const (
	uvalFixture = "tests/integration/test_array_annotated_unsigned.kova"
	uvalValue   = "18446744073709551615"
	uvalLines   = 2 // the fixture writes the literal in `d` and in `q`
)

// TestFrontendParityDumpsLargeUValUnsigned proves the committed dumper renders
// a `uint64` field unsigned, in both emitting modes.
func TestFrontendParityDumpsLargeUValUnsigned(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)
	target := filepath.Join(root, uvalFixture)

	for _, mode := range []string{"both", "ast"} {
		t.Run(mode, func(t *testing.T) {
			want, err := frontdump.Block(mode, target)
			if err != nil {
				t.Fatalf("the reference front end cannot render %s: %v", uvalFixture, err)
			}
			// Stage-0 is the reference for the *spelling*, not only for the
			// bytes: if the fixture stopped holding an over-i64 literal, the
			// byte comparison below would still pass and prove nothing.
			if n := strings.Count(want, "UVal: "+uvalValue); n != uvalLines {
				t.Fatalf("%s: stage-0 renders %d `UVal: %s` lines, want %d; the fixture no longer holds the over-i64 literals this test exists for",
					uvalFixture, n, uvalValue, uvalLines)
			}
			if strings.Contains(want, "UVal: -1") {
				t.Fatalf("%s: stage-0 itself renders the magnitude as `UVal: -1`; the reference is no longer unsigned and this test cannot mean what it says", uvalFixture)
			}

			cmd := exec.Command(driver)
			cmd.Stdin = strings.NewReader("MODE " + mode + "\n" + target + "\n")
			cmd.Env = cleanEnv("KOVA_STD=" + filepath.Join(root, "std"))
			var stdout, stderr bytes.Buffer
			cmd.Stdout = &stdout
			cmd.Stderr = &stderr
			if err := cmd.Run(); err != nil {
				t.Fatalf("the Kova driver refused %s in MODE %s (%v)\nstderr:\n%s",
					uvalFixture, mode, err, stderr.String())
			}

			got := stdout.String()
			// The byte comparison is the contract; the two assertions after it
			// say which failure it was when it breaks.
			compareParity(t, paritySplitLines(want), paritySplitLines(got), 1)
			if strings.Contains(got, "UVal: -1") {
				t.Errorf("%s: the dumper printed u64::MAX as `UVal: -1`: the field is routed through dnum, so a magnitude above i64::MAX reads as negative; `scalarStyle` must map an unsigned mirror type to dunum and compiler/dump.kova must be regenerated from it",
					uvalFixture)
			}
			if n := strings.Count(got, "UVal: "+uvalValue); n != uvalLines {
				t.Errorf("%s: the driver renders %d `UVal: %s` lines, want %d",
					uvalFixture, n, uvalValue, uvalLines)
			}
		})
	}
}
