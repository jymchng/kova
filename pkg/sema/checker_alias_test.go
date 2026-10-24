package sema

import (
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kova/kova-compiler/pkg/ast"
	"github.com/kova/kova-compiler/pkg/diagnostics"
	"github.com/kova/kova-compiler/pkg/parser"
	"github.com/kova/kova-compiler/pkg/source"
)

// analyzeAliasSrc runs the pipeline over src and returns the Program so a test
// can assert on the *resolved* types, not just on the diagnostics. A program
// with errors still yields a Program (the checker recovers), which is why the
// bag is returned alongside it.
func analyzeAliasSrc(t *testing.T, src string) (*Program, *diagnostics.Bag) {
	t.Helper()
	bag := diagnostics.NewBag()
	sf := source.New("<alias-test>", src)
	p := parser.New(sf, bag)
	f := p.ParseFile()
	prog := AnalyzeModules([]*ast.File{f}, []string{""}, bag)
	return prog, bag
}

// aliasFunc looks up a top-level function by name in the root module.
func aliasFunc(t *testing.T, prog *Program, name string) *Function {
	t.Helper()
	for _, m := range prog.Modules {
		for _, fn := range m.Functions {
			if fn.Name == name {
				return fn
			}
		}
	}
	t.Fatalf("function %s not found", name)
	return nil
}

// typeDesc renders a *Type for failure messages.
func typeDesc(ty *Type) string {
	if ty == nil {
		return "<nil>"
	}
	if ty.Named != nil {
		return ty.Named.Name
	}
	if ty.Name != "" {
		return ty.Name
	}
	return "kind=" + strconv.Itoa(int(ty.Kind))
}

// TestTypeAliasExpandsToEnumScrutinee is the core of the fix: a `match` whose
// scrutinee is declared with `type ShapeAlias = Shape` must resolve to the enum
// itself, so the variant patterns type-check and bind their payload.
//
// Before the fix the alias name resolved to an opaque NamedType of kind
// NamedAlias, so every arm was rejected with "pattern `Shape::Circle` is an
// enum variant, but the scrutinee has type .::ShapeAlias" plus one "undefined
// name r" per bound payload, and `let a: ShapeAlias = Shape::Circle(2)` failed
// with "cannot assign .::Shape to .::ShapeAlias".
func TestTypeAliasExpandsToEnumScrutinee(t *testing.T) {
	prog, bag := analyzeAliasSrc(t, `
enum Shape {
    Circle(i32),
    Rect(i32, i32),
    Point,
}
type ShapeAlias = Shape

fn area(s: ShapeAlias) -> i32 {
    return match s {
        Shape::Circle(r) => r * r * 3,
        Shape::Rect(w, h) => w * h,
        Shape::Point => 0,
    }
}

fn main() {
    let a: ShapeAlias = Shape::Circle(2)
    let b: ShapeAlias = ShapeAlias::Rect(3, 4)
    println(area(a))
    println(area(b))
}
`)
	if bag.HasErrors() {
		t.Fatalf("a match over an aliased enum must be accepted, got %v", allMessages(bag))
	}
	fn := aliasFunc(t, prog, "area")
	if len(fn.Params) != 1 {
		t.Fatalf("expected 1 parameter, got %d", len(fn.Params))
	}
	got := fn.Params[0].Type
	if got == nil || got.Kind != TypeEnum || got.Named == nil || got.Named.Name != "Shape" {
		t.Fatalf("the alias parameter resolved to %s, want the enum Shape", typeDesc(got))
	}
	// The patterns are real variant patterns, so the bound payload variables
	// exist in the arm bodies. `return match ..` lowers to a ReturnStmt whose
	// value is the match.
	var matchExpr Expr
	if fn.Body != nil {
		if fn.Body.Expr != nil {
			matchExpr = fn.Body.Expr
		} else {
			for _, st := range fn.Body.Stmts {
				if rs, ok := st.(*ReturnStmt); ok {
					matchExpr = rs.Value
				}
			}
		}
	}
	m, ok := matchExpr.(*MatchExpr)
	if !ok {
		t.Fatalf("expected the returned expression to be a MatchExpr, got %T", matchExpr)
	}
	if len(m.Arms) != 3 {
		t.Fatalf("expected 3 arms, got %d", len(m.Arms))
	}
	for i, arm := range m.Arms {
		if _, ok := arm.Pattern.(*EnumPat); !ok {
			t.Errorf("arm %d pattern is %T, want *EnumPat (the alias must not defeat variant pattern checking)", i, arm.Pattern)
		}
	}
}

// TestTypeAliasChainAndGenericAlias covers `type A = B` / `type B = Shape` and
// a generic alias `type Pair[T] = (T, T)` used as `Pair[i32]`.
func TestTypeAliasChainAndGenericAlias(t *testing.T) {
	prog, bag := analyzeAliasSrc(t, `
enum Shape { Circle(i32), Point }
type A = B
type B = Shape
type Pair[T] = (T, T)

fn pick(s: A) -> i32 {
    return match s {
        Shape::Circle(r) => r,
        Shape::Point => 0,
    }
}

fn sum(p: Pair[i32]) -> i32 {
    return p.0 + p.1
}

fn main() {
    println(pick(Shape::Circle(7)))
    println(sum((1, 2)))
}
`)
	if bag.HasErrors() {
		t.Fatalf("alias chain / generic alias must be accepted, got %v", allMessages(bag))
	}
	pick := aliasFunc(t, prog, "pick")
	if ty := pick.Params[0].Type; ty == nil || ty.Kind != TypeEnum || ty.Named.Name != "Shape" {
		t.Fatalf("the alias chain resolved to %s, want the enum Shape", typeDesc(ty))
	}
	sum := aliasFunc(t, prog, "sum")
	pty := sum.Params[0].Type
	if pty == nil || pty.Kind != TypeTuple || len(pty.Fields) != 2 {
		t.Fatalf("Pair[i32] resolved to %s, want a 2-field tuple", typeDesc(pty))
	}
	for i, f := range pty.Fields {
		if f.Type == nil || f.Type.Kind != TypeI32 {
			t.Errorf("Pair[i32] field %d resolved to %s, want i32", i, typeDesc(f.Type))
		}
	}
}

// TestTypeAliasToPrimitiveAndStruct checks the non-enum shapes too: an alias to
// a primitive is the primitive (so arithmetic works), and an alias to a struct
// has that struct's fields (so field access works).
func TestTypeAliasToPrimitiveAndStruct(t *testing.T) {
	prog, bag := analyzeAliasSrc(t, `
type MyInt = i32
struct P { n: i32 }
type PA = P

fn inc(x: MyInt) -> MyInt {
    return x + 1
}

fn field_of(p: PA) -> i32 {
    return p.n + 1
}

fn main() {
    println(inc(5))
    println(field_of(P { n: 4 }))
}
`)
	if bag.HasErrors() {
		t.Fatalf("aliases to a primitive and to a struct must work, got %v", allMessages(bag))
	}
	if ty := aliasFunc(t, prog, "inc").Params[0].Type; ty == nil || ty.Kind != TypeI32 {
		t.Fatalf("MyInt resolved to %s, want i32", typeDesc(ty))
	}
	pty := aliasFunc(t, prog, "field_of").Params[0].Type
	if pty == nil || pty.Kind != TypeStruct || pty.Named == nil || pty.Named.Name != "P" {
		t.Fatalf("PA resolved to %s, want the struct P", typeDesc(pty))
	}
	found := false
	for _, f := range pty.Fields {
		if f.Name == "n" && f.Type != nil && f.Type.Kind == TypeI32 {
			found = true
		}
	}
	if !found {
		t.Fatalf("PA has no i32 field `n`: %+v", pty.Fields)
	}
}

// TestTypeAliasCyclicIsBounded makes sure expanding a use of a cyclic alias
// (`type A = B` / `type B = A`) terminates with a real diagnostic instead of
// recursing forever.
func TestTypeAliasCyclicIsBounded(t *testing.T) {
	done := make(chan *diagnostics.Bag, 1)
	go func() {
		bag := diagnostics.NewBag()
		sf := source.New("<alias-test>", `type A = B
type B = A

enum E {
    X(A),
    Y,
}

fn main() {
    println(1)
}
`)
		p := parser.New(sf, bag)
		f := p.ParseFile()
		AnalyzeModules([]*ast.File{f}, []string{""}, bag)
		done <- bag
	}()
	select {
	case bag := <-done:
		msgs := allMessages(bag)
		if !strings.Contains(msgs, "type alias `A` is cyclic") && !strings.Contains(msgs, "type alias `B` is cyclic") {
			t.Fatalf("expected a cyclic-alias diagnostic, got %s", msgs)
		}
		if strings.Contains(msgs, "infinite size") {
			t.Fatalf("a cyclic alias must not be reported as an infinite-size type: %s", msgs)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("expanding a cyclic alias did not terminate")
	}
}

// TestTypeAliasNonEnumScrutineeStillRejected is the negative side of the fix:
// resolving the alias must not silence the diagnostic for a pattern that really
// is an enum variant matched against a non-enum scrutinee. The message names the
// underlying type (i32), exactly as if the alias had not been written.
func TestTypeAliasNonEnumScrutineeStillRejected(t *testing.T) {
	_, bag := analyzeAliasSrc(t, `
type NotAnEnum = i32
enum Shape { Circle(i32), Point }

fn main() {
    let x: NotAnEnum = 5
    match x {
        Shape::Circle(r) => println(r),
        Shape::Point => println(0),
    }
    println(x)
}
`)
	if !bag.HasErrors() {
		t.Fatal("an enum pattern against an aliased i32 scrutinee must be rejected")
	}
	if msg := firstError(bag); !strings.Contains(msg, "is an enum variant, but the scrutinee has type i32") {
		t.Fatalf("unexpected diagnostic: %s", msg)
	}
}

// TestTypeAliasExhaustivenessAndUnknownVariant checks that exhaustiveness and
// variant lookup see the aliased enum: a missing variant is reported against
// `Shape`, and an unknown variant spelled through the alias is diagnosed.
func TestTypeAliasExhaustivenessAndUnknownVariant(t *testing.T) {
	_, bag := analyzeAliasSrc(t, `
enum Shape { Circle(i32), Rect(i32, i32), Point }
type SA = Shape

fn f(s: SA) -> i32 {
    return match s {
        Shape::Circle(r) => r,
        Shape::Point => 0,
    }
}

fn main() {
    println(f(Shape::Point))
}
`)
	if !bag.HasErrors() {
		t.Fatal("a match through an alias with a missing variant must be rejected")
	}
	found := false
	for _, d := range bag.Errors() {
		if strings.Contains(d.Message, "non-exhaustive match on Shape") && strings.Contains(d.Message, "missing variant `Rect`") {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected a missing-variant diagnostic naming Shape::Rect, got %v", allMessages(bag))
	}

	_, bag2 := analyzeAliasSrc(t, `
enum Shape { Circle(i32), Point }
type SA = Shape

fn main() {
    let s: SA = Shape::Point
    match s {
        SA::Nope => println(1),
        _ => println(2),
    }
}
`)
	if !bag2.HasErrors() {
		t.Fatal("an unknown variant reached through an alias must be diagnosed")
	}
	found = false
	for _, d := range bag2.Errors() {
		if strings.Contains(d.Message, "Nope") {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected a diagnostic naming the unknown variant, got %v", allMessages(bag2))
	}
}
