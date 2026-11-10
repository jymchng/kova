// The freshness guard for the generated AST mirror.
//
// compiler/ast.kova and compiler/ast.shape are generated from pkg/ast and
// pkg/diagnostics by this command, and they went stale exactly the way an
// unguarded generated file does: quietly, until the mirror referenced a field
// name that is a keyword (`finally: Vec<Block>`) and no longer parsed at all.
// The generator has had a `-check` mode since it was written, but only as a
// command a human might remember to run -- nothing in `make test` invoked it,
// so a change to pkg/ast could land without the mirror following.
//
// These tests are that invocation. `go test ./...` (which is what `make test`
// and CI run) fails if the committed mirror is not byte-identical to what the
// generator produces from the tree's own sources, and it fails with the field
// name and line so the fix is obvious rather than a puzzle.
package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// repoRoot returns the directory holding go.mod, which is the working directory
// the generator's relative source paths (pkg/ast, pkg/diagnostics) assume.
func repoRoot(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	return filepath.Dir(filepath.Dir(filepath.Dir(file)))
}

// generatedAt runs the generator from the repository root and returns the
// content it would write, keyed by base name.
func generatedAt(t *testing.T) map[string]string {
	t.Helper()
	t.Chdir(repoRoot(t))
	files, _, err := outputFiles()
	if err != nil {
		t.Fatalf("generating from the current tree: %v", err)
	}
	if len(files) != len(generatedFiles) {
		t.Fatalf("generator produced %d files, want %d", len(files), len(generatedFiles))
	}
	return files
}

// TestCommittedMirrorIsUpToDate is the guard: the mirror in compiler/ must be
// exactly what the generator produces from pkg/ast and pkg/diagnostics.
func TestCommittedMirrorIsUpToDate(t *testing.T) {
	files := generatedAt(t)
	report := checkStale(filepath.Join(repoRoot(t), "compiler"), files)
	if report != "" {
		t.Fatalf("the committed AST mirror is out of date with the sources it is generated from:\n%s", report)
	}
}

// TestStaleMirrorReportNamesTheField pins the message itself, because a guard
// that fails without saying what is wrong only moves the investigation.
//
// The mutation reproduces the historical failure: a field renamed in the
// generator but not in the committed file. The report has to name the file, the
// field and the line, and show both spellings.
func TestStaleMirrorReportNamesTheField(t *testing.T) {
	files := generatedAt(t)

	// A committed mirror that differs from the generated text on exactly one
	// field line -- the shape of every real drift.
	dir := t.TempDir()
	stale := strings.Replace(files["ast.kova"], "    repeat_val: Vec<Expr>,", "    repeat_val: Expr,", 1)
	if stale == files["ast.kova"] {
		t.Fatal("the mutation did not change the generated text; the test is no longer testing anything")
	}
	if err := os.WriteFile(filepath.Join(dir, "ast.kova"), []byte(stale), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "ast.shape"), []byte(files["ast.shape"]), 0o644); err != nil {
		t.Fatal(err)
	}

	report := checkStale(dir, files)
	for _, want := range []string{
		"ast.kova: stale",
		"regenerate with `go run ./cmd/astgen`",
		"field `repeat_val`",
		"committed:     repeat_val: Expr,",
		"generated:     repeat_val: Vec<Expr>,",
	} {
		if !strings.Contains(report, want) {
			t.Fatalf("the stale report does not mention %q:\n%s", want, report)
		}
	}
	// The up-to-date file must not be reported at all.
	if strings.Contains(report, "ast.shape") {
		t.Fatalf("a current file was reported as stale:\n%s", report)
	}
}

// TestMissingMirrorIsReported covers the other way the guard fires: the
// generated file is not there at all (a rename, or a checkout without it).
func TestMissingMirrorIsReported(t *testing.T) {
	files := generatedAt(t)
	report := checkStale(t.TempDir(), files)
	if !strings.Contains(report, "ast.kova: missing") || !strings.Contains(report, "ast.shape: missing") {
		t.Fatalf("a missing mirror must be reported for every file:\n%s", report)
	}
}

// TestUpToDateMirrorProducesNoReport keeps the guard from failing on a clean
// tree, which would make it useless.
func TestUpToDateMirrorProducesNoReport(t *testing.T) {
	files := generatedAt(t)
	dir := t.TempDir()
	if err := writeFiles(dir, files); err != nil {
		t.Fatal(err)
	}
	if report := checkStale(dir, files); report != "" {
		t.Fatalf("a freshly written mirror was reported stale:\n%s", report)
	}
	// writeFiles must be idempotent, or the two above can pass by accident.
	if err := writeFiles(dir, files); err != nil {
		t.Fatal(err)
	}
	if report := checkStale(dir, files); report != "" {
		t.Fatalf("a re-written mirror was reported stale:\n%s", report)
	}
}
