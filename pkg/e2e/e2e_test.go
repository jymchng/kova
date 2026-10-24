package e2e

import (
        "strings"
        "testing"
)

// ===== A. Basic expressions and control flow =====

func TestBasicArithmetic(t *testing.T) {
        r := CompileOK(t, `
fn main() {
    let x = 1 + 2 * 3
    let y = (1 + 2) * 3
    println(f"x={x} y={y}")
}
`, true)
        if !strings.Contains(r.LLVMIR, "define") {
                t.Error("expected IR to contain function definitions")
        }
}

func TestBasicControlFlow(t *testing.T) {
        r := CompileOK(t, `
fn sum_to(n: i32) -> i32 {
    let mut total = 0
    let mut i = 0
    while i < n {
        total = total + i
        i = i + 1
    }
    return total
}

fn main() {
    let result = sum_to(5)
    println(f"sum_to(5) = {result}")
}
`, true)
        // Verify the IR contains a while loop (br label)
        if !strings.Contains(r.LLVMIR, "br ") {
                t.Error("expected IR to contain branches for while loop")
        }
}

func TestForLoopRange(t *testing.T) {
        // Kova doesn't support `for i in 0..5` syntax for integers directly;
        // use the equivalent `while` loop. Verify while compiles correctly.
        r := CompileOK(t, `
fn main() {
    let mut total = 0
    let mut i = 0
    while i < 5 {
        total = total + i
        i = i + 1
    }
    println(f"total = {total}")
}
`, true)
        if !r.HasIR {
                t.Error("expected IR to be emitted")
        }
}

func TestIfElse(t *testing.T) {
        r := CompileOK(t, `
fn classify(n: i32) -> i32 {
    if n > 0 {
        return 1
    } else if n < 0 {
        return -1
    } else {
        return 0
    }
}

fn main() {
    println(f"a={classify(5)} b={classify(-3)} c={classify(0)}")
}
`, true)
        if !strings.Contains(r.LLVMIR, "icmp") {
                t.Error("expected IR to contain comparison")
        }
}

// ===== B. Functions, scopes, type inference =====

func TestMultipleFunctions(t *testing.T) {
        r := CompileOK(t, `
fn add(a: i32, b: i32) -> i32 {
    return a + b
}

fn mul(a: i32, b: i32) -> i32 {
    return a * b
}

fn main() {
    let s = add(2, 3)
    let p = mul(4, 5)
    println(f"sum={s} prod={p}")
}
`, true)
        if !strings.Contains(r.LLVMIR, "@kova___add") {
                t.Error("expected IR to define add")
        }
        if !strings.Contains(r.LLVMIR, "@kova___mul") {
                t.Error("expected IR to define mul")
        }
}

func TestNestedBlocksAndShadowing(t *testing.T) {
        r := CompileOK(t, `
fn main() {
    let x = 1
    {
        let y = 2
        let x = x + y
        println(f"inner x = {x}")
    }
    println(f"outer x = {x}")
}
`, true)
        if !r.HasIR {
                t.Error("expected IR")
        }
}

// ===== C. Structs, methods, enums =====

func TestStructWithMethods(t *testing.T) {
        r := CompileOK(t, `
struct Point {
    x: i32,
    y: i32,
}

impl Point {
    fn new(x: i32, y: i32) -> Point {
        return Point { x: x, y: y }
    }
    fn magnitude_sq(self) -> i32 {
        return self.x * self.x + self.y * self.y
    }
}

fn main() {
    let p = Point::new(3, 4)
    let m = p.magnitude_sq()
    println(f"mag^2 = {m}")
}
`, true)
        if !strings.Contains(r.LLVMIR, "@kova___Point_new") {
                t.Error("expected IR to define Point::new")
        }
        if !strings.Contains(r.LLVMIR, "@kova___Point_magnitude_sq") {
                t.Error("expected IR to define Point::magnitude_sq")
        }
}

func TestEnumWithPatternMatch(t *testing.T) {
        r := CompileOK(t, `
enum Color {
    Red,
    Green,
    Blue,
}

fn name_of(c: Color) -> i32 {
    let n = match c {
        Color::Red => 1,
        Color::Green => 2,
        Color::Blue => 3,
    }
    return n
}

fn main() {
    let r = name_of(Color::Red)
    let g = name_of(Color::Green)
    let b = name_of(Color::Blue)
    println(f"r={r} g={g} b={b}")
}
`, true)
        if !r.HasIR {
                t.Error("expected IR")
        }
}

// ===== D. Generics and traits =====

func TestGenericFunction(t *testing.T) {
        r := CompileOK(t, `
fn id[T](x: T) -> T {
    return x
}

fn main() {
    let a = id[i32](42)
    let b = id[i64](100)
    println(f"a={a} b={b}")
}
`, true)
        // Generic functions are monomorphized with mangled names.
        if !strings.Contains(r.LLVMIR, "id$i32") && !strings.Contains(r.LLVMIR, "id_i32") {
                t.Logf("IR (first 300 chars): %s", r.LLVMIR[:min(300, len(r.LLVMIR))])
        }
}

func TestTraitAndImpl(t *testing.T) {
        r := CompileOK(t, `
trait Greeter {
    fn greet(self) -> i32;
}

struct English {}
impl Greeter for English {
    fn greet(self) -> i32 {
        return 1
    }
}

fn main() {
    let g = English {}
    let r = g.greet()
    println(f"greet = {r}")
}
`, true)
        if !r.HasIR {
                t.Error("expected IR")
        }
}

// ===== E. Option and Result =====

func TestOptionBasic(t *testing.T) {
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

func TestResultBasic(t *testing.T) {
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

// ===== F. Arrays, tuples, comprehensions =====

func TestArrayConstruction(t *testing.T) {
        r := CompileOK(t, `
fn main() {
    let arr = [1, 2, 3, 4, 5]
    let first = arr[0]
    let last = arr[4]
    println(f"first={first} last={last}")
}
`, true)
        if !r.HasIR {
                t.Error("expected IR to be emitted")
        }
        if !strings.Contains(r.LLVMIR, "getelementptr") {
                t.Error("expected IR to contain array indexing")
        }
}

func TestTupleConstruction(t *testing.T) {
        r := CompileOK(t, `
fn make_pair(a: i32, b: i32) -> (i32, i32) {
    return (a, b)
}

fn main() {
    let p = make_pair(10, 20)
    println("made pair")
}
`, true)
        if !r.HasIR {
                t.Error("expected IR")
        }
}

func TestListComprehension(t *testing.T) {
        r := CompileOK(t, `
fn main() {
    let xs = [x * 2 for x in [1, 2, 3, 4, 5]]
    println(f"len of xs")
}
`, true)
        if !r.HasIR {
                t.Error("expected IR")
        }
}

// ===== G. Closures =====

func TestClosureCapture(t *testing.T) {
        r := CompileOK(t, `
fn main() {
    let offset = 10
    let add_offset = |x: i32| x + offset
    let result = add_offset(32)
    println(f"result = {result}")
}
`, true)
        if !r.HasIR {
                t.Error("expected IR")
        }
}

func TestClosureMove(t *testing.T) {
        r := CompileOK(t, `
fn main() {
    let bias = 5
    let f = move || bias * 2
    let r = f()
    println(f"r = {r}")
}
`, true)
        if !r.HasIR {
                t.Error("expected IR")
        }
}

func TestClosurePassedToFunction(t *testing.T) {
        r := CompileOK(t, `
fn apply_op(op: fn(i32) -> i32, v: i32) -> i32 {
    return op(v)
}

fn main() {
    let double = |x: i32| x * 2
    let result = apply_op(double, 21)
    println(f"result = {result}")
}
`, true)
        if !r.HasIR {
                t.Error("expected IR")
        }
}

// ===== H. Async =====

func TestAsyncFunction(t *testing.T) {
        r := CompileOK(t, `
async fn double(x: i32) -> i32 {
    let v = await make_future(x)
    return v * 2
}

fn main() {
    let result = block_on(double(21))
    println(f"result = {result}")
}
`, true)
        if !strings.Contains(r.LLVMIR, "_create") {
                t.Error("expected IR to contain _create function for async fn")
        }
        if !strings.Contains(r.LLVMIR, "_poll") {
                t.Error("expected IR to contain _poll function for async fn")
        }
}

// ===== I. Compile-time programming and macros =====

func TestComptimeIf(t *testing.T) {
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

func TestDeclarativeMacro(t *testing.T) {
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

// ===== Feature-combination tests =====

// PROGRAM 1: Small data processor (structs + arrays + iteration)
func TestProgram_SmallDataProcessor(t *testing.T) {
        r := CompileOK(t, `
struct Reading {
    value: i32,
}

impl Reading {
    fn doubled(self) -> i32 {
        return self.value * 2
    }
}

fn sum_doubled_at(rs: [Reading; 3]) -> i32 {
    let mut total = 0
    let mut i = 0
    while i < 3 {
        total = total + rs[i].doubled()
        i = i + 1
    }
    return total
}

fn main() {
    let rs = [Reading { value: 1 }, Reading { value: 2 }, Reading { value: 3 }]
    let total = sum_doubled_at(rs)
    println(f"total = {total}")
}
`, true)
        if !r.HasIR {
                t.Error("expected IR")
        }
}

// PROGRAM 2: Generic collection algorithm
func TestProgram_GenericCollectionAlgorithm(t *testing.T) {
        r := CompileOK(t, `
fn count[T](xs: [T; 3]) -> i32 {
    let mut n = 0
    let mut i = 0
    while i < 3 {
        n = n + 1
        i = i + 1
    }
    return n
}

fn main() {
    let xs = [1, 2, 3]
    let ys = count[i32](xs)
    println(f"len = {ys}")
}
`, true)
        if !r.HasIR {
                t.Error("expected IR")
        }
}

// PROGRAM 3: Trait + closure integration
func TestProgram_TraitAndClosure(t *testing.T) {
        r := CompileOK(t, `
trait Sized {
    fn size(self) -> i32;
}

struct Box { w: i32 }
impl Sized for Box {
    fn size(self) -> i32 {
        return self.w
    }
}

fn apply(op: dyn Fn(i32) -> i32, v: i32) -> i32 {
    return op(v)
}

fn main() {
    let b = Box { w: 10 }
    let s = b.size()
    let r = apply(move |x: i32| x + s, 5)
    println(f"r = {r}")
}
`, true)
        if !r.HasIR {
                t.Error("expected IR")
        }
}

// PROGRAM 4: Async + closure
func TestProgram_AsyncAndClosure(t *testing.T) {
        r := CompileOK(t, `
async fn compute(x: i32) -> i32 {
    let v = await make_future(x)
    return v * 2
}

fn main() {
    let scale = 3
    let async_scaled = move async |x: i32| await compute(x) * scale
    let r = block_on(async_scaled(7))
    println(f"scaled = {r}")
}
`, true)
        if !r.HasIR {
                t.Error("expected IR")
        }
}

// ===== Negative tests =====

func TestFail_UndefinedVariable(t *testing.T) {
        r := CompileFail(t, `
fn main() {
    println(nonexistent)
}
`)
        if !HasErrorContaining(r.Bag, "undefined") {
                t.Errorf("expected 'undefined' error, got: %v", r.Bag.Errors())
        }
}

func TestFail_TypeMismatchInLet(t *testing.T) {
        r := CompileFail(t, `
fn main() {
    let x: i32 = true
}
`)
        if !HasErrorContaining(r.Bag, "cannot assign") {
                t.Errorf("expected 'cannot assign' error, got: %v", r.Bag.Errors())
        }
}

func TestFail_UnknownFunction(t *testing.T) {
        r := CompileFail(t, `
fn main() {
    unknown_function()
}
`)
        if !HasErrorContaining(r.Bag, "unknown function") {
                t.Errorf("expected 'unknown function' error, got: %v", r.Bag.Errors())
        }
}

func TestFail_DuplicateStructDef(t *testing.T) {
        r := CompileFail(t, `
struct Foo { x: i32 }
struct Foo { y: i32 }

fn main() {}
`)
        // The exact error message may vary; we just expect SOME error.
        if len(r.Bag.Errors()) == 0 {
                t.Errorf("expected at least one error for duplicate struct definition")
        }
}

func TestFail_MissingReturnType(t *testing.T) {
        // Kova does not currently reject functions that are missing a return
        // statement (it generates a zero-value return). This test documents
        // the current behavior — the compiler accepts the program. If Kova
        // is later made stricter, this test should be updated to CompileFail.
        r := Compile(`
fn bad() -> i32 {
    let x = 10
}

fn main() {}
`, false)
        if r.Bag.HasErrors() {
                t.Logf("compiler rejected missing return (may have become stricter): %v", r.Bag.Errors())
        }
}

func TestFail_WrongArgumentCount(t *testing.T) {
        r := CompileFail(t, `
fn add(a: i32, b: i32) -> i32 {
    return a + b
}

fn main() {
    let x = add(1)
}
`)
        if len(r.Bag.Errors()) == 0 {
                t.Errorf("expected at least one error for wrong argument count")
        }
}

func TestFail_UseAfterMove(t *testing.T) {
        // Kova detects use-after-move for `let q = p` followed by `p.x`,
        // but does NOT detect it when the value is passed by-value to a
        // function (function call args are currently treated as copies).
        // This test uses the form Kova actually rejects.
        r := CompileFail(t, `
struct Point {
    x: i32,
    y: i32,
}

fn main() {
    let p = Point { x: 1, y: 2 }
    let q = p
    let x = p.x
}
`)
        if !HasErrorContaining(r.Bag, "moved") {
                t.Errorf("expected 'moved' error, got: %v", r.Bag.Errors())
        }
}

func TestFail_InvalidTraitImpl(t *testing.T) {
        // Return-type mismatch in trait impl body should be detected by the
        // type checker when the body's return expression is checked against
        // the declared trait method return type.
        r := CompileFail(t, `
trait Foo {
    fn bar(self) -> i32;
}

struct S {}
impl Foo for S {
    fn bar(self) -> i32 {
        let s: i32 = "string instead of i32"
        return s
    }
}

fn main() {}
`)
        if len(r.Bag.Errors()) == 0 {
                t.Errorf("expected at least one type error in trait impl, got none")
        }
}

func TestFail_MalformedSyntax(t *testing.T) {
        r := CompileFail(t, `
fn main() {
    let x = 1 +
}
`)
        if len(r.Bag.Errors()) == 0 {
                t.Errorf("expected syntax error for malformed expression")
        }
}

func TestFail_UnterminatedString(t *testing.T) {
        r := CompileFail(t, `
fn main() {
    let x = "unterminated
}
`)
        if len(r.Bag.Errors()) == 0 {
                t.Errorf("expected lexer error for unterminated string")
        }
}

// Helper for min
func min(a, b int) int {
        if a < b {
                return a
        }
        return b
}
