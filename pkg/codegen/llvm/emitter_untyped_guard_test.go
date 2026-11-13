package llvm

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/printer"
	"go/token"
	"os"
	"sort"
	"strings"
	"testing"
)

// A nil-typed expression must never be dropped silently.
//
// The bug this guards against is a specific shape, and the shape is what makes
// it invisible: a lowering path checks for a missing type and returns with no
// instruction and no report, so the program still compiles and runs - it just
// prints nothing where a value should have been. `printArg` had exactly that
// shape (`ty := arg.Type(); if ty == nil { return }`), and `len` had a worse one
// (it answered a literal 0), which is how `println(a::x)` - a cross-module
// static whose declared type had not been resolved - printed a bare newline with
// exit status 0.
//
// The fix is structural: every expression reaches the backend through
// lowerExpr, which records an untyped one (emitter_failures.go), and the CLI
// turns the record into E-CG-001 before llc. That covers any new path that
// lowers an expression, but it does not cover a path that *skips* lowering -
// which is precisely what the old printArg did. So this test reads the package's
// own source and requires every nil-type early exit inside a function that
// consumes a sema.Expr to do one of two things: report the failure, or be listed
// below with the reason it is safe.
//
// It is a grep with the syntax tree instead of regular expressions, because the
// thing being matched is "an if statement about nil whose body is only control
// flow", and a regex cannot tell that apart from "an if statement that reports".
func TestNoSilentDropOfAnUntypedExpression(t *testing.T) {
	// allowSafe holds the nil-type early exits that may return without
	// reporting. Each entry is "file:function: <condition>" and must say why
	// the value is genuinely absent rather than untyped - an untyped value must
	// always be reported.
	allowSafe := map[string]string{
		"emitter_expressions.go:lowerExprInner: ex == nil":    "the expression itself is absent (an omitted operand or an empty body), not an expression with a missing type; nothing was written in the source, so there is no value to lose",
		"emitter_statics.go:staticInit: v == nil || t == nil": "a static initializer is folded to a compile-time constant before codegen, and sema rejects every form it cannot fold, so the zero initializer only serves an already-reported program",
		"emitter_rc.go:noteArgTemp: a == nil":                 "reference-counting bookkeeping: an absent argument owns no handle, so there is nothing to forget",
		"emitter_rc.go:noteCallTemp: a == nil":                "reference-counting bookkeeping: an absent argument owns no handle, so there is nothing to forget",
		"emitter_rc.go:rememberHandleVal: ex == nil":          "reference-counting bookkeeping: an absent expression produced no value, so there is no handle to remember",
		"emitter_rc.go:isFreshHandleRef: ex == nil":           "reference-counting bookkeeping: an absent expression owns no handle, so it is not a fresh one",
		"emitter_async.go:countAwaitsExpr: ex == nil":         "an analysis pass that counts `await` nodes before lowering; an absent expression contains none, and no instruction is being dropped",
		"emitter_async.go:countAwaitsExpr: v.Loop == nil":     "an analysis pass that counts `await` inside a `for` body; `Loop` is nil for the forms with no loop head, and no instruction is being dropped",
		"emitter_failures.go:exprNodeName: ex == nil":         "helper of the report itself: it names a node it has already been told exists, and the caller records the failure either way",
		"emitter_failures.go:exprSpan: ex == nil":             "helper of the report itself: it reads the position of the node whose failure is being recorded, and an absent one simply has no position",
		"emitter_statements.go:lowerAddr: ex == nil":          "the caller passed no expression at all (an absent target), which is an omitted operand rather than an untyped value; the address path is also entered only from statements the checker accepted",
	}

	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatalf("read package directory: %v", err)
	}
	var offenders []string
	var checked int
	for _, ent := range entries {
		name := ent.Name()
		if ent.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		fset := token.NewFileSet()
		file, err := parser.ParseFile(fset, name, nil, parser.ParseComments)
		if err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || !consumesExpr(fn) {
				continue
			}
			checked++
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				ifs, ok := n.(*ast.IfStmt)
				if !ok {
					return true
				}
				cond, ok := nilEquality(ifs)
				if !ok || bodyReportsFailure(ifs.Body) || bodyDoesWork(ifs.Body) {
					return true
				}
				key := fmt.Sprintf("%s:%s: %s", name, fn.Name.Name, cond)
				if reason, allowed := allowSafe[key]; allowed && reason == "" {
					t.Errorf("%s is allow-listed with no reason", key)
					return true
				} else if allowed {
					return true
				}
				line := fset.Position(ifs.Pos()).Line
				offenders = append(offenders, fmt.Sprintf("%s:%d in %s: `if %s` returns without reporting and without emitting anything", name, line, fn.Name.Name, cond))
				return true
			})
		}
	}
	if checked < 5 {
		t.Fatalf("only %d expression-consuming functions were inspected: the scan is broken, so this test proves nothing", checked)
	}
	if len(offenders) > 0 {
		sort.Strings(offenders)
		t.Fatalf("a lowering path can drop an untyped expression silently:\n  %s\n\n"+
			"Either report it (e.failUntyped / e.failLowering - see emitter_failures.go) and keep the placeholder value, "+
			"or, if the value is genuinely absent rather than untyped, add the site to allowSafe in this test with the reason.",
			strings.Join(offenders, "\n  "))
	}
}

// consumesExpr reports whether the function is one of the lowering paths that
// take an expression to compile, directly or as a slice.
func consumesExpr(fn *ast.FuncDecl) bool {
	if fn.Type.Params == nil {
		return false
	}
	found := false
	for _, field := range fn.Type.Params.List {
		if exprTypeName(field.Type) {
			found = true
		}
	}
	return found
}

func exprTypeName(t ast.Expr) bool {
	switch v := t.(type) {
	case *ast.SelectorExpr:
		// sema.Expr
		pkg, ok := v.X.(*ast.Ident)
		return ok && pkg.Name == "sema" && v.Sel.Name == "Expr"
	case *ast.ArrayType:
		return exprTypeName(v.Elt)
	}
	return false
}

// nilEquality returns the printed condition when an if statement asks whether
// something is nil (`x == nil`, or `if x := f(); x == nil`).
func nilEquality(ifs *ast.IfStmt) (string, bool) {
	conds := []ast.Expr{ifs.Cond}
	if ifs.Init != nil {
		if as, ok := ifs.Init.(*ast.AssignStmt); ok && len(as.Rhs) == 1 {
			conds = append(conds, as.Rhs[0])
		}
	}
	for _, c := range conds {
		be, ok := c.(*ast.BinaryExpr)
		if !ok || be.Op != token.EQL {
			continue
		}
		if isNil(be.Y) || isNil(be.X) {
			return printNode(c), true
		}
	}
	return "", false
}

func isNil(e ast.Expr) bool {
	id, ok := e.(*ast.Ident)
	return ok && id.Name == "nil"
}

// bodyReportsFailure reports whether the branch records the failure instead of
// hiding it.
func bodyReportsFailure(body *ast.BlockStmt) bool {
	reports := false
	ast.Inspect(body, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		if sel, ok := call.Fun.(*ast.SelectorExpr); ok {
			if strings.HasPrefix(sel.Sel.Name, "fail") {
				reports = true
			}
		}
		return true
	})
	return reports
}

// bodyDoesWork reports whether the branch does anything other than leave: it
// emits instructions, loads, stores or calls something. A branch that works is
// not a silent drop, even if the value it produces is wrong - that failure is
// visible in the IR.
func bodyDoesWork(body *ast.BlockStmt) bool {
	works := false
	ast.Inspect(body, func(n ast.Node) bool {
		switch v := n.(type) {
		case *ast.CallExpr:
			works = true
		case *ast.AssignStmt:
			works = true
		case *ast.ReturnStmt:
			// `return e.lowerExpr(x)` lowers the expression; `return ""` does not.
			for _, r := range v.Results {
				if _, ok := r.(*ast.CallExpr); ok {
					works = true
				}
			}
		}
		return true
	})
	return works
}

func printNode(n ast.Node) string {
	var b strings.Builder
	if err := printer.Fprint(&b, token.NewFileSet(), n); err != nil {
		return fmt.Sprintf("%T", n)
	}
	return b.String()
}

// The unit exemption must be exactly as wide as the HIR says it is.
//
// intentionallyUntyped (emitter_failures.go) exempts a node kind from the
// E-CG-001 report, and the reason it is allowed to is narrow: pkg/sema/hir.go's
// UnitLit.Type returns a literal nil, because a unit expression has no value and
// therefore no type. Every other node returns a *field*, and that field being nil
// means the checker never settled the type - the bug the report exists to catch.
// The two look identical from the emitter's side (`ex.Type() == nil`), which is
// how the first version of this check turned seven legal unit programs into
// compiler-bug errors.
//
// So the exemption list is checked against its source of truth instead of
// against a comment: this test reads pkg/sema/hir.go, collects every expression
// type whose `Type` method is literally `return nil`, and requires that set to
// equal untypedByDesign. A new no-value node downstream must then be declared
// here (or be reported as a compiler bug everywhere it appears), and a node
// whose Type starts returning a field - the shape of a real gap - stops being
// exempt without anyone having to remember.
func TestNilTypedExpressionsAreDeclared(t *testing.T) {
	const hirPath = "../../sema/hir.go"
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, hirPath, nil, parser.ParseComments)
	if err != nil {
		t.Fatalf("parse %s: %v", hirPath, err)
	}

	// literalNilTypes are the receiver type names whose Type method can only
	// ever answer nil, whatever the checker did.
	literalNilTypes := map[string]bool{}
	scanned := 0
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Name.Name != "Type" || fn.Recv == nil || len(fn.Recv.List) == 0 {
			continue
		}
		if fn.Type.Params != nil && len(fn.Type.Params.List) > 0 {
			continue // Type methods take no arguments; this is something else
		}
		scanned++
		recv, ok := fn.Recv.List[0].Type.(*ast.StarExpr)
		if !ok {
			continue
		}
		name, ok := recv.X.(*ast.Ident)
		if !ok {
			continue
		}
		if bodyIsLiteralNil(fn.Body) {
			literalNilTypes[name.Name] = true
		}
	}
	// If the scan silently stops finding Type methods, this test would pass by
	// comparing two empty sets and prove nothing.
	if scanned < 25 {
		t.Fatalf("only %d `Type` methods found in %s: the scan is broken, so this test proves nothing", scanned, hirPath)
	}
	if !literalNilTypes["UnitLit"] {
		t.Fatalf("UnitLit.Type no longer looks like `return nil` in %s: either the emitter's exemption is stale "+
			"or this scan no longer recognises the form it is looking for", hirPath)
	}

	for name := range literalNilTypes {
		if !untypedByDesign[name] {
			t.Errorf("%s.Type always returns nil in %s, but the type is not named in untypedByDesign (emitter_failures.go): "+
				"either it has no value on purpose, in which case exempt it with the reason, or its nil is an unresolved "+
				"type and every appearance must be reported as E-CG-001", name, hirPath)
		}
	}
	for name := range untypedByDesign {
		if !literalNilTypes[name] {
			t.Errorf("%s is exempt from the E-CG-001 report in untypedByDesign, but %s does not give its Type method a "+
				"literal nil - so the exemption is either unnecessary or describes a node that no longer exists. "+
				"A type whose Type returns a field must never be exempt: that nil is the unresolved type the report catches",
				name, hirPath)
		}
	}
}

// bodyIsLiteralNil reports whether a method body is nothing but `return nil`.
func bodyIsLiteralNil(body *ast.BlockStmt) bool {
	if body == nil || len(body.List) != 1 {
		return false
	}
	ret, ok := body.List[0].(*ast.ReturnStmt)
	if !ok || len(ret.Results) != 1 {
		return false
	}
	id, ok := ret.Results[0].(*ast.Ident)
	return ok && id.Name == "nil"
}
