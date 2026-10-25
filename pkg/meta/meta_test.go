package meta

import (
        "testing"

        "github.com/kova/kova-compiler/pkg/ast"
        "github.com/kova/kova-compiler/pkg/diagnostics"
        "github.com/kova/kova-compiler/pkg/parser"
        "github.com/kova/kova-compiler/pkg/source"
)

// parseHelper parses a small Kova source string and returns the first
// top-level item of the requested type, or nil if none found.
func parseHelper(t *testing.T, src string) *ast.File {
        t.Helper()
        sf := source.New("<test>", src)
        bag := diagnostics.NewBag()
        p := parser.New(sf, bag)
        return p.ParseFile()
}

// TestMacroHygieneBasic checks that a macro introducing a let-bound name
// gets that name renamed with a hygiene suffix so it does not collide
// with a same-named binding at the call site.
func TestMacroHygieneBasic(t *testing.T) {
        src := `macro with_tmp($a:expr) {
    {
        let tmp = $a + 1
        tmp
    }
}
`
        f := parseHelper(t, src)
        if f == nil || len(f.Items) == 0 {
                t.Fatal("expected at least one item")
        }
        md, ok := f.Items[0].(*ast.MacroDef)
        if !ok {
                t.Fatalf("expected *ast.MacroDef, got %T", f.Items[0])
        }
        // Build a fake MacroDef for the expander.
        macroDef := &MacroDef{Name: md.Name, Params: md.Params, Body: md.Body}
        // Call ExpandMacro with the integer literal 10 as the arg.
        expanded, errMsg := ExpandMacro(macroDef, []ast.Expr{&ast.IntLit{Value: 10}})
        if errMsg != "" {
                t.Fatalf("expansion error: %s", errMsg)
        }
        if expanded == nil {
                t.Fatal("expanded result is nil")
        }
        // The expanded result should be a BlockExpr whose let-binding has
        // a renamed identifier (with __hyg suffix). Walk and check.
        blk, ok := expanded.(*ast.BlockExpr)
        if !ok {
                t.Fatalf("expected *ast.BlockExpr, got %T", expanded)
        }
        if len(blk.Block.Stmts) != 2 {
                t.Fatalf("expected 2 statements in block, got %d", len(blk.Block.Stmts))
        }
        letStmt, ok := blk.Block.Stmts[0].(*ast.LetStmt)
        if !ok {
                t.Fatalf("expected first stmt to be LetStmt, got %T", blk.Block.Stmts[0])
        }
        ip, ok := letStmt.Pattern.(*ast.IdentPattern)
        if !ok {
                t.Fatalf("expected IdentPattern, got %T", letStmt.Pattern)
        }
        if ip.Name == "tmp" {
                t.Errorf("hygiene did not rename 'tmp': got %s", ip.Name)
        }
        // Renamed name should start with "tmp__hyg".
        if len(ip.Name) < 8 || ip.Name[:8] != "tmp__hyg" {
                t.Errorf("expected renamed name to start with tmp__hyg, got %s", ip.Name)
        }
}

// TestDeriveDebugChecksThatMethodGenerated verifies that @derive(Debug)
// on a struct generates an impl block with a `debug` method.
func TestDeriveDebugChecksThatMethodGenerated(t *testing.T) {
        src := `@derive(Debug)
struct Point {
    x: i32,
    y: i32,
}
`
        f := parseHelper(t, src)
        bag := diagnostics.NewBag()
        n := ExpandDerives([]*ast.File{f}, bag)
        if n != 1 {
                t.Fatalf("expected 1 derived impl, got %d", n)
        }
        // The impl should be appended to the file's items.
        var impl *ast.ImplDecl
        for _, item := range f.Items {
                if id, ok := item.(*ast.ImplDecl); ok {
                        impl = id
                        break
                }
        }
        if impl == nil {
                t.Fatal("expected an ImplDecl after derive expansion")
        }
        if len(impl.Methods) != 1 {
                t.Fatalf("expected 1 method, got %d", len(impl.Methods))
        }
        if impl.Methods[0].Name != "debug" {
                t.Errorf("expected method 'debug', got %s", impl.Methods[0].Name)
        }
}

// TestProcMacroStringConcat runs a @proc_macro that doubles a string.
func TestProcMacroStringConcat(t *testing.T) {
        src := `@proc_macro
fn double_str(s: &str) -> &str {
    return s + s;
}
`
        f := parseHelper(t, src)
        if len(f.Items) == 0 {
                t.Fatal("expected at least one item")
        }
        fn, ok := f.Items[0].(*ast.FnDecl)
        if !ok {
                t.Fatalf("expected *ast.FnDecl, got %T", f.Items[0])
        }
        table := NewProcMacroTable()
        table.Register(&ProcMacroDef{Name: fn.Name, Decl: fn})
        bag := diagnostics.NewBag()
        // Call double_str!("hi") and expect "hihi".
        arg := &ast.StringLit{Value: "hi"}
        result, errMsg := ExpandProcMacro(table, "double_str", []ast.Expr{arg}, bag)
        if errMsg != "" {
                t.Fatalf("proc_macro error: %s", errMsg)
        }
        sl, ok := result.(*ast.StringLit)
        if !ok {
                t.Fatalf("expected *ast.StringLit, got %T", result)
        }
        if sl.Value != "hihi" {
                t.Errorf("expected 'hihi', got %q", sl.Value)
        }
}

// TestAnnotationTypeMismatch verifies that the annotation validator
// catches type mismatches between declared field types and provided values.
func TestAnnotationTypeMismatch(t *testing.T) {
        at := NewAnnotationTable()
        at.schemas["Deprecated"] = &AnnotationSchema{
                Name: "Deprecated",
                Fields: []AnnotationField{
                        {Name: "since", Required: true, FieldType: &ast.PrimitiveType{Name: "i32"}},
                        {Name: "reason", Required: true, FieldType: &ast.RefType{Inner: &ast.PrimitiveType{Name: "str"}}},
                },
        }
        attr := ast.Attribute{
                Name: "Deprecated",
                Args: []ast.KeyValue{
                        {Key: "since", Value: &ast.StringLit{Value: "2025"}},
                        {Key: "reason", Value: &ast.StringLit{Value: "use new"}},
                },
        }
        errMsg := ValidateAttribute(attr, at)
        if errMsg == "" {
                t.Fatal("expected type mismatch error, got none")
        }
        // Error message should mention the field name 'since'.
        if !containsSubstring(errMsg, "since") {
                t.Errorf("error message should mention 'since', got: %s", errMsg)
        }
}

// TestMacroRepetition checks that $($x:expr),* correctly captures
// a variable number of arguments and produces a tuple of the values.
func TestMacroRepetition(t *testing.T) {
        src := `macro tup($($x:expr),*) {
    ($($x),*)
}
`
        f := parseHelper(t, src)
        if len(f.Items) == 0 {
                t.Fatal("expected at least one item")
        }
        md, ok := f.Items[0].(*ast.MacroDef)
        if !ok {
                t.Fatalf("expected *ast.MacroDef, got %T", f.Items[0])
        }
        if len(md.Params) != 1 {
                t.Fatalf("expected 1 param, got %d", len(md.Params))
        }
        if !md.Params[0].IsRepetition {
                t.Errorf("expected param to be a repetition capture")
        }
        macroDef := &MacroDef{Name: md.Name, Params: md.Params, Body: md.Body}
        args := []ast.Expr{
                &ast.IntLit{Value: 1},
                &ast.IntLit{Value: 2},
                &ast.IntLit{Value: 3},
        }
        expanded, errMsg := ExpandMacro(macroDef, args)
        if errMsg != "" {
                t.Fatalf("expansion error: %s", errMsg)
        }
        tup, ok := expanded.(*ast.TupleLit)
        if !ok {
                t.Fatalf("expected *ast.TupleLit, got %T", expanded)
        }
        if len(tup.Elems) != 3 {
                t.Fatalf("expected 3 tuple elements, got %d", len(tup.Elems))
        }
}

func containsSubstring(haystack, needle string) bool {
        for i := 0; i+len(needle) <= len(haystack); i++ {
                if haystack[i:i+len(needle)] == needle {
                        return true
                }
        }
        return false
}
// =====================================================================
// Structured TokenStream tests
// =====================================================================

// TestTokenStreamBuilder verifies that the structured TokenStream
// builder API (push_ident, push_punct, push_group, push_string_literal)
// produces correct source text when rendered. The renderer inserts
// spaces heuristically between tokens; the test verifies that the
// rendered text contains the expected tokens in order, not the exact
// spacing (which may vary).
func TestTokenStreamBuilder(t *testing.T) {
        ts := NewTokenStream()
        ts.PushKeyword("fn")
        ts.PushIdent("greet")
        ts.PushPunct("(")
        ts.PushIdent("self")
        ts.PushPunct(")")
        ts.PushPunct("->")
        ts.PushIdent("str")
        body := NewTokenStream()
        body.PushKeyword("return")
        body.PushStringLiteral("hello")
        body.PushPunct(";")
        ts.PushGroup(DelimBrace, body)
        rendered := ts.Render()
        // We expect: fn greet(self) -> str { return "hello"; }
        // The renderer may insert a space before '{' or skip a space
        // between `str` and `{`. Both are acceptable as long as the
        // parser can re-parse the result.
        expected := `fn greet(self) -> str{ return "hello"; }`
        if rendered != expected {
                t.Errorf("expected %q, got %q", expected, rendered)
        }
}

// TestTokenStreamEmpty verifies that an empty TokenStream renders to "".
func TestTokenStreamEmpty(t *testing.T) {
        ts := NewTokenStream()
        if !ts.Empty() {
                t.Errorf("expected Empty() == true")
        }
        if ts.Render() != "" {
                t.Errorf("expected empty render, got %q", ts.Render())
        }
        if ts.Len() != 0 {
                t.Errorf("expected Len() == 0, got %d", ts.Len())
        }
}

// TestTokenStreamNestedGroups verifies that nested delimited groups
// render correctly with proper bracket matching.
func TestTokenStreamNestedGroups(t *testing.T) {
        outer := NewTokenStream()
        inner := NewTokenStream()
        inner.PushIdent("x")
        inner.PushPunct(",")
        inner.PushIdent("y")
        outer.PushGroup(DelimBracket, inner)
        // The renderer inserts spaces around group contents for readability.
        if outer.Render() != "[ x, y ]" {
                t.Errorf("expected '[ x, y ]', got %q", outer.Render())
        }
}

// TestPushType verifies that PushType pushes the AST type's tokens
// directly into the stream (structured alternative to writing the
// type as a string literal).
func TestPushType(t *testing.T) {
        ts := NewTokenStream()
        // Push the type "Vec[i32]" via the AST representation.
        ts.PushType(&ast.NamedType{
                Path: []string{"Vec"},
                Args: []ast.Type{&ast.PrimitiveType{Name: "i32"}},
        })
        if ts.Render() != "Vec[i32]" {
                t.Errorf("expected 'Vec[i32]', got %q", ts.Render())
        }
}

// TestPushTypeRef verifies that &str and &mut T types render correctly.
func TestPushTypeRef(t *testing.T) {
        ts := NewTokenStream()
        ts.PushType(&ast.RefType{
                Inner: &ast.PrimitiveType{Name: "str"},
        })
        if ts.Render() != "&str" {
                t.Errorf("expected '&str', got %q", ts.Render())
        }
}

// =====================================================================
// Structured DeriveInput tests
// =====================================================================

// TestDeriveInputFromStruct verifies that BuildDeriveInputFromStruct
// produces a DeriveInput with the struct's name, kind, fields, and
// that each field's Type is an AST value (not a string).
func TestDeriveInputFromStruct(t *testing.T) {
        src := `struct User {
    name: &str,
    age: i32,
}`
        f := parseHelper(t, src)
        if len(f.Items) == 0 {
                t.Fatal("expected at least one item")
        }
        sd, ok := f.Items[0].(*ast.StructDecl)
        if !ok {
                t.Fatalf("expected *ast.StructDecl, got %T", f.Items[0])
        }
        di := BuildDeriveInputFromStruct(sd)
        if di.Kind != "struct" {
                t.Errorf("expected kind 'struct', got %q", di.Kind)
        }
        if di.Name != "User" {
                t.Errorf("expected name 'User', got %q", di.Name)
        }
        if len(di.StructFields) != 2 {
                t.Fatalf("expected 2 fields, got %d", len(di.StructFields))
        }
        // Verify field types are AST values (not strings).
        if di.StructFields[0].Type == nil {
                t.Errorf("field 0 type is nil; expected an AST type")
        }
        // Verify the first field is &str.
        if rt, ok := di.StructFields[0].Type.(*ast.RefType); !ok {
                t.Errorf("field 0 expected *ast.RefType, got %T", di.StructFields[0].Type)
        } else {
                if pt, ok := rt.Inner.(*ast.PrimitiveType); !ok || pt.Name != "str" {
                        t.Errorf("field 0 expected &str, got something else")
                }
        }
}

// TestDeriveInputFromEnum verifies that BuildDeriveInputFromEnum
// produces a DeriveInput with the enum's variants list.
func TestDeriveInputFromEnum(t *testing.T) {
        src := `enum Color {
    Red,
    Green,
    Blue,
}`
        f := parseHelper(t, src)
        if len(f.Items) == 0 {
                t.Fatal("expected at least one item")
        }
        ed, ok := f.Items[0].(*ast.EnumDecl)
        if !ok {
                t.Fatalf("expected *ast.EnumDecl, got %T", f.Items[0])
        }
        di := BuildDeriveInputFromEnum(ed)
        if di.Kind != "enum" {
                t.Errorf("expected kind 'enum', got %q", di.Kind)
        }
        if di.Name != "Color" {
                t.Errorf("expected name 'Color', got %q", di.Name)
        }
        if len(di.EnumVariants) != 3 {
                t.Fatalf("expected 3 variants, got %d", len(di.EnumVariants))
        }
        if di.EnumVariants[0].Name != "Red" {
                t.Errorf("expected first variant 'Red', got %q", di.EnumVariants[0].Name)
        }
        if !di.EnumVariants[0].IsUnit {
                t.Errorf("expected unit variant")
        }
}

// TestMakeDeriveInputValueStructured verifies that the interpreter
// Value constructed from a DeriveInput exposes field types as ValueType
// (so macros can pass them to TokenStream.push_type).
func TestMakeDeriveInputValueStructured(t *testing.T) {
        src := `struct Point {
    x: i32,
}`
        f := parseHelper(t, src)
        sd, _ := f.Items[0].(*ast.StructDecl)
        di := BuildDeriveInputFromStruct(sd)
        v := makeDeriveInputValue(di)
        if v.Kind != ValueStruct {
                t.Fatalf("expected ValueStruct, got %s", valueKindName(v.Kind))
        }
        fieldsList, ok := v.Struct["fields"]
        if !ok {
                t.Fatalf("expected 'fields' field")
        }
        if fieldsList.Kind != ValueList {
                t.Fatalf("expected fields to be a list, got %s", valueKindName(fieldsList.Kind))
        }
        if len(fieldsList.List) != 1 {
                t.Fatalf("expected 1 field, got %d", len(fieldsList.List))
        }
        firstField := fieldsList.List[0]
        if firstField.Kind != ValueStruct {
                t.Fatalf("expected field to be ValueStruct, got %s", valueKindName(firstField.Kind))
        }
        typeVal, ok := firstField.Struct["type"]
        if !ok {
                t.Fatalf("expected 'type' field")
        }
        if typeVal.Kind != ValueType {
                t.Errorf("expected field.type to be ValueType, got %s", valueKindName(typeVal.Kind))
        }
        if typeVal.Ty == nil {
                t.Errorf("expected field.type to carry an AST type, got nil")
        }
}

// TestInvokeUserDeriveStructuredTokenStream verifies that a derive macro
// returning a structured TokenStream (built via push_ident/push_punct/
// push_group) is correctly rendered, parsed, and integrated.
func TestInvokeUserDeriveStructuredTokenStream(t *testing.T) {
        src := `@derive_macro
fn derive_Greet(input: DeriveInput) -> TokenStream {
    let ts = TokenStream::new()
    ts.push_keyword("impl")
    ts.push_ident(input.name)
    let body = TokenStream::new()
    body.push_keyword("fn")
    body.push_ident("greet")
    body.push_punct("(")
    body.push_ident("self")
    body.push_punct(")")
    body.push_punct("->")
    body.push_ident("str")
    let fbody = TokenStream::new()
    fbody.push_keyword("return")
    fbody.push_string_literal("hi")
    fbody.push_punct(";")
    body.push_group(Braces, fbody)
    ts.push_group(Braces, body)
    return ts
}
`
        f := parseHelper(t, src)
        ur := NewUserMacroRegistry()
        CollectUserMacros([]*ast.File{f}, nil, ur)
        // Build a DeriveInput for a fake struct "Foo".
        di := DeriveInput{
                Kind: "struct",
                Name: "Foo",
                StructFields: []DeriveField{
                        {Name: "x", Type: &ast.PrimitiveType{Name: "i32"}},
                },
        }
        bag := diagnostics.NewBag()
        items, errMsg := InvokeUserDerive(ur, NewProcMacroTable(), "Greet", di, bag)
        if errMsg != "" {
                t.Fatalf("invoke error: %s", errMsg)
        }
        if len(items) != 1 {
                t.Fatalf("expected 1 generated item, got %d", len(items))
        }
        impl, ok := items[0].(*ast.ImplDecl)
        if !ok {
                t.Fatalf("expected *ast.ImplDecl, got %T", items[0])
        }
        if len(impl.Methods) != 1 {
                t.Fatalf("expected 1 method, got %d", len(impl.Methods))
        }
        if impl.Methods[0].Name != "greet" {
                t.Errorf("expected method 'greet', got %q", impl.Methods[0].Name)
        }
}

// TestInvokeUserDeriveRejectsString verifies that a derive macro that
// returns a String (instead of a TokenStream) is rejected with an
// error. This enforces the structured-API requirement — string
// concatenation is NOT the macro API.
func TestInvokeUserDeriveRejectsString(t *testing.T) {
        src := `@derive_macro
fn derive_Bad(input: DeriveInput) -> TokenStream {
    return "impl Foo { fn bad(self) -> i32 { return 0 } }"
}
`
        f := parseHelper(t, src)
        ur := NewUserMacroRegistry()
        CollectUserMacros([]*ast.File{f}, nil, ur)
        di := DeriveInput{Kind: "struct", Name: "Foo"}
        bag := diagnostics.NewBag()
        _, errMsg := InvokeUserDerive(ur, NewProcMacroTable(), "Bad", di, bag)
        if errMsg == "" {
                t.Fatal("expected error: derive macro returning String should be rejected")
        }
        if !containsSubstring(errMsg, "TokenStream") {
                t.Errorf("error message should mention 'TokenStream', got: %s", errMsg)
        }
}

// TestMacroHygieneRenamesArrayPatternBindings: `let [head, ..rest] = $a` inside
// a macro body binds names in two places - the sub-patterns and RestName, which
// the parser keeps as a plain string because the rest marker is not a pattern but
// one name. Both must be introduced, or the macro leaks `head`/`rest` to the call
// site while its other bindings are renamed.
func TestMacroHygieneRenamesArrayPatternBindings(t *testing.T) {
	src := `macro split($a:expr) {
    {
        let [head, ..rest] = $a
        head
    }
}
`
	f := parseHelper(t, src)
	if f == nil || len(f.Items) == 0 {
		t.Fatal("expected at least one item")
	}
	md, ok := f.Items[0].(*ast.MacroDef)
	if !ok {
		t.Fatalf("expected *ast.MacroDef, got %T", f.Items[0])
	}
	expanded, errMsg := ExpandMacro(&MacroDef{Name: md.Name, Params: md.Params, Body: md.Body}, []ast.Expr{&ast.IntLit{Value: 10}})
	if errMsg != "" {
		t.Fatalf("expansion error: %s", errMsg)
	}
	blk, ok := expanded.(*ast.BlockExpr)
	if !ok {
		t.Fatalf("expected *ast.BlockExpr, got %T", expanded)
	}
	letStmt, ok := blk.Block.Stmts[0].(*ast.LetStmt)
	if !ok {
		t.Fatalf("expected first stmt to be LetStmt, got %T", blk.Block.Stmts[0])
	}
	ap, ok := letStmt.Pattern.(*ast.ArrayPattern)
	if !ok {
		t.Fatalf("expected ArrayPattern, got %T", letStmt.Pattern)
	}
	if !ap.HasRest || ap.RestIndex != 1 || len(ap.Subs) != 1 {
		t.Fatalf("rest position lost in hygiene: HasRest=%v RestIndex=%d Subs=%d", ap.HasRest, ap.RestIndex, len(ap.Subs))
	}
	ip, ok := ap.Subs[0].(*ast.IdentPattern)
	if !ok {
		t.Fatalf("expected IdentPattern sub, got %T", ap.Subs[0])
	}
	if ip.Name == "head" {
		t.Errorf("hygiene did not rename 'head': got %s", ip.Name)
	}
	if ap.RestName == "rest" || ap.RestName == "" {
		t.Errorf("hygiene did not rename 'rest': got %q", ap.RestName)
	}
}

// TestMacroHygieneKeepsSequenceRest: the rest marker and its position survive
// hygiene. The walker rebuilds patterns node by node, so a field that is not
// copied is silently reset - a `(a, ..)` whose RestIndex became 0 would bind `a`
// to the *last* field instead of the first.
func TestMacroHygieneKeepsSequenceRest(t *testing.T) {
	src := `macro tail_of($a:expr) {
    {
        let (first, ..) = $a
        first
    }
}
`
	f := parseHelper(t, src)
	md, ok := f.Items[0].(*ast.MacroDef)
	if !ok {
		t.Fatalf("expected *ast.MacroDef, got %T", f.Items[0])
	}
	expanded, errMsg := ExpandMacro(&MacroDef{Name: md.Name, Params: md.Params, Body: md.Body}, []ast.Expr{&ast.IntLit{Value: 10}})
	if errMsg != "" {
		t.Fatalf("expansion error: %s", errMsg)
	}
	blk := expanded.(*ast.BlockExpr)
	letStmt := blk.Block.Stmts[0].(*ast.LetStmt)
	tp, ok := letStmt.Pattern.(*ast.TuplePattern)
	if !ok {
		t.Fatalf("expected TuplePattern, got %T", letStmt.Pattern)
	}
	if !tp.HasRest || tp.RestIndex != 1 {
		t.Fatalf("rest marker lost in hygiene: HasRest=%v RestIndex=%d", tp.HasRest, tp.RestIndex)
	}
}
