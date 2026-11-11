package sema

import (
        "github.com/kova/kova-compiler/pkg/ast"
        "github.com/kova/kova-compiler/pkg/diagnostics"
)

// HIR node types. These mirror the AST but with type information attached
// and references resolved to concrete symbols.

// Function is a HIR function (top-level or method).
type Function struct {
        Name       string
        Path       string // mangled name like "module::func"
        Params     []*LocalVar
        RetType    *Type // external return type (Future<T> for async, T otherwise)
        InternalRet *Type // for async fns: the T inside Future<T>; same as RetType for sync fns
        Body       *Block
        Visibility ast.Visibility
        IsAsync    bool
        HasAwaits  bool // true if the body contains at least one await expression
        IsComptime bool
        IsExtern   bool
        IsMethod   bool
        IsGeneric  bool                 // true if this function has generic type params
        GenericParams []ast.GenericParam // AST generic params (for inference)
        Impl       *Impl                // back-ref to the impl block (for generic method mono)
        Receiver   *LocalVar // for methods
        Owner      *NamedType // for methods
        Attrs      []ast.Attribute
        Generics   []*TypeParam
        WhereSpan  diagnostics.Span
        Span       diagnostics.Span
        Decl       *ast.FnDecl // back-ref for codegen convenience
        LLVMName   string      // mangled LLVM symbol name
}

// ModulePath returns the module-path prefix of the function's mangled
// Path (everything before the last "::"). For a top-level function in
// the root module (Path == "name"), returns the empty string.
func (f *Function) ModulePath() string {
        if f == nil {
                return ""
        }
        // Walk backwards looking for the last "::".
        // e.g. "std::string::is_valid_utf8" -> "std::string"
        //      "main" -> ""
        idx := -1
        for i := len(f.Path) - 1; i >= 0; i-- {
                if f.Path[i] == ':' && i > 0 && f.Path[i-1] == ':' {
                        idx = i - 1
                        break
                }
        }
        if idx < 0 {
                return ""
        }
        return f.Path[:idx]
}

// LocalVar is a function-local binding.
type LocalVar struct {
        Name    string
        Type    *Type
        IsMut   bool
        IsRef   bool
        IsComptime bool
        Index   int // slot number for codegen
        Span    diagnostics.Span
        // Static is the `static` item this reference names, when it names one.
        // A static has no stack slot: the emitter loads and stores the
        // module-level global of that name instead, which is why the reference
        // travels here rather than in the frame's varSlots.
        Static *Static
        // NeedsHeapSlot records that some closure captures this local by
        // reference, so the closure's environment stores its *address*. A
        // stack slot dies with the frame, and nothing checks that the closure
        // does too, so the emitter moves such a local onto the managed heap at
        // the point of the first capture (pkg/codegen/llvm/
        // emitter_capture_box.go). The value is then kept alive by the
        // collector for as long as the environment that holds it is reachable.
        NeedsHeapSlot bool
}

// Static is a top-level static or const.
type Static struct {
        Name     string
        Path     string
        Type     *Type
        Value    Expr
        IsMut    bool
        IsConst  bool
        IsComptime bool
        Span     diagnostics.Span
        Decl     *ast.StaticDecl
        // Mod is the module that declares the static. Its declared type is
        // resolved in that module, so a type name that is only visible there
        // (`static buf: Buf`) still resolves, and a read from another module
        // finds the type already filled in (see checker.resolveStaticDeclaredType).
        Mod *Module
        // TypeDone records that Type has been resolved from Decl.Type, so the
        // pre-pass that resolves every static's declared type before any body
        // is checked and checkStatic's own resolution cannot report the same
        // unresolvable type twice.
        TypeDone bool
        // LLVMName is the symbol the storage is emitted as. It is fixed at
        // resolve time so a use lowered in another module still names the same
        // global.
        LLVMName string
}

// Const is a compile-time-only constant.
//
// A `const` item is lowered once, before any function body, and every use of
// its name folds to the literal it stands for (checker_const.go). Value holds
// that literal once it has been lowered; Decl keeps the AST declaration the
// initializer is lowered from, and Mod records the module the constant is
// declared in, so the initializer is resolved in the module that owns it even
// when a body in another module is the first thing to use the name.
type Const struct {
	Name  string
	Path  string
	Type  *Type
	Value Expr
	Span  diagnostics.Span
	// Decl is the AST declaration (nil for a synthetic Const).
	Decl *ast.ConstDecl
	// Mod is the module the constant was declared in.
	Mod *Module
	// evaluating guards against a constant that is defined in terms of itself
	// (`const A: i32 = A`, or a cycle through several constants): the
	// initializer would otherwise be lowered while Value is still unset.
	evaluating bool
	// evaluated records that the initializer has been lowered, successfully or
	// not, so a second use does not lower it again and report the same
	// diagnostics twice.
	evaluated bool
}

// Struct is a HIR struct type.
type Struct struct {
        Named      *NamedType
        Decl       *ast.StructDecl
        Span       diagnostics.Span
}

// Enum is a HIR enum type.
type Enum struct {
        Named *NamedType
        Decl  *ast.EnumDecl
        Span  diagnostics.Span
}

// Trait is a HIR trait declaration.
type Trait struct {
        Named *NamedType
        Decl  *ast.TraitDecl
        Span  diagnostics.Span
}

// Impl is a HIR impl block.
type Impl struct {
	Trait  *NamedType
	Owner  *NamedType
	Methods []*Function
	Decl   *ast.ImplDecl
	Span   diagnostics.Span
	// TraitKey is the sanitized source spelling of the implemented trait,
	// including its type arguments (e.g. "From_IoErr_" for `From<IoErr>`).
	// It is empty for an inherent impl. resolveImplMethods appends it to the
	// LLVM symbol of every method, so two legitimately distinct impls of one
	// trait for one owner type get distinct symbols instead of duplicated
	// ones that make llc reject the module ("invalid redefinition of
	// function").
	TraitKey string
	// MethodsResolved is set once resolveImplMethods has attached this impl's
	// methods to its owner. It keeps the registration idempotent, which
	// matters because the checker pre-resolves every module's impls before
	// checking bodies and checkModule then revisits its own module.
	MethodsResolved bool
	// AssocTypes holds the concrete type of each associated type this impl
	// binds (`type Item = i32`), keyed by the associated type's name (PRD
	// p3-02). resolveAssocBindings fills it, seeding the trait's defaults
	// first, so a projection taken through this impl reduces to exactly what
	// the impl supplies. It is nil for an inherent impl, which binds no
	// associated type.
	AssocTypes map[string]*Type
	// AssocResolved is set once resolveAssocBindings has run, so the
	// pre-resolution pass and checkModule's revisit cannot resolve (and
	// diagnose) the same impl twice.
	AssocResolved bool
}

// TypeAlias is a HIR type alias.
type TypeAlias struct {
        Name   string
        Target *Type
        Span   diagnostics.Span
}

// Use is a use declaration (kept for completeness).
type Use struct {
        Path string
        Span diagnostics.Span
}

// Block is a HIR block: a sequence of statements whose last expr (if any)
// is the block's value.
type Block struct {
        Stmts []Stmt
        Expr  Expr    // trailing expression, may be nil
        Type  *Type   // type of the block (Unit if no trailing expr)
        Span  diagnostics.Span
}

// Stmt is a HIR statement.
type Stmt interface {
        stmtNode()
        Span() diagnostics.Span
}

// Expr is a HIR expression.
type Expr interface {
        exprNode()
        Type() *Type
        Span() diagnostics.Span
}

// ---- Statements ----

type LetStmt struct {
        SpanV diagnostics.Span
        Name  string
        Ty    *Type
        Init  Expr
        IsMut bool
        IsComptime bool
        Var   *LocalVar
}

func (*LetStmt) stmtNode() {}
func (s *LetStmt) Span() diagnostics.Span { return s.SpanV }

type ExprStmt struct {
        SpanV diagnostics.Span
        X     Expr
}

func (*ExprStmt) stmtNode() {}
func (s *ExprStmt) Span() diagnostics.Span { return s.SpanV }

type ReturnStmt struct {
        SpanV diagnostics.Span
        Value Expr
}

func (*ReturnStmt) stmtNode() {}
func (s *ReturnStmt) Span() diagnostics.Span { return s.SpanV }

type BreakStmt struct {
        SpanV diagnostics.Span
        Value Expr
}

func (*BreakStmt) stmtNode() {}
func (s *BreakStmt) Span() diagnostics.Span { return s.SpanV }

type ContinueStmt struct {
        SpanV diagnostics.Span
}

func (*ContinueStmt) stmtNode() {}
func (s *ContinueStmt) Span() diagnostics.Span { return s.SpanV }

type AssignStmt struct {
        SpanV  diagnostics.Span
        Target Expr
        Op     string
        Value  Expr
}

func (*AssignStmt) stmtNode() {}
func (s *AssignStmt) Span() diagnostics.Span { return s.SpanV }

type IfStmt struct {
        SpanV diagnostics.Span
        Cond  Expr
        Then  *Block
        Else  *Block // may be nil
}

func (*IfStmt) stmtNode() {}
func (s *IfStmt) Span() diagnostics.Span { return s.SpanV }

type WhileStmt struct {
        SpanV diagnostics.Span
        Cond  Expr
        Body  *Block
}

func (*WhileStmt) stmtNode() {}
func (s *WhileStmt) Span() diagnostics.Span { return s.SpanV }

type LoopStmt struct {
        SpanV diagnostics.Span
        Body  *Block
}

func (*LoopStmt) stmtNode() {}
func (s *LoopStmt) Span() diagnostics.Span { return s.SpanV }

type ForStmt struct {
        SpanV diagnostics.Span
        Var   *LocalVar
        Iter  Expr
        Body  *Block
        // Range is set for a numeric range loop (`for i in lo..hi` / `lo..=hi`).
        // It is an alternative to Iter: the two bounds are ordinary runtime
        // expressions evaluated once before the loop, and Var is bound to each
        // integer from Lo up to (but not including, or including for `..=`) Hi.
        // Iter is nil in that case. See checkForRange.
        Range *ForRange

        // Collect is set when the loop is a *value* (`let vs = for x in xs {
        // .. }`, see ForExpr): the body values are pushed into a `Vec<T>` whose
        // hidden binding this is, and the value of the loop is that vector. The
        // emitter allocates the vector and registers its slot for this Var, so
        // no other pass has to know the collection exists. It is nil for a
        // statement `for`, which discards its body values.
        Collect *LocalVar
        // CollectTy is the type of the collected vector (`Vec<T>`) and
        // CollectElem the type of one element (T, the body's value type). Both
        // are nil exactly when Collect is nil.
        CollectTy   *Type
        CollectElem *Type
}

// ForRange holds the bounds of a numeric range loop. Lo and Hi are lowered at
// the loop variable's type, so the backend can emit a single induction-variable
// loop over them.
type ForRange struct {
        Lo, Hi    Expr
        // Step is set for a `lo..hi..step` domain and nil for the ordinary
        // `lo..hi` / `lo..=hi` one, whose step is 1.
        Step Expr
        Inclusive bool
        ElemTy    *Type
}

func (*ForStmt) stmtNode() {}
func (s *ForStmt) Span() diagnostics.Span { return s.SpanV }

// ComptimeIfStmt is a compile-time conditional whose condition has been
// evaluated to true/false. If true, only the Then block is lowered; if
// false, only the Else block (if present). The non-selected branch is
// NOT included in the HIR — it's compiled out.
type ComptimeIfStmt struct {
        SpanV diagnostics.Span
        Result bool
        Then  *Block
        Else  *Block // may be nil
}

func (*ComptimeIfStmt) stmtNode() {}
func (s *ComptimeIfStmt) Span() diagnostics.Span { return s.SpanV }

// ComptimeForStmt is a compile-time loop that has been unrolled.
// Body contains the unrolled statements (one copy per iteration).
type ComptimeForStmt struct {
        SpanV diagnostics.Span
        Body  *Block
}

func (*ComptimeForStmt) stmtNode() {}
func (s *ComptimeForStmt) Span() diagnostics.Span { return s.SpanV }

type MatchStmt struct {
        SpanV     diagnostics.Span
        Scrutinee Expr
        Arms      []MatchArm
        // Ty is the match's result type: the join of the result types of the
        // arms that yield a value (see checkMatchArms). It is set when a match
        // statement stands in a block's trailing position and is converted into
        // a MatchExpr by checkBlock.
        Ty *Type
        // Exhaustive is true when control can never reach the end of the
        // match without matching an arm: either the scrutinee type has a
        // finite set of constructors and the arms cover every one of them, or
        // an arm is irrefutable (a binding or the wildcard `_`). The emitter
        // uses it to choose between `unreachable` (dead code) and a real
        // runtime failure (a panic) on the no-arm-matched path.
        Exhaustive bool
}

func (*MatchStmt) stmtNode() {}
func (s *MatchStmt) Span() diagnostics.Span { return s.SpanV }
func (s *MatchStmt) Type() *Type { return s.Ty }

type MatchArm struct {
        // Span is the source span of the whole arm (pattern through body).
        // It carries the location used by unreachable-arm diagnostics.
        Span    diagnostics.Span
        Pattern Pattern
        Guard   Expr
        Body    *Block
        // Origin says whether the arm was written by the user or contributed
        // by an `if let`/`while let` desugaring (see ast.ArmOrigin). The
        // exhaustiveness checker words its warning from it: an unreachable
        // `else` is about the `if let`, and an arm no one wrote is not reported
        // at all.
        Origin ast.ArmOrigin
}

// ---- Expressions ----

type IntLit struct {
	SpanV diagnostics.Span
	// Val is the literal's magnitude as a signed 64-bit integer, mirroring
	// ast.IntLit: it is exact up to i64::MAX, and for a larger magnitude Big is
	// set and UVal carries the exact value (Val then holds the low 64 bits).
	Val  int64
	UVal uint64
	Big  bool
	Ty   *Type
	Raw  string
}

// Mag returns the literal's exact magnitude, valid up to u64::MAX.
func (e *IntLit) Mag() uint64 {
	if e.Big {
		return e.UVal
	}
	if e.UVal != 0 || e.Val == 0 {
		return e.UVal
	}
	if e.Val < 0 {
		return uint64(-e.Val)
	}
	return uint64(e.Val)
}

func (*IntLit) exprNode()   {}
func (e *IntLit) Type() *Type { return e.Ty }
func (e *IntLit) Span() diagnostics.Span { return e.SpanV }

type FloatLit struct {
        SpanV diagnostics.Span
        Val   float64
        Ty    *Type
        // BadSuffix marks a literal whose suffix is not a float literal suffix
        // (`1.5f16`, `1.5f128`). E-TYPE-043 has already been reported at the
        // literal, so the positions it is written in must not report the
        // consequence too: the value keeps the f64 type every unsuffixed float
        // literal has, and `let b: f16 = 1.5f16` would otherwise add
        // "cannot assign f64 to f16" - a second message for the one mistake,
        // blaming the destination the literal was written next to. The reader
        // would then fix the annotation instead of the suffix.
        BadSuffix bool
}

func (*FloatLit) exprNode() {}
func (e *FloatLit) Type() *Type { return e.Ty }
func (e *FloatLit) Span() diagnostics.Span { return e.SpanV }

type BoolLit struct {
        SpanV diagnostics.Span
        Val   bool
        Ty    *Type
}

func (*BoolLit) exprNode() {}
func (e *BoolLit) Type() *Type { return e.Ty }
func (e *BoolLit) Span() diagnostics.Span { return e.SpanV }

type CharLit struct {
        SpanV diagnostics.Span
        Val   rune
        Ty    *Type
}

func (*CharLit) exprNode() {}
func (e *CharLit) Type() *Type { return e.Ty }
func (e *CharLit) Span() diagnostics.Span { return e.SpanV }

// StringLit is a string literal in the program.
type StringLit struct {
        SpanV diagnostics.Span
        Val   string
        IsOwned bool // true if owned String, false if &str
        Ty    *Type
        Index int    // index into Program.Strings for codegen
}

func (*StringLit) exprNode() {}
func (e *StringLit) Type() *Type { return e.Ty }
func (e *StringLit) Span() diagnostics.Span { return e.SpanV }

type UnitLit struct {
        SpanV diagnostics.Span
}

func (*UnitLit) exprNode() {}
func (e *UnitLit) Type() *Type { return nil }
func (e *UnitLit) Span() diagnostics.Span { return e.SpanV }

type VarExpr struct {
        SpanV diagnostics.Span
        Var   *LocalVar
}

func (*VarExpr) exprNode() {}
func (e *VarExpr) Type() *Type { return e.Var.Type }
func (e *VarExpr) Span() diagnostics.Span { return e.SpanV }

// FunctionRefExpr is a HIR expression representing a function name used as
// a value (not called). Its type is TypeFn with the function's params/ret.
// Codegen lowers it to the function's address (@fn_name). When used as a
// callee in a CallExpr, the call dispatches directly to the referenced fn.
type FunctionRefExpr struct {
        SpanV diagnostics.Span
        Fn    *Function
        Ty    *Type
}

func (*FunctionRefExpr) exprNode() {}
func (e *FunctionRefExpr) Type() *Type { return e.Ty }
func (e *FunctionRefExpr) Span() diagnostics.Span { return e.SpanV }

type BinaryExpr struct {
        SpanV diagnostics.Span
        Op    string
        L, R  Expr
        Ty    *Type
        // OperandTy is the type both operands are computed in before the
        // operation is emitted, i.e. the result of numeric promotion
        // (`i32 + i64` computes in i64). It is nil when no operand type was
        // chosen - the boolean operators, and operand pairs with no common
        // numeric type, which keep the historical behaviour of computing in
        // the left operand's type.
        OperandTy *Type
}

func (*BinaryExpr) exprNode() {}
func (e *BinaryExpr) Type() *Type { return e.Ty }
func (e *BinaryExpr) Span() diagnostics.Span { return e.SpanV }

type UnaryExpr struct {
        SpanV diagnostics.Span
        Op    string
        X     Expr
        Ty    *Type
}

func (*UnaryExpr) exprNode() {}
func (e *UnaryExpr) Type() *Type { return e.Ty }
func (e *UnaryExpr) Span() diagnostics.Span { return e.SpanV }

type CallExpr struct {
        SpanV diagnostics.Span
        Callee *Function
        CalleeExpr Expr // for indirect calls through local variables (closures)
        Args  []Expr
        Ty    *Type
        IsBuiltin bool
        BuiltinName string
        // IsFnTraitCall is true when the callee is a dyn Fn/FnMut/FnOnce
        // trait object. Codegen dispatches via vtable: load the "call" fn
        // ptr from the vtable and call it with the data ptr + args.
        IsFnTraitCall bool
}

func (*CallExpr) exprNode() {}
func (e *CallExpr) Type() *Type { return e.Ty }
func (e *CallExpr) Span() diagnostics.Span { return e.SpanV }

type MethodCallExpr struct {
        SpanV diagnostics.Span
        Recv  Expr
        Method *Function
        Args  []Expr
        Ty    *Type
        IsBuiltin bool
        BuiltinName string
}

func (*MethodCallExpr) exprNode() {}
func (e *MethodCallExpr) Type() *Type { return e.Ty }
func (e *MethodCallExpr) Span() diagnostics.Span { return e.SpanV }

type FieldExpr struct {
        SpanV diagnostics.Span
        Recv  Expr
        Field *Field
        Ty    *Type
}

func (*FieldExpr) exprNode() {}
func (e *FieldExpr) Type() *Type { return e.Ty }
func (e *FieldExpr) Span() diagnostics.Span { return e.SpanV }

type IndexExpr struct {
        SpanV diagnostics.Span
        Recv  Expr
        Idx   Expr
        Ty    *Type
}

func (*IndexExpr) exprNode() {}
func (e *IndexExpr) Type() *Type { return e.Ty }
func (e *IndexExpr) Span() diagnostics.Span { return e.SpanV }

// SliceExpr is a slice of a sequence: arrays, slices, Vecs and strings.
//
// Lo and Hi are nil when that end of the range is open, in which case the
// codegen uses the sequence's own length; Inclusive means Hi names the last
// included element (`..=`) rather than the first excluded one (`..`). Ty is the
// resulting view: `&[T]` for an array, slice or Vec, `&str` for a string. The
// element type is Ty.Elem for the slice forms.
//
// StaticLen records the sequence's length when the checker knows it (an array's
// `[T; N]`), and 0 otherwise; the codegen still emits the runtime bounds check
// for a length it knows, so the two cannot disagree about a constant that turns
// out to be out of range.
type SliceExpr struct {
        SpanV     diagnostics.Span
        Recv      Expr
        Lo        Expr
        Hi        Expr
        Inclusive bool
        Step      Expr
        Ty        *Type
}

func (*SliceExpr) exprNode() {}
func (e *SliceExpr) Type() *Type { return e.Ty }
func (e *SliceExpr) Span() diagnostics.Span { return e.SpanV }

type RefExpr struct {
        SpanV diagnostics.Span
        Inner Expr
        IsMut bool
        // IsAutoRef marks a reference the checker inserted for a method call
        // whose declared receiver is `&self` / `&mut self` (see
        // checker.receiverArgFor), as opposed to one the user wrote. It changes
        // nothing in the emitter - an auto-reference is lowered exactly like a
        // written `&` - and nothing rejects a program on the strength of it. The
        // marker records provenance: this reference is a temporary that ends with
        // the call, rather than one a local binding holds. `m.bump(); m.bump()` on
        // `fn bump(&mut self)` is accepted either way.
        IsAutoRef bool
        Ty        *Type
}

func (*RefExpr) exprNode() {}
func (e *RefExpr) Type() *Type { return e.Ty }
func (e *RefExpr) Span() diagnostics.Span { return e.SpanV }

type DerefExpr struct {
        SpanV diagnostics.Span
        Inner Expr
        Ty    *Type
}

func (*DerefExpr) exprNode() {}
func (e *DerefExpr) Type() *Type { return e.Ty }
func (e *DerefExpr) Span() diagnostics.Span { return e.SpanV }

type ArrayLit struct {
        SpanV     diagnostics.Span
        Elems     []Expr
        RepeatVal Expr
        RepeatCnt Expr
        Ty        *Type
        // FromByteString marks an array built from a byte string literal
        // `b"..."` (PRD p3-06). The value is an ordinary `[u8; N]` and behaves
        // like one everywhere; the marker exists so a position that requires
        // *text* can say "a byte string is bytes, not text" (E-BYTES-TYPE)
        // instead of reporting a bare `cannot assign [u8; 3] to &str`.
        FromByteString bool
}

func (*ArrayLit) exprNode() {}
func (e *ArrayLit) Type() *Type { return e.Ty }
func (e *ArrayLit) Span() diagnostics.Span { return e.SpanV }

type TupleLit struct {
        SpanV diagnostics.Span
        Elems []Expr
        Ty    *Type
}

func (*TupleLit) exprNode() {}
func (e *TupleLit) Type() *Type { return e.Ty }
func (e *TupleLit) Span() diagnostics.Span { return e.SpanV }

type StructLit struct {
        SpanV  diagnostics.Span
        Named  *NamedType
        Fields []StructLitField
        Ty     *Type
}

type StructLitField struct {
        Field *Field
        Value Expr
}

func (*StructLit) exprNode() {}
func (e *StructLit) Type() *Type { return e.Ty }
func (e *StructLit) Span() diagnostics.Span { return e.SpanV }

type CastExpr struct {
        SpanV diagnostics.Span
        X     Expr
        Ty    *Type
}

func (*CastExpr) exprNode() {}
func (e *CastExpr) Type() *Type { return e.Ty }
func (e *CastExpr) Span() diagnostics.Span { return e.SpanV }

type IfExpr struct {
        SpanV diagnostics.Span
        Cond  Expr
        Then  *Block
        Else  *Block
        Ty    *Type
}

func (*IfExpr) exprNode() {}
func (e *IfExpr) Type() *Type { return e.Ty }
func (e *IfExpr) Span() diagnostics.Span { return e.SpanV }

type BlockExpr struct {
        SpanV diagnostics.Span
        Block *Block
        Ty    *Type
}

// ForExpr is a `for` loop used as a value (PRD p2-06): the loop is an ordinary
// ForStmt whose Collect binding receives one element per iteration, and the
// expression's value is that collected `Vec<T>`. Keeping the loop itself a
// ForStmt means there is one loop lowering rather than two - the emitter's
// `for` path runs unchanged and pushes the body's value when Collect is set -
// so an array, a slice, a `Vec`, a string and a numeric range all collect with
// the iteration rules they already have.
type ForExpr struct {
        SpanV diagnostics.Span
        Loop  *ForStmt
        Ty    *Type
}

func (*ForExpr) exprNode()   {}
func (e *ForExpr) Type() *Type { return e.Ty }
func (e *ForExpr) Span() diagnostics.Span { return e.SpanV }

func (*BlockExpr) exprNode() {}
func (e *BlockExpr) Type() *Type { return e.Ty }
func (e *BlockExpr) Span() diagnostics.Span { return e.SpanV }

type MatchExpr struct {
        SpanV     diagnostics.Span
        Scrutinee Expr
        Arms      []MatchArm
        Ty        *Type
        // Exhaustive mirrors MatchStmt.Exhaustive: true when no path through
        // the match can fall off the end without matching an arm, so the
        // no-arm-matched block the emitter generates is dead code.
        Exhaustive bool
}

func (*MatchExpr) exprNode() {}
func (e *MatchExpr) Type() *Type { return e.Ty }
func (e *MatchExpr) Span() diagnostics.Span { return e.SpanV }

type InterpExpr struct {
        SpanV diagnostics.Span
        Parts []InterpPart
        Ty    *Type
}

type InterpPart struct {
        IsExpr bool
        Text   string
        Expr   Expr
        Format string
        // SpecSpan covers the format spec the reader wrote, when Format is not
        // empty: it is where a spec diagnostic points.
        SpecSpan diagnostics.Span
        // HasSpec is set by the checker once the spec has been validated against
        // the interpolated expression's type. Codegen must not act on a spec
        // that failed validation, so it keys on this rather than on Format being
        // non-empty.
        HasSpec bool
        // SpecFields is the validated spec decoded into the integers the runtime
        // helpers take (see FormatSpec.Fields and std/runtime/format.kova).
        SpecFields FormatFields
}

func (*InterpExpr) exprNode() {}
func (e *InterpExpr) Type() *Type { return e.Ty }
func (e *InterpExpr) Span() diagnostics.Span { return e.SpanV }

type AwaitExpr struct {
        SpanV diagnostics.Span
        Inner Expr
        Ty    *Type
}

func (*AwaitExpr) exprNode() {}
func (e *AwaitExpr) Type() *Type { return e.Ty }
func (e *AwaitExpr) Span() diagnostics.Span { return e.SpanV }

// TryExpr is the HIR for the `?` operator. The Inner expression must
// have type Result<T, E>. The TryExpr's type is T (the Ok value type).
// At codegen, we extract is_ok; if false, we build a Result<Unit, E>
// (via Err coercion) and return early from the enclosing function.
// The enclosing function's return type must be Result<U, E2> where E2
// is compatible with E.
type TryExpr struct {
        SpanV diagnostics.Span
        Inner Expr
        Ty    *Type // T (the Ok value type)
        // ErrType is the Result's E (extracted from Inner.Type().Output).
        ErrType *Type
        // FnResultType is the enclosing function's declared return type
        // (a Result<U, E2>). Used by codegen to rebuild the early-return
        // value as Result<Unit, E2>.
        FnResultType *Type
        // Conv, when non-nil, is the user-declared `impl From<E> for E2`
        // conversion the checker selected because the inner error type E
        // differs from the enclosing function's error type E2. Codegen calls
        // Conv.Fn to produce the E2 value it returns to the caller; when Conv
        // is nil the only conversions available are the built-in field
        // coercions (&str <-> String and recursive Result/Option rebuilds)
        // handled by coerceFieldValue.
        Conv *FromImpl
        // Catch, when non-nil, is the `try` clause this `?` transfers to
        // instead of returning from the enclosing function (PRD p3-08). The
        // checker selects it statically: the inner error type is known here,
        // so catch dispatch needs no run-time type tag. Codegen branches to
        // that clause's block after storing the error value and running the
        // `finally` blocks of the try regions the `?` is leaving.
        Catch *CatchClause
}

func (*TryExpr) exprNode() {}
func (e *TryExpr) Type() *Type { return e.Ty }
func (e *TryExpr) Span() diagnostics.Span { return e.SpanV }

// ComprehensionClause is one `for pattern in iter` clause of a comprehension:
// the iterable, the loop variable its pattern bound, and the `if` guards written
// after it. The clauses are ordered as written; a clause's iterable and filters
// were resolved in the scope the clauses before it created.
type ComprehensionClause struct {
        Iter    Expr      // the iterable (an array, a slice, a Vec or a string)
        Var     *LocalVar // the loop variable
        Filters []Expr    // the guards, in source order (empty when there are none)
}

// ComprehensionKind is the AST's spelling of the four comprehension forms. The
// checker copies it into the HIR node so codegen can pick the accumulator and the
// insert without re-deriving them from the result type, and so a reader of either
// stage sees the same four names.
type ComprehensionKind = ast.ComprehensionKind

const (
        CompList  = ast.CompList  // [expr for ...]   -> Vec[T]
        CompSet   = ast.CompSet   // {expr for ...}   -> Set[T]
        CompMap   = ast.CompMap   // {key: val for ...} -> HashMap[K, V]
        CompTuple = ast.CompTuple // (expr for ...)   -> (T, T, ...)
)

// ComprehensionExpr is one of the four comprehension forms lowered to the
// collection it names: a Vec<T>, a Set<T>, a HashMap<K, V> or a fixed-length
// tuple. At codegen time each emits the same nested loops over the clauses,
// differing only in the accumulator and in what one iteration stores in it.
type ComprehensionExpr struct {
        SpanV   diagnostics.Span
        Kind    ComprehensionKind    // which collection Ty is
        Key     Expr                 // map form only: the key expression
        Expr    Expr                 // the value one iteration contributes
        Clauses []ComprehensionClause // one entry per `for`, outermost first
        Ty      *Type                 // the result type
}

func (*ComprehensionExpr) exprNode() {}
func (e *ComprehensionExpr) Type() *Type { return e.Ty }
func (e *ComprehensionExpr) Span() diagnostics.Span { return e.SpanV }

type EnumLit struct {
        SpanV   diagnostics.Span
        Named   *NamedType
        Variant int // index into NamedType.Variants
        Args    []Expr
        Ty      *Type
}

func (*EnumLit) exprNode() {}
func (e *EnumLit) Type() *Type { return e.Ty }
func (e *EnumLit) Span() diagnostics.Span { return e.SpanV }

type BuiltinExpr struct {
        SpanV diagnostics.Span
        Name  string // e.g. "print", "println", "len", "panic"
        Args  []Expr
        Ty    *Type
        // Unresolved records which generic slot(s) of a built-in enum
        // constructor (ok_ctor / err_ctor / none) are still unknown because
        // the source did not supply explicit type arguments and the payload
        // alone is not enough to determine them. Such slots are represented
        // by the unit type as a placeholder until the surrounding context
        // (let annotation, function return type, call argument, …) resolves
        // them through tryCoerce. It is a bitmask of CtorHoleElem /
        // CtorHoleOutput; zero for every other builtin.
        Unresolved int
}

func (*BuiltinExpr) exprNode() {}
func (e *BuiltinExpr) Type() *Type { return e.Ty }
func (e *BuiltinExpr) Span() diagnostics.Span { return e.SpanV }

// CoerceExpr wraps a concrete value into a trait object (dyn Trait).
// At codegen time, this boxes the value (heap-allocates + stores) and
// builds a fat pointer { vtable, data_ptr } referencing the vtable
// for the concrete type's impl of the trait.
type CoerceExpr struct {
        SpanV diagnostics.Span
        Inner Expr
        Ty    *Type // the target dyn Trait type
        // Trait is the trait being coerced to.
        Trait *NamedType
        // ConcreteType is the static type of Inner (the type whose impl provides the vtable).
        ConcreteType *Type
        // IsUpcast is true when this is a trait upcast (dyn SubTrait -> dyn SuperTrait).
        // In this case, Inner is already a fat pointer and we just adjust the vtable.
        IsUpcast bool
        // SourceConcreteType records the original concrete type for upcasts.
        // When upcasting dyn Pet -> dyn Animal, this is the concrete type (e.g. Dog)
        // that originally implemented Pet. Used to look up the Animal vtable.
        SourceConcreteType *NamedType
        // IsClosureToFn is true when coercing a TypeClosure fat pointer to a TypeFn
        // function pointer. Codegen generates a per-site thunk + global pair that
        // captures the closure's { fn_ptr, env_ptr } so the resulting function pointer
        // can be called like a regular TypeFn.
        IsClosureToFn bool
        // IsFnTraitObj is true when coercing a TypeFn or TypeClosure value to a
        // dyn Fn/FnMut/FnOnce trait object. Codegen builds a vtable with a single
        // "call" entry and wraps the callable as { vtable, data }.
        IsFnTraitObj bool
        // SrcType is the static type of Inner for Fn trait object coercion
        // (TypeFn or TypeClosure). Used by codegen to pick the right call thunk.
        SrcType *Type
        // IsStrRefToString is true when coercing a &str value to an owned
        // String. Codegen allocates a fresh GC buffer and copies the bytes.
        IsStrRefToString bool
        // IsStringToStrRef is true when coercing an owned String to a &str
        // view. Codegen just extracts the first two fields of the String
        // {i8*, i64, i64} struct to produce a {i8*, i64} value.
        IsStringToStrRef bool
        // IsResultErrRebuild is true when coercing Result<T, Unit> (the
        // default Ok-constructed type) to Result<T, F>. Codegen rebuilds
        // the value with the target's F type as a zeroinitializer in the
        // err slot.
        IsResultErrRebuild bool
        // IsResultOkRebuild is true when coercing Result<Unit, E> (the
        // default Err-constructed type) to Result<T, E>. Codegen rebuilds
        // the value with the target's T type as a zeroinitializer in the
        // ok slot.
        IsResultOkRebuild bool
        // IsSliceFromRef is true when coercing a reference to a whole array
        // (`&[T; N]`) or to a `Vec[T]` into a slice (`&[T]`). The two have
        // different representations: a slice is the fat pointer
        // { i8* data, i64 len }, while a reference to an array (or to a Vec)
        // is a bare pointer to the aggregate, so codegen has to build the
        // fat pointer - the array pointer as the data word plus the array's
        // static length, or the Vec's own data/len fields in the dynamic
        // case - instead of reinterpreting the pointer as a slice struct.
        // Inner.Type() records which of the two sources it is.
        IsSliceFromRef bool
}

func (*CoerceExpr) exprNode() {}
func (e *CoerceExpr) Type() *Type { return e.Ty }
func (e *CoerceExpr) Span() diagnostics.Span { return e.SpanV }

// ---- Patterns ----

// ClosureExpr is a HIR closure expression. It represents a closure
// that has been type-checked. The closure's body is checked in a
// scope containing the closure parameters and captured variables.
//
// Capturing closures: the closure's generated function takes an
// environment pointer as its first parameter. The environment is a
// compiler-generated struct with one field per captured variable.
// The closure value is a fat pointer: { fn_ptr, env_ptr }.
//
// Non-capturing closures: no environment is allocated. The closure
// value is just a function pointer (env_ptr is null).
type ClosureExpr struct {
        SpanV    diagnostics.Span
        Params   []*LocalVar
        RetType  *Type
        Body     Expr
        Ty       *Type  // TypeFn or TypeClosure
        FnName   string // generated function name for codegen
        IsMove   bool
        IsAsync  bool
        // Captures records the variables captured from enclosing scopes.
        // Each entry maps the captured variable to its capture mode.
        Captures []Capture
        // EnvType is the LLVM struct type of the environment (nil if no captures).
        EnvType  *Type
        // HasEnv is true if the closure has captures (environment != empty).
        HasEnv   bool
}

// Capture describes a single variable captured by a closure.
type Capture struct {
        Var   *LocalVar
        Mode  CaptureMode
        // EnvIndex is the field index in the environment struct.
        EnvIndex int
}

// CaptureMode describes how a variable is captured by a closure.
type CaptureMode int

const (
        CaptureByValue   CaptureMode = iota // copies/moves the value into the env
        CaptureByRef                        // stores a &T reference in the env
        CaptureByMutRef                      // stores a &mut T reference in the env
)

func (*ClosureExpr) exprNode() {}
func (e *ClosureExpr) Type() *Type { return e.Ty }
func (e *ClosureExpr) Span() diagnostics.Span { return e.SpanV }

// ---- Patterns ----

type Pattern interface {
        patternNode()
}

type IdentPat struct {
        Name  string
        Var   *LocalVar
        IsMut bool
        IsRef bool
}

func (*IdentPat) patternNode() {}

// WildPat is the irrefutable wildcard pattern `_`.
//
// Rejected marks a pattern that could not be checked at all: checkPattern
// lowers an invalid enum/builtin/struct pattern (arity mismatch, unknown
// variant, wrong scrutinee type) to this placeholder so that the rest of the
// arm can still be checked. Such a placeholder is *not* a catch-all. Reading
// it as one made the exhaustiveness pass report one bogus `unreachable match
// arm` warning per following arm, plus a bogus `missing variant` error on top
// of the diagnostic that explains the rejection.
type WildPat struct {
	Rejected bool
}

func (*WildPat) patternNode() {}

type LitPat struct {
        Value Expr
}

func (*LitPat) patternNode() {}

type TuplePat struct {
        Subs []Pattern
        // HasRest / RestIndex mirror ast.TuplePattern: the rest element at
        // RestIndex stands for the fields the pattern does not name.
        HasRest   bool
        RestIndex int
}

func (*TuplePat) patternNode() {}

// SeqPat matches a *sequence* - an array, a slice or a `Vec` - by position
// (PRD p2-07). It is the `match`-arm counterpart of the `let [a, b] = xs` binding
// form: the same bracketed syntax, but every element pattern may be refutable and
// the arity is a run-time test, so a pattern whose length does not hold simply
// does not match instead of being rejected at compile time.
//
// Subs holds the element patterns written, in order. The `..` rest, when present,
// sits at RestIndex and stands for the elements the pattern does not name; it may
// bind a name, which receives the remaining elements as a `&[T]` view of the
// scrutinee's own storage (RestVar, nil when the rest is a bare `..`). Nothing is
// copied, so a rest binding never allocates.
//
// StaticLen is the scrutinee's compile-time length for an array and -1 for a slice
// or a `Vec`, whose length is only known at run time; ElemTy is the element type
// and SeqTy the scrutinee's own sequence type.
type SeqPat struct {
	Subs      []Pattern
	HasRest   bool
	RestIndex int
	RestVar   *LocalVar
	ElemTy    *Type
	SeqTy     *Type
	StaticLen int
}

func (*SeqPat) patternNode() {}

type StructPat struct {
        Named   *NamedType
        Fields  []StructPatField
        HasRest bool
}

type StructPatField struct {
        Name string
        Sub  Pattern
        Var  *LocalVar
}

func (*StructPat) patternNode() {}

type EnumPat struct {
        Named   *NamedType
        Variant int
        Subs    []Pattern
        IsUnit  bool
        // HasRest / RestIndex mirror ast.EnumPattern: an enum payload pattern
        // such as `Shape::Rect(w, ..)` ignores the tail of the payload.
        HasRest   bool
        RestIndex int
}

func (*EnumPat) patternNode() {}

// BuiltinVariantPat matches a built-in Result or Option variant.
// Variant is one of: "Ok", "Err", "Some", "None".
// For "Ok" and "Some", Subs has one entry bound to the value field.
// For "Err", Subs has one entry bound to the error field.
// For "None", Subs is empty.
type BuiltinVariantPat struct {
        Variant string // "Ok", "Err", "Some", "None"
        Subs    []Pattern
}

func (*BuiltinVariantPat) patternNode() {}

type OrPat struct {
        Alts []Pattern
}

func (*OrPat) patternNode() {}

// CatchClause is one checked `catch e: T { ... }` handler of a TryCatch.
type CatchClause struct {
        SpanV   diagnostics.Span
        Binding *LocalVar // nil when the clause was written as `catch _: T`
        ErrType *Type
        Body    *Block
        // Unreachable is set when an earlier clause of the same `try` already
        // catches ErrType. The clause is still lowered (it is dead, not
        // wrong); the checker has already reported it as E-TRY-UNREACH.
        Unreachable bool
}

// TryCatch is the HIR for `try { } catch e: T { } finally { }` (PRD p3-08).
//
// It is both a Stmt and an Expr: the statement form is the same construct with
// its value discarded, which is why one node and one lowering serve both.
// There is no unwinding anywhere in this lowering - no setjmp, no longjmp, no
// landing pads. The body's `?` sites carry the error type they can produce, the
// checker selects the clause that catches it, and codegen emits a branch.
type TryCatch struct {
        SpanV   diagnostics.Span
        Body    *Block
        Catches []*CatchClause
        Finally *Block // nil when the source has no `finally`
        Ty      *Type  // value type: the body's, or a catch block's
        // ErrTypes holds the error types the body can fail with, in the order
        // its `?` sites were checked. It is what makes E-TRY-TYPE (a clause
        // naming a type outside this set) and W-TRY-NOERR (the set is empty)
        // decidable without running anything.
        ErrTypes []*Type
}

func (*TryCatch) stmtNode() {}
func (*TryCatch) exprNode() {}
func (s *TryCatch) Span() diagnostics.Span { return s.SpanV }
func (s *TryCatch) Type() *Type            { return s.Ty }
