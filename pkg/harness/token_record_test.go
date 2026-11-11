// The recorded token stream against the printed one.
//
// compiler/lexer.kova now keeps, for every token it emits, a record
// (token_index -> kind id, sl, sc, so, el, ec, eo) that compiler/parser.kova
// walks instead of re-lexing. A record is a second description of the same
// tokens, which is exactly the shape of thing that drifts: a kind id looked up
// before the kind is known, a span read before resolve() moved, an off-by-one in
// the slot layout, and the parser silently sees something the printer never
// wrote.
//
// compiler/tokdump.kova prints the record and nothing else: it lexes each path,
// discards the protocol text, and rebuilds `t <span> <KIND>` from the accessors.
// This test compares those lines against stage-0's token lines for every fixture
// in the corpus, so the record is held to the same bytes as the printed stream
// rather than to its own expectations. Token values are not compared: the record
// holds kinds and spans, and the parser reads text by slicing the source at a
// token's offsets.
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

// tokenRecordDriverPath is the program that prints the recorded stream.
const tokenRecordDriverPath = "compiler/tokdump.kova"

// tokenRecordDriver builds the Kova CLI and then compiler/tokdump.kova with it.
func tokenRecordDriver(t *testing.T) string {
	t.Helper()
	requireTool(t, "go", "gcc", "llc-19")
	if testing.Short() {
		t.Skip("the token-record comparison builds the CLI and the driver; skipped in -short mode")
	}
	root := repoRoot(t)
	bin := filepath.Join(t.TempDir(), "kova")
	buildCLI(t, bin, true)

	src := filepath.Join(root, tokenRecordDriverPath)
	if _, err := os.Stat(src); err != nil {
		t.Fatalf("driver %s is missing: %v", tokenRecordDriverPath, err)
	}
	driver := filepath.Join(t.TempDir(), "tokdump")
	out, err := runIn(t, t.TempDir(), cleanEnv("KOVA_STD="), bin, "build", src, "-o", driver)
	if err != nil {
		t.Fatalf("building %s failed: %v\n%s", tokenRecordDriverPath, err, out)
	}
	return driver
}

// tokenRecordLines keeps only `t <span> <KIND>` from a stage-0 token block: the
// value a stage-0 line carries is not part of the record, and the framing lines
// belong to the protocol, not to the token stream.
func tokenRecordLines(block string) []string {
	var out []string
	for _, line := range strings.Split(block, "\n") {
		if !strings.HasPrefix(line, "t ") {
			continue
		}
		fields := strings.SplitN(line, " ", 4)
		if len(fields) < 3 {
			// A malformed line is kept as it is: the comparison then fails on
			// it instead of dropping the one line that shows the problem.
			out = append(out, line)
			continue
		}
		out = append(out, fields[0]+" "+fields[1]+" "+fields[2])
	}
	return out
}

// TestTokenRecordMatchesStage0 is the goal's verification: for every fixture,
// the recorded stream reproduced from the accessors is byte-identical to
// stage-0's token kinds and spans.
func TestTokenRecordMatchesStage0(t *testing.T) {
	root := repoRoot(t)
	driver := tokenRecordDriver(t)
	corpus := parityCorpus(t, root)
	if len(corpus) < 800 {
		t.Fatalf("corpus shrank to %d files; the record sweep is meant to cover the whole fixture tree", len(corpus))
	}

	// Stage-0's answer per file, kept per file so a failure can name the file
	// and the token's index inside it.
	want := make([][]string, len(corpus))
	total := 0
	for i, rel := range corpus {
		block, err := frontdump.Block("tokens", filepath.Join(root, rel))
		if err != nil {
			t.Fatalf("reference front end cannot render %s: %v", rel, err)
		}
		want[i] = tokenRecordLines(block)
		total += len(want[i])
	}
	if total < 50000 {
		t.Fatalf("only %d tokens in the corpus; the sweep would be vacuous", total)
	}

	// The recorded stream, from the driver built with the compiler under test.
	abs := make([]string, len(corpus))
	for i, rel := range corpus {
		abs[i] = filepath.Join(root, rel)
	}
	cmd := exec.Command(driver)
	cmd.Stdin = strings.NewReader(strings.Join(abs, "\n") + "\n")
	cmd.Env = cleanEnv("KOVA_STD=" + filepath.Join(root, "std"))
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("the token-record driver failed on the corpus: %v\nstderr:\n%s", err, stderr.String())
	}
	got := paritySplitLines(stdout.String())

	// Walk both streams in file order.
	at := 0
	for i, rel := range corpus {
		wantLines := want[i]
		if at+len(wantLines) > len(got) {
			t.Fatalf("the recorded stream stops inside %s: it has %d lines left, the file needs %d",
				rel, len(got)-at, len(wantLines))
		}
		gotLines := got[at : at+len(wantLines)]
		at += len(wantLines)
		for j := range wantLines {
			if wantLines[j] == gotLines[j] {
				continue
			}
			t.Fatalf("the recorded token stream diverges from stage-0\n  file:     %s\n  token:    %d of that file\n  stage-0:  %q\n  record:   %q",
				rel, j+1, wantLines[j], gotLines[j])
		}
	}
	if at != len(got) {
		t.Fatalf("the recorded stream has %d lines the corpus does not account for (first: %q)",
			len(got)-at, got[at])
	}
}

// TestTokenRecordCoversEveryKind pins the other half of the record: the kind
// table itself. A spelling missing from compiler/kinds.kova records as id 0 and
// prints as "?", which the sweep above would catch only for kinds the corpus
// happens to use. This walks the corpus anyway but fails naming the *spelling*
// the printer wrote, so the report says which table entry to add.
func TestTokenRecordCoversEveryKind(t *testing.T) {
	root := repoRoot(t)
	driver := tokenRecordDriver(t)
	corpus := parityCorpus(t, root)

	// The distinct kinds stage-0 prints, so a missing table entry is named even
	// when the first divergence is far into the corpus.
	var abs []string
	for _, rel := range corpus {
		abs = append(abs, filepath.Join(root, rel))
	}
	cmd := exec.Command(driver)
	cmd.Stdin = strings.NewReader(strings.Join(abs, "\n") + "\n")
	cmd.Env = cleanEnv("KOVA_STD=" + filepath.Join(root, "std"))
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("the token-record driver failed on the corpus: %v\nstderr:\n%s", err, stderr.String())
	}
	unknown := 0
	line := 0
	for _, l := range paritySplitLines(stdout.String()) {
		line++
		fields := strings.SplitN(l, " ", 4)
		if len(fields) < 3 {
			t.Fatalf("recorded line %d is not `t <span> <KIND>`: %q", line, l)
		}
		if fields[2] == "<unknown>" {
			unknown++
			if unknown <= 5 {
				t.Errorf("recorded line %d has no kind name: %q (add the spelling to compiler/kinds.kova)", line, l)
			}
		}
	}
	if unknown > 0 {
		t.Fatalf("%d recorded tokens have no kind spelling", unknown)
	}
	if line < 50000 {
		t.Fatalf("only %d recorded tokens; the kind sweep would be vacuous", line)
	}
}
