package sema

import (
        "strings"
        "testing"

        "github.com/kova/kova-compiler/pkg/ast"
        "github.com/kova/kova-compiler/pkg/diagnostics"
        "github.com/kova/kova-compiler/pkg/parser"
        "github.com/kova/kova-compiler/pkg/source"
)

// analyze is the shared test helper: it lexes, parses, and runs the full
// semantic-analysis pipeline over the supplied source text, returning the
// resulting HIR Program and the diagnostics bag.
func analyze(t *testing.T, src string) (*Program, *diagnostics.Bag) {
        t.Helper()
        bag := diagnostics.NewBag()
        sf := source.New("<test>", src)
        p := parser.New(sf, bag)
        f := p.ParseFile()
        return Analyze([]*ast.File{f}, bag), bag
}

// requireNoErrors fails the test if the bag contains any error-severity
// diagnostics. Useful for the "should type-check cleanly" tests.
func requireNoErrors(t *testing.T, bag *diagnostics.Bag) {
        t.Helper()
        if bag.HasErrors() {
                t.Fatalf("expected no errors, got: %v", bag.All())
        }
}

// requireErrorContaining fails the test unless the bag has at least one
// error diagnostic whose message contains substr.
func requireErrorContaining(t *testing.T, bag *diagnostics.Bag, substr string) {
        t.Helper()
        if !bag.HasErrors() {
                t.Fatalf("expected an error containing %q, got no errors", substr)
        }
        for _, d := range bag.Errors() {
                if strings.Contains(d.Message, substr) {
                        return
                }
        }
        t.Fatalf("expected an error containing %q, got: %v", substr, bag.Errors())
}

// findFunction returns the first top-level function in the first module whose
// name matches. Top-level functions live in Module.Functions (methods in
// impls live on Module.Impls[i].Methods).
func findFunction(t *testing.T, prog *Program, name string) *Function {
        t.Helper()
        if len(prog.Modules) == 0 {
                t.Fatalf("program has no modules")
        }
        m := prog.Modules[0]
        for _, f := range m.Functions {
                if f.Name == name {
                        return f
                }
        }
        // Also search impl methods (they are checked but stored separately).
        for _, im := range m.Impls {
                for _, f := range im.Methods {
                        if f.Name == name {
                                return f
                        }
                }
        }
        t.Fatalf("function %q not found in program", name)
        return nil
}

// TestSema_HelloWorldTypeChecks verifies that a simple hello-world program
// type-checks without any errors. This is the smoke test for the entire
// front-end (lexer → parser → resolver → checker).
func TestSema_HelloWorldTypeChecks(t *testing.T) {
        src := `fn main() { println("Hello, Kova!"); }`
        _, bag := analyze(t, src)
        requireNoErrors(t, bag)
}

// TestSema_UndefinedVariable verifies that referencing an undeclared name
// inside a function body produces an "undefined name" error.
func TestSema_UndefinedVariable(t *testing.T) {
        src := `fn main() { let x = y; }`
        _, bag := analyze(t, src)
        requireErrorContaining(t, bag, "undefined name")
}

// TestSema_TypeMismatchInLet verifies that a let-binding whose initializer
// type doesn't match the declared annotation produces a type-mismatch error.
func TestSema_TypeMismatchInLet(t *testing.T) {
        src := `fn main() { let x: i32 = "hello"; }`
        _, bag := analyze(t, src)
        requireErrorContaining(t, bag, "cannot assign")
}

// TestSema_StructFieldAccess verifies that accessing a field on a struct
// variable resolves to the correct field. We inspect the lowered HIR to
// confirm the FieldExpr.Field has the expected name.
func TestSema_StructFieldAccess(t *testing.T) {
        src := `struct Point { x: i32, y: i32 }
fn main() {
    let p = Point { x: 1, y: 2 };
    let v = p.x;
}`
        prog, bag := analyze(t, src)
        requireNoErrors(t, bag)

        fn := findFunction(t, prog, "main")
        if fn.Body == nil || len(fn.Body.Stmts) != 2 {
                t.Fatalf("expected 2 stmts in main, got %d", len(fn.Body.Stmts))
        }
        // Second statement is `let v = p.x;`.
        ls, ok := fn.Body.Stmts[1].(*LetStmt)
        if !ok {
                t.Fatalf("stmt 1 is %T, want *LetStmt", fn.Body.Stmts[1])
        }
        fe, ok := ls.Init.(*FieldExpr)
        if !ok {
                t.Fatalf("let init is %T, want *FieldExpr", ls.Init)
        }
        if fe.Field == nil {
                t.Fatalf("FieldExpr.Field is nil")
        }
        if fe.Field.Name != "x" {
                t.Fatalf("resolved field name = %q, want %q", fe.Field.Name, "x")
        }
        // Resolved field type should be i32.
        if fe.Ty == nil || fe.Ty.Kind != TypeI32 {
                t.Fatalf("resolved field type = %v, want i32", fe.Ty)
        }
}

// TestSema_MethodCallResolves verifies that calling a method declared in an
// impl block resolves to the correct Function. We inspect the lowered HIR
// to confirm the MethodCallExpr.Method has the expected name and owner.
func TestSema_MethodCallResolves(t *testing.T) {
        src := `struct Point { x: i32 }
impl Point {
    fn get_x(self) -> i32 { return self.x; }
}
fn main() {
    let p = Point { x: 42 };
    let v = p.get_x();
}`
        prog, bag := analyze(t, src)
        requireNoErrors(t, bag)

        fn := findFunction(t, prog, "main")
        if fn.Body == nil || len(fn.Body.Stmts) != 2 {
                t.Fatalf("expected 2 stmts in main, got %d", len(fn.Body.Stmts))
        }
        // Second statement is `let v = p.get_x();`.
        ls, ok := fn.Body.Stmts[1].(*LetStmt)
        if !ok {
                t.Fatalf("stmt 1 is %T, want *LetStmt", fn.Body.Stmts[1])
        }
        mc, ok := ls.Init.(*MethodCallExpr)
        if !ok {
                t.Fatalf("let init is %T, want *MethodCallExpr", ls.Init)
        }
        if mc.Method == nil {
                t.Fatalf("MethodCallExpr.Method is nil (method did not resolve)")
        }
        if mc.Method.Name != "get_x" {
                t.Fatalf("resolved method name = %q, want %q", mc.Method.Name, "get_x")
        }
        if mc.Method.Owner == nil || mc.Method.Owner.Name != "Point" {
                t.Fatalf("resolved method owner = %v, want Point", mc.Method.Owner)
        }
        // The method's return type should be i32, which becomes the call's type.
        if mc.Ty == nil || mc.Ty.Kind != TypeI32 {
                t.Fatalf("method call type = %v, want i32", mc.Ty)
        }
}

// TestSema_UnknownTypeReference verifies that a let-binding whose declared
// type is not a known type produces an error.
func TestSema_UnknownTypeReference(t *testing.T) {
        src := `fn main() { let x: Nonexistent = 0; }`
        _, bag := analyze(t, src)
        requireErrorContaining(t, bag, "unknown type")
}

// TestSema_IntegerArithmetic verifies that simple integer arithmetic
// type-checks cleanly and the resulting expression has type i32.
func TestSema_IntegerArithmetic(t *testing.T) {
        src := `fn main() { let x: i32 = 10; let y = x + 20; }`
        prog, bag := analyze(t, src)
        requireNoErrors(t, bag)

        fn := findFunction(t, prog, "main")
        // Second statement is `let y = x + 20;`.
        ls, ok := fn.Body.Stmts[1].(*LetStmt)
        if !ok {
                t.Fatalf("stmt 1 is %T, want *LetStmt", fn.Body.Stmts[1])
        }
        bin, ok := ls.Init.(*BinaryExpr)
        if !ok {
                t.Fatalf("let init is %T, want *BinaryExpr", ls.Init)
        }
        if bin.Ty == nil || bin.Ty.Kind != TypeI32 {
                t.Fatalf("binary expr type = %v, want i32", bin.Ty)
        }
}

// TestSema_StringLiteralType verifies that string literals lower to the
// built-in &str type by default.
func TestSema_StringLiteralType(t *testing.T) {
        src := `fn main() { let s = "hello"; }`
        prog, bag := analyze(t, src)
        requireNoErrors(t, bag)

        fn := findFunction(t, prog, "main")
        ls, ok := fn.Body.Stmts[0].(*LetStmt)
        if !ok {
                t.Fatalf("stmt 0 is %T, want *LetStmt", fn.Body.Stmts[0])
        }
        sl, ok := ls.Init.(*StringLit)
        if !ok {
                t.Fatalf("let init is %T, want *StringLit", ls.Init)
        }
        if sl.Ty == nil || sl.Ty.Kind != TypeStrRef {
                t.Fatalf("string literal type = %v, want &str (TypeStrRef)", sl.Ty)
        }
        if sl.Val != "hello" {
                t.Fatalf("string literal value = %q, want %q", sl.Val, "hello")
        }
}

// ---- Async lowering tests ----

// TestSema_AsyncFnReturnsFuture verifies that an async fn with a real await
// (await of a Future<T>) has its return type wrapped as Future<T>.
func TestSema_AsyncFnReturnsFuture(t *testing.T) {
        src := `
async fn compute(x: i32) -> i32 {
    let v = await make_future(x);
    return v + 1;
}
`
        prog, bag := analyze(t, src)
        requireNoErrors(t, bag)
        if len(prog.Modules) == 0 || len(prog.Modules[0].Functions) == 0 {
                t.Fatalf("no functions found")
        }
        f := prog.Modules[0].Functions[0]
        if !f.IsAsync {
                t.Fatalf("compute should be async")
        }
        if !f.HasAwaits {
                t.Fatalf("compute should have real awaits")
        }
        if f.RetType == nil || !f.RetType.IsFuture() {
                t.Fatalf("compute.RetType = %v, want Future<i32>", f.RetType)
        }
        if f.InternalRet == nil || f.InternalRet.Kind != TypeI32 {
                t.Fatalf("compute.InternalRet = %v, want i32", f.InternalRet)
        }
}

// TestSema_AsyncFnWithoutAwaitsIsSyncDowngraded verifies that an async fn
// with no real awaits (e.g. one that only awaits sync-downgraded async fns)
// has its return type downgraded to T (not Future<T>).
func TestSema_AsyncFnWithoutAwaitsIsSyncDowngraded(t *testing.T) {
        src := `
async fn trivial(x: i32) -> i32 {
    return x * 2;
}
`
        prog, bag := analyze(t, src)
        requireNoErrors(t, bag)
        f := prog.Modules[0].Functions[0]
        if !f.IsAsync {
                t.Fatalf("trivial should be async")
        }
        if f.HasAwaits {
                t.Fatalf("trivial should NOT have real awaits (sync-downgraded)")
        }
        if f.RetType == nil || f.RetType.Kind != TypeI32 {
                t.Fatalf("trivial.RetType = %v, want i32 (sync-downgraded)", f.RetType)
        }
}

// TestSema_AwaitUnwrapsFuture verifies that `await make_future(x)` has type
// i32 (the inner type of Future<i32>), not Future<i32>.
func TestSema_AwaitUnwrapsFuture(t *testing.T) {
        src := `
async fn compute(x: i32) -> i32 {
    let v = await make_future(x);
    return v;
}
`
        prog, bag := analyze(t, src)
        requireNoErrors(t, bag)
        f := prog.Modules[0].Functions[0]
        if len(f.Body.Stmts) == 0 {
                t.Fatalf("no body statements")
        }
        ls, ok := f.Body.Stmts[0].(*LetStmt)
        if !ok {
                t.Fatalf("first stmt is %T, want *LetStmt", f.Body.Stmts[0])
        }
        aw, ok := ls.Init.(*AwaitExpr)
        if !ok {
                t.Fatalf("let init is %T, want *AwaitExpr", ls.Init)
        }
        if aw.Ty == nil || aw.Ty.Kind != TypeI32 {
                t.Fatalf("await type = %v, want i32", aw.Ty)
        }
}

// TestSema_BlockOnReturnType verifies that `block_on(future)` returns T
// when given a Future<T>.
func TestSema_BlockOnReturnType(t *testing.T) {
        src := `
async fn compute(x: i32) -> i32 {
    let v = await make_future(x);
    return v;
}
fn main() {
    let r = block_on(compute(42));
}
`
        prog, bag := analyze(t, src)
        requireNoErrors(t, bag)
        // Find main
        var main *Function
        for _, f := range prog.Modules[0].Functions {
                if f.Name == "main" {
                        main = f
                        break
                }
        }
        if main == nil {
                t.Fatalf("main not found")
        }
        if len(main.Body.Stmts) == 0 {
                t.Fatalf("main has no body")
        }
        ls, ok := main.Body.Stmts[0].(*LetStmt)
        if !ok {
                t.Fatalf("first stmt is %T, want *LetStmt", main.Body.Stmts[0])
        }
        be, ok := ls.Init.(*BuiltinExpr)
        if !ok {
                t.Fatalf("let init is %T, want *BuiltinExpr", ls.Init)
        }
        if be.Name != "block_on" {
                t.Fatalf("builtin name = %q, want block_on", be.Name)
        }
        if be.Ty == nil || be.Ty.Kind != TypeI32 {
                t.Fatalf("block_on return type = %v, want i32", be.Ty)
        }
}

// TestSema_MakeFutureReturnsFuture verifies that make_future(x) returns
// Future<T> where T is the type of x.
func TestSema_MakeFutureReturnsFuture(t *testing.T) {
        src := `
fn main() {
    let f = make_future(42);
}
`
        prog, bag := analyze(t, src)
        requireNoErrors(t, bag)
        main := prog.Modules[0].Functions[0]
        ls, ok := main.Body.Stmts[0].(*LetStmt)
        if !ok {
                t.Fatalf("first stmt is %T, want *LetStmt", main.Body.Stmts[0])
        }
        be, ok := ls.Init.(*BuiltinExpr)
        if !ok {
                t.Fatalf("let init is %T, want *BuiltinExpr", ls.Init)
        }
        if be.Name != "make_future" {
                t.Fatalf("builtin name = %q, want make_future", be.Name)
        }
        if be.Ty == nil || !be.Ty.IsFuture() {
                t.Fatalf("make_future return type = %v, want Future<i32>", be.Ty)
        }
        if be.Ty.FutureOutput() == nil || be.Ty.FutureOutput().Kind != TypeI32 {
                t.Fatalf("make_future output type = %v, want i32", be.Ty.FutureOutput())
        }
}

// TestSema_AsyncFnInChainPropagatesHasAwaits verifies that an async fn
// which awaits another async fn (which itself has real awaits) also gets
// HasAwaits=true.
func TestSema_AsyncFnInChainPropagatesHasAwaits(t *testing.T) {
        src := `
async fn inner(x: i32) -> i32 {
    let v = await make_future(x);
    return v;
}
async fn outer(x: i32) -> i32 {
    let v = await inner(x);
    return v + 1;
}
`
        prog, bag := analyze(t, src)
        requireNoErrors(t, bag)
        if len(prog.Modules[0].Functions) < 2 {
                t.Fatalf("expected 2 functions, got %d", len(prog.Modules[0].Functions))
        }
        inner := prog.Modules[0].Functions[0]
        outer := prog.Modules[0].Functions[1]
        if !inner.HasAwaits {
                t.Fatalf("inner should have real awaits")
        }
        if !outer.HasAwaits {
                t.Fatalf("outer should have real awaits (awaits inner which is a real Future)")
        }
        if !outer.RetType.IsFuture() {
                t.Fatalf("outer.RetType = %v, want Future<i32>", outer.RetType)
        }
}

// ---- Generics + Traits tests ----

// TestSema_GenericFnMonomorphization verifies that calling a generic fn
// with concrete type args produces a monomorphized version.
func TestSema_GenericFnMonomorphization(t *testing.T) {
        src := `
fn identity[T](x: T) -> T {
    return x;
}
fn main() {
    let a = identity(42);
}
`
        prog, bag := analyze(t, src)
        requireNoErrors(t, bag)
        // The monomorphized version should exist in the symbol table.
        found := false
        for _, f := range prog.Modules[0].Functions {
                if f.LLVMName != "" && strings.Contains(f.LLVMName, "$i32") {
                        found = true
                        break
                }
        }
        if !found {
                t.Fatalf("monomorphized identity$i32 not found in functions list")
        }
}

// TestSema_GenericStructMonomorphization verifies that instantiating a
// generic struct with concrete type args produces a monomorphized type.
func TestSema_GenericStructMonomorphization(t *testing.T) {
        src := `
struct Pair[T, U] {
    first: T,
    second: U,
}
fn main() {
    let p = Pair { first: 1, second: 2 };
}
`
        prog, bag := analyze(t, src)
        requireNoErrors(t, bag)
        main := prog.Modules[0].Functions[0]
        if len(main.Body.Stmts) == 0 {
                t.Fatalf("main has no body")
        }
        ls, ok := main.Body.Stmts[0].(*LetStmt)
        if !ok {
                t.Fatalf("first stmt is %T, want *LetStmt", main.Body.Stmts[0])
        }
        if ls.Ty == nil {
                t.Fatalf("let type is nil")
        }
        if ls.Ty.Kind != TypeStruct {
                t.Fatalf("let type = %v, want TypeStruct", ls.Ty.Kind)
        }
}

// TestSema_TraitObjectCoercion verifies that a concrete type implementing
// a trait can be coerced to dyn Trait.
func TestSema_TraitObjectCoercion(t *testing.T) {
        src := `
trait Drawable {
    fn draw(self) -> i32;
}
struct Circle { radius: i32 }
impl Drawable for Circle {
    fn draw(self) -> i32 {
        return self.radius * 2;
    }
}
fn main() {
    let c: dyn Drawable = Circle { radius: 5 };
}
`
        prog, bag := analyze(t, src)
        requireNoErrors(t, bag)
        main := prog.Modules[0].Functions[0]
        ls, ok := main.Body.Stmts[0].(*LetStmt)
        if !ok {
                t.Fatalf("first stmt is %T, want *LetStmt", main.Body.Stmts[0])
        }
        if ls.Ty == nil || ls.Ty.Kind != TypeTraitObj {
                t.Fatalf("let type = %v, want TypeTraitObj", ls.Ty)
        }
        // The init should be a CoerceExpr
        if _, ok := ls.Init.(*CoerceExpr); !ok {
                t.Fatalf("init is %T, want *CoerceExpr", ls.Init)
        }
}

// TestSema_TraitMethodDispatch verifies that calling a method on a dyn Trait
// produces a vtable dispatch.
func TestSema_TraitMethodDispatch(t *testing.T) {
        src := `
trait Drawable {
    fn draw(self) -> i32;
}
struct Circle { radius: i32 }
impl Drawable for Circle {
    fn draw(self) -> i32 {
        return self.radius * 2;
    }
}
fn main() {
    let c: dyn Drawable = Circle { radius: 5 };
    let r = c.draw();
}
`
        prog, bag := analyze(t, src)
        requireNoErrors(t, bag)
        main := prog.Modules[0].Functions[0]
        if len(main.Body.Stmts) < 2 {
                t.Fatalf("expected 2 statements, got %d", len(main.Body.Stmts))
        }
        ls, ok := main.Body.Stmts[1].(*LetStmt)
        if !ok {
                t.Fatalf("second stmt is %T, want *LetStmt", main.Body.Stmts[1])
        }
        mc, ok := ls.Init.(*MethodCallExpr)
        if !ok {
                t.Fatalf("init is %T, want *MethodCallExpr", ls.Init)
        }
        if !mc.IsBuiltin || mc.BuiltinName != "__vtable_dispatch" {
                t.Fatalf("method call is not vtable dispatch: IsBuiltin=%v BuiltinName=%q", mc.IsBuiltin, mc.BuiltinName)
        }
}

// TestSema_GenericFnTypeInference verifies that type args are correctly
// inferred from argument types.
func TestSema_GenericFnTypeInference(t *testing.T) {
        src := `
fn add[T](a: T, b: T) -> T {
    return a;
}
fn main() {
    let a = add(10, 20);
}
`
        prog, bag := analyze(t, src)
        requireNoErrors(t, bag)
        // Find main
        var main *Function
        for _, f := range prog.Modules[0].Functions {
                if f.Name == "main" {
                        main = f
                        break
                }
        }
        if main == nil || main.Body == nil || len(main.Body.Stmts) == 0 {
                t.Fatalf("main has no body (main=%v)", main)
        }
        ls, ok := main.Body.Stmts[0].(*LetStmt)
        if !ok {
                t.Fatalf("first stmt is %T, want *LetStmt", main.Body.Stmts[0])
        }
        if ls.Ty == nil || ls.Ty.Kind != TypeI32 {
                t.Fatalf("let type = %v, want i32", ls.Ty)
        }
}
