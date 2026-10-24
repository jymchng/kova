package sema

import (
	"strings"
	"testing"

	"github.com/kova/kova-compiler/pkg/diagnostics"
)

// Tests for `const` visibility.
//
// The resolver registered every constant in Symbols.Consts by its mangled path
// regardless of visibility (`pkg/sema/resolver.go`'s resolveConst), so a
// non-`pub` constant of another module was readable through its qualified path
// even though the analogous private function was already rejected. Both doors
// leaked: the ordinary expression path (`m::SECRET`, via constRefFor) and the
// compile-time integer path (`[i32; m::SECRET]` / `[7; m::SECRET]`, via
// constIntValue).
//
// The rule implemented here is the one the function path uses: a private
// declaration is not reachable from a different module. A `pub` constant, a
// constant used inside the very module that declares it, and any constant whose
// declaring module cannot be determined are always allowed.
//
// The short-name door is the mirror image, and is closed in the checker rather
// than the resolver (lookupConstName): a bare constant name resolves against the
// *declaring module's own* constants first, so a module reads its own private
// constant by short name while that name stays out of scope everywhere else, and
// the program-wide short-name slot keeps exactly the reach it had.
//
// Pinned executably by tests/integration/test_const_private_qualified and
// test_const_private_array_len (negative), test_const_private_same_module and
// test_const_private_short_name_other_module, and by the tests below.

// constPrivateError is the tail of the diagnostic the check emits; the
// integration fixtures match the same text as a substring, so keep the two in
// step.
const constPrivateError = "is private and cannot be accessed from module"

// errorCountContaining counts the error diagnostics whose message contains
// substr.
func errorCountContaining(bag *diagnostics.Bag, substr string) int {
	n := 0
	for _, d := range bag.Errors() {
		if strings.Contains(d.Message, substr) {
			n++
		}
	}
	return n
}

// TestConstPrivateQualifiedUseRejected is the reported reproduction: a private
// constant of another module must not fold to its value through its qualified
// path.
func TestConstPrivateQualifiedUseRejected(t *testing.T) {
	modSrc := `const SECRET: i32 = 7
fn hidden() -> i32 { return 8 }
pub fn ok() -> i32 { return 1 }
`
	mainSrc := `mod m
fn main() { println(m::SECRET) }
`
	bag, _ := analyzeModulePair(t, "m", modSrc, mainSrc)
	requireErrorContaining(t, bag, "constant m::SECRET "+constPrivateError)
	if n := errorCountContaining(bag, constPrivateError); n != 1 {
		t.Fatalf("expected exactly 1 privacy error, got %d: %v", n, bag.Errors())
	}
}

// TestConstPrivateArrayLengthRejected covers the second door: the constant is
// resolved by the compile-time integer evaluator for the length of an array
// type, which is a separate lookup from the expression path. Before the check
// the array was built with the private constant's value (length 7) instead of
// being rejected.
func TestConstPrivateArrayLengthRejected(t *testing.T) {
	modSrc := `const SECRET: i32 = 7
`
	mainSrc := `mod m
fn main() {
    let a: [i32; m::SECRET] = [1, 2, 3, 4, 5, 6, 7]
    println(a[6])
}
`
	bag, _ := analyzeModulePair(t, "m", modSrc, mainSrc)
	requireErrorContaining(t, bag, "constant m::SECRET "+constPrivateError)
	// The evaluator can visit the same length expression more than once, so
	// the check deduplicates by use site: one use, one diagnostic.
	if n := errorCountContaining(bag, constPrivateError); n != 1 {
		t.Fatalf("expected exactly 1 privacy error, got %d: %v", n, bag.Errors())
	}
}

// TestConstPrivateRepeatCountRejected covers the repeat-form count, which the
// same compile-time integer evaluator resolves.
func TestConstPrivateRepeatCountRejected(t *testing.T) {
	modSrc := `const SECRET: i32 = 3
`
	mainSrc := `mod m
fn main() {
    let r = [7; m::SECRET]
    println(r[2])
}
`
	bag, _ := analyzeModulePair(t, "m", modSrc, mainSrc)
	requireErrorContaining(t, bag, "constant m::SECRET "+constPrivateError)
}

// TestConstPrivateSameModuleAllowed is the boundary of the rule: a module may
// read its own private constant, a `pub` constant stays reachable from another
// module by short name and by module path, and the root module's own private
// constant keeps working by short name and as an array length.
func TestConstPrivateSameModuleAllowed(t *testing.T) {
	modSrc := `const PRIV: i32 = 3
pub const SHARED: i32 = 5
pub fn use_priv() -> i32 { return m::PRIV * 2 }
`
	mainSrc := `mod m
use m::SHARED
const ROOT: i32 = 9
fn main() {
    println(m::SHARED)
    println(SHARED)
    println(m::use_priv())
    println(ROOT)
    let r: [i32; ROOT] = [7; ROOT]
    println(r[8])
}
`
	bag, _ := analyzeModulePair(t, "m", modSrc, mainSrc)
	requireNoErrors(t, bag)
}

// TestConstPrivateOneDiagnosticPerUseSite pins the dedup: two distinct uses of
// the same private constant are two diagnostics, so a use that the evaluator
// visits once is reported once.
func TestConstPrivateOneDiagnosticPerUseSite(t *testing.T) {
	modSrc := `const SECRET: i32 = 7
`
	mainSrc := `mod m
fn main() {
    println(m::SECRET)
    println(m::SECRET)
}
`
	bag, _ := analyzeModulePair(t, "m", modSrc, mainSrc)
	if n := errorCountContaining(bag, constPrivateError); n != 2 {
		t.Fatalf("expected 2 privacy errors (one per use site), got %d: %v", n, bag.Errors())
	}
}

// moduleFunction returns the top-level function `name` of the module whose path
// is modPath ("" for the root module), so a test can inspect a body that was
// lowered inside a child module rather than in main.
func moduleFunction(t *testing.T, prog *Program, modPath, name string) *Function {
	t.Helper()
	for _, m := range prog.Modules {
		if m.FullPath != modPath {
			continue
		}
		for _, f := range m.Functions {
			if f.Name == name {
				return f
			}
		}
	}
	t.Fatalf("function %q not found in module %q", name, modPath)
	return nil
}

// fnReturnValue returns the value expression of the n-th `return` of fn.
func fnReturnValue(t *testing.T, fn *Function, n int) Expr {
	t.Helper()
	if fn.Body == nil {
		t.Fatalf("function %q has no body", fn.Name)
	}
	var seen int
	for _, st := range fn.Body.Stmts {
		rs, ok := st.(*ReturnStmt)
		if !ok {
			continue
		}
		if seen == n {
			return rs.Value
		}
		seen++
	}
	t.Fatalf("no return statement #%d in %q", n, fn.Name)
	return nil
}

// fnLetType returns the declared type of the n-th `let` of fn.
func fnLetType(t *testing.T, fn *Function, n int) *Type {
	t.Helper()
	if fn.Body == nil {
		t.Fatalf("function %q has no body", fn.Name)
	}
	var seen int
	for _, st := range fn.Body.Stmts {
		ls, ok := st.(*LetStmt)
		if !ok {
			continue
		}
		if seen == n {
			return ls.Ty
		}
		seen++
	}
	t.Fatalf("no let statement #%d in %q", n, fn.Name)
	return nil
}

// foldedInt returns the integer an expression folded to, failing the test when
// it did not fold at all - a constant use that merely type-checked without
// being replaced by its value would pass a bare "no errors" assertion.
func foldedInt(t *testing.T, e Expr) int64 {
	t.Helper()
	v, ok := intLitOf(e)
	if !ok {
		t.Fatalf("expression %T did not fold to an integer literal", e)
	}
	return v
}

// TestConstPrivateSameModuleShortName is the reported reproduction for the
// short-name door: in m.kova,
//
//	const PRIV: i32 = 3
//	pub fn use_priv() -> i32 { return PRIV * 2 }
//
// was rejected with `undefined name PRIV` plus a cascading
// `cannot apply '*' to ? and i32: the operands have no common numeric type`,
// although the declaration sits in the very file being checked. A bare constant
// name is resolved against the declaring module's own constants first (see
// lookupConstName), so both the expression path and the compile-time integer
// path reach it.
func TestConstPrivateSameModuleShortName(t *testing.T) {
	modSrc := `const PRIV: i32 = 3
pub fn use_priv() -> i32 { return PRIV * 2 }
pub fn sized() -> i32 {
    let a: [i32; PRIV] = [7; PRIV]
    return a[2]
}
`
	mainSrc := `mod m
fn main() { println(m::use_priv()) }
`
	bag, prog := analyzeModulePair(t, "m", modSrc, mainSrc)
	requireNoErrors(t, bag)

	// The use must fold through the module's own private constant: `PRIV * 2`
	// is a run-time multiply, but its left operand has to be the literal 3.
	// (Only a constant's *initializer* is folded as a whole; a use of the name
	// inside a body is replaced by the literal it stands for.)
	use := moduleFunction(t, prog, "m", "use_priv")
	bin, ok := fnReturnValue(t, use, 0).(*BinaryExpr)
	if !ok {
		t.Fatalf("m::use_priv returns %T, want a binary expression", fnReturnValue(t, use, 0))
	}
	if got := foldedInt(t, bin.L); got != 3 {
		t.Fatalf("m::use_priv folded PRIV to %d, want 3", got)
	}
	// The compile-time integer path (here: an array type length and a repeat
	// count, both written with the bare name) reaches the same declaration.
	sized := moduleFunction(t, prog, "m", "sized")
	ty := fnLetType(t, sized, 0)
	if ty == nil || ty.Kind != TypeArray || ty.Len != 3 {
		t.Fatalf("array type = %s, want [i32; 3]", ty)
	}
}

// TestConstPrivateShortNamePrefersDeclaringModule pins why the declaring
// module's own list is consulted instead of registering a private constant in
// the program-wide short-name slot: with a private `N` in the root module and
// another private `N` in m, each module must read its *own* constant. A global
// short-name slot would make the two shadow one another, and the loser would
// silently fold to the other module's value.
func TestConstPrivateShortNamePrefersDeclaringModule(t *testing.T) {
	modSrc := `const N: i32 = 3
pub fn own() -> i32 { return N }
`
	mainSrc := `mod m
const N: i32 = 100
fn root_n() -> i32 { return N }
fn main() {
    println(m::own())
    println(root_n())
}
`
	bag, prog := analyzeModulePair(t, "m", modSrc, mainSrc)
	requireNoErrors(t, bag)

	own := moduleFunction(t, prog, "m", "own")
	if got := foldedInt(t, fnReturnValue(t, own, 0)); got != 3 {
		t.Fatalf("m::own folded its own N to %d, want 3", got)
	}
	rootN := moduleFunction(t, prog, "", "root_n")
	if got := foldedInt(t, fnReturnValue(t, rootN, 0)); got != 100 {
		t.Fatalf("root_n folded the root module's N to %d, want 100", got)
	}
}

// TestConstPrivateShortNameNotLeakedToOtherModule is the boundary of the
// short-name rule: the module-scoped lookup must not put a child module's
// private constant into scope anywhere else, so a bare `PRIV` in the root
// module stays an undefined name (the qualified spelling `m::PRIV` is the one
// rejected as private; see TestConstPrivateQualifiedUseRejected).
func TestConstPrivateShortNameNotLeakedToOtherModule(t *testing.T) {
	modSrc := `const PRIV: i32 = 3
pub fn ok() -> i32 { return PRIV * 2 }
`
	mainSrc := `mod m
fn main() { println(PRIV) }
`
	bag, _ := analyzeModulePair(t, "m", modSrc, mainSrc)
	requireErrorContaining(t, bag, "undefined name PRIV")
	if n := errorCountContaining(bag, constPrivateError); n != 0 {
		t.Fatalf("a bare name that is out of scope must not be reported as private, got %d privacy errors: %v", n, bag.Errors())
	}
}
