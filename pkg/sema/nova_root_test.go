package sema

import (
	"strings"
	"testing"

	"github.com/kova/kova-compiler/pkg/diagnostics"
)

// Tests for the `nova::` root prefix.
//
// A program is a tree of modules; `nova::a::b` names `a::b` from the root of
// that tree instead of from the module the path is written in. The compiler
// used to accept only the older spelling, and accepted it *by accident*: the
// root word was kept as an ordinary first segment, resolved to nothing, and the
// individual callers' last-segment fallbacks then found the item anyway. That
// made `crate::right::value` print left's `value` -- the same silent
// wrong-target failure the import precedence rule exists to prevent.
//
// So the root prefix is now read as a prefix: stripped, and the rest resolved
// root-relative. These tests pin the selection, not merely that something named
// `value` resolved.

// novaRootProject is the two-module program the tests below use: both modules
// declare a `value`, so a path that resolves to the wrong module is visible in
// the number the function would return rather than in a diagnostic.
func novaRootProject(main string) map[string]string {
	return map[string]string{
		"main": main,
		"left": `pub fn value() -> i32 { return 99; }`,
		"right": `pub fn value() -> i32 { return 2; }
pub struct Item { pub m: i32 }`,
	}
}

// TestNovaRootPrefixBindsTheNamedItem is the plain positive case: the prefix
// resolves, and the name it binds is the one the path named.
func TestNovaRootPrefixBindsTheNamedItem(t *testing.T) {
	bag, prog := analyzeUseProject(t, novaRootProject(`
mod left;
mod right;

use nova::right::value;
`))
	if bag.HasErrors() {
		t.Fatalf("`use nova::right::value;` must compile, got: %v", bag.All())
	}
	// `nova` is a prefix here, not a module called `nova`: the retired-prefix
	// diagnostic must not fire on the current spelling.
	if hasCode(bag, diagnostics.EName008) {
		t.Fatalf("`nova::` was read as a retired prefix: %v", bag.All())
	}
	if imp := moduleUseImports(t, prog, "")["value"]; imp == nil {
		t.Fatalf("`use nova::right::value;` bound nothing")
	}
}

func TestNovaRootPrefixSelectsBetweenSameNamedItems(t *testing.T) {
	main := `
mod left;
mod right;

use nova::right::value;

fn main() -> i32 {
    return value();
}
`
	bag, prog := analyzeUseProject(t, map[string]string{
		"main":  main,
		"left":  `pub fn value() -> i32 { return 99; }`,
		"right": `pub fn value() -> i32 { return 2; }`,
	})
	if bag.HasErrors() {
		t.Fatalf("`use nova::right::value;` must compile, got: %v", bag.All())
	}
	imp := moduleUseImports(t, prog, "")["value"]
	if imp == nil {
		t.Fatalf("`use nova::right::value;` bound nothing")
	}
	if imp.SourceModule != "right" || imp.OriginalName != "value" {
		t.Fatalf("`use nova::right::value;` bound %s::%s, want right::value",
			imp.SourceModule, imp.OriginalName)
	}
}

func TestNovaRootPrefixResolvesQualifiedType(t *testing.T) {
	bag, _ := analyzeUseProject(t, novaRootProject(`
mod left;
mod right;

fn main() {
    let it: nova::right::Item = nova::right::Item { m: 7 };
    println(it.m);
}
`))
	if bag.HasErrors() {
		t.Fatalf("a `nova::`-qualified type path must resolve, got: %v", bag.All())
	}
}

// TestRetiredRootPrefixIsRejected pins the other half of the rename: the old
// spelling is not an alias, and it is not a name that happens to be undefined.
// It is reported with E-NAME-008, whose message names the replacement, and the
// import it was written for binds nothing.
func TestRetiredRootPrefixIsRejected(t *testing.T) {
	bag, prog := analyzeUseProject(t, novaRootProject(`
mod left;
mod right;

use crate::right::value;
`))
	if !hasCode(bag, diagnostics.EName008) {
		t.Fatalf("`use crate::right::value;` must report E-NAME-008, got: %v", bag.All())
	}
	for _, m := range prog.Modules {
		if m.UseImports["value"] != nil {
			t.Fatalf("`use crate::right::value;` must bind nothing, but module %q bound it", m.FullPath)
		}
	}
	var msg string
	for _, d := range bag.All() {
		if d.Code == diagnostics.EName008 {
			msg = d.Message
		}
	}
	if !strings.Contains(msg, "nova::") {
		t.Errorf("E-NAME-008 must name the replacement `nova::`, got %q", msg)
	}
}

// TestRetiredRootPrefixRejectedInExpressionAndTypePath covers the two positions
// a path can take outside a `use`. Both used to *work* through a last-segment
// fallback, which is exactly why rejecting only the `use` spelling would have
// left the old form silently accepted in half the language.
func TestRetiredRootPrefixRejectedInExpressionAndTypePath(t *testing.T) {
	for _, tc := range []struct {
		name string
		main string
	}{
		{"expression", `
mod right;

fn main() {
    println(crate::right::value());
}
`},
		{"type", `
mod right;

fn main() {
    let it: crate::right::Item = crate::right::Item { m: 1 };
    println(it.m);
}
`},
		{"pattern", `
mod right;
use right::Item;
enum E { V(Item) }

fn main() {
    let e = E::V(Item { m: 1 });
    match e {
        crate::E::V(it) => println(it.m),
    }
}
`},
	} {
		bag, _ := analyzeUseProject(t, novaRootProject(tc.main))
		if !hasCode(bag, diagnostics.EName008) {
			t.Errorf("%s position: the retired root prefix must report E-NAME-008, got: %v", tc.name, bag.All())
		}
	}
}
