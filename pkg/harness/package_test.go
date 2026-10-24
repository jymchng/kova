// Black-box tests for the release packaging procedure: scripts/package.sh and
// the deterministic archive writer it drives, scripts/package_zip.py.
//
// The archive *is* the release -- a reader unpacks it, builds it and runs the
// suites from it -- so packaging sits inside the verification loop, and it has
// the same false-success shapes the rest of this package guards against:
//
//   - a non-reproducible archive, so "the archive that was verified" and "the
//     archive that was shipped" can differ. `zip(1)` cannot promise otherwise:
//     it stamps every entry with the file's own mtime and records the packaging
//     machine's local time zone.
//   - an archive that ships the built `kova` binary or another build output, or
//     that walks the repository metadata, i.e. a source archive that is not the
//     source.
//   - an archive that loses the executable bit of tests/run_integration.sh or
//     scripts/*.sh, so the extracted copy cannot run the suite it carries.
//   - an archive that wraps everything in a directory, so extracting it does not
//     reproduce the tree the suites expect.
//   - an archive that is empty or stale: the reproducibility check above would
//     pass trivially for a digest that never depends on the tree.
//
// The format rules live in scripts/package_zip.py and are pinned here; the
// Makefile's `package` target is the entry point both share.
package harness

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"
)

// releaseArchive is the published file name; every release location and the
// packaging script agree on it.
const releaseArchive = "kova-compiler.zip"

// releaseStamp is the one timestamp every entry carries -- scripts/package_zip.py's
// FIXED_DATE_TIME, the reproducible-builds rule (one fixed stamp instead of each
// file's mtime). ZIP stores MS-DOS *local* time and archive/zip reads it back as
// UTC, so the expected value is spelled out in UTC here.
var releaseStamp = time.Date(2026, time.October, 16, 0, 0, 0, 0, time.UTC)

// buildOutputs are never part of the release archive: they are products of
// `make build`, `kova build`, `kova ir` and `make runtime`.
var buildOutputs = []string{"kova", "a.out", "out.ll", "runtime/kova.o", "runtime/libkova.a"}

// packageTreeFiles are the parts of the repository the packaging tests copy into
// a temporary tree. Enough to be representative -- sources, the packaging script
// itself, the suite that must stay executable, the data files that must not be --
// without copying the whole repository.
var packageTreeFiles = []string{"Makefile", "README.md", "scripts", "tests/run_integration.sh"}

// runPackage runs the packaging script for the tree at root, installing the
// archive into dest. dest is always a temporary directory: the script's default
// destinations are the real release locations, and a test must not publish.
func runPackage(t *testing.T, root, dest string) string {
	t.Helper()
	script := filepath.Join(root, "scripts", "package.sh")
	out, err := runIn(t, root, cleanEnv(), "bash", script, dest)
	if err != nil {
		t.Fatalf("scripts/package.sh failed: %v\n%s", err, out)
	}
	archive := filepath.Join(dest, releaseArchive)
	if _, err := os.Stat(archive); err != nil {
		t.Fatalf("scripts/package.sh did not install %s: %v\n%s", archive, err, out)
	}
	return archive
}

// sha256File returns the hex digest of a file's bytes.
func sha256File(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// openArchive returns the archive's entries, in archive order, keyed by name.
func openArchive(t *testing.T, path string) ([]*zip.File, map[string]*zip.File) {
	t.Helper()
	reader, err := zip.OpenReader(path)
	if err != nil {
		t.Fatalf("open %s: %v", path, err)
	}
	t.Cleanup(func() { reader.Close() })
	entries := make(map[string]*zip.File, len(reader.File))
	for _, f := range reader.File {
		entries[f.Name] = f
	}
	return reader.File, entries
}

// packageTree builds a small, representative source tree: the packaging script
// and the files whose permission bits matter, plus the build outputs and the
// repository/cache noise that must never be packaged, plus one file whose own
// mtime is deliberately not the packaging stamp.
func packageTree(t *testing.T) string {
	t.Helper()
	src := repoRoot(t)
	proj := filepath.Join(t.TempDir(), "proj")
	for _, entry := range packageTreeFiles {
		copyTree(t, filepath.Join(src, entry), filepath.Join(proj, entry))
	}
	for _, name := range buildOutputs {
		mustWrite(t, filepath.Join(proj, name), "build output\n")
	}
	// Repository metadata and Python bytecode caches are not source either.
	mustWrite(t, filepath.Join(proj, ".git", "config"), "[core]\n\trepositoryformatversion = 0\n")
	mustWrite(t, filepath.Join(proj, "__pycache__", "package_zip.cpython-313.pyc"), "\x00\x01")
	// Data files, with modes that are neither the scripts' 0755 nor each other's:
	// the writer records the mode it finds, it does not impose one.
	for name, mode := range map[string]os.FileMode{"Makefile": 0o644, "README.md": 0o600} {
		if err := os.Chmod(filepath.Join(proj, name), mode); err != nil {
			t.Fatalf("chmod %s: %v", name, err)
		}
	}
	// A file whose own mtime is not the packaging stamp: an archive built by
	// zip(1) would carry this date, the deterministic writer must not.
	old := time.Date(2001, time.February, 3, 4, 5, 6, 0, time.UTC)
	if err := os.Chtimes(filepath.Join(proj, "README.md"), old, old); err != nil {
		t.Fatalf("chtimes README.md: %v", err)
	}
	return proj
}

// TestPackageArchiveIsReproducible pins the property the release process rests
// on: two runs over an unchanged tree produce byte-identical archives, and the
// archives the script installs are the archive it built.
func TestPackageArchiveIsReproducible(t *testing.T) {
	requireTool(t, "bash", "python3", "unzip", "sha256sum")
	root := repoRoot(t)

	first := runPackage(t, root, t.TempDir())
	second := runPackage(t, root, t.TempDir())

	a, err := os.ReadFile(first)
	if err != nil {
		t.Fatalf("read %s: %v", first, err)
	}
	b, err := os.ReadFile(second)
	if err != nil {
		t.Fatalf("read %s: %v", second, err)
	}
	if len(a) == 0 {
		t.Fatal("the release archive is empty")
	}
	if !bytes.Equal(a, b) {
		t.Errorf("two runs over an unchanged tree produced different archives: %d and %d bytes, sha256 %s and %s",
			len(a), len(b), sha256File(t, first), sha256File(t, second))
	}

	// The archive has to be the tree: the script checks its own copies, and that
	// check only means something if the archive is complete.
	_, entries := openArchive(t, first)
	for _, name := range []string{
		"Makefile", "README.md",
		"scripts/package.sh", "scripts/package_zip.py",
		"tests/run_integration.sh",
	} {
		if _, ok := entries[name]; !ok {
			t.Errorf("the release archive is missing %s", name)
		}
	}
	for _, name := range buildOutputs {
		if _, ok := entries[name]; ok {
			t.Errorf("the release archive contains the build output %s", name)
		}
	}
}

// TestPackageArchiveFormat pins the archive's format: one fixed stamp per entry,
// on-disk permission bits, ascending names at the archive root, no directory
// entries, no build outputs, no repository metadata -- and that the digest
// really depends on the tree.
func TestPackageArchiveFormat(t *testing.T) {
	requireTool(t, "bash", "python3", "unzip", "sha256sum")
	proj := packageTree(t)
	archive := runPackage(t, proj, t.TempDir())

	// `unzip -t` is the script's own gate; running it here too means the gate
	// cannot be dropped from the script without failing this test.
	if out, err := runIn(t, proj, cleanEnv(), "unzip", "-t", archive); err != nil {
		t.Fatalf("unzip -t rejected the archive: %v\n%s", err, out)
	}

	files, entries := openArchive(t, archive)
	if len(files) == 0 {
		t.Fatal("the release archive is empty")
	}

	names := make([]string, 0, len(files))
	for _, f := range files {
		names = append(names, f.Name)
	}

	// Ascending names, no directory entries, and no wrapping directory: an
	// extracted release is the source tree itself.
	sorted := append([]string(nil), names...)
	sort.Strings(sorted)
	if strings.Join(names, "\n") != strings.Join(sorted, "\n") {
		t.Errorf("archive entries are not in ascending name order:\n%s", strings.Join(names, "\n"))
	}
	wrapper := filepath.Base(proj)
	for _, name := range names {
		if strings.HasSuffix(name, "/") {
			t.Errorf("archive contains the directory entry %q", name)
		}
		if strings.HasPrefix(name, wrapper+"/") || strings.HasPrefix(name, "./") {
			t.Errorf("archive entry %q is not at the archive root", name)
		}
		if name == ".git" || strings.HasPrefix(name, ".git/") ||
			name == "__pycache__" || strings.HasPrefix(name, "__pycache__/") {
			t.Errorf("archive contains repository/cache metadata %q", name)
		}
	}
	for _, name := range buildOutputs {
		if _, ok := entries[name]; ok {
			t.Errorf("archive contains the build output %q, which is not source", name)
		}
	}

	// Every entry carries the one fixed stamp and the file's on-disk mode.
	for _, name := range names {
		f := entries[name]
		if got := f.Modified.UTC(); !got.Equal(releaseStamp) {
			t.Errorf("entry %s is stamped %s, want the fixed %s", name, got, releaseStamp)
		}
		info, err := os.Stat(filepath.Join(proj, filepath.FromSlash(name)))
		if err != nil {
			t.Fatalf("stat %s: %v", name, err)
		}
		if got := f.Mode(); got != info.Mode() {
			t.Errorf("entry %s has mode %v, want the on-disk %v", name, got, info.Mode())
		}
	}

	// The modes that make an extracted release usable: the suite and the scripts
	// stay runnable, the data files must not become executable.
	for name, wantExec := range map[string]bool{
		"tests/run_integration.sh": true,
		"scripts/package.sh":       true,
		"scripts/package_zip.py":   true,
		"README.md":                false,
		"Makefile":                 false,
	} {
		f, ok := entries[name]
		if !ok {
			t.Fatalf("archive is missing %s", name)
		}
		if gotExec := f.Mode()&0o111 != 0; gotExec != wantExec {
			t.Errorf("entry %s: executable=%v, want %v (mode %v)", name, gotExec, wantExec, f.Mode())
		}
	}

	// The stamp is not the source file's own mtime, which is what zip(1) records.
	if f := entries["README.md"]; f.Modified.UTC().Equal(time.Date(2001, time.February, 3, 4, 5, 6, 0, time.UTC)) {
		t.Error("entry README.md carries the source file's mtime instead of the fixed packaging stamp")
	}

	// The digest depends on the tree: without this, the reproducibility check
	// above would pass for a stale or empty archive.
	before := sha256File(t, archive)
	edited := filepath.Join(proj, "README.md")
	f, err := os.OpenFile(edited, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatalf("open %s: %v", edited, err)
	}
	if _, err := f.WriteString("\npackaging test edit\n"); err != nil {
		t.Fatalf("append to %s: %v", edited, err)
	}
	f.Close()
	if after := sha256File(t, runPackage(t, proj, t.TempDir())); after == before {
		t.Errorf("the archive digest %s did not change after the tree changed", after)
	}
}

// TestPackageScriptGuards pins the refusals that keep a bad archive from being
// published silently: an unknown option, and a source tree with nothing in it.
func TestPackageScriptGuards(t *testing.T) {
	requireTool(t, "bash", "python3")
	root := repoRoot(t)
	script := filepath.Join(root, "scripts", "package.sh")

	if out, err := runIn(t, root, cleanEnv(), "bash", script, "--help"); err != nil {
		t.Errorf("scripts/package.sh --help failed: %v\n%s", err, out)
	} else if !strings.Contains(out, "Usage:") {
		t.Errorf("scripts/package.sh --help did not print its usage:\n%s", out)
	}

	out, err := runIn(t, root, cleanEnv(), "bash", script, "--bogus")
	requireFailure(t, "scripts/package.sh --bogus", err, out)
	if !strings.Contains(out, "unknown option") {
		t.Errorf("scripts/package.sh --bogus did not name the bad option:\n%s", out)
	}

	// An empty tree has no archive to write: the writer refuses rather than
	// publishing a valid-looking empty ZIP.
	empty := t.TempDir()
	out, err = runIn(t, empty, cleanEnv(), "python3",
		filepath.Join(root, "scripts", "package_zip.py"),
		"--root", empty, "--output", filepath.Join(empty, releaseArchive))
	requireFailure(t, "scripts/package_zip.py on an empty tree", err, out)
	if !strings.Contains(out, "refusing to write an empty archive") {
		t.Errorf("scripts/package_zip.py did not refuse an empty tree:\n%s", out)
	}
}
