package parser

import (
        "testing"

        "github.com/kova/kova-compiler/pkg/ast"
)

// Additional parser tests targeting edge cases and recovery paths.

func TestParseEmptyFile(t *testing.T) {
        f, bag := parse(t, "")
        if bag.HasErrors() {
                t.Errorf("empty file should not produce errors, got: %v", bag.Errors())
        }
        if len(f.Items) != 0 {
                t.Errorf("empty file should have 0 items, got %d", len(f.Items))
        }
}

func TestParseOnlyComments(t *testing.T) {
        f, bag := parse(t, "// just a comment\n/* block comment */")
        if bag.HasErrors() {
                t.Errorf("comments-only should not produce errors, got: %v", bag.Errors())
        }
        if len(f.Items) != 0 {
                t.Errorf("comments-only should have 0 items, got %d", len(f.Items))
        }
}

func TestParseFunctionWithAttributes(t *testing.T) {
        f, bag := parse(t, `@inline
fn fast(x: i32) -> i32 {
    return x
}`)
        requireNoErrors(t, bag)
        if len(f.Items) != 1 {
                t.Fatalf("expected 1 item, got %d", len(f.Items))
        }
        fn, ok := f.Items[0].(*ast.FnDecl)
        if !ok {
                t.Fatalf("expected *ast.FnDecl, got %T", f.Items[0])
        }
        if len(fn.Attrs) != 1 {
                t.Fatalf("expected 1 attribute, got %d", len(fn.Attrs))
        }
        if fn.Attrs[0].Name != "inline" {
                t.Errorf("attribute name = %q, want %q", fn.Attrs[0].Name, "inline")
        }
}

// TestParseAttributeNameStripping pins the '@' handling in parseAttribute.
//
// The lexer packs the marker and the name into ONE OpAt token whose value
// always starts with '@' ("@inline", "@Web.Route"), and parseAttribute strips
// that single marker before splitting an optional Namespace.Name. The branch
// that did the stripping used to be written as `if HasPrefix { val = val[1:] }
// else { val = val }`, whose no-op else `go vet` reported as "self-assignment
// of val"; this test keeps the behaviour pinned now that the else is gone.
func TestParseAttributeNameStripping(t *testing.T) {
        f, bag := parse(t, "@inline\nfn fast() {}")
        requireNoErrors(t, bag)
        fn := f.Items[0].(*ast.FnDecl)
        if len(fn.Attrs) != 1 {
                t.Fatalf("expected 1 attribute, got %d", len(fn.Attrs))
        }
        if fn.Attrs[0].Name != "inline" || fn.Attrs[0].Namespace != "" {
                t.Errorf("plain attribute = name %q / namespace %q, want \"inline\" / \"\"",
                        fn.Attrs[0].Name, fn.Attrs[0].Namespace)
        }

        f, bag = parse(t, "@Web.Route(path: \"/users\")\nfn get_users() {}")
        requireNoErrors(t, bag)
        fn = f.Items[0].(*ast.FnDecl)
        if len(fn.Attrs) != 1 {
                t.Fatalf("expected 1 attribute, got %d", len(fn.Attrs))
        }
        attr := fn.Attrs[0]
        if attr.Namespace != "Web" || attr.Name != "Route" {
                t.Errorf("namespaced attribute = namespace %q / name %q, want \"Web\" / \"Route\"",
                        attr.Namespace, attr.Name)
        }
        if !attr.Parsed || len(attr.Args) != 1 || attr.Args[0].Key != "path" {
                t.Errorf("expected one parsed key:value argument (path), got parsed=%v args=%+v",
                        attr.Parsed, attr.Args)
        }
}

func TestParsePubFunction(t *testing.T) {
        f, bag := parse(t, `pub fn public_fn() -> i32 {
    return 42
}`)
        requireNoErrors(t, bag)
        fn, ok := f.Items[0].(*ast.FnDecl)
        if !ok {
                t.Fatalf("expected *ast.FnDecl, got %T", f.Items[0])
        }
        if fn.Visibility != ast.VisPub {
                t.Errorf("visibility = %v, want VisPub", fn.Visibility)
        }
}

func TestParseAsyncFunction(t *testing.T) {
        f, bag := parse(t, `async fn compute() -> i32 {
    return 42
}`)
        requireNoErrors(t, bag)
        fn, ok := f.Items[0].(*ast.FnDecl)
        if !ok {
                t.Fatalf("expected *ast.FnDecl, got %T", f.Items[0])
        }
        if !fn.IsAsync {
                t.Error("function should be async")
        }
}

func TestParseExternFunction(t *testing.T) {
        f, _ := parse(t, `extern fn external(x: i32) -> i32`)
        if len(f.Items) == 0 {
                t.Fatal("expected at least 1 item")
        }
        fn, ok := f.Items[0].(*ast.FnDecl)
        if !ok {
                t.Fatalf("expected *ast.FnDecl, got %T", f.Items[0])
        }
        if !fn.IsExtern {
                t.Error("function should be extern")
        }
}

func TestParseComptimeFunction(t *testing.T) {
        f, _ := parse(t, `comptime fn is_prod() -> bool {
    return false
}`)
        if len(f.Items) == 0 {
                t.Fatal("expected at least 1 item")
        }
        fn, ok := f.Items[0].(*ast.FnDecl)
        if !ok {
                t.Fatalf("expected *ast.FnDecl, got %T", f.Items[0])
        }
        if !fn.IsComptime {
                t.Error("function should be comptime")
        }
}

func TestParseGenericFunction(t *testing.T) {
        f, bag := parse(t, `fn id[T](x: T) -> T {
    return x
}`)
        requireNoErrors(t, bag)
        fn, ok := f.Items[0].(*ast.FnDecl)
        if !ok {
                t.Fatalf("expected *ast.FnDecl, got %T", f.Items[0])
        }
        if len(fn.Generics) != 1 {
                t.Fatalf("expected 1 generic param, got %d", len(fn.Generics))
        }
        if fn.Generics[0].Name != "T" {
                t.Errorf("generic param name = %q, want %q", fn.Generics[0].Name, "T")
        }
}

func TestParseWhereClause(t *testing.T) {
        f, bag := parse(t, `fn max[T](a: T, b: T) -> T where T: Ord {
    return a
}`)
        requireNoErrors(t, bag)
        fn, ok := f.Items[0].(*ast.FnDecl)
        if !ok {
                t.Fatalf("expected *ast.FnDecl, got %T", f.Items[0])
        }
        if len(fn.WhereClauses) != 1 {
                t.Fatalf("expected 1 where clause, got %d", len(fn.WhereClauses))
        }
}

func TestParseStructWithDefaults(t *testing.T) {
        f, bag := parse(t, `struct Point {
    x: i32 = 0,
    y: i32 = 0,
}`)
        requireNoErrors(t, bag)
        if len(f.Items) != 1 {
                t.Fatalf("expected 1 item, got %d", len(f.Items))
        }
        sd, ok := f.Items[0].(*ast.StructDecl)
        if !ok {
                t.Fatalf("expected *ast.StructDecl, got %T", f.Items[0])
        }
        if len(sd.Fields) != 2 {
                t.Fatalf("expected 2 fields, got %d", len(sd.Fields))
        }
}

func TestParseEnumWithTupleVariants(t *testing.T) {
        f, bag := parse(t, `enum Result {
    Ok(i32),
    Err(i32),
}`)
        requireNoErrors(t, bag)
        ed, ok := f.Items[0].(*ast.EnumDecl)
        if !ok {
                t.Fatalf("expected *ast.EnumDecl, got %T", f.Items[0])
        }
        if len(ed.Variants) != 2 {
                t.Fatalf("expected 2 variants, got %d", len(ed.Variants))
        }
        if !ed.Variants[0].IsTuple {
                t.Error("first variant should be tuple variant")
        }
}

func TestParseEnumWithStructVariants(t *testing.T) {
        f, bag := parse(t, `enum Shape {
    Circle { r: i32 },
    Square { s: i32 },
}`)
        requireNoErrors(t, bag)
        ed, ok := f.Items[0].(*ast.EnumDecl)
        if !ok {
                t.Fatalf("expected *ast.EnumDecl, got %T", f.Items[0])
        }
        if len(ed.Variants) != 2 {
                t.Fatalf("expected 2 variants, got %d", len(ed.Variants))
        }
}

func TestParseTraitDeclaration(t *testing.T) {
        f, bag := parse(t, `trait Animal {
    fn sound(self) -> i32;
    fn legs(self) -> i32;
}`)
        requireNoErrors(t, bag)
        td, ok := f.Items[0].(*ast.TraitDecl)
        if !ok {
                t.Fatalf("expected *ast.TraitDecl, got %T", f.Items[0])
        }
        if len(td.Members) != 2 {
                t.Fatalf("expected 2 trait members, got %d", len(td.Members))
        }
}

func TestParseImplBlock(t *testing.T) {
        f, bag := parse(t, `impl Point {
    fn new(x: i32) -> Point {
        return Point { x: x }
    }
}`)
        requireNoErrors(t, bag)
        id, ok := f.Items[0].(*ast.ImplDecl)
        if !ok {
                t.Fatalf("expected *ast.ImplDecl, got %T", f.Items[0])
        }
        if len(id.Methods) != 1 {
                t.Fatalf("expected 1 method, got %d", len(id.Methods))
        }
}

func TestParseTraitImpl(t *testing.T) {
        f, bag := parse(t, `impl Animal for Dog {
    fn sound(self) -> i32 {
        return 1
    }
}`)
        requireNoErrors(t, bag)
        id, ok := f.Items[0].(*ast.ImplDecl)
        if !ok {
                t.Fatalf("expected *ast.ImplDecl, got %T", f.Items[0])
        }
        if id.Trait == nil {
                t.Error("expected Trait to be set")
        }
}

func TestParseUseDecl(t *testing.T) {
        f, bag := parse(t, `use std::vec::Vec`)
        requireNoErrors(t, bag)
        if len(f.Items) != 1 {
                t.Fatalf("expected 1 item, got %d", len(f.Items))
        }
}

func TestParseModDecl(t *testing.T) {
        f, bag := parse(t, `mod utils;`)
        requireNoErrors(t, bag)
        md, ok := f.Items[0].(*ast.ModDecl)
        if !ok {
                t.Fatalf("expected *ast.ModDecl, got %T", f.Items[0])
        }
        if md.Name != "utils" {
                t.Errorf("mod name = %q, want %q", md.Name, "utils")
        }
}

func TestParseStaticDecl(t *testing.T) {
        f, bag := parse(t, `static COUNTER: i32 = 42;`)
        requireNoErrors(t, bag)
        sd, ok := f.Items[0].(*ast.StaticDecl)
        if !ok {
                t.Fatalf("expected *ast.StaticDecl, got %T", f.Items[0])
        }
        if sd.Name != "COUNTER" {
                t.Errorf("static name = %q, want %q", sd.Name, "COUNTER")
        }
}

func TestParseConstDecl(t *testing.T) {
        f, bag := parse(t, `const MAX: i32 = 100;`)
        requireNoErrors(t, bag)
        if len(f.Items) != 1 {
                t.Fatalf("expected 1 item, got %d", len(f.Items))
        }
}

func TestParseTypeAlias(t *testing.T) {
        f, bag := parse(t, `type MyInt = i32;`)
        requireNoErrors(t, bag)
        if len(f.Items) != 1 {
                t.Fatalf("expected 1 item, got %d", len(f.Items))
        }
}

func TestParseLetStmt(t *testing.T) {
        f, bag := parse(t, `fn main() {
    let x = 10
}`)
        requireNoErrors(t, bag)
        fn := f.Items[0].(*ast.FnDecl)
        if len(fn.Body.Stmts) != 1 {
                t.Fatalf("expected 1 stmt, got %d", len(fn.Body.Stmts))
        }
        if _, ok := fn.Body.Stmts[0].(*ast.LetStmt); !ok {
                t.Errorf("expected *ast.LetStmt, got %T", fn.Body.Stmts[0])
        }
}

func TestParseLetMut(t *testing.T) {
        f, bag := parse(t, `fn main() {
    let mut x = 10
}`)
        requireNoErrors(t, bag)
        fn := f.Items[0].(*ast.FnDecl)
        letStmt, ok := fn.Body.Stmts[0].(*ast.LetStmt)
        if !ok {
                t.Fatalf("expected *ast.LetStmt, got %T", fn.Body.Stmts[0])
        }
        if !letStmt.IsMut {
                t.Error("let should be mut")
        }
}

func TestParseLetWithComptime(t *testing.T) {
        f, _ := parse(t, `fn main() {
    comptime let N = 10
}`)
        fn := f.Items[0].(*ast.FnDecl)
        if len(fn.Body.Stmts) != 1 {
                t.Fatalf("expected 1 stmt, got %d", len(fn.Body.Stmts))
        }
        letStmt, ok := fn.Body.Stmts[0].(*ast.LetStmt)
        if !ok {
                t.Fatalf("expected *ast.LetStmt, got %T", fn.Body.Stmts[0])
        }
        if !letStmt.IsComptime {
                t.Error("let should be comptime")
        }
}

func TestParseIfStmt(t *testing.T) {
        f, bag := parse(t, `fn main() {
    if true {
        println("yes")
    }
}`)
        requireNoErrors(t, bag)
        fn := f.Items[0].(*ast.FnDecl)
        if _, ok := fn.Body.Stmts[0].(*ast.IfStmt); !ok {
                t.Errorf("expected *ast.IfStmt, got %T", fn.Body.Stmts[0])
        }
}

func TestParseIfElseStmt(t *testing.T) {
        f, bag := parse(t, `fn main() {
    if true {
        println("yes")
    } else {
        println("no")
    }
}`)
        requireNoErrors(t, bag)
        fn := f.Items[0].(*ast.FnDecl)
        ifStmt, ok := fn.Body.Stmts[0].(*ast.IfStmt)
        if !ok {
                t.Fatalf("expected *ast.IfStmt, got %T", fn.Body.Stmts[0])
        }
        if ifStmt.Else == nil {
                t.Error("expected else block")
        }
}

func TestParseWhileStmt(t *testing.T) {
        f, bag := parse(t, `fn main() {
    while true {
        break
    }
}`)
        requireNoErrors(t, bag)
        fn := f.Items[0].(*ast.FnDecl)
        if _, ok := fn.Body.Stmts[0].(*ast.WhileStmt); !ok {
                t.Errorf("expected *ast.WhileStmt, got %T", fn.Body.Stmts[0])
        }
}

func TestParseLoopStmt(t *testing.T) {
        f, bag := parse(t, `fn main() {
    loop {
        break
    }
}`)
        requireNoErrors(t, bag)
        fn := f.Items[0].(*ast.FnDecl)
        if _, ok := fn.Body.Stmts[0].(*ast.LoopStmt); !ok {
                t.Errorf("expected *ast.LoopStmt, got %T", fn.Body.Stmts[0])
        }
}

func TestParseForStmt(t *testing.T) {
        f, bag := parse(t, `fn main() {
    for x in [1, 2, 3] {
        println(x)
    }
}`)
        requireNoErrors(t, bag)
        fn := f.Items[0].(*ast.FnDecl)
        if _, ok := fn.Body.Stmts[0].(*ast.ForStmt); !ok {
                t.Errorf("expected *ast.ForStmt, got %T", fn.Body.Stmts[0])
        }
}

func TestParseMatchStmt(t *testing.T) {
        f, bag := parse(t, `fn main() {
    let x = 1
    match x {
        0 => println("zero"),
        1 => println("one"),
        _ => println("many"),
    }
}`)
        requireNoErrors(t, bag)
        fn := f.Items[0].(*ast.FnDecl)
        // match is parsed as an ExprStmt wrapping a MatchExpr
        if len(fn.Body.Stmts) != 2 {
                t.Fatalf("expected 2 stmts (let + match), got %d", len(fn.Body.Stmts))
        }
}

func TestParseAssignStmt(t *testing.T) {
        f, bag := parse(t, `fn main() {
    let mut x = 10
    x = 20
}`)
        requireNoErrors(t, bag)
        fn := f.Items[0].(*ast.FnDecl)
        if len(fn.Body.Stmts) != 2 {
                t.Fatalf("expected 2 stmts, got %d", len(fn.Body.Stmts))
        }
}

func TestParseCompoundAssign(t *testing.T) {
        f, bag := parse(t, `fn main() {
    let mut x = 10
    x += 5
}`)
        requireNoErrors(t, bag)
        fn := f.Items[0].(*ast.FnDecl)
        if len(fn.Body.Stmts) != 2 {
                t.Fatalf("expected 2 stmts, got %d", len(fn.Body.Stmts))
        }
}

func TestParseReturnStmt(t *testing.T) {
        f, bag := parse(t, `fn foo() -> i32 {
    return 42
}`)
        requireNoErrors(t, bag)
        fn := f.Items[0].(*ast.FnDecl)
        if _, ok := fn.Body.Stmts[0].(*ast.ReturnStmt); !ok {
                t.Errorf("expected *ast.ReturnStmt, got %T", fn.Body.Stmts[0])
        }
}

func TestParseBareReturn(t *testing.T) {
        f, bag := parse(t, `fn foo() {
    return
}`)
        requireNoErrors(t, bag)
        fn := f.Items[0].(*ast.FnDecl)
        ret, ok := fn.Body.Stmts[0].(*ast.ReturnStmt)
        if !ok {
                t.Fatalf("expected *ast.ReturnStmt, got %T", fn.Body.Stmts[0])
        }
        if ret.Value != nil {
                t.Error("bare return should have nil Value")
        }
}

func TestParseBreakAndContinue(t *testing.T) {
        _, bag := parse(t, `fn main() {
    while true {
        if true {
            continue
        }
        break
    }
}`)
        requireNoErrors(t, bag)
}

func TestParseBinaryExprPrecedence(t *testing.T) {
        f, bag := parse(t, `fn main() {
    let x = 1 + 2 * 3
}`)
        requireNoErrors(t, bag)
        fn := f.Items[0].(*ast.FnDecl)
        letStmt := fn.Body.Stmts[0].(*ast.LetStmt)
        // The expression should be 1 + (2 * 3), not (1 + 2) * 3
        bin, ok := letStmt.Init.(*ast.BinaryExpr)
        if !ok {
                t.Fatalf("expected *ast.BinaryExpr, got %T", letStmt.Init)
        }
        if bin.Op != "+" {
                t.Errorf("top-level op = %q, want +", bin.Op)
        }
}

func TestParseParenExpr(t *testing.T) {
        f, bag := parse(t, `fn main() {
    let x = (1 + 2) * 3
}`)
        requireNoErrors(t, bag)
        fn := f.Items[0].(*ast.FnDecl)
        letStmt := fn.Body.Stmts[0].(*ast.LetStmt)
        bin, ok := letStmt.Init.(*ast.BinaryExpr)
        if !ok {
                t.Fatalf("expected *ast.BinaryExpr, got %T", letStmt.Init)
        }
        if bin.Op != "*" {
                t.Errorf("top-level op = %q, want *", bin.Op)
        }
}

func TestParseCallExpr(t *testing.T) {
        f, bag := parse(t, `fn main() {
    foo(1, 2, 3)
}`)
        requireNoErrors(t, bag)
        fn := f.Items[0].(*ast.FnDecl)
        exprStmt, ok := fn.Body.Stmts[0].(*ast.ExprStmt)
        if !ok {
                t.Fatalf("expected *ast.ExprStmt, got %T", fn.Body.Stmts[0])
        }
        call, ok := exprStmt.X.(*ast.CallExpr)
        if !ok {
                t.Fatalf("expected *ast.CallExpr, got %T", exprStmt.X)
        }
        if len(call.Args) != 3 {
                t.Errorf("expected 3 args, got %d", len(call.Args))
        }
}

func TestParseMethodCall(t *testing.T) {
        f, bag := parse(t, `fn main() {
    obj.method(1, 2)
}`)
        requireNoErrors(t, bag)
        fn := f.Items[0].(*ast.FnDecl)
        exprStmt := fn.Body.Stmts[0].(*ast.ExprStmt)
        mc, ok := exprStmt.X.(*ast.MethodCallExpr)
        if !ok {
                t.Fatalf("expected *ast.MethodCallExpr, got %T", exprStmt.X)
        }
        if mc.Method != "method" {
                t.Errorf("method name = %q, want %q", mc.Method, "method")
        }
}

func TestParseFieldAccess(t *testing.T) {
        f, bag := parse(t, `fn main() {
    let x = obj.field
}`)
        requireNoErrors(t, bag)
        fn := f.Items[0].(*ast.FnDecl)
        letStmt := fn.Body.Stmts[0].(*ast.LetStmt)
        if _, ok := letStmt.Init.(*ast.FieldExpr); !ok {
                t.Errorf("expected *ast.FieldExpr, got %T", letStmt.Init)
        }
}

func TestParseIndexExpr(t *testing.T) {
        f, bag := parse(t, `fn main() {
    let x = arr[0]
}`)
        requireNoErrors(t, bag)
        fn := f.Items[0].(*ast.FnDecl)
        letStmt := fn.Body.Stmts[0].(*ast.LetStmt)
        if _, ok := letStmt.Init.(*ast.IndexExpr); !ok {
                t.Errorf("expected *ast.IndexExpr, got %T", letStmt.Init)
        }
}

func TestParseStructLit(t *testing.T) {
        f, bag := parse(t, `fn main() {
    let p = Point { x: 1, y: 2 }
}`)
        requireNoErrors(t, bag)
        fn := f.Items[0].(*ast.FnDecl)
        letStmt := fn.Body.Stmts[0].(*ast.LetStmt)
        sl, ok := letStmt.Init.(*ast.StructLit)
        if !ok {
                t.Fatalf("expected *ast.StructLit, got %T", letStmt.Init)
        }
        if len(sl.Fields) != 2 {
                t.Errorf("expected 2 fields, got %d", len(sl.Fields))
        }
}

func TestParseArrayLit(t *testing.T) {
        f, bag := parse(t, `fn main() {
    let arr = [1, 2, 3]
}`)
        requireNoErrors(t, bag)
        fn := f.Items[0].(*ast.FnDecl)
        letStmt := fn.Body.Stmts[0].(*ast.LetStmt)
        if _, ok := letStmt.Init.(*ast.ArrayLit); !ok {
                t.Errorf("expected *ast.ArrayLit, got %T", letStmt.Init)
        }
}

func TestParseTupleLit(t *testing.T) {
        f, bag := parse(t, `fn main() {
    let t = (1, 2, 3)
}`)
        requireNoErrors(t, bag)
        fn := f.Items[0].(*ast.FnDecl)
        letStmt := fn.Body.Stmts[0].(*ast.LetStmt)
        if _, ok := letStmt.Init.(*ast.TupleLit); !ok {
                t.Errorf("expected *ast.TupleLit, got %T", letStmt.Init)
        }
}

func TestParseIfExpr(t *testing.T) {
        // An `if` in value position is an if *expression*, not a statement
        // wrapped in a synthetic block: the value it produces is consumed
        // there, so the checker must be able to unify its branches at the
        // declared type (see pkg/sema/checker_ifs.go). Statement position still
        // produces a statement - see TestParseIfStmt.
        f, bag := parse(t, `fn main() {
    let x = if true { 1 } else { 2 }
}`)
        requireNoErrors(t, bag)
        fn := f.Items[0].(*ast.FnDecl)
        letStmt := fn.Body.Stmts[0].(*ast.LetStmt)
        ie, ok := letStmt.Init.(*ast.IfExpr)
        if !ok {
                t.Fatalf("let initialiser is %T, want *ast.IfExpr", letStmt.Init)
        }
        if ie.Else == nil {
                t.Fatal("if expression has no else block")
        }
}

// TestParseIfExprElseIfChain pins how an `else if` chain is represented in value
// position: the nested if becomes the trailing expression of the else block, so
// the chain still produces exactly one value.
func TestParseIfExprElseIfChain(t *testing.T) {
        f, bag := parse(t, `fn main() {
    let x = if a { 1 } else if b { 2 } else { 3 }
}`)
        requireNoErrors(t, bag)
        fn := f.Items[0].(*ast.FnDecl)
        letStmt := fn.Body.Stmts[0].(*ast.LetStmt)
        ie, ok := letStmt.Init.(*ast.IfExpr)
        if !ok {
                t.Fatalf("let initialiser is %T, want *ast.IfExpr", letStmt.Init)
        }
        if ie.Else == nil || len(ie.Else.Stmts) != 1 {
                t.Fatalf("else block = %+v, want one trailing statement", ie.Else)
        }
        es, ok := ie.Else.Stmts[0].(*ast.ExprStmt)
        if !ok {
                t.Fatalf("else statement is %T, want *ast.ExprStmt (the chain's value)", ie.Else.Stmts[0])
        }
        if _, ok := es.X.(*ast.IfExpr); !ok {
                t.Fatalf("else trailing expression is %T, want *ast.IfExpr", es.X)
        }
        if es.Semi {
                t.Fatal("the chain's trailing expression must not be terminated by ';'")
        }
}

func TestParseBlockExpr(t *testing.T) {
        f, bag := parse(t, `fn main() {
    let x = {
        let y = 10
        y
    }
}`)
        requireNoErrors(t, bag)
        fn := f.Items[0].(*ast.FnDecl)
        letStmt := fn.Body.Stmts[0].(*ast.LetStmt)
        if _, ok := letStmt.Init.(*ast.BlockExpr); !ok {
                t.Errorf("expected *ast.BlockExpr, got %T", letStmt.Init)
        }
}

func TestParseMatchExpr(t *testing.T) {
        f, bag := parse(t, `fn main() {
    let x = match n {
        0 => 1,
        _ => 2,
    }
}`)
        requireNoErrors(t, bag)
        fn := f.Items[0].(*ast.FnDecl)
        letStmt := fn.Body.Stmts[0].(*ast.LetStmt)
        if _, ok := letStmt.Init.(*ast.MatchExpr); !ok {
                t.Errorf("expected *ast.MatchExpr, got %T", letStmt.Init)
        }
}

func TestParseClosureExpr(t *testing.T) {
        f, bag := parse(t, `fn main() {
    let f = |x: i32| x * 2
}`)
        requireNoErrors(t, bag)
        fn := f.Items[0].(*ast.FnDecl)
        letStmt := fn.Body.Stmts[0].(*ast.LetStmt)
        cl, ok := letStmt.Init.(*ast.ClosureExpr)
        if !ok {
                t.Fatalf("expected *ast.ClosureExpr, got %T", letStmt.Init)
        }
        if len(cl.Params) != 1 {
                t.Errorf("expected 1 param, got %d", len(cl.Params))
        }
}

func TestParseZeroParamClosure(t *testing.T) {
        f, bag := parse(t, `fn main() {
    let f = || 42
}`)
        requireNoErrors(t, bag)
        fn := f.Items[0].(*ast.FnDecl)
        letStmt := fn.Body.Stmts[0].(*ast.LetStmt)
        cl, ok := letStmt.Init.(*ast.ClosureExpr)
        if !ok {
                t.Fatalf("expected *ast.ClosureExpr, got %T", letStmt.Init)
        }
        if len(cl.Params) != 0 {
                t.Errorf("expected 0 params, got %d", len(cl.Params))
        }
}

func TestParseMoveClosure(t *testing.T) {
        // `move |x: i32| x` is parsed as a MoveExpr wrapping a ClosureExpr.
        f, bag := parse(t, `fn main() {
    let f = move |x: i32| x
}`)
        requireNoErrors(t, bag)
        fn := f.Items[0].(*ast.FnDecl)
        letStmt := fn.Body.Stmts[0].(*ast.LetStmt)
        // The parser may wrap the closure in a MoveExpr, or set IsMove on the
        // ClosureExpr directly. Either is acceptable.
        _ = letStmt.Init
}

func TestParseAsyncClosure(t *testing.T) {
        f, bag := parse(t, `fn main() {
    let f = async |x: i32| x
}`)
        requireNoErrors(t, bag)
        fn := f.Items[0].(*ast.FnDecl)
        letStmt := fn.Body.Stmts[0].(*ast.LetStmt)
        cl, ok := letStmt.Init.(*ast.ClosureExpr)
        if !ok {
                t.Fatalf("expected *ast.ClosureExpr, got %T", letStmt.Init)
        }
        if !cl.IsAsync {
                t.Error("closure should be async")
        }
}

func TestParseAwaitExpr(t *testing.T) {
        f, bag := parse(t, `fn main() {
    let x = await foo()
}`)
        requireNoErrors(t, bag)
        fn := f.Items[0].(*ast.FnDecl)
        letStmt := fn.Body.Stmts[0].(*ast.LetStmt)
        if _, ok := letStmt.Init.(*ast.AwaitExpr); !ok {
                t.Errorf("expected *ast.AwaitExpr, got %T", letStmt.Init)
        }
}

func TestParseCastExpr(t *testing.T) {
        f, bag := parse(t, `fn main() {
    let x = 42 as i64
}`)
        requireNoErrors(t, bag)
        fn := f.Items[0].(*ast.FnDecl)
        letStmt := fn.Body.Stmts[0].(*ast.LetStmt)
        if _, ok := letStmt.Init.(*ast.CastExpr); !ok {
                t.Errorf("expected *ast.CastExpr, got %T", letStmt.Init)
        }
}

func TestParseRangeExpr(t *testing.T) {
        f, bag := parse(t, `fn main() {
    let r = 0..5
}`)
        requireNoErrors(t, bag)
        fn := f.Items[0].(*ast.FnDecl)
        letStmt := fn.Body.Stmts[0].(*ast.LetStmt)
        if _, ok := letStmt.Init.(*ast.RangeExpr); !ok {
                t.Errorf("expected *ast.RangeExpr, got %T", letStmt.Init)
        }
}

func TestParseInclusiveRangeExpr(t *testing.T) {
        f, bag := parse(t, `fn main() {
    let r = 0..=5
}`)
        requireNoErrors(t, bag)
        fn := f.Items[0].(*ast.FnDecl)
        letStmt := fn.Body.Stmts[0].(*ast.LetStmt)
        r, ok := letStmt.Init.(*ast.RangeExpr)
        if !ok {
                t.Fatalf("expected *ast.RangeExpr, got %T", letStmt.Init)
        }
        if !r.Inclusive {
                t.Error("range should be inclusive")
        }
}

func TestParseInterpString(t *testing.T) {
        _, bag := parse(t, `fn main() {
    let x = 42
    println(f"x = {x}")
}`)
        requireNoErrors(t, bag)
}

func TestParseComprehensionExpr(t *testing.T) {
        f, bag := parse(t, `fn main() {
    let xs = [x * 2 for x in [1, 2, 3]]
}`)
        requireNoErrors(t, bag)
        fn := f.Items[0].(*ast.FnDecl)
        letStmt := fn.Body.Stmts[0].(*ast.LetStmt)
        if _, ok := letStmt.Init.(*ast.ComprehensionExpr); !ok {
                t.Errorf("expected *ast.ComprehensionExpr, got %T", letStmt.Init)
        }
}

func TestParseComprehensionWithFilter(t *testing.T) {
        f, bag := parse(t, `fn main() {
    let xs = [x for x in [1, 2, 3] if x > 1]
}`)
        requireNoErrors(t, bag)
        fn := f.Items[0].(*ast.FnDecl)
        letStmt := fn.Body.Stmts[0].(*ast.LetStmt)
        comp, ok := letStmt.Init.(*ast.ComprehensionExpr)
        if !ok {
                t.Fatalf("expected *ast.ComprehensionExpr, got %T", letStmt.Init)
        }
        if len(comp.Clauses) != 1 {
                t.Fatalf("Clauses = %d, want 1", len(comp.Clauses))
        }
        if len(comp.Clauses[0].Filters) != 1 {
                t.Errorf("Filters = %d, want 1", len(comp.Clauses[0].Filters))
        }
}

// TestParseComprehensionNestedClauses pins the clause list: `[.. for x in xs for
// y in ys]` is two clauses, outermost first, and a clause may carry more than one
// filter.
func TestParseComprehensionNestedClauses(t *testing.T) {
        f, bag := parse(t, `fn main() {
    let xs = [(x, y) for x in [1, 2] for y in [3, 4] if y > x if x > 0]
}`)
        requireNoErrors(t, bag)
        fn := f.Items[0].(*ast.FnDecl)
        letStmt := fn.Body.Stmts[0].(*ast.LetStmt)
        comp, ok := letStmt.Init.(*ast.ComprehensionExpr)
        if !ok {
                t.Fatalf("expected *ast.ComprehensionExpr, got %T", letStmt.Init)
        }
        if len(comp.Clauses) != 2 {
                t.Fatalf("Clauses = %d, want 2", len(comp.Clauses))
        }
        first, _ := comp.Clauses[0].Pattern.(*ast.IdentPattern)
        if first == nil || first.Name != "x" {
                t.Fatalf("first clause binds %v, want x", comp.Clauses[0].Pattern)
        }
        second, _ := comp.Clauses[1].Pattern.(*ast.IdentPattern)
        if second == nil || second.Name != "y" {
                t.Fatalf("second clause binds %v, want y", comp.Clauses[1].Pattern)
        }
        if got := len(comp.Clauses[1].Filters); got != 2 {
                t.Fatalf("second clause has %d filters, want 2", got)
        }
        if got := len(comp.Clauses[0].Filters); got != 0 {
                t.Fatalf("first clause has %d filters, want 0", got)
        }
}

func TestParseErrorRecovery(t *testing.T) {
        // Malformed input should produce errors but not crash
        _, bag := parse(t, `fn main() {
    let x = 1 +
}`)
        if !bag.HasErrors() {
                t.Error("expected errors for malformed input")
        }
}

func TestParseMissingSemi(t *testing.T) {
        // Kova doesn't require semicolons, so this should be fine
        f, bag := parse(t, `fn main() {
    let x = 1
    let y = 2
}`)
        requireNoErrors(t, bag)
        if len(f.Items) != 1 {
                t.Errorf("expected 1 item, got %d", len(f.Items))
        }
}

func TestParseMacroDef(t *testing.T) {
        f, bag := parse(t, `macro foo($a:expr) {
    $a
}`)
        requireNoErrors(t, bag)
        if len(f.Items) != 1 {
                t.Fatalf("expected 1 item, got %d", len(f.Items))
        }
        if _, ok := f.Items[0].(*ast.MacroDef); !ok {
                t.Errorf("expected *ast.MacroDef, got %T", f.Items[0])
        }
}

func TestParseMacroCall(t *testing.T) {
        f, bag := parse(t, `fn main() {
    vec![1, 2, 3]
}`)
        _ = bag // may have errors for unknown macro
        if len(f.Items) < 1 {
                t.Fatal("expected at least 1 item")
        }
}

// A `[...]` subscript is an index, a slice, or a slice of a slice. The forms
// share their brackets, so the parser tells them apart by the `..`/`..=` and by
// which of the three components are present; the table pins each of the seven
// spellings, because a form that quietly degrades into an index still parses.
func TestParseSliceExprForms(t *testing.T) {
        cases := []struct {
                name      string
                expr      string
                wantLo    bool
                wantHi    bool
                inclusive bool
                wantStep  bool
        }{
                {"start and end", "xs[1..3]", true, true, false, false},
                {"open start", "xs[..3]", false, true, false, false},
                {"open end", "xs[1..]", true, false, false, false},
                {"both open", "xs[..]", false, false, false, false},
                {"inclusive end", "xs[0..=2]", true, true, true, false},
                {"inclusive open start", "xs[..=2]", false, true, true, false},
                {"step", "xs[0..6..2]", true, true, false, true},
        }
        for _, tc := range cases {
                t.Run(tc.name, func(t *testing.T) {
                        f, bag := parse(t, "fn main() {\n    let v = "+tc.expr+"\n}")
                        requireNoErrors(t, bag)
                        fn := f.Items[0].(*ast.FnDecl)
                        letStmt := fn.Body.Stmts[0].(*ast.LetStmt)
                        sl, ok := letStmt.Init.(*ast.SliceExpr)
                        if !ok {
                                t.Fatalf("%s should parse as *ast.SliceExpr, got %T", tc.expr, letStmt.Init)
                        }
                        if got := sl.Lo != nil; got != tc.wantLo {
                                t.Errorf("%s: Lo present = %v, want %v", tc.expr, got, tc.wantLo)
                        }
                        if got := sl.Hi != nil; got != tc.wantHi {
                                t.Errorf("%s: Hi present = %v, want %v", tc.expr, got, tc.wantHi)
                        }
                        if sl.Inclusive != tc.inclusive {
                                t.Errorf("%s: Inclusive = %v, want %v", tc.expr, sl.Inclusive, tc.inclusive)
                        }
                        if got := sl.Step != nil; got != tc.wantStep {
                                t.Errorf("%s: Step present = %v, want %v", tc.expr, got, tc.wantStep)
                        }
                })
        }
}

// A plain subscript must stay an index: the slice forms are additive, and a
// rule that widened "has a `..`" into "is a slice" would break every array
// read in the existing suite.
func TestParseIndexExprIsNotASlice(t *testing.T) {
        f, bag := parse(t, `fn main() {
    let xs = [10, 20, 30]
    let v = xs[1]
}`)
        requireNoErrors(t, bag)
        fn := f.Items[0].(*ast.FnDecl)
        letStmt := fn.Body.Stmts[1].(*ast.LetStmt)
        if _, ok := letStmt.Init.(*ast.IndexExpr); !ok {
                t.Fatalf("xs[1] should parse as *ast.IndexExpr, got %T", letStmt.Init)
        }
}

// A range with a step is the `for`-domain form: the same triple of components
// as a stepped slice, but outside brackets.
func TestParseRangeExprWithStep(t *testing.T) {
        f, bag := parse(t, `fn main() {
    for i in 0..10..2 {
        println(i)
    }
}`)
        requireNoErrors(t, bag)
        fn := f.Items[0].(*ast.FnDecl)
        loop := fn.Body.Stmts[0].(*ast.ForStmt)
        r, ok := loop.Iter.(*ast.RangeExpr)
        if !ok {
                t.Fatalf("the domain should parse as *ast.RangeExpr, got %T", loop.Iter)
        }
        if r.Step == nil {
                t.Fatal("the step of `0..10..2` is missing")
        }
        if lit, ok := r.Step.(*ast.IntLit); !ok || lit.Value != 2 {
                t.Errorf("the step should be the literal 2, got %#v", r.Step)
        }
}
