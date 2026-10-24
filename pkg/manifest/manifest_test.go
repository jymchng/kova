package manifest

import (
        "os"
        "path/filepath"
        "strings"
        "testing"
)

func writeManifest(t *testing.T, dir, content string) {
        t.Helper()
        if dir == "" {
                dir = t.TempDir()
        }
        if err := os.MkdirAll(dir, 0755); err != nil {
                t.Fatal(err)
        }
        if err := os.WriteFile(filepath.Join(dir, "kova.toml"), []byte(content), 0644); err != nil {
                t.Fatal(err)
        }
        if err := os.WriteFile(filepath.Join(dir, "main.kova"), []byte("fn main() {}\n"), 0644); err != nil {
                t.Fatal(err)
        }
}

func TestLoadWithFullManifest(t *testing.T) {
        dir := t.TempDir()
        writeManifest(t, dir, `[package]
name = "my_crate"
edition = "2025"
`)
        m, err := Load(dir)
        if err != nil {
                t.Fatalf("Load returned error: %v", err)
        }
        if m.PackageName != "my_crate" {
                t.Errorf("PackageName = %q, want %q", m.PackageName, "my_crate")
        }
        if m.Edition != "2025" {
                t.Errorf("Edition = %q, want %q", m.Edition, "2025")
        }
        if !strings.HasSuffix(m.EntryFile, "main.kova") {
                t.Errorf("EntryFile = %q, want suffix main.kova", m.EntryFile)
        }
}

func TestLoadWithLibEntry(t *testing.T) {
        dir := t.TempDir()
        writeManifest(t, dir, `[package]
name = "lib_crate"
`)
        // Add lib.kova instead of main.kova
        if err := os.WriteFile(filepath.Join(dir, "lib.kova"), []byte("fn lib() {}\n"), 0644); err != nil {
                t.Fatal(err)
        }
        os.Remove(filepath.Join(dir, "main.kova"))
        m, err := Load(dir)
        if err != nil {
                t.Fatalf("Load returned error: %v", err)
        }
        if !strings.HasSuffix(m.EntryFile, "lib.kova") {
                t.Errorf("EntryFile = %q, want suffix lib.kova", m.EntryFile)
        }
}

func TestLoadNoManifest(t *testing.T) {
        dir := t.TempDir()
        // No kova.toml — should infer package name from directory
        if err := os.WriteFile(filepath.Join(dir, "main.kova"), []byte("fn main() {}\n"), 0644); err != nil {
                t.Fatal(err)
        }
        m, err := Load(dir)
        if err != nil {
                t.Fatalf("Load returned error: %v", err)
        }
        // Package name should be derived from directory basename
        expected := filepath.Base(dir)
        if m.PackageName != expected {
                t.Errorf("PackageName = %q, want %q", m.PackageName, expected)
        }
        if m.Edition != "2024" {
                t.Errorf("Edition = %q, want %q", m.Edition, "2024")
        }
}

func TestLoadNoEntryFile(t *testing.T) {
        dir := t.TempDir()
        // No kova.toml, no main.kova / lib.kova — should fail
        _, err := Load(dir)
        if err == nil {
                t.Fatal("Load should return error when no entry file exists")
        }
        if !strings.Contains(err.Error(), "no main.kova or lib.kova") {
                t.Errorf("expected 'no main.kova or lib.kova' in error, got: %v", err)
        }
}

func TestLoadWithDashInDir(t *testing.T) {
        // Directory with dash should be sanitized (dashes -> underscores) in package name
        dir := t.TempDir()
        // Rename temp dir to one with a dash
        dashDir := filepath.Join(filepath.Dir(dir), "my-pkg")
        os.MkdirAll(dashDir, 0755)
        defer os.RemoveAll(dashDir)
        if err := os.WriteFile(filepath.Join(dashDir, "main.kova"), []byte("fn main() {}\n"), 0644); err != nil {
                t.Fatal(err)
        }
        m, err := Load(dashDir)
        if err != nil {
                t.Fatalf("Load returned error: %v", err)
        }
        if m.PackageName != "my_pkg" {
                t.Errorf("PackageName = %q, want %q", m.PackageName, "my_pkg")
        }
}

func TestLoadManifestNoEntryFile(t *testing.T) {
        dir := t.TempDir()
        // Manifest present, but no main.kova or lib.kova
        if err := os.WriteFile(filepath.Join(dir, "kova.toml"), []byte(`[package]
name = "missing_entry"
`), 0644); err != nil {
                t.Fatal(err)
        }
        _, err := Load(dir)
        if err == nil {
                t.Fatal("Load should return error when no entry file exists")
        }
}

func TestLoadManifestNoNameInfersFromDir(t *testing.T) {
        dir := t.TempDir()
        writeManifest(t, dir, `[package]
edition = "2024"
`)
        m, err := Load(dir)
        if err != nil {
                t.Fatalf("Load returned error: %v", err)
        }
        expected := filepath.Base(dir)
        if m.PackageName != expected {
                t.Errorf("PackageName = %q, want %q (inferred from dir)", m.PackageName, expected)
        }
}

func TestLoadManifestWithComments(t *testing.T) {
        dir := t.TempDir()
        writeManifest(t, dir, `# top-level comment
[package]
# comment in section
name = "commented_pkg"
edition = "2024"
`)
        m, err := Load(dir)
        if err != nil {
                t.Fatalf("Load returned error: %v", err)
        }
        if m.PackageName != "commented_pkg" {
                t.Errorf("PackageName = %q, want %q", m.PackageName, "commented_pkg")
        }
}

func TestLoadManifestWithQuotedValues(t *testing.T) {
        dir := t.TempDir()
        writeManifest(t, dir, `[package]
name = 'single_quoted'
edition = "double_quoted"
`)
        m, err := Load(dir)
        if err != nil {
                t.Fatalf("Load returned error: %v", err)
        }
        if m.PackageName != "single_quoted" {
                t.Errorf("PackageName = %q, want %q", m.PackageName, "single_quoted")
        }
        if m.Edition != "double_quoted" {
                t.Errorf("Edition = %q, want %q", m.Edition, "double_quoted")
        }
}
