package sema

import (
	"testing"

	"github.com/kova/kova-compiler/pkg/ast"
)

// Tests for `static` visibility.
//
// A static was the one item kind with no visibility check at all. The resolver
// registers every static in the program-wide tables by its mangled path, and
// the checker's static lookup (checker_static.go's lookupStatic) returned the
// *Static without asking who was allowed to name it, so a child module's
// `static f_n: i32 = 10` and a root module's `println(m::f_n)` type-checked
// clean and printed 10 -- while the same shape for a private constant
// (`m::SECRET`), function (`m::hidden()`) or type (`types::Secret`) was
// correctly `E-USE-PRIVATE`. Chapter 05 §8's "`pub` governs only whether
// another module may name it at all" was therefore false for the one item kind
// that owns storage.
//
// The rule the checker now applies (staticAccessible) is constAccessible's: a
// private static is not reachable from a *different* module, whether it is
// written qualified (`m::f_n`) or by a bare name the program-wide table happens
// to hold. Both doors needed shutting, because the resolver's bare-name slot is
// filled for a `pub` static *and* for every static of the root module:
//
//   - the qualified door is ordinary resolution (lookupStatic);
//   - the bare-name door is a child module reading the root's `static shared`,
//     which resolved through Symbols.Statics[name] to the root's storage.
//
// A `pub` static, a static read inside the very module that declares it, and any
// static whose declaring module cannot be determined stay allowed, which is why
// every state static of the runtime (`std/runtime/gc.kova`, `io.kova`,
// `format.kova`) and of the front end (`compiler/*.kova`) can stay private: each
// is read and written only by its own module.
//
// Pinned executably by tests/integration/test_static_private_xmod (negative) and
// test_static_private_same_module (positive), and by the tests below.

// staticReadInStmts returns the first static reference in one of stmts' direct
// expressions: a `let` initializer, an expression statement or a `return`
// value. The static tests below write the read at that depth, so a shallow walk
// is enough and keeps the assertion independent of the shape of the whole body.
func staticReadInStmts(stmts []Stmt) *VarExpr {
	for _, s := range stmts {
		var e Expr
		switch v := s.(type) {
		case *LetStmt:
			e = v.Init
		case *ExprStmt:
			e = v.X
		case *ReturnStmt:
			e = v.Value
		}
		if v, ok := e.(*VarExpr); ok && v.Var != nil && v.Var.Static != nil {
			return v
		}
	}
	return nil
}

// TestPrivateStaticQualifiedUseRejected is the reported reproduction: a child
// module's non-`pub` static must not be nameable from another module through its
// qualified path. A plain read is also the case where the denial must not
// cascade: before the fix this program was accepted, and a rejection that also
// reported a type error would mean the denied reference leaked a bogus type into
// the enclosing expression.
func TestPrivateStaticQualifiedUseRejected(t *testing.T) {
	modSrc := `static f_n: i32 = 10
pub fn get() -> i32 { return f_n }
`
	mainSrc := `mod m
fn main() { println(m::f_n) }
`
	bag, _ := analyzeModulePair(t, "m", modSrc, mainSrc)
	requireErrorContaining(t, bag, "static m::f_n "+constPrivateError)
	if n := errorCountContaining(bag, constPrivateError); n != 1 {
		t.Fatalf("expected exactly 1 privacy error, got %d: %v", n, bag.Errors())
	}
	if n := len(bag.Errors()); n != 1 {
		t.Fatalf("a denied static read must report only the privacy error, got %d diagnostics: %v",
			n, bag.Errors())
	}
}

// TestRootPrivateStaticBareNameUseRejected covers the other door: the resolver
// fills the program-wide short-name slot for every static of the *root* module
// whatever its visibility, so a child module writing the bare name reached the
// root's private storage without ever naming a module. The privacy check must
// reject that use too, and blame the declaring module (the root).
func TestRootPrivateStaticBareNameUseRejected(t *testing.T) {
	modSrc := `pub fn peek() -> i32 { return root_priv }
`
	mainSrc := `mod m
static root_priv: i32 = 42
fn main() { println(m::peek()) }
`
	bag, _ := analyzeModulePair(t, "m", modSrc, mainSrc)
	requireErrorContaining(t, bag, "static root_priv "+constPrivateError)
	if n := errorCountContaining(bag, constPrivateError); n != 1 {
		t.Fatalf("expected exactly 1 privacy error, got %d: %v", n, bag.Errors())
	}
}

// TestPrivateStaticReadInsideOwnModuleAllowed is the guard against over-
// blocking: a module's own static is its own state, so the declaring module must
// keep reading and writing it -- by bare name, as `static mut` and as an
// assignment target. Every runtime and front-end static depends on this.
func TestPrivateStaticReadInsideOwnModuleAllowed(t *testing.T) {
	modSrc := `static f_n: i32 = 10
static mut count: i32 = 0

pub fn get() -> i32 { return f_n }

pub fn bump() -> i32 {
    count = count + 1
    return count
}
`
	mainSrc := `mod m
fn main() {
    println(m::get())
    println(m::bump())
    println(m::bump())
}
`
	bag, _ := analyzeModulePair(t, "m", modSrc, mainSrc)
	requireNoErrors(t, bag)
}

// TestPubStaticCrossModuleReadAllowed is the positive half of the same guard:
// `pub` must still mean reachable, by qualified name (and by bare name for a
// root-module static, which the resolver's short-name slot holds). The read is
// also required to resolve to the static itself rather than to a placeholder, so
// the check cannot start returning an empty expression for an allowed use.
func TestPubStaticCrossModuleReadAllowed(t *testing.T) {
	modSrc := `pub static f_n: i32 = 10
`
	mainSrc := `mod m
pub static shared: i32 = 7

fn main() {
    let a: i32 = m::f_n
    let b: i32 = shared
    println(a)
    println(b)
}
`
	bag, prog := analyzeModulePair(t, "m", modSrc, mainSrc)
	requireNoErrors(t, bag)

	fn := findFunction(t, prog, "main")
	if fn.Body == nil {
		t.Fatalf("main() has no checked body")
	}
	v := staticReadInStmts(fn.Body.Stmts)
	if v == nil {
		t.Fatalf("the cross-module read of `m::f_n` did not lower to a static reference: %v", fn.Body.Stmts)
	}
	if v.Var.Static.Name != "f_n" || v.Var.Static.Decl == nil || v.Var.Static.Decl.Visibility != ast.VisPub {
		t.Fatalf("the read resolved to the wrong static: %+v", v.Var.Static)
	}
}

// TestPrivateStaticReadReportedOncePerSite pins the de-duplication: a compound
// assignment visits its target as a read and again as a write, and `&S` builds
// an address of the same name, so one mistaken use could otherwise be reported
// several times for one line. Two distinct sites must still produce two
// diagnostics.
func TestPrivateStaticReadReportedOncePerSite(t *testing.T) {
	modSrc := `static f_n: i32 = 10
`
	mainSrc := `mod m
fn main() {
    m::f_n += 1
    let p = &m::f_n
    println(*p)
}
`
	bag, _ := analyzeModulePair(t, "m", modSrc, mainSrc)
	if n := errorCountContaining(bag, constPrivateError); n != 2 {
		t.Fatalf("expected one privacy error per use site (2), got %d: %v", n, bag.Errors())
	}
}
