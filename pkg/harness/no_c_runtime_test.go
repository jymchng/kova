package harness

// The C runtime is gone, and this file is the guard that keeps it gone.
//
// Goal: "delete runtime/kova.c and runtime/kova.h, drop the Makefile `runtime`
// target and the libkova.a link step from cmd/kova". A deletion is easy to
// describe and easy to half-do: the files can leave while the build still
// expects them (a `make runtime` target, a `gcc -c runtime/kova.c` in the test
// harness, a `-l kova` on a link line), and nothing would fail until someone
// built the project on a machine that never had the archive. So each of those
// is asserted separately rather than trusted to a comment:
//
//   - `runtime/` does not exist at all;
//   - no build script compiles a C file into a runtime archive, and no link
//     line mentions one;
//   - the linker step in cmd/kova links the program's object alone.
//
// The other half of the guard - that no emitted module declares a `kova_*`
// symbol it does not also define - is in pkg/e2e/e2e_no_c_runtime_test.go,
// because it needs the whole compiler front end to check.
//
// The scan deliberately skips *_test.go: test files quote the historical
// failure ("cc1: fatal error: runtime/kova.c: No such file or directory") to
// explain what the lookup rules are for, and a comment mentioning a path is not
// a build step. Everything that can actually build something is scanned.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestCRuntimeFilesAreGone is the primary assertion: there is no runtime
// directory, so there is no C runtime to compile, link, install or ship.
func TestCRuntimeFilesAreGone(t *testing.T) {
	root := repoRoot(t)
	for _, p := range []string{
		"runtime",
		filepath.Join("runtime", "kova.c"),
		filepath.Join("runtime", "kova.h"),
		filepath.Join("runtime", "libkova.a"),
		filepath.Join("runtime", "kova.o"),
	} {
		if _, err := os.Stat(filepath.Join(root, p)); err == nil {
			t.Errorf("%s still exists: the C runtime was ported to std/runtime/*.kova and must not come back", p)
		} else if !os.IsNotExist(err) {
			t.Errorf("stat %s: %v", p, err)
		}
	}
}

// TestNoBuildStepCompilesACRuntime scans every file that can run a build step
// for the two ways the C runtime used to get into a program: compiling it
// (`gcc -c runtime/kova.c`, `ar rcs libkova.a`) and linking it (`-lkova`).
func TestNoBuildStepCompilesACRuntime(t *testing.T) {
	root := repoRoot(t)

	var files []string
	for _, name := range []string{"Makefile", "makefile", "GNUmakefile"} {
		if fi, err := os.Stat(filepath.Join(root, name)); err == nil && !fi.IsDir() {
			files = append(files, filepath.Join(root, name))
		}
	}
	// Shell scripts (test harnesses, process scripts) and non-test Go sources
	// (the driver, the module loader, the emitter) are the code that can build.
	files = append(files, goAndShellFiles(t, root, "tests")...)
	files = append(files, goAndShellFiles(t, root, "scripts")...)
	files = append(files, goAndShellFiles(t, root, "cmd")...)
	files = append(files, goAndShellFiles(t, root, "pkg")...)

	// Patterns that name the C runtime as something to build or link. A bare
	// mention of the path in prose is not matched: each pattern includes the
	// tool invocation or the archive name.
	forbidden := []string{
		"runtime/kova.c",
		"runtime/kova.h",
		"libkova",
		"-lkova",
	}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatalf("read %s: %v", f, err)
		}
		rel, _ := filepath.Rel(root, f)
		for i, line := range strings.Split(string(b), "\n") {
			// A comment naming the path is documentation, not a build step:
			// several files explain the history by quoting it. Only code counts.
			trimmed := strings.TrimSpace(line)
			if strings.HasPrefix(trimmed, "//") || strings.HasPrefix(trimmed, "#") {
				continue
			}
			for _, bad := range forbidden {
				if strings.Contains(line, bad) {
					t.Errorf("%s:%d builds or links the C runtime (%q): %s",
						rel, i+1, bad, strings.TrimSpace(line))
				}
			}
		}
	}
}

// goAndShellFiles returns the *.go (excluding tests) and *.sh files under dir.
func goAndShellFiles(t *testing.T, root, dir string) []string {
	t.Helper()
	var out []string
	base := filepath.Join(root, dir)
	err := filepath.WalkDir(base, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		name := d.Name()
		if strings.HasSuffix(name, ".sh") ||
			(strings.HasSuffix(name, ".go") && !strings.HasSuffix(name, "_test.go")) {
			out = append(out, path)
		}
		return nil
	})
	if err != nil && !os.IsNotExist(err) {
		t.Fatalf("walk %s: %v", dir, err)
	}
	return out
}

// TestMakefileHasNoRuntimeTarget pins the two Makefile halves of the goal,
// which the text scan above cannot express: there is no `runtime` target to
// build an archive with, and `make install` installs the standard library
// instead of a C runtime source file.
func TestMakefileHasNoRuntimeTarget(t *testing.T) {
	b, err := os.ReadFile(filepath.Join(repoRoot(t), "Makefile"))
	if err != nil {
		t.Fatalf("read Makefile: %v", err)
	}
	mk := string(b)
	for _, line := range strings.Split(mk, "\n") {
		if strings.HasPrefix(line, "runtime:") {
			t.Errorf("Makefile still has a `runtime:` target: %s", line)
		}
		if strings.Contains(line, "install -m 0644") && strings.Contains(line, "runtime") {
			t.Errorf("`make install` still installs a C runtime file: %s", line)
		}
	}
	// `make install` must still work: the runtime is std/runtime/*.kova, so the
	// standard library is what has to be installed.
	if !strings.Contains(mk, "share/kova/std") {
		t.Errorf("`make install` does not install the standard library (std/): the runtime lives there now")
	}
}

// TestCleanTargetRemovesNoRuntimeArtifacts guards the other direction: a stale
// `rm -f runtime/kova.o runtime/libkova.a` in `clean` is a leftover that
// implies artifacts that no longer exist.
func TestCleanTargetRemovesNoRuntimeArtifacts(t *testing.T) {
	b, err := os.ReadFile(filepath.Join(repoRoot(t), "Makefile"))
	if err != nil {
		t.Fatalf("read Makefile: %v", err)
	}
	for i, line := range strings.Split(string(b), "\n") {
		if strings.Contains(line, "kova.o") || strings.Contains(line, "libkova.a") {
			t.Errorf("Makefile:%d still mentions a C runtime artifact: %s", i+1, strings.TrimSpace(line))
		}
	}
}
