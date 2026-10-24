package parser

import (
	"strings"
	"testing"
	"time"

	"github.com/kova/kova-compiler/pkg/ast"
	"github.com/kova/kova-compiler/pkg/diagnostics"
	"github.com/kova/kova-compiler/pkg/source"
)

// malformedEnumBodies lists enum declarations whose body cannot be parsed.
//
// Each of these used to make the parser report the *same* diagnostic once per
// iteration of parseEnum's variant loop: the loop called
// expect(TokenIdent, "variant name"), which reports a mismatch but does not
// consume the offending token, and no later branch consumed it either, so the
// loop only stopped when maxParseErrors ran out. `enum Wrap<T> { Nil, One(T) }`
// (angle-bracket generics; Kova spells them `Wrap[T]`) produced ~1000 copies of
// "expected variant name, found <" before the budget stopped it.
//
// `want` is the diagnostic the first unusable token must yield. The body still
// has to be recovered from, so `want` is asserted together with the size bound
// and the absence of the budget message.
var malformedEnumBodies = []struct {
	name string
	src  string
	want string
}{
	{"angle-bracket generics", "enum Wrap<T> { Nil, One(T) }\n", "expected variant name, found <"},
	{"angle generics with unit variants", "enum E<T> { A, B }\n", "expected variant name, found <"},
	{"mismatched generic brackets", "enum List<T] { Nil, Cons(T, List<T]) }\n", "expected variant name, found <"},
	{"leading comma in body", "enum E { ,, A }\n", "expected variant name, found ,"},
	{"missing body after generics", "enum E<T>\n", "expected '{', found <"},
}

// TestMalformedEnumBodyTerminatesWithBoundedDiagnostics is the regression test
// for the `enum Wrap<T>` hang.
//
// The parse runs on its own goroutine so a reintroduced non-consuming loop
// surfaces as a failure that names the input instead of a test binary that
// never returns. It pins the two properties the fix must hold at the same time:
// termination, and a *small* diagnostic set reached by consuming the bad token
// rather than by exhausting the error budget (the budget message must not
// appear).
func TestMalformedEnumBodyTerminatesWithBoundedDiagnostics(t *testing.T) {
	for _, tc := range malformedEnumBodies {
		t.Run(tc.name, func(t *testing.T) {
			done := make(chan *diagnostics.Bag, 1)
			go func() {
				bag := diagnostics.NewBag()
				New(source.New("<test>", tc.src), bag).ParseFile()
				done <- bag
			}()

			var bag *diagnostics.Bag
			select {
			case bag = <-done:
			case <-time.After(10 * time.Second):
				t.Fatalf("parsing %q did not terminate within 10s (hang)", tc.src)
			}

			got := bagMessages(bag)
			if !strings.Contains(got, tc.want) {
				t.Fatalf("expected a diagnostic containing %q, got:\n%s", tc.want, got)
			}
			if strings.Contains(got, "too many syntax errors") {
				t.Fatalf("recovery fell back on the error budget instead of consuming the bad token:\n%s", got)
			}
			if n := len(bag.Errors()); n > 10 {
				t.Fatalf("emitted %d diagnostics for one malformed enum (want a small bounded set):\n%s", n, got)
			}
		})
	}
}

// TestMalformedEnumBodyAlwaysMakesForwardProgress pins the property that makes
// the flood impossible: a body full of tokens that cannot begin a variant must
// yield one diagnostic, not one per token. 2000 stray '<' are far more than
// maxParseErrors, so a regression to the old loop would trip the budget message
// (and the count) immediately.
func TestMalformedEnumBodyAlwaysMakesForwardProgress(t *testing.T) {
	src := "enum E { " + strings.Repeat("< ", 2000) + "}\n"

	done := make(chan *diagnostics.Bag, 1)
	go func() {
		bag := diagnostics.NewBag()
		New(source.New("<test>", src), bag).ParseFile()
		done <- bag
	}()

	select {
	case bag := <-done:
		if n := len(bag.Errors()); n > 10 {
			t.Fatalf("2000 unusable tokens in an enum body produced %d diagnostics (want a small bounded set)", n)
		}
		if got := bagMessages(bag); !strings.Contains(got, "expected variant name, found <") {
			t.Fatalf("expected the variant-name diagnostic, got:\n%s", got)
		}
	case <-time.After(10 * time.Second):
		t.Fatalf("parsing 2000 unusable tokens in an enum body did not terminate (hang)")
	}
}

// TestMalformedEnumBodyKeepsFollowingDeclarations checks that recovery consumes
// the broken enum instead of abandoning the file: the declaration written after
// it must still reach the AST.
func TestMalformedEnumBodyKeepsFollowingDeclarations(t *testing.T) {
	f, bag := parse(t, "enum Wrap<T> { Nil, One(T) }\nfn ok() -> i32 { return 2; }\n")
	if !bag.HasErrors() {
		t.Fatalf("expected a diagnostic for `enum Wrap<T>`, got none")
	}

	var found bool
	for _, it := range f.Items {
		if failedItem(it) {
			t.Fatalf("a rejected declaration leaked into the AST as a nil item")
		}
		if fn, isFn := it.(*ast.FnDecl); isFn && fn.Name == "ok" && fn.Body != nil {
			found = true
		}
	}
	if !found {
		t.Fatalf("the declaration after the malformed enum was lost")
	}
}

// TestEnumBodiesStillParse guards the recovery change from the other side: the
// three real variant shapes (unit, tuple and struct) must still parse cleanly.
func TestEnumBodiesStillParse(t *testing.T) {
	f, bag := parse(t, "enum Shape {\n    Point,\n    Circle(i32),\n    Rect { w: i32, h: i32 },\n    Tagged(i32, i32),\n}\n")
	requireNoErrors(t, bag)

	ed, ok := f.Items[0].(*ast.EnumDecl)
	if !ok {
		t.Fatalf("expected an *ast.EnumDecl, got %T", f.Items[0])
	}
	if ed.Name != "Shape" {
		t.Fatalf("enum name = %q, want %q", ed.Name, "Shape")
	}
	if len(ed.Variants) != 4 {
		t.Fatalf("got %d variants, want 4", len(ed.Variants))
	}

	point, circle, rect, tagged := ed.Variants[0], ed.Variants[1], ed.Variants[2], ed.Variants[3]
	if !point.IsUnit || len(point.Fields) != 0 {
		t.Errorf("Point = unit:%v fields:%d, want a unit variant", point.IsUnit, len(point.Fields))
	}
	if !circle.IsTuple || len(circle.Fields) != 1 {
		t.Errorf("Circle = tuple:%v fields:%d, want a 1-field tuple variant", circle.IsTuple, len(circle.Fields))
	}
	if rect.IsUnit || rect.IsTuple || len(rect.Fields) != 2 || rect.Fields[0].Name != "w" {
		t.Errorf("Rect = unit:%v tuple:%v fields:%d, want a 2-field struct variant", rect.IsUnit, rect.IsTuple, len(rect.Fields))
	}
	if !tagged.IsTuple || len(tagged.Fields) != 2 {
		t.Errorf("Tagged = tuple:%v fields:%d, want a 2-field tuple variant", tagged.IsTuple, len(tagged.Fields))
	}
}
