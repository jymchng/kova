package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// These are the white-box unit tests for the runtime lookup. The end-to-end
// behaviour (a *built* compiler invoked from an unrelated working directory) is
// covered by the black-box tests in pkg/harness/cli_runtime_test.go, which can
// run the real binary; here we pin the resolution rules themselves, which need
// no toolchain and therefore run everywhere.

func TestRuntimeCandidatesPrefersExecutableDirectory(t *testing.T) {
	got := runtimeCandidates([]string{"/prefix/bin"}, "/build/root", "/cwd")
	want := []string{
		// Beside the running executable, then the two installed layouts
		// (<prefix>/bin/kova -> <prefix>/runtime or <prefix>/share/kova/runtime).
		"/prefix/bin/runtime/kova.c",
		"/prefix/runtime/kova.c",
		"/prefix/share/kova/runtime/kova.c",
		// Fallbacks: build-time root, cwd, historical system-wide path.
		"/build/root/runtime/kova.c",
		"/cwd/runtime/kova.c",
		"/usr/local/share/kova/runtime/kova.c",
	}
	if len(got) != len(want) {
		t.Fatalf("runtimeCandidates returned %d paths, want %d: %v", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("candidate %d = %q, want %q (full list: %v)", i, got[i], want[i], got)
		}
	}
	// The regression this ordering fixes: the cwd must never win over a path
	// derived from the executable, and it must not be the *first* candidate.
	if got[0] == filepath.Join("/cwd", "runtime", "kova.c") {
		t.Errorf("cwd-relative runtime path must not be the first candidate: %v", got)
	}
}

func TestRuntimeCandidatesDedupesAndSkipsEmptyInputs(t *testing.T) {
	got := runtimeCandidates([]string{"/a/bin", "/a/bin"}, "", "")
	want := []string{
		"/a/bin/runtime/kova.c",
		"/a/runtime/kova.c",
		"/a/share/kova/runtime/kova.c",
		"/usr/local/share/kova/runtime/kova.c",
	}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("runtimeCandidates = %v, want %v", got, want)
	}
}

func TestSearchRuntimeReturnsExistingFile(t *testing.T) {
	dir := t.TempDir()
	missing := filepath.Join(dir, "nope", "kova.c")
	real := filepath.Join(dir, "runtime", "kova.c")
	if err := os.MkdirAll(filepath.Dir(real), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(real, []byte("/* runtime */\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	got, err := searchRuntime([]string{missing, real})
	if err != nil {
		t.Fatalf("searchRuntime: unexpected error: %v", err)
	}
	if got != real {
		t.Errorf("searchRuntime = %q, want %q", got, real)
	}
}

func TestSearchRuntimeReportsEverySearchedPath(t *testing.T) {
	dir := t.TempDir()
	// A directory named kova.c must not be mistaken for the runtime source.
	if err := os.MkdirAll(filepath.Join(dir, "runtime", "kova.c"), 0o755); err != nil {
		t.Fatal(err)
	}
	paths := []string{filepath.Join(dir, "runtime", "kova.c"), filepath.Join(dir, "other.kova.c")}

	_, err := searchRuntime(paths)
	if err == nil {
		t.Fatal("searchRuntime: expected an error when nothing exists")
	}
	msg := err.Error()
	for _, p := range paths {
		if !strings.Contains(msg, p) {
			t.Errorf("diagnostic does not name the searched path %q:\n%s", p, msg)
		}
	}
	// The diagnostic must point at the fix instead of letting gcc fail later.
	if !strings.Contains(msg, runtimeEnvVar) || !strings.Contains(msg, runtimeDirEnvVar) {
		t.Errorf("diagnostic does not mention %s/%s:\n%s", runtimeEnvVar, runtimeDirEnvVar, msg)
	}
	if !strings.Contains(msg, "cannot find the Kova C runtime") {
		t.Errorf("diagnostic lacks a clear headline:\n%s", msg)
	}
}

func TestFindRuntimeHonoursExplicitOverrides(t *testing.T) {
	// $KOVA_RUNTIME naming the runtime file directly.
	file := filepath.Join(t.TempDir(), "kova.c")
	if err := os.WriteFile(file, []byte("/* runtime */\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv(runtimeEnvVar, file)
	t.Setenv(runtimeDirEnvVar, "")
	got, err := findRuntime()
	if err != nil {
		t.Fatalf("findRuntime with %s set: %v", runtimeEnvVar, err)
	}
	if got != file {
		t.Errorf("findRuntime = %q, want %q", got, file)
	}

	// $KOVA_RUNTIME naming the *directory* that holds it.
	t.Setenv(runtimeEnvVar, filepath.Dir(file))
	got, err = findRuntime()
	if err != nil {
		t.Fatalf("findRuntime with %s set to the runtime directory: %v", runtimeEnvVar, err)
	}
	if got != file {
		t.Errorf("findRuntime = %q, want %q", got, file)
	}

	// $KOVA_RUNTIME_DIR, and the repository-style spelling <dir>/runtime/kova.c.
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "runtime"), 0o755); err != nil {
		t.Fatal(err)
	}
	repoFile := filepath.Join(root, "runtime", "kova.c")
	if err := os.WriteFile(repoFile, []byte("/* runtime */\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv(runtimeEnvVar, "")
	t.Setenv(runtimeDirEnvVar, root)
	got, err = findRuntime()
	if err != nil {
		t.Fatalf("findRuntime with %s set: %v", runtimeDirEnvVar, err)
	}
	if got != repoFile {
		t.Errorf("findRuntime = %q, want %q", got, repoFile)
	}
}

// An explicit override is an instruction, not a hint: it must be reported when
// it does not resolve instead of quietly using some other runtime.
func TestFindRuntimeRejectsUnresolvableOverride(t *testing.T) {
	t.Setenv(runtimeEnvVar, filepath.Join(t.TempDir(), "absent.kova.c"))
	t.Setenv(runtimeDirEnvVar, "")
	_, err := findRuntime()
	if err == nil {
		t.Fatalf("findRuntime: expected an error for a %s path that does not exist", runtimeEnvVar)
	}
	if !strings.Contains(err.Error(), runtimeEnvVar) {
		t.Errorf("diagnostic does not name %s: %v", runtimeEnvVar, err)
	}

	t.Setenv(runtimeEnvVar, "")
	t.Setenv(runtimeDirEnvVar, t.TempDir())
	_, err = findRuntime()
	if err == nil {
		t.Fatalf("findRuntime: expected an error for a %s directory without runtime/kova.c", runtimeDirEnvVar)
	}
	if !strings.Contains(err.Error(), runtimeDirEnvVar) {
		t.Errorf("diagnostic does not name %s: %v", runtimeDirEnvVar, err)
	}
}

// TestExecutableDirsIncludesNonEmptyDirectory is a light guard on the helper
// that feeds the candidate list: whatever the test binary's own path is, it must
// yield at least one directory to look in.
func TestExecutableDirsIncludesNonEmptyDirectory(t *testing.T) {
	dirs := executableDirs()
	if len(dirs) == 0 {
		t.Fatal("executableDirs returned no directories")
	}
	for _, d := range dirs {
		if d == "" {
			t.Errorf("executableDirs returned an empty directory: %v", dirs)
		}
	}
}
