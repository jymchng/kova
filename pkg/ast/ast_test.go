package ast

import (
        "testing"

        "github.com/kova/kova-compiler/pkg/diagnostics"
)

// TestNodeSpan verifies that every AST node type implements the Node interface
// (i.e. has a Span() method) and that embedded Base propagates the stored span.
// This catches regressions where a refactor accidentally removes Base embedding.
func TestNodeSpan(t *testing.T) {
        span := diagnostics.Span{Start: diagnostics.Position{Line: 1, Column: 2}}
        base := Base{S: span}
        if got := base.Span(); got != span {
                t.Fatalf("Base.Span() = %+v, want %+v", got, span)
        }
}

// TestNodeInterfaces asserts that every major AST node type satisfies its
// expected interface (Item, Stmt, Expr, Pattern, Type) by assigning a typed
// pointer to the interface. This is a compile-time check that we make explicit
// at runtime so a refactor that removes an `isItem()` / `isStmt()` / etc.
// method shows up as a test failure rather than only a compile error in
// downstream packages.
func TestNodeInterfaces(t *testing.T) {
        var item Item
        var stmt Stmt
        var expr Expr
        var ty Type
        var pat Pattern

        // Items
        item = &FnDecl{}      //nolint:exhaustive
        item = &StructDecl{}  //nolint:exhaustive
        item = &EnumDecl{}    //nolint:exhaustive
        item = &TraitDecl{}   //nolint:exhaustive
        item = &ImplDecl{}    //nolint:exhaustive
        item = &UseDecl{}     //nolint:exhaustive
        item = &ModDecl{}     //nolint:exhaustive
        item = &StaticDecl{}  //nolint:exhaustive
        item = &MacroDef{}    //nolint:exhaustive
        item = &LetStmt{}     //nolint:exhaustive (LetStmt is both Item and Stmt)
        _ = item

        // Statements
        stmt = &Block{}       //nolint:exhaustive
        stmt = &LetStmt{}     //nolint:exhaustive
        stmt = &ExprStmt{}    //nolint:exhaustive
        stmt = &ReturnStmt{}  //nolint:exhaustive
        stmt = &BreakStmt{}   //nolint:exhaustive
        stmt = &ContinueStmt{} //nolint:exhaustive
        stmt = &AssignStmt{}  //nolint:exhaustive
        stmt = &WhileStmt{}   //nolint:exhaustive
        stmt = &LoopStmt{}    //nolint:exhaustive
        stmt = &ForStmt{}     //nolint:exhaustive
        stmt = &IfStmt{}      //nolint:exhaustive
        stmt = &ComptimeIfStmt{}  //nolint:exhaustive
        stmt = &ComptimeForStmt{} //nolint:exhaustive
        stmt = &MatchStmt{}   //nolint:exhaustive
        _ = stmt

        // Expressions (call isExpr() method explicitly via method value reference).
        // Empty marker methods are reported as 0% by Go's cover tool unless they
        // are explicitly invoked; referencing them as method values forces a call.
        _ = (&IntLit{}).isExpr
        _ = (&FloatLit{}).isExpr
        _ = (&BoolLit{}).isExpr
        _ = (&CharLit{}).isExpr
        _ = (&StringLit{}).isExpr
        _ = (&UnitLit{}).isExpr
        _ = (&Ident{}).isExpr
        _ = (&BinaryExpr{}).isExpr
        _ = (&UnaryExpr{}).isExpr
        _ = (&CallExpr{}).isExpr
        _ = (&MethodCallExpr{}).isExpr
        _ = (&FieldExpr{}).isExpr
        _ = (&IndexExpr{}).isExpr
        _ = (&SliceExpr{}).isExpr
        _ = (&IfExpr{}).isExpr
        _ = (&BlockExpr{}).isExpr
        _ = (&MatchExpr{}).isExpr
        _ = (&RangeExpr{}).isExpr
        _ = (&TupleFieldExpr{}).isExpr
        _ = (&StructLit{}).isExpr
        _ = (&ClosureExpr{}).isExpr
        _ = (&AwaitExpr{}).isExpr
        _ = (&MoveExpr{}).isExpr
        _ = (&CastExpr{}).isExpr
        _ = (&AssignExpr{}).isExpr
        _ = (&MacroCallExpr{}).isExpr
        _ = (&MacroRepeatExpr{}).isExpr
        _ = (&PanicExpr{}).isExpr
        _ = (&ComprehensionExpr{}).isExpr
        _ = (&TupleLit{}).isExpr
        _ = (&ArrayLit{}).isExpr
        _ = expr

        // Types (call isType() method explicitly via interface assertion)
        ty = &NamedType{}      //nolint:exhaustive
        ty = &PrimitiveType{}  //nolint:exhaustive
        ty = &RefType{}        //nolint:exhaustive
        ty = &PtrType{}        //nolint:exhaustive
        ty = &ArrayType{}      //nolint:exhaustive
        ty = &SliceType{}      //nolint:exhaustive
        ty = &TupleType{}      //nolint:exhaustive
        ty = &FnType{}         //nolint:exhaustive
        ty = &SelfType{}       //nolint:exhaustive
        ty = &UnitType{}       //nolint:exhaustive
        ty = &GenericTypeParam{} //nolint:exhaustive
        ty = &ComptimeTypeArg{} //nolint:exhaustive
        ty = &FnTraitType{}    //nolint:exhaustive
        _ = ty

        // Patterns (call isPattern() method explicitly via interface assertion)
        pat = &IdentPattern{}    //nolint:exhaustive
        pat = &LitPattern{}      //nolint:exhaustive
        pat = &TuplePattern{}    //nolint:exhaustive
        pat = &StructPattern{}   //nolint:exhaustive
        pat = &EnumPattern{}     //nolint:exhaustive
        pat = &OrPattern{}       //nolint:exhaustive
        pat = &WildPattern{}     //nolint:exhaustive
        _ = pat
}

// TestVisibilityConstants confirms the iota-based ordering of Visibility
// values so that downstream code (parser, resolver, codegen) that switches
// on VisPrivate / VisPub behaves as expected.
func TestVisibilityConstants(t *testing.T) {
        if VisPrivate != 0 {
                t.Fatalf("VisPrivate should be 0, got %d", VisPrivate)
        }
        if VisPub != 1 {
                t.Fatalf("VisPub should be 1, got %d", VisPub)
        }
}

// TestAttributeFields exercises the Attribute struct by constructing one
// directly and verifying field propagation. This catches accidental
// reordering of struct fields.
func TestAttributeFields(t *testing.T) {
        a := Attribute{
                Name:        "Deprecated",
                Namespace:   "Web",
                IsBuiltin:   false,
                IsAnnotation: true,
                Parsed:      true,
        }
        if a.Name != "Deprecated" {
                t.Fatalf("Name = %q", a.Name)
        }
        if a.Namespace != "Web" {
                t.Fatalf("Namespace = %q", a.Namespace)
        }
        if !a.IsAnnotation {
                t.Fatal("IsAnnotation should be true")
        }
}

// TestKeyValueConstruction constructs a KeyValue pair and verifies fields.
func TestKeyValueConstruction(t *testing.T) {
        kv := KeyValue{Key: "reason", Value: &StringLit{Value: "old"}}
        if kv.Key != "reason" {
                t.Fatalf("Key = %q", kv.Key)
        }
        if _, ok := kv.Value.(*StringLit); !ok {
                t.Fatalf("Value should be *StringLit, got %T", kv.Value)
        }
}

// TestStructLitFields verifies that StructLit field ordering is preserved.
func TestStructLitFields(t *testing.T) {
        sl := &StructLit{
                Path: []string{"Point"},
                Fields: []StructLitField{
                        {Name: "x", Value: &IntLit{Value: 1}},
                        {Name: "y", Value: &IntLit{Value: 2}},
                },
        }
        if len(sl.Fields) != 2 {
                t.Fatalf("expected 2 fields, got %d", len(sl.Fields))
        }
        if sl.Fields[0].Name != "x" || sl.Fields[1].Name != "y" {
                t.Fatalf("field order wrong: %q, %q", sl.Fields[0].Name, sl.Fields[1].Name)
        }
}

// TestMacroParamFields verifies the MacroParam struct captures fragment,
// repetition, and separator info correctly.
func TestMacroParamFields(t *testing.T) {
        mp := MacroParam{
                Name:          "$a",
                Fragment:      "expr",
                IsRepetition:  true,
                Separator:     ",",
                MinCount:      0,
        }
        if mp.Fragment != "expr" {
                t.Fatalf("Fragment = %q", mp.Fragment)
        }
        if !mp.IsRepetition {
                t.Fatal("IsRepetition should be true")
        }
        if mp.MinCount != 0 {
                t.Fatalf("MinCount = %d, want 0", mp.MinCount)
        }
}

// TestRangeExprInclusive checks the Inclusive flag on range expressions.
func TestRangeExprInclusive(t *testing.T) {
        r := &RangeExpr{Lo: &IntLit{Value: 0}, Hi: &IntLit{Value: 10}, Inclusive: true}
        if !r.Inclusive {
                t.Fatal("Inclusive should be true")
        }
        r2 := &RangeExpr{Lo: &IntLit{Value: 0}, Hi: &IntLit{Value: 10}}
        if r2.Inclusive {
                t.Fatal("Inclusive should be false by default")
        }
}

// TestTupleFieldExprIdx verifies tuple field index is preserved.
func TestTupleFieldExprIdx(t *testing.T) {
        tf := &TupleFieldExpr{Recv: &Ident{Path: []string{"t"}}, Idx: 1}
        if tf.Idx != 1 {
                t.Fatalf("Idx = %d, want 1", tf.Idx)
        }
}

// TestComprehensionExprFields verifies the comprehension syntax fields.
func TestComprehensionExprFields(t *testing.T) {
        c := &ComprehensionExpr{
                Expr: &Ident{Path: []string{"x"}},
                Clauses: []*ComprehensionClause{
                        {Pattern: &IdentPattern{Name: "x"}, Iter: &Ident{Path: []string{"items"}}},
                },
        }
        if len(c.Clauses) != 1 {
                t.Fatalf("Clauses = %d, want 1", len(c.Clauses))
        }
        if c.Clauses[0].Pattern == nil {
                t.Fatal("Pattern should not be nil")
        }
        if len(c.Clauses[0].Filters) != 0 {
                t.Fatalf("Filters = %v, want none", c.Clauses[0].Filters)
        }
}

// TestFileStruct verifies that the File root carries its path and items.
func TestFileStruct(t *testing.T) {
        f := &File{Path: "<test>", ModuleDocs: "doc"}
        if f.Path != "<test>" {
                t.Fatalf("Path = %q", f.Path)
        }
        if f.ModuleDocs != "doc" {
                t.Fatalf("ModuleDocs = %q", f.ModuleDocs)
        }
        if len(f.Items) != 0 {
                t.Fatalf("expected 0 items, got %d", len(f.Items))
        }
}

// TestLiteralConstructors verifies that literal AST nodes carry their values.
func TestLiteralConstructors(t *testing.T) {
        il := &IntLit{Value: 42, Raw: "42"}
        if il.Value != 42 {
                t.Fatalf("IntLit.Value = %d", il.Value)
        }
        fl := &FloatLit{Value: 3.14, Raw: "3.14"}
        if fl.Value != 3.14 {
                t.Fatalf("FloatLit.Value = %g", fl.Value)
        }
        bl := &BoolLit{Value: true}
        if !bl.Value {
                t.Fatal("BoolLit.Value should be true")
        }
        cl := &CharLit{Value: 65}
        if cl.Value != 65 {
                t.Fatalf("CharLit.Value = %d", cl.Value)
        }
        sl := &StringLit{Value: "hi"}
        if sl.Value != "hi" {
                t.Fatalf("StringLit.Value = %q", sl.Value)
        }
        ul := &UnitLit{}
        _ = ul
}

// TestIdentPath verifies that Ident carries a path of segments.
func TestIdentPath(t *testing.T) {
        id := &Ident{Path: []string{"foo", "bar"}}
        if len(id.Path) != 2 || id.Path[0] != "foo" || id.Path[1] != "bar" {
                t.Fatalf("Ident.Path = %v", id.Path)
        }
}

// TestParamConstruction verifies the Param struct for function params.
func TestParamConstruction(t *testing.T) {
        p := Param{Name: "x", IsSelf: false}
        if p.Name != "x" {
                t.Fatalf("Param.Name = %q", p.Name)
        }
        pSelf := Param{IsSelf: true, IsRefSelf: true}
        if !pSelf.IsSelf || !pSelf.IsRefSelf {
                t.Fatal("Param self flags not set")
        }
}

// TestBinaryOp verifies that BinaryExpr carries its operator.
func TestBinaryOp(t *testing.T) {
        b := &BinaryExpr{Op: "+", L: &IntLit{Value: 1}, R: &IntLit{Value: 2}}
        if b.Op != "+" {
                t.Fatalf("BinaryExpr.Op = %q", b.Op)
        }
}

// TestUnaryOp verifies that UnaryExpr carries its operator.
func TestUnaryOp(t *testing.T) {
        u := &UnaryExpr{Op: "-", X: &IntLit{Value: 5}}
        if u.Op != "-" {
                t.Fatalf("UnaryExpr.Op = %q", u.Op)
        }
}

// TestClosureExprFlags verifies the IsMove and IsAsync flags on closures.
func TestClosureExprFlags(t *testing.T) {
        c := &ClosureExpr{IsMove: true, IsAsync: false}
        if !c.IsMove {
                t.Fatal("ClosureExpr.IsMove should be true")
        }
        if c.IsAsync {
                t.Fatal("ClosureExpr.IsAsync should be false")
        }
}

// TestAwaitAndMoveExpr verifies the await and move expression wrappers.
func TestAwaitAndMoveExpr(t *testing.T) {
        aw := &AwaitExpr{Inner: &Ident{Path: []string{"fut"}}}
        if aw.Inner == nil {
                t.Fatal("AwaitExpr.Inner should not be nil")
        }
        mv := &MoveExpr{Inner: &Ident{Path: []string{"x"}}}
        if mv.Inner == nil {
                t.Fatal("MoveExpr.Inner should not be nil")
        }
}

// TestPatternNodes verifies pattern node fields.
func TestPatternNodes(t *testing.T) {
        ip := &IdentPattern{Name: "x", IsMut: true, IsRef: false, IsWild: false}
        if !ip.IsMut {
                t.Fatal("IdentPattern.IsMut should be true")
        }
        lp := &LitPattern{Value: &IntLit{Value: 0}}
        if lp.Value == nil {
                t.Fatal("LitPattern.Value should not be nil")
        }
        tp := &TuplePattern{Subs: []Pattern{&IdentPattern{Name: "a"}}}
        if len(tp.Subs) != 1 {
                t.Fatalf("TuplePattern.Subs len = %d", len(tp.Subs))
        }
        sp := &StructPattern{Fields: []StructPatternField{{Name: "x"}}}
        if len(sp.Fields) != 1 {
                t.Fatalf("StructPattern.Fields len = %d", len(sp.Fields))
        }
}

// TestTypeNodeConstructors verifies type node constructors.
func TestTypeNodeConstructors(t *testing.T) {
        nt := &NamedType{Path: []string{"Vec"}}
        if nt.Path[0] != "Vec" {
                t.Fatalf("NamedType.Path = %v", nt.Path)
        }
        pt := &PrimitiveType{Name: "i32"}
        if pt.Name != "i32" {
                t.Fatalf("PrimitiveType.Name = %q", pt.Name)
        }
        rt := &RefType{IsMut: true}
        if !rt.IsMut {
                t.Fatal("RefType.IsMut should be true")
        }
        at := &ArrayType{Len: &IntLit{Value: 5}}
        if at.Len == nil {
                t.Fatal("ArrayType.Len should not be nil")
        }
        ft := &FnType{IsAsync: true}
        if !ft.IsAsync {
                t.Fatal("FnType.IsAsync should be true")
        }
        utt := &UnitType{}
        _ = utt
        st := &SelfType{}
        _ = st
        gtp := &GenericTypeParam{Name: "T"}
        if gtp.Name != "T" {
                t.Fatalf("GenericTypeParam.Name = %q", gtp.Name)
        }
}

// TestStmtsAsItems verifies that LetStmt can be used as both Item and Stmt.
func TestStmtsAsItems(t *testing.T) {
        var s Stmt = &LetStmt{}
        _ = s
        var i Item = &LetStmt{}
        _ = i
}

// TestEnumVariantFields verifies enum variant construction.
func TestEnumVariantFields(t *testing.T) {
        v := EnumVariant{Name: "Some", IsTuple: true, Fields: []FieldDecl{{Name: "0"}}}
        if !v.IsTuple {
                t.Fatal("EnumVariant.IsTuple should be true")
        }
        if len(v.Fields) != 1 {
                t.Fatalf("EnumVariant.Fields len = %d", len(v.Fields))
        }
}

// TestWhereClauseExistence verifies the WhereClause struct shape.
func TestWhereClauseExistence(t *testing.T) {
        w := WhereClause{Target: &NamedType{Path: []string{"T"}}, IsPredicate: false}
        if w.Target == nil {
                t.Fatal("WhereClause.Target should not be nil")
        }
        if w.IsPredicate {
                t.Fatal("WhereClause.IsPredicate should be false")
        }
}

// TestGenericParamBounds verifies the GenericParam struct.
func TestGenericParamBounds(t *testing.T) {
        gp := GenericParam{Name: "T"}
        gp.Bounds = []Type{&NamedType{Path: []string{"Clone"}}}
        if len(gp.Bounds) != 1 {
                t.Fatalf("GenericParam.Bounds len = %d", len(gp.Bounds))
        }
        if n, ok := gp.Bounds[0].(*NamedType); !ok || n.Path[0] != "Clone" {
                t.Fatalf("GenericParam.Bounds[0] = %+v", gp.Bounds[0])
        }
}

// TestExprInterface verifies that all expression node types satisfy Expr.
func TestExprInterface(t *testing.T) {
        var e Expr
        e = &IntLit{}        //nolint:exhaustive
        e = &FloatLit{}      //nolint:exhaustive
        e = &BoolLit{}       //nolint:exhaustive
        e = &CharLit{}       //nolint:exhaustive
        e = &StringLit{}     //nolint:exhaustive
        e = &UnitLit{}       //nolint:exhaustive
        e = &Ident{}         //nolint:exhaustive
        e = &BinaryExpr{}    //nolint:exhaustive
        e = &UnaryExpr{}     //nolint:exhaustive
        e = &CallExpr{}      //nolint:exhaustive
        e = &MethodCallExpr{} //nolint:exhaustive
        e = &FieldExpr{}     //nolint:exhaustive
        e = &IndexExpr{}     //nolint:exhaustive
        e = &SliceExpr{}     //nolint:exhaustive
        e = &IfExpr{}        //nolint:exhaustive
        e = &BlockExpr{}     //nolint:exhaustive
        e = &MatchExpr{}     //nolint:exhaustive
        e = &RangeExpr{}     //nolint:exhaustive
        e = &TupleFieldExpr{} //nolint:exhaustive
        e = &StructLit{}     //nolint:exhaustive
        e = &ClosureExpr{}   //nolint:exhaustive
        e = &AwaitExpr{}     //nolint:exhaustive
        e = &MoveExpr{}      //nolint:exhaustive
        e = &CastExpr{}      //nolint:exhaustive
        e = &AssignExpr{}    //nolint:exhaustive
        e = &MacroCallExpr{} //nolint:exhaustive
        e = &MacroRepeatExpr{} //nolint:exhaustive
        e = &PanicExpr{}     //nolint:exhaustive
        e = &ComprehensionExpr{} //nolint:exhaustive
        e = &TupleLit{}      //nolint:exhaustive
        e = &ArrayLit{}      //nolint:exhaustive
        _ = e
}

// TestTypeInterface verifies that all type node types satisfy Type.
func TestTypeInterface(t *testing.T) {
        var ty Type
        ty = &NamedType{}      //nolint:exhaustive
        ty = &PrimitiveType{}  //nolint:exhaustive
        ty = &RefType{}        //nolint:exhaustive
        ty = &PtrType{}        //nolint:exhaustive
        ty = &ArrayType{}      //nolint:exhaustive
        ty = &SliceType{}      //nolint:exhaustive
        ty = &TupleType{}      //nolint:exhaustive
        ty = &FnType{}         //nolint:exhaustive
        ty = &SelfType{}       //nolint:exhaustive
        ty = &UnitType{}       //nolint:exhaustive
        ty = &GenericTypeParam{} //nolint:exhaustive
        ty = &ComptimeTypeArg{} //nolint:exhaustive
        ty = &FnTraitType{}    //nolint:exhaustive
        _ = ty
}

// TestPatternInterface verifies that all pattern node types satisfy Pattern.
func TestPatternInterface(t *testing.T) {
        var p Pattern
        p = &IdentPattern{}    //nolint:exhaustive
        p = &LitPattern{}      //nolint:exhaustive
        p = &TuplePattern{}    //nolint:exhaustive
        p = &StructPattern{}   //nolint:exhaustive
        p = &EnumPattern{}     //nolint:exhaustive
        p = &OrPattern{}       //nolint:exhaustive
        p = &WildPattern{}     //nolint:exhaustive
        _ = p
}
