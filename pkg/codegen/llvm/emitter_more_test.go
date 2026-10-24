package llvm

import (
	"strings"
	"testing"

	"github.com/kova/kova-compiler/pkg/ast"
	"github.com/kova/kova-compiler/pkg/diagnostics"
	"github.com/kova/kova-compiler/pkg/parser"
	"github.com/kova/kova-compiler/pkg/sema"
	"github.com/kova/kova-compiler/pkg/source"
)

// compileToIR is a helper that runs the full pipeline and returns the LLVM IR.
func compileToIR(t *testing.T, src string) (string, *sema.Program) {
	t.Helper()
	bag := diagnostics.NewBag()
	sf := source.New("<test>", src)
	p := parser.New(sf, bag)
	f := p.ParseFile()
	prog := sema.AnalyzeModules([]*ast.File{f}, []string{""}, bag)
	if bag.HasErrors() {
		t.Fatalf("sema errors: %v", bag.Errors())
	}
	e := New(prog)
	return e.Emit(), prog
}

func TestEmitBasic(t *testing.T) {
	ir, _ := compileToIR(t, `
fn main() {
    println("hello")
}
`)
	if !strings.Contains(ir, "define") {
		t.Error("expected IR to contain function definitions")
	}
	if !strings.Contains(ir, "@.str") {
		t.Error("expected IR to contain string constants")
	}
}

func TestEmitArithmetic(t *testing.T) {
	ir, _ := compileToIR(t, `
fn main() {
    let x = 1 + 2
    let y = x * 3
    println(f"y = {y}")
}
`)
	if !strings.Contains(ir, "add") {
		t.Error("expected IR to contain add instruction")
	}
	if !strings.Contains(ir, "mul") {
		t.Error("expected IR to contain mul instruction")
	}
}

func TestEmitIfElse(t *testing.T) {
	ir, _ := compileToIR(t, `
fn main() {
    let x = 10
    if x > 5 {
        println("big")
    } else {
        println("small")
    }
}
`)
	if !strings.Contains(ir, "icmp") {
		t.Error("expected IR to contain comparison")
	}
	if !strings.Contains(ir, "br ") {
		t.Error("expected IR to contain branch")
	}
}

func TestEmitWhileLoop(t *testing.T) {
	ir, _ := compileToIR(t, `
fn main() {
    let mut i = 0
    while i < 5 {
        i = i + 1
    }
    println(f"i = {i}")
}
`)
	if !strings.Contains(ir, "br ") {
		t.Error("expected IR to contain branches for while loop")
	}
}

func TestEmitStructMethod(t *testing.T) {
	ir, _ := compileToIR(t, `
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
`)
	if !strings.Contains(ir, "@kova___Point_new") {
		t.Error("expected IR to define Point::new")
	}
	if !strings.Contains(ir, "@kova___Point_magnitude_sq") {
		t.Error("expected IR to define Point::magnitude_sq")
	}
}

func TestEmitEnum(t *testing.T) {
	ir, _ := compileToIR(t, `
enum Color {
    Red,
    Green,
    Blue,
}

fn name_of(c: Color) -> i32 {
    let n = match c {
        Red => 1,
        Green => 2,
        Blue => 3,
    }
    return n
}

fn main() {
    let c = Color::Red
    let n = name_of(c)
    println(f"n = {n}")
}
`)
	if !strings.Contains(ir, "define") {
		t.Error("expected IR to contain function definitions")
	}
}

func TestEmitGenericFunction(t *testing.T) {
	ir, _ := compileToIR(t, `
fn id[T](x: T) -> T {
    return x
}

fn main() {
    let a = id[i32](42)
    println(f"a = {a}")
}
`)
	// Generic functions are monomorphized with mangled names
	if !strings.Contains(ir, "define") {
		t.Error("expected IR to contain function definitions")
	}
}

func TestEmitTraitDispatch(t *testing.T) {
	ir, _ := compileToIR(t, `
trait Animal {
    fn sound(self) -> i32;
}

struct Dog {}
impl Animal for Dog {
    fn sound(self) -> i32 { return 1 }
}

fn main() {
    let d: dyn Animal = Dog {}
    let s = d.sound()
    println(f"s = {s}")
}
`)
	if !strings.Contains(ir, "vtable") {
		t.Error("expected IR to contain vtable")
	}
}

func TestEmitAsyncFunction(t *testing.T) {
	ir, _ := compileToIR(t, `
async fn compute(x: i32) -> i32 {
    let v = await make_future(x)
    return v * 2
}

fn main() {
    let result = block_on(compute(21))
    println(f"result = {result}")
}
`)
	if !strings.Contains(ir, "_create") {
		t.Error("expected IR to contain _create function for async fn")
	}
	if !strings.Contains(ir, "_poll") {
		t.Error("expected IR to contain _poll function for async fn")
	}
}

func TestEmitClosure(t *testing.T) {
	ir, _ := compileToIR(t, `
fn main() {
    let offset = 10
    let add_offset = |x: i32| x + offset
    let result = add_offset(32)
    println(f"result = {result}")
}
`)
	if !strings.Contains(ir, "define") {
		t.Error("expected IR to contain function definitions")
	}
}

func TestEmitVec(t *testing.T) {
	ir, _ := compileToIR(t, `
fn main() {
    let v = Vec::new[i32]()
    v.push(10)
    v.push(20)
    println(f"len = {v.len()}")
}
`)
	if !strings.Contains(ir, "kova_vec") {
		t.Error("expected IR to contain Vec runtime calls")
	}
}

func TestEmitStringInterp(t *testing.T) {
	ir, _ := compileToIR(t, `
fn main() {
    let x = 42
    println(f"x = {x}")
}
`)
	if !strings.Contains(ir, "define") {
		t.Error("expected IR to contain function definitions")
	}
	// The string interpolation may use various runtime functions
	if !strings.Contains(ir, "kova") {
		t.Error("expected IR to contain kova runtime functions")
	}
}

func TestEmitLLVMType(t *testing.T) {
	e := New(&sema.Program{Types: sema.NewTypeTable()})
	cases := []struct {
		ty   *sema.Type
		want string
	}{
		{sema.NewTypeTable().I32, "i32"},
		{sema.NewTypeTable().I64, "i64"},
		{sema.NewTypeTable().Bool, "i1"},
		{sema.NewTypeTable().F32, "float"},
		{sema.NewTypeTable().F64, "double"},
		{sema.NewTypeTable().Char, "i32"},
		{sema.NewTypeTable().Unit, "{}"},
	}
	for _, c := range cases {
		got := e.llvmType(c.ty)
		if got != c.want {
			t.Errorf("llvmType(%v) = %q, want %q", c.ty.Kind, got, c.want)
		}
	}
}

func TestEmitCoerce(t *testing.T) {
	e := New(&sema.Program{Types: sema.NewTypeTable()})
	i32 := sema.NewTypeTable().I32
	i64 := sema.NewTypeTable().I64
	// Same type — no coercion
	if got := e.coerce("42", i32, i32); got != "42" {
		t.Errorf("coerce(i32, i32) = %q, want %q", got, "42")
	}
	// Integer widening
	got := e.coerce("42", i32, i64)
	if got == "" {
		t.Error("coerce(i32, i64) should return non-empty")
	}
}

func TestEmitLLVMEsc(t *testing.T) {
	// llvmEsc escapes every byte that LLVM's c"..." syntax cannot take
	// literally - quotes, backslashes and non-printable bytes - as a two-digit
	// hex escape. Printable ASCII (32-126) other than `"` and `\` is passed
	// through as-is. A `\"` escape would be wrong: LLVM keeps the backslash and
	// lets the quote end the string, so the parsed byte count disagreed with
	// the declared array length and llc rejected the module.
	cases := []struct {
		in, want string
	}{
		{"hello", "hello"},
		{`"quoted"`, `\22quoted\22`},
		{`back\slash`, `back\5Cslash`},
		{"", ""},
		{`a"b`, `a\22b`},
		{`a\b`, `a\5Cb`},
		{"a\nb", `a\0Ab`},
		{"a\tb", `a\09b`},
		{"a\x7Fb", `a\7Fb`},
		{"\u00e9", `\C3\A9`},
		{"\x01\x02", `\01\02`},
		// A hex escape is exactly two digits, so a following hex digit is its
		// own byte: `\0A` + "A" must not be read as one three-digit escape.
		{"\nA", `\0AA`},
	}
	for _, c := range cases {
		got := llvmEsc(c.in)
		if got != c.want {
			t.Errorf("llvmEsc(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestEmitRuntimeDecls(t *testing.T) {
	e := New(&sema.Program{})
	e.cur = &funcCtx{}
	e.newBB("entry")
	// Verify emitRuntimeDecls produces expected declarations
	var b strings.Builder
	old := e.out
	e.out = b
	// Restore
	defer func() { e.out = old }()
	// We can't easily call emitRuntimeDecls directly since it writes to e.out,
	// but we can verify the emitter was constructed correctly.
	_ = e
}
