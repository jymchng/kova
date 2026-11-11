package sema

import (
        "strings"

        "github.com/kova/kova-compiler/pkg/ast"
        "github.com/kova/kova-compiler/pkg/diagnostics"
)

// TypeKind enumerates Kova's runtime-relevant type categories. Each kind
// maps to a specific LLVM lowering strategy.
type TypeKind int

const (
        TypeUnit TypeKind = iota
        TypeBool
        TypeI8
        TypeI16
        TypeI32
        TypeI64
        TypeISize
        TypeU8
        TypeU16
        TypeU32
        TypeU64
        TypeUSize
        TypeF16
        TypeF32
        TypeF64
        TypeF128
        TypeChar
        TypeStrRef  // &str: { i8*, usize }
        TypeString  // owned String: { i8*, usize, usize }
        TypeArray   // [T; N]
        TypeSlice   // &[T]: { i8*, usize }
        TypeTuple
        TypeStruct
        TypeEnum
        TypeRef     // &T or &mut T
        TypePtr     // *T
        TypeFn
        TypeTypeParam // generic parameter T
        TypeTraitObj  // dyn Trait
        TypeClosure
        TypeNever
        TypeFuture // Future<T>: async fn return type; lowered to a state-machine
        TypeVec    // Vec<T>: { i8* data, i64 len, i64 cap } — growable heap array
        TypeHashMap // HashMap<K,V>: { i8* buckets, i64 len, i64 cap } — hash table
        TypeSet     // Set<T>: { i8* buckets, i64 len, i64 cap } — hash set (HashMap<T,unit>)
        TypeOption  // Option<T>: { i1 is_some, T value } — optional value
        TypeResult  // Result<T,E>: { i1 is_ok, T value, E error } — fallible result
        TypeProjection // T::Item / <T as Trait>::Item that no impl has reduced yet
)

// Type is Kova's compile-time type representation. It is interned via
// the TypeTable for pointer-identity equality.
type Type struct {
        Kind    TypeKind
        Size    int
        Align   int

        // Composite payloads:
        Elem        *Type       // array/slice element, ptr/ref inner
        Len         int         // array length (if known)
        IsMut       bool        // for refs and ptrs
        Fields      []Field     // struct/tuple fields
        Variants    []Variant   // enum variants
        Members     []Method    // struct/enum/trait methods (resolved during checking)
        Base        *Type       // for trait objects (the concrete type, or nil)
        Trait       *NamedType  // for trait objects (points to the trait's NamedType)
        Params      []*Type     // function param types
        Ret         *Type       // function return type
        IsAsync     bool        // function type is async
        Output      *Type       // for TypeFuture: the Future's output type (T in Future<T>)
        Name        string      // for named types (debugging only)
        Named       *NamedType  // back-ref to named type if applicable
        Path        string      // fully-qualified name like "Module::Name"
        Owner       *NamedType  // for impl blocks
}

// Field describes a struct field or tuple element.
type Field struct {
        Name  string
        Type  *Type
        Index int
        IsPub bool
        // Default is the field's declared default value expression
        // (`x: f64 = 0.0`), or nil when the field has none. It stays an AST
        // expression rather than a checked value because it is checked where it
        // is applied: in the construction that omitted the field (PRD p4-09
        // section 9, "defaults are evaluated in the defining scope" - v1 checks
        // them at the construction site, see the PRD's section 21).
        Default ast.Expr
}

// Variant is an enum variant.
type Variant struct {
        Name    string
        Fields  []Field
        IsUnit  bool
        IsTuple bool
        Disc    int64
}

// Method is a function attached to a struct, enum, or trait.
type Method struct {
        Name string
        Fn   *Function
}

// NamedType represents a user-defined type (struct, enum, trait, alias).
type NamedType struct {
        Kind       NamedKind
        Name       string
        Path       string // fully qualified, e.g. "Module::Name"
        Generics   []*TypeParam
        Fields     []Field       // for struct
        Variants   []Variant     // for enum
        SuperTraits []*NamedType // for trait
        Methods    []*Function
        Span       diagnostics.Span
        Symbol     *Symbol
        IsAttr     bool // declared with @attribute struct

        // Visibility is the declared visibility of the type. A private type is
        // not reachable from a *different* module by its qualified path, the
        // same rule private functions and constants already follow; it stays
        // reachable inside its own module and through its bare name (see
        // resolver.resolveStruct for why the bare name is shared).
        Visibility ast.Visibility

        // AliasTarget is the right-hand side of a `type A = B` declaration and
        // is nil for every other kind. It is stored unresolved, in the AST form
        // of the declaring module, and substituted by the checker's resolveNamed
        // (see expandAlias). That substitution is what makes an alias
        // transparent: a value whose declared type is `A` is a value of type `B`
        // for assignment, pattern matching, exhaustiveness, field access and
        // construction, exactly as if `B` had been written in the annotation.
        // Generics holds the alias's own type parameters (`type Pair[T] = (T,T)`),
        // so a generic alias can be expanded with the arguments of each use.
        AliasTarget ast.Type
}

// NamedKind classifies user-defined type kinds.
type NamedKind int

const (
        NamedStruct NamedKind = iota
        NamedEnum
        NamedTrait
        NamedAlias
        NamedAttribute
)

// TypeParam is a generic type parameter (with optional bounds and
// optional default type). Defaults are filled in by resolveNamed
// when a generic type is referenced with fewer type arguments than
// declared parameters.
//
// For compile-time value parameters (IsComptimeValue == true), the
// Type field carries the declared type of the value (e.g. usize),
// and DefaultValue carries the default value as an int64. The Default
// field is unused for value params.
type TypeParam struct {
        Name    string
        Bounds  []*NamedType
        Default *NamedType

        IsComptimeValue bool
        Type            *NamedType
        DefaultValue    *int64
        InferOnly       bool
        IsVariadic      bool
}

// Symbol is a named entity in some scope.
type Symbol struct {
        Kind    SymbolKind
        Name    string
        Typ     *Type
        Span    diagnostics.Span
        // Back-pointers:
        Func    *Function
        Static  *Static
        Const   *Const
        Var     *LocalVar
        Named   *NamedType
        Field   *Field
        IsMut   bool
}

// SymbolKind enumerates the kinds of symbols.
type SymbolKind int

const (
        SymFunction SymbolKind = iota
        SymStatic
        SymConst
        SymLocal
        SymType
        SymField
        SymModule
        SymEnumVariant
        SymGenericParam
)

// String renders a type for diagnostics.
func (t *Type) String() string {
        if t == nil {
                return "?"
        }
        switch t.Kind {
        case TypeUnit:
                return "()"
        case TypeBool:
                return "bool"
        case TypeI8:
                return "i8"
        case TypeI16:
                return "i16"
        case TypeI32:
                return "i32"
        case TypeI64:
                return "i64"
        case TypeISize:
                return "isize"
        case TypeU8:
                return "u8"
        case TypeU16:
                return "u16"
        case TypeU32:
                return "u32"
        case TypeU64:
                return "u64"
        case TypeUSize:
                return "usize"
        case TypeF16:
                // `f16` is a type kind with a 2-byte representation, but no
                // literal suffix (chapter 03 section 2.4): it is reachable
                // through `as f16` and through an annotation. Without this case
                // the type fell to the `<unknown>` fallback below, so
                // `let b: f16 = 1.5f16` reported "cannot assign f64 to
                // <unknown>" - naming no type at all in the message whose whole
                // job was to name the type.
                return "f16"
        case TypeF32:
                return "f32"
        case TypeF64:
                return "f64"
        case TypeF128:
                // `f128` is a recognized name that resolves to `()`
                // (chapter 03 section 2.4), so a value of this kind should not
                // exist; render it rather than print `<unknown>` if one does.
                return "f128"
        case TypeChar:
                return "char"
        case TypeStrRef:
                return "&str"
        case TypeString:
                return "String"
        case TypeArray:
                return "[" + t.Elem.String() + "; " + itoa(t.Len) + "]"
        case TypeSlice:
                s := "&["
                if t.IsMut {
                        s = "&mut ["
                }
                return s + t.Elem.String() + "]"
        case TypeTuple:
                var parts []string
                for _, f := range t.Fields {
                        parts = append(parts, f.Type.String())
                }
                return "(" + strings.Join(parts, ", ") + ")"
        case TypeStruct:
                if t.Named != nil {
                        return displayTypePath(t.Named.Path)
                }
                return "struct"
        case TypeEnum:
                if t.Named != nil {
                        return displayTypePath(t.Named.Path)
                }
                return "enum"
        case TypeRef:
                s := "&"
                if t.IsMut {
                        s = "&mut "
                }
                return s + t.Elem.String()
        case TypePtr:
                s := "*"
                if t.IsMut {
                        s = "*mut "
                }
                return s + t.Elem.String()
        case TypeFn:
                var parts []string
                for _, p := range t.Params {
                        parts = append(parts, p.String())
                }
                return "fn(" + strings.Join(parts, ", ") + ") -> " + t.Ret.String()
        case TypeNever:
                return "!"
        case TypeFuture:
                if t.Output != nil {
                        return "Future<" + t.Output.String() + ">"
                }
                return "Future<_>"
        case TypeVec:
                if t.Elem != nil {
                        return "Vec<" + t.Elem.String() + ">"
                }
                return "Vec<_>"
        case TypeHashMap:
                if t.Elem != nil && t.Output != nil {
                        return "HashMap<" + t.Elem.String() + ", " + t.Output.String() + ">"
                }
                return "HashMap<_, _>"
        case TypeSet:
                if t.Elem != nil {
                        return "Set<" + t.Elem.String() + ">"
                }
                return "Set<_>"
        case TypeOption:
                if t.Elem != nil {
                        return "Option<" + t.Elem.String() + ">"
                }
                return "Option<_>"
        case TypeResult:
                if t.Elem != nil && t.Output != nil {
                        return "Result<" + t.Elem.String() + ", " + t.Output.String() + ">"
                }
                return "Result<_, _>"
        case TypeProjection:
                // An associated-type projection (`T::Item`) that no impl has
                // reduced yet, which happens only while its qualifier is still a
                // type parameter. It has no layout of its own: monomorphization
                // replaces it with the concrete type the selected impl supplies
                // (see reduceProjection and substType).
                q := "_"
                if t.Elem != nil {
                        q = t.Elem.String()
                }
                return q + "::" + t.Name
        case TypeTraitObj:
            // A trait object is a fat pointer whose declared spelling is
            // `dyn Trait`. Without this case the type rendered as the
            // `<unknown>` fallback, so a value assigned to a `dyn Trait` local
            // that no coercion could handle was reported as
            // `cannot assign i32 to <unknown>` - naming no type at all.
            if t.Name != "" {
                return t.Name
            }
            if t.Trait != nil {
                return "dyn " + t.Trait.Name
            }
            return "dyn _"
        }
        return "<unknown>"
}

// displayTypePath renders a named type's fully qualified path for a
// diagnostic.
//
// The resolver qualifies every declaration with its module (`net::Socket`), so
// two same-named types stay distinguishable. The root module's name is the
// empty string, and mangleName derives its qualifier from
// filepath.Base("") - which is "." - so a type declared in the root module
// carries the path `.::S`. That prefix names no module a reader can write, and
// it made every nominal type in a type-mismatch message read as
// `cannot assign i32 to .::S` (E-TYPE-014) or `the parameter has type .::S`
// (E-CALL-112). It is trimmed here, at the one place diagnostics render a
// type; a non-root module keeps its qualifier, and nested renderings
// (`&.::S`, `[.::S; 2]`) inherit the trimmed form because they recurse through
// String.
func displayTypePath(path string) string {
        return strings.TrimPrefix(path, ".::")
}

func itoa(n int) string {
        if n == 0 {
                return "0"
        }
        neg := false
        if n < 0 {
                neg = true
                n = -n
        }
        var b [20]byte
        i := len(b)
        for n > 0 {
                i--
                b[i] = byte('0' + n%10)
                n /= 10
        }
        if neg {
                i--
                b[i] = '-'
        }
        return string(b[i:])
}

// IsInteger returns true if t is an integer type.
func (t *Type) IsInteger() bool {
        if t == nil {
                return false
        }
        switch t.Kind {
        case TypeI8, TypeI16, TypeI32, TypeI64, TypeISize,
                TypeU8, TypeU16, TypeU32, TypeU64, TypeUSize:
                return true
        }
        return false
}

// IsSigned reports whether an integer type is signed.
func (t *Type) IsSigned() bool {
        switch t.Kind {
        case TypeI8, TypeI16, TypeI32, TypeI64, TypeISize:
                return true
        }
        return false
}

// IsFloat returns true for floating-point types.
func (t *Type) IsFloat() bool {
        switch t.Kind {
        case TypeF16, TypeF32, TypeF64, TypeF128:
                return true
        }
        return false
}

// IsNumeric returns true for any numeric type.
func (t *Type) IsNumeric() bool { return t.IsInteger() || t.IsFloat() }

// IsBool reports a bool type.
func (t *Type) IsBool() bool { return t != nil && t.Kind == TypeBool }

// IsString reports an owned or string-slice type.
func (t *Type) IsString() bool {
        return t != nil && (t.Kind == TypeString || t.Kind == TypeStrRef)
}

// IsNever reports the never type.
func (t *Type) IsNever() bool { return t != nil && t.Kind == TypeNever }

// IsFuture reports a Future<T> type.
func (t *Type) IsFuture() bool { return t != nil && t.Kind == TypeFuture }

// IsVec reports a Vec<T> type.
func (t *Type) IsVec() bool { return t != nil && t.Kind == TypeVec }

// IsHashMap reports a HashMap<K,V> type.
func (t *Type) IsHashMap() bool { return t != nil && t.Kind == TypeHashMap }

// IsSet reports a Set<T> type.
func (t *Type) IsSet() bool { return t != nil && t.Kind == TypeSet }

// IsOption reports an Option<T> type.
func (t *Type) IsOption() bool { return t != nil && t.Kind == TypeOption }

// IsResult reports a Result<T,E> type.
func (t *Type) IsResult() bool { return t != nil && t.Kind == TypeResult }

// IsFnTraitObject returns true if t is a TypeTraitObj whose Trait is one
// of the built-in callable traits (Fn, FnMut, FnOnce).
func (t *Type) IsFnTraitObject() bool {
        return t != nil && t.Kind == TypeTraitObj && t.Trait != nil && isFnTraitName(t.Trait.Name)
}

// isFnTraitName returns true if s is one of the built-in callable trait
// names recognized by the compiler.
func isFnTraitName(s string) bool {
        switch s {
        case "Fn", "FnMut", "FnOnce":
                return true
        }
        return false
}

// FutureOutput returns T for a Future<T>, or nil if t is not a future.
func (t *Type) FutureOutput() *Type {
        if t == nil || t.Kind != TypeFuture {
                return nil
        }
        return t.Output
}

// CanBeLosslesslyConverted reports whether t can be implicitly
// converted to dest. Kova is strict; only identity and integer widening
// to a larger signed/unsigned of the same signedness are implicit.
func (t *Type) CanBeLosslesslyConverted(dest *Type) bool {
        if t == dest {
                return true
        }
        if t == nil || dest == nil {
                return false
        }
        if t.Kind == dest.Kind && t.Named == dest.Named {
                // identical kinds
                return true
        }
        // Integer widening same-signedness
        if t.IsInteger() && dest.IsInteger() && t.IsSigned() == dest.IsSigned() {
                return t.Size <= dest.Size
        }
        // Float widening
        if t.Kind == TypeF32 && dest.Kind == TypeF64 {
                return true
        }
        // &str -> String via to_string() (not implicit, handled elsewhere)
        return false
}

// CommonNumericType finds a type to which both a and b can convert without
// loss, or nil if no common type exists.
func CommonNumericType(a, b *Type) *Type {
        if a == nil || b == nil {
                return nil
        }
        if a.CanBeLosslesslyConverted(b) {
                return b
        }
        if b.CanBeLosslesslyConverted(a) {
                return a
        }
        return nil
}
