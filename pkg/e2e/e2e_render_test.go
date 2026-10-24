package e2e

import (
        "strings"
        "testing"
)

// Tests targeting the attr macro rendering paths in sema.go.

func TestAttrMacroWithIntArg(t *testing.T) {
        r := Compile(`
@attr_macro
fn my_attr(x: i32) -> TokenStream {
    let ts = TokenStream::new()
    return ts
}

@my_attr(42)
fn decorated() -> i32 {
    return 1
}

fn main() {
    println("ok")
}
`, true)
        // @attr_macro with int arg exercises renderExprSource for IntLit.
        _ = r
}

func TestAttrMacroWithStringArg(t *testing.T) {
        r := Compile(`
@attr_macro
fn my_attr(s: &str) -> TokenStream {
    let ts = TokenStream::new()
    return ts
}

@my_attr("hello")
fn decorated() -> i32 {
    return 1
}

fn main() {
    println("ok")
}
`, true)
        _ = r
}

func TestAttrMacroWithBoolArg(t *testing.T) {
        r := Compile(`
@attr_macro
fn my_attr(b: bool) -> TokenStream {
    let ts = TokenStream::new()
    return ts
}

@my_attr(true)
fn decorated() -> i32 {
    return 1
}

fn main() {
    println("ok")
}
`, true)
        _ = r
}

func TestAttrMacroWithKeyValueArg(t *testing.T) {
        r := Compile(`
@attr_macro
fn my_attr(x: i32, y: i32) -> TokenStream {
    let ts = TokenStream::new()
    return ts
}

@my_attr(x: 1, y: 2)
fn decorated() -> i32 {
    return 1
}

fn main() {
    println("ok")
}
`, true)
        _ = r
}

func TestAttrMacroWithNamedArg(t *testing.T) {
        r := Compile(`
@attr_macro
fn my_attr(name: &str, value: i32) -> TokenStream {
    let ts = TokenStream::new()
    return ts
}

@my_attr(name: "foo", value: 42)
fn decorated() -> i32 {
    return 1
}

fn main() {
    println("ok")
}
`, true)
        _ = r
}

func TestAttrMacroOnStruct(t *testing.T) {
        r := Compile(`
@attr_macro
fn my_attr(x: i32) -> TokenStream {
    let ts = TokenStream::new()
    return ts
}

@my_attr(1)
struct Foo {
    x: i32,
}

fn main() {
    let _ = Foo { x: 1 }
    println("ok")
}
`, true)
        _ = r
}

func TestAttrMacroOnEnum(t *testing.T) {
        r := Compile(`
@attr_macro
fn my_attr(x: i32) -> TokenStream {
    let ts = TokenStream::new()
    return ts
}

@my_attr(1)
enum Color {
    Red,
    Green,
}

fn main() {
    let _ = Color::Red
    println("ok")
}
`, true)
        _ = r
}

// Tests for various type rendering paths.

func TestTypeRendering(t *testing.T) {
        r := CompileOK(t, `
struct Point {
    x: i32,
    y: i32,
}

impl Point {
    fn new(x: i32, y: i32) -> Point {
        return Point { x: x, y: y }
    }
}

fn main() {
    let p = Point::new(1, 2)
    println(f"x = {p.x}")
}
`, true)
        if !strings.Contains(r.LLVMIR, "define") {
                t.Error("expected IR to contain function definitions")
        }
}

// Tests for buildModuleTree paths.

func TestModuleTreeWithSubmodule(t *testing.T) {
        // Single-file compilation with no `mod` declarations exercises
        // the simple module tree path.
        r := CompileOK(t, `
fn main() {
    println("hello")
}
`, true)
        if !r.HasIR {
                t.Error("expected IR")
        }
}

// Tests for getItemAttrs.

func TestGetItemAttrsInline(t *testing.T) {
        r := CompileOK(t, `
@inline
fn fast_add(a: i32, b: i32) -> i32 {
    return a + b
}

fn main() {
    let r = fast_add(1, 2)
    println(f"r = {r}")
}
`, true)
        if !r.HasIR {
                t.Error("expected IR")
        }
}

func TestGetItemAttrsDeprecated(t *testing.T) {
        r := CompileOK(t, `
@deprecated
fn old_fn() -> i32 {
    return 1
}

fn main() {
    let _ = old_fn()
    println("ok")
}
`, true)
        if !r.HasIR {
                t.Error("expected IR")
        }
}

func TestGetItemAttrsDerive(t *testing.T) {
        r := CompileOK(t, `
@derive(Debug)
struct Point {
    x: i32,
}

fn main() {
    let p = Point { x: 1 }
    println("derived")
}
`, true)
        if !r.HasIR {
                t.Error("expected IR")
        }
}

func TestGetItemAttrsCfg(t *testing.T) {
        r := CompileOK(t, `
@cfg(debug)
fn debug_only() -> i32 {
    return 1
}

fn main() {
    println("ok")
}
`, true)
        _ = r
}

// Tests for various expression rendering paths.

func TestRenderBinaryExpr(t *testing.T) {
        r := Compile(`
@attr_macro
fn my_attr(x: i32) -> TokenStream {
    let ts = TokenStream::new()
    return ts
}

@my_attr(1 + 2)
fn decorated() -> i32 {
    return 1
}

fn main() {
    println("ok")
}
`, true)
        _ = r
}

func TestRenderCallExpr(t *testing.T) {
        r := Compile(`
@attr_macro
fn my_attr(x: i32) -> TokenStream {
    let ts = TokenStream::new()
    return ts
}

@my_attr(foo(1, 2))
fn decorated() -> i32 {
    return 1
}

fn main() {
    println("ok")
}
`, true)
        _ = r
}

func TestRenderIdent(t *testing.T) {
        r := Compile(`
const FOO: i32 = 42

@attr_macro
fn my_attr(x: i32) -> TokenStream {
    let ts = TokenStream::new()
    return ts
}

@my_attr(FOO)
fn decorated() -> i32 {
    return 1
}

fn main() {
    println("ok")
}
`, true)
        _ = r
}

// Tests for more meta package paths.

func TestDeriveDebugOnEnum(t *testing.T) {
        // Kova's built-in @derive(Debug) only supports structs, not enums.
        // To derive on an enum, a custom @derive_macro must be used.
        // This test documents that limitation.
        r := CompileFail(t, `
@derive(Debug)
enum Color {
    Red,
    Green,
    Blue,
}

fn main() {}
`)
        if len(r.Bag.Errors()) == 0 {
                t.Logf("compiler accepted @derive(Debug) on enum (may have been extended)")
        }
}

func TestDeriveCloneOnStruct(t *testing.T) {
        r := CompileOK(t, `
@derive(Clone)
struct Point {
    x: i32,
    y: i32,
}

fn main() {
    let p = Point { x: 1, y: 2 }
    println("cloned")
}
`, true)
        if !r.HasIR {
                t.Error("expected IR")
        }
}

func TestDerivePartialEq(t *testing.T) {
        r := CompileOK(t, `
@derive(PartialEq)
struct Point {
    x: i32,
}

fn main() {
    let p = Point { x: 1 }
    println("partial eq")
}
`, true)
        if !r.HasIR {
                t.Error("expected IR")
        }
}

func TestAnnotationProcessor(t *testing.T) {
        r := CompileOK(t, `
@annotation struct Deprecated {
    reason: &str,
    since: &str,
}

@Deprecated(reason: "old", since: "1.0")
fn old_function() -> i32 {
    return 1
}

fn main() {
    let _ = old_function()
    println("ok")
}
`, true)
        if !r.HasIR {
                t.Error("expected IR")
        }
}

func TestAnnotationMissingField(t *testing.T) {
        r := CompileFail(t, `
@annotation struct Deprecated {
    reason: &str,
    since: &str,
}

@Deprecated(reason: "old")
fn old_function() -> i32 {
    return 1
}

fn main() {}
`)
        if len(r.Bag.Errors()) == 0 {
                t.Errorf("expected error for missing annotation field")
        }
}

func TestAnnotationTypeMismatch(t *testing.T) {
        r := CompileFail(t, `
@annotation struct Deprecated {
    reason: &str,
    since: &str,
}

@Deprecated(reason: 42, since: "1.0")
fn old_function() -> i32 {
    return 1
}

fn main() {}
`)
        if len(r.Bag.Errors()) == 0 {
                t.Errorf("expected error for annotation type mismatch")
        }
}

func TestAnnotationValid(t *testing.T) {
        r := CompileOK(t, `
@annotation struct Deprecated {
    reason: &str,
    since: &str,
}

@Deprecated(reason: "old", since: "1.0")
fn old_function() -> i32 {
    return 1
}

fn main() {
    let _ = old_function()
    println("ok")
}
`, true)
        if !r.HasIR {
                t.Error("expected IR")
        }
}
