// Package meta implements Kova's metaprogramming system.
package meta

import (
        "fmt"
        "sync/atomic"

        "github.com/kova/kova-compiler/pkg/ast"
        "github.com/kova/kova-compiler/pkg/diagnostics"
)

const (
        AttrInline            = "inline"
        AttrDerive            = "derive"
        AttrDeprecated        = "deprecated"
        AttrAttribute         = "attribute"
        AttrAnnotation        = "annotation"
        AttrProcMacro         = "proc_macro"
        AttrDeriveMacro       = "derive_macro"
        AttrAttrMacro         = "attr_macro"
        AttrFuncMacro         = "func_macro"
        AttrAnnotationProcessor = "annotation_processor"
        AttrCfg               = "cfg"
)

func IsBuiltinAttr(name string) bool {
        switch name {
        case AttrInline, AttrDerive, AttrDeprecated, AttrAttribute, AttrAnnotation,
                AttrProcMacro, AttrDeriveMacro, AttrAttrMacro, AttrFuncMacro,
                AttrAnnotationProcessor, AttrCfg:
                return true
        }
        return false
}

// macroHygieneCounter is a process-wide counter that assigns a unique ID
// to each macro expansion. The ID is appended to binding-occurrence names
// introduced by the macro body so that they cannot collide with names
// from the call site or from sibling expansions.
var macroHygieneCounter uint64

type MacroDef struct {
        Name   string
        Params []ast.MacroParam
        Body   []ast.Expr
        Span   diagnostics.Span
}

type MacroTable struct{ macros map[string]*MacroDef }

func NewMacroTable() *MacroTable { return &MacroTable{macros: make(map[string]*MacroDef)} }
func (mt *MacroTable) Register(md *MacroDef)                        { mt.macros[md.Name] = md }
func (mt *MacroTable) Lookup(name string) *MacroDef                 { return mt.macros[name] }

func CollectMacros(files []*ast.File, mt *MacroTable) {
        for _, f := range files {
                for _, item := range f.Items {
                        if md, ok := item.(*ast.MacroDef); ok {
                                mt.Register(&MacroDef{Name: md.Name, Params: md.Params, Body: md.Body, Span: md.S})
                        }
                }
        }
}

type AnnotationSchema struct {
        Name   string
        Fields []AnnotationField
}

// AnnotationField describes a single field of an @annotation struct.
// FieldType holds the AST type expression declared on the struct field
// (e.g. &str, i32, bool). It is used by ValidateAttribute to type-check
// the values supplied in an actual attribute usage.
type AnnotationField struct {
        Name     string
        Required bool
        FieldType ast.Type
}

type AnnotationTable struct{ schemas map[string]*AnnotationSchema }

func NewAnnotationTable() *AnnotationTable { return &AnnotationTable{schemas: make(map[string]*AnnotationSchema)} }

// Has reports whether an `@annotation` type of that name was declared. It is
// how the decorator pass (PRD p3-10) tells a decorator reference apart from a
// user-authored annotation, which belongs to the metaprogramming surface and
// is applied before decoration.
func (t *AnnotationTable) Has(name string) bool {
        _, ok := t.schemas[name]
        return ok
}

func CollectAnnotations(files []*ast.File, at *AnnotationTable) {
        for _, f := range files {
                for _, item := range f.Items {
                        if sd, ok := item.(*ast.StructDecl); ok && sd.IsAttribute {
                                schema := &AnnotationSchema{Name: sd.Name}
                                for _, fld := range sd.Fields {
                                        schema.Fields = append(schema.Fields, AnnotationField{
                                                Name:      fld.Name,
                                                Required:  fld.Default == nil,
                                                FieldType: fld.Type,
                                        })
                                }
                                at.schemas[sd.Name] = schema
                        }
                }
        }
}

func ValidateAttribute(attr ast.Attribute, at *AnnotationTable) string {
        if IsBuiltinAttr(attr.Name) { return "" }
        if schema, ok := at.schemas[attr.Name]; ok {
                provided := make(map[string]bool)
                for _, kv := range attr.Args { provided[kv.Key] = true }
                for _, f := range schema.Fields {
                        if f.Required && !provided[f.Name] {
                                return fmt.Sprintf("annotation '%s' is missing required field '%s'", attr.Name, f.Name)
                        }
                }
                for _, kv := range attr.Args {
                        found := false
                        var schemaField *AnnotationField
                        for i := range schema.Fields {
                                if schema.Fields[i].Name == kv.Key {
                                        found = true
                                        schemaField = &schema.Fields[i]
                                        break
                                }
                        }
                        if !found { return fmt.Sprintf("annotation '%s' has no field '%s'", attr.Name, kv.Key) }
                        // Type-check the provided value against the declared field type.
                        if schemaField != nil && kv.Value != nil {
                                if errMsg := checkAnnotationValueType(attr.Name, kv.Key, schemaField.FieldType, kv.Value); errMsg != "" {
                                        return errMsg
                                }
                        }
                }
                return ""
        }
        return ""
}

// checkAnnotationValueType validates that an attribute argument's literal
// value matches the declared field type. We support a small set of
// primitive literal types (i32/i64/usize, f32/f64, bool, &str, String)
// which covers the practical use cases for compile-time annotation fields.
func checkAnnotationValueType(annotName, fieldName string, expected ast.Type, value ast.Expr) string {
        if expected == nil {
                return ""
        }
        expectedKind := annotationTypeKind(expected)
        gotKind := inferLitKind(value)
        // If we cannot infer the value's kind (e.g. complex expression),
        // skip the check rather than producing a false positive.
        if gotKind == "" || expectedKind == "" {
                return ""
        }
        // Treat integer kinds interchangeably (i32 vs i64 vs usize).
        if isIntegerKind(expectedKind) && isIntegerKind(gotKind) {
                return ""
        }
        // Treat &str and String as compatible for annotation field purposes.
        if (expectedKind == "str" || expectedKind == "String") && (gotKind == "str" || gotKind == "String") {
                return ""
        }
        if expectedKind != gotKind {
                return fmt.Sprintf("annotation '%s' field '%s' expects type %s, got %s",
                        annotName, fieldName, annotationTypeName(expected), annotationValueTypeName(value))
        }
        return ""
}

// annotationTypeKind reduces an AST type expression to a simple kind tag.
func annotationTypeKind(t ast.Type) string {
        switch v := t.(type) {
        case *ast.PrimitiveType:
                return v.Name
        case *ast.NamedType:
                if len(v.Path) == 1 {
                        return v.Path[0]
                }
        case *ast.RefType:
                if pt, ok := v.Inner.(*ast.PrimitiveType); ok && pt.Name == "str" {
                        return "str"
                }
        }
        return ""
}

// annotationTypeName renders the declared field type for error messages.
func annotationTypeName(t ast.Type) string {
        if t == nil { return "?" }
        switch v := t.(type) {
        case *ast.PrimitiveType:
                return v.Name
        case *ast.NamedType:
                if len(v.Path) > 0 { return v.Path[len(v.Path)-1] }
        case *ast.RefType:
                return "&" + annotationTypeName(v.Inner)
        }
        return "?"
}

// inferLitKind returns a simple type-kind tag for a literal expression.
// Returns "" for non-literal expressions (which are skipped).
func inferLitKind(e ast.Expr) string {
        switch v := e.(type) {
        case *ast.IntLit:
                return "i32"
        case *ast.FloatLit:
                return "f64"
        case *ast.BoolLit:
                return "bool"
        case *ast.StringLit:
                return "str"
        case *ast.UnaryExpr:
                if v.Op == "-" {
                        return inferLitKind(v.X)
                }
        case *ast.InterpString:
                return "String"
        }
        return ""
}

// annotationValueTypeName renders a human-readable name for a literal value.
func annotationValueTypeName(e ast.Expr) string {
        switch e.(type) {
        case *ast.IntLit:
                return "integer"
        case *ast.FloatLit:
                return "float"
        case *ast.BoolLit:
                return "bool"
        case *ast.StringLit:
                return "&str"
        case *ast.InterpString:
                return "String"
        }
        return "expression"
}

func isIntegerKind(k string) bool {
        switch k {
        case "i8", "i16", "i32", "i64", "isize", "u8", "u16", "u32", "u64", "usize":
                return true
        }
        return false
}

// ExpandMacro expands a macro invocation with the given args. It supports
// both simple positional parameters and repetition parameters
// (declared as $($x:frag),* ). Repetition captures consume all remaining
// args; the captured values are spliced into the macro body wherever a
// MacroRepeatExpr node references the same variable name.
func ExpandMacro(md *MacroDef, args []ast.Expr) (ast.Expr, string) {
        // Walk parameters and bind args. Non-repetition params consume one arg;
        // repetition params consume all remaining args.
        subst := make(map[string]ast.Expr)
        repStst := make(map[string][]ast.Expr)
        argIdx := 0
        for _, param := range md.Params {
                if param.IsRepetition {
                        if argIdx > len(args) {
                                if param.MinCount > 0 {
                                        return nil, fmt.Sprintf("macro '%s' repetition $%s requires at least %d value(s)",
                                                md.Name, param.Name, param.MinCount)
                                }
                                repStst[param.Name] = nil
                        } else {
                                repStst[param.Name] = append([]ast.Expr{}, args[argIdx:]...)
                                argIdx = len(args)
                        }
                        continue
                }
                if argIdx >= len(args) {
                        return nil, fmt.Sprintf("macro '%s' expects %d positional argument(s), got %d",
                                md.Name, countPositional(md.Params), len(args))
                }
                subst[param.Name] = args[argIdx]
                argIdx++
        }
        if len(md.Body) == 0 {
                return &ast.UnitLit{}, ""
        }
        // Check minimum repetition counts.
        for _, param := range md.Params {
                if !param.IsRepetition || param.MinCount == 0 {
                        continue
                }
                if len(repStst[param.Name]) < param.MinCount {
                        return nil, fmt.Sprintf("macro '%s' repetition $%s requires at least %d value(s), got %d",
                                md.Name, param.Name, param.MinCount, len(repStst[param.Name]))
                }
        }
        result := substituteWithRep(md.Body[len(md.Body)-1], subst, repStst)
        // Apply hygiene: rename binding-occurrence identifiers introduced by
        // the macro body so they cannot collide with call-site identifiers.
        // Free variables (references to outer-scope names) are left unchanged.
        ctxID := atomic.AddUint64(&macroHygieneCounter, 1)
        result = hygienize(result, ctxID)
        return result, ""
}

func countPositional(params []ast.MacroParam) int {
        n := 0
        for _, p := range params {
                if !p.IsRepetition {
                        n++
                }
        }
        return n
}

func copySubst(m map[string]ast.Expr) map[string]ast.Expr {
        out := make(map[string]ast.Expr, len(m))
        for k, v := range m {
                out[k] = v
        }
        return out
}

// substituteWithRep applies ordinary substitution AND splices
// MacroRepeatExpr nodes into their parent containers (TupleLit, ArrayLit,
// CallExpr). When a MacroRepeatExpr appears as a direct child of one of
// those containers, the container's children list grows to include one
// entry per captured value.
func substituteWithRep(e ast.Expr, subst map[string]ast.Expr, repStst map[string][]ast.Expr) ast.Expr {
        if e == nil {
                return nil
        }
        switch v := e.(type) {
        case *ast.MacroRepeatExpr:
                // Standalone repetition: expand to a TupleLit of substituted bodies.
                values := repStst[v.Var]
                if len(values) == 0 {
                        return &ast.UnitLit{Base: v.Base}
                }
                elems := make([]ast.Expr, len(values))
                for i, val := range values {
                        childSubst := copySubst(subst)
                        childSubst[v.Var] = val
                        elems[i] = substituteWithRep(v.Body, childSubst, repStst)
                }
                return &ast.TupleLit{Base: v.Base, Elems: elems}
        case *ast.TupleLit:
                return &ast.TupleLit{Base: v.Base, Elems: spliceChildren(v.Elems, subst, repStst)}
        case *ast.ArrayLit:
                return &ast.ArrayLit{Base: v.Base, Elems: spliceChildren(v.Elems, subst, repStst),
                        RepeatVal: substituteWithRep(v.RepeatVal, subst, repStst),
                        RepeatCnt: substituteWithRep(v.RepeatCnt, subst, repStst)}
        case *ast.CallExpr:
                return &ast.CallExpr{
                        Base:   v.Base,
                        Callee: substituteWithRep(v.Callee, subst, repStst),
                        Args:   spliceChildren(v.Args, subst, repStst),
                }
        case *ast.BlockExpr:
                if v.Block == nil {
                        return v
                }
                return &ast.BlockExpr{Base: v.Base, Block: substituteBlockWithRep(v.Block, subst, repStst)}
        case *ast.IfExpr:
                return &ast.IfExpr{Base: v.Base,
                        Cond: substituteWithRep(v.Cond, subst, repStst),
                        Then: substituteBlockWithRep(v.Then, subst, repStst),
                        Else: substituteBlockWithRep(v.Else, subst, repStst)}
        case *ast.ClosureExpr:
                return &ast.ClosureExpr{Base: v.Base, Params: v.Params, Ret: v.Ret,
                        Body: substituteWithRep(v.Body, subst, repStst)}
        }
        return substituteExpr(e, subst)
}

// substituteBlockWithRep walks a Block's statements applying substitution.
func substituteBlockWithRep(b *ast.Block, subst map[string]ast.Expr, repStst map[string][]ast.Expr) *ast.Block {
        if b == nil {
                return nil
        }
        stmts := make([]ast.Stmt, len(b.Stmts))
        for i, s := range b.Stmts {
                stmts[i] = substituteStmtWithRep(s, subst, repStst)
        }
        return &ast.Block{Base: b.Base, Stmts: stmts}
}

func substituteStmtWithRep(s ast.Stmt, subst map[string]ast.Expr, repStst map[string][]ast.Expr) ast.Stmt {
        if s == nil {
                return nil
        }
        switch v := s.(type) {
        case *ast.LetStmt:
                return &ast.LetStmt{Base: v.Base, IsMut: v.IsMut, IsComptime: v.IsComptime,
                        Pattern: v.Pattern, Type: v.Type, Init: substituteWithRep(v.Init, subst, repStst)}
        case *ast.ExprStmt:
                return &ast.ExprStmt{Base: v.Base, Semi: v.Semi, X: substituteWithRep(v.X, subst, repStst)}
        case *ast.ReturnStmt:
                return &ast.ReturnStmt{Base: v.Base, Value: substituteWithRep(v.Value, subst, repStst)}
        case *ast.AssignStmt:
                return &ast.AssignStmt{Base: v.Base, Op: v.Op,
                        Target: substituteWithRep(v.Target, subst, repStst),
                        Value:  substituteWithRep(v.Value, subst, repStst)}
        case *ast.IfStmt:
                return &ast.IfStmt{Base: v.Base, Cond: substituteWithRep(v.Cond, subst, repStst),
                        Then: substituteBlockWithRep(v.Then, subst, repStst),
                        Else: substituteStmtWithRep(v.Else, subst, repStst)}
        case *ast.WhileStmt:
                return &ast.WhileStmt{Base: v.Base, Cond: substituteWithRep(v.Cond, subst, repStst),
                        Body: substituteBlockWithRep(v.Body, subst, repStst), Label: v.Label}
        case *ast.Block:
                return substituteBlockWithRep(v, subst, repStst)
        }
        return s
}

// spliceChildren walks a list of child expressions. For each child that is
// a MacroRepeatExpr, it expands the repetition into multiple children
// (one per captured value). Other children are substituted normally.
func spliceChildren(children []ast.Expr, subst map[string]ast.Expr, repStst map[string][]ast.Expr) []ast.Expr {
        var out []ast.Expr
        for _, c := range children {
                if rep, ok := c.(*ast.MacroRepeatExpr); ok {
                        values := repStst[rep.Var]
                        for _, val := range values {
                                childSubst := copySubst(subst)
                                childSubst[rep.Var] = val
                                out = append(out, substituteWithRep(rep.Body, childSubst, repStst))
                        }
                        continue
                }
                out = append(out, substituteWithRep(c, subst, repStst))
        }
        return out
}

func substituteExpr(e ast.Expr, subst map[string]ast.Expr) ast.Expr {
        if e == nil { return nil }
        switch v := e.(type) {
        case *ast.Ident:
                if len(v.Path) == 1 {
                        if val, ok := subst[v.Path[0]]; ok { return val }
                }
                return v
        case *ast.BinaryExpr:
                return &ast.BinaryExpr{Base: v.Base, Op: v.Op, L: substituteExpr(v.L, subst), R: substituteExpr(v.R, subst)}
        case *ast.UnaryExpr:
                return &ast.UnaryExpr{Base: v.Base, Op: v.Op, X: substituteExpr(v.X, subst)}
        case *ast.RefExpr:
                return &ast.RefExpr{Base: v.Base, IsMut: v.IsMut, Inner: substituteExpr(v.Inner, subst)}
        case *ast.DerefExpr:
                return &ast.DerefExpr{Base: v.Base, Inner: substituteExpr(v.Inner, subst)}
        case *ast.CallExpr:
                newArgs := make([]ast.Expr, len(v.Args))
                for i, a := range v.Args { newArgs[i] = substituteExpr(a, subst) }
                return &ast.CallExpr{Base: v.Base, Callee: substituteExpr(v.Callee, subst), Args: newArgs}
        case *ast.MethodCallExpr:
                newArgs := make([]ast.Expr, len(v.Args))
                for i, a := range v.Args { newArgs[i] = substituteExpr(a, subst) }
                return &ast.MethodCallExpr{Base: v.Base, Recv: substituteExpr(v.Recv, subst), Method: v.Method,
                        Args: newArgs, GenericArgs: v.GenericArgs}
        case *ast.FieldExpr:
                return &ast.FieldExpr{Base: v.Base, Recv: substituteExpr(v.Recv, subst), Field: v.Field}
        case *ast.IndexExpr:
                return &ast.IndexExpr{Base: v.Base, Recv: substituteExpr(v.Recv, subst), Idx: substituteExpr(v.Idx, subst)}
        case *ast.SliceExpr:
                return &ast.SliceExpr{Base: v.Base,
                        Recv:      substituteExpr(v.Recv, subst),
                        Lo:        substituteExpr(v.Lo, subst),
                        Hi:        substituteExpr(v.Hi, subst),
                        Step:      substituteExpr(v.Step, subst),
                        Inclusive: v.Inclusive}
        case *ast.TupleLit:
                newElems := make([]ast.Expr, len(v.Elems))
                for i, e := range v.Elems { newElems[i] = substituteExpr(e, subst) }
                return &ast.TupleLit{Base: v.Base, Elems: newElems}
        case *ast.ArrayLit:
                newElems := make([]ast.Expr, len(v.Elems))
                for i, e := range v.Elems { newElems[i] = substituteExpr(e, subst) }
                return &ast.ArrayLit{Base: v.Base, Elems: newElems,
                        RepeatVal: substituteExpr(v.RepeatVal, subst), RepeatCnt: substituteExpr(v.RepeatCnt, subst)}
        case *ast.BlockExpr:
                if v.Block == nil { return v }
                return &ast.BlockExpr{Base: v.Base, Block: substituteBlock(v.Block, subst)}
        case *ast.IfExpr:
                return &ast.IfExpr{Base: v.Base, Cond: substituteExpr(v.Cond, subst),
                        Then: substituteBlock(v.Then, subst), Else: substituteBlock(v.Else, subst)}
        case *ast.ClosureExpr:
                return &ast.ClosureExpr{Base: v.Base, Params: v.Params, Ret: v.Ret,
                        Body: substituteExpr(v.Body, subst)}
        case *ast.AssignExpr:
                return &ast.AssignExpr{Base: v.Base, Op: v.Op,
                        Target: substituteExpr(v.Target, subst), Value: substituteExpr(v.Value, subst)}
        case *ast.CastExpr:
                return &ast.CastExpr{Base: v.Base, X: substituteExpr(v.X, subst), Type: v.Type}
        case *ast.StructLit:
                fields := make([]ast.StructLitField, len(v.Fields))
                for i, f := range v.Fields {
                        fields[i] = ast.StructLitField{Span: f.Span, Name: f.Name, Value: substituteExpr(f.Value, subst)}
                }
                return &ast.StructLit{Base: v.Base, Path: v.Path, Fields: fields,
                        TurbofishTypeArgs: v.TurbofishTypeArgs, TurbofishArgs: v.TurbofishArgs}
        case *ast.MacroRepeatExpr:
                // If we reach here without going through substituteWithRep,
                // there is no parent container to splice into. Expand to a
                // tuple of the captured values.
                return e
        }
        return e
}

// substituteBlock walks a Block applying substitution to all nested
// statements and expressions.
func substituteBlock(b *ast.Block, subst map[string]ast.Expr) *ast.Block {
        if b == nil { return nil }
        stmts := make([]ast.Stmt, len(b.Stmts))
        for i, s := range b.Stmts {
                stmts[i] = substituteStmt(s, subst)
        }
        return &ast.Block{Base: b.Base, Stmts: stmts}
}

func substituteStmt(s ast.Stmt, subst map[string]ast.Expr) ast.Stmt {
        if s == nil { return nil }
        switch v := s.(type) {
        case *ast.LetStmt:
                return &ast.LetStmt{Base: v.Base, IsMut: v.IsMut, IsComptime: v.IsComptime,
                        Pattern: v.Pattern, Type: v.Type, Init: substituteExpr(v.Init, subst)}
        case *ast.ExprStmt:
                return &ast.ExprStmt{Base: v.Base, Semi: v.Semi, X: substituteExpr(v.X, subst)}
        case *ast.ReturnStmt:
                return &ast.ReturnStmt{Base: v.Base, Value: substituteExpr(v.Value, subst)}
        case *ast.AssignStmt:
                return &ast.AssignStmt{Base: v.Base, Op: v.Op,
                        Target: substituteExpr(v.Target, subst), Value: substituteExpr(v.Value, subst)}
        case *ast.IfStmt:
                return &ast.IfStmt{Base: v.Base, Cond: substituteExpr(v.Cond, subst),
                        Then: substituteBlock(v.Then, subst), Else: substituteStmt(v.Else, subst)}
        case *ast.WhileStmt:
                return &ast.WhileStmt{Base: v.Base, Cond: substituteExpr(v.Cond, subst),
                        Body: substituteBlock(v.Body, subst), Label: v.Label}
        case *ast.Block:
                return substituteBlock(v, subst)
        }
        return s
}

// hygienize applies macro hygiene to an expanded macro body. It walks the
// AST, finds binding occurrences (let-pattern names, closure params, for
// patterns) and renames them to a fresh name (name + "__hyg" + ctxID).
// References within the same lexical scope are updated to use the renamed
// name. References that resolve to outer scopes (free variables) are left
// unchanged so they continue to refer to the call-site environment.
func hygienize(e ast.Expr, ctxID uint64) ast.Expr {
        if e == nil {
                return nil
        }
        h := &hygieneWalker{ctxID: ctxID}
        h.scopes = []map[string]string{make(map[string]string)}
        return h.walkExpr(e, nil)
}

// hygieneWalker carries the per-expansion context ID and a stack of
// renaming scopes. The bottom of the stack represents the macro body's
// top-level scope; each nested Block/Closure pushes a new scope.
type hygieneWalker struct {
        ctxID  uint64
        scopes []map[string]string
}

func (h *hygieneWalker) pushScope() {
        h.scopes = append(h.scopes, make(map[string]string))
}

func (h *hygieneWalker) popScope() {
        if len(h.scopes) > 1 {
                h.scopes = h.scopes[:len(h.scopes)-1]
        }
}

// introduceBinding adds a renaming for the given name in the current
// (topmost) scope and returns the renamed name.
func (h *hygieneWalker) introduceBinding(name string) string {
        renamed := fmt.Sprintf("%s__hyg%d", name, h.ctxID)
        h.scopes[len(h.scopes)-1][name] = renamed
        return renamed
}

// lookupRenamed searches the scope stack (innermost first) for a renaming
// of the given name. Returns the renamed name, or the original name if
// no scope renames it (i.e. it's a free variable referring to the outer
// environment).
func (h *hygieneWalker) lookupRenamed(name string) string {
        for i := len(h.scopes) - 1; i >= 0; i-- {
                if renamed, ok := h.scopes[i][name]; ok {
                        return renamed
                }
        }
        return name
}

// walkExpr walks an expression, applying renamings to identifier references
// and recursing into sub-expressions. The parentStmt parameter is used to
// detect when an Ident is in a binding position (handled by the caller);
// pass nil for the top-level call.
func (h *hygieneWalker) walkExpr(e ast.Expr, _ map[string]bool) ast.Expr {
        if e == nil {
                return nil
        }
        switch v := e.(type) {
        case *ast.Ident:
                if len(v.Path) == 1 {
                        return &ast.Ident{Base: v.Base, Path: []string{h.lookupRenamed(v.Path[0])}, TurbofishTypeArgs: v.TurbofishTypeArgs}
                }
                return v
        case *ast.BinaryExpr:
                return &ast.BinaryExpr{Base: v.Base, Op: v.Op,
                        L: h.walkExpr(v.L, nil),
                        R: h.walkExpr(v.R, nil)}
        case *ast.UnaryExpr:
                return &ast.UnaryExpr{Base: v.Base, Op: v.Op, X: h.walkExpr(v.X, nil)}
        case *ast.RefExpr:
                return &ast.RefExpr{Base: v.Base, IsMut: v.IsMut, Inner: h.walkExpr(v.Inner, nil)}
        case *ast.DerefExpr:
                return &ast.DerefExpr{Base: v.Base, Inner: h.walkExpr(v.Inner, nil)}
        case *ast.CallExpr:
                return &ast.CallExpr{Base: v.Base,
                        Callee: h.walkExpr(v.Callee, nil),
                        Args:   h.walkExprList(v.Args)}
        case *ast.MethodCallExpr:
                return &ast.MethodCallExpr{Base: v.Base, Recv: h.walkExpr(v.Recv, nil),
                        Method: v.Method, Args: h.walkExprList(v.Args), GenericArgs: v.GenericArgs}
        case *ast.FieldExpr:
                return &ast.FieldExpr{Base: v.Base, Recv: h.walkExpr(v.Recv, nil), Field: v.Field}
        case *ast.IndexExpr:
                return &ast.IndexExpr{Base: v.Base, Recv: h.walkExpr(v.Recv, nil), Idx: h.walkExpr(v.Idx, nil)}
        case *ast.TupleFieldExpr:
                return &ast.TupleFieldExpr{Base: v.Base, Recv: h.walkExpr(v.Recv, nil), Idx: v.Idx}
        case *ast.IfExpr:
                return &ast.IfExpr{Base: v.Base,
                        Cond: h.walkExpr(v.Cond, nil),
                        Then: h.walkBlock(v.Then),
                        Else: h.walkBlock(v.Else)}
        case *ast.MatchExpr:
                arms := make([]ast.MatchArm, len(v.Arms))
                for i, a := range v.Arms {
                        h.pushScope()
                        arms[i] = ast.MatchArm{
                                Span:    a.Span,
                                Pattern: h.walkPattern(a.Pattern),
                                Guard:   h.walkExpr(a.Guard, nil),
                                Body:    h.walkBlock(a.Body),
                        }
                        h.popScope()
                }
                return &ast.MatchExpr{Base: v.Base, Scrutinee: h.walkExpr(v.Scrutinee, nil), Arms: arms}
        case *ast.BlockExpr:
                return &ast.BlockExpr{Base: v.Base, Block: h.walkBlock(v.Block)}
        case *ast.ClosureExpr:
                // New scope: closure params are bound here.
                h.pushScope()
                params := make([]ast.Param, len(v.Params))
                for i, p := range v.Params {
                        renamed := h.introduceBinding(p.Name)
                        params[i] = ast.Param{Span: p.Span, Name: renamed, Type: p.Type, Default: p.Default,
                                IsSelf: p.IsSelf, IsRefSelf: p.IsRefSelf, IsMutSelf: p.IsMutSelf}
                }
                body := h.walkExpr(v.Body, nil)
                h.popScope()
                return &ast.ClosureExpr{Base: v.Base, Params: params, Ret: v.Ret, Body: body}
        case *ast.CastExpr:
                return &ast.CastExpr{Base: v.Base, X: h.walkExpr(v.X, nil), Type: v.Type}
        case *ast.AssignExpr:
                return &ast.AssignExpr{Base: v.Base, Op: v.Op,
                        Target: h.walkExpr(v.Target, nil),
                        Value:  h.walkExpr(v.Value, nil)}
        case *ast.TupleLit:
                return &ast.TupleLit{Base: v.Base, Elems: h.walkExprList(v.Elems)}
        case *ast.ArrayLit:
                return &ast.ArrayLit{Base: v.Base, Elems: h.walkExprList(v.Elems),
                        RepeatVal: h.walkExpr(v.RepeatVal, nil), RepeatCnt: h.walkExpr(v.RepeatCnt, nil)}
        case *ast.StructLit:
                fields := make([]ast.StructLitField, len(v.Fields))
                for i, f := range v.Fields {
                        fields[i] = ast.StructLitField{Span: f.Span, Name: f.Name, Value: h.walkExpr(f.Value, nil)}
                }
                return &ast.StructLit{Base: v.Base, Path: v.Path, Fields: fields,
                        TurbofishTypeArgs: v.TurbofishTypeArgs, TurbofishArgs: v.TurbofishArgs}
        case *ast.RangeExpr:
                return &ast.RangeExpr{Base: v.Base, Lo: h.walkExpr(v.Lo, nil), Hi: h.walkExpr(v.Hi, nil), Step: h.walkExpr(v.Step, nil), Inclusive: v.Inclusive}
        case *ast.MoveExpr:
                return &ast.MoveExpr{Base: v.Base, Inner: h.walkExpr(v.Inner, nil)}
        case *ast.AwaitExpr:
                return &ast.AwaitExpr{Base: v.Base, Inner: h.walkExpr(v.Inner, nil)}
        }
        return e
}

func (h *hygieneWalker) walkExprList(es []ast.Expr) []ast.Expr {
        out := make([]ast.Expr, len(es))
        for i, e := range es {
                out[i] = h.walkExpr(e, nil)
        }
        return out
}

// walkBlock walks a Block, handling LetStmt bindings and recursing into
// nested statements and the trailing expression.
func (h *hygieneWalker) walkBlock(b *ast.Block) *ast.Block {
        if b == nil {
                return nil
        }
        h.pushScope()
        defer h.popScope()
        stmts := make([]ast.Stmt, len(b.Stmts))
        for i, s := range b.Stmts {
                stmts[i] = h.walkStmt(s)
        }
        return &ast.Block{Base: b.Base, Stmts: stmts}
}

func (h *hygieneWalker) walkStmt(s ast.Stmt) ast.Stmt {
        if s == nil {
                return nil
        }
        switch v := s.(type) {
        case *ast.LetStmt:
                // Every name the pattern binds is a new binding in this scope.
                // This used to special-case only an IdentPattern, so a
                // destructuring `let (a, b) = ...` (or a struct or an array
                // pattern) inside a macro body kept its names and leaked them to
                // the call site while the surrounding bindings were renamed.
                return &ast.LetStmt{Base: v.Base, IsMut: v.IsMut, IsComptime: v.IsComptime,
                        Pattern: h.walkPattern(v.Pattern), Type: v.Type, Init: h.walkExpr(v.Init, nil)}
        case *ast.ExprStmt:
                return &ast.ExprStmt{Base: v.Base, X: h.walkExpr(v.X, nil), Semi: v.Semi}
        case *ast.ReturnStmt:
                return &ast.ReturnStmt{Base: v.Base, Value: h.walkExpr(v.Value, nil)}
        case *ast.AssignStmt:
                return &ast.AssignStmt{Base: v.Base, Op: v.Op,
                        Target: h.walkExpr(v.Target, nil),
                        Value:  h.walkExpr(v.Value, nil)}
        case *ast.IfStmt:
                return &ast.IfStmt{Base: v.Base, Cond: h.walkExpr(v.Cond, nil),
                        Then: h.walkBlock(v.Then), Else: h.walkStmt(v.Else)}
        case *ast.WhileStmt:
                return &ast.WhileStmt{Base: v.Base, Cond: h.walkExpr(v.Cond, nil),
                        Body: h.walkBlock(v.Body), Label: v.Label}
        case *ast.ForStmt:
                // For introduces a binding for the loop variable.
                h.pushScope()
                // A loop pattern may destructure too (p2-05), so every name it
                // binds is introduced, not only a lone identifier.
                v.Pattern = h.walkPattern(v.Pattern)
                body := h.walkBlock(v.Body)
                h.popScope()
                return &ast.ForStmt{Base: v.Base, Pattern: v.Pattern, Iter: h.walkExpr(v.Iter, nil),
                        Body: body, Label: v.Label}
        case *ast.Block:
                return h.walkBlock(v)
        case *ast.MatchStmt:
                arms := make([]ast.MatchArm, len(v.Arms))
                for i, a := range v.Arms {
                        h.pushScope()
                        arms[i] = ast.MatchArm{
                                Span:    a.Span,
                                Pattern: h.walkPattern(a.Pattern),
                                Guard:   h.walkExpr(a.Guard, nil),
                                Body:    h.walkBlock(a.Body),
                        }
                        h.popScope()
                }
                return &ast.MatchStmt{Base: v.Base, Scrutinee: h.walkExpr(v.Scrutinee, nil), Arms: arms}
        }
        return s
}

// walkPattern renames binding identifiers in patterns (IdentPattern,
// TuplePattern, StructPattern). Wildcards are left unchanged.
func (h *hygieneWalker) walkPattern(p ast.Pattern) ast.Pattern {
        if p == nil {
                return nil
        }
        switch v := p.(type) {
        case *ast.IdentPattern:
                if v.IsWild {
                        return v
                }
                return &ast.IdentPattern{Base: v.Base, Name: h.introduceBinding(v.Name),
                        IsMut: v.IsMut, IsRef: v.IsRef, IsWild: v.IsWild}
        case *ast.TuplePattern:
                subs := make([]ast.Pattern, len(v.Subs))
                for i, s := range v.Subs {
                        subs[i] = h.walkPattern(s)
                }
                // HasRest/RestIndex must be carried across: they say where the
                // `..` sits, and a rebuilt pattern that dropped them would place
                // `(a, ..)`'s bindings at the wrong fields while looking fine.
                return &ast.TuplePattern{Base: v.Base, Subs: subs, HasRest: v.HasRest, RestIndex: v.RestIndex}
        case *ast.ArrayPattern:
                // `[head, ..rest]` binds names twice over: in its sub-patterns and
                // in RestName, which the parser stores as a plain string rather
                // than as an IdentPattern (the rest marker is not a pattern, it is
                // one name). Both have to be introduced, or a macro whose body
                // destructures an array would leak `head`/`rest` to the call site
                // while its other bindings were renamed.
                subs := make([]ast.Pattern, len(v.Subs))
                for i, s := range v.Subs {
                        subs[i] = h.walkPattern(s)
                }
                rest := v.RestName
                if rest != "" {
                        rest = h.introduceBinding(rest)
                }
                return &ast.ArrayPattern{Base: v.Base, Subs: subs, HasRest: v.HasRest, RestIndex: v.RestIndex, RestName: rest}
        case *ast.StructPattern:
                fields := make([]ast.StructPatternField, len(v.Fields))
                for i, f := range v.Fields {
                        fields[i] = ast.StructPatternField{
                                Span:       f.Span,
                                Name:       f.Name,
                                Sub:        h.walkPattern(f.Sub),
                                IsShorthand: f.IsShorthand,
                        }
                }
                return &ast.StructPattern{Base: v.Base, Path: v.Path, Fields: fields, HasRest: v.HasRest}
        case *ast.EnumPattern:
                subs := make([]ast.Pattern, len(v.Subs))
                for i, s := range v.Subs {
                        subs[i] = h.walkPattern(s)
                }
                return &ast.EnumPattern{Base: v.Base, Path: v.Path, Subs: subs,
                        HasParen: v.HasParen, IsUnit: v.IsUnit,
                        TurbofishTypeArgs: v.TurbofishTypeArgs, TurbofishArgs: v.TurbofishArgs}
        case *ast.OrPattern:
                alts := make([]ast.Pattern, len(v.Alts))
                for i, a := range v.Alts {
                        alts[i] = h.walkPattern(a)
                }
                return &ast.OrPattern{Base: v.Base, Alts: alts}
        }
        return p
}

func getItemAttrs(item ast.Item) []ast.Attribute {
        switch v := item.(type) {
        case *ast.FnDecl: return v.Attrs
        case *ast.StructDecl: return v.Attrs
        case *ast.EnumDecl: return v.Attrs
        case *ast.TraitDecl: return v.Attrs
        case *ast.ImplDecl: return v.Attrs
        case *ast.ConstDecl: return v.Attrs
        case *ast.StaticDecl: return v.Attrs
        }
        return nil
}

func getItemName(item ast.Item) string {
        switch v := item.(type) {
        case *ast.FnDecl: return v.Name
        case *ast.StructDecl: return v.Name
        case *ast.EnumDecl: return v.Name
        case *ast.TraitDecl: return v.Name
        }
        return ""
}

func ProcessAttributes(files []*ast.File, at *AnnotationTable, bag *diagnostics.Bag) {
        for _, f := range files {
                for _, item := range f.Items {
                        for _, attr := range getItemAttrs(item) {
                                if !IsBuiltinAttr(attr.Name) {
                                        if errMsg := ValidateAttribute(attr, at); errMsg != "" {
                                                bag.Error(diagnostics.EMeta001, attr.Span, "%s", errMsg)
                                        }
                                }
                        }
                }
        }
}
