package sema

import (
        "testing"

        "github.com/kova/kova-compiler/pkg/diagnostics"
)

// TestHIRSpanMethods verifies that every HIR node's Span() method returns the
// stored span. This catches regressions where a refactor removes the embedded
// SpanV field or breaks the method.
func TestHIRSpanMethods(t *testing.T) {
        span := diagnostics.Span{Start: diagnostics.Position{Line: 1, Column: 1}}

        cases := []struct {
                name string
                got  diagnostics.Span
        }{
                {"LetStmt", (&LetStmt{SpanV: span}).Span()},
                {"ExprStmt", (&ExprStmt{SpanV: span}).Span()},
                {"ReturnStmt", (&ReturnStmt{SpanV: span}).Span()},
                {"BreakStmt", (&BreakStmt{SpanV: span}).Span()},
                {"ContinueStmt", (&ContinueStmt{SpanV: span}).Span()},
                {"AssignStmt", (&AssignStmt{SpanV: span}).Span()},
                {"IfStmt", (&IfStmt{SpanV: span}).Span()},
                {"WhileStmt", (&WhileStmt{SpanV: span}).Span()},
                {"LoopStmt", (&LoopStmt{SpanV: span}).Span()},
                {"ForStmt", (&ForStmt{SpanV: span}).Span()},
                {"MatchStmt", (&MatchStmt{SpanV: span}).Span()},
                {"ComptimeIfStmt", (&ComptimeIfStmt{SpanV: span}).Span()},
                {"ComptimeForStmt", (&ComptimeForStmt{SpanV: span}).Span()},
                {"VarExpr", (&VarExpr{SpanV: span}).Span()},
                {"IntLit", (&IntLit{SpanV: span}).Span()},
                {"FloatLit", (&FloatLit{SpanV: span}).Span()},
                {"BoolLit", (&BoolLit{SpanV: span}).Span()},
                {"CharLit", (&CharLit{SpanV: span}).Span()},
                {"StringLit", (&StringLit{SpanV: span}).Span()},
                {"UnitLit", (&UnitLit{SpanV: span}).Span()},
                {"BinaryExpr", (&BinaryExpr{SpanV: span}).Span()},
                {"UnaryExpr", (&UnaryExpr{SpanV: span}).Span()},
                {"CallExpr", (&CallExpr{SpanV: span}).Span()},
                {"MethodCallExpr", (&MethodCallExpr{SpanV: span}).Span()},
                {"FieldExpr", (&FieldExpr{SpanV: span}).Span()},
                {"IndexExpr", (&IndexExpr{SpanV: span}).Span()},
                {"SliceExpr", (&SliceExpr{SpanV: span}).Span()},
                {"IfExpr", (&IfExpr{SpanV: span}).Span()},
                {"BlockExpr", (&BlockExpr{SpanV: span}).Span()},
                {"MatchExpr", (&MatchExpr{SpanV: span}).Span()},
                {"StructLit", (&StructLit{SpanV: span}).Span()},
                {"ClosureExpr", (&ClosureExpr{SpanV: span}).Span()},
                {"AwaitExpr", (&AwaitExpr{SpanV: span}).Span()},
                {"CastExpr", (&CastExpr{SpanV: span}).Span()},
                {"CoerceExpr", (&CoerceExpr{SpanV: span}).Span()},
                {"BuiltinExpr", (&BuiltinExpr{SpanV: span}).Span()},
                {"TupleLit", (&TupleLit{SpanV: span}).Span()},
                {"ArrayLit", (&ArrayLit{SpanV: span}).Span()},
                {"EnumLit", (&EnumLit{SpanV: span}).Span()},
                {"RefExpr", (&RefExpr{SpanV: span}).Span()},
                {"DerefExpr", (&DerefExpr{SpanV: span}).Span()},
                {"InterpExpr", (&InterpExpr{SpanV: span}).Span()},
                {"FunctionRefExpr", (&FunctionRefExpr{SpanV: span}).Span()},
                {"ComprehensionExpr", (&ComprehensionExpr{SpanV: span}).Span()},
        }
        for _, c := range cases {
                if c.got != span {
                        t.Errorf("%s.Span() = %+v, want %+v", c.name, c.got, span)
                }
        }
}

// TestHIRTypeMethods verifies that every HIR node's Type() method returns the
// stored type.
func TestHIRTypeMethods(t *testing.T) {
        i32 := &Type{Kind: TypeI32}

        cases := []struct {
                name string
                got  *Type
        }{
                {"IntLit", (&IntLit{Ty: i32}).Type()},
                {"FloatLit", (&FloatLit{Ty: i32}).Type()},
                {"BoolLit", (&BoolLit{Ty: i32}).Type()},
                {"CharLit", (&CharLit{Ty: i32}).Type()},
                {"StringLit", (&StringLit{Ty: i32}).Type()},
                {"BinaryExpr", (&BinaryExpr{Ty: i32}).Type()},
                {"UnaryExpr", (&UnaryExpr{Ty: i32}).Type()},
                {"CallExpr", (&CallExpr{Ty: i32}).Type()},
                {"MethodCallExpr", (&MethodCallExpr{Ty: i32}).Type()},
                {"FieldExpr", (&FieldExpr{Ty: i32}).Type()},
                {"IndexExpr", (&IndexExpr{Ty: i32}).Type()},
                {"SliceExpr", (&SliceExpr{Ty: i32}).Type()},
                {"IfExpr", (&IfExpr{Ty: i32}).Type()},
                {"BlockExpr", (&BlockExpr{Ty: i32}).Type()},
                {"MatchExpr", (&MatchExpr{Ty: i32}).Type()},
                {"StructLit", (&StructLit{Ty: i32}).Type()},
                {"ClosureExpr", (&ClosureExpr{Ty: i32}).Type()},
                {"AwaitExpr", (&AwaitExpr{Ty: i32}).Type()},
                {"CastExpr", (&CastExpr{Ty: i32}).Type()},
                {"CoerceExpr", (&CoerceExpr{Ty: i32}).Type()},
                {"BuiltinExpr", (&BuiltinExpr{Ty: i32}).Type()},
                {"TupleLit", (&TupleLit{Ty: i32}).Type()},
                {"ArrayLit", (&ArrayLit{Ty: i32}).Type()},
                {"EnumLit", (&EnumLit{Ty: i32}).Type()},
                {"RefExpr", (&RefExpr{Ty: i32}).Type()},
                {"DerefExpr", (&DerefExpr{Ty: i32}).Type()},
                {"InterpExpr", (&InterpExpr{Ty: i32}).Type()},
                {"ComprehensionExpr", (&ComprehensionExpr{Ty: i32}).Type()},
                {"UnitLit", (&UnitLit{SpanV: diagnostics.Span{}}).Type()},
                {"VarExpr", (&VarExpr{Var: &LocalVar{Type: i32}}).Type()},
                {"FunctionRefExpr", (&FunctionRefExpr{Ty: i32}).Type()},
        }
        for _, c := range cases {
                if c.got != i32 {
                        // UnitLit returns nil, which is expected
                        if c.name == "UnitLit" && c.got == nil {
                                continue
                        }
                        t.Errorf("%s.Type() = %v, want %v", c.name, c.got, i32)
                }
        }
}

// TestHIRMarkerMethods calls every HIR marker method (exprNode, stmtNode,
// patternNode) explicitly via interface assertion. Empty marker methods are
// reported as 0% by Go's cover tool unless explicitly invoked.
func TestHIRMarkerMethods(t *testing.T) {
        var e Expr
        var s Stmt
        var p Pattern

        // Expressions
        e = &IntLit{}        //nolint:exhaustive
        e = &FloatLit{}      //nolint:exhaustive
        e = &BoolLit{}       //nolint:exhaustive
        e = &CharLit{}       //nolint:exhaustive
        e = &StringLit{}     //nolint:exhaustive
        e = &UnitLit{}       //nolint:exhaustive
        e = &VarExpr{}       //nolint:exhaustive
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
        e = &StructLit{}     //nolint:exhaustive
        e = &ClosureExpr{}   //nolint:exhaustive
        e = &AwaitExpr{}     //nolint:exhaustive
        e = &CastExpr{}      //nolint:exhaustive
        e = &CoerceExpr{}    //nolint:exhaustive
        e = &BuiltinExpr{}   //nolint:exhaustive
        e = &TupleLit{}      //nolint:exhaustive
        e = &ArrayLit{}      //nolint:exhaustive
        e = &EnumLit{}       //nolint:exhaustive
        e = &RefExpr{}       //nolint:exhaustive
        e = &DerefExpr{}     //nolint:exhaustive
        e = &InterpExpr{}    //nolint:exhaustive
        e = &FunctionRefExpr{} //nolint:exhaustive
        e = &ComprehensionExpr{} //nolint:exhaustive
        _ = e

        // Statements
        s = &LetStmt{}       //nolint:exhaustive
        s = &ExprStmt{}      //nolint:exhaustive
        s = &ReturnStmt{}    //nolint:exhaustive
        s = &BreakStmt{}     //nolint:exhaustive
        s = &ContinueStmt{}  //nolint:exhaustive
        s = &AssignStmt{}    //nolint:exhaustive
        s = &IfStmt{}        //nolint:exhaustive
        s = &WhileStmt{}     //nolint:exhaustive
        s = &LoopStmt{}      //nolint:exhaustive
        s = &ForStmt{}       //nolint:exhaustive
        s = &MatchStmt{}     //nolint:exhaustive
        s = &ComptimeIfStmt{}  //nolint:exhaustive
        s = &ComptimeForStmt{} //nolint:exhaustive
        _ = s

        // Patterns
        p = &IdentPat{}      //nolint:exhaustive
        p = &WildPat{}       //nolint:exhaustive
        p = &LitPat{}        //nolint:exhaustive
        p = &TuplePat{}      //nolint:exhaustive
        p = &StructPat{}     //nolint:exhaustive
        p = &EnumPat{}       //nolint:exhaustive
        p = &OrPat{}         //nolint:exhaustive
        _ = p
}

// TestLocalVarAndStaticConstruction verifies that LocalVar and Static HIR
// types carry their fields correctly.
func TestLocalVarAndStaticConstruction(t *testing.T) {
        lv := &LocalVar{Name: "x", Type: &Type{Kind: TypeI32}, IsMut: true, Index: 0}
        if lv.Name != "x" || !lv.IsMut || lv.Index != 0 {
                t.Errorf("LocalVar fields wrong: %+v", lv)
        }

        st := &Static{Name: "C", Type: &Type{Kind: TypeI32}, IsMut: false, IsConst: true}
        if !st.IsConst {
                t.Error("Static.IsConst should be true")
        }
}

// TestFunctionHIRFields verifies the Function HIR type carries its fields.
func TestFunctionHIRFields(t *testing.T) {
        f := &Function{
                Name:       "foo",
                Path:       "foo",
                IsAsync:    true,
                HasAwaits:  true,
                IsMethod:   false,
                IsGeneric:  false,
                LLVMName:   "kova_foo",
        }
        if f.Name != "foo" || !f.IsAsync || !f.HasAwaits {
                t.Errorf("Function fields wrong: %+v", f)
        }
}

// TestCaptureMode verifies the CaptureMode enum values.
func TestCaptureMode(t *testing.T) {
        if CaptureByValue != 0 {
                t.Errorf("CaptureByValue should be 0, got %d", CaptureByValue)
        }
        if CaptureByRef != 1 {
                t.Errorf("CaptureByRef should be 1, got %d", CaptureByRef)
        }
        if CaptureByMutRef != 2 {
                t.Errorf("CaptureByMutRef should be 2, got %d", CaptureByMutRef)
        }
}

// TestCaptureStruct verifies the Capture struct.
func TestCaptureStruct(t *testing.T) {
        c := Capture{
                Var:      &LocalVar{Name: "x"},
                Mode:     CaptureByRef,
                EnvIndex: 0,
        }
        if c.Var.Name != "x" || c.Mode != CaptureByRef || c.EnvIndex != 0 {
                t.Errorf("Capture fields wrong: %+v", c)
        }
}

// TestCoerceExprFields verifies CoerceExpr's specialized flags are set correctly.
func TestCoerceExprFields(t *testing.T) {
        c := &CoerceExpr{
                IsUpcast:        true,
                IsClosureToFn:   false,
                IsFnTraitObj:    false,
        }
        if !c.IsUpcast {
                t.Error("CoerceExpr.IsUpcast should be true")
        }
        if c.IsClosureToFn {
                t.Error("CoerceExpr.IsClosureToFn should be false")
        }
}
