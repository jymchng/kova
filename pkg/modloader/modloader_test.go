package modloader

import (
        "os"
        "path/filepath"
        "testing"

        "github.com/kova/kova-compiler/pkg/diagnostics"
)

func writeFile(t *testing.T, path, content string) {
        t.Helper()
        if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
                t.Fatal(err)
        }
        if err := os.WriteFile(path, []byte(content), 0644); err != nil {
                t.Fatal(err)
        }
}

func TestLoadSingleFile(t *testing.T) {
        dir := t.TempDir()
        entry := filepath.Join(dir, "main.kova")
        writeFile(t, entry, `fn main() { println("hello") }`)
        bag := diagnostics.NewBag()
        loader := New(dir, bag)
        mods, err := loader.Load(entry)
        if err != nil {
                t.Fatalf("Load returned error: %v", err)
        }
        if len(mods) != 1 {
                t.Fatalf("expected 1 module, got %d", len(mods))
        }
        if mods[0].ModulePath != "" {
                t.Errorf("ModulePath = %q, want empty (root)", mods[0].ModulePath)
        }
        if mods[0].FilePath != entry {
                t.Errorf("FilePath = %q, want %q", mods[0].FilePath, entry)
        }
}

func TestLoadWithSubmodule(t *testing.T) {
        dir := t.TempDir()
        entry := filepath.Join(dir, "main.kova")
        writeFile(t, entry, `
mod utils;
fn main() { utils::helper(); }
`)
        writeFile(t, filepath.Join(dir, "utils.kova"), `
pub fn helper() -> i32 { return 42; }
`)
        bag := diagnostics.NewBag()
        loader := New(dir, bag)
        mods, err := loader.Load(entry)
        if err != nil {
                t.Fatalf("Load returned error: %v", err)
        }
        if len(mods) != 2 {
                t.Fatalf("expected 2 modules (root + utils), got %d", len(mods))
        }
        // Find the utils module
        var utils *LoadedModule
        for _, m := range mods {
                if m.ModulePath == "utils" {
                        utils = m
                        break
                }
        }
        if utils == nil {
                t.Fatalf("expected a 'utils' module, got: %+v", mods)
        }
        if !filepath.IsAbs(utils.FilePath) && utils.FilePath != filepath.Join(dir, "utils.kova") {
                t.Errorf("utils.FilePath = %q", utils.FilePath)
        }
}

func TestLoadWithDirectorySubmodule(t *testing.T) {
        dir := t.TempDir()
        entry := filepath.Join(dir, "main.kova")
        writeFile(t, entry, `
mod math;
fn main() {}
`)
        writeFile(t, filepath.Join(dir, "math", "mod.kova"), `
pub fn add(a: i32, b: i32) -> i32 { return a + b; }
`)
        bag := diagnostics.NewBag()
        loader := New(dir, bag)
        mods, err := loader.Load(entry)
        if err != nil {
                t.Fatalf("Load returned error: %v", err)
        }
        if len(mods) != 2 {
                t.Fatalf("expected 2 modules, got %d", len(mods))
        }
}

func TestLoadWithMissingSubmodule(t *testing.T) {
        // A `mod foo;` whose file/directory is absent is a broken reference and
        // must be reported at the `mod` declaration itself. It used to be
        // silently skipped: pkg/parser stored the module name in ModDecl.Path
        // (`mod missing;` -> Path = "missing") and the loader read any non-empty
        // Path as "this import is resolved elsewhere, skip it", so the
        // `module not found` branch was unreachable and the crate type-checked
        // successfully.
        dir := t.TempDir()
        entry := filepath.Join(dir, "main.kova")
        writeFile(t, entry, `
mod missing;
fn main() {}
`)
        bag := diagnostics.NewBag()
        loader := New(dir, bag)
        mods, err := loader.Load(entry)
        if err != nil {
                t.Fatalf("Load returned error: %v", err)
        }
        // The entry file itself is still loaded -- only the unresolvable import
        // is dropped -- so the user sees the error next to the rest of the file
        // instead of a silently successful compile.
        if len(mods) != 1 {
                t.Fatalf("expected 1 module (root only), got %d", len(mods))
        }
        errs := bag.Errors()
        if len(errs) != 1 {
                t.Fatalf("expected exactly 1 diagnostic, got %d: %v", len(errs), messages(bag))
        }
        const want = "module 'missing' not found: no missing.kova or missing/mod.kova found"
        if errs[0].Message != want {
                t.Errorf("message = %q, want %q", errs[0].Message, want)
        }
        // The span is the `mod` declaration (line 2: the raw string above starts
        // with a newline), not the end of the file or a later use site.
        if filepath.Base(errs[0].Span.Start.File) != "main.kova" || errs[0].Span.Start.Line != 2 {
                t.Errorf("diagnostic at %s:%d, want main.kova:2",
                        errs[0].Span.Start.File, errs[0].Span.Start.Line)
        }
        // A root that did not load completely is never reported as Loaded.
        if state := loader.State(""); state == Loaded {
                t.Errorf("State(%q) = loaded, want not loaded for a root with a missing module", "")
        }
}

func TestLoadNonExistentEntry(t *testing.T) {
        dir := t.TempDir()
        bag := diagnostics.NewBag()
        loader := New(dir, bag)
        _, err := loader.Load(filepath.Join(dir, "nonexistent.kova"))
        if err == nil {
                t.Fatal("Load should return error for non-existent entry file")
        }
}

func TestLoadDirectory(t *testing.T) {
        dir := t.TempDir()
        writeFile(t, filepath.Join(dir, "main.kova"), `fn main() {}`)
        writeFile(t, filepath.Join(dir, "utils.kova"), `pub fn helper() {}`)
        bag := diagnostics.NewBag()
        mods, err := LoadDirectory(dir, bag)
        if err != nil {
                t.Fatalf("LoadDirectory returned error: %v", err)
        }
        if len(mods) != 2 {
                t.Fatalf("expected 2 modules, got %d", len(mods))
        }
        // Verify module path naming: main.kova has empty path, utils.kova has "utils"
        paths := map[string]bool{}
        for _, m := range mods {
                paths[m.ModulePath] = true
        }
        if !paths[""] {
                t.Errorf("expected root module path (empty), got: %v", paths)
        }
        if !paths["utils"] {
                t.Errorf("expected utils module path, got: %v", paths)
        }
}

func TestLoadDirectoryNested(t *testing.T) {
        dir := t.TempDir()
        writeFile(t, filepath.Join(dir, "main.kova"), `fn main() {}`)
        writeFile(t, filepath.Join(dir, "sub", "mod.kova"), `pub fn sub_fn() {}`)
        bag := diagnostics.NewBag()
        mods, err := LoadDirectory(dir, bag)
        if err != nil {
                t.Fatalf("LoadDirectory returned error: %v", err)
        }
        if len(mods) != 2 {
                t.Fatalf("expected 2 modules, got %d", len(mods))
        }
        // The sub module path should contain "::" since it's in a subdirectory
        var hasSub bool
        for _, m := range mods {
                if m.ModulePath == "sub::mod" {
                        hasSub = true
                }
        }
        if !hasSub {
                t.Errorf("expected module path 'sub::mod', got paths: %v", mods)
        }
}

func TestLoadDirectoryNonExistent(t *testing.T) {
        bag := diagnostics.NewBag()
        _, err := LoadDirectory("/nonexistent/directory", bag)
        if err == nil {
                t.Fatal("LoadDirectory should return error for non-existent directory")
        }
}

func TestLoadDuplicateSubmodule(t *testing.T) {
        // Loading the same module twice should not produce duplicates
        dir := t.TempDir()
        entry := filepath.Join(dir, "main.kova")
        writeFile(t, entry, `
mod utils;
mod utils;
fn main() {}
`)
        writeFile(t, filepath.Join(dir, "utils.kova"), `pub fn helper() {}`)
        bag := diagnostics.NewBag()
        loader := New(dir, bag)
        mods, err := loader.Load(entry)
        if err != nil {
                t.Fatalf("Load returned error: %v", err)
        }
        // Should be 2 modules even with the duplicate `mod utils;` because
        // the loader deduplicates by ModulePath.
        if len(mods) != 2 {
                t.Errorf("expected 2 modules (root + utils, deduped), got %d", len(mods))
        }
}
