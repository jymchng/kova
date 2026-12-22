// The @DIAG half of an integer literal that overflows u64, end to end.
//
// pkg/parser parses a literal's magnitude with strconv.ParseUint, which on a
// range error returns math.MaxUint64 *and* an error: the node keeps the
// saturated value (so UVal is u64::MAX and Big is true), and the error becomes
// one E-PARSE-022 line in the @DIAG section. The Kova front end used to compute
// the magnitude with a wrapping u64 product and print no diagnostic at all, so
// 18446744073709551616 dumped UVal 0 / Big false and its block ended at an empty
// @DIAG - a divergence in three places at once.
//
// This test is what pins the fixed behaviour: the whole block against stage-0,
// then the three lines that were wrong by name, so a regression says which one
// it was instead of only "outputs differ". tests/integration/
// test_int_lit_u64_overflow.kova is the fixture, and it was listed in
// testdata/parity_corpus_divergences.txt until this test's change.
package harness

import (
	"bytes"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kova/kova-compiler/pkg/frontdump"
)

const (
	// u64OverflowFixture is the corpus file: one literal, one past u64::MAX.
	u64OverflowFixture = "tests/integration/test_int_lit_u64_overflow.kova"

	// The three lines that carry the fix. UVal is the saturated magnitude
	// ParseUint returns on overflow, Big says Value cannot hold it, and the
	// diagnostic is stage-0's, span included (the literal token's own).
	u64OverflowUVal = "UVal: 18446744073709551615"
	u64OverflowBig  = "Big: true"
	u64OverflowSpan = "S: 9:18-9:38@410-430"
	u64OverflowDiag = `d E-PARSE-022 9:18-9:38@410-430 "integer literal 18446744073709551616 is out of range for u64"`
)

// TestFrontendParityU64OverflowLiteral proves the overflowing literal dumps and
// diagnoses the way stage-0 does.
func TestFrontendParityU64OverflowLiteral(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)
	target := filepath.Join(root, u64OverflowFixture)

	want, err := frontdump.Block("both", target)
	if err != nil {
		t.Fatalf("the reference front end cannot render %s: %v", u64OverflowFixture, err)
	}
	// Stage-0 is the reference for the *spelling*, not only the bytes: if the
	// fixture stopped holding an overflowing literal, the byte comparison below
	// would still pass and prove nothing.
	for _, line := range []string{u64OverflowUVal, u64OverflowBig, u64OverflowSpan, u64OverflowDiag} {
		if n := strings.Count(want, line+"\n"); n != 1 {
			t.Fatalf("%s: stage-0 renders %d %q lines, want 1; the fixture no longer holds the overflowing literal this test exists for",
				u64OverflowFixture, n, line)
		}
	}

	cmd := exec.Command(driver)
	cmd.Stdin = strings.NewReader("MODE both\n" + target + "\n")
	cmd.Env = cleanEnv("KOVA_STD=" + filepath.Join(root, "std"))
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("the Kova driver refused %s in MODE both (%v)\nstderr:\n%s", u64OverflowFixture, err, stderr.String())
	}

	got := stdout.String()
	// The byte comparison is the contract; the assertions after it name the
	// failure when it breaks.
	compareParity(t, paritySplitLines(want), paritySplitLines(got), 1)
	if strings.Contains(got, "UVal: 0\n") {
		t.Errorf("%s: the dump prints `UVal: 0` for 18446744073709551616: the magnitude wrapped instead of saturating at u64::MAX, which is what strconv.ParseUint returns on a range error", u64OverflowFixture)
	}
	if n := strings.Count(got, u64OverflowBig+"\n"); n != 1 {
		t.Errorf("%s: the dump holds %d %q lines, want 1; Big marks a magnitude Value cannot hold", u64OverflowFixture, n, u64OverflowBig)
	}
	if n := strings.Count(got, u64OverflowSpan+"\n"); n != 1 {
		t.Errorf("%s: the dump holds %d %q lines, want 1; the literal's span is its token's", u64OverflowFixture, n, u64OverflowSpan)
	}
	if n := strings.Count(got, u64OverflowDiag+"\n"); n != 1 {
		t.Errorf("%s: the @DIAG section holds %d %q lines, want 1; a magnitude no Kova integer type can hold is E-PARSE-022 at the literal", u64OverflowFixture, n, u64OverflowDiag)
	}
}
