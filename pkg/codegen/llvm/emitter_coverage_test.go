package llvm

import (
	"strings"
	"testing"

	"github.com/kova/kova-compiler/pkg/ast"
	"github.com/kova/kova-compiler/pkg/sema"
)

func TestIsBoolConst(t *testing.T) {
	e := New(&sema.Program{})
	// isBoolConst always returns false in the current implementation.
	if e.isBoolConst(nil) {
		t.Error("isBoolConst should return false")
	}
	if e.isBoolConst(&sema.BoolLit{Val: true, Ty: &sema.Type{Kind: sema.TypeBool}}) {
		t.Error("isBoolConst should return false for BoolLit")
	}
}

func TestMethodFnType(t *testing.T) {
	e := New(&sema.Program{Types: sema.NewTypeTable()})
	i32 := e.prog.Types.I32
	fn := &sema.Function{
		Name:    "foo",
		Params:  []*sema.LocalVar{{Name: "x", Type: i32}},
		RetType: i32,
	}
	nt := &sema.NamedType{Name: "MyStruct", Kind: sema.NamedStruct}
	result := e.methodFnType(fn, nt)
	if result == "" {
		t.Error("methodFnType should return non-empty string")
	}
	if result != "i32 (i8*, i32)*" {
		t.Errorf("methodFnType = %q, want %q", result, "i32 (i8*, i32)*")
	}
}

func TestMethodFnTypeVoidReturn(t *testing.T) {
	e := New(&sema.Program{Types: sema.NewTypeTable()})
	fn := &sema.Function{
		Name:    "foo",
		Params:  []*sema.LocalVar{},
		RetType: e.prog.Types.Unit,
	}
	nt := &sema.NamedType{Name: "MyStruct", Kind: sema.NamedStruct}
	result := e.methodFnType(fn, nt)
	if result == "" {
		t.Error("methodFnType should return non-empty string")
	}
	if result != "void (i8*)*" {
		t.Errorf("methodFnType = %q, want %q", result, "void (i8*)*")
	}
}

func TestNamedType(t *testing.T) {
	e := New(&sema.Program{})
	// nil input
	if ty := e.namedType(nil); ty != nil {
		t.Error("namedType(nil) should return nil")
	}
	// Non-nil input
	nt := &sema.NamedType{Name: "Foo", Path: "Foo", Kind: sema.NamedStruct}
	ty := e.namedType(nt)
	if ty == nil {
		t.Fatal("namedType returned nil for non-nil input")
	}
	if ty.Kind != sema.TypeStruct {
		t.Errorf("Kind = %v, want TypeStruct", ty.Kind)
	}
	if ty.Name != "Foo" {
		t.Errorf("Name = %q, want %q", ty.Name, "Foo")
	}
}

func TestEmitVtableWrapper(t *testing.T) {
	e := New(&sema.Program{Types: sema.NewTypeTable()})
	i32 := e.prog.Types.I32
	fn := &sema.Function{
		Name:     "sound",
		LLVMName: "kova___Dog_sound",
		Params:   []*sema.LocalVar{},
		RetType:  i32,
	}
	nt := &sema.NamedType{Name: "Dog", Kind: sema.NamedStruct}
	wrapperName := e.emitVtableWrapper(fn, nt, fn)
	if wrapperName == "" {
		t.Error("emitVtableWrapper should return non-empty name")
	}
}

func TestCountAwaits(t *testing.T) {
	// countAwaits counts await expressions in a block
	// Empty block
	if n := countAwaits(&sema.Block{}); n != 0 {
		t.Errorf("countAwaits(empty) = %d, want 0", n)
	}
}

func TestCountAwaitsStmt(t *testing.T) {
	// countAwaitsStmt counts await expressions in a statement
	if n := countAwaitsStmt(&sema.LetStmt{}); n != 0 {
		t.Errorf("countAwaitsStmt(LetStmt) = %d, want 0", n)
	}
	if n := countAwaitsStmt(nil); n != 0 {
		t.Errorf("countAwaitsStmt(nil) = %d, want 0", n)
	}
}

func TestCountAwaitsExpr(t *testing.T) {
	// countAwaitsExpr counts await expressions in an expression
	if n := countAwaitsExpr(nil); n != 0 {
		t.Errorf("countAwaitsExpr(nil) = %d, want 0", n)
	}
	if n := countAwaitsExpr(&sema.IntLit{}); n != 0 {
		t.Errorf("countAwaitsExpr(IntLit) = %d, want 0", n)
	}
}

func TestLLVMTypeAllPrimitives(t *testing.T) {
	e := New(&sema.Program{Types: sema.NewTypeTable()})
	tt := e.prog.Types
	cases := []struct {
		name string
		ty   *sema.Type
		want string
	}{
		{"unit", tt.Unit, "{}"},
		{"bool", tt.Bool, "i1"},
		{"i8", tt.I8, "i8"},
		{"i16", tt.I16, "i16"},
		{"i32", tt.I32, "i32"},
		{"i64", tt.I64, "i64"},
		{"isize", tt.ISize, "i64"},
		{"u8", tt.U8, "i8"},
		{"u16", tt.U16, "i16"},
		{"u32", tt.U32, "i32"},
		{"u64", tt.U64, "i64"},
		{"usize", tt.USize, "i64"},
		{"f16", tt.F16, "half"},
		{"f32", tt.F32, "float"},
		{"f64", tt.F64, "double"},
		{"char", tt.Char, "i32"},
		{"str", tt.Str, "{ i8*, i64 }"},
		{"String", tt.String, "{ i8*, i64, i64 }"},
	}
	for _, c := range cases {
		got := e.llvmType(c.ty)
		if got != c.want {
			t.Errorf("llvmType(%s) = %q, want %q", c.name, got, c.want)
		}
	}
}

func TestLLVMTypeRef(t *testing.T) {
	e := New(&sema.Program{Types: sema.NewTypeTable()})
	i32 := e.prog.Types.I32
	refTy := &sema.Type{Kind: sema.TypeRef, Elem: i32, Size: 8, Align: 8}
	got := e.llvmType(refTy)
	if got != "i32*" {
		t.Errorf("llvmType(&i32) = %q, want %q", got, "i32*")
	}
}

func TestLLVMTypePtr(t *testing.T) {
	e := New(&sema.Program{Types: sema.NewTypeTable()})
	i32 := e.prog.Types.I32
	ptrTy := &sema.Type{Kind: sema.TypePtr, Elem: i32, Size: 8, Align: 8}
	got := e.llvmType(ptrTy)
	if got != "i32*" {
		t.Errorf("llvmType(*i32) = %q, want %q", got, "i32*")
	}
}

func TestLLVMTypeArray(t *testing.T) {
	e := New(&sema.Program{Types: sema.NewTypeTable()})
	arrTy := &sema.Type{Kind: sema.TypeArray, Elem: e.prog.Types.I32, Len: 5, Size: 20, Align: 4}
	got := e.llvmType(arrTy)
	if got != "[5 x i32]" {
		t.Errorf("llvmType([i32; 5]) = %q, want %q", got, "[5 x i32]")
	}
}

func TestLLVMTypeTuple(t *testing.T) {
	e := New(&sema.Program{Types: sema.NewTypeTable()})
	tupTy := &sema.Type{
		Kind:   sema.TypeTuple,
		Fields: []sema.Field{{Name: "0", Type: e.prog.Types.I32}, {Name: "1", Type: e.prog.Types.Bool}},
		Size:   8, Align: 4,
	}
	got := e.llvmType(tupTy)
	if got != "{i32, i1}" {
		t.Errorf("llvmType((i32, bool)) = %q, want %q", got, "{i32, i1}")
	}
}

func TestLLVMTypeFn(t *testing.T) {
	e := New(&sema.Program{Types: sema.NewTypeTable()})
	fnTy := &sema.Type{
		Kind:   sema.TypeFn,
		Params: []*sema.Type{e.prog.Types.I32},
		Ret:    e.prog.Types.I32,
		Size:   8, Align: 8,
	}
	got := e.llvmType(fnTy)
	if got != "i32 (i32)*" {
		t.Errorf("llvmType(fn(i32)->i32) = %q, want %q", got, "i32 (i32)*")
	}
}

func TestLLVMTypeClosure(t *testing.T) {
	e := New(&sema.Program{Types: sema.NewTypeTable()})
	clTy := &sema.Type{
		Kind:   sema.TypeClosure,
		Params: []*sema.Type{e.prog.Types.I32},
		Ret:    e.prog.Types.I32,
		Size:   16, Align: 8,
	}
	got := e.llvmType(clTy)
	if got != "{ i8*, i8* }" {
		t.Errorf("llvmType(TypeClosure) = %q, want %q", got, "{ i8*, i8* }")
	}
}

func TestLLVMTypeTraitObj(t *testing.T) {
	e := New(&sema.Program{Types: sema.NewTypeTable()})
	toTy := &sema.Type{Kind: sema.TypeTraitObj, Size: 16, Align: 8}
	got := e.llvmType(toTy)
	if got != "{ i8*, i8* }" {
		t.Errorf("llvmType(TypeTraitObj) = %q, want %q", got, "{ i8*, i8* }")
	}
}

func TestLLVMTypeFuture(t *testing.T) {
	e := New(&sema.Program{Types: sema.NewTypeTable()})
	futTy := &sema.Type{
		Kind:   sema.TypeFuture,
		Output: e.prog.Types.I32,
		Size:   16, Align: 8,
	}
	got := e.llvmType(futTy)
	if got != "{ i8* (i8*, i32*)*, i8* }" {
		t.Errorf("llvmType(Future<i32>) = %q, want %q", got, "{ i8* (i8*, i32*)*, i8* }")
	}
}

func TestLLVMTypeVec(t *testing.T) {
	e := New(&sema.Program{Types: sema.NewTypeTable()})
	vecTy := &sema.Type{Kind: sema.TypeVec, Elem: e.prog.Types.I32, Size: 24, Align: 8}
	got := e.llvmType(vecTy)
	if got != "{ i8*, i64, i64 }" {
		t.Errorf("llvmType(Vec<i32>) = %q, want %q", got, "{ i8*, i64, i64 }")
	}
}

func TestCoerceSameType(t *testing.T) {
	e := New(&sema.Program{Types: sema.NewTypeTable()})
	i32 := e.prog.Types.I32
	// Same type — no coercion needed
	if got := e.coerce("42", i32, i32); got != "42" {
		t.Errorf("coerce(i32, i32) = %q, want %q", got, "42")
	}
}

func TestCoerceNilTypes(t *testing.T) {
	e := New(&sema.Program{})
	// nil types — should return the value unchanged
	if got := e.coerce("42", nil, nil); got != "42" {
		t.Errorf("coerce(nil, nil) = %q, want %q", got, "42")
	}
}

func TestVtableName(t *testing.T) {
	e := New(&sema.Program{})
	trait := &sema.NamedType{Name: "Animal", Kind: sema.NamedTrait}
	concrete := &sema.Type{Kind: sema.TypeStruct, Named: &sema.NamedType{Name: "Dog"}}
	name := e.vtableName(trait, concrete)
	if name == "" {
		t.Error("vtableName should return non-empty")
	}
	if !contains(name, "vtable_Animal_Dog") {
		t.Errorf("vtableName = %q, want to contain %q", name, "vtable_Animal_Dog")
	}
}

func contains(s, substr string) bool {
	for i := 0; i+len(substr) <= len(s); i++ {
		if s[i:i+len(substr)] == substr {
			return true
		}
	}
	return false
}

// TestVtableWrapperReceiverShape pins the receiver argument a vtable wrapper
// passes to the impl method.
//
// A method declared `self` receives the value, so the wrapper loads the struct
// out of the data pointer. One declared `&self` / `&mut self` receives the
// *address*, and the data pointer the vtable hands the wrapper already is that
// address - it must be forwarded as is. Loading for a reference receiver put a
// field value where the callee dereferences a pointer: `dyn Shape` with
// `fn area(&self) -> i32` type-checked, the call site was right, and the binary
// died with SIGSEGV inside the wrapper while the static call to the same method
// printed the right answer. Nothing asserted this, which is why it survived a
// whole verification pass.
func TestVtableWrapperReceiverShape(t *testing.T) {
	wrapperFor := func(t *testing.T, receiver *sema.LocalVar) string {
		t.Helper()
		prog := &sema.Program{Types: sema.NewTypeTable()}
		i32 := prog.Types.I32
		nt := &sema.NamedType{Name: "Rect", Kind: sema.NamedStruct}
		// The wrapper derives the receiver's LLVM type from the struct decl, so
		// the program needs one: `struct Rect { w: i32, h: i32 }`.
		prog.Modules = append(prog.Modules, &sema.Module{
			Structs: []*sema.Struct{{
				Named: nt,
				Decl: &ast.StructDecl{Fields: []ast.FieldDecl{
					{Name: "w", Type: &ast.PrimitiveType{Name: "i32"}},
					{Name: "h", Type: &ast.PrimitiveType{Name: "i32"}},
				}},
			}},
		})
		fn := &sema.Function{
			Name:     "area",
			LLVMName: "kova___Rect_area_Shape",
			Receiver: receiver,
			RetType:  i32,
		}
		e := New(prog)
		e.emitVtableWrapper(fn, nt, fn)
		return e.out.String()
	}

	valueSelf := &sema.LocalVar{Name: "self", Type: &sema.Type{Kind: sema.TypeStruct, Named: &sema.NamedType{Name: "Rect"}}}
	refSelf := &sema.LocalVar{Name: "self", Type: &sema.Type{
		Kind: sema.TypeRef, Elem: valueSelf.Type, Size: 8, Align: 8,
	}}
	mutRefSelf := &sema.LocalVar{Name: "self", IsMut: true, Type: &sema.Type{
		Kind: sema.TypeRef, Elem: valueSelf.Type, Size: 8, Align: 8, IsMut: true,
	}}

	t.Run("self loads the value", func(t *testing.T) {
		ir := wrapperFor(t, valueSelf)
		if !strings.Contains(ir, "%w.val = load {i32, i32}, {i32, i32}* %w.cast") {
			t.Errorf("a `self` receiver must be loaded from the data pointer, got:\n%s", ir)
		}
		if !strings.Contains(ir, "call i32 @kova___Rect_area_Shape({i32, i32} %w.val)") {
			t.Errorf("a `self` receiver must be passed by value, got:\n%s", ir)
		}
	})

	for _, tc := range []struct {
		name string
		recv *sema.LocalVar
	}{
		{"shared reference", refSelf},
		{"mutable reference", mutRefSelf},
	} {
		t.Run(tc.name+" forwards the address", func(t *testing.T) {
			ir := wrapperFor(t, tc.recv)
			if strings.Contains(ir, "load {i32, i32},") {
				t.Errorf("a reference receiver must not be loaded out of the data pointer, got:\n%s", ir)
			}
			if !strings.Contains(ir, "%w.cast = bitcast i8* %data to {i32, i32}*") {
				t.Errorf("the wrapper must still cast the data pointer, got:\n%s", ir)
			}
			if !strings.Contains(ir, "call i32 @kova___Rect_area_Shape({i32, i32}* %w.cast)") {
				t.Errorf("a reference receiver must be passed as the address, got:\n%s", ir)
			}
		})
	}
}
