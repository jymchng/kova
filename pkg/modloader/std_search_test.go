package modloader

// Tests for the *standard-library* search being independent of the current
// working directory.
//
// The lookup used to be `$KOVA_STD`, then a walk up from the cwd, then
// /usr/local/share/kova/std -- so `kova run /tmp/x/s.kova` worked only while the
// cwd happened to be inside the source tree, even though the C-runtime lookup
// had already been made executable-relative. The search now consults, in order,
// $KOVA_STD, the directories derived from the running executable (the in-tree
// and installed layouts), the project root baked in at build time, the cwd walk
// (kept as a fallback) and finally the system-wide install.
//
// These unit tests pin the candidate list and its order, the resolution through
// the build-time root from a foreign cwd, the precedence of $KOVA_STD, and the
// "every searched path" diagnostic. The observable behaviour of a built binary
// (including the executable-relative candidate) is pinned by
// pkg/harness/cli_std_test.go, which runs the real compiler from a foreign
// working directory.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// noStdEnv clears the explicit override so a test sees only the derived
// candidates. It also restores the build-time root afterwards.
func noStdEnv(t *testing.T) {
	t.Helper()
	t.Setenv("KOVA_STD", "")
	t.Cleanup(func() { SetBuildRoot("") })
}

// indexOf returns the position of want in dirs, or -1.
func indexOf(dirs []string, want string) int {
	for i, d := range dirs {
		if d == want {
			return i
		}
	}
	return -1
}

// TestStdSearchDirsOrder pins the priority order of the candidate directories:
// the executable's own directory first (that is what makes the lookup work from
// any cwd), then the build-time root, then the historical cwd walk, then the
// system-wide install.
func TestStdSearchDirsOrder(t *testing.T) {
	noStdEnv(t)
	buildRootDir := t.TempDir()
	SetBuildRoot(buildRootDir)
	cwd := t.TempDir()
	t.Chdir(cwd)

	dirs := stdSearchDirs()
	exeDirs := executableDirs()
	if len(exeDirs) == 0 {
		t.Fatal("executableDirs returned no directory")
	}

	// 1. beside the running executable, in both supported layouts.
	for _, want := range []string{
		filepath.Join(exeDirs[0], "std"),
		filepath.Join(exeDirs[0], "..", "std"),
		filepath.Join(exeDirs[0], "..", "share", "kova", "std"),
	} {
		if indexOf(dirs, want) < 0 {
			t.Errorf("stdSearchDirs() = %v, missing the executable-relative %q", dirs, want)
		}
	}
	if got := dirs[0]; got != filepath.Join(exeDirs[0], "std") {
		t.Errorf("first candidate = %q, want the executable's own std/ %q", got, filepath.Join(exeDirs[0], "std"))
	}

	// 2. the build-time root, 3. the cwd walk, 4. the system-wide install.
	iBuild := indexOf(dirs, filepath.Join(buildRootDir, "std"))
	iCwd := indexOf(dirs, filepath.Join(cwd, "std"))
	iSystem := indexOf(dirs, "/usr/local/share/kova/std")
	switch {
	case iBuild < 0:
		t.Errorf("stdSearchDirs() = %v, missing the build-time root candidate %q", dirs, filepath.Join(buildRootDir, "std"))
	case iCwd < 0:
		t.Errorf("stdSearchDirs() = %v, missing the cwd candidate %q", dirs, filepath.Join(cwd, "std"))
	case iSystem < 0:
		t.Errorf("stdSearchDirs() = %v, missing /usr/local/share/kova/std", dirs)
	default:
		if iBuild >= iCwd {
			t.Errorf("build-time root (index %d) must come before the cwd walk (index %d): %v", iBuild, iCwd, dirs)
		}
		if iCwd >= iSystem {
			t.Errorf("the cwd walk (index %d) must come before the system-wide install (index %d): %v", iCwd, iSystem, dirs)
		}
	}
	if last := dirs[len(dirs)-1]; last != "/usr/local/share/kova/std" {
		t.Errorf("last candidate = %q, want the system-wide install", last)
	}
}

// TestStdSearchDirsKovaStdFirst pins that the explicit override is consulted
// before every derived candidate, so a user can always point the compiler at a
// specific standard library.
func TestStdSearchDirsKovaStdFirst(t *testing.T) {
	std := t.TempDir()
	t.Setenv("KOVA_STD", std)
	SetBuildRoot(t.TempDir())
	t.Cleanup(func() { SetBuildRoot("") })
	t.Chdir(t.TempDir())

	dirs := stdSearchDirs()
	if got := dirs[0]; got != std {
		t.Errorf("first candidate = %q, want $KOVA_STD %q", got, std)
	}
}

// TestStdSearchResolvesFromForeignCwdThroughBuildRoot is the unit-level version
// of the reported repro: a compiler that is not sitting next to a `std/`
// directory, invoked from a directory with no `std/` above it, still finds the
// standard library through the project root baked in at build time.
func TestStdSearchResolvesFromForeignCwdThroughBuildRoot(t *testing.T) {
	noStdEnv(t)
	root := t.TempDir()
	want := filepath.Join(root, "std", "g76probe.kova")
	writeFile(t, want, "pub fn f() -> i32 {\n    return 1;\n}\n")
	SetBuildRoot(root)

	// A cwd whose parents hold no std/ directory at all.
	foreign := filepath.Join(t.TempDir(), "somewhere", "else")
	if err := os.MkdirAll(foreign, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Chdir(foreign)

	got, err := New(foreign, nil).findStdModuleFile("g76probe")
	if err != nil {
		t.Fatalf("findStdModuleFile from a foreign cwd failed: %v", err)
	}
	if got != want {
		t.Errorf("findStdModuleFile = %q, want %q", got, want)
	}
}

// TestStdSearchKovaStdBeatsBuildRoot pins the precedence at the resolution level
// too: two existing candidates, the override wins.
func TestStdSearchKovaStdBeatsBuildRoot(t *testing.T) {
	env := t.TempDir()
	baked := t.TempDir()
	writeFile(t, filepath.Join(env, "g76probe.kova"), "pub fn f() -> i32 {\n    return 1;\n}\n")
	writeFile(t, filepath.Join(baked, "std", "g76probe.kova"), "pub fn f() -> i32 {\n    return 2;\n}\n")
	t.Setenv("KOVA_STD", env)
	SetBuildRoot(baked)
	t.Cleanup(func() { SetBuildRoot("") })
	t.Chdir(t.TempDir())

	got, err := New(t.TempDir(), nil).findStdModuleFile("g76probe")
	if err != nil {
		t.Fatalf("findStdModuleFile failed: %v", err)
	}
	if want := filepath.Join(env, "g76probe.kova"); got != want {
		t.Errorf("findStdModuleFile = %q, want the $KOVA_STD copy %q", got, want)
	}
}

// TestStdSearchDirectoryModuleForm checks the `<name>/mod.kova` spelling of the
// candidate list, so a directory module resolves the same way it always did.
func TestStdSearchDirectoryModuleForm(t *testing.T) {
	noStdEnv(t)
	root := t.TempDir()
	want := filepath.Join(root, "std", "g76dir", "mod.kova")
	writeFile(t, want, "pub fn f() -> i32 {\n    return 1;\n}\n")
	SetBuildRoot(root)
	t.Chdir(t.TempDir())

	got, err := New(t.TempDir(), nil).findStdModuleFile("g76dir")
	if err != nil {
		t.Fatalf("findStdModuleFile failed: %v", err)
	}
	if got != want {
		t.Errorf("findStdModuleFile = %q, want %q", got, want)
	}
}

// TestStdSearchIgnoresDirectoryNamedLikeAModule keeps the resolution honest: a
// *directory* called `name.kova` is not a module, so it is not returned and the
// user gets the "not found" diagnostic listing the candidates instead of a
// confusing "read <path>: is a directory" I/O failure later.
func TestStdSearchIgnoresDirectoryNamedLikeAModule(t *testing.T) {
	noStdEnv(t)
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "std", "g76dirprobe.kova"), 0o755); err != nil {
		t.Fatal(err)
	}
	SetBuildRoot(root)
	t.Chdir(t.TempDir())

	got, err := New(t.TempDir(), nil).findStdModuleFile("g76dirprobe")
	if err == nil {
		t.Fatalf("findStdModuleFile returned %q for a directory named like the module, want a not-found error", got)
	}
}

// TestStdSearchErrorListsEverySearchedPath is the diagnostic half: when nothing
// matches, the user must see the module spelling, every candidate path (for a
// multi-segment name too) and the KOVA_STD hint -- not just "no std/x.kova
// found".
func TestStdSearchErrorListsEverySearchedPath(t *testing.T) {
	noStdEnv(t)
	root := t.TempDir()
	SetBuildRoot(root)
	cwd := t.TempDir()
	t.Chdir(cwd)

	_, err := New(t.TempDir(), nil).findStdModuleFile("g76missing")
	if err == nil {
		t.Fatal("findStdModuleFile found a module that does not exist")
	}
	msg := err.Error()
	if !strings.HasPrefix(msg, "no std/g76missing.kova or std/g76missing/mod.kova found") {
		t.Errorf("error does not name the module spelling:\n%s", msg)
	}
	exeDirs := executableDirs()
	for _, want := range []string{
		filepath.Join(exeDirs[0], "std", "g76missing.kova"),
		filepath.Join(exeDirs[0], "..", "std", "g76missing.kova"),
		filepath.Join(root, "std", "g76missing.kova"),
		filepath.Join(cwd, "std", "g76missing.kova"),
		filepath.Join("/usr/local/share/kova", "std", "g76missing.kova"),
	} {
		if !strings.Contains(msg, want) {
			t.Errorf("error does not list the searched path %q:\n%s", want, msg)
		}
	}
	if !strings.Contains(msg, "hint: set KOVA_STD=") {
		t.Errorf("error does not point at the KOVA_STD override:\n%s", msg)
	}

	// A multi-segment name is joined as a relative path under each candidate,
	// exactly as the README documents for `use std::net::tcp;`.
	_, err = New(t.TempDir(), nil).findStdModuleFile("net/tcp")
	if err == nil {
		t.Fatal("findStdModuleFile found std/net/tcp although nothing exists")
	}
	if msg := err.Error(); !strings.Contains(msg, filepath.Join(root, "std", "net", "tcp.kova")) ||
		!strings.HasPrefix(msg, "no std/net/tcp.kova or std/net/tcp/mod.kova found") {
		t.Errorf("multi-segment candidate list is wrong:\n%s", msg)
	}
}
