package sema

import (
        "testing"
)

func TestTypeStringAllKinds(t *testing.T) {
        cases := []struct {
                name string
                ty   *Type
                want string
        }{
                {"nil", nil, "?"},
                {"unit", &Type{Kind: TypeUnit}, "()"},
                {"bool", &Type{Kind: TypeBool}, "bool"},
                {"i8", &Type{Kind: TypeI8}, "i8"},
                {"i16", &Type{Kind: TypeI16}, "i16"},
                {"i32", &Type{Kind: TypeI32}, "i32"},
                {"i64", &Type{Kind: TypeI64}, "i64"},
                {"isize", &Type{Kind: TypeISize}, "isize"},
                {"u8", &Type{Kind: TypeU8}, "u8"},
                {"u16", &Type{Kind: TypeU16}, "u16"},
                {"u32", &Type{Kind: TypeU32}, "u32"},
                {"u64", &Type{Kind: TypeU64}, "u64"},
                {"usize", &Type{Kind: TypeUSize}, "usize"},
                {"f32", &Type{Kind: TypeF32}, "f32"},
                {"f64", &Type{Kind: TypeF64}, "f64"},
                {"char", &Type{Kind: TypeChar}, "char"},
                {"str", &Type{Kind: TypeStrRef}, "&str"},
                {"String", &Type{Kind: TypeString}, "String"},
                {"never", &Type{Kind: TypeNever}, "!"},
                {"future_unit", &Type{Kind: TypeFuture}, "Future<_>"},
                {"future_int", &Type{Kind: TypeFuture, Output: &Type{Kind: TypeI32}}, "Future<i32>"},
                {"vec_unit", &Type{Kind: TypeVec}, "Vec<_>"},
                {"vec_int", &Type{Kind: TypeVec, Elem: &Type{Kind: TypeI32}}, "Vec<i32>"},
                {"hashmap", &Type{Kind: TypeHashMap, Elem: &Type{Kind: TypeI32}, Output: &Type{Kind: TypeI32}}, "HashMap<i32, i32>"},
                {"set", &Type{Kind: TypeSet, Elem: &Type{Kind: TypeI32}}, "Set<i32>"},
                {"option", &Type{Kind: TypeOption, Elem: &Type{Kind: TypeI32}}, "Option<i32>"},
                {"result", &Type{Kind: TypeResult, Elem: &Type{Kind: TypeI32}, Output: &Type{Kind: TypeString}}, "Result<i32, String>"},
                {"ref_i32", &Type{Kind: TypeRef, Elem: &Type{Kind: TypeI32}}, "&i32"},
                {"refmut_i32", &Type{Kind: TypeRef, Elem: &Type{Kind: TypeI32}, IsMut: true}, "&mut i32"},
                {"ptr_i32", &Type{Kind: TypePtr, Elem: &Type{Kind: TypeI32}}, "*i32"},
                {"ptrmut_i32", &Type{Kind: TypePtr, Elem: &Type{Kind: TypeI32}, IsMut: true}, "*mut i32"},
                {"fn", &Type{Kind: TypeFn, Params: []*Type{{Kind: TypeI32}}, Ret: &Type{Kind: TypeI32}}, "fn(i32) -> i32"},
                {"array", &Type{Kind: TypeArray, Elem: &Type{Kind: TypeI32}, Len: 5}, "[i32; 5]"},
                {"slice", &Type{Kind: TypeSlice, Elem: &Type{Kind: TypeI32}}, "&[i32]"},
                {"tuple", &Type{Kind: TypeTuple, Fields: []Field{{Name: "0", Type: &Type{Kind: TypeI32}}, {Name: "1", Type: &Type{Kind: TypeBool}}}}, "(i32, bool)"},
                {"struct_unnamed", &Type{Kind: TypeStruct}, "struct"},
                {"enum_unnamed", &Type{Kind: TypeEnum}, "enum"},
        }
        for _, c := range cases {
                t.Run(c.name, func(t *testing.T) {
                        got := c.ty.String()
                        if got != c.want {
                                t.Errorf("Type.String() = %q, want %q", got, c.want)
                        }
                })
        }
}

func TestTypeStringNamedStruct(t *testing.T) {
        nt := &NamedType{Name: "Point", Path: "Point"}
        ty := &Type{Kind: TypeStruct, Named: nt}
        if got := ty.String(); got != "Point" {
                t.Errorf("named struct String() = %q, want %q", got, "Point")
        }
}

func TestTypeStringNamedEnum(t *testing.T) {
        nt := &NamedType{Name: "Color", Path: "Color"}
        ty := &Type{Kind: TypeEnum, Named: nt}
        if got := ty.String(); got != "Color" {
                t.Errorf("named enum String() = %q, want %q", got, "Color")
        }
}

func TestTypePredicateHelpers(t *testing.T) {
        t.Run("IsInteger", func(t *testing.T) {
                intTypes := []TypeKind{TypeI8, TypeI16, TypeI32, TypeI64, TypeISize,
                        TypeU8, TypeU16, TypeU32, TypeU64, TypeUSize}
                for _, k := range intTypes {
                        ty := &Type{Kind: k}
                        if !ty.IsInteger() {
                                t.Errorf("Type kind %d should be integer", k)
                        }
                }
                nonIntTypes := []TypeKind{TypeBool, TypeF32, TypeString, TypeUnit}
                for _, k := range nonIntTypes {
                        ty := &Type{Kind: k}
                        if ty.IsInteger() {
                                t.Errorf("Type kind %d should not be integer", k)
                        }
                }
                if (&Type{}).IsInteger() {
                        t.Error("nil type should not be integer")
                }
        })

        t.Run("IsSigned", func(t *testing.T) {
                signedTypes := []TypeKind{TypeI8, TypeI16, TypeI32, TypeI64, TypeISize}
                for _, k := range signedTypes {
                        ty := &Type{Kind: k}
                        if !ty.IsSigned() {
                                t.Errorf("Type kind %d should be signed", k)
                        }
                }
                unsignedTypes := []TypeKind{TypeU8, TypeU16, TypeU32, TypeU64, TypeUSize}
                for _, k := range unsignedTypes {
                        ty := &Type{Kind: k}
                        if ty.IsSigned() {
                                t.Errorf("Type kind %d should not be signed", k)
                        }
                }
        })

        t.Run("IsFloat", func(t *testing.T) {
                floatTypes := []TypeKind{TypeF16, TypeF32, TypeF64, TypeF128}
                for _, k := range floatTypes {
                        ty := &Type{Kind: k}
                        if !ty.IsFloat() {
                                t.Errorf("Type kind %d should be float", k)
                        }
                }
        })

        t.Run("IsNumeric", func(t *testing.T) {
                ty := &Type{Kind: TypeI32}
                if !ty.IsNumeric() {
                        t.Error("i32 should be numeric")
                }
                ty = &Type{Kind: TypeF64}
                if !ty.IsNumeric() {
                        t.Error("f64 should be numeric")
                }
                ty = &Type{Kind: TypeBool}
                if ty.IsNumeric() {
                        t.Error("bool should not be numeric")
                }
        })

        t.Run("IsBool", func(t *testing.T) {
                if !(&Type{Kind: TypeBool}).IsBool() {
                        t.Error("TypeBool should be bool")
                }
                if (&Type{Kind: TypeI32}).IsBool() {
                        t.Error("TypeI32 should not be bool")
                }
                if (&Type{}).IsBool() {
                        t.Error("nil type should not be bool")
                }
        })

        t.Run("IsString", func(t *testing.T) {
                if !(&Type{Kind: TypeString}).IsString() {
                        t.Error("TypeString should be string")
                }
                if !(&Type{Kind: TypeStrRef}).IsString() {
                        t.Error("TypeStrRef should be string")
                }
                if (&Type{Kind: TypeI32}).IsString() {
                        t.Error("TypeI32 should not be string")
                }
        })

        t.Run("IsNever", func(t *testing.T) {
                if !(&Type{Kind: TypeNever}).IsNever() {
                        t.Error("TypeNever should be never")
                }
                if (&Type{Kind: TypeI32}).IsNever() {
                        t.Error("TypeI32 should not be never")
                }
                if (&Type{}).IsNever() {
                        t.Error("nil type should not be never")
                }
        })

        t.Run("IsFuture", func(t *testing.T) {
                if !(&Type{Kind: TypeFuture}).IsFuture() {
                        t.Error("TypeFuture should be future")
                }
                if (&Type{Kind: TypeI32}).IsFuture() {
                        t.Error("TypeI32 should not be future")
                }
        })

        t.Run("IsVec", func(t *testing.T) {
                if !(&Type{Kind: TypeVec}).IsVec() {
                        t.Error("TypeVec should be vec")
                }
        })

        t.Run("IsHashMap", func(t *testing.T) {
                if !(&Type{Kind: TypeHashMap}).IsHashMap() {
                        t.Error("TypeHashMap should be hashmap")
                }
        })

        t.Run("IsSet", func(t *testing.T) {
                if !(&Type{Kind: TypeSet}).IsSet() {
                        t.Error("TypeSet should be set")
                }
        })

        t.Run("IsOption", func(t *testing.T) {
                if !(&Type{Kind: TypeOption}).IsOption() {
                        t.Error("TypeOption should be option")
                }
        })

        t.Run("IsResult", func(t *testing.T) {
                if !(&Type{Kind: TypeResult}).IsResult() {
                        t.Error("TypeResult should be result")
                }
        })
}

func TestFutureOutput(t *testing.T) {
        intT := &Type{Kind: TypeI32}
        fut := &Type{Kind: TypeFuture, Output: intT}
        out := fut.FutureOutput()
        if out != intT {
                t.Errorf("FutureOutput() = %v, want %v", out, intT)
        }
        // Non-future returns nil
        nonFut := &Type{Kind: TypeI32}
        if nonFut.FutureOutput() != nil {
                t.Error("FutureOutput() on non-future should return nil")
        }
        if (&Type{}).FutureOutput() != nil {
                t.Error("FutureOutput() on nil type should return nil")
        }
}

func TestCanBeLosslesslyConverted(t *testing.T) {
        i32 := &Type{Kind: TypeI32, Size: 4}
        i64 := &Type{Kind: TypeI64, Size: 8}
        u32 := &Type{Kind: TypeU32, Size: 4}
        f32 := &Type{Kind: TypeF32, Size: 4}
        f64 := &Type{Kind: TypeF64, Size: 8}
        boolT := &Type{Kind: TypeBool}

        // Same type
        if !i32.CanBeLosslesslyConverted(i32) {
                t.Error("i32 -> i32 should convert")
        }
        // Integer widening, same signedness
        if !i32.CanBeLosslesslyConverted(i64) {
                t.Error("i32 -> i64 should convert (widening)")
        }
        // Narrowing is not lossless
        if i64.CanBeLosslesslyConverted(i32) {
                t.Error("i64 -> i32 should not convert (narrowing)")
        }
        // Different signedness is not lossless
        if i32.CanBeLosslesslyConverted(u32) {
                t.Error("i32 -> u32 should not convert (signedness change)")
        }
        // Float widening
        if !f32.CanBeLosslesslyConverted(f64) {
                t.Error("f32 -> f64 should convert (float widening)")
        }
        // Float to int is not lossless
        if f32.CanBeLosslesslyConverted(i32) {
                t.Error("f32 -> i32 should not convert (float to int)")
        }
        // Bool to int is not lossless
        if boolT.CanBeLosslesslyConverted(i32) {
                t.Error("bool -> i32 should not convert")
        }
        // Nil types
        if i32.CanBeLosslesslyConverted(nil) {
                t.Error("i32 -> nil should not convert (defensive false)")
        }
        var nilTy *Type
        if nilTy.CanBeLosslesslyConverted(i32) {
                t.Error("nil -> i32 should not convert (defensive false)")
        }
}

func TestCommonNumericType(t *testing.T) {
        i32 := &Type{Kind: TypeI32, Size: 4}
        i64 := &Type{Kind: TypeI64, Size: 8}
        u32 := &Type{Kind: TypeU32, Size: 4}
        boolT := &Type{Kind: TypeBool}

        // Widening to common type
        c := CommonNumericType(i32, i64)
        if c != i64 {
                t.Errorf("common(i32, i64) = %v, want i64", c)
        }
        c = CommonNumericType(i64, i32)
        if c != i64 {
                t.Errorf("common(i64, i32) = %v, want i64", c)
        }
        // Different signedness — no common type
        c = CommonNumericType(i32, u32)
        if c != nil {
                t.Errorf("common(i32, u32) = %v, want nil", c)
        }
        // Bool not numeric
        c = CommonNumericType(i32, boolT)
        if c != nil {
                t.Errorf("common(i32, bool) = %v, want nil", c)
        }
        // Nil inputs
        if CommonNumericType(nil, i32) != nil {
                t.Error("common(nil, i32) should be nil")
        }
        if CommonNumericType(i32, nil) != nil {
                t.Error("common(i32, nil) should be nil")
        }
}

func TestIsFnTraitName(t *testing.T) {
        for _, n := range []string{"Fn", "FnMut", "FnOnce"} {
                if !isFnTraitName(n) {
                        t.Errorf("isFnTraitName(%q) should be true", n)
                }
        }
        for _, n := range []string{"Animal", "Clone", "fn", "fnmut"} {
                if isFnTraitName(n) {
                        t.Errorf("isFnTraitName(%q) should be false", n)
                }
        }
}

func TestIsFnTraitObject(t *testing.T) {
        // Fn trait object
        nt := &NamedType{Name: "Fn", Kind: NamedTrait}
        ty := &Type{Kind: TypeTraitObj, Trait: nt}
        if !ty.IsFnTraitObject() {
                t.Error("Type with Fn trait should be Fn trait object")
        }
        // Non-Fn trait object
        nt2 := &NamedType{Name: "Animal", Kind: NamedTrait}
        ty2 := &Type{Kind: TypeTraitObj, Trait: nt2}
        if ty2.IsFnTraitObject() {
                t.Error("Type with non-Fn trait should not be Fn trait object")
        }
        // Non-trait-obj type
        ty3 := &Type{Kind: TypeI32}
        if ty3.IsFnTraitObject() {
                t.Error("i32 should not be Fn trait object")
        }
}

func TestItoa(t *testing.T) {
        cases := []struct {
                in   int
                want string
        }{
                {0, "0"},
                {1, "1"},
                {-1, "-1"},
                {42, "42"},
                {-42, "-42"},
                {123456, "123456"},
        }
        for _, c := range cases {
                if got := itoa(c.in); got != c.want {
                        t.Errorf("itoa(%d) = %q, want %q", c.in, got, c.want)
                }
        }
}
