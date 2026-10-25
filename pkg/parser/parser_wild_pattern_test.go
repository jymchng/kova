package parser

import (
	"testing"

	"github.com/kova/kova-compiler/pkg/ast"
)

// TestUnderscoreIsWildAtEveryDepth pins that `_` is the *wildcard* pattern and
// not a variable whose name happens to be an underscore, at every position a
// pattern may appear.
//
// The lexer folds `_` into the identifier token (isIdentStart('_') is true, so
// its OpUnderscore case never sees a bare `_`), which left the parser producing
// a plain IdentPattern named `_` with IsWild unset. Every consumer that asks
// whether a pattern *binds* a name then answered yes:
//
//   - sema defined a local named `_` and recorded it as a binding, so an
//     or-pattern alternative that wrote `_` looked like it bound a name the
//     other alternative did not - `None | Some(_)` (PRD p2-09 section 7) was
//     rejected with E-PAT-OR;
//   - the hygiene walker in pkg/meta renamed it like any other binding, so a
//     macro whose body matched `Some(_)` introduced a fresh variable there.
//
// The case below asserts the flag on the AST rather than the sema result, so a
// future parser rewrite that drops it fails here instead of in a match further
// down the pipeline.
func TestUnderscoreIsWildAtEveryDepth(t *testing.T) {
	cases := []struct {
		name string
		// pattern is written as the only arm of a match over `o: Option<i32>`.
		pattern string
		// pick returns the pattern that must carry IsWild.
		pick func(ast.Pattern) ast.Pattern
	}{
		{
			"arm on its own",
			`_`,
			func(p ast.Pattern) ast.Pattern { return p },
		},
		{
			"inside a variant payload",
			`Some(_)`,
			func(p ast.Pattern) ast.Pattern {
				ep, ok := p.(*ast.EnumPattern)
				if !ok || len(ep.Subs) == 0 {
					return nil
				}
				return ep.Subs[0]
			},
		},
		{
			"second alternative of an or-pattern",
			`None | Some(_)`,
			func(p ast.Pattern) ast.Pattern {
				or, ok := p.(*ast.OrPattern)
				if !ok || len(or.Alts) < 2 {
					return nil
				}
				ep, ok := or.Alts[1].(*ast.EnumPattern)
				if !ok || len(ep.Subs) == 0 {
					return nil
				}
				return ep.Subs[0]
			},
		},
		{
			"tuple element",
			`(_, _)`,
			func(p ast.Pattern) ast.Pattern {
				tp, ok := p.(*ast.TuplePattern)
				if !ok || len(tp.Subs) == 0 {
					return nil
				}
				return tp.Subs[0]
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			src := "fn f(o: (i32, i32)) -> i32 { \n match o { " + tc.pattern + " => 0 } }"
			if tc.name != "tuple element" {
				src = "fn f(o: Option<i32>) -> i32 { \n match o { " + tc.pattern + " => 0 } }"
			}
			f, bag := parse(t, src)
			requireNoErrors(t, bag)
			fn, ok := firstItem(t, f).(*ast.FnDecl)
			if !ok {
				t.Fatalf("expected a function declaration, got %T", firstItem(t, f))
			}
			ms, ok := fn.Body.Stmts[0].(*ast.MatchStmt)
			if !ok {
				t.Fatalf("expected a match statement, got %T", fn.Body.Stmts[0])
			}
			sub := tc.pick(ms.Arms[0].Pattern)
			ip, ok := sub.(*ast.IdentPattern)
			if !ok {
				t.Fatalf("pattern %q lowered to %T, want an IdentPattern carrying IsWild", tc.pattern, sub)
			}
			if ip.Name != "_" {
				t.Errorf("Name = %q, want %q", ip.Name, "_")
			}
			if !ip.IsWild {
				t.Errorf("pattern %q has IsWild = false: the wildcard would be treated as a binding named `_`", tc.pattern)
			}
		})
	}
}

// TestNamedPatternIsNotWild is the counterpart that keeps the flag from being
// set on every identifier pattern: a name that merely starts or ends with an
// underscore is still an ordinary binding.
func TestNamedPatternIsNotWild(t *testing.T) {
	f, bag := parse(t, "fn f(t: (i32, i32)) -> i32 { match t { (a, _b) => 0 } }")
	requireNoErrors(t, bag)
	fn, ok := firstItem(t, f).(*ast.FnDecl)
	if !ok {
		t.Fatalf("expected a function declaration, got %T", firstItem(t, f))
	}
	ms, ok := fn.Body.Stmts[0].(*ast.MatchStmt)
	if !ok {
		t.Fatalf("expected a match statement, got %T", fn.Body.Stmts[0])
	}
	tp, ok := ms.Arms[0].Pattern.(*ast.TuplePattern)
	if !ok || len(tp.Subs) != 2 {
		t.Fatalf("expected a two-element tuple pattern, got %T", ms.Arms[0].Pattern)
	}
	ip, ok := tp.Subs[1].(*ast.IdentPattern)
	if !ok {
		t.Fatalf("expected an identifier pattern, got %T", tp.Subs[1])
	}
	if ip.IsWild {
		t.Errorf("`_b` was marked wild: only the bare `_` is the wildcard, `_b` binds")
	}
}
