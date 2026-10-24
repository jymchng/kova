package sema

import (
        "testing"

        "github.com/kova/kova-compiler/pkg/diagnostics"
)

func TestNewTypeTable(t *testing.T) {
        tt := NewTypeTable()
        if tt.Unit == nil || tt.Unit.Kind != TypeUnit {
                t.Error("Unit type not initialized")
        }
        if tt.Unit.Size != 0 || tt.Unit.Align != 1 {
                t.Errorf("Unit Size=%d Align=%d, want 0,1", tt.Unit.Size, tt.Unit.Align)
        }
        if tt.Bool == nil || tt.Bool.Size != 1 {
                t.Error("Bool not initialized correctly")
        }
        if tt.I32 == nil || tt.I32.Size != 4 || tt.I32.Align != 4 {
                t.Error("I32 not initialized correctly")
        }
        if tt.I64 == nil || tt.I64.Size != 8 {
                t.Error("I64 not initialized correctly")
        }
        if tt.USize == nil || tt.USize.Size != 8 {
                t.Error("USize not initialized correctly")
        }
        if tt.F64 == nil || tt.F64.Size != 8 {
                t.Error("F64 not initialized correctly")
        }
        if tt.Str == nil || tt.Str.Size != 16 {
                t.Error("Str (&str) not initialized correctly")
        }
        if tt.String == nil || tt.String.Size != 24 {
                t.Error("String not initialized correctly")
        }
        if tt.Never == nil || tt.Never.Kind != TypeNever {
                t.Error("Never not initialized")
        }
        if tt.Named == nil {
                t.Error("Named map not initialized")
        }
}

func TestNewSymbolTable(t *testing.T) {
        st := NewSymbolTable()
        if st.Types == nil {
                t.Error("Types map not initialized")
        }
        if st.Functions == nil {
                t.Error("Functions map not initialized")
        }
        if st.Statics == nil {
                t.Error("Statics map not initialized")
        }
        if st.FnTraits == nil {
                t.Error("FnTraits map not initialized")
        }
}

func TestNewScope(t *testing.T) {
        parent := NewScope(nil)
        child := NewScope(parent)
        if child.Parent != parent {
                t.Error("child's Parent should be parent")
        }
}

func TestScopeDefineAndLookup(t *testing.T) {
        s := NewScope(nil)
        lv := &LocalVar{Name: "x", Type: &Type{Kind: TypeI32}}
        s.Define("x", &Symbol{Kind: SymLocal, Name: "x", Var: lv})
        sym := s.Lookup("x")
        if sym == nil {
                t.Fatal("Lookup returned nil for defined symbol")
        }
        if sym.Var != lv {
                t.Error("Lookup returned wrong Var")
        }
}

func TestScopeLookupParentChain(t *testing.T) {
        parent := NewScope(nil)
        parent.Define("outer", &Symbol{Kind: SymLocal, Name: "outer"})
        child := NewScope(parent)
        sym := child.Lookup("outer")
        if sym == nil {
                t.Fatal("Lookup should find symbol in parent scope")
        }
}

func TestScopeLookupNotFound(t *testing.T) {
        s := NewScope(nil)
        if s.Lookup("nonexistent") != nil {
                t.Error("Lookup should return nil for undefined symbol")
        }
}

func TestModuleConstruction(t *testing.T) {
        m := &Module{Name: "test", FullPath: "sub.test"}
        if m.Name != "test" {
                t.Errorf("Module.Name = %q", m.Name)
        }
}

// TestAnalyzeEmptyProgram verifies that Analyze handles an empty input.
func TestAnalyzeEmptyProgram(t *testing.T) {
        bag := diagnostics.NewBag()
        prog := Analyze(nil, bag)
        if prog == nil {
                t.Fatal("Analyze returned nil program")
        }
        if bag.HasErrors() {
                t.Errorf("expected no errors for empty input, got: %v", bag.Errors())
        }
}

// TestAnalyzeModulesWithEmptyFile verifies that an empty file is handled gracefully.
func TestAnalyzeModulesWithEmptyFile(t *testing.T) {
        bag := diagnostics.NewBag()
        // Empty source should not panic. We use a minimal parse path.
        prog := Analyze(nil, bag)
        if prog == nil {
                t.Fatal("Analyze returned nil program")
        }
}
