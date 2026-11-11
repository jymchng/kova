// The refusal half of the front-end parity contract, over the whole corpus.
//
// compiler/PARITY.md's staged state says the driver parses one slice of the
// grammar and *refuses* everything else: exit 2, a message naming PARITY.md,
// and no block on stdout, so a half-parsed AST can never diff clean against
// stage-0's full one. TestFrontendParityRefusesOutsideSlice pins that for a
// single curated fixture, which leaves the interesting failure unpinned: a file
// the slice does not claim that kills the driver with a signal instead of
// refusing it.
//
// That is not hypothetical. After the first slice landed, 68 of the 727 corpus
// files the slice was supposed to reject died with SIGSEGV - the driver printed
// `@AST` and then crashed while dumping a body containing a nested block (see
// tests/integration/test_bare_block_scope.kova). A curated refusal test cannot
// see that; this sweep can, because it runs every fixture and treats "died on a
// signal" as the failure it is.
package harness

import (
	"bytes"
	"errors"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// TestFrontendParityRefusalSweep runs the driver over every corpus fixture and
// holds each one to one of two contracts: it printed a full block (the slice
// claims the file), or it refused it cleanly. Nothing may die on a signal, hang,
// write a partial block, or fail with an exit status that names neither
// PARITY.md nor a readable reason.
func TestFrontendParityRefusalSweep(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)
	corpus := parityCorpus(t, root)
	if len(corpus) < 800 {
		t.Fatalf("corpus shrank to %d files; the sweep is meant to cover the whole fixture tree", len(corpus))
	}

	var parsed, refused int
	for _, rel := range corpus {
		abs := filepath.Join(root, rel)
		cmd := exec.Command(driver)
		cmd.Stdin = strings.NewReader("MODE both\n" + abs + "\n")
		cmd.Env = cleanEnv("KOVA_STD=" + filepath.Join(root, "std"))
		var stdout, stderr bytes.Buffer
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr
		err := cmd.Run()

		var exitErr *exec.ExitError
		switch {
		case err == nil:
			// The slice claims this file. A claimed file must have produced a
			// complete block; an empty stdout would mean the driver exited 0
			// having printed nothing to compare against.
			if !strings.Contains(stdout.String(), "@@END") {
				t.Fatalf("%s: the driver exited 0 without printing a complete block\nstdout:\n%s\nstderr:\n%s",
					rel, stdout.String(), stderr.String())
			}
			parsed++
		case errors.As(err, &exitErr):
			if sig := signalOf(exitErr); sig != "" {
				t.Fatalf("%s: the driver died on %s instead of refusing the file - a refusal is exit 2 naming PARITY.md\nstderr:\n%s",
					rel, sig, stderr.String())
			}
			if exitErr.ExitCode() != 2 {
				t.Fatalf("%s: exit %d; a refusal is exit 2 naming PARITY.md\nstdout:\n%s\nstderr:\n%s",
					rel, exitErr.ExitCode(), stdout.String(), stderr.String())
			}
			if !strings.Contains(stderr.String(), "PARITY.md") {
				t.Fatalf("%s: refused with exit 2 but the message does not name compiler/PARITY.md:\n%s", rel, stderr.String())
			}
			if stdout.Len() != 0 {
				t.Fatalf("%s: a refused file printed %d bytes on stdout; a partial block would diff clean against nothing:\n%s",
					rel, stdout.Len(), stdout.String())
			}
			refused++
		default:
			t.Fatalf("%s: could not run the driver: %v", rel, err)
		}
	}

	// Both halves must be exercised, or the sweep proves nothing: an all-parsed
	// run would not test the refusal path, and an all-refused run would not test
	// the dump path it is guarding.
	if refused == 0 {
		t.Fatalf("no fixture was refused; the slice claims the whole corpus, so the refusal path is untested")
	}
	if parsed == 0 {
		t.Fatalf("no fixture was parsed; the driver refuses everything, so this sweep proves nothing")
	}
	t.Logf("refusal sweep: %d parsed, %d refused cleanly, 0 crashed (%d files)", parsed, refused, len(corpus))
}

// signalOf reports the signal an exit error died on, or "" when it was a normal
// exit status.
func signalOf(err *exec.ExitError) string {
	if status, ok := err.Sys().(syscall.WaitStatus); ok && status.Signaled() {
		return status.Signal().String()
	}
	return ""
}
