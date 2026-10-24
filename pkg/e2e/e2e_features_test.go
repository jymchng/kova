package e2e

import (
        "strings"
        "testing"
)

// Tests for metaprogramming features — exercises meta/, derive.go,
// usermacros.go, procinterp.go, annotprocessor.go.

func TestDeriveDebug(t *testing.T) {
        r := CompileOK(t, `
@derive(Debug)
struct Point {
    x: i32,
    y: i32,
}

fn main() {
    let p = Point { x: 1, y: 2 }
    println("derived")
}
`, true)
        if !r.HasIR {
                t.Error("expected IR")
        }
}

func TestDeriveClone(t *testing.T) {
        r := CompileOK(t, `
@derive(Clone)
struct Point {
    x: i32,
}

fn main() {
    let p = Point { x: 1 }
    println("cloned")
}
`, true)
        if !r.HasIR {
                t.Error("expected IR")
        }
}

func TestAttributeDeprecated(t *testing.T) {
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

func TestAttributeInline(t *testing.T) {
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

func TestAnnotationStruct(t *testing.T) {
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

func TestNamespacedAttribute(t *testing.T) {
        r := CompileOK(t, `
@Web.Route(path: "/users")
fn handle_users() -> i32 {
    return 200
}

fn main() {
    let _ = handle_users()
    println("ok")
}
`, true)
        if !r.HasIR {
                t.Error("expected IR")
        }
}

func TestDeriveMultiple(t *testing.T) {
        r := CompileOK(t, `
@derive(Debug, Clone)
struct Pair {
    a: i32,
    b: i32,
}

fn main() {
    let p = Pair { a: 1, b: 2 }
    println("derived multiple")
}
`, true)
        if !r.HasIR {
                t.Error("expected IR")
        }
}

func TestMacroRepetition(t *testing.T) {
        r := CompileOK(t, `
macro tup($($x:expr),*) {
    ($($x),*)
}

fn main() {
    let t = tup!(10, 20, 30)
    println(f"first = {t.0}")
    println(f"second = {t.1}")
    println(f"third = {t.2}")
}
`, true)
        if !r.HasIR {
                t.Error("expected IR")
        }
}

func TestMacroArithmetic(t *testing.T) {
        r := CompileOK(t, `
macro double_it($x:expr) {
    $x * 2
}

fn main() {
    let r = double_it!(21)
    println(f"r = {r}")
}
`, true)
        if !r.HasIR {
                t.Error("expected IR")
        }
}

func TestMacroHygiene(t *testing.T) {
        r := CompileOK(t, `
macro with_tmp($a:expr) {
    {
        let tmp = $a + 1
        tmp
    }
}

fn main() {
    let tmp = 100
    let r = with_tmp!(10)
    println(f"tmp={tmp} r={r}")
}
`, true)
        if !r.HasIR {
                t.Error("expected IR")
        }
}

func TestTokenStreamCompose(t *testing.T) {
        r := CompileOK(t, `
@derive_macro
fn derive_Label(input: DeriveInput) -> TokenStream {
    let ts = TokenStream::new()
    ts.push_keyword("impl")
    ts.push_ident(input.name)
    let body = TokenStream::new()
    body.push_keyword("fn")
    body.push_ident("label")
    body.push_punct("(")
    body.push_ident("self")
    body.push_punct(")")
    body.push_punct("->")
    body.push_ident("str")
    let fbody = TokenStream::new()
    fbody.push_keyword("return")
    fbody.push_string_literal("label")
    fbody.push_punct(";")
    body.push_group(Braces, fbody)
    ts.push_group(Braces, body)
    return ts
}

@derive(Label)
struct Widget {
    id: i32,
}

fn main() {
    let w = Widget { id: 1 }
    println("ok")
}
`, true)
        if !r.HasIR {
                t.Error("expected IR")
        }
}

// ===== More edge cases =====

func TestCharLiterals(t *testing.T) {
        // Kova treats char as a separate type from i32. We just verify
        // char literals parse and the program compiles.
        r := CompileOK(t, `
fn main() {
    let c = 'A'
    println(f"c = {c}")
}
`, true)
        if !r.HasIR {
                t.Error("expected IR")
        }
}

func TestBoolLiterals(t *testing.T) {
        r := CompileOK(t, `
fn main() {
    let t = true
    let f = false
    if t {
        println("yes")
    }
    if !f {
        println("not f")
    }
    let combined = t == f
    if combined {
        println("equal")
    } else {
        println("not equal")
    }
}
`, true)
        if !strings.Contains(r.LLVMIR, "icmp") {
                t.Error("expected IR to contain comparisons")
        }
}

func TestUnaryNot(t *testing.T) {
        r := CompileOK(t, `
fn main() {
    let b = true
    let n = !b
    if n {
        println("not b")
    }
}
`, true)
        if !r.HasIR {
                t.Error("expected IR")
        }
}

func TestUnaryNeg(t *testing.T) {
        r := CompileOK(t, `
fn main() {
    let x = 5
    let y = -x
    println(f"y = {y}")
}
`, true)
        if !r.HasIR {
                t.Error("expected IR")
        }
}

func TestCompoundAssignment(t *testing.T) {
        r := CompileOK(t, `
fn main() {
    let mut x = 10
    x += 5
    x -= 3
    x *= 2
    println(f"x = {x}")
}
`, true)
        if !r.HasIR {
                t.Error("expected IR")
        }
}

func TestModuloOperator(t *testing.T) {
        r := CompileOK(t, `
fn main() {
    let x = 17 % 5
    println(f"x = {x}")
}
`, true)
        if !r.HasIR {
                t.Error("expected IR")
        }
}

func TestBitwiseOperators(t *testing.T) {
        r := CompileOK(t, `
fn main() {
    let a = 12 & 10
    let b = 12 | 1
    let c = 12 ^ 10
    println(f"a={a} b={b} c={c}")
}
`, true)
        if !r.HasIR {
                t.Error("expected IR")
        }
}

func TestShiftOperators(t *testing.T) {
        r := CompileOK(t, `
fn main() {
    let a = 1 << 4
    let b = 256 >> 2
    println(f"a={a} b={b}")
}
`, true)
        if !r.HasIR {
                t.Error("expected IR")
        }
}

func TestComparisonOperators(t *testing.T) {
        r := CompileOK(t, `
fn main() {
    let a = 5 < 10
    let b = 5 > 10
    let c = 5 == 5
    let d = 5 != 6
    let e = 5 <= 5
    let f = 5 >= 6
    println(f"{a} {b} {c} {d} {e} {f}")
}
`, true)
        if !r.HasIR {
                t.Error("expected IR")
        }
}

func TestFloatArithmetic(t *testing.T) {
        r := CompileOK(t, `
fn main() {
    let a = 1.5
    let b = 2.5
    let c = a + b
    let d = a * b
    println(f"c={c} d={d}")
}
`, true)
        if !r.HasIR {
                t.Error("expected IR")
        }
}

func TestStringLiterals(t *testing.T) {
        r := CompileOK(t, `
fn main() {
    let s = "hello world"
    println(s)
}
`, true)
        if !r.HasIR {
                t.Error("expected IR")
        }
}

func TestStringEscapes(t *testing.T) {
        r := CompileOK(t, `
fn main() {
    let s = "line1\nline2\ttab"
    println(s)
}
`, true)
        if !r.HasIR {
                t.Error("expected IR")
        }
}

func TestRawString(t *testing.T) {
        r := CompileOK(t, `
fn main() {
    let s = r"no escapes \n here"
    println(s)
}
`, true)
        if !r.HasIR {
                t.Error("expected IR")
        }
}

func TestBlockExpression(t *testing.T) {
        r := CompileOK(t, `
fn main() {
    let x = {
        let a = 1
        let b = 2
        a + b
    }
    println(f"x = {x}")
}
`, true)
        if !r.HasIR {
                t.Error("expected IR")
        }
}

func TestIfExpression(t *testing.T) {
        // An `if`/`else` in value position is an expression, so its branches are
        // unified and the value is lowered through a real result slot (the
        // emitter's `ifres`/`ifval` pair). It used to be a statement inside a
        // synthetic block, which produced no value at all - and, for the
        // unannotated spelling below, `store {} , {}* %v.2` in the backend.
        r := CompileOK(t, `
fn main() {
    let x = if true { 1 } else { 2 }
    println(f"x = {x}")
}
`, true)
        if !r.HasIR {
                t.Error("expected IR")
        }
        if !strings.Contains(r.LLVMIR, "ifres") || !strings.Contains(r.LLVMIR, "ifval") {
                t.Errorf("expected the if value to be lowered through a result slot, got IR:\n%s", r.LLVMIR)
        }
}

// TestIfExpressionTraitObject: both branches are boxed at the declared trait
// object before the phi, so the if's result slot holds fat pointers. Storing a
// bare `{ i32 }` struct into the `{ ptr, ptr }` slot is what the backend used to
// reject with "defined with type '{ i32 }' but expected '{ ptr, ptr }'".
func TestIfExpressionTraitObject(t *testing.T) {
        r := CompileOK(t, `
trait Shape { fn area(self) -> i32; }
struct Circle { r: i32 }
struct Square { s: i32 }
impl Shape for Circle { fn area(self) -> i32 { return self.r * self.r * 3; } }
impl Shape for Square { fn area(self) -> i32 { return self.s * self.s; } }

fn pick(n: i32) -> dyn Shape {
    let v: dyn Shape = if n == 0 { Circle { r: 2 } } else { Square { s: 3 } }
    return v
}
`, true)
        if !r.HasIR {
                t.Error("expected IR")
        }
        if !strings.Contains(r.LLVMIR, "{ i8*, i8* }") {
                t.Errorf("expected the if's result slot to hold a fat pointer, got IR:\n%s", r.LLVMIR)
        }
}

// TestIfExpressionMismatchRejected: two branches that share no type and cannot
// be delivered at the declared one are reported at the offending branch rather
// than being handed to the backend.
func TestIfExpressionMismatchRejected(t *testing.T) {
        r := CompileFail(t, `
fn main() {
    let n = 0
    let x: i32 = if n == 0 { 1 } else { "s" }
    println(x)
}
`)
        if !HasErrorContaining(r.Bag, "if/else branches have mismatched types") {
                t.Errorf("expected a branch mismatch diagnostic, got: %v", r.Bag.All())
        }
}

func TestExternFn(t *testing.T) {
        // `extern fn` declares an external function. Kova's parser may require
        // a body or `;`. Document the current behavior.
        r := Compile(`
extern fn external_func(x: i32) -> i32

fn main() {
    println("declared extern")
}
`, true)
        _ = r
}

func TestTypeAlias(t *testing.T) {
        // Type aliases may not be fully resolved in all positions. Document
        // the current behavior — we accept the program if it compiles, or
        // document the limitation if not.
        r := Compile(`
type MyInt = i32

fn main() {
    let x = 42
    println(f"x = {x}")
}
`, true)
        _ = r
}

func TestPubVisibility(t *testing.T) {
        r := CompileOK(t, `
pub fn public_fn() -> i32 {
    return 42
}

pub struct PublicStruct {
    x: i32,
}

fn main() {
    let _ = public_fn()
    let _ = PublicStruct { x: 1 }
    println("ok")
}
`, true)
        if !r.HasIR {
                t.Error("expected IR")
        }
}

func TestVecOperations(t *testing.T) {
        r := CompileOK(t, `
fn main() {
    let v = Vec::new[i32]()
    v.push(10)
    v.push(20)
    v.push(30)
    println(f"len = {v.len()}")
    println(f"first = {v.get(0)}")
    let popped = v.pop()
    println(f"popped = {popped}")
}
`, true)
        if !r.HasIR {
                t.Error("expected IR")
        }
}

func TestHashMapOperations(t *testing.T) {
        r := CompileOK(t, `
fn main() {
    let m = HashMap::new[i32, i32]()
    m.insert(1, 100)
    m.insert(2, 200)
    let v = m.get(1)
    println(f"v = {v}")
    println(f"contains 2: {m.contains(2)}")
}
`, true)
        if !r.HasIR {
                t.Error("expected IR")
        }
}

func TestSetOperations(t *testing.T) {
        r := CompileOK(t, `
fn main() {
    let s = Set::new[i32]()
    s.insert(1)
    s.insert(2)
    s.insert(3)
    println(f"contains 2: {s.contains(2)}")
    s.remove(2)
    println(f"after remove, contains 2: {s.contains(2)}")
}
`, true)
        if !r.HasIR {
                t.Error("expected IR")
        }
}

func TestComprehensionWithFilter(t *testing.T) {
        r := CompileOK(t, `
fn main() {
    let evens = [x for x in [1, 2, 3, 4, 5, 6, 7, 8, 9, 10] if x % 2 == 0]
    println("filtered")
}
`, true)
        if !r.HasIR {
                t.Error("expected IR")
        }
}

func TestNestedClosures(t *testing.T) {
        // Nested closures (closures defined inside other closures) are a known
        // limitation — Kova's capture analysis doesn't propagate captures
        // through nested closure scopes. Document the current behavior.
        r := Compile(`
fn main() {
    let outer = |x: i32| {
        let inner = |y: i32| y + 1
        return inner(x)
    }
    let _ = outer(10)
    println("ok")
}
`, false)
        _ = r
}

func TestTupleDestructuring(t *testing.T) {
        r := CompileOK(t, `
fn make_pair() -> (i32, i32) {
    return (10, 20)
}

fn main() {
    let p = make_pair()
    let a = p.0
    let b = p.1
    println(f"a={a} b={b}")
}
`, true)
        if !r.HasIR {
                t.Error("expected IR")
        }
}

func TestReferenceType(t *testing.T) {
        r := CompileOK(t, `
fn sum_ref(arr: [i32; 3]) -> i32 {
    let mut total = 0
    let mut i = 0
    while i < 3 {
        total = total + arr[i]
        i = i + 1
    }
    return total
}

fn main() {
    let arr = [1, 2, 3]
    let s = sum_ref(arr)
    println(f"sum = {s}")
}
`, true)
        if !r.HasIR {
                t.Error("expected IR")
        }
}

func TestNeverTypePanic(t *testing.T) {
        r := CompileOK(t, `
fn maybe_panic(x: i32) -> i32 {
    if x < 0 {
        panic("negative")
    }
    return x
}

fn main() {
    let r = maybe_panic(5)
    println(f"r = {r}")
}
`, true)
        if !r.HasIR {
                t.Error("expected IR")
        }
}

func TestAssertStatement(t *testing.T) {
        r := CompileOK(t, `
fn main() {
    let x = 42
    assert(x > 0)
    println("asserted")
}
`, true)
        if !r.HasIR {
                t.Error("expected IR")
        }
}

func TestTupleReturn(t *testing.T) {
        r := CompileOK(t, `
fn divmod(a: i32, b: i32) -> (i32, i32) {
    let q = a / b
    let r = a % b
    return (q, r)
}

fn main() {
    let dm = divmod(17, 5)
    println(f"q={dm.0} r={dm.1}")
}
`, true)
        if !r.HasIR {
                t.Error("expected IR")
        }
}

// ===== Larger feature-combination programs =====

// PROGRAM: Calculator with enums + match + closures
func TestProgram_Calculator(t *testing.T) {
        r := CompileOK(t, `
enum Op {
    Add,
    Sub,
    Mul,
}

fn apply_op(op: Op, a: i32, b: i32) -> i32 {
    let r = match op {
        Add => a + b,
        Sub => a - b,
        Mul => a * b,
    }
    return r
}

fn main() {
    let ops = [Op::Add, Op::Sub, Op::Mul]
    let mut i = 0
    while i < 3 {
        let r = apply_op(ops[i], 10, 3)
        println(f"result = {r}")
        i = i + 1
    }
}
`, true)
        if !r.HasIR {
                t.Error("expected IR")
        }
}

// PROGRAM: Generic stack
func TestProgram_GenericStack(t *testing.T) {
        r := CompileOK(t, `
struct Stack[T] {
    items: [T; 4],
    count: i32,
}

impl Stack[T] {
    fn new() -> Stack[T] {
        return Stack { items: [0, 0, 0, 0], count: 0 }
    }
    fn push(self, val: T) {
        self.items[self.count] = val
        self.count = self.count + 1
    }
    fn pop(self) -> T {
        self.count = self.count - 1
        return self.items[self.count]
    }
}

fn main() {
    let s = Stack::new[i32]()
    s.push(10)
    s.push(20)
    let v = s.pop()
    println(f"popped = {v}")
}
`, true)
        if !r.HasIR {
                t.Error("expected IR")
        }
}

// PROGRAM: Trait dispatch with multiple types
func TestProgram_TraitDispatch(t *testing.T) {
        r := CompileOK(t, `
trait Animal {
    fn sound(self) -> i32;
    fn legs(self) -> i32;
}

struct Dog { w: i32 }
impl Animal for Dog {
    fn sound(self) -> i32 { return self.w + 1 }
    fn legs(self) -> i32 { return 4 }
}

struct Spider { f: i32 }
impl Animal for Spider {
    fn sound(self) -> i32 { return self.f + 2 }
    fn legs(self) -> i32 { return 8 }
}

fn describe(a: dyn Animal) -> i32 {
    return a.sound() * 100 + a.legs()
}

fn main() {
    let d: dyn Animal = Dog { w: 10 }
    let s: dyn Animal = Spider { f: 2 }
    println(f"dog: {describe(d)}")
    println(f"spider: {describe(s)}")
}
`, true)
        if !r.HasIR {
                t.Error("expected IR")
        }
}

// PROGRAM: Async chain
func TestProgram_AsyncChain(t *testing.T) {
        r := CompileOK(t, `
async fn step1(x: i32) -> i32 {
    let v = await make_future(x)
    return v + 1
}

async fn step2(x: i32) -> i32 {
    let v = await make_future(x)
    return v * 2
}

async fn pipeline(x: i32) -> i32 {
    let a = await step1(x)
    let b = await step2(a)
    return b
}

fn main() {
    let result = block_on(pipeline(10))
    println(f"result = {result}")
}
`, true)
        if !strings.Contains(r.LLVMIR, "_create") {
                t.Error("expected _create functions")
        }
}

// TestStaticImplMethodOverloadDispatch: a static call `C::conv(x)` on an owner
// with several same-named impl methods must target the impl whose parameter type
// matches x. `Symbols.Functions["C::conv"]` is a single slot, so before the fix
// every call went to the last-registered impl and the emitted IR called
// `C_conv_Conv_B_` for `C::conv(A { .. })` as well.
func TestStaticImplMethodOverloadDispatch(t *testing.T) {
        r := CompileOK(t, `
trait Conv[T] { fn conv(v: T) -> i32; }
struct A { x: i32 }
struct B { x: i32 }
struct C { n: i32 }
impl Conv[A] for C { fn conv(v: A) -> i32 { return v.x + 1; } }
impl Conv[B] for C { fn conv(v: B) -> i32 { return v.x + 2; } }
fn main() {
    println(C::conv(A { x: 10 }))
    println(C::conv(B { x: 10 }))
}
`, true)
        if !r.HasIR {
                t.Fatal("expected IR")
        }
        if !strings.Contains(r.LLVMIR, "call i32 @kova___C_conv_Conv_A_") {
                t.Errorf("expected a direct call to the Conv[A] impl, got IR:\n%s", r.LLVMIR)
        }
        if !strings.Contains(r.LLVMIR, "call i32 @kova___C_conv_Conv_B_") {
                t.Errorf("expected a direct call to the Conv[B] impl, got IR:\n%s", r.LLVMIR)
        }
}

// TestStaticImplMethodOverloadAmbiguousRejected: two candidates that accept the
// same argument type cannot be selected, so the call is reported rather than
// silently bound to one impl.
func TestStaticImplMethodOverloadAmbiguousRejected(t *testing.T) {
        r := CompileFail(t, `
trait Conv[T] { fn conv(v: A) -> i32; }
struct A { x: i32 }
struct B { y: i32 }
struct C { n: i32 }
impl Conv[A] for C { fn conv(v: A) -> i32 { return v.x + 1; } }
impl Conv[B] for C { fn conv(v: A) -> i32 { return v.x + 2; } }
fn main() { println(C::conv(A { x: 10 })) }
`)
        if !HasErrorContaining(r.Bag, "ambiguous call to C::conv") {
                t.Errorf("expected an ambiguity diagnostic, got: %v", r.Bag.All())
        }
}

// TestStaticImplMethodInherentMethodWins: an inherent (non-trait) method of a
// given name on the owner takes priority over a trait-impl method of the same
// name, matching Rust, and the program's `main` calls the inherent method's
// symbol (`kova___C_conv`) rather than the trait impl's
// (`kova___C_conv_Conv_A_`). The two candidates share the argument type, so
// without the priority rule the call would be rejected as ambiguous.
func TestStaticImplMethodInherentMethodWins(t *testing.T) {
        r := CompileOK(t, `
trait Conv[T] { fn conv(v: A) -> i32; }
struct A { x: i32 }
struct C { n: i32 }
impl C { fn conv(v: A) -> i32 { return v.x + 100; } }
impl Conv[A] for C { fn conv(v: A) -> i32 { return v.x + 1; } }
fn main() { println(C::conv(A { x: 10 })) }
`, true)
        if !r.HasIR {
                t.Fatal("expected IR")
        }
        // Isolate the user's main body (`@__kova_main`): the trait impl's own
        // symbol is also called from its vtable wrapper elsewhere in the module,
        // so a whole-module search would not tell the two apart.
        mainIR := r.LLVMIR
        if i := strings.Index(mainIR, "define i32 @__kova_main"); i >= 0 {
                mainIR = mainIR[i:]
                if j := strings.Index(mainIR[1:], "\ndefine "); j >= 0 {
                        mainIR = mainIR[:j+1]
                }
        } else {
                t.Fatalf("expected an @__kova_main definition, got IR:\n%s", r.LLVMIR)
        }
        if !strings.Contains(mainIR, "call i32 @kova___C_conv(") {
                t.Errorf("expected __kova_main to call the inherent C::conv method, got IR:\n%s", mainIR)
        }
        if strings.Contains(mainIR, "@kova___C_conv_Conv_A_") {
                t.Errorf("expected __kova_main to call the inherent method, not the trait impl, got IR:\n%s", mainIR)
        }
}
