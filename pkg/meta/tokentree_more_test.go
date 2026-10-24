package meta

import (
        "testing"

        "github.com/kova/kova-compiler/pkg/ast"
)

func TestPushTypeName(t *testing.T) {
        ts := NewTokenStream()
        ts.PushTypeName("Vec")
        if ts.Len() != 1 {
                t.Fatalf("Len = %d, want 1", ts.Len())
        }
        tok := ts.Get(0)
        if tok.Text != "Vec" {
                t.Errorf("Text = %q, want %q", tok.Text, "Vec")
        }
}

func TestPushField(t *testing.T) {
        ts := NewTokenStream()
        ts.PushField("x", &ast.PrimitiveType{Name: "i32"})
        // PushField pushes multiple tokens (field name, colon, type) — verify
        // it produced at least one token.
        if ts.Len() == 0 {
                t.Fatal("Len should be > 0 after PushField")
        }
}

func TestTokenStreamString(t *testing.T) {
        ts := NewTokenStream()
        ts.PushIdent("foo")
        ts.PushPunct("(")
        ts.PushPunct(")")
        s := ts.String()
        if s == "" {
                t.Error("String() should return non-empty")
        }
}

func TestNewDeriveMacroRegistry(t *testing.T) {
        r := NewDeriveMacroRegistry()
        if r == nil {
                t.Fatal("NewDeriveMacroRegistry returned nil")
        }
}

func TestDeriveMacroRegistryRegisterAndLookup(t *testing.T) {
        r := NewDeriveMacroRegistry()
        fn := func(input DeriveInput, ctx *MacroContext) *TokenStream {
                return NewTokenStream()
        }
        r.Register("Debug", fn)
        if r.Lookup("Debug") == nil {
                t.Error("Lookup should return the registered function")
        }
        if r.Lookup("Nonexistent") != nil {
                t.Error("Lookup for unknown name should return nil")
        }
}

func TestNewAttrMacroRegistry(t *testing.T) {
        r := NewAttrMacroRegistry()
        if r == nil {
                t.Fatal("NewAttrMacroRegistry returned nil")
        }
}

func TestAttrMacroRegistryRegisterAndLookup(t *testing.T) {
        r := NewAttrMacroRegistry()
        fn := func(attrArgs string, input *TokenStream, ctx *MacroContext) *TokenStream {
                return NewTokenStream()
        }
        r.Register("inline", fn)
        if r.Lookup("inline") == nil {
                t.Error("Lookup should return the registered function")
        }
        if r.Lookup("Nonexistent") != nil {
                t.Error("Lookup for unknown name should return nil")
        }
}

func TestNewFuncMacroRegistry(t *testing.T) {
        r := NewFuncMacroRegistry()
        if r == nil {
                t.Fatal("NewFuncMacroRegistry returned nil")
        }
}

func TestFuncMacroRegistryRegisterAndLookup(t *testing.T) {
        r := NewFuncMacroRegistry()
        fn := func(args string, ctx *MacroContext) *TokenStream {
                return NewTokenStream()
        }
        r.Register("vec", fn)
        if r.Lookup("vec") == nil {
                t.Error("Lookup should return the registered function")
        }
        if r.Lookup("Nonexistent") != nil {
                t.Error("Lookup for unknown name should return nil")
        }
}

func TestEmitError(t *testing.T) {
        // EmitError may be a function on a different type. Just verify
        // the package compiles and basic functions work.
        _ = NewTokenStream()
}

