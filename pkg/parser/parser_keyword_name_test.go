package parser

import (
	"strings"
	"testing"
	"time"

	"github.com/kova/kova-compiler/pkg/ast"
	"github.com/kova/kova-compiler/pkg/diagnostics"
	"github.com/kova/kova-compiler/pkg/source"
)

// keywordItemNames holds a program per top-level item kind whose declared name
// is a reserved keyword.
//
// Every one of these used to hang the compiler. An item parser reported the
// mismatch via expect(), which reports but does *not* consume, and then
// returned having built an unnamed declaration with the cursor still sitting
// on the keyword. ParseFile's top-level loop had no forward-progress guarantee,
// so it called parseItem() again on the same token, and again, appending a
// diagnostic each time until the process ran out of memory. `fn use() -> i32 {
// return 1; }` was the reported reproducer; the other item kinds shared the
// same shape.
//
// `want` is the diagnostic the *item-name* check itself must produce: the
// message has to spell the offending token as a keyword (`use`, not `KwUse`),
// because a keyword is a valid token that simply cannot appear in name
// position, and saying "found use" makes the reader hunt for a stray
// declaration.
var keywordItemNames = []struct {
	item string
	src  string
	want string
}{
	{"fn", "fn use() -> i32 { return 1; }\n", "expected function name, found keyword `use`"},
	{"struct", "struct loop { x: i32 }\n", "expected struct name, found keyword `loop`"},
	{"enum", "enum match { A }\n", "expected enum name, found keyword `match`"},
	{"trait", "trait impl { }\n", "expected trait name, found keyword `impl`"},
	{"const", "const return: i32 = 1;\n", "expected constant name, found keyword `return`"},
	{"static", "static loop: i32 = 1;\n", "expected static name, found keyword `loop`"},
	{"type", "type while = i32;\n", "expected type name, found keyword `while`"},
	{"mod", "mod fn { }\n", "expected module name, found keyword `fn`"},
	{"macro", "macro break() { 1 }\n", "expected macro name, found keyword `break`"},
}

// bagMessages flattens every error diagnostic in bag into one string so a test
// can assert on the wording without depending on the bag's ordering.
func bagMessages(bag *diagnostics.Bag) string {
	var b strings.Builder
	for _, d := range bag.Errors() {
		b.WriteString(d.Message)
		b.WriteByte('\n')
	}
	return b.String()
}

// TestKeywordItemNameIsRejectedWithDiagnostic checks the user-visible half of
// the fix: a keyword where an item name belongs is an error, the message names
// the keyword as such, and the diagnostic set stays small.
func TestKeywordItemNameIsRejectedWithDiagnostic(t *testing.T) {
	for _, tc := range keywordItemNames {
		t.Run(tc.item, func(t *testing.T) {
			_, bag := parse(t, tc.src)
			if !bag.HasErrors() {
				t.Fatalf("%s: expected a diagnostic, got none", tc.item)
			}
			if got := bagMessages(bag); !strings.Contains(got, tc.want) {
				t.Fatalf("%s: expected a diagnostic containing %q, got:\n%s", tc.item, tc.want, got)
			}
			if n := len(bag.Errors()); n > maxParseErrors {
				t.Fatalf("%s: emitted %d diagnostics, more than the %d budget", tc.item, n, maxParseErrors)
			}
		})
	}
}

// TestKeywordItemNameTerminates is the direct regression test for the hang.
//
// The parse runs on its own goroutine so a reintroduced infinite loop shows up
// as a failure with a message naming the input, instead of a test binary that
// never returns. It also pins the coarse contract the goal asks for: parsing
// such a file terminates and produces at least one diagnostic.
func TestKeywordItemNameTerminates(t *testing.T) {
	for _, tc := range keywordItemNames {
		t.Run(tc.item, func(t *testing.T) {
			type outcome struct {
				bag *diagnostics.Bag
			}
			done := make(chan outcome, 1)
			go func() {
				bag := diagnostics.NewBag()
				New(source.New("<test>", tc.src), bag).ParseFile()
				done <- outcome{bag: bag}
			}()
			select {
			case got := <-done:
				if !got.bag.HasErrors() {
					t.Fatalf("%s: parsing %q produced no diagnostics", tc.item, tc.src)
				}
			case <-time.After(10 * time.Second):
				t.Fatalf("%s: parsing %q did not terminate within 10s (hang)", tc.item, tc.src)
			}
		})
	}
}

// TestKeywordItemNameRecoversAndKeepsParsing proves that recovery consumes the
// unusable item rather than merely stopping. Termination alone would also be
// satisfied by a parser that gave up at the first error, so the declaration
// that follows the bad one must still reach the AST.
func TestKeywordItemNameRecoversAndKeepsParsing(t *testing.T) {
	f, bag := parse(t, "fn use() -> i32 { return 1; }\nfn ok() -> i32 { return 2; }\n")
	if !bag.HasErrors() {
		t.Fatalf("expected a diagnostic for `fn use()`, got none")
	}

	var names []string
	var found bool
	for _, it := range f.Items {
		fn, isFn := it.(*ast.FnDecl)
		if !isFn {
			continue
		}
		names = append(names, fn.Name)
		if fn.Name == "ok" && fn.Body != nil {
			found = true
		}
	}
	if !found {
		t.Fatalf("the declarations after the bad item were lost; parsed functions: %v", names)
	}
}

// TestPathologicalInputStopsAtErrorBudget pins the hard bound behind the
// forward-progress guard. A stray `}` at top level is the extreme case: the
// item parser reports it, synchronize() stops *at* the brace without consuming
// it, and only the guard moves the cursor on. Thousands of them must therefore
// hit maxParseErrors and stop, not grow the bag without limit.
func TestPathologicalInputStopsAtErrorBudget(t *testing.T) {
	src := strings.Repeat("}\n", 5000)

	done := make(chan int, 1)
	go func() {
		bag := diagnostics.NewBag()
		New(source.New("<test>", src), bag).ParseFile()
		done <- len(bag.Errors())
	}()

	select {
	case n := <-done:
		if n == 0 {
			t.Fatalf("expected diagnostics for %d stray braces, got none", 5000)
		}
		if n > maxParseErrors {
			t.Fatalf("diagnostics bag grew past the budget: %d errors (max %d)", n, maxParseErrors)
		}
	case <-time.After(10 * time.Second):
		t.Fatalf("parsing %d stray braces did not terminate (hang)", 5000)
	}
}

// TestKeywordNameInsideNestedItemKinds covers the item parsers that are reached
// through another construct rather than directly from the top level: the
// modifier forms (comptime/async/extern), a method in an impl block, and a
// method or constant in a trait body.
//
// These are the shapes where rejecting a declaration is not enough on its own.
// Each caller of parseFn/parseConst continues to work with the result (it sets
// IsAsync, appends the method to the impl, ...), so a rejected item must not
// leak into the AST as a typed-nil pointer: the interface is non-nil, the
// caller's own nil check is bypassed, and the first dereference panics. The
// test therefore asserts both the diagnostic and that no nil declaration
// reached the file.
func TestKeywordNameInsideNestedItemKinds(t *testing.T) {
	cases := []struct {
		name string
		src  string
	}{
		{"comptime fn", "comptime fn use() -> i32 { return 1; }\n"},
		{"comptime const", "comptime const use: i32 = 1;\n"},
		{"async fn", "async fn use() -> i32 { return 1; }\n"},
		{"extern fn", "extern \"C\" fn use() -> i32;\n"},
		{"impl method", "struct S { v: i32 }\nimpl S {\n\tfn use(self) -> i32 { return 1; }\n}\n"},
		{"trait method", "trait T {\n\tfn use(self) -> i32;\n}\n"},
		{"trait const", "trait T {\n\tconst use: i32 = 1;\n}\n"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f, bag := parse(t, tc.src)
			if !bag.HasErrors() {
				t.Fatalf("expected a diagnostic for %q, got none", tc.src)
			}
			if got := bagMessages(bag); !strings.Contains(got, "keyword") {
				t.Errorf("expected a diagnostic that names a keyword, got:\n%s", got)
			}
			for i, it := range f.Items {
				if failedItem(it) {
					t.Fatalf("item %d is a nil declaration: the rejected construct leaked into the AST", i)
				}
				switch d := it.(type) {
				case *ast.ImplDecl:
					for j, m := range d.Methods {
						if m == nil {
							t.Fatalf("impl carries a nil method at index %d", j)
						}
					}
				case *ast.TraitDecl:
					for j, m := range d.Members {
						if failedItem(m.Node) {
							t.Fatalf("trait carries a nil member at index %d", j)
						}
					}
				}
			}
		})
	}
}

// TestRejectedItemDoesNotLeakIntoAST is the direct check on the typed-nil trap:
// after a rejected `fn use()`, the file must contain the valid declarations and
// nothing that dereferences to a nil pointer. Before the rejection was routed
// through parseItem's nil conversion, the file's Items slice held a nil
// *ast.FnDecl, which is exactly what made the recovery test panic.
func TestRejectedItemDoesNotLeakIntoAST(t *testing.T) {
	src := "fn use() -> i32 { return 1; }\nstruct S { v: i32 }\nfn ok() -> i32 { return 2; }\n"
	f, bag := parse(t, src)
	if !bag.HasErrors() {
		t.Fatalf("expected a diagnostic for `fn use()`, got none")
	}

	var got []string
	for i, it := range f.Items {
		if failedItem(it) {
			t.Fatalf("item %d is a nil declaration", i)
		}
		switch d := it.(type) {
		case *ast.FnDecl:
			got = append(got, "fn "+d.Name)
		case *ast.StructDecl:
			got = append(got, "struct "+d.Name)
		default:
			got = append(got, "other")
		}
	}

	want := []string{"struct S", "fn ok"}
	seen := 0
	for _, w := range want {
		for _, g := range got {
			if g == w {
				seen++
			}
		}
	}
	if seen != len(want) {
		t.Fatalf("expected the valid items %v after the rejected one, got %v", want, got)
	}
}
