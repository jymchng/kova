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
//
// Two blind spots were measured in the first version of this guard, and both are
// closed here. It required the nil test to be the *whole* condition, so the
// compound spelling of the real defect - `if p == nil || p.Value == nil ||
// p.Value.Type() == nil || ty == nil`, emitter_patterns.go - was skipped; and it
// only inspected functions with a parameter typed literally `sema.Expr`, so a
// helper that receives its expression through a pattern (`*sema.LitPat`) was
// never examined, which is most of the pattern-condition code. In a pattern
// helper the dropped value is worse than invisible: `("", true)` means "this
// pattern matches every value", so the arm body runs for every scrutinee. The
// scan now finds a nil comparison anywhere in the condition and treats the
// Pattern types that carry an expression as expression-consuming, deriving that
// set from pkg/sema/hir.go so it cannot go stale.
func TestNoSilentDropOfAnUntypedExpression(t *testing.T) {
	// allowSafe holds the nil-type early exits that may return without
	// reporting. Each entry is "file:function: <condition>" - the condition as
	// written, so a compound test is spelled out - and must say why the value is
	// genuinely absent rather than untyped. An untyped value must always be
	// reported. An entry that matches no site is reported as stale, so the list
	// cannot accumulate dead reasons.
	allowSafe := map[string]string{
		// An expression that was never written.
		"emitter_expressions.go:lowerExprInner: ex == nil":                              "the expression itself is absent (an omitted operand or an empty body), not an expression with a missing type; nothing was written in the source, so there is no value to lose",
		"emitter_statements.go:lowerAddr: ex == nil":                                    "the caller passed no expression at all (an absent target), which is an omitted operand rather than an untyped value; the address path is also entered only from statements the checker accepted",
		"emitter_statements.go:lowerAddr: ty == nil || val == \"\" || val == \"undef\"": "the call has already been lowered by lowerCall, and this branch is about whether its *result* has addressable storage: it answers the defined `undef` placeholder rather than dropping an instruction, and `val == \"\"` / `val == \"undef\"` are the call lowerings' own \"no value\" answers",
		"emitter_statics.go:staticInit: v == nil || t == nil":                           "a static initializer is folded to a compile-time constant by sema, which rejects every form it cannot fold; the zero initializer only serves an already-reported program",
		"emitter_statics.go:staticInit: elemTy == nil || n <= 0":                        "the same folded initializer, in its array-repeat form: sema rejects a repeat count it cannot fold, so the zero initializer only serves an already-reported program",
		// Reference-counting bookkeeping: an absent argument or an absent current
		// block owns no handle, so there is nothing to forget.
		"emitter_rc.go:noteArgTemp: e.cur == nil || a == nil || !isHandleType(a.Type()) || !isFreshHandleRef(a)": "reference-counting bookkeeping: with no current block, no argument, or a non-handle type there is no handle to remember, and no instruction is being dropped",
		"emitter_rc.go:noteCallTemp: e.cur == nil || a == nil || val == \"\"":                                    "reference-counting bookkeeping: an absent argument owns no handle and `val == \"\"` means the callee produced no value to own one",
		"emitter_rc.go:rememberHandleVal: e.cur == nil || ex == nil || val == \"\" || !isHandleType(ex.Type())":  "reference-counting bookkeeping: nothing to remember for an absent expression, a value that was not produced, or a non-handle type",
		"emitter_rc.go:isFreshHandleRef: ex == nil":                                                              "reference-counting bookkeeping: an absent expression owns no handle, so it is not a fresh one",
		// Analysis passes.
		"emitter_async.go:countAwaitsExpr: ex == nil":     "an analysis pass that counts `await` nodes before lowering; an absent expression contains none, and no instruction is being dropped",
		"emitter_async.go:countAwaitsExpr: v.Loop == nil": "an analysis pass that counts `await` inside a `for` body; `Loop` is nil for the forms with no loop head, and no instruction is being dropped",
		// Helpers of the report itself.
		"emitter_failures.go:exprNodeName: ex == nil": "helper of the report itself: it names a node it has already been told exists, and the caller records the failure either way",
		"emitter_failures.go:exprSpan: ex == nil":     "helper of the report itself: it reads the position of the node whose failure is being recorded, and an absent one simply has no position",
		// An arm with no guard.
		"emitter_match.go:emitArmGuard: guard == nil || e.cur == nil || e.cur.curBB == nil || e.cur.curBB.terminated": "`guard == nil` is an arm written without a guard, so there is no condition to test; the block-state terms stop the emitter writing into a block that has already terminated",
		// Pattern-condition helpers: a nil scrutinee type. The type is reported
		// where the scrutinee is lowered, so these answer a defined never-match
		// instead of a second report - and answering "irrefutable" here was the
		// silent widening goal #91 fixed.
		"emitter_patterns.go:emitLitPatternCond: ty == nil":               "pattern test: the scrutinee's missing type is reported by lowerExpr where the scrutinee is lowered, and the answer is a defined never-match (`false`), so the arm cannot run for a value it does not match",
		"emitter_patterns.go:emitBuiltinVariantCond: ty == nil":           "pattern test: the scrutinee's missing type is reported by lowerExpr, and the answer is a defined never-match (`false`) rather than an irrefutable arm",
		"emitter_patterns.go:emitEnumPatternCond: ty == nil":              "pattern test: the scrutinee's missing type is reported by lowerExpr, and the answer is a defined never-match (`false`) rather than an irrefutable arm",
		"emitter_patterns_destructure.go:emitTuplePatternCond: t == nil":  "pattern test: the scrutinee's missing type is reported by lowerExpr, and the answer is a defined never-match (`false`) rather than an irrefutable arm",
		"emitter_patterns_destructure.go:emitStructPatternCond: t == nil": "pattern test: the scrutinee's missing type is reported by lowerExpr, and the answer is a defined never-match (`false`) rather than an irrefutable arm",
		"emitter_patterns_seq.go:emitSeqPatternCond: t == nil":            "pattern test: the scrutinee's missing type is reported by lowerExpr, and the answer is a defined never-match (`false`) rather than an irrefutable arm",
		// An absent sub-pattern: a `..` rest or a field the pattern omits.
		"emitter_patterns.go:emitEnumPatternCond: sub == nil || fi < 0 || fi >= len(variant.Fields) || fi >= len(offs)": "an absent sub-pattern (a `..` rest) and an index outside the payload test nothing, so there is no value to lose",
		"emitter_patterns_destructure.go:emitTuplePatternCond: sub == nil":                                              "an absent sub-pattern (a `..` rest) tests nothing, so there is no value to lose",
		"emitter_patterns_destructure.go:emitStructPatternCond: f.Sub == nil":                                           "a field the struct pattern does not name has no sub-pattern to test, so there is no value to lose",
		"emitter_patterns_seq.go:emitSeqPatternCond: sub == nil":                                                        "an absent sub-pattern (a `..` rest) tests nothing, so there is no value to lose",
		"emitter_patterns_seq.go:seqHasRefutableSub: sub == nil":                                                        "an absent sub-pattern cannot be refutable, and the caller only needs to know whether some element needs a test",
		"emitter_enums.go:variantOfEnumPat: p == nil":                                                                   "a resolver helper: an absent pattern has no variant descriptor, and its callers report or never-match",
		// The binding half. Binding is reached only for an arm whose condition
		// already matched, and every shape's condition answers never-match on a
		// nil scrutinee type - so a nil type here cannot leave a binding missing
		// for an arm that runs.
		"emitter_patterns_destructure.go:bindTuplePatternVars: t == nil || t.Kind != sema.TypeTuple || len(t.Fields) == 0": "binding runs only for an arm whose condition matched; a nil or non-tuple scrutinee type makes every condition never-match, so no arm that binds is entered",
		"emitter_patterns_destructure.go:bindStructPatternVars: t == nil || len(t.Fields) == 0":                            "binding runs only for an arm whose condition matched; a nil scrutinee type makes every condition never-match, so no arm that binds is entered",
		"emitter_patterns_seq.go:bindSeqPatternVars: t == nil":                                                             "binding runs only for an arm whose condition matched; a nil scrutinee type makes every condition never-match, so no arm that binds is entered",
		"emitter_patterns_destructure.go:bindTuplePatternVars: sub == nil":                                                 "a `..` rest binds no variable, so there is nothing to bind",
		"emitter_patterns_destructure.go:bindStructPatternVars: f.Sub == nil":                                              "a field the pattern omits binds no variable, so there is nothing to bind",
		"emitter_patterns_seq.go:bindSeqPatternVars: sub == nil":                                                           "a `..` rest binds no variable, so there is nothing to bind",
		"emitter_enums.go:bindEnumPatternVars: sub == nil || fi < 0 || fi >= len(variant.Fields) || fi >= len(offs)":       "a `..` rest or an index outside the payload binds no variable, so there is nothing to bind",
		"emitter_enums.go:bindEnumPatternVars: et == nil || len(p.Subs) == 0":                                              "no payload to destructure: an empty sub-pattern list binds nothing, and a nil enum type means the arm's condition never matched",
		"emitter_enums.go:bindEnumPatternVars: f.Type == nil":                                                              "a payload field the checker never typed binds nothing, and the arm's condition on that payload is never-match, so the arm cannot be the one that runs",
	}

	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatalf("read package directory: %v", err)
	}
	// The Pattern types that carry an expression are read from the HIR, not
	// listed by hand: a function that takes one consumes an expression even
	// though no parameter is typed sema.Expr, and that is the second shape the
	// first version of this guard could not see.
	patternTypes := patternTypesCarryingExprs(t)
	var offenders []string
	used := map[string]bool{}
	checked := 0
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
		o, n := scanUntypedDrops(fset, name, file, patternTypes, allowSafe, used)
		offenders = append(offenders, o...)
		checked += n
	}
	if checked < 5 {
		t.Fatalf("only %d expression-consuming functions were inspected: the scan is broken, so this test proves nothing", checked)
	}
	var stale []string
	for key := range allowSafe {
		if !used[key] {
			stale = append(stale, key)
		}
	}
	if len(stale) > 0 {
		sort.Strings(stale)
		t.Errorf("these allowSafe entries match no site any more, so their reasons describe code that has moved or gone:\n  %s\n\n"+
			"Delete or re-key them: a stale exemption is a place a silent drop could return to unnoticed.",
			strings.Join(stale, "\n  "))
	}
	if len(offenders) > 0 {
		sort.Strings(offenders)
		t.Fatalf("a lowering path can drop an untyped expression silently:\n  %s\n\n"+
			"Either report it (e.failUntyped / e.failLowering - see emitter_failures.go) and keep the placeholder value, "+
			"or, if the value is genuinely absent rather than untyped, add the site to allowSafe in this test with the reason.",
			strings.Join(offenders, "\n  "))
	}
}

// scanUntypedDrops reports every nil-type early exit in one parsed file that
// neither reports a failure nor does any work, and how many
// expression-consuming functions it inspected.
//
// It is separated from the test above so the guard's own behaviour can be tested
// over synthetic sources (TestUntypedGuardSeesTheShapesItUsedToMiss): a scanner
// that silently stops scanning cannot pass both, because the synthetic sources
// are shapes it must flag. allowSafe is passed in so the synthetic runs can use
// an empty list.
func scanUntypedDrops(fset *token.FileSet, name string, file *ast.File, patternTypes, allowSafe map[string]string, used map[string]bool) (offenders []string, checked int) {
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || !consumesExpr(fn, patternTypes) {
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
				offenders = append(offenders, fmt.Sprintf("%s is allow-listed with no reason", key))
				return true
			} else if allowed {
				if used != nil {
					used[key] = true
				}
				return true
			}
			line := fset.Position(ifs.Pos()).Line
			offenders = append(offenders, fmt.Sprintf("%s:%d in %s: `if %s` returns without reporting and without emitting anything", name, line, fn.Name.Name, cond))
			return true
		})
	}
	return offenders, checked
}

// consumesExpr reports whether the function is one of the lowering paths that
// take an expression to compile: directly, as a slice, or through a Pattern that
// holds one.
//
// The third case is what the first version of this guard missed. A helper whose
// only parameter is `*sema.LitPat` takes an expression - the literal it compares
// against - and a nil check on that pattern's value or on the scrutinee's type
// disables the comparison exactly as a nil check on a bare argument does. In a
// pattern-condition helper the dropped value is not even invisible in the IR: it
// answers "this pattern matches every value", so the arm body runs for every
// scrutinee. That is the failure goal #91 fixed, and the guard has to see it.
func consumesExpr(fn *ast.FuncDecl, patternTypes map[string]string) bool {
	if fn.Type.Params == nil {
		return false
	}
	for _, field := range fn.Type.Params.List {
		if exprTypeName(field.Type, patternTypes) {
			return true
		}
	}
	return false
}

// exprTypeName reports whether a parameter type is an expression, a slice of
// expressions, or a Pattern that carries one.
func exprTypeName(t ast.Expr, patternTypes map[string]string) bool {
	switch v := t.(type) {
	case *ast.SelectorExpr:
		pkg, ok := v.X.(*ast.Ident)
		if !ok || pkg.Name != "sema" {
			return false
		}
		if v.Sel.Name == "Expr" {
			return true
		}
		_, isPattern := patternTypes[v.Sel.Name]
		return isPattern
	case *ast.ArrayType:
		return exprTypeName(v.Elt, patternTypes)
	case *ast.StarExpr:
		return exprTypeName(v.X, patternTypes)
	}
	return false
}

// patternTypesCarryingExprs reads pkg/sema/hir.go and returns every Pattern type
// (a type with a `patternNode()` marker method), mapped to the field through
// which it reaches an expression.
//
// The distinction matters and is worth stating, because the guard treats the
// whole set as expression-consuming: only LitPat holds an expression directly
// (`Value Expr`); TuplePat, SeqPat, StructPat and EnumPat hold sub-patterns
// (`Subs []Pattern`, `Fields []StructPatField`, ...), so they reach an
// expression through a nested LitPat; OrPat holds alternatives; and IdentPat and
// WildPat hold none at all - which is exactly why a wildcard pattern is a
// genuine catch-all and theirs is not a dropped value. They are all in the set
// because a nil check inside a helper that takes any of them can disable the
// test of a literal somewhere beneath it, and the helper cannot tell from its
// own parameters where that literal is.
//
// Deriving the set from the HIR rather than listing it by hand is what keeps the
// guard honest: when a Pattern variant gains an expression field, it is picked
// up here without anyone remembering to update the test.
func patternTypesCarryingExprs(t *testing.T) map[string]string {
	t.Helper()
	const hirPath = "../../sema/hir.go"
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, hirPath, nil, parser.ParseComments)
	if err != nil {
		t.Fatalf("parse %s: %v", hirPath, err)
	}
	// Every type that declares itself a pattern.
	markers := map[string]bool{}
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Name.Name != "patternNode" || fn.Recv == nil || len(fn.Recv.List) == 0 {
			continue
		}
		if name, ok := receiverName(fn.Recv.List[0].Type); ok {
			markers[name] = true
		}
	}
	if len(markers) < 8 {
		t.Fatalf("only %d Pattern types found in %s: the marker scan is broken, so the guard proves nothing", len(markers), hirPath)
	}
	// The field each one reaches an expression through, when it has one.
	fields := map[string]string{}
	for _, decl := range file.Decls {
		gen, ok := decl.(*ast.GenDecl)
		if !ok || gen.Tok != token.TYPE {
			continue
		}
		for _, spec := range gen.Specs {
			ts, ok := spec.(*ast.TypeSpec)
			if !ok || !markers[ts.Name.Name] {
				continue
			}
			st, ok := ts.Type.(*ast.StructType)
			if !ok || st.Fields == nil {
				continue
			}
			for _, f := range st.Fields.List {
				if !holdsExpr(f.Type) || len(f.Names) == 0 {
					continue
				}
				fields[ts.Name.Name] = f.Names[0].Name
			}
		}
	}
	out := map[string]string{}
	for name := range markers {
		if field, direct := fields[name]; direct {
			out[name] = name + "." + field
			continue
		}
		out[name] = "sub-patterns"
	}
	// A canary: LitPat is the one pattern that holds the expression a literal
	// pattern compares against, and the whole guard rests on knowing that.
	if out["LitPat"] != "LitPat.Value" {
		t.Fatalf("LitPat no longer looks like it holds `Value Expr` in %s (got %q): either the HIR changed shape or this scan stopped recognising it",
			hirPath, out["LitPat"])
	}
	return out
}

// holdsExpr reports whether a field type is an expression or a slice of one.
// Inside pkg/sema the type is spelled bare (`Value Expr`); the qualified spelling
// is accepted too so the helper does not depend on which file it is reading.
func holdsExpr(t ast.Expr) bool {
	switch v := t.(type) {
	case *ast.Ident:
		return v.Name == "Expr"
	case *ast.SelectorExpr:
		if pkg, ok := v.X.(*ast.Ident); ok {
			return pkg.Name == "sema" && v.Sel.Name == "Expr"
		}
		return false
	case *ast.StarExpr:
		return holdsExpr(v.X)
	case *ast.ArrayType:
		return holdsExpr(v.Elt)
	}
	return false
}

func receiverName(t ast.Expr) (string, bool) {
	if star, ok := t.(*ast.StarExpr); ok {
		t = star.X
	}
	id, ok := t.(*ast.Ident)
	if !ok {
		return "", false
	}
	return id.Name, true
}

// nilEquality returns the printed condition when an if statement asks whether
// something is nil - anywhere in the condition, not only when the condition *is*
// that comparison.
//
// The "anywhere" is the other half of the blind spot. Requiring the condition to
// be exactly `x == nil` skipped every compound test, and the real defect this
// guard exists for was spelled `if p == nil || p.Value == nil || p.Value.Type()
// == nil || ty == nil` (emitter_patterns.go): a compound condition is how a
// lowering path usually asks the question, so the guard was blind to the shape
// it was written for. The printed condition is the whole `if` condition, because
// that is what an allow-list entry has to explain.
//
// A nil that is merely *mentioned* - passed as an argument (`f(nil)`) or
// assigned - is not a nil comparison and does not count: the test is about the
// type of a value the function was given, not about the literal nil appearing
// somewhere on the line.
func nilEquality(ifs *ast.IfStmt) (string, bool) {
	conds := []ast.Expr{ifs.Cond}
	if ifs.Init != nil {
		if as, ok := ifs.Init.(*ast.AssignStmt); ok && len(as.Rhs) == 1 {
			conds = append(conds, as.Rhs[0])
		}
	}
	for _, c := range conds {
		if hasNilComparison(c) {
			return printNode(c), true
		}
	}
	return "", false
}

// hasNilComparison reports whether an expression contains a `x == nil`
// comparison, at any depth. `x` may be a field access or a call result
// (`p.Value.Type() == nil`), which is how an unresolved type is spelled.
func hasNilComparison(e ast.Expr) bool {
	found := false
	ast.Inspect(e, func(n ast.Node) bool {
		if found {
			return false
		}
		be, ok := n.(*ast.BinaryExpr)
		if !ok || be.Op != token.EQL {
			return true
		}
		if isNil(be.Y) || isNil(be.X) {
			found = true
		}
		return true
	})
	return found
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

// TestUntypedGuardSeesTheShapesItUsedToMiss proves the scanner above is not
// vacuous.
//
// The first version of this guard passed over two blatant silent drops, both
// measured: a function whose condition was compound (`if ex == nil ||
// other.Type() == nil { return "" }`) was skipped, because the nil test had to be
// the *whole* condition; and a function that received its expression through a
// pattern (`func probe(p *sema.LitPat, ty *sema.Type) { if ty == nil { return "" }
// }`) was never inspected at all, because only a parameter typed literally
// `sema.Expr` counted. The first is the spelling of the real defect in
// emitter_patterns.go, and the second is the file it lived in, so the guard was
// blind to the very code it was supposed to protect.
//
// A scanner can regress by being refactored into something narrower and still
// pass the package-wide test, because the package's own sites are all
// allow-listed. These synthetic sources are not, so each shape has to be flagged
// for the test to pass - and the controls at the end keep the flagging from being
// achieved by flagging everything.
func TestUntypedGuardSeesTheShapesItUsedToMiss(t *testing.T) {
	patternTypes := patternTypesCarryingExprs(t)
	cases := []struct {
		name string
		src  string
		want int      // number of offenders expected
		says []string // substrings the offender text must contain
	}{
		{
			name: "compound condition",
			src: `package llvm
import "github.com/kova/kova-compiler/pkg/sema"
func probeCompoundNilDrop(ex sema.Expr, other sema.Expr) string {
	if ex == nil || other.Type() == nil {
		return ""
	}
	return "value"
}`,
			want: 1,
			says: []string{"probeCompoundNilDrop", "ex == nil || other.Type() == nil"},
		},
		{
			name: "expression reached through a pattern",
			src: `package llvm
import "github.com/kova/kova-compiler/pkg/sema"
func probePatternNilDrop(p *sema.LitPat, ty *sema.Type) string {
	if ty == nil {
		return ""
	}
	return "condition"
}`,
			want: 1,
			says: []string{"probePatternNilDrop", "ty == nil"},
		},
		{
			name: "pattern value whose type is missing",
			src: `package llvm
import "github.com/kova/kova-compiler/pkg/sema"
func probePatternValueNil(p *sema.LitPat) string {
	if p.Value == nil || p.Value.Type() == nil {
		return ""
	}
	return "condition"
}`,
			want: 1,
			says: []string{"probePatternValueNil", "p.Value == nil || p.Value.Type() == nil"},
		},
		{
			name: "control: the branch reports",
			src: `package llvm
import "github.com/kova/kova-compiler/pkg/sema"
func (e *Emitter) probeReports(ex sema.Expr) string {
	if ex == nil || ex.Type() == nil {
		e.failUntyped(ex, "a probe")
		return "false"
	}
	return "value"
}`,
			want: 0,
		},
		{
			name: "control: no nil test at all",
			src: `package llvm
import "github.com/kova/kova-compiler/pkg/sema"
func probeNoNilTest(ex sema.Expr) string {
	return ex.Type().String()
}`,
			want: 0,
		},
		{
			name: "control: nil passed as an argument is not a nil test",
			src: `package llvm
import "github.com/kova/kova-compiler/pkg/sema"
func probeNilArgument(ex sema.Expr, check func(*sema.Type) bool) string {
	if check(nil) {
		return ""
	}
	return "value"
}`,
			want: 0,
		},
		{
			name: "control: a function that consumes no expression is out of scope",
			src: `package llvm
import "github.com/kova/kova-compiler/pkg/sema"
func probeOnlyType(t *sema.Type) string {
	if t == nil {
		return ""
	}
	return "value"
}`,
			want: 0,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fset := token.NewFileSet()
			file, err := parser.ParseFile(fset, "synthetic.go", tc.src, parser.ParseComments)
			if err != nil {
				t.Fatalf("parse the synthetic source: %v", err)
			}
			offenders, _ := scanUntypedDrops(fset, "synthetic.go", file, patternTypes, nil, nil)
			if len(offenders) != tc.want {
				t.Fatalf("got %d offender(s), want %d:\n  %s", len(offenders), tc.want, strings.Join(offenders, "\n  "))
			}
			for _, want := range tc.says {
				if !strings.Contains(strings.Join(offenders, "\n"), want) {
					t.Errorf("the offender text does not name %q:\n  %s", want, strings.Join(offenders, "\n  "))
				}
			}
		})
	}
}
