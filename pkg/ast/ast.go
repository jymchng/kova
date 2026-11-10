// Package ast defines Kova's abstract syntax tree.
//
// The AST is a faithful, surface-level representation of the source code.
// It is intentionally untyped: type information is attached later by the
// semantic analyzer into a separate HIR. Each node carries a diagnostics
// span so error messages can always point back to the original source.
package ast

import (
        "github.com/kova/kova-compiler/pkg/diagnostics"
)

// Node is the common interface implemented by every AST node.
type Node interface {
        Span() diagnostics.Span
}

// ---- Base ----

// Base provides embedded span storage for all node types.
type Base struct {
        S diagnostics.Span
}

func (b *Base) Span() diagnostics.Span { return b.S }

// ---- Top-level ----

// File is the root of a parsed source file.
type File struct {
        Base
        Path       string
        Items      []Item
        ModuleDocs string // optional /// doc comment
}

// Item is any top-level declaration.
type Item interface {
        Node
        isItem()
}

// ---- Visibility & modifiers ----

type Visibility int

const (
        VisPrivate Visibility = iota
        VisPub
)

// ---- Attributes ----

// Attribute is one @Name(args) or @Namespace.Name(args) annotation
// applied to a declaration.
type Attribute struct {
        Span      diagnostics.Span
        Name      string     // e.g. "Deprecated" or "derive" or "inline"
        Namespace string     // e.g. "Web" for @Web.Route (empty if no namespace)
        Args      []KeyValue  // for @Name(k: v, k2: v2)
        PosArgs   []Expr      // positional args for @derive(Debug, Clone)
        Parsed    bool        // true if Args were parsed (i.e. ( appeared)
        // IsBuiltin marks attributes recognized by the compiler (inline, derive, etc.)
        IsBuiltin bool
        // IsAnnotation marks attributes that reference a user-defined @annotation struct
        IsAnnotation bool
}

// KeyValue is a single key/value pair inside an attribute argument list.
type KeyValue struct {
        Span  diagnostics.Span
        Key   string
        Value Expr
}

// ---- Function ----

// FnDecl declares a function.
type FnDecl struct {
        Base
        Visibility Visibility
        IsAsync    bool
        IsComptime bool
        IsExtern   bool
        Attrs      []Attribute
        Name       string
        Generics   []GenericParam
        Params     []Param
        RetType    Type
        Body       *Block // nil for extern / trait method sig
        WhereClauses []WhereClause
}

func (*FnDecl) isItem() {}

// GenericParam is a single generic parameter like `T: Clone + Hash`.
// It can represent either a type parameter (the common case) or a
// compile-time value parameter (when IsComptimeValue is true and
// ValueType is set).
//
// For a type parameter (e.g. `[T: Display]`):
//   - Name: "T"
//   - Bounds: [Display]
//   - Default: optional default Type (e.g. `T = String`)
//   - IsComptimeValue: false
//   - ValueType: nil
//   - DefaultExpr: nil
//
// For a compile-time value parameter (e.g. `[comptime N: usize = 256]`):
//   - Name: "N"
//   - Bounds: [] (comptime value params don't have trait bounds)
//   - Default: nil (type defaults don't apply to value params)
//   - IsComptimeValue: true
//   - ValueType: usize (the declared type of the compile-time value)
//   - DefaultExpr: 256 (a compile-time expression, or nil if no default)
type GenericParam struct {
        Span     diagnostics.Span
        Name     string
        Bounds   []Type // trait bounds (for type params)
        Default  Type   // optional default type (for type params)

        // IsComptimeValue marks this as a compile-time VALUE parameter
        // (e.g. `[comptime N: usize]`). When true, ValueType must be
        // set and Default/Bounds are ignored.
        IsComptimeValue bool
        // ValueType is the declared type of a comptime value parameter
        // (e.g. `usize` in `[comptime N: usize]`). Only meaningful
        // when IsComptimeValue == true.
        ValueType Type
        // DefaultExpr is the default value expression for a comptime
        // value parameter (e.g. `256` in `[comptime N: usize = 256]`).
        // Only meaningful when IsComptimeValue == true.
        DefaultExpr Expr
        // InferOnly marks this as an infer-only parameter: it can be
        // inferred from context but cannot be explicitly supplied by
        // the caller. Syntax: `[infer T]` or `[infer T: Display]`.
        InferOnly bool
        // IsVariadic marks this as a variadic type parameter: it
        // absorbs zero or more type arguments. Syntax: `[...T]`.
        // At most one variadic parameter is allowed per declaration,
        // and it must be the last parameter.
        IsVariadic bool
}

// Param is a function parameter.
type Param struct {
        Span      diagnostics.Span
        Name      string
        Type      Type
        Default   Expr  // for default values (rare)
        IsSelf    bool   // `self` receiver
        IsRefSelf bool   // `&self` / `&mut self`
        IsMutSelf bool   // `&mut self`
}

// WhereClause is a `where T: Clone` constraint or a `where N > 0`
// compile-time predicate. For trait constraints: Target is the type,
// Bounds is the trait list. For predicates: Predicate is a bool
// expression that must evaluate to true at compile time.
type WhereClause struct {
        Span      diagnostics.Span
        Target    Type   // for trait constraints
        Bounds    []Type // for trait constraints
        Predicate Expr   // for compile-time predicates (e.g. `N > 0`)
        IsPredicate bool  // true if this is a predicate, false if trait constraint
}

// ---- Struct ----

type StructDecl struct {
        Base
        Visibility     Visibility
        IsAttribute    bool // declared with @attribute struct
        Attrs          []Attribute
        Name           string
        Generics       []GenericParam
        Fields         []FieldDecl
        WhereClauses   []WhereClause
}

func (*StructDecl) isItem() {}

type FieldDecl struct {
        Span    diagnostics.Span
        Name    string
        Type    Type
        Default Expr
        Attrs   []Attribute
        IsPub   bool
}

// ---- Enum ----

type EnumDecl struct {
        Base
        Visibility   Visibility
        Attrs        []Attribute
        Name         string
        Generics     []GenericParam
        Variants     []EnumVariant
        WhereClauses []WhereClause
}

func (*EnumDecl) isItem() {}

type EnumVariant struct {
        Span       diagnostics.Span
        Name       string
        Fields     []FieldDecl // for tuple/struct variants
        IsTuple    bool         // `Name(T, U)`
        IsUnit     bool         // `Name`
        Discrim    Expr         // explicit discriminant if any
}

// ---- Trait ----

type TraitDecl struct {
        Base
        Visibility Visibility
        Attrs      []Attribute
        Name       string
        Generics   []GenericParam
        Supertraits []Type
        Members    []TraitMember
        WhereClauses []WhereClause
        // AssocTypes are the `type Item` (optionally `type Item: Bound`)
        // declarations in the trait body (PRD p3-02). An impl of the trait must
        // supply exactly one concrete type for each of them.
        AssocTypes []*TypeAliasDecl
}

func (*TraitDecl) isItem() {}

type TraitMember struct {
        Node
        // Either FnDecl (method signature), ConstDecl, or TypeDecl.
}

// ---- Impl ----

type ImplDecl struct {
        Base
        Visibility Visibility
        Attrs      []Attribute
        Trait      Type   // nil for inherent impl
        Type       Type
        Generics   []GenericParam
        Methods    []*FnDecl
        WhereClauses []WhereClause
        // AssocTypes are the `type Item = i32` bindings of the impl body (PRD
        // p3-02). Each one names an associated type the implemented trait
        // declares and gives it the concrete type the impl uses.
        AssocTypes []*TypeAliasDecl
}

func (*ImplDecl) isItem() {}

// ---- Module & Use ----

type ModDecl struct {
        Base
        Visibility Visibility
        Attrs      []Attribute
        Name       string
        // Inline is true for `mod foo { ... }` and false for `mod foo;`.
        // An inline module has no file to resolve, so the loader must not look
        // for foo.kova; its Items are the body of the module `foo`.
        Inline bool
        // Items holds the body of an inline module: a list of *items*, not
        // statements. It is empty for a file module.
        Items []Item
}

func (*ModDecl) isItem() {}

type UseDecl struct {
        Base
        Visibility Visibility
        Attrs      []Attribute
        Paths      []UsePath
}

func (*UseDecl) isItem() {}

type UsePath struct {
        Span  diagnostics.Span
        Parts []string
        Alias string // for `as Foo`
        Glob  bool   // `*`
        Group []UsePath // for `use a::{b, c}`
}

// ---- Const / Static / Type alias ----

type ConstDecl struct {
        Base
        Visibility Visibility
        IsComptime bool
        Attrs      []Attribute
        Name       string
        Type       Type
        Value      Expr
}

func (*ConstDecl) isItem() {}

type StaticDecl struct {
        Base
        Visibility Visibility
        IsMut       bool
        Attrs       []Attribute
        Name        string
        Type        Type
        Value       Expr
}

func (*StaticDecl) isItem() {}

type TypeAliasDecl struct {
        Base
        Visibility Visibility
        Attrs      []Attribute
        Name       string
        Generics   []GenericParam
        // Type is the aliased (or, for an associated type, the default or
        // implementing) type. It is nil for an associated type declared without
        // one, e.g. `type Item` in a trait body: the impl supplies it.
        Type Type
        // Bounds are the `type Item: Copy` constraints of an associated type
        // declaration (PRD p3-02 section 8, "associated types may have bounds").
        // Empty for an ordinary alias.
        Bounds []Type
}

func (*TypeAliasDecl) isItem() {}

// ---- Type expressions ----

type Type interface {
        Node
        isType()
}

type NamedType struct {
        Base
        Path      []string // e.g. ["std", "vec", "Vec"]
        Args      []Type   // generic args
}

func (*NamedType) isType() {}

type PrimitiveType struct {
        Base
        Name  string // "i32", "f64", "bool", "str", "unit"...
}

func (*PrimitiveType) isType() {}

type RefType struct {
        Base
        Inner    Type
        IsMut    bool
        Lifetime string
}

func (*RefType) isType() {}

type PtrType struct {
        Base
        Inner Type
        IsMut bool
}

func (*PtrType) isType() {}

type ArrayType struct {
        Base
        Elem  Type
        Len   Expr // length expression
}

func (*ArrayType) isType() {}

type SliceType struct {
        Base
        Elem Type
}

func (*SliceType) isType() {}

type TupleType struct {
        Base
        Members []Type
}

func (*TupleType) isType() {}

type FnType struct {
        Base
        Params   []Type
        Ret      Type
        IsAsync  bool
}

func (*FnType) isType() {}

// FnTraitType represents one of the built-in callable trait types:
// Fn(params...) -> Ret, FnMut(params...) -> Ret, or FnOnce(params...) -> Ret.
// These are not declared by the user — the compiler recognizes the names
// Fn / FnMut / FnOnce in type position and lowers them to a trait object
// that any callable (function pointer or closure) can be coerced into.
type FnTraitType struct {
        Base
        Kind   string // "Fn", "FnMut", or "FnOnce"
        Params []Type
        Ret    Type
}

func (*FnTraitType) isType() {}

type GenericTypeParam struct {
        Base
        Name string
}

func (*GenericTypeParam) isType() {}

type SelfType struct {
        Base
}

func (*SelfType) isType() {}

type UnitType struct {
        Base
}

func (*UnitType) isType() {}

// ComptimeTypeArg is a compile-time value expression used as a type
// argument (e.g. `16` in `FixedBuffer[u8, 16]`). It wraps an Expr
// that must evaluate to a compile-time integer. It satisfies the
// ast.Type interface so it can appear in NamedType.Args alongside
// regular type arguments.
type ComptimeTypeArg struct {
        Base
        Expr Expr
}

func (*ComptimeTypeArg) isType() {}

// ProjectionType is an associated-type projection: `Self::Item`, `T::Item`, or
// the explicit `<T as Iterator>::Item` (PRD p3-02). It is a type *expression*
// that names a type the trait declares and the selected impl supplies, so it has
// no layout of its own: sema reduces it to the concrete type of the impl that
// trait resolution selects (`resolveProjection`), and a projection that names no
// declared associated type, or whose qualifier names no type, is
// E-ASSOC-PROJECT.
type ProjectionType struct {
        Base
        // Qualifier is the type the projection is taken through, when it was
        // written as a type (`<Vec[i32] as Iterator>::Item`). It is nil for the
        // path spellings, whose qualifier is a bare name in QualifierName.
        Qualifier Type
        // QualifierName is the written qualifier for the path spellings: "Self",
        // or the type parameter / declared type name (`T::Item`).
        QualifierName string
        // Trait is the trait named in the explicit `<T as Trait>` spelling, and
        // "" for the path spellings, whose trait is deduced from the qualifier's
        // bounds (or from the impl being checked, for `Self`).
        Trait string
        // Name is the associated type, e.g. "Item".
        Name string
}

func (*ProjectionType) isType() {}

type Stmt interface {
        Node
        isStmt()
}

type Block struct {
        Base
        Stmts []Stmt
}

func (*Block) isStmt() {}

type LetStmt struct {
        Base
        IsMut      bool
        IsComptime bool
        Pattern    Pattern
        Type       Type   // optional type annotation
        Init       Expr
}

func (*LetStmt) isStmt() {}
func (*LetStmt) isItem() {}

type ExprStmt struct {
        Base
        X    Expr
        Semi bool
}

func (*ExprStmt) isStmt() {}

type ReturnStmt struct {
        Base
        Value Expr // nil for bare return
}

func (*ReturnStmt) isStmt() {}

type BreakStmt struct {
        Base
        Value Expr
        Label string
}

func (*BreakStmt) isStmt() {}

type ContinueStmt struct {
        Base
        Label string
}

func (*ContinueStmt) isStmt() {}

type AssignStmt struct {
        Base
        Target Expr
        Op     string // "=", "+=", etc.
        Value  Expr
}

func (*AssignStmt) isStmt() {}

type WhileStmt struct {
        Base
        Cond Expr
        Body *Block
        Label string
}

func (*WhileStmt) isStmt() {}

type LoopStmt struct {
        Base
        Body  *Block
        Label string
}

func (*LoopStmt) isStmt() {}

type ForStmt struct {
        Base
        Pattern Pattern
        Iter    Expr
        Body    *Block
        Label   string
}

func (*ForStmt) isStmt() {}

type IfStmt struct {
        Base
        Cond Expr
        Then *Block
        Else Stmt // either *Block or *IfStmt
}

func (*IfStmt) isStmt() {}

// ComptimeIfStmt is a compile-time conditional: `comptime if cond { ... }`.
// The condition is evaluated at compile time. If true, the Then block is
// emitted. If false, the Else block (if present) is emitted. The
// non-selected branch is NOT type-checked or emitted.
type ComptimeIfStmt struct {
        Base
        Cond Expr
        Then *Block
        Else Stmt // either *Block or nil
}

func (*ComptimeIfStmt) isStmt() {}

// ComptimeForStmt is a compile-time loop: `comptime for i in 0..N { ... }`.
// The loop is unrolled at compile time. Each iteration's body is emitted
// with the loop variable substituted by its concrete value.
type ComptimeForStmt struct {
        Base
        VarName string
        Lo      Expr
        Hi      Expr
        // Step is the optional `..step` of the domain, nil when absent (step 1).
        Step Expr
        Body *Block
}

func (*ComptimeForStmt) isStmt() {}

type MatchStmt struct {
        Base
        Scrutinee Expr
        Arms      []MatchArm
}

func (*MatchStmt) isStmt() {}

// ArmOrigin records where a match arm came from. `if let` and `while let` are
// sugar over `match` (see parser_statements.go), so the match the parser builds
// holds one arm the user wrote and one arm the failure path needs; this field is
// how a later stage tells the two apart without re-parsing anything.
type ArmOrigin uint8

const (
        // ArmWritten is an arm the user wrote as `pattern => body`.
        ArmWritten ArmOrigin = iota
        // ArmLetElse is the `else` branch of an `if let`: the arm the success
        // pattern falls through to. It is real user source, so a diagnostic
        // naming it is a diagnostic naming the `else`.
        ArmLetElse
        // ArmLetFallthrough is an arm the compiler wrote and the user did not:
        // the empty failure arm of an `if let` with no `else`, and the `break`
        // arm of a `while let`. Nothing the user wrote can be unreachable
        // because of it, so the exhaustiveness checker stays quiet about it.
        ArmLetFallthrough
)

type MatchArm struct {
        Span    diagnostics.Span
        Pattern Pattern
        Guard   Expr
        Body    *Block
        Origin  ArmOrigin
}

// ---- Patterns ----

type Pattern interface {
        Node
        isPattern()
}

type IdentPattern struct {
        Base
        Name    string
        IsMut   bool
        IsRef   bool
        IsWild  bool
}

func (*IdentPattern) isPattern() {}

type LitPattern struct {
        Base
        Value Expr // integer / string / bool literal
}

func (*LitPattern) isPattern() {}

type TuplePattern struct {
        Base
        Subs []Pattern
        // HasRest is true when the pattern contains a `..` rest element, e.g.
        // `(first, ..)` or `(.., last)`. RestIndex is the position among Subs
        // at which the rest sits (the number of Subs written before it), so a
        // sub at index i < RestIndex binds field i and a sub at index
        // i > RestIndex binds the field (len(Subs)-1-i) from the end.
        HasRest   bool
        RestIndex int
}

func (*TuplePattern) isPattern() {}

// ArrayPattern is a bracketed sequence pattern in a `let`, e.g. `[a, b]`,
// `[head, ..tail]` or `[..]`. It destructures an array, a slice or a `Vec` by
// position; the `..` rest element (at most one) stands for the elements the
// pattern does not name and binds a view of them.
type ArrayPattern struct {
        Base
        Subs []Pattern
        // HasRest / RestIndex have the same meaning as in TuplePattern: RestIndex
        // is the number of written subs before the `..`, so a sub at index i
        // binds element i when i < RestIndex and the element (len(Subs)-1-i)
        // from the end otherwise.
        HasRest   bool
        RestIndex int
        // RestName is the name written after the rest marker, as in
        // `[head, ..tail]`, or "" for a bare `..` that only stands for the
        // unnamed elements. The rest collects the remaining elements as a
        // `&[T]` view.
        RestName string
}

func (*ArrayPattern) isPattern() {}

type StructPattern struct {
        Base
        Path  []string
        Fields []StructPatternField
        HasRest bool
}

func (*StructPattern) isPattern() {}

type StructPatternField struct {
        Span    diagnostics.Span
        Name    string
        Sub     Pattern
        IsShorthand bool
}

type EnumPattern struct {
        Base
        Path     []string
        Subs     []Pattern
        HasParen bool
        IsUnit   bool // unit variant without parens
        // TurbofishTypeArgs holds explicit type arguments written on a path
        // segment of a pattern, e.g. `Shape::Circle[i32](r)` or
        // `Maybe[i32]::Just(x)`. The scrutinee's type already determines the
        // variant's field types, so these are only validated, not required.
        TurbofishTypeArgs []Type
        // TurbofishArgs holds the raw turbofish arguments (type or comptime
        // value), as on Ident.
        TurbofishArgs []TurbofishArg
        // HasRest / RestIndex mirror TuplePattern: an enum payload pattern such
        // as `Shape::Rect(w, ..)` may ignore the tail of the payload.
        HasRest   bool
        RestIndex int
}

func (*EnumPattern) isPattern() {}

type WildPattern struct {
        Base
}

func (*WildPattern) isPattern() {}

type OrPattern struct {
        Base
        Alts []Pattern
}

func (*OrPattern) isPattern() {}

type RangePattern struct {
        Base
        Lo, Hi Expr
        Inclusive bool
}

func (*RangePattern) isPattern() {}

// ---- Expressions ----

type Expr interface {
        Node
        isExpr()
}

type Ident struct {
        Base
        Path []string // for a::b::c
        // TurbofishTypeArgs holds explicit type arguments for generic calls:
        // Stack::make[i32](args) -> TurbofishTypeArgs = [i32]
        TurbofishTypeArgs []Type
        // TurbofishArgs holds the raw turbofish args as expressions, preserving
        // whether each was a type or a value. This is used by the comptime
        // parameter system to distinguish type args (T) from value args (N = 3).
        // Each entry is either an ast.Type (wrapped) or an ast.Expr.
        // The checker uses TurbofishTypeArgs for back-compat; TurbofishArgs
        // is checked first when present.
        TurbofishArgs []TurbofishArg
}

// TurbofishArg is one argument in a turbofish `[T, 3, U]` list.
// It is either a type (IsType == true, Type is set) or a comptime
// value (IsType == false, Expr is set).
type TurbofishArg struct {
        Span  diagnostics.Span
        IsType bool
        Type  Type
        Expr  Expr
}

func (*Ident) isExpr() {}

type IntLit struct {
	Base
	Raw string
	// Value is the literal's magnitude as a signed 64-bit integer. It is the
	// exact value for every literal up to i64::MAX; for a larger magnitude it
	// holds the low 64 bits reinterpreted and Big is set, so the exact value
	// must be taken from UVal (see Mag).
	Value int64
	// UVal is the literal's exact magnitude, valid up to u64::MAX. It is set
	// by the parser for every literal it accepts, including the ones that do
	// not fit in int64 (`18446744073709551615u64`), which Value cannot carry.
	UVal uint64
	// Big reports that the magnitude does not fit in int64 (UVal > i64::MAX).
	// Only an unsigned 64-bit target can represent such a literal, so Value
	// must not be read as its value when Big is set.
	Big bool
}

func (*IntLit) isExpr() {}

// Mag returns the literal's exact magnitude. It is valid up to u64::MAX, which
// is the range the parser accepts (`18446744073709551616` is rejected there).
// Literals built programmatically with only Value set (the meta package's
// expansions and the tests) fall back to Value, so Mag is always defined.
func (l *IntLit) Mag() uint64 {
	if l.Big {
		return l.UVal
	}
	if l.UVal != 0 || l.Value == 0 {
		return l.UVal
	}
	if l.Value < 0 {
		return uint64(-l.Value)
	}
	return uint64(l.Value)
}

type FloatLit struct {
        Base
        Raw   string
        Value float64
}

func (*FloatLit) isExpr() {}

type StringLit struct {
        Base
        Value string
}

func (*StringLit) isExpr() {}

// ByteStringLit is a byte string literal: `b"GET \r\n"` and its raw form
// `br#"..."#`. The two spellings produce the same node because, once the bytes
// are decoded, they denote the same value - the difference is only whether
// escapes were processed, which the lexer has already settled.
//
// Bytes holds the decoded content, so it may be any byte sequence, including one
// that is not valid UTF-8: that is the whole point of the form (PRD p3-06
// section 16 - a byte string must not be implicitly interpreted as text). The
// checker gives it the type `[u8; N]`, with N = len(Bytes) known at compile
// time, which is what section 8 means by "literal length is known at compile
// time"; a `&[u8]` is obtained through the ordinary array-to-slice coercion.
type ByteStringLit struct {
        Base
        Bytes []byte
}

func (*ByteStringLit) isExpr() {}

// InterpString is an f"..." interpolated string. Parts is an alternating
// list of literal text and embedded expressions; the parser produces one
// element per piece in source order.
type InterpString struct {
        Base
        Parts []InterpPart
}

type InterpPart struct {
        Span diagnostics.Span
        IsExpr bool
        Text   string // when !IsExpr
        Expr   Expr   // when IsExpr
        Format string // optional format spec, e.g. "{x:02x}"
        // FormatSpan covers the spec text after the ':' (and the ':' itself is
        // excluded), so a diagnostic about an unsupported spec underlines the
        // spec the reader wrote rather than the whole f-string. It is the zero
        // Span when the part has no spec.
        FormatSpan diagnostics.Span
}

func (*InterpString) isExpr() {}

type BoolLit struct {
        Base
        Value bool
}

func (*BoolLit) isExpr() {}

type CharLit struct {
        Base
        Value rune
}

func (*CharLit) isExpr() {}

type UnitLit struct {
        Base
}

func (*UnitLit) isExpr() {}

type ArrayLit struct {
        Base
        Elems []Expr
        // Repeated form [val; count]
        RepeatVal Expr
        RepeatCnt Expr
}

func (*ArrayLit) isExpr() {}

type TupleLit struct {
        Base
        Elems []Expr
}

func (*TupleLit) isExpr() {}

type BinaryExpr struct {
        Base
        Op    string
        L, R  Expr
}

func (*BinaryExpr) isExpr() {}

type UnaryExpr struct {
        Base
        Op string
        X  Expr
}

func (*UnaryExpr) isExpr() {}

type RefExpr struct {
        Base
        Inner Expr
        IsMut bool
}

func (*RefExpr) isExpr() {}

type DerefExpr struct {
        Base
        Inner Expr
}

func (*DerefExpr) isExpr() {}

type CallExpr struct {
        Base
        Callee Expr
        Args   []Expr
        // RawArgs preserves the original call-argument structure: each
        // entry is either positional or named (with a non-empty Name).
        // The semantic analyzer binds RawArgs to the callee's parameter
        // list — filling in defaults and reordering as needed — and
        // populates Args with the canonical positional order for the
        // backend. When RawArgs is empty, Args is the source of truth
        // (back-compat for code paths that bypass the binder).
        RawArgs []CallArg
}

func (*CallExpr) isExpr() {}

// CallArg represents a single argument at a call site. It is either
// positional (Name == "") or named (Name == "param_name"). The Span
// captures the original source location for diagnostics; for named
// args, the span covers the `name: expr` pair.
type CallArg struct {
        Span diagnostics.Span
        Name string // empty for positional args
        Expr Expr
}

type MethodCallExpr struct {
        Base
        Recv     Expr
        Method   string
        Args     []Expr
        // RawArgs preserves the original call-argument structure for
        // method calls, exactly as on CallExpr. The semantic analyzer
        // binds RawArgs to the method's parameter list (excluding the
        // receiver) and populates Args with the canonical positional
        // order.
        RawArgs     []CallArg
        GenericArgs []Type
}

func (*MethodCallExpr) isExpr() {}

type FieldExpr struct {
        Base
        Recv  Expr
        Field string
}

func (*FieldExpr) isExpr() {}

type IndexExpr struct {
        Base
        Recv Expr
        Idx  Expr
}

func (*IndexExpr) isExpr() {}

// SliceExpr is a range written in index position: `xs[lo..hi]`, `xs[lo..=hi]`,
// `xs[..hi]`, `xs[lo..]`, `xs[..]` and the stepped spelling `xs[lo..hi..step]`.
//
// It is a node of its own rather than an IndexExpr holding a RangeExpr because
// the two produce different things: an index yields one element, a slice yields
// a view of the whole subsequence. Lo and Hi are nil when that end is open (the
// collection's own bound), and Step is nil unless the `..step` component is
// written.
type SliceExpr struct {
        Base
        Recv      Expr
        Lo        Expr
        Hi        Expr
        Inclusive bool
        Step      Expr
}

func (*SliceExpr) isExpr() {}

type IfExpr struct {
        Base
        Cond Expr
        Then *Block
        Else *Block
}

func (*IfExpr) isExpr() {}

type MatchExpr struct {
        Base
        Scrutinee Expr
        Arms      []MatchArm
}

func (*MatchExpr) isExpr() {}

type BlockExpr struct {
        Base
        Block *Block
}

func (*BlockExpr) isExpr() {}

// ForExpr is a `for` loop in *expression* position: a loop whose body values
// are collected, e.g. `let doubled = for x in scores { x * 2 }`.
//
// A statement `for` is a `ForStmt` and discards its body values; the same
// spelling where a value is consumed produces this node instead, and its value
// is a `Vec<T>` holding one element per iteration. `while` and `loop` have no
// expression form, because either may run zero times and then has no body value
// to produce: `let v = while c { .. }` is reported by the parser with
// E-EXPR-EMPTY rather than silently yielding a unit.
type ForExpr struct {
        Base
        Pattern Pattern
        Iter    Expr
        Body    *Block
}

func (*ForExpr) isExpr() {}

type ClosureExpr struct {
        Base
        Params  []Param
        Ret     Type
        Body    Expr // either *Block or single expr
        IsMove  bool // `move |x| ...` — takes ownership of captures
        IsAsync bool // `async |x| ...` — async closure (v1: not fully supported)
}

func (*ClosureExpr) isExpr() {}

type AwaitExpr struct {
        Base
        Inner Expr
}

func (*AwaitExpr) isExpr() {}

// TryExpr represents the `?` operator applied to an expression. At
// type-check time, the inner expression must have type Result<T, E>.
// If it is Ok, the ? yields T. If it is Err, the enclosing function
// returns the Err value early. The enclosing function's return type
// must be Result<U, E2> where E2 is compatible with E (after Result
// coercion), or must be E itself (for fallible functions returning
// the bare error type — not yet supported).
type TryExpr struct {
        Base
        Inner Expr
}

func (*TryExpr) isExpr() {}

// CatchClause is one `catch <binding>: <Type> { ... }` handler of a try/catch
// (PRD p3-08). Binding is the name the error value is visible under inside
// Body; it is empty for the `_` spelling, which catches the error without
// naming it.
type CatchClause struct {
        Base
        Binding  string
        BindSpan diagnostics.Span
        ErrType  Type
        Body     *Block
}

// TryCatch is `try { } catch e: T { } catch e2: U { } finally { }`.
//
// It satisfies both Stmt and Expr on purpose. Unlike `if` and `match`, which
// have separate statement and expression nodes, a try block's statement form
// and its expression form are the same construct with the same grammar and the
// same lowering: the only difference is whether the value is used. One node
// means the parser, the checker and the emitter each have one path to keep
// right, and it is what lets a trailing `try` deliver a block's value (see
// checkBlock).
//
// Lowering keeps PRD p3-08's "no unwinding" promise: there is no setjmp, no
// longjmp and no exception table. The body's `?` sites know their error type at
// compile time, so the checker selects the matching catch clause statically and
// codegen branches to it.
type TryCatch struct {
        Base
        Body    *Block
        Catches []CatchClause
        Finally *Block // nil when the form has no `finally`
}

func (*TryCatch) isStmt() {}
func (*TryCatch) isExpr() {}

// WithBinding is one `name = expr` clause of a `with` statement.
type WithBinding struct {
        Base
        // Name is the bound resource. It is never `_`: a resource nothing names
        // cannot be acquired into anything the cleanup can release.
        Name string
        // IsMut records the `mut` spelling. The binding is immutable otherwise,
        // as PRD p3-09 section 8 asks.
        IsMut bool
        // Value is the acquire expression. It is evaluated exactly once,
        // before the body.
        Value Expr
}

// WithStmt is `with a = e1, b = e2 { body }` (PRD p3-09).
//
// It is a *statement*, which is what Python's `with` is: the construct exists
// to scope a side effect, and PRD p3-09 never asks for a value. That is a
// deliberate departure from `try`, whose node is both a statement and an
// expression because PRD p3-08 does ask for its value; the two constructs
// therefore have different shapes rather than one shared shape that would have
// to lie about one of them.
//
// Bindings acquire in source order and release in reverse order, so the first
// resource named is the last one closed. Cleanup runs on every exit edge:
// normal completion, an escaping `?`, an early `return`, and `break`/`continue`
// out of the body.
type WithStmt struct {
        Base
        Bindings []WithBinding
        Body     *Block
}

func (*WithStmt) isStmt() {}

type MoveExpr struct {
        Base
        Inner Expr
}

func (*MoveExpr) isExpr() {}

type CastExpr struct {
        Base
        X    Expr
        Type Type
}

func (*CastExpr) isExpr() {}

type AssignExpr struct {
        Base
        Target Expr
        Op     string
        Value  Expr
}

func (*AssignExpr) isExpr() {}

// RangeExpr is a range written as a value: `lo..hi`, `lo..=hi` and the stepped
// `lo..hi..step`. Kova has no first-class range value, so a range is only
// meaningful as the domain of a `for` loop (see sema.checkForRange) or as the
// index of a slice expression (see SliceExpr); using one anywhere else is
// rejected with E-TYPE-005.
type RangeExpr struct {
        Base
        Lo, Hi Expr
        Inclusive bool
        Step      Expr
}

func (*RangeExpr) isExpr() {}

type TupleFieldExpr struct {
        Base
        Recv Expr
        Idx  int // 0-based tuple field index
}

func (*TupleFieldExpr) isExpr() {}

// StructLit is a struct literal: Path { field: value, ... }
type StructLit struct {
        Base
        Path   []string
        Fields []StructLitField
        // TurbofishTypeArgs holds the explicit type arguments of a generic struct
        // literal written with a turbofish, e.g. `Box2[i32] { v: 1 }`.
        TurbofishTypeArgs []Type
        // TurbofishArgs holds the raw turbofish arguments (each is either a type
        // or a comptime value), preserving what TurbofishTypeArgs flattens away.
        TurbofishArgs []TurbofishArg
}

// StructLitField is one initializer in a struct literal.
type StructLitField struct {
        Span  diagnostics.Span
        Name  string
        Value Expr
}

func (*StructLit) isExpr() {}

// MacroDef defines a declarative macro: `macro name($a:expr) { body }`.
type MacroDef struct {
        Base
        Name       string
        Params     []MacroParam // fragment parameters
        Body       []Expr       // template body (sequence of expressions)
}

// MacroParam is a single parameter in a macro definition.
type MacroParam struct {
        Name      string // e.g. "$a"
        Fragment  string // e.g. "expr", "ident", "ty", "tt"
        // IsRepetition marks this parameter as a repetition capture:
        // $($name:frag),*  or  $($name:frag);*  or  $($name:frag)+ .
        // When true, Values will hold the list of matched fragments at
        // expansion time (populated by ExpandMacro).
        IsRepetition bool
        Separator    string // separator between repetitions (",", ";", "+", etc.)
        // MinCount is the minimum number of repetitions required.
        // 0 for `*` (zero or more), 1 for `+` (one or more).
        MinCount int
}

func (*MacroDef) isItem() {}

type MacroCallExpr struct {
        Base
        Name  string // e.g. "vec", "format"
        Args  []Expr // tokens, parsed later
        Raw   string
}

func (*MacroCallExpr) isExpr() {}

// MacroRepeatExpr is a repetition inside a macro body: $($var ...)sep*
// It expands by repeating the inner template once per captured value
// of $var, joining the results with the separator.
type MacroRepeatExpr struct {
        Base
        Var       string  // the $name being repeated (without leading $)
        Separator string  // optional separator between expansions
        // Body is the template that gets repeated. The $name inside Body
        // gets substituted with each captured value in turn.
        Body Expr
}

func (*MacroRepeatExpr) isExpr() {}

type PanicExpr struct {
        Base
        Msg Expr
}

func (*PanicExpr) isExpr() {}

// ComprehensionClause is one `for pattern in iter` clause of a comprehension,
// together with the `if` filters written after it. A clause may carry more than
// one filter (`[.. for x in xs if p if q]` keeps the elements both accept) and a
// comprehension may carry more than one clause (`[.. for x in xs for y in ys]`
// is the cross product), so a comprehension is a list of these rather than a
// single header.
type ComprehensionClause struct {
        Pattern Pattern // the binding pattern (e.g. `x`)
        Iter    Expr    // the iterable expression
        Filters []Expr  // the `if` guards, in source order (empty when there are none)
}

// ComprehensionKind names the four comprehensions. They differ in the bracket
// that opens them and so in the collection the result is:
//
//      [expr for x in xs]     CompList  -> Vec[T]
//      {expr for x in xs}     CompSet   -> Set[T]
//      {key: val for x in xs} CompMap   -> HashMap[K, V]
//      (expr for x in xs)     CompTuple -> a fixed-length tuple
//
// The lexer hands the three bracket kinds to the parser as different tokens, so
// the kind is decided where the form is written and travels with the node; every
// later stage switches on it once, in one place, rather than re-deriving the
// collection from the result type.
type ComprehensionKind int

const (
        CompList  ComprehensionKind = iota // [expr for ...]
        CompSet                            // {expr for ...}
        CompMap                            // {key: val for ...}
        CompTuple                          // (expr for ...)
)

// String is the spelling the diagnostics use for a kind.
func (k ComprehensionKind) String() string {
        switch k {
        case CompSet:
                return "set"
        case CompMap:
                return "map"
        case CompTuple:
                return "tuple"
        }
        return "list"
}

// ComprehensionExpr represents the comprehension forms listed on
// ComprehensionKind, with one or more `for` clauses. Clauses are ordered as
// written, and each may see the variables the clauses before it bound.
//
// Expr is the value each iteration contributes: the pushed element for a list or
// a set, the value of an entry for a map, and one tuple element for a tuple
// comprehension. Key is the map form's key expression and is nil for every other
// kind.
type ComprehensionExpr struct {
        Base
        Kind    ComprehensionKind
        Key     Expr                   // map form only: the key expression
        Expr    Expr                   // the value expression
        Clauses []*ComprehensionClause // one entry per `for`, outermost first
}

func (*ComprehensionExpr) isExpr() {}
