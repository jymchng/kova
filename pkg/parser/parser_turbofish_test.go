package parser

import (
	"testing"

	"github.com/kova/kova-compiler/pkg/ast"
)

// matchArmPatternOf parses a function `f` whose body is `return match s { ... }`
// and returns the pattern of its first arm. Used by the pattern-turbofish tests.
func matchArmPatternOf(t *testing.T, src string) ast.Pattern {
	t.Helper()
	f, bag := parse(t, src)
	requireNoErrors(t, bag)
	fn, ok := firstItem(t, f).(*ast.FnDecl)
	if !ok {
		t.Fatalf("first item is %T, want *ast.FnDecl", firstItem(t, f))
	}
	if fn.Body == nil || len(fn.Body.Stmts) == 0 {
		t.Fatal("function body is empty")
	}
	rs, ok := fn.Body.Stmts[0].(*ast.ReturnStmt)
	if !ok {
		t.Fatalf("first stmt is %T, want *ast.ReturnStmt", fn.Body.Stmts[0])
	}
	m, ok := rs.Value.(*ast.MatchExpr)
	if !ok {
		t.Fatalf("returned value is %T, want *ast.MatchExpr", rs.Value)
	}
	if len(m.Arms) == 0 {
		t.Fatal("match has no arms")
	}
	return m.Arms[0].Pattern
}

// primitiveTypeName returns the type name of a single parsed type argument, or
// "" when it is not a *ast.PrimitiveType.
func primitiveTypeName(ty ast.Type) string {
	if pt, ok := ty.(*ast.PrimitiveType); ok {
		return pt.Name
	}
	return ""
}

// TestParsePatternTurbofishOnVariant covers the goal's reproduction:
// `Shape::Circle[i32](r)` used to fail with `expected '=>', found [` because a
// pattern path accepted no `[...]`.
func TestParsePatternTurbofishOnVariant(t *testing.T) {
	pat := matchArmPatternOf(t, `fn f(s: S) -> i32 {
    return match s {
        Shape::Circle[i32](r) => r,
        Shape::Point[i32] => 0,
    }
}`)
	ep, ok := pat.(*ast.EnumPattern)
	if !ok {
		t.Fatalf("pattern is %T, want *ast.EnumPattern", pat)
	}
	if len(ep.Path) != 2 || ep.Path[0] != "Shape" || ep.Path[1] != "Circle" {
		t.Fatalf("path = %v, want [Shape Circle]", ep.Path)
	}
	if !ep.HasParen {
		t.Error("expected HasParen=true for the payload variant")
	}
	if len(ep.Subs) != 1 {
		t.Fatalf("bound sub-patterns = %d, want 1", len(ep.Subs))
	}
	if len(ep.TurbofishTypeArgs) != 1 || primitiveTypeName(ep.TurbofishTypeArgs[0]) != "i32" {
		t.Fatalf("turbofish args = %v, want [i32]", ep.TurbofishTypeArgs)
	}
	if len(ep.TurbofishArgs) != 1 || !ep.TurbofishArgs[0].IsType {
		t.Fatalf("raw turbofish args = %+v, want one type arg", ep.TurbofishArgs)
	}
}

// TestParsePatternTurbofishUnitVariant covers `Shape::Point[i32]`, the
// parentheses-less unit-variant spelling.
func TestParsePatternTurbofishUnitVariant(t *testing.T) {
	f, bag := parse(t, `fn f(s: S) -> i32 {
    return match s {
        Shape::Point[i32] => 0,
    }
}`)
	requireNoErrors(t, bag)
	fn := firstItem(t, f).(*ast.FnDecl)
	m := fn.Body.Stmts[0].(*ast.ReturnStmt).Value.(*ast.MatchExpr)
	ep, ok := m.Arms[0].Pattern.(*ast.EnumPattern)
	if !ok {
		t.Fatalf("pattern is %T, want *ast.EnumPattern", m.Arms[0].Pattern)
	}
	if !ep.IsUnit {
		t.Error("expected IsUnit=true for a unit-variant pattern")
	}
	if len(ep.TurbofishTypeArgs) != 1 || primitiveTypeName(ep.TurbofishTypeArgs[0]) != "i32" {
		t.Fatalf("turbofish args = %v, want [i32]", ep.TurbofishTypeArgs)
	}
}

// TestParsePatternTurbofishOnEnumSegment covers the other documented spelling,
// `Maybe[i32]::Just(x)`, where the type argument follows the enum name rather
// than the variant.
func TestParsePatternTurbofishOnEnumSegment(t *testing.T) {
	pat := matchArmPatternOf(t, `fn f(s: S) -> i32 {
    return match s {
        Maybe[i32]::Just(x) => x,
    }
}`)
	ep, ok := pat.(*ast.EnumPattern)
	if !ok {
		t.Fatalf("pattern is %T, want *ast.EnumPattern", pat)
	}
	if len(ep.Path) != 2 || ep.Path[0] != "Maybe" || ep.Path[1] != "Just" {
		t.Fatalf("path = %v, want [Maybe Just]", ep.Path)
	}
	if len(ep.TurbofishTypeArgs) != 1 || primitiveTypeName(ep.TurbofishTypeArgs[0]) != "i32" {
		t.Fatalf("turbofish args = %v, want [i32]", ep.TurbofishTypeArgs)
	}
}

// TestParsePatternTurbofishOnBindingIsRejected makes sure a turbofish with no
// enum variant to attach to is reported rather than silently dropped.
func TestParsePatternTurbofishOnBindingIsRejected(t *testing.T) {
	_, bag := parse(t, `fn f(s: i32) -> i32 {
    return match s {
        x[i32] => x,
    }
}`)
	if !bag.HasErrors() {
		t.Fatal("expected a diagnostic for a turbofish on a binding pattern")
	}
}

// TestParseStructLitTurbofishAsArg covers `take(Box2[i32] { v: 1 })`: a generic
// struct literal with an explicit turbofish in call-argument position.
func TestParseStructLitTurbofishAsArg(t *testing.T) {
	f, bag := parse(t, `fn main() {
    let b = take(Box2[i32] { v: 1 })
}`)
	requireNoErrors(t, bag)
	fn := firstItem(t, f).(*ast.FnDecl)
	letStmt := fn.Body.Stmts[0].(*ast.LetStmt)
	call, ok := letStmt.Init.(*ast.CallExpr)
	if !ok {
		t.Fatalf("init is %T, want *ast.CallExpr", letStmt.Init)
	}
	if len(call.Args) != 1 {
		t.Fatalf("call args = %d, want 1", len(call.Args))
	}
	sl, ok := call.Args[0].(*ast.StructLit)
	if !ok {
		t.Fatalf("argument is %T, want *ast.StructLit (the turbofish must not degrade to an index)", call.Args[0])
	}
	if len(sl.Path) != 1 || sl.Path[0] != "Box2" {
		t.Fatalf("path = %v, want [Box2]", sl.Path)
	}
	if len(sl.Fields) != 1 {
		t.Fatalf("fields = %d, want 1", len(sl.Fields))
	}
	if len(sl.TurbofishTypeArgs) != 1 || primitiveTypeName(sl.TurbofishTypeArgs[0]) != "i32" {
		t.Fatalf("turbofish args = %v, want [i32]", sl.TurbofishTypeArgs)
	}
}

// TestParseIndexThenBlockIsNotStructLit guards the disambiguation: an index
// expression followed by a block must stay an IndexExpr, never become a struct
// literal, even when the receiver name is upper-case.
func TestParseIndexThenBlockIsNotStructLit(t *testing.T) {
	f, bag := parse(t, `fn main() {
    if V[0] == 1 { println(1) }
}`)
	requireNoErrors(t, bag)
	fn := firstItem(t, f).(*ast.FnDecl)
	ifStmt, ok := fn.Body.Stmts[0].(*ast.IfStmt)
	if !ok {
		t.Fatalf("stmt is %T, want *ast.IfStmt", fn.Body.Stmts[0])
	}
	be, ok := ifStmt.Cond.(*ast.BinaryExpr)
	if !ok {
		t.Fatalf("condition is %T, want *ast.BinaryExpr", ifStmt.Cond)
	}
	if _, ok := be.L.(*ast.IndexExpr); !ok {
		t.Fatalf("condition lhs is %T, want *ast.IndexExpr", be.L)
	}
}
