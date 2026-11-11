// Front-end parity: stage-0's front end against the Kova-written one.
//
// compiler/PARITY.md defines the contract -- both sides print the same text for
// the same file, so parity is a byte diff -- and this file is the test that
// contract exists for. It runs `./frontdump`'s library side (the reference,
// in-process, so a failure here is not an exec problem) and the Kova driver
// (compiler/main.kova, built with the compiler under test) over *every* .kova
// file in tests/integration and tests/acceptance, and fails on the first
// divergence with the file, the line and the construct.
//
// Two staged facts are pinned rather than assumed:
//
//   - What is implemented today is the token half of the contract. The driver
//     refuses `MODE ast` with a message naming PARITY.md instead of printing an
//     empty block that would diff clean against nothing, and
//     TestFrontendParityRefusesUnimplementedASTMode holds it to that.
//   - The reference side has to be able to render the corpus at all.
//     TestFrontendParityReferenceCoversCorpus dumps every fixture through
//     pkg/frontdump; before this goal it panicked on 33 of the 849 files
//     (`unhandled field kind float64 in Value of FloatLit`), which would have
//     made a "parity" run pass by never reaching the files it could not print.
package harness

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/kova/kova-compiler/pkg/frontdump"
)

// parityDriverPath is the Kova side of the protocol.
const parityDriverPath = "compiler/main.kova"

// parityFixtureRoots are the two directories the contract names.
var parityFixtureRoots = []string{"tests/integration", "tests/acceptance"}

// parityCorpus lists every .kova *file* under the fixture roots, repo-relative
// and sorted so both sides see the same order.
//
// Directories are skipped on purpose: tests/integration/test_module_read_error
// holds a directory named child.kova, and feeding it to either side turns a
// corpus sweep into "read child.kova: is a directory".
func parityCorpus(t *testing.T, root string) []string {
	t.Helper()
	var out []string
	for _, rel := range parityFixtureRoots {
		dir := filepath.Join(root, rel)
		err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() || !strings.HasSuffix(path, ".kova") {
				return nil
			}
			rel, relErr := filepath.Rel(root, path)
			if relErr != nil {
				return relErr
			}
			out = append(out, rel)
			return nil
		})
		if err != nil {
			t.Fatalf("walk %s: %v", rel, err)
		}
	}
	sort.Strings(out)
	if len(out) == 0 {
		t.Fatalf("no .kova files under %s: the parity sweep would pass vacuously", strings.Join(parityFixtureRoots, ", "))
	}
	return out
}

// frontendDriver builds the Kova CLI (as `make build` does) and then the Kova
// front-end driver with it, returning the driver's path.
func frontendDriver(t *testing.T) string {
	t.Helper()
	requireTool(t, "go", "gcc", "llc-19")
	if testing.Short() {
		t.Skip("front-end parity builds the CLI and the driver; skipped in -short mode")
	}
	root := repoRoot(t)
	bin := filepath.Join(t.TempDir(), "kova")
	buildCLI(t, bin, true)

	src := filepath.Join(root, parityDriverPath)
	if _, err := os.Stat(src); err != nil {
		t.Fatalf("driver %s is missing: %v", parityDriverPath, err)
	}
	driver := filepath.Join(t.TempDir(), "kfront")
	out, err := runIn(t, t.TempDir(), cleanEnv("KOVA_STD="), bin, "build", src, "-o", driver)
	if err != nil {
		t.Fatalf("building %s failed: %v\n%s", parityDriverPath, err, out)
	}
	return driver
}

// parityInput is the stdin both sides read: the mode, then one path per line.
func parityInput(corpus []string) string {
	var b strings.Builder
	b.WriteString("MODE tokens\n")
	for _, p := range corpus {
		b.WriteString(p)
		b.WriteString("\n")
	}
	return b.String()
}

// paritySplitLines keeps the trailing newline out of the comparison so the last
// line of a block cannot differ only by where the file ends.
func paritySplitLines(s string) []string {
	if s == "" {
		return nil
	}
	s = strings.TrimSuffix(s, "\n")
	return strings.Split(s, "\n")
}

// TestFrontendParityTokens is the goal's test: stage-0 and the Kova lexer agree
// on every token of every fixture, byte for byte.
func TestFrontendParityTokens(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)
	corpus := parityCorpus(t, root)
	if len(corpus) < 800 {
		t.Fatalf("corpus shrank to %d files; the parity sweep is meant to cover the whole fixture tree", len(corpus))
	}

	// Stage-0's answer, produced in-process from the same package the frontdump
	// command is built from.
	var want strings.Builder
	for i, rel := range corpus {
		abs := filepath.Join(root, rel)
		block, err := frontdump.Block("tokens", abs)
		if err != nil {
			t.Fatalf("reference front end cannot render %s (%d/%d): %v", rel, i+1, len(corpus), err)
		}
		want.WriteString(block)
	}

	// The Kova front end's answer, from the driver built with the compiler under
	// test. Absolute paths go in so both sides print the same @@FILE line.
	abs := make([]string, len(corpus))
	for i, rel := range corpus {
		abs[i] = filepath.Join(root, rel)
	}
	cmd := exec.Command(driver)
	cmd.Stdin = strings.NewReader(parityInput(abs))
	cmd.Env = cleanEnv("KOVA_STD=" + filepath.Join(root, "std"))
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("the Kova front end failed on the corpus: %v\nstderr:\n%s", err, stderr.String())
	}
	if strings.TrimSpace(stderr.String()) != "" {
		t.Fatalf("the Kova front end wrote to stderr on a clean corpus:\n%s", stderr.String())
	}

	compareParity(t, paritySplitLines(want.String()), paritySplitLines(stdout.String()), len(corpus))
}

// compareParity reports the first divergence in protocol order, naming the file,
// the line inside that file's block and the token (its kind and span) so the
// failure says where to look instead of "outputs differ".
func compareParity(t *testing.T, want, got []string, files int) {
	t.Helper()
	limit := len(want)
	if len(got) < limit {
		limit = len(got)
	}
	for i := 0; i < limit; i++ {
		if want[i] == got[i] {
			continue
		}
		file, bodyLine := parityBlockOf(want, i)
		t.Fatalf("stage-1 diverges from stage-0\n  file:     %s\n  line:     %d of that file's block\n  construct: %s\n  stage-0:  %q\n  stage-1:  %q",
			file, bodyLine, parityConstruct(want[i]), want[i], got[i])
	}
	if len(want) == len(got) {
		return
	}
	file, bodyLine := parityBlockOf(want, limit)
	short, other := "stage-1", "stage-0"
	shortLines, otherLines := got, want
	if len(got) > len(want) {
		short, other = "stage-0", "stage-1"
		shortLines, otherLines = want, got
	}
	t.Fatalf("%s stops after %d lines, %s has %d: the streams differ from line %d on\n  file: %s\n  line: %d of that file's block\n  %s has nothing; %s has %q",
		short, len(shortLines), other, len(otherLines), limit, file, bodyLine, short, other, otherLines[limit])
}

// parityBlockOf finds the @@FILE header that owns line i and how far into that
// block it is, counting from the header.
func parityBlockOf(lines []string, i int) (string, int) {
	if i >= len(lines) {
		i = len(lines) - 1
	}
	for j := i; j >= 0; j-- {
		if strings.HasPrefix(lines[j], "@@FILE ") {
			return strings.TrimPrefix(lines[j], "@@FILE "), i - j + 1
		}
	}
	return "<before the first @@FILE header>", i + 1
}

// parityConstruct describes a token line: `t <span> <KIND> "<value>"` becomes
// `IDENT at 3:5-3:9`. It never fails; an unexpected line is described as it is,
// which is the most useful thing to print when the format itself diverged.
func parityConstruct(line string) string {
	fields := strings.SplitN(line, " ", 4)
	if len(fields) < 3 || fields[0] != "t" {
		return "a non-token line"
	}
	return fmt.Sprintf("%s at %s", fields[2], fields[1])
}

// TestFrontendParityReferenceCoversCorpus is the guard for the other half of
// every parity failure: if stage-0 cannot dump a file, a "both sides agree" run
// would either stop early or (worse) skip it. It renders every fixture through
// pkg/frontdump in all three modes and names the file when one cannot be
// rendered.
func TestFrontendParityReferenceCoversCorpus(t *testing.T) {
	root := repoRoot(t)
	corpus := parityCorpus(t, root)
	for _, mode := range []string{"tokens", "ast", "both"} {
		for _, rel := range corpus {
			block, err := frontdump.Block(mode, filepath.Join(root, rel))
			if err != nil {
				t.Fatalf("mode %s: the reference front end cannot render %s: %v", mode, rel, err)
			}
			if !strings.HasPrefix(block, "@@FILE ") || !strings.HasSuffix(block, "@@END\n") {
				t.Fatalf("mode %s: the block for %s is not framed by @@FILE/@@END", mode, rel)
			}
		}
	}
}

// TestFrontendParityRefusesUnimplementedASTMode pins the staged state: the
// parser half of the contract is not written yet, and the driver has to say so
// (with a non-zero status) rather than emit an empty @AST section that a diff
// would call agreement.
func TestFrontendParityRefusesUnimplementedASTMode(t *testing.T) {
	driver := frontendDriver(t)
	for _, mode := range []string{"ast", "both"} {
		cmd := exec.Command(driver)
		cmd.Stdin = strings.NewReader("MODE " + mode + "\ncompiler/lexer.kova\n")
		var stdout, stderr bytes.Buffer
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr
		err := cmd.Run()
		if err == nil {
			t.Fatalf("MODE %s: expected a refusal before the parser exists, got success\nstdout:\n%s", mode, stdout.String())
		}
		if !strings.Contains(stderr.String(), "PARITY.md") {
			t.Fatalf("MODE %s: the refusal should point at compiler/PARITY.md, said:\n%s", mode, stderr.String())
		}
		if stdout.Len() != 0 {
			t.Fatalf("MODE %s: a refused mode must print no block, printed:\n%s", mode, stdout.String())
		}
	}
}
