package sema

import (
	"sort"
	"testing"

	"github.com/kova/kova-compiler/pkg/ast"
	"github.com/kova/kova-compiler/pkg/diagnostics"
	"github.com/kova/kova-compiler/pkg/parser"
	"github.com/kova/kova-compiler/pkg/source"
)

// Tests for PRD p2-01, Rust-style path and use ergonomics.
//
// Every test here compiles a small multi-file project through the real front
// end (AnalyzeModules), the way `kova check main.kova` does. The module the
// import is written in is listed first, and its module path is "" (the crate
// root), so `crate::` prefixes and relative spellings are both exercised.

// analyzeUseProject compiles a set of files. The entry point is always the file
// named "main" (module path ""), every other file is a top-level module named
// after its file.
func analyzeUseProject(t *testing.T, files map[string]string) (*diagnostics.Bag, *Program) {
	t.Helper()
	names := make([]string, 0, len(files))
	for name := range files {
		if name != "main" {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	names = append([]string{"main"}, names...)

	bag := diagnostics.NewBag()
	asts := make([]*ast.File, 0, len(names))
	paths := make([]string, 0, len(names))
	for _, name := range names {
		asts = append(asts, parser.New(source.New(name+".kova", files[name]), bag).ParseFile())
		if name == "main" {
			paths = append(paths, "")
			continue
		}
		paths = append(paths, name)
	}
	return bag, AnalyzeModules(asts, paths, bag)
}

// errorCodes lists the diagnostic codes a program produced.
func errorCodes(bag *diagnostics.Bag) []string {
	out := make([]string, 0, len(bag.All()))
	for _, d := range bag.All() {
		out = append(out, string(d.Code))
	}
	return out
}

// hasCode reports whether the bag holds a diagnostic with the given code.
func hasCode(bag *diagnostics.Bag, code diagnostics.Code) bool {
	for _, d := range bag.All() {
		if d.Code == code {
			return true
		}
	}
	return false
}

// moduleUseImports returns the import bindings of the module with the given
// full path.
func moduleUseImports(t *testing.T, prog *Program, fullPath string) map[string]*UseImport {
	t.Helper()
	for _, m := range prog.Modules {
		if m.FullPath == fullPath {
			return m.UseImports
		}
	}
	t.Fatalf("module %q not found in program", fullPath)
	return nil
}

const useUtilsSrc = `
pub fn add(a: i32, b: i32) -> i32 { return a + b; }
pub fn plus(a: i32, b: i32) -> i32 { return a + b + 1; }
pub struct Widget { pub w: i32 }
pub const LIMIT: i32 = 7;
fn secret() -> i32 { return 1; }
`

// TestGroupedUseTreeBindsEveryMember is the direct regression test for grouped
// imports. Before the use tree was expanded, `use utils::{add, plus as
// increment};` parsed without a complaint and bound *nothing*: the first
// `Parts` list of the declaration ("utils") was the only thing the resolver
// read, so the call to `add` failed later with `E-CALL-114 unknown function
// add` -- a message that never mentions the import that did not happen.
func TestGroupedUseTreeBindsEveryMember(t *testing.T) {
	mainSrc := `
mod utils;
use utils::{add, plus as increment, LIMIT};

fn main() -> i32 {
    return add(5, 10) + increment(0, 0) + LIMIT;
}
`
	bag, prog := analyzeUseProject(t, map[string]string{"main": mainSrc, "utils": useUtilsSrc})
	if bag.HasErrors() {
		t.Fatalf("grouped import must bind every member, got: %v", bag.All())
	}
	imports := moduleUseImports(t, prog, "")
	for local, want := range map[string]string{
		"add":       "add",
		"increment": "plus",
		"LIMIT":     "LIMIT",
	} {
		ui, ok := imports[local]
		if !ok {
			t.Fatalf("grouped import did not bind %q (bindings: %v)", local, importKeys(imports))
		}
		if ui.SourceModule != "utils" || ui.OriginalName != want {
			t.Fatalf("binding %q = %s::%s, want utils::%s", local, ui.SourceModule, ui.OriginalName, want)
		}
	}
	if len(imports) != 3 {
		t.Fatalf("grouped import bound %v, want exactly three names", importKeys(imports))
	}
}

// importKeys lists the local names of an import map, for failure messages.
func importKeys(imports map[string]*UseImport) []string {
	out := make([]string, 0, len(imports))
	for k := range imports {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// TestUseAliasWorksInTypeAndValuePosition covers PRD p2-01 section 13,
// "aliases work in type and value positions". One alias names a type, another
// an item of the same module, and both are used.
func TestUseAliasWorksInTypeAndValuePosition(t *testing.T) {
	mainSrc := `
mod utils;
use utils::{Widget as W, add as sum};

fn make() -> W { return W { w: 4 }; }

fn main() -> i32 {
    let wid: W = make();
    return sum(wid.w, 1);
}
`
	bag, _ := analyzeUseProject(t, map[string]string{"main": mainSrc, "utils": useUtilsSrc})
	if bag.HasErrors() {
		t.Fatalf("aliases must work in type and value position, got: %v", bag.All())
	}
}

// TestUseSelfMemberImportsModule covers "`self` imports the module": the `self`
// member of a nested group names the module the group is written in, so
// `io::{self, shout}` binds both the module `io` and its function `shout`, and
// the module binding can be used as a path qualifier.
func TestUseSelfMemberImportsModule(t *testing.T) {
	ioSrc := `
pub mod nested;
pub fn shout() -> i32 { return 1; }
`
	nestedSrc := `
pub fn inner() -> i32 { return 2; }
`
	mainSrc := `
mod io;
use crate::io::{self, shout};

fn main() -> i32 {
    return shout() + io::nested::inner();
}
`
	bag, prog := analyzeUseProject(t, map[string]string{
		"main": mainSrc, "io": ioSrc, "nested": nestedSrc,
	})
	// `nested` is a file of the crate declared by io.kova; the modloader is
	// not part of this harness, so drive the import through the module path
	// the entry file sees.
	if bag.HasErrors() {
		t.Fatalf("`self` member must import the module, got: %v", bag.All())
	}
	imports := moduleUseImports(t, prog, "")
	ui, ok := imports["io"]
	if !ok {
		t.Fatalf("`self` member did not bind the module (bindings: %v)", importKeys(imports))
	}
	if !ui.IsModule {
		t.Fatalf("`self` member bound %q as an item, want the module itself", ui.LocalName)
	}
}

// TestNestedGroupImportsInnermostMember covers the nested-group spelling from
// PRD p2-01 section 7: `use crate::{utils::{add, plus as inc}}`. One
// declaration, two levels of group, two bindings carrying the full prefix.
func TestNestedGroupImportsInnermostMember(t *testing.T) {
	mainSrc := `
mod utils;
use crate::{utils::{add, plus as inc}};

fn main() -> i32 {
    return add(1, 2) + inc(0, 0);
}
`
	bag, prog := analyzeUseProject(t, map[string]string{"main": mainSrc, "utils": useUtilsSrc})
	if bag.HasErrors() {
		t.Fatalf("nested group member must resolve, got: %v", bag.All())
	}
	imports := moduleUseImports(t, prog, "")
	for local, want := range map[string]string{"add": "add", "inc": "plus"} {
		ui, ok := imports[local]
		if !ok {
			t.Fatalf("nested group did not bind %q (bindings: %v)", local, importKeys(imports))
		}
		if ui.SourceModule != "utils" || ui.OriginalName != want {
			t.Fatalf("binding %q = %s::%s, want utils::%s", local, ui.SourceModule, ui.OriginalName, want)
		}
	}
}

// TestReexportVisibleDownstream covers PRD p2-01 section 13, "re-exports are
// visible to downstream modules". `facade` republishes an item declared in
// `api`, and the entry module reaches it through the facade only.
func TestReexportVisibleDownstream(t *testing.T) {
	apiSrc := `
pub fn client() -> i32 { return 5; }
pub struct Session { pub id: i32 }
`
	facadeSrc := `
pub use crate::api::client;
pub use crate::api::Session as ApiSession;
`
	mainSrc := `
mod api;
mod facade;
use crate::facade::{client, ApiSession};

fn main() -> i32 {
    let s: ApiSession = ApiSession { id: 1 };
    return client() + s.id;
}
`
	bag, _ := analyzeUseProject(t, map[string]string{
		"main": mainSrc, "api": apiSrc, "facade": facadeSrc,
	})
	if bag.HasErrors() {
		t.Fatalf("re-exported items must be visible downstream, got: %v", bag.All())
	}
}

// TestReexportedModuleIsVisibleDownstream covers the module half of the same
// rule: `pub use crate::io::{self}` republishes a *module*, so a downstream
// `use facade::io::shout` has to walk through the re-export.
func TestReexportedModuleIsVisibleDownstream(t *testing.T) {
	ioSrc := `
pub fn shout() -> i32 { return 3; }
`
	facadeSrc := `
pub use crate::io::{self};
`
	mainSrc := `
mod io;
mod facade;
use crate::facade::io::{shout};

fn main() -> i32 {
    return shout();
}
`
	bag, _ := analyzeUseProject(t, map[string]string{
		"main": mainSrc, "io": ioSrc, "facade": facadeSrc,
	})
	if bag.HasErrors() {
		t.Fatalf("re-exported module must be reachable, got: %v", bag.All())
	}
}

// TestUseUnresolvedItemDiagnostic covers PRD p2-01 section 12: a path whose
// module resolves but whose item does not is reported as E-USE-UNRESOLVED, and
// the message names the member as written.
func TestUseUnresolvedItemDiagnostic(t *testing.T) {
	mainSrc := `
mod utils;
use utils::nope;

fn main() -> i32 { return 0; }
`
	bag, _ := analyzeUseProject(t, map[string]string{"main": mainSrc, "utils": useUtilsSrc})
	if !hasCode(bag, diagnostics.EUseUnresolved) {
		t.Fatalf("want E-USE-UNRESOLVED, got: %v", bag.All())
	}
}

// TestUseUnresolvedModuleDiagnostic keeps the module-level message: a path
// whose module does not exist is an unresolved *module* path, which is what
// E-NAME-007 has always meant.
func TestUseUnresolvedModuleDiagnostic(t *testing.T) {
	mainSrc := `
use nope::Thing;

fn main() -> i32 { return 0; }
`
	bag, _ := analyzeUseProject(t, map[string]string{"main": mainSrc})
	if !hasCode(bag, diagnostics.EName007) {
		t.Fatalf("want E-NAME-007 for an unresolved module, got: %v", bag.All())
	}
}

// TestUseDuplicateNameDiagnostic covers PRD p2-01 section 8: "duplicate imports
// with different aliases are allowed; duplicate names are not". The same name
// reaching two different items is the error.
func TestUseDuplicateNameDiagnostic(t *testing.T) {
	mainSrc := `
mod utils;
use utils::{add, plus as add};

fn main() -> i32 { return add(1, 2); }
`
	bag, _ := analyzeUseProject(t, map[string]string{"main": mainSrc, "utils": useUtilsSrc})
	if !hasCode(bag, diagnostics.EUseDup) {
		t.Fatalf("want E-USE-DUP, got: %v", bag.All())
	}
}

// TestUseSameImportTwiceIsNotDuplicate is the other half of that rule: naming
// the same item twice under the same name is redundant, not an error.
func TestUseSameImportTwiceIsNotDuplicate(t *testing.T) {
	mainSrc := `
mod utils;
use utils::add;
use utils::add;

fn main() -> i32 { return add(1, 2); }
`
	bag, _ := analyzeUseProject(t, map[string]string{"main": mainSrc, "utils": useUtilsSrc})
	if bag.HasErrors() {
		t.Fatalf("importing the same item twice must stay valid, got: %v", bag.All())
	}
}

// TestUsePrivateItemDiagnostic covers E-USE-VIS: a private item cannot be
// imported into another module. The import site is where the program is wrong,
// so that is where it is reported -- not at the first use of the name.
func TestUsePrivateItemDiagnostic(t *testing.T) {
	mainSrc := `
mod utils;
use utils::secret;

fn main() -> i32 { return secret(); }
`
	bag, _ := analyzeUseProject(t, map[string]string{"main": mainSrc, "utils": useUtilsSrc})
	if !hasCode(bag, diagnostics.EUseVis) {
		t.Fatalf("want E-USE-VIS, got: %v", bag.All())
	}
}

// TestUseGlobRejected covers PRD p2-01 section 5: glob imports are not enabled,
// so `use utils::*` is refused by name rather than silently binding nothing.
func TestUseGlobRejected(t *testing.T) {
	mainSrc := `
mod utils;
use utils::*;

fn main() -> i32 { return 0; }
`
	bag, _ := analyzeUseProject(t, map[string]string{"main": mainSrc, "utils": useUtilsSrc})
	if !hasCode(bag, diagnostics.EUseGlob) {
		t.Fatalf("want E-USE-GLOB, got: %v", bag.All())
	}
}

// TestUseReexportCycleDiagnostic covers PRD p2-01 section 16, "import cycles
// must be detected deterministically". Two facades that republish each other's
// item form a cycle; following it must stop with E-USE-CYCLE instead of
// recursing.
func TestUseReexportCycleDiagnostic(t *testing.T) {
	oneSrc := `
pub use crate::two::thing;
`
	twoSrc := `
pub use crate::one::thing;
`
	mainSrc := `
mod one;
mod two;
use crate::one::thing;

fn main() -> i32 { return 0; }
`
	bag, _ := analyzeUseProject(t, map[string]string{
		"main": mainSrc, "one": oneSrc, "two": twoSrc,
	})
	if !hasCode(bag, diagnostics.EUseCycle) {
		t.Fatalf("want E-USE-CYCLE, got: %v", bag.All())
	}
}

// TestBrokenReexportChainIsNotACycle pins the difference between a re-export
// chain that ends nowhere and one that loops. Both used to reach the "cycle"
// branch, so a facade republishing a name the source module does not declare
// was reported as a self-referential cycle -- a message that sends the reader
// looking for a loop that is not there.
func TestBrokenReexportChainIsNotACycle(t *testing.T) {
	apiSrc := `
pub fn client() -> i32 { return 5; }
`
	facadeSrc := `
pub use crate::api::missing;
`
	mainSrc := `
mod api;
mod facade;
use crate::facade::missing;

fn main() -> i32 { return 0; }
`
	bag, _ := analyzeUseProject(t, map[string]string{
		"main": mainSrc, "api": apiSrc, "facade": facadeSrc,
	})
	if !hasCode(bag, diagnostics.EUseUnresolved) {
		t.Fatalf("want E-USE-UNRESOLVED for a chain that ends nowhere, got: %v", codes(bag))
	}
	if hasCode(bag, diagnostics.EUseCycle) {
		t.Fatalf("a chain that ends nowhere is not a cycle, got: %v", codes(bag))
	}
}

// codes lists the diagnostic codes a program produced, for failure messages.
func codes(bag *diagnostics.Bag) []string { return errorCodes(bag) }

// TestUseSuperPrefixReachesParentModule covers the `super::` prefix: a module
// imports an item from its own parent rather than from the crate root.
func TestUseSuperPrefixReachesParentModule(t *testing.T) {
	mainSrc := `
pub fn root_item() -> i32 { return 9; }
pub mod child {
    use super::root_item;

    pub fn call() -> i32 { return root_item(); }
}
fn main() -> i32 { return child::call(); }
`
	bag, _ := analyzeUseProject(t, map[string]string{"main": mainSrc})
	if bag.HasErrors() {
		t.Fatalf("`super::` must reach the parent module, got: %v", bag.All())
	}
}
