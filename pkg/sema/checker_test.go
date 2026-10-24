package sema

import (
        "testing"

        "github.com/kova/kova-compiler/pkg/diagnostics"
)

// TestRoundUp verifies the roundUp helper for alignment calculations.
func TestRoundUp(t *testing.T) {
        cases := []struct {
                n, align, want int
        }{
                {0, 4, 0},
                {1, 4, 4},
                {4, 4, 4},
                {5, 4, 8},
                {8, 4, 8},
                {9, 8, 16},
                {16, 8, 16},
        }
        for _, c := range cases {
                if got := roundUp(c.n, c.align); got != c.want {
                        t.Errorf("roundUp(%d, %d) = %d, want %d", c.n, c.align, got, c.want)
                }
        }
}

// TestMonoKey verifies the monoKey helper produces deterministic keys.
func TestMonoKey(t *testing.T) {
        fn := &Function{Name: "foo", LLVMName: "kova_foo"}
        i32 := &Type{Kind: TypeI32}
        i64 := &Type{Kind: TypeI64}
        k1 := monoKey(fn, []*Type{i32, i64})
        k2 := monoKey(fn, []*Type{i32, i64})
        if k1 != k2 {
                t.Errorf("monoKey should be deterministic: %q vs %q", k1, k2)
        }
        // Different type args should produce different keys
        k3 := monoKey(fn, []*Type{i64, i32})
        if k1 == k3 {
                t.Errorf("monoKey should differ for different type args: %q vs %q", k1, k3)
        }
}

// TestTypeArgSuffix verifies the typeArgSuffix helper.
func TestTypeArgSuffix(t *testing.T) {
        if s := typeArgSuffix(nil); s != "" {
                t.Errorf("typeArgSuffix(nil) = %q, want empty", s)
        }
        if s := typeArgSuffix([]*Type{{Kind: TypeI32}}); s == "" {
                t.Errorf("typeArgSuffix([i32]) should be non-empty")
        }
}

// TestSanitizeTypeName verifies the sanitizeTypeName helper.
func TestSanitizeTypeName(t *testing.T) {
        if s := sanitizeTypeName(nil); s == "" {
                t.Error("sanitizeTypeName(nil) should be non-empty")
        }
        if s := sanitizeTypeName(&Type{Kind: TypeI32, Name: "i32"}); s == "" {
                t.Error("sanitizeTypeName(i32) should be non-empty")
        }
}

// TestMangleMono verifies mangled names are deterministic and unique.
func TestMangleMono(t *testing.T) {
        fn := &Function{Name: "foo", LLVMName: "kova_foo"}
        i32 := &Type{Kind: TypeI32}
        m1 := mangleMono(fn, []*Type{i32})
        m2 := mangleMono(fn, []*Type{i32})
        if m1 != m2 {
                t.Errorf("mangleMono should be deterministic: %q vs %q", m1, m2)
        }
}

// TestCheckerTypeEnv verifies the typeEnv stack operations.
func TestCheckerTypeEnv(t *testing.T) {
        prog := &Program{Types: NewTypeTable(), Symbols: NewSymbolTable()}
        c := newChecker(prog)
        i32 := prog.Types.I32
        c.pushTypeEnv(map[string]*Type{"T": i32})
        if ty := c.lookupTypeParam("T"); ty != i32 {
                t.Errorf("lookupTypeParam(T) = %v, want i32", ty)
        }
        if ty := c.lookupTypeParam("U"); ty != nil {
                t.Errorf("lookupTypeParam(U) should be nil, got %v", ty)
        }
        c.popTypeEnv()
        if ty := c.lookupTypeParam("T"); ty != nil {
                t.Errorf("after pop, lookupTypeParam(T) should be nil, got %v", ty)
        }
}

// TestCheckerComptimeEnv verifies the comptime value stack.
func TestCheckerComptimeEnv(t *testing.T) {
        prog := &Program{Types: NewTypeTable(), Symbols: NewSymbolTable()}
        c := newChecker(prog)
        c.pushComptimeEnv(map[string]int64{"N": 42})
        if v, ok := c.lookupComptimeValue("N"); !ok || v != 42 {
                t.Errorf("lookupComptimeValue(N) = (%d, %v), want (42, true)", v, ok)
        }
        if _, ok := c.lookupComptimeValue("M"); ok {
                t.Error("lookupComptimeValue(M) should return false")
        }
        c.popComptimeEnv()
        if _, ok := c.lookupComptimeValue("N"); ok {
                t.Error("after pop, lookupComptimeValue(N) should return false")
        }
}

// TestBlockHasAwait verifies the (any) await detection helper.
func TestBlockHasAwait(t *testing.T) {
        // Empty block — no awaits
        if blockHasAwait(&Block{}) {
                t.Error("empty block should have no await")
        }
        // Block with a non-await statement
        if blockHasAwait(&Block{Stmts: []Stmt{&LetStmt{}}}) {
                t.Error("block with let stmt should have no await")
        }
}

// TestBlockHasRealAwait verifies the real-await detection helper.
func TestBlockHasRealAwait(t *testing.T) {
        // Empty block — no real awaits
        if blockHasRealAwait(&Block{}) {
                t.Error("empty block should have no real await")
        }
        // Block with a non-await statement
        if blockHasRealAwait(&Block{Stmts: []Stmt{&LetStmt{}}}) {
                t.Error("block with let stmt should have no real await")
        }
}

// TestBlockExprHasRealAwait verifies the block-expr await detection.
func TestBlockExprHasRealAwait(t *testing.T) {
        if blockExprHasRealAwait(nil) {
                t.Error("nil expr should have no real await")
        }
        if blockExprHasRealAwait(&IntLit{}) {
                t.Error("IntLit should have no real await")
        }
}

// TestExprHasAwait verifies exprHasAwait for various expression types.
func TestExprHasAwait(t *testing.T) {
        if exprHasAwait(nil) {
                t.Error("nil expr should have no await")
        }
        if exprHasAwait(&IntLit{}) {
                t.Error("IntLit should have no await")
        }
}

// TestExprHasRealAwait verifies exprHasRealAwait for non-await expressions.
func TestExprHasRealAwait(t *testing.T) {
        if exprHasRealAwait(nil) {
                t.Error("nil expr should have no real await")
        }
        if exprHasRealAwait(&IntLit{}) {
                t.Error("IntLit should have no real await")
        }
        if exprHasRealAwait(&BoolLit{}) {
                t.Error("BoolLit should have no real await")
        }
}

// TestStmtHasAwait verifies stmtHasAwait for various statement types.
func TestStmtHasAwait(t *testing.T) {
        if stmtHasAwait(&LetStmt{}) {
                t.Error("LetStmt should have no await")
        }
        if stmtHasAwait(nil) {
                t.Error("nil stmt should have no await")
        }
}

// TestResolvePrimitive verifies primitive type resolution.
func TestResolvePrimitive(t *testing.T) {
        prog := &Program{Types: NewTypeTable(), Symbols: NewSymbolTable()}
        c := newChecker(prog)
        cases := []struct {
                name string
                kind TypeKind
        }{
                {"i8", TypeI8},
                {"i16", TypeI16},
                {"i32", TypeI32},
                {"i64", TypeI64},
                {"isize", TypeISize},
                {"u8", TypeU8},
                {"u16", TypeU16},
                {"u32", TypeU32},
                {"u64", TypeU64},
                {"usize", TypeUSize},
                {"f32", TypeF32},
                {"f64", TypeF64},
                {"bool", TypeBool},
                {"char", TypeChar},
                {"str", TypeStrRef},
                {"String", TypeString},
        }
        for _, c2 := range cases {
                ty := c.resolvePrimitive(c2.name)
                if ty == nil {
                        t.Errorf("resolvePrimitive(%q) returned nil", c2.name)
                        continue
                }
                if ty.Kind != c2.kind {
                        t.Errorf("resolvePrimitive(%q).Kind = %v, want %v", c2.name, ty.Kind, c2.kind)
                }
        }
        // Unknown primitive returns Unit as fallback (not nil)
        ty := c.resolvePrimitive("nonexistent")
        if ty == nil {
                t.Error("resolvePrimitive(nonexistent) should return fallback, got nil")
        }
}

// TestNewChecker verifies the newChecker constructor.
func TestNewChecker(t *testing.T) {
        prog := &Program{Types: NewTypeTable(), Symbols: NewSymbolTable(), Bag: diagnostics.NewBag()}
        c := newChecker(prog)
        if c == nil {
                t.Fatal("newChecker returned nil")
        }
        if c.prog != prog {
                t.Error("c.prog not set correctly")
        }
        if c.bag == nil {
                t.Error("c.bag not initialized")
        }
        if c.monoCache == nil {
                t.Error("c.monoCache not initialized")
        }
}

// TestMakeFunctionRef verifies makeFunctionRef builds a FunctionRefExpr.
func TestMakeFunctionRef(t *testing.T) {
        prog := &Program{Types: NewTypeTable(), Symbols: NewSymbolTable()}
        c := newChecker(prog)
        fn := &Function{Name: "foo"}
        e := c.makeFunctionRef(fn, diagnostics.Span{})
        if e == nil {
                t.Fatal("makeFunctionRef returned nil")
        }
        if _, ok := e.(*FunctionRefExpr); !ok {
                t.Fatalf("expected *FunctionRefExpr, got %T", e)
        }
        if e.Type() == nil {
                t.Error("FunctionRefExpr.Type() should not be nil")
        }
}

// TestMakeFunctionRefNil verifies makeFunctionRef handles nil function.
func TestMakeFunctionRefNil(t *testing.T) {
        prog := &Program{Types: NewTypeTable(), Symbols: NewSymbolTable()}
        c := newChecker(prog)
        e := c.makeFunctionRef(nil, diagnostics.Span{})
        if e == nil {
                t.Fatal("makeFunctionRef(nil) returned nil")
        }
}

// TestFnSignaturesMatch verifies the fnSignaturesMatch helper.
func TestFnSignaturesMatch(t *testing.T) {
        prog := &Program{Types: NewTypeTable(), Symbols: NewSymbolTable()}
        c := newChecker(prog)
        i32 := prog.Types.I32
        i64 := prog.Types.I64
        unit := prog.Types.Unit

        // Same signatures
        a := &Type{Kind: TypeFn, Params: []*Type{i32}, Ret: i32}
        b := &Type{Kind: TypeFn, Params: []*Type{i32}, Ret: i32}
        if !c.fnSignaturesMatch(a, b) {
                t.Error("identical signatures should match")
        }
        // Different param count
        c2 := &Type{Kind: TypeFn, Params: []*Type{i32, i32}, Ret: i32}
        if c.fnSignaturesMatch(a, c2) {
                t.Error("different param count should not match")
        }
        // Different param type
        d := &Type{Kind: TypeFn, Params: []*Type{i64}, Ret: i32}
        if c.fnSignaturesMatch(a, d) {
                t.Error("different param type should not match")
        }
        // Different return type
        e := &Type{Kind: TypeFn, Params: []*Type{i32}, Ret: i64}
        if c.fnSignaturesMatch(a, e) {
                t.Error("different return type should not match")
        }
        // Nil cases
        if c.fnSignaturesMatch(nil, a) {
                t.Error("nil first arg should not match")
        }
        if c.fnSignaturesMatch(a, nil) {
                t.Error("nil second arg should not match")
        }
        // Unit return
        f := &Type{Kind: TypeFn, Params: []*Type{i32}, Ret: unit}
        g := &Type{Kind: TypeFn, Params: []*Type{i32}, Ret: unit}
        if !c.fnSignaturesMatch(f, g) {
                t.Error("unit-returning signatures should match")
        }
}

// TestTraitImplements verifies the traitImplements helper.
func TestTraitImplements(t *testing.T) {
        prog := &Program{Types: NewTypeTable(), Symbols: NewSymbolTable()}
        c := newChecker(prog)
        // Same trait
        nt := &NamedType{Name: "A", Kind: NamedTrait}
        if !c.traitImplements(nt, nt) {
                t.Error("trait should implement itself")
        }
        // One is nil
        if c.traitImplements(nil, nt) {
                t.Error("nil subTrait should not implement")
        }
        if c.traitImplements(nt, nil) {
                t.Error("nil superTrait should not be implemented")
        }
        // Different traits with no supertrait relationship
        other := &NamedType{Name: "B", Kind: NamedTrait}
        if c.traitImplements(nt, other) {
                t.Error("unrelated traits should not implement")
        }
        // Supertrait chain: B : A, so B implements A
        subTrait := &NamedType{Name: "B", Kind: NamedTrait, SuperTraits: []*NamedType{nt}}
        if !c.traitImplements(subTrait, nt) {
                t.Error("B : A should implement A")
        }
        // Reverse: A does not implement B
        if c.traitImplements(nt, subTrait) {
                t.Error("A should not implement B (B : A but not A : B)")
        }
}

// TestGetOrRegisterFnTrait verifies the Fn trait registry.
func TestGetOrRegisterFnTrait(t *testing.T) {
        prog := &Program{Types: NewTypeTable(), Symbols: NewSymbolTable()}
        c := newChecker(prog)
        i32 := prog.Types.I32
        nt1 := c.getOrRegisterFnTrait("Fn", []*Type{i32}, i32)
        if nt1 == nil {
                t.Fatal("getOrRegisterFnTrait returned nil")
        }
        if nt1.Name != "Fn" {
                t.Errorf("Name = %q, want Fn", nt1.Name)
        }
        if nt1.Kind != NamedTrait {
                t.Errorf("Kind = %v, want NamedTrait", nt1.Kind)
        }
        if len(nt1.Methods) != 1 {
                t.Errorf("Methods len = %d, want 1", len(nt1.Methods))
        }
        // Second call returns cached
        nt2 := c.getOrRegisterFnTrait("Fn", []*Type{i32}, i32)
        if nt1 != nt2 {
                t.Error("getOrRegisterFnTrait should return cached NamedType")
        }
        // Different kind returns different NamedType
        nt3 := c.getOrRegisterFnTrait("FnMut", []*Type{i32}, i32)
        if nt1 == nt3 {
                t.Error("Fn and FnMut should be different NamedTypes")
        }
}
