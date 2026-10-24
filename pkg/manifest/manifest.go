// Package manifest implements kova.toml parsing for the Kova crate system.
//
// A kova.toml file looks like:
//
//   [package]
//   name = "my_crate"
//   edition = "2024"
//
//   [dependencies]
//   # (future: external crate dependencies)
//
// If no kova.toml is found, the compiler infers the package name from the
// directory and uses main.kova (or lib.kova) as the entry point.
package manifest

import (
        "fmt"
        "os"
        "path/filepath"
        "strings"
)

// Manifest represents a parsed kova.toml file.
type Manifest struct {
        PackageName string
        Edition     string
        EntryFile   string // main.kova or lib.kova
}

// Load reads a kova.toml from the given directory. If no manifest is found,
// it returns a default manifest inferred from the directory name.
func Load(dir string) (*Manifest, error) {
        tomlPath := filepath.Join(dir, "kova.toml")
        data, err := os.ReadFile(tomlPath)
        if err != nil {
                if os.IsNotExist(err) {
                        pkgName := filepath.Base(dir)
                        if pkgName == "." || pkgName == "" {
                                pkgName = "kova_crate"
                        }
                        pkgName = strings.ReplaceAll(pkgName, "-", "_")
                        entry := findEntryPoint(dir)
                        if entry == "" {
                                return nil, fmt.Errorf("no main.kova or lib.kova found in %s", dir)
                        }
                        return &Manifest{
                                PackageName: pkgName,
                                Edition:     "2024",
                                EntryFile:   entry,
                        }, nil
                }
                return nil, err
        }
        return parseTOML(string(data), dir)
}

func findEntryPoint(dir string) string {
        for _, name := range []string{"main.kova", "lib.kova"} {
                p := filepath.Join(dir, name)
                if _, err := os.Stat(p); err == nil {
                        return p
                }
        }
        return ""
}

func parseTOML(data, dir string) (*Manifest, error) {
        m := &Manifest{Edition: "2024"}
        lines := strings.Split(data, "\n")
        section := ""
        for _, line := range lines {
                line = strings.TrimSpace(line)
                if line == "" || strings.HasPrefix(line, "#") {
                        continue
                }
                if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
                        section = strings.Trim(line, "[]")
                        continue
                }
                if section == "package" {
                        parts := strings.SplitN(line, "=", 2)
                        if len(parts) != 2 {
                                continue
                        }
                        key := strings.TrimSpace(parts[0])
                        val := strings.TrimSpace(parts[1])
                        val = strings.Trim(val, "\"'")
                        switch key {
                        case "name":
                                m.PackageName = val
                        case "edition":
                                m.Edition = val
                        }
                }
        }
        if m.PackageName == "" {
                m.PackageName = strings.ReplaceAll(filepath.Base(dir), "-", "_")
        }
        m.EntryFile = findEntryPoint(dir)
        if m.EntryFile == "" {
                return nil, fmt.Errorf("no main.kova or lib.kova found in %s", dir)
        }
        return m, nil
}
