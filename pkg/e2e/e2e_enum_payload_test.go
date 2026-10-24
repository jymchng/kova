package e2e

import (
	"strings"
	"testing"
)

// Tests for user-defined enum payloads: construction must keep the payload
// arguments, match arms must be able to destructure them, and the code
// generator must emit real payload stores/loads instead of zero placeholders.

const enumPayloadProgram = `
enum Shape {
    Circle(i32),
    Rect(i32, i32),
    Empty,
}

fn area(s: Shape) -> i32 {
    match s {
        Shape::Circle(r) => r * r,
        Shape::Rect(w, h) => w * h,
        Shape::Empty => 0,
    }
}

fn main() {
    println(area(Shape::Circle(5)))
    println(area(Shape::Rect(3, 4)))
    println(area(Shape::Empty))
}
`

func TestEnumPayloadIRStoresAndLoadsFields(t *testing.T) {
	r := CompileOK(t, enumPayloadProgram, true)
	if !r.HasIR {
		t.Fatal("expected IR")
	}
	// The payload of the constructed value must be written to the payload
	// buffer of the enum type (tag + payload), not dropped.
	if !strings.Contains(r.LLVMIR, "enum.payload") {
		t.Error("expected payload addressing in the emitted IR")
	}
	if !strings.Contains(r.LLVMIR, "store i32 5") {
		t.Error("expected the Circle payload (i32 5) to be stored")
	}
	if !strings.Contains(r.LLVMIR, "store i32 3") || !strings.Contains(r.LLVMIR, "store i32 4") {
		t.Error("expected both Rect payload fields (i32 3, i32 4) to be stored")
	}
	if !strings.Contains(r.LLVMIR, "enum.fieldval") {
		t.Error("expected the match arm to load the payload field")
	}
	// The enum value must not be represented as a bare tag any more.
	if strings.Contains(r.LLVMIR, "[1 x i8]") {
		t.Error("enum payload should be laid out as aligned words, got byte-array placeholder")
	}
}

func TestEnumPayloadNestedPatternIsTested(t *testing.T) {
	r := CompileOK(t, `
enum Inner {
    One(i32),
    Two(i32),
}

enum Outer {
    Wrap(Inner),
    Plain(i32),
}

fn read(o: Outer) -> i32 {
    match o {
        Outer::Wrap(Inner::One(n)) => n,
        Outer::Wrap(Inner::Two(n)) => n * 2,
        Outer::Wrap(other) => 0 - 1,
        Outer::Plain(n) => n + n,
    }
}

fn main() {
    println(read(Outer::Wrap(Inner::One(3))))
    println(read(Outer::Wrap(Inner::Two(3))))
    println(read(Outer::Plain(9)))
}
`, true)
	if !r.HasIR {
		t.Fatal("expected IR")
	}
	// A nested variant pattern must contribute its own comparison (tag of the
	// inner enum), combined with the outer one.
	if strings.Count(r.LLVMIR, "mt.cmp") < 3 {
		t.Error("expected a tag comparison per enum pattern level")
	}
	if !strings.Contains(r.LLVMIR, "mt.and") {
		t.Error("expected the outer and inner pattern conditions to be combined")
	}
}

func TestEnumPayloadGenericTurbofish(t *testing.T) {
	r := CompileOK(t, `
enum Maybe[T] {
    Nothing,
    Just(T),
}

fn value(m: Maybe[i32]) -> i32 {
    match m {
        Maybe::Just(v) => v,
        Maybe::Nothing => 0 - 1,
    }
}

fn main() {
    println(value(Maybe[i32]::Just(21)))
    println(value(Maybe[i32]::Nothing))
}
`, true)
	if !r.HasIR {
		t.Fatal("expected IR")
	}
	if !strings.Contains(r.LLVMIR, "store i32 21") {
		t.Error("expected the generic payload argument to be stored")
	}
}

func TestEnumPayloadGenericRequiresTurbofish(t *testing.T) {
	r := CompileFail(t, `
enum Maybe[T] {
    Nothing,
    Just(T),
}

fn main() {
    let x = Maybe::Just(1)
    println(0)
}
`)
	if !HasErrorContaining(r.Bag, "cannot infer type arguments for generic enum") {
		t.Errorf("expected a missing-turbofish diagnostic, got: %v", r.Bag.All())
	}
}

func TestEnumPayloadArityAndTypeChecked(t *testing.T) {
	r := CompileFail(t, `
enum Message {
    Quit,
    Number(i32),
}

fn main() {
    let a = Message::Number(1, 2)
    println(0)
}
`)
	if !HasErrorContaining(r.Bag, "takes 1 field argument(s), got 2") {
		t.Errorf("expected an arity diagnostic, got: %v", r.Bag.All())
	}

	r = CompileFail(t, `
enum Message {
    Quit,
    Text(String),
}

fn main() {
    let a = Message::Text(1)
    println(0)
}
`)
	if !HasErrorContaining(r.Bag, "type mismatch in `Message::Text`") {
		t.Errorf("expected a payload type diagnostic, got: %v", r.Bag.All())
	}
}

// TestImplicitTailExpressionReturn guards the return of a function body's
// trailing expression: a body that ends in a match expression (or any other
// expression) must return that value, not a zero placeholder. Without this the
// payload values were computed and then thrown away.
func TestImplicitTailExpressionReturn(t *testing.T) {
	r := CompileOK(t, `
fn answer() -> i32 {
    6 * 7
}

fn main() {
    println(answer())
}
`, true)
	if !r.HasIR {
		t.Fatal("expected IR")
	}
	if !strings.Contains(r.LLVMIR, "ret i32 %") {
		t.Errorf("expected the trailing expression to be returned; IR:\n%s", r.LLVMIR)
	}
	if strings.Contains(r.LLVMIR, "ret i32 zeroinitializer") {
		t.Error("function body trailing expression was discarded in favour of zeroinitializer")
	}
}
