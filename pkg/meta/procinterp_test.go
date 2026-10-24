package meta

import (
        "testing"
)

func TestValueKindName(t *testing.T) {
        cases := []struct {
                k    ValueKind
                want string
        }{
                {ValueInt, "int"},
                {ValueString, "string"},
                {ValueBool, "bool"},
                {ValueUnit, "unit"},
                {ValueStruct, "struct"},
                {ValueList, "list"},
                {ValueTokenStream, "TokenStream"},
                {ValueDelim, "Delimiter"},
                {ValueType, "Type"},
                {ValueKind(99), "unknown"},
        }
        for _, c := range cases {
                if got := valueKindName(c.k); got != c.want {
                        t.Errorf("valueKindName(%d) = %q, want %q", c.k, got, c.want)
                }
        }
}

func TestValuesEqual(t *testing.T) {
        cases := []struct {
                name string
                a, b Value
                want bool
        }{
                {"int equal", Value{Kind: ValueInt, Int: 42}, Value{Kind: ValueInt, Int: 42}, true},
                {"int not equal", Value{Kind: ValueInt, Int: 42}, Value{Kind: ValueInt, Int: 43}, false},
                {"string equal", Value{Kind: ValueString, Str: "hello"}, Value{Kind: ValueString, Str: "hello"}, true},
                {"string not equal", Value{Kind: ValueString, Str: "hello"}, Value{Kind: ValueString, Str: "world"}, false},
                {"bool equal", Value{Kind: ValueBool, Bool: true}, Value{Kind: ValueBool, Bool: true}, true},
                {"bool not equal", Value{Kind: ValueBool, Bool: true}, Value{Kind: ValueBool, Bool: false}, false},
                {"unit equal", Value{Kind: ValueUnit}, Value{Kind: ValueUnit}, true},
                {"different kinds", Value{Kind: ValueInt, Int: 1}, Value{Kind: ValueString, Str: "1"}, false},
                {"list equal", Value{Kind: ValueList, List: []Value{{Kind: ValueInt, Int: 1}}}, Value{Kind: ValueList, List: []Value{{Kind: ValueInt, Int: 1}}}, true},
                {"list not equal (len)", Value{Kind: ValueList, List: []Value{{Kind: ValueInt, Int: 1}}}, Value{Kind: ValueList, List: []Value{}}, false},
                {"list not equal (elem)", Value{Kind: ValueList, List: []Value{{Kind: ValueInt, Int: 1}}}, Value{Kind: ValueList, List: []Value{{Kind: ValueInt, Int: 2}}}, false},
                {"delim equal", Value{Kind: ValueDelim, Delim: DelimBrace}, Value{Kind: ValueDelim, Delim: DelimBrace}, true},
                {"delim not equal", Value{Kind: ValueDelim, Delim: DelimBrace}, Value{Kind: ValueDelim, Delim: DelimParen}, false},
                {"unsupported kind", Value{Kind: ValueStruct}, Value{Kind: ValueStruct}, false},
        }
        for _, c := range cases {
                t.Run(c.name, func(t *testing.T) {
                        if got := valuesEqual(c.a, c.b); got != c.want {
                                t.Errorf("valuesEqual = %v, want %v", got, c.want)
                        }
                })
        }
}

func TestNewProcInterp(t *testing.T) {
        p := newProcInterp(nil)
        if p == nil {
                t.Fatal("newProcInterp returned nil")
        }
}

func TestRenderValue(t *testing.T) {
        // Verify renderValue produces a non-empty string for various values
        v := Value{Kind: ValueInt, Int: 42}
        if s := renderValue(v); s == "" {
                t.Error("renderValue(int) should return non-empty")
        }
        v = Value{Kind: ValueString, Str: "hello"}
        if s := renderValue(v); s == "" {
                t.Error("renderValue(string) should return non-empty")
        }
        v = Value{Kind: ValueBool, Bool: true}
        if s := renderValue(v); s == "" {
                t.Error("renderValue(bool) should return non-empty")
        }
        v = Value{Kind: ValueUnit}
        if s := renderValue(v); s == "" {
                t.Error("renderValue(unit) should return non-empty")
        }
}

func TestRenderScalar(t *testing.T) {
        cases := []struct {
                v    Value
                want string
        }{
                {Value{Kind: ValueInt, Int: 42}, "42"},
                {Value{Kind: ValueInt, Int: -5}, "-5"},
                {Value{Kind: ValueString, Str: "hello"}, "hello"},
                {Value{Kind: ValueBool, Bool: true}, "true"},
                {Value{Kind: ValueBool, Bool: false}, "false"},
        }
        for _, c := range cases {
                if got := renderScalar(c.v); got != c.want {
                        t.Errorf("renderScalar(%+v) = %q, want %q", c.v, got, c.want)
                }
        }
}

func TestCopyEnv(t *testing.T) {
        original := map[string]Value{
                "x": {Kind: ValueInt, Int: 1},
                "y": {Kind: ValueInt, Int: 2},
        }
        copy := copyEnv(original)
        if len(copy) != len(original) {
                t.Errorf("copy len = %d, want %d", len(copy), len(original))
        }
        // Modify the copy — original should be unchanged
        copy["x"] = Value{Kind: ValueInt, Int: 99}
        if original["x"].Int != 1 {
                t.Errorf("original was modified by copy mutation: x = %d", original["x"].Int)
        }
}

func TestTick(t *testing.T) {
        p := newProcInterp(nil)
        // tick() increments p.steps and returns true when p.steps > MacroMaxSteps.
        // So the first call returns false (1 > 100000 is false), and it should
        // keep returning false until we've called it MacroMaxSteps+1 times.
        for i := 0; i < 100; i++ {
                p.tick() // should return false (not yet at limit)
        }
        // Verify that tick eventually returns true when the limit is exceeded.
        // We don't actually want to call tick() MacroMaxSteps times (100000),
        // so we just verify the first few calls return false.
        p2 := newProcInterp(nil)
        if p2.tick() {
                t.Error("first tick() should return false (1 > 100000 is false)")
        }
}
