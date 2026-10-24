package sema

import (
	"strings"
	"testing"

	"github.com/kova/kova-compiler/pkg/ast"
	"github.com/kova/kova-compiler/pkg/diagnostics"
	"github.com/kova/kova-compiler/pkg/parser"
	"github.com/kova/kova-compiler/pkg/source"
)

// Tests for module-relative qualified names (checker_qualify.go).
//
// A multi-segment name is spelled relative to the module its body belongs to,
// but a declaration is registered under a name derived from the *declaring*
// module's path. The two agree for a file module (`b::shout` in b.kova is stored
// as `b::shout`) and disagree as soon as the declaring module is nested inside
// another one: the body of `mod wrap { .. }` written in a.kova is the module
// `a::wrap`, so its `shout` is stored as `a::wrap::shout` while a.kova's own
// body writes the call as `wrap::shout`. The old lookup tried the path as
// written and then fell back to its last segment -- in a.kova, the unrelated
// `a::shout` -- so `wrap::shout()` called a.kova's own `shout`, which called
// itself, and the program died of a stack overflow instead of printing 131.

// analyzeModFiles parses each source and runs the module-aware pipeline with the
// matching dotted module paths, which is what cmd/kova passes for an entry file
// and the files its `mod` declarations pull in.
func analyzeModFiles(t *testing.T, modPaths []string, srcs []string) (*Program, *diagnostics.Bag) {
	t.Helper()
	if len(modPaths) != len(srcs) {
		t.Fatalf("analyzeModFiles: %d module paths for %d sources", len(modPaths), len(srcs))
	}
	bag := diagnostics.NewBag()
	files := make([]*ast.File, len(srcs))
	for i, src := range srcs {
		name := "main.kova"
		if modPaths[i] != "" {
			name = modPaths[i] + ".kova"
		}
		files[i] = parser.New(source.New(name, src), bag).ParseFile()
	}
	return AnalyzeModules(files, modPaths, bag), bag
}

// fnByMangledPath returns the function registered under a module-qualified path
// ("a::wrap::shout"), or nil. findFn cannot be used here: it matches on the
// short name, and the whole point of these tests is that several functions share
// one short name.
func fnByMangledPath(prog *Program, path string) *Function {
	if prog == nil {
		return nil
	}
	return prog.Symbols.Functions[path]
}

// collectCalls gathers every CallExpr reachable inside e. It descends into the
// operand of a `return` and into the operands of a binary expression, which is
// where the call in `return wrap::shout() + 100;` lives.
func collectCalls(e Expr, out *[]*CallExpr) {
	switch x := e.(type) {
	case nil:
		return
	case *CallExpr:
		*out = append(*out, x)
		for _, a := range x.Args {
			collectCalls(a, out)
		}
	case *BuiltinExpr:
		for _, a := range x.Args {
			collectCalls(a, out)
		}
	case *BinaryExpr:
		collectCalls(x.L, out)
		collectCalls(x.R, out)
	}
}

// bodyCallsOf returns every CallExpr in fn's body, in source order.
func bodyCallsOf(t *testing.T, fn *Function) []*CallExpr {
	t.Helper()
	if fn == nil || fn.Body == nil {
		t.Fatalf("function has no body to inspect")
	}
	var out []*CallExpr
	for _, st := range fn.Body.Stmts {
		switch s := st.(type) {
		case *ExprStmt:
			collectCalls(s.X, &out)
		case *ReturnStmt:
			collectCalls(s.Value, &out)
		}
	}
	collectCalls(fn.Body.Expr, &out)
	return out
}

// TestQualifiedCandidatesOrder pins the lookup order: the innermost module scope
// first, the crate root last. That order is what makes a nested module's item
// win over the enclosing module's same-named item.
func TestQualifiedCandidatesOrder(t *testing.T) {
	c := &checker{cur: &Module{FullPath: "a"}}
	got := c.qualifiedCandidates([]string{"wrap", "shout"})
	want := []string{"a::wrap::shout", "wrap::shout"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("qualifiedCandidates in module `a` = %v, want %v", got, want)
	}

	c = &checker{cur: &Module{FullPath: "a::wrap::deep"}}
	got = c.qualifiedCandidates([]string{"inner", "f"})
	want = []string{"a::wrap::deep::inner::f", "a::wrap::inner::f", "a::inner::f", "inner::f"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("qualifiedCandidates in module `a::wrap::deep` = %v, want %v", got, want)
	}

	// The root module has no prefix of its own, so the path is only ever tried
	// as written -- and a single-segment name is not a qualified path at all.
	c = &checker{cur: &Module{FullPath: ""}}
	if got = c.qualifiedCandidates([]string{"a", "f"}); len(got) != 1 || got[0] != "a::f" {
		t.Fatalf("qualifiedCandidates in the root module = %v, want [a::f]", got)
	}
	if got = c.qualifiedCandidates([]string{"f"}); len(got) != 1 || got[0] != "f" {
		t.Fatalf("qualifiedCandidates for a single segment = %v, want [f]", got)
	}
}

// TestNestedInlineModuleCallResolvesToNestedModule is the regression test for the
// mis-resolution itself: `wrap::shout()` written in a.kova must call the function
// of the module the inline body declares (`a::wrap::shout`), not a.kova's own
// same-named `a::shout`.
func TestNestedInlineModuleCallResolvesToNestedModule(t *testing.T) {
	prog, bag := analyzeModFiles(t,
		[]string{"", "a"},
		[]string{
			"mod a;\nfn main() -> i32 { println(a::shout()); return 0; }\n",
			"mod wrap { pub fn shout() -> i32 { return 31; } }\n" +
				"pub fn shout() -> i32 { return wrap::shout() + 100; }\n",
		})
	requireNoErrors(t, bag)

	outer := fnByMangledPath(prog, "a::shout")
	nested := fnByMangledPath(prog, "a::wrap::shout")
	if outer == nil || nested == nil {
		t.Fatalf("expected both `a::shout` and `a::wrap::shout` to be registered; have a::shout=%v a::wrap::shout=%v",
			outer != nil, nested != nil)
	}
	// The two declarations must stay distinct symbols: the bug was that they
	// were the same one, so the body called itself.
	if outer.LLVMName != "kova_a_shout" {
		t.Fatalf("a::shout has LLVM symbol %q, want kova_a_shout", outer.LLVMName)
	}
	if nested.LLVMName != "kova_a__wrap_shout" {
		t.Fatalf("a::wrap::shout has LLVM symbol %q, want kova_a__wrap_shout", nested.LLVMName)
	}

	calls := bodyCallsOf(t, outer)
	if len(calls) != 1 {
		t.Fatalf("a::shout body has %d calls, want 1", len(calls))
	}
	if got := llvmName(calls[0]); got != nested.LLVMName {
		t.Fatalf("`wrap::shout()` in a.kova resolved to %s, want %s (the nested module's function)", got, nested.LLVMName)
	}
}

// TestQualifiedConstInNestedInlineModule checks the same module-relative rule for
// a qualified constant: `wrap::N` written in a.kova must fold to the nested
// module's `N`, even though a.kova's own root declares a `N` of its own.
func TestQualifiedConstInNestedInlineModule(t *testing.T) {
	prog, bag := analyzeModFiles(t,
		[]string{"", "a"},
		[]string{
			"mod a;\nfn main() -> i32 { return a::total(); }\n",
			"pub const N: i32 = 99;\n" +
				"pub fn total() -> i32 { return wrap::N; }\n" +
				"mod wrap { pub const N: i32 = 7; }\n",
		})
	requireNoErrors(t, bag)

	total := fnByMangledPath(prog, "a::total")
	if total == nil || total.Body == nil || len(total.Body.Stmts) != 1 {
		t.Fatalf("`a::total` was not checked")
	}
	ret, ok := total.Body.Stmts[0].(*ReturnStmt)
	if !ok {
		t.Fatalf("`a::total` body statement is %T, want *ReturnStmt", total.Body.Stmts[0])
	}
	lit, ok := ret.Value.(*IntLit)
	if !ok {
		t.Fatalf("`wrap::N` folded to %T, want *IntLit", ret.Value)
	}
	if lit.Val != 7 {
		t.Fatalf("`wrap::N` folded to %d, want 7 (the nested module's constant, not a.kova's own 99)", lit.Val)
	}
}
