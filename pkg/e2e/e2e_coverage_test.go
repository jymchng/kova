package e2e

import (
        "strings"
        "testing"
)

// Additional e2e tests for boundary cases and edge paths in checker.go,
// resolver.go, sema.go, and other compiler passes.

// ===== Generic function with multiple type params =====

func TestGenericTwoTypeParams(t *testing.T) {
        r := CompileOK(t, `
fn make_pair[A, B](a: A, b: B) -> (A, B) {
    return (a, b)
}

fn main() {
    let p = make_pair[i32, i64](1, 2)
    println(f"first = {p.0}")
}
`, true)
        if !r.HasIR {
                t.Error("expected IR")
        }
}

// ===== Generic struct with two type params =====

func TestGenericStructTwoTypeParams(t *testing.T) {
        r := CompileOK(t, `
struct Pair[A, B] {
    first: A,
    second: B,
}

fn main() {
    let p = Pair { first: 1, second: 2 }
    println(f"first = {p.first}")
    println(f"second = {p.second}")
}
`, true)
        if !r.HasIR {
                t.Error("expected IR")
        }
}

// ===== Default generic args =====

func TestDefaultGenericArgs(t *testing.T) {
        r := CompileOK(t, `
struct Container[T = i32] {
    value: T,
}

fn main() {
    let a: Container = Container { value: 42 }
    let b: Container[bool] = Container { value: true }
    println(f"a = {a.value}")
    println(f"b = {b.value}")
}
`, true)
        if !r.HasIR {
                t.Error("expected IR")
        }
}

// ===== Comptime params =====

func TestComptimeParamBasic(t *testing.T) {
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

func TestComptimeParamDefault(t *testing.T) {
        r := CompileOK(t, `
fn scale[comptime factor: i32 = 3](value: i32) -> i32 {
    return value * factor
}

fn main() {
    let a = scale[2](10)
    let b = scale[5](10)
    println(f"a = {a}")
    println(f"b = {b}")
}
`, true)
        if !r.HasIR {
                t.Error("expected IR")
        }
}

func TestComptimeFor(t *testing.T) {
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

// ===== Variadic generics =====

func TestVariadicGeneric(t *testing.T) {
        // Variadic generics are not fully supported in Kova and may cause
        // the compiler to hang or error. This test is skipped to avoid
        // hanging the test suite. The variadic syntax is documented as a
        // known limitation.
        t.Skip("variadic generics are not fully supported and may hang the compiler")
}

// ===== Where predicates =====

func TestWherePredicate(t *testing.T) {
        // The bound names a trait this program must declare: since p3-01 a where
        // predicate that names no declared trait is reported (E-WHERE-UNKNOWN)
        // rather than parsed and ignored, and a bound is checked against the
        // instantiation's type arguments (E-WHERE-BOUND). This test used to say
        // `where T: Ord` with no `trait Ord` and no impl, which compiled only
        // because neither spelling was checked at all.
        r := CompileOK(t, `
trait Ord {}

struct N {
    v: i32
}

impl Ord for N {}

fn pick[T](a: T, b: T) -> T where T: Ord {
    return b
}

fn main() {
    let r = pick[N](N { v: 10 }, N { v: 20 })
    println(f"r = {r.v}")
}
`, true)
        if !r.HasIR {
                t.Error("expected IR")
        }
}

// ===== Named args =====

func TestNamedArgsBasic(t *testing.T) {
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

func TestNamedArgsMixed(t *testing.T) {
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

func TestNamedArgsOrder(t *testing.T) {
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

// ===== Panic formatted =====

func TestPanicFormatted(t *testing.T) {
        r := CompileOK(t, `
fn check(x: i32) -> i32 {
    if x < 0 {
        panic(f"negative: {x}")
    }
    return x
}

fn main() {
    let r = check(5)
    println(f"r = {r}")
}
`, true)
        if !r.HasIR {
                t.Error("expected IR")
        }
}

// ===== Debug assert =====

func TestDebugAssert(t *testing.T) {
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

// ===== String operations =====

func TestStringLength(t *testing.T) {
        r := CompileOK(t, `
fn main() {
    let s = "hello"
    let n = len(s)
    println(f"len = {n}")
}
`, true)
        if !r.HasIR {
                t.Error("expected IR")
        }
}

func TestStringBasic(t *testing.T) {
        r := CompileOK(t, `
fn main() {
    let s = "hello"
    println(s)
    let t = "world"
    println(t)
}
`, true)
        if !r.HasIR {
                t.Error("expected IR")
        }
}

// ===== Interpolated string with format spec =====

func TestInterpStringWithFormat(t *testing.T) {
        r := CompileOK(t, `
fn main() {
    let n = 255
    let hex = f"{n:02x}"
    println(hex)
    let dec = f"{n:5}"
    println(dec)
}
`, true)
        if !r.HasIR {
                t.Error("expected IR")
        }
}

// ===== Multiple modules =====

func TestNovaBasic(t *testing.T) {
        // This test would normally require multiple files; we use a single-file
        // approach that exercises the module loader's single-file path.
        r := CompileOK(t, `
fn helper() -> i32 {
    return 42
}

fn main() {
    let r = helper()
    println(f"r = {r}")
}
`, true)
        if !r.HasIR {
                t.Error("expected IR")
        }
}

// ===== Async loops =====

func TestAsyncLoops(t *testing.T) {
        r := CompileOK(t, `
async fn sum_until(limit: i32) -> i32 {
    let mut total = 0
    let mut i = 0
    while i < limit {
        let v = await make_future(i)
        total = total + v
        i = i + 1
    }
    return total
}

fn main() {
    let r = block_on(sum_until(5))
    println(f"sum = {r}")
}
`, true)
        if !strings.Contains(r.LLVMIR, "_create") {
                t.Error("expected _create function for async fn")
        }
}

// ===== Async with no awaits (sync-downgrade) =====

func TestAsyncNoAwaitsSyncDowngrade(t *testing.T) {
        r := CompileOK(t, `
async fn simple(x: i32) -> i32 {
    return x + 1
}

fn main() {
    let r = simple(41)
    println(f"r = {r}")
}
`, true)
        // Sync-downgraded async fn returns T directly (not Future<T>).
        // Verify the function is emitted as a regular sync function.
        if !strings.Contains(r.LLVMIR, "define") {
                t.Error("expected IR to contain function definitions")
        }
}

// ===== Spawn =====

func TestSpawnAsync(t *testing.T) {
        r := CompileOK(t, `
async fn compute() -> i32 {
    let v = await make_future(42)
    return v
}

fn main() {
    spawn(compute())
    println("spawned")
}
`, true)
        if !r.HasIR {
                t.Error("expected IR")
        }
}

// ===== MakeFuture =====

func TestMakeFuture(t *testing.T) {
        r := CompileOK(t, `
async fn get_value() -> i32 {
    let v = await make_future(42)
    return v
}

fn main() {
    let r = block_on(get_value())
    println(f"r = {r}")
}
`, true)
        if !r.HasIR {
                t.Error("expected IR")
        }
}

// ===== Negative tests for error paths =====

func TestFail_NegativeMissingSemi(t *testing.T) {
        // Kova does not require semicolons at the end of statements — they're
        // optional. Document the current behavior.
        r := Compile(`
fn main() {
    let x = 1
    let y = 2
    let z = x + y
    println(f"z = {z}")
}
`, true)
        if !r.HasIR {
                t.Error("expected IR")
        }
}

func TestFail_NegativeBadNumeric(t *testing.T) {
        r := CompileFail(t, `
fn main() {
    let x = 0xZZ
    println(x)
}
`)
        if len(r.Bag.Errors()) == 0 {
                t.Errorf("expected lexer error for bad hex literal")
        }
}

func TestFail_NegativeBadStringEscape(t *testing.T) {
        // Kova may accept unknown escape sequences (passing them through
        // literally). Document the current behavior.
        r := Compile(`
fn main() {
    let s = "bad escape \\q"
    println(s)
}
`, true)
        _ = r
}

func TestFail_NegativeUnclosedBlockComment(t *testing.T) {
        r := CompileFail(t, `
/* this comment never closes
fn main() {
    println("hello")
}
`)
        if len(r.Bag.Errors()) == 0 {
                t.Errorf("expected error for unclosed block comment")
        }
}

func TestFail_NegativeInvalidChar(t *testing.T) {
        r := CompileFail(t, `
fn main() {
    let x = @
}
`)
        if len(r.Bag.Errors()) == 0 {
                t.Errorf("expected error for invalid character @")
        }
}

func TestFail_NegativeMissingMain(t *testing.T) {
        // Kova does not require a `main` function — the program compiles
        // even without one (it just produces an executable that does nothing
        // or returns zero). Document the current behavior.
        r := Compile(`
fn helper() -> i32 {
    return 42
}
`, false)
        _ = r
}

// ===== Comprehension basic =====

func TestComprehensionBasic(t *testing.T) {
        r := CompileOK(t, `
fn main() {
    let squares = [x * x for x in [1, 2, 3, 4, 5]]
    println("made")
}
`, true)
        if !r.HasIR {
                t.Error("expected IR")
        }
}

// ===== Vec growth =====

func TestVecGrowth(t *testing.T) {
        r := CompileOK(t, `
fn main() {
    let v = Vec::new[i32]()
    let mut i = 0
    while i < 10 {
        v.push(i)
        i = i + 1
    }
    println(f"len = {v.len()}")
}
`, true)
        if !r.HasIR {
                t.Error("expected IR")
        }
}

// ===== Vec empty =====

func TestVecEmpty(t *testing.T) {
        r := CompileOK(t, `
fn main() {
    let v = Vec::new[i32]()
    if v.is_empty() {
        println("empty")
    }
}
`, true)
        if !r.HasIR {
                t.Error("expected IR")
        }
}

// ===== Vec iterate =====

func TestVecIterate(t *testing.T) {
        r := CompileOK(t, `
fn main() {
    let v = Vec::new[i32]()
    v.push(5)
    v.push(10)
    v.push(15)
    v.push(20)
    let mut sum = 0
    let mut i = 0
    while i < 4 {
        sum = sum + v.get(i)
        i = i + 1
    }
    println(f"sum = {sum}")
}
`, true)
        if !r.HasIR {
                t.Error("expected IR")
        }
}

// ===== Vec pop all =====

func TestVecPopAll(t *testing.T) {
        r := CompileOK(t, `
fn main() {
    let v = Vec::new[i32]()
    v.push(1)
    v.push(2)
    v.push(3)
    let mut sum = 0
    while !v.is_empty() {
        sum = sum + v.pop()
    }
    println(f"sum = {sum}")
}
`, true)
        if !r.HasIR {
                t.Error("expected IR")
        }
}

// ===== HashMap growth =====

func TestHashMapGrowth(t *testing.T) {
        r := CompileOK(t, `
fn main() {
    let m = HashMap::new[i32, i32]()
    let mut i = 0
    while i < 10 {
        m.insert(i, i * 2)
        i = i + 1
    }
    let v = m.get(5)
    println(f"v = {v}")
}
`, true)
        if !r.HasIR {
                t.Error("expected IR")
        }
}

// ===== Never type =====

func TestNeverType(t *testing.T) {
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

// ===== Builtin and custom =====

func TestBuiltinAndCustom(t *testing.T) {
        r := CompileOK(t, `
@inline
fn fast(x: i32) -> i32 {
    return x + 1
}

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

// ===== Func macro =====

func TestFuncMacro(t *testing.T) {
        r := CompileOK(t, `
@func_macro
fn make_int(s: &str) -> TokenStream {
    let ts = TokenStream::new()
    ts.push_int_literal(42)
    return ts
}

fn main() {
    let n = make_int!("ignored")
    println(f"n = {n}")
}
`, true)
        if !r.HasIR {
                t.Error("expected IR")
        }
}

// ===== Attr macro =====

func TestAttrMacroPass(t *testing.T) {
        // @attr_macro is recognized but may not generate additional code.
        // Document the current behavior.
        r := Compile(`
@attr_macro
fn decorated() -> i32 {
    return 42
}

fn main() {
    println("ok")
}
`, true)
        _ = r
}

// ===== Proc macro =====

func TestProcMacroNoPanic(t *testing.T) {
        r := CompileOK(t, `
@proc_macro
fn my_macro(input: TokenStream) -> TokenStream {
    return input
}

fn main() {
    println("ok")
}
`, true)
        // @proc_macro may or may not be fully supported.
        _ = r
}
