// Front-end parity, `Self::` path half: the head span of a qualified `Self`.
//
// `Self::make()` is an ordinary `Ident` whose path is the two segments
// ["Self", "make"], but stage-0 does not build it in its identifier arm. The
// `self`/`Self` keyword has its own primary arm (pkg/parser/parser_expressions.go,
// the `KwSelf, KwSelfType` case), and that arm constructs the node with
// `Base{S: tok.Span}` -- the head token alone. The identifier arm next to it
// uses `spanFrom(startTok)`, which runs to the start of the next unconsumed
// token, so the same textual path under a non-keyword head (`P::make`) covers
// the whole `P::make`.
//
// That difference is invisible in the node's shape and only a byte diff can
// show it, which is why this file pins both spellings side by side: the `Self`
// head must be exactly its own four bytes, and the `P` head must still be the
// whole path. A parser that "simplified" both to spanFrom would agree with
// itself and disagree with stage-0 on every `Self::` path in the corpus.
package harness

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/kova/kova-compiler/pkg/frontdump"
)

// selfAssocSource writes the two heads one under the other, inside an impl so
// `Self` is meaningful.
const selfAssocSource = `struct P { x: i32 }

impl P {
    fn make() -> Self { return P { x: 1 }; }
    fn demo() -> i32 {
        let a = Self::make();
        let b = P::make();
        return a.x + b.x;
    }
}
`

// spanFor renders the dump's span text for n bytes at offset off in src:
// `<line>:<col>-<line>:<col+n>@<off>-<off+n>`. The column is byte-based and
// 1-indexed, the rule pkg/source/source.go Resolve uses.
func spanFor(src string, off, n int) string {
	line := 1 + strings.Count(src[:off], "\n")
	lineStart := strings.LastIndex(src[:off], "\n") + 1
	col := off - lineStart + 1
	start := strconv.Itoa(line) + ":" + strconv.Itoa(col)
	end := strconv.Itoa(line) + ":" + strconv.Itoa(col+n)
	return start + "-" + end + "@" + strconv.Itoa(off) + "-" + strconv.Itoa(off+n)
}

// spanAt is spanFor for the first occurrence of text.
func spanAt(t *testing.T, src, text string) string {
	t.Helper()
	off := strings.Index(src, text)
	if off < 0 {
		t.Fatalf("%q is not in the fixture", text)
	}
	return spanFor(src, off, len(text))
}

// TestFrontendParitySelfAssocPath compares
// tests/integration/test_self_assoc_path.kova with stage-0 in both emitting
// modes and pins the span rule: a `Self::` path's Ident base is the `Self`
// token, not the path.
func TestFrontendParitySelfAssocPath(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)
	src := filepath.Join(root, "tests", "integration", "test_self_assoc_path.kova")
	if _, err := os.Stat(src); err != nil {
		t.Fatalf("the fixture the goal names is missing: %v", err)
	}

	for _, mode := range []string{"both", "ast"} {
		mode := mode
		t.Run(mode, func(t *testing.T) {
			want, err := frontdump.Block(mode, src)
			if err != nil {
				t.Fatalf("the reference front end cannot render %s: %v", src, err)
			}
			got := runModeDriver(t, driver, root, mode, src)
			compareParity(t, paritySplitLines(want), paritySplitLines(got), 1)
		})
	}

	// The shape, read from the `MODE both` dump: each `Self::` head is a
	// two-segment path whose base is the four bytes of `Self`, not the path.
	got := runModeDriver(t, driver, root, "both", src)
	text, err := os.ReadFile(src)
	if err != nil {
		t.Fatalf("reading %s: %v", src, err)
	}
	for _, head := range []string{"Self::make()", "Self::makeWith(2)"} {
		// The fixture also writes the head in its comment at the top of the
		// file, so every occurrence is considered: the code one must be in
		// the dump with the `Self` token's span, and none of them may be
		// there as the whole path.
		found := false
		for from := 0; from < len(text); {
			off := strings.Index(string(text)[from:], head)
			if off < 0 {
				break
			}
			off += from
			from = off + 1
			// "Self" is the head's first segment, so its span is the first
			// four bytes at the head's offset.
			if strings.Contains(got, spanFor(string(text), off, len("Self"))) {
				found = true
			}
			if whole := spanFor(string(text), off, len(head)); strings.Contains(got, whole) {
				t.Errorf("the dump has `%s`, the whole `%s` path, for the Ident base; that is the identifier arm's spanFrom rule, not stage-0's Self arm:\n%s",
					whole, head, got)
			}
		}
		if !found {
			t.Errorf("no `%s` occurrence is dumped with the `Self` token's own span; stage-0 builds that Ident with tok.Span:\n%s",
				head, got)
		}
	}
	if !strings.Contains(got, `Path: [2]`) {
		t.Errorf("the Self:: heads are no two-segment paths any more:\n%s", got)
	}
}

// TestFrontendParitySelfAssocHeadSpanContrast pins the rule on a synthetic
// program where the two heads are one line apart: `Self::make` covers four
// bytes, `P::make` covers the whole path. It is the same assertion the corpus
// fixture makes, but the contrast is in one file, so a change that made every
// path span short (or long) fails here with both spellings in the message.
func TestFrontendParitySelfAssocHeadSpanContrast(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)
	src := filepath.Join(t.TempDir(), "self_head_contrast.kova")
	if err := os.WriteFile(src, []byte(selfAssocSource), 0o644); err != nil {
		t.Fatalf("writing the fixture failed: %v", err)
	}

	want, err := frontdump.Block("both", src)
	if err != nil {
		t.Fatalf("the reference front end cannot render the contrast program: %v", err)
	}
	got := runModeDriver(t, driver, root, "both", src)
	compareParity(t, paritySplitLines(want), paritySplitLines(got), 1)

	selfOff := strings.Index(selfAssocSource, "Self::make")
	if selfOff < 0 {
		t.Fatalf("`Self::make` is not in the contrast program")
	}
	selfSpan := spanFor(selfAssocSource, selfOff, len("Self"))
	plainSpan := spanAt(t, selfAssocSource, "P::make")
	if !strings.Contains(got, selfSpan) {
		t.Errorf("the dump has no `%s`: the `Self` head must be its own token's span", selfSpan)
	}
	if !strings.Contains(got, plainSpan) {
		t.Errorf("the dump has no `%s`: a non-keyword head keeps spanFrom's whole-path span", plainSpan)
	}
}

// runModeDriver runs one file through the Kova driver in the given mode and
// returns its stdout, failing on a refusal or on any stderr text -- the driver
// writes none on a clean run.
func runModeDriver(t *testing.T, driver, root, mode, src string) string {
	t.Helper()
	cmd := exec.Command(driver)
	cmd.Stdin = strings.NewReader("MODE " + mode + "\n" + src + "\n")
	cmd.Env = cleanEnv("KOVA_STD=" + filepath.Join(root, "std"))
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("the Kova parser refused a case inside the grammar it claims (%v)\nstderr:\n%s", err, stderr.String())
	}
	if strings.TrimSpace(stderr.String()) != "" {
		t.Fatalf("the Kova parser wrote to stderr on a clean run:\n%s", stderr.String())
	}
	return stdout.String()
}
