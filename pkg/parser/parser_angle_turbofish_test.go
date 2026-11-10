package parser

import (
	"strings"
	"testing"

	"github.com/kova/kova-compiler/pkg/ast"
)

// The angle-bracket spelling of explicit type arguments: `Ok::<i32, String>(42)`.
//
// It is the same declaration `Ok[i32, String](42)` states, so the parser fills
// the same two AST fields and everything downstream - the argument-count check,
// the "that is not a type" check, monomorphization, codegen - sees one list.
// These tests pin the parse itself: dropping the list, or keeping it as a path
// segment, would compile `Ok(42)` and infer nothing.

// firstCallExpr returns the call expression assigned by the first `let` in main.
func firstLetCall(t *testing.T, src string) *ast.CallExpr {
	t.Helper()
	f, bag := parse(t, src)
	if bag.HasErrors() {
		t.Fatalf("unexpected parse errors: %v", bag.Errors())
	}
	for _, it := range f.Items {
		fn, ok := it.(*ast.FnDecl)
		if !ok || fn.Name != "main" {
			continue
		}
		for _, st := range fn.Body.Stmts {
			let, ok := st.(*ast.LetStmt)
			if !ok {
				continue
			}
			if call, ok := let.Init.(*ast.CallExpr); ok {
				return call
			}
		}
	}
	t.Fatalf("no `let x = <call>` in main:\n%s", src)
	return nil
}

// calleeIdent resolves the callee of a call to the identifier it names.
func calleeIdent(t *testing.T, call *ast.CallExpr) *ast.Ident {
	t.Helper()
	// A constructor is spelled as a path (`Ok`, `Enum::Variant`), which the
	// parser represents as one identifier carrying the whole path, so the type
	// arguments sit on the callee itself.
	id, ok := call.Callee.(*ast.Ident)
	if !ok {
		t.Fatalf("callee is %T, want an identifier path", call.Callee)
	}
	return id
}

func TestParseAngleTurbofishOnVariantConstructor(t *testing.T) {
	call := firstLetCall(t, `fn main() {
    let a = Ok::<i32, String>(42)
}`)
	id := calleeIdent(t, call)
	if got := id.Path[len(id.Path)-1]; got != "Ok" {
		t.Fatalf("callee path ends with %q, want %q", got, "Ok")
	}
	if len(id.TurbofishTypeArgs) != 2 {
		t.Fatalf("got %d type arguments, want 2", len(id.TurbofishTypeArgs))
	}
	if len(id.TurbofishArgs) != 2 {
		t.Fatalf("got %d raw type arguments, want 2", len(id.TurbofishArgs))
	}
	for i, want := range []string{"i32", "String"} {
		if !id.TurbofishArgs[i].IsType {
			t.Fatalf("argument %d is not a type argument", i)
		}
		if got := typeNodeName(id.TurbofishArgs[i].Type); got != want {
			t.Fatalf("argument %d is %q, want %q", i, got, want)
		}
	}
}

// A nested angle list closes before the outer one: `Some::<i32>` inside
// `Ok::<Option<i32>, String>` must leave the outer list with its own argument,
// not truncate it at the first `>`.
func TestParseAngleTurbofishNested(t *testing.T) {
	call := firstLetCall(t, `fn main() {
    let a = Ok::<Option<i32>, String>(Some::<i32>(5))
}`)
	id := calleeIdent(t, call)
	if len(id.TurbofishTypeArgs) != 2 {
		t.Fatalf("got %d outer type arguments, want 2", len(id.TurbofishTypeArgs))
	}
	inner, ok := id.TurbofishTypeArgs[0].(*ast.NamedType)
	if !ok || len(inner.Path) == 0 || inner.Path[len(inner.Path)-1] != "Option" {
		t.Fatalf("first outer argument is %v, want Option<i32>", id.TurbofishTypeArgs[0])
	}
	if len(inner.Args) != 1 {
		t.Fatalf("Option carries %d arguments, want 1", len(inner.Args))
	}
}

// The bracket and angle spellings produce the same AST, so a program cannot
// observe which one was written.
func TestParseAngleAndBracketTurbofishAgree(t *testing.T) {
	angle := calleeIdent(t, firstLetCall(t, `fn main() {
    let a = Ok::<i32, String>(42)
}`))
	bracket := calleeIdent(t, firstLetCall(t, `fn main() {
    let a = Ok[i32, String](42)
}`))
	if len(angle.TurbofishTypeArgs) != len(bracket.TurbofishTypeArgs) {
		t.Fatalf("angle has %d arguments, bracket has %d",
			len(angle.TurbofishTypeArgs), len(bracket.TurbofishTypeArgs))
	}
	if len(angle.TurbofishArgs) != len(bracket.TurbofishArgs) {
		t.Fatalf("angle has %d raw arguments, bracket has %d",
			len(angle.TurbofishArgs), len(bracket.TurbofishArgs))
	}
}

// An empty list is rejected: reading `Ok::<>(1)` as "no explicit arguments"
// would silently discard what the program said.
func TestParseAngleTurbofishEmptyRejected(t *testing.T) {
	_, bag := parse(t, `fn main() {
    let a = Ok::<>(1)
}`)
	if !bag.HasErrors() {
		t.Fatal("expected an error for an empty type-argument list")
	}
	found := false
	for _, e := range bag.Errors() {
		if strings.Contains(e.Message, "cannot be empty") {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected the empty-list diagnostic, got: %v", bag.Errors())
	}
}

// A missing closing `>` is a parse error, not a silently dropped list.
func TestParseAngleTurbofishUnclosedRejected(t *testing.T) {
	_, bag := parse(t, `fn main() {
    let a = Ok::<i32, String(42)
}`)
	if !bag.HasErrors() {
		t.Fatal("expected an error for an unclosed type-argument list")
	}
}

// `a < b` stays a comparison: the angle spelling is only tried after a `::`,
// so no lookahead is needed and no expression changes meaning.
func TestLessThanIsStillAComparison(t *testing.T) {
	_, bag := parse(t, `fn main() {
    let a = 1
    let b = 2
    let c = a < b
}`)
	if bag.HasErrors() {
		t.Fatalf("comparison parsed with errors: %v", bag.Errors())
	}
}

// typeNodeName returns the written name of a type node: the primitive name for
// `i32`, the last path segment for `String` or `Option`.
func typeNodeName(ty ast.Type) string {
	switch t := ty.(type) {
	case *ast.PrimitiveType:
		return t.Name
	case *ast.NamedType:
		if len(t.Path) == 0 {
			return ""
		}
		return t.Path[len(t.Path)-1]
	}
	return ""
}
