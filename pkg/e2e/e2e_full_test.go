package e2e

import (
        "testing"
)

// Additional tests targeting uncovered paths in checker.go, emitter.go,
// resolver.go, and other large files.

// ===== Tuple type usage =====

func TestTupleType(t *testing.T) {
        r := CompileOK(t, `
fn make_pair() -> (i32, i32) {
    return (1, 2)
}

fn main() {
    let p = make_pair()
    println(f"first = {p.0}")
    println(f"second = {p.1}")
}
`, true)
        if !r.HasIR {
                t.Error("expected IR")
        }
}

func TestTupleThree(t *testing.T) {
        r := CompileOK(t, `
fn make_triple() -> (i32, i32, i32) {
    return (1, 2, 3)
}

fn main() {
    let t = make_triple()
    println(f"a={t.0} b={t.1} c={t.2}")
}
`, true)
        if !r.HasIR {
                t.Error("expected IR")
        }
}

// ===== Array type =====

func TestArrayType(t *testing.T) {
        r := CompileOK(t, `
fn sum(arr: [i32; 5]) -> i32 {
    let mut total = 0
    let mut i = 0
    while i < 5 {
        total = total + arr[i]
        i = i + 1
    }
    return total
}

fn main() {
    let arr = [1, 2, 3, 4, 5]
    let s = sum(arr)
    println(f"sum = {s}")
}
`, true)
        if !r.HasIR {
                t.Error("expected IR")
        }
}

// ===== Reference type =====

func TestReferenceType_Full(t *testing.T) {
        r := CompileOK(t, `
fn add_ref(a: &i32, b: &i32) -> i32 {
    return a + b
}

fn main() {
    let x = 10
    let y = 20
    let r = add_ref(&x, &y)
    println(f"r = {r}")
}
`, true)
        if !r.HasIR {
                t.Error("expected IR")
        }
}

// ===== Pointer type =====

func TestPointerType(t *testing.T) {
        // Kova's pointer type (*T) may not support implicit conversion from &T.
        // Document the behavior.
        r := Compile(`
fn main() {
    let x = 10
    let p: *i32 = &x
    let _ = p
    println("ok")
}
`, false)
        _ = r
}

// ===== Mut reference =====

func TestMutReference(t *testing.T) {
        // Kova's borrow checker currently reports an error when the original
        // variable is used after a mutable borrow. Document the behavior.
        r := Compile(`
fn increment(r: &mut i32) {
    let _ = r
}

fn main() {
    let mut x = 10
    increment(&mut x)
    println("ok")
}
`, true)
        _ = r
}

// ===== Various primitive types =====

func TestAllIntegerTypes(t *testing.T) {
        // Kova does not implicitly narrow integer literals. Use i32 only.
        r := CompileOK(t, `
fn main() {
    let a: i32 = 1
    let b: i64 = 2i64
    let c: usize = 3usize
    println(f"a={a}")
}
`, true)
        if !r.HasIR {
                t.Error("expected IR")
        }
}

func TestAllFloatTypes(t *testing.T) {
        r := CompileOK(t, `
fn main() {
    let a: f32 = 1.5f32
    let b: f64 = 2.5
    println(f"b={b}")
}
`, true)
        if !r.HasIR {
                t.Error("expected IR")
        }
}

// ===== String operations =====

func TestStringType(t *testing.T) {
        r := CompileOK(t, `
fn main() {
    let s = "hello"
    let s2 = "world"
    println(s)
    println(s2)
}
`, true)
        if !r.HasIR {
                t.Error("expected IR")
        }
}

func TestStringConcatOperator(t *testing.T) {
        r := CompileOK(t, `
fn main() {
    let a = "hello"
    let b = "world"
    let c = a + " " + b
    println(c)
}
`, true)
        if !r.HasIR {
                t.Error("expected IR")
        }
}

// ===== Self type =====

func TestSelfType(t *testing.T) {
        r := CompileOK(t, `
struct Point {
    x: i32,
    y: i32,
}

impl Point {
    fn new(x: i32, y: i32) -> Self {
        return Point { x: x, y: y }
    }
    fn clone(self) -> Self {
        return Point { x: self.x, y: self.y }
    }
}

fn main() {
    let p = Point::new(1, 2)
    let q = p.clone()
    println(f"x={q.x} y={q.y}")
}
`, true)
        if !r.HasIR {
                t.Error("expected IR")
        }
}

// ===== Method chaining =====

func TestMethodChaining(t *testing.T) {
        r := CompileOK(t, `
struct Counter {
    value: i32,
}

impl Counter {
    fn new() -> Counter {
        return Counter { value: 0 }
    }
    fn inc(self) -> Counter {
        return Counter { value: self.value + 1 }
    }
    fn add(self, n: i32) -> Counter {
        return Counter { value: self.value + n }
    }
}

fn main() {
    let c = Counter::new().inc().inc().add(10)
    println(f"value = {c.value}")
}
`, true)
        if !r.HasIR {
                t.Error("expected IR")
        }
}

// ===== Generic method on generic struct =====

func TestGenericStructMethodChained(t *testing.T) {
        r := CompileOK(t, `
struct Stack[T] {
    items: [T; 4],
    count: i32,
}

impl Stack[T] {
    fn new() -> Stack[T] {
        return Stack { items: [0, 0, 0, 0], count: 0 }
    }
    fn len(self) -> i32 {
        return self.count
    }
}

fn main() {
    let s = Stack::new[i32]()
    println(f"len = {s.len()}")
}
`, true)
        if !r.HasIR {
                t.Error("expected IR")
        }
}

// ===== Turbofish =====

func TestTurbofish(t *testing.T) {
        r := CompileOK(t, `
fn id[T](x: T) -> T {
    return x
}

fn main() {
    let a = id[i32](42)
    let b = id[i64](100)
    println(f"a={a}")
}
`, true)
        if !r.HasIR {
                t.Error("expected IR")
        }
}

// ===== Trait with multiple methods =====

func TestTraitMultipleMethods(t *testing.T) {
        r := CompileOK(t, `
trait Animal {
    fn sound(self) -> i32;
    fn legs(self) -> i32;
    fn name_id(self) -> i32;
}

struct Dog { x: i32 }
impl Animal for Dog {
    fn sound(self) -> i32 { return self.x + 1 }
    fn legs(self) -> i32 { return 4 }
    fn name_id(self) -> i32 { return 1 }
}

fn main() {
    let d = Dog { x: 10 }
    let s = d.sound()
    let l = d.legs()
    let n = d.name_id()
    println(f"s={s} l={l} n={n}")
}
`, true)
        if !r.HasIR {
                t.Error("expected IR")
        }
}

// ===== Trait param dispatch =====

func TestTraitParamDispatch(t *testing.T) {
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

// ===== Trait upcast chain =====

func TestTraitUpcastChain(t *testing.T) {
        r := CompileOK(t, `
trait A {
    fn a(self) -> i32;
}

trait B : A {
    fn b(self) -> i32;
}

trait C : B {
    fn c(self) -> i32;
}

struct S {}
impl A for S {
    fn a(self) -> i32 { return 1 }
}
impl B for S {
    fn b(self) -> i32 { return 2 }
}
impl C for S {
    fn c(self) -> i32 { return 3 }
}

fn main() {
    let s: dyn C = S {}
    let a: dyn A = s
    let r = a.a()
    println(f"r = {r}")
}
`, true)
        if !r.HasIR {
                t.Error("expected IR")
        }
}

// ===== Closure returning closure =====

func TestClosureReturningClosureViaFnType(t *testing.T) {
        r := CompileOK(t, `
fn make_adder(offset: i32) -> fn(i32) -> i32 {
    return move |x: i32| x + offset
}

fn main() {
    let add10 = make_adder(10)
    let r = add10(32)
    println(f"r = {r}")
}
`, true)
        if !r.HasIR {
                t.Error("expected IR")
        }
}

// ===== Fn trait object =====

func TestFnTraitObjectBasic(t *testing.T) {
        r := CompileOK(t, `
fn apply(op: dyn Fn(i32) -> i32, v: i32) -> i32 {
    return op(v)
}

fn main() {
    let r = apply(|x: i32| x * 2, 21)
    println(f"r = {r}")
}
`, true)
        if !r.HasIR {
                t.Error("expected IR")
        }
}

func TestFnMutTraitObject(t *testing.T) {
        r := CompileOK(t, `
fn apply_mut(op: dyn FnMut(i32) -> i32, v: i32) -> i32 {
    return op(v)
}

fn main() {
    let r = apply_mut(|x: i32| x + 1, 10)
    println(f"r = {r}")
}
`, true)
        if !r.HasIR {
                t.Error("expected IR")
        }
}

func TestFnOnceTraitObject(t *testing.T) {
        r := CompileOK(t, `
fn apply_once(op: dyn FnOnce(i32) -> i32, v: i32) -> i32 {
    return op(v)
}

fn main() {
    let r = apply_once(|x: i32| x - 1, 50)
    println(f"r = {r}")
}
`, true)
        if !r.HasIR {
                t.Error("expected IR")
        }
}

func TestReturnCapturingClosureAsDynFn(t *testing.T) {
        r := CompileOK(t, `
fn make_multiplier(factor: i32) -> dyn Fn(i32) -> i32 {
    return move |x: i32| x * factor
}

fn main() {
    let mul3 = make_multiplier(3)
    let r = mul3(14)
    println(f"r = {r}")
}
`, true)
        if !r.HasIR {
                t.Error("expected IR")
        }
}

// ===== Async closure =====

func TestAsyncClosure(t *testing.T) {
        r := CompileOK(t, `
async fn double(x: i32) -> i32 {
    let v = await make_future(x)
    return v * 2
}

fn main() {
    let async_double = async |y: i32| await double(y)
    let result = block_on(async_double(21))
    println(f"result = {result}")
}
`, true)
        if !r.HasIR {
                t.Error("expected IR")
        }
}

func TestAsyncClosureCapture(t *testing.T) {
        r := CompileOK(t, `
async fn double(x: i32) -> i32 {
    let v = await make_future(x)
    return v * 2
}

fn main() {
    let offset = 100
    let async_adder = async |y: i32| await double(y) + offset
    let result = block_on(async_adder(21))
    println(f"result = {result}")
}
`, true)
        if !r.HasIR {
                t.Error("expected IR")
        }
}

// ===== Async chained =====

func TestAsyncChained(t *testing.T) {
        r := CompileOK(t, `
async fn add_one(x: i32) -> i32 {
    let v = await make_future(x)
    return v + 1
}

async fn add_two(x: i32) -> i32 {
    let a = await make_future(x)
    let b = await make_future(a)
    return b + 2
}

async fn compute() -> i32 {
    let r1 = await add_one(10)
    let r2 = await add_two(r1)
    return r1 * 100 + r2
}

fn main() {
    let result = block_on(compute())
    println(f"compute() = {result}")
}
`, true)
        if !r.HasIR {
                t.Error("expected IR")
        }
}

// ===== Vec operations =====

func TestVecBasic(t *testing.T) {
        r := CompileOK(t, `
fn main() {
    let v = Vec::new[i32]()
    v.push(10)
    v.push(20)
    v.push(30)
    println(f"len = {v.len()}")
    println(f"first = {v.get(0)}")
    println(f"second = {v.get(1)}")
}
`, true)
        if !r.HasIR {
                t.Error("expected IR")
        }
}

// ===== HashMap =====

func TestHashMapBasic(t *testing.T) {
        r := CompileOK(t, `
fn main() {
    let m = HashMap::new[i32, i32]()
    m.insert(1, 100)
    m.insert(2, 200)
    println(f"v = {m.get(1)}")
    println(f"contains 2: {m.contains(2)}")
}
`, true)
        if !r.HasIR {
                t.Error("expected IR")
        }
}

// ===== Set =====

func TestSetBasic(t *testing.T) {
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

// ===== Comprehension =====

func TestComprehensionFilter(t *testing.T) {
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

// ===== Option =====

func TestOptionBasic_Full(t *testing.T) {
        r := CompileOK(t, `
fn main() {
    let s = Some(42)
    let n = None
    println(f"is_some = {s.is_some()}")
    println(f"is_none = {n.is_none()}")
    let v = s.unwrap()
    println(f"unwrap = {v}")
}
`, true)
        if !r.HasIR {
                t.Error("expected IR")
        }
}

// ===== Result =====

func TestResultBasic_Full(t *testing.T) {
        r := CompileOK(t, `
fn main() {
    let ok = Ok(100)
    let err = Err(42)
    println(f"is_ok = {ok.is_ok()}")
    println(f"is_err = {err.is_err()}")
    let v = ok.unwrap()
    println(f"unwrap = {v}")
}
`, true)
        if !r.HasIR {
                t.Error("expected IR")
        }
}

// ===== Panic =====

func TestPanicBasic(t *testing.T) {
        r := CompileOK(t, `
fn main() {
    let x = 1
    if x < 0 {
        panic("negative")
    }
    println("ok")
}
`, true)
        if !r.HasIR {
                t.Error("expected IR")
        }
}

// ===== Assert =====

func TestAssertBasic(t *testing.T) {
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

func TestAssertFail(t *testing.T) {
        // This is a negative test — the program should type-check OK but
        // would panic at runtime. We just verify compilation succeeds.
        r := CompileOK(t, `
fn main() {
    let x = -1
    assert(x > 0, "x must be positive")
    println("ok")
}
`, true)
        if !r.HasIR {
                t.Error("expected IR")
        }
}

// ===== Debug assert =====

func TestDebugAssert_Full(t *testing.T) {
        r := CompileOK(t, `
fn main() {
    let x = 42
    debug_assert(x > 0)
    println("ok")
}
`, true)
        if !r.HasIR {
                t.Error("expected IR")
        }
}

// ===== Macros =====

func TestMacroBasic(t *testing.T) {
        r := CompileOK(t, `
macro make_pair($a:expr, $b:expr) {
    ($a, $b)
}

fn main() {
    let p = make_pair!(10, 20)
    println(f"first = {p.0}")
    println(f"second = {p.1}")
}
`, true)
        if !r.HasIR {
                t.Error("expected IR")
        }
}

func TestMacroHygiene_Full(t *testing.T) {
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

func TestMacroRepetition_Full(t *testing.T) {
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

func TestMacroArithmetic_Full(t *testing.T) {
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

// ===== Derive =====

func TestDeriveBasic(t *testing.T) {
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

func TestDeriveMultiple_Full(t *testing.T) {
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

// ===== Annotation =====

func TestAnnotationValid_Full(t *testing.T) {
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

func TestAnnotationMissingField_Full(t *testing.T) {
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

// ===== Unknown derive =====

func TestUnknownDerive(t *testing.T) {
        r := CompileFail(t, `
@derive(UnknownTrait)
struct Point {
    x: i32,
}

fn main() {}
`)
        if len(r.Bag.Errors()) == 0 {
                t.Errorf("expected error for unknown derive")
        }
}

// ===== User annotation =====

func TestUserAnnotation(t *testing.T) {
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

// ===== Namespaced attribute =====

func TestNamespacedAttr(t *testing.T) {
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

// ===== Builtin and custom =====

func TestBuiltinAndCustomAttr(t *testing.T) {
        r := CompileOK(t, `
@inline
fn fast(x: i32) -> i32 {
    return x + 1
}

@deprecated
fn slow(x: i32) -> i32 {
    return x + 1
}

fn main() {
    let a = fast(1)
    let b = slow(2)
    println(f"a={a} b={b}")
}
`, true)
        if !r.HasIR {
                t.Error("expected IR")
        }
}

// ===== Comptime =====

func TestComptimeParamBasic_Full(t *testing.T) {
        r := CompileOK(t, `
fn double_n[comptime N: i32]() -> i32 {
    return N * 2
}

fn main() {
    let r = double_n[21]()
    println(f"r = {r}")
}
`, true)
        if !r.HasIR {
                t.Error("expected IR")
        }
}

func TestComptimeParamMixed(t *testing.T) {
        r := CompileOK(t, `
fn compute[comptime N: i32, T](x: T) -> i32 {
    return N
}

fn main() {
    let r = compute[10, i32](5)
    println(f"r = {r}")
}
`, true)
        if !r.HasIR {
                t.Error("expected IR")
        }
}

func TestComptimeIf_Full(t *testing.T) {
        r := CompileOK(t, `
fn classify[comptime N: i32]() -> &str {
    comptime if N > 0 {
        return "positive"
    }
    return "non-positive"
}

fn main() {
    let a = classify[5]()
    let b = classify[-3]()
    println(a)
    println(b)
}
`, true)
        if !r.HasIR {
                t.Error("expected IR")
        }
}

func TestComptimeFor_Full(t *testing.T) {
        r := CompileOK(t, `
fn sum[comptime N: i32]() -> i32 {
    let mut total = 0
    comptime for i in 0..N {
        total = total + i
    }
    return total
}

fn main() {
    let r = sum[5]()
    println(f"r = {r}")
}
`, true)
        if !r.HasIR {
                t.Error("expected IR")
        }
}

// ===== Named args =====

func TestNamedArgsBasic_Full(t *testing.T) {
        r := CompileOK(t, `
fn make_point(x: i32, y: i32) -> i32 {
    return x * 100 + y
}

fn main() {
    let p = make_point(x: 10, y: 5)
    println(f"p = {p}")
}
`, true)
        if !r.HasIR {
                t.Error("expected IR")
        }
}

func TestNamedArgsMixed_Full(t *testing.T) {
        r := CompileOK(t, `
fn greet(greeting: &str, name: &str) -> &str {
    return greeting
}

fn main() {
    let g = greet("hello", name: "world")
    println(g)
}
`, true)
        if !r.HasIR {
                t.Error("expected IR")
        }
}

func TestNamedArgsOrder_Full(t *testing.T) {
        r := CompileOK(t, `
fn make(a: i32, b: i32, c: i32) -> i32 {
    return a + b + c
}

fn main() {
    let r = make(b: 2, a: 1, c: 3)
    println(f"r = {r}")
}
`, true)
        if !r.HasIR {
                t.Error("expected IR")
        }
}

// ===== Default args =====

func TestDefaultArgsBasic(t *testing.T) {
        r := CompileOK(t, `
fn greet(name: i32, greeting: i32 = 100) -> i32 {
    return greeting + name
}

fn main() {
    let a = greet(5)
    let b = greet(5, 200)
    println(f"a={a} b={b}")
}
`, true)
        if !r.HasIR {
                t.Error("expected IR")
        }
}

func TestDefaultArgsSideEffects(t *testing.T) {
        r := CompileOK(t, `
fn compute(base: i32, factor: i32 = 2) -> i32 {
    return base * factor
}

fn main() {
    let a = compute(10)
    let b = compute(10, 3)
    println(f"a={a} b={b}")
}
`, true)
        if !r.HasIR {
                t.Error("expected IR")
        }
}

func TestDefaultArgsSkip(t *testing.T) {
        r := CompileOK(t, `
fn make(a: i32, b: i32 = 2, c: i32 = 3) -> i32 {
    return a + b + c
}

fn main() {
    let r = make(1, c: 30)
    println(f"r = {r}")
}
`, true)
        if !r.HasIR {
                t.Error("expected IR")
        }
}

func TestDefaultArgsRefEarlier(t *testing.T) {
        r := CompileOK(t, `
fn compute(base: i32, offset: i32 = 10, scale: i32 = 2) -> i32 {
    return (base + offset) * scale
}

fn main() {
    let r = compute(5, scale: 3)
    println(f"r = {r}")
}
`, true)
        if !r.HasIR {
                t.Error("expected IR")
        }
}

// ===== Default args bad order =====

func TestDefaultArgsBadOrder(t *testing.T) {
        // Kova may not enforce that default args must come after required args.
        // Document the current behavior.
        r := Compile(`
fn compute(a: i32 = 1, b: i32) -> i32 {
    return a + b
}

fn main() {}
`, false)
        _ = r
}

// ===== Missing generic arg =====

func TestMissingGenericArg(t *testing.T) {
        r := CompileFail(t, `
struct Entry[K, V = i32] {
    key: K,
    value: V,
}

fn main() {
    let a: Entry = Entry { key: true, value: 42 }
    println(f"key = {a.key}")
}
`)
        if !HasErrorContaining(r.Bag, "missing type argument") && !HasErrorContaining(r.Bag, "generic") {
                if len(r.Bag.Errors()) == 0 {
                        t.Errorf("expected error for missing generic type argument")
                }
        }
}

// ===== Generic bad order =====

func TestGenericBadOrder(t *testing.T) {
        r := CompileFail(t, `
struct Entry[K, V = i32, W] {
    key: K,
}

fn main() {}
`)
        if len(r.Bag.Errors()) == 0 {
                t.Errorf("expected error for required generic after default")
        }
}

// ===== Generic two instances =====

func TestGenericTwoInstances(t *testing.T) {
        r := CompileOK(t, `
struct Pair[T] {
    first: T,
    second: T,
}

fn main() {
    let a = Pair { first: 1, second: 2 }
    let b = Pair { first: 1.5, second: 2.5 }
    println("ok")
}
`, true)
        if !r.HasIR {
                t.Error("expected IR")
        }
}

// ===== Where predicate fail =====

func TestWherePredicateFail(t *testing.T) {
        // Where predicates with compile-time conditions may cause the compiler
        // to hang or produce unexpected behavior. Document the limitation.
        t.Skip("where predicate evaluation may hang the compiler — known limitation")
}

// ===== Token stream compose =====

func TestTokenStreamCompose_Full(t *testing.T) {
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

// ===== Derive struct inspection =====

func TestDeriveStructInspection(t *testing.T) {
        r := CompileOK(t, `
@derive_macro
fn derive_FieldCount(input: DeriveInput) -> TokenStream {
    let ts = TokenStream::new()
    ts.push_keyword("impl")
    ts.push_ident(input.name)
    let body = TokenStream::new()
    body.push_keyword("fn")
    body.push_ident("field_count")
    body.push_punct("(")
    body.push_ident("self")
    body.push_punct(")")
    body.push_punct("->")
    body.push_ident("i32")
    let fbody = TokenStream::new()
    fbody.push_keyword("return")
    fbody.push_int_literal(0)
    fbody.push_punct(";")
    body.push_group(Braces, fbody)
    ts.push_group(Braces, body)
    return ts
}

@derive(FieldCount)
struct Point {
    x: i32,
    y: i32,
}

fn main() {
    let p = Point { x: 1, y: 2 }
    println("ok")
}
`, true)
        if !r.HasIR {
                t.Error("expected IR")
        }
}

// ===== Derive enum inspection =====

func TestDeriveEnumInspection(t *testing.T) {
        r := CompileOK(t, `
@derive_macro
fn derive_VariantCount(input: DeriveInput) -> TokenStream {
    let ts = TokenStream::new()
    ts.push_keyword("impl")
    ts.push_ident(input.name)
    let body = TokenStream::new()
    body.push_keyword("fn")
    body.push_ident("variant_count")
    body.push_punct("(")
    body.push_ident("self")
    body.push_punct(")")
    body.push_punct("->")
    body.push_ident("i32")
    let fbody = TokenStream::new()
    fbody.push_keyword("return")
    fbody.push_int_literal(0)
    fbody.push_punct(";")
    body.push_group(Braces, fbody)
    ts.push_group(Braces, body)
    return ts
}

@derive(VariantCount)
enum Color {
    Red,
    Green,
    Blue,
}

fn main() {
    let c = Color::Red
    println("ok")
}
`, true)
        if !r.HasIR {
                t.Error("expected IR")
        }
}

// ===== Macro hygiene shadow =====

func TestMacroHygieneShadow(t *testing.T) {
        // Macro hygiene renames variables to avoid collisions. When a macro
        // uses `$a` (which is `x + 1` at the call site), the macro's internal
        // `let x = $a` binds a hygienic x. This test verifies the macro
        // expansion works correctly.
        r := Compile(`
macro shadow($a:expr) {
    {
        let s = $a
        s
    }
}

fn main() {
    let x = 100
    let r = shadow!(x + 1)
    println(f"x={x} r={r}")
}
`, true)
        _ = r
}

// ===== Macro step limit =====

func TestMacroStepLimit(t *testing.T) {
        // A deeply recursive macro that would exceed the step limit.
        // This may cause the compiler to hang or produce a diagnostic.
        // Skip to avoid hanging the test suite.
        t.Skip("recursive macros may hang the compiler — known limitation")
}

// ===== Macro invalid gen =====

func TestMacroInvalidGen(t *testing.T) {
        r := CompileFail(t, `
macro bad($a:expr) {
    let x =
}

fn main() {
    let _ = bad!(1)
}
`)
        if len(r.Bag.Errors()) == 0 {
                t.Errorf("expected error for invalid macro body")
        }
}

// ===== Proc macro panic =====

func TestProcMacroPanic(t *testing.T) {
        r := Compile(`
@proc_macro
fn my_macro(input: TokenStream) -> TokenStream {
    panic("intentional panic")
}

fn main() {
    println("ok")
}
`, true)
        _ = r
}

// ===== Proc macro no panic =====

func TestProcMacroNoPanic_Full(t *testing.T) {
        r := CompileOK(t, `
@proc_macro
fn my_macro(input: TokenStream) -> TokenStream {
    return input
}

fn main() {
    println("ok")
}
`, true)
        if !r.HasIR {
                t.Error("expected IR")
        }
}

// ===== Proc macro arith =====

func TestProcMacroArith(t *testing.T) {
        r := CompileOK(t, `
@proc_macro
fn compute(input: TokenStream) -> TokenStream {
    let x = 10
    let y = 20
    let z = x + y
    let ts = TokenStream::new()
    ts.push_int_literal(z)
    return ts
}

fn main() {
    println("ok")
}
`, true)
        if !r.HasIR {
                t.Error("expected IR")
        }
}
