package modloader

// Tests for loading one file that is reached through several `mod` declarations.
//
// `findModuleFile` resolves `mod a;` in the *directory* of the declaring file,
// so `b.kova` at the crate root and `main.kova` at the crate root both resolve
// `mod a;` to the same root-level a.kova. Deriving the module path from the
// importing module ("a" from main, "b::a" from b) made the loader read, parse
// and register that one file twice, and the resolver then rejected its
// declarations with a spurious "duplicate type". The module path is now derived
// from the file's location in the crate (modulePathForFile), so every
// declaration of a file names it the same way and it is loaded once.

import (
	"testing"
)

// dupFilePaths returns the file paths that appear more than once in mods.
func dupFilePaths(mods []*LoadedModule) []string {
	seen := map[string]int{}
	for _, m := range mods {
		seen[canonicalPath(m.FilePath)]++
	}
	var dups []string
	for p, n := range seen {
		if n > 1 {
			dups = append(dups, p)
		}
	}
	return dups
}

// TestLoadSiblingImportLoadsSharedFileOnce is the regression guard for a
// three-module program in which each module names the module it imports:
// main.kova declares `mod a;` and `mod b;`, and b.kova declares `mod a;` too.
// Both `mod a;` declarations name the same root-level a.kova, so it must be
// loaded (and therefore registered) exactly once.
func TestLoadSiblingImportLoadsSharedFileOnce(t *testing.T) {
	loader, mods, err := loadCrate(t, "main.kova", map[string]string{
		"main.kova": "mod a;\nmod b;\nfn main() { println(1); }\n",
		"a.kova":    "pub trait T { fn f(self) -> i32; }\n",
		"b.kova":    "mod a;\npub struct S { pub v: i32 }\n",
	})
	if err != nil {
		t.Fatalf("Load returned error: %v", err)
	}
	requireNoErrors(t, loader.bag)
	if len(mods) != 3 {
		t.Fatalf("expected 3 modules (root, a, b), got %d", len(mods))
	}
	if dups := dupFilePaths(mods); len(dups) != 0 {
		t.Errorf("loaded module list has duplicate file paths: %v", dups)
	}
	for _, path := range []string{"", "a", "b"} {
		if got := loader.State(path); got != Loaded {
			t.Errorf("State(%q) = %v, want loaded", path, got)
		}
	}
}

// TestLoadSiblingImportIsOrderIndependent pins that the module path a shared
// file receives does not depend on which declaration the loader visits first.
// `mod a; mod b;` and `mod b; mod a;` must both name the root-level a.kova "a":
// when b.kova's `mod a;` is visited first, a first-wins file dedup that kept the
// importing module's path would have named it "b::a", and the root's
// `use a::T` would then have found no module "a" at all.
func TestLoadSiblingImportIsOrderIndependent(t *testing.T) {
	cases := map[string]string{
		"a-first": "mod a;\nmod b;\nfn main() { println(1); }\n",
		"b-first": "mod b;\nmod a;\nfn main() { println(1); }\n",
	}
	for name, main := range cases {
		t.Run(name, func(t *testing.T) {
			loader, mods, err := loadCrate(t, "main.kova", map[string]string{
				"main.kova": main,
				"a.kova":    "pub trait T { fn f(self) -> i32; }\n",
				"b.kova":    "mod a;\npub struct S { pub v: i32 }\n",
			})
			if err != nil {
				t.Fatalf("Load returned error: %v", err)
			}
			requireNoErrors(t, loader.bag)
			if len(mods) != 3 {
				t.Fatalf("expected 3 modules (root, a, b), got %d", len(mods))
			}
			if dups := dupFilePaths(mods); len(dups) != 0 {
				t.Errorf("loaded module list has duplicate file paths: %v", dups)
			}
			// a.kova is a root-level file, so its module path is always "a",
			// even when b.kova's `mod a;` is the declaration that reaches it
			// first.
			if got := loader.State("a"); got != Loaded {
				t.Errorf("State(\"a\") = %v, want loaded", got)
			}
		})
	}
}

// TestLoadSharedDependencyWithTypeIsLoadedOnce is the diamond that a shared
// module declaring a *type* exercises: a.kova and b.kova both declare
// `mod shared;` for the same root-level shared.kova, which declares a struct.
// The struct must be registered once -- reaching the file twice used to produce
// two modules ("a::shared" and "b::shared") and a "duplicate type" from the
// resolver.
func TestLoadSharedDependencyWithTypeIsLoadedOnce(t *testing.T) {
	loader, mods, err := loadCrate(t, "main.kova", map[string]string{
		"main.kova":   "mod a;\nmod b;\nfn main() { println(1); }\n",
		"a.kova":      "mod shared;\npub fn ta() -> i32 { return 1; }\n",
		"b.kova":      "mod shared;\npub fn tb() -> i32 { return 2; }\n",
		"shared.kova": "pub struct Pair { pub x: i32, pub y: i32 }\n",
	})
	if err != nil {
		t.Fatalf("Load returned error: %v", err)
	}
	requireNoErrors(t, loader.bag)
	if len(mods) != 4 {
		t.Fatalf("expected 4 modules (root, a, b, shared), got %d", len(mods))
	}
	if dups := dupFilePaths(mods); len(dups) != 0 {
		t.Errorf("loaded module list has duplicate file paths: %v", dups)
	}
	for _, path := range []string{"", "a", "b", "shared"} {
		if got := loader.State(path); got != Loaded {
			t.Errorf("State(%q) = %v, want loaded", path, got)
		}
	}
}

// TestLoadDirectorySubmoduleKeepsItsDirectoryName pins that the path derivation
// still names a directory module root after its directory (foo/mod.kova -> foo)
// and a nested file after its path (foo/bar.kova -> foo::bar), so the shared-file
// fix did not disturb the ordinary nested layout.
func TestLoadDirectorySubmoduleKeepsItsDirectoryName(t *testing.T) {
	loader, mods, err := loadCrate(t, "main.kova", map[string]string{
		"main.kova":    "mod foo;\nfn main() { println(1); }\n",
		"foo/mod.kova": "mod bar;\npub fn f() -> i32 { return 1; }\n",
		"foo/bar.kova": "pub fn g() -> i32 { return 2; }\n",
	})
	if err != nil {
		t.Fatalf("Load returned error: %v", err)
	}
	requireNoErrors(t, loader.bag)
	if len(mods) != 3 {
		t.Fatalf("expected 3 modules (root, foo, foo::bar), got %d", len(mods))
	}
	for _, path := range []string{"", "foo", "foo::bar"} {
		if got := loader.State(path); got != Loaded {
			t.Errorf("State(%q) = %v, want loaded", path, got)
		}
	}
}
