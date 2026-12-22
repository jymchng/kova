// Front-end parity, retired root prefix half.
//
// `crate::` is not a path root in Kova, but pkg/parser does not fail on it: the
// prefix is an ordinary identifier, so the parser reports E-NAME-008, rebuilds
// the path and keeps going, and the file still gets an AST. A Kova front end
// that only compares the tree would therefore agree while printing an empty
// @DIAG section -- and an empty section is indistinguishable from "no problem
// found", which is exactly the wrong answer for a negative fixture.
//
// This test pins both halves on tests/integration/use_nova_prefix_rejected:
// the whole `MODE both` block is compared byte for byte with stage-0, and the
// one diagnostic line is checked on its own against the `crate` token's span,
// so the entry cannot disappear, change code, change message or underline a
// different token while the dump stays equal.
package harness

import (
	"bytes"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kova/kova-compiler/pkg/frontdump"
)

// novaPrefixFixture is the negative fixture: its `use crate::utils::add;` is the
// one place in the corpus that writes the retired prefix on purpose.
const novaPrefixFixture = "tests/integration/use_nova_prefix_rejected/main.kova"

// novaPrefixMessage is pkg/parser's message for E-NAME-008, byte for byte.
const novaPrefixMessage = "`crate::` is not a Kova path prefix; write `nova::` for the nova root"

func TestFrontendParityUseNovaPrefixRejected(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)
	src := filepath.Join(root, filepath.FromSlash(novaPrefixFixture))

	want, err := frontdump.Block("both", src)
	if err != nil {
		t.Fatalf("the reference front end cannot render %s: %v", novaPrefixFixture, err)
	}

	cmd := exec.Command(driver)
	cmd.Stdin = strings.NewReader("MODE both\n" + src + "\n")
	cmd.Env = cleanEnv("KOVA_STD=" + filepath.Join(root, "std"))
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("the Kova parser refused %s, which it parses (%v)\nstderr:\n%s",
			novaPrefixFixture, err, stderr.String())
	}
	compareParity(t, paritySplitLines(want), paritySplitLines(stdout.String()), 1)

	// The span of the diagnostic is the `crate` token's, so it is read from the
	// token stream rather than written down here: a fixture edit that moves the
	// `use` line must not silently make this test check a stale position.
	span := ""
	for _, line := range strings.Split(stdout.String(), "\n") {
		if strings.HasPrefix(line, "t ") && strings.HasSuffix(line, ` IDENT "crate"`) {
			fields := strings.Fields(line)
			if len(fields) >= 2 {
				span = fields[1]
			}
		}
	}
	if span == "" {
		t.Fatalf("%s has no `crate` identifier token; the fixture no longer writes the retired prefix", novaPrefixFixture)
	}
	wantDiag := "d E-NAME-008 " + span + ` "` + novaPrefixMessage + `"`
	if !strings.Contains(stdout.String(), "\n@DIAG\n"+wantDiag+"\n") {
		t.Errorf("the @DIAG section does not hold exactly\n  %s\ngot:\n%s",
			wantDiag, diagSection(stdout.String()))
	}
}

// diagSection returns the @DIAG body of a protocol block, for failure messages.
func diagSection(block string) string {
	i := strings.Index(block, "\n@DIAG\n")
	if i < 0 {
		return "(no @DIAG section)"
	}
	body := block[i+len("\n@DIAG\n"):]
	if j := strings.Index(body, "@@END"); j >= 0 {
		body = body[:j]
	}
	return body
}
