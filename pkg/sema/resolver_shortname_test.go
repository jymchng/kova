package sema

import "testing"

// Tests for the "duplicate type" check in resolver.resolveStruct/Enum/Trait/
// TypeAlias.
//
// The check used to key Symbols.Types by the *bare* name, so two modules that
// happened to declare a type with the same short name were rejected even though
// they are distinct types:
//
//	pub struct P { pub v: i32 }                       // a::P
//	mod wrap { pub struct P { pub v: i32 } }          // a::wrap::P
//
// was reported as "duplicate type P" and `wrap::P` could never be named. The
// check is now keyed by the mangled path, so only a genuine redeclaration inside
// one module -- which mangles to the same path -- stays an error, and each
// declaration is reachable by its qualified spelling.

// TestSameShortNameTypesAcrossModulesAreDistinct is the direct regression test:
// a type at one module's root and a same-named one inside its inline module must
// both type-check and be registered under their own mangled paths.
func TestSameShortNameTypesAcrossModulesAreDistinct(t *testing.T) {
	mainSrc := `mod a
fn main() {
    let p = a::P { v: 8 }
    let q = a::wrap::P { v: 9 }
    println(p.v)
    println(q.v)
}`
	aSrc := `pub struct P { pub v: i32 }
mod wrap { pub struct P { pub v: i32 } }
pub fn local_sum() -> i32 { let p = P { v: 3 }; let q = wrap::P { v: 4 }; return p.v + q.v; }`

	prog, bag := analyzeModFiles(t, []string{"", "a"}, []string{mainSrc, aSrc})
	requireNoErrors(t, bag)

	rootP := prog.Symbols.Types["a::P"]
	wrapP := prog.Symbols.Types["a::wrap::P"]
	if rootP == nil {
		t.Fatalf("type `a::P` is not registered; got types %v", typeKeys(prog))
	}
	if wrapP == nil {
		t.Fatalf("type `a::wrap::P` is not registered; got types %v", typeKeys(prog))
	}
	if rootP == wrapP {
		t.Fatalf("the two declarations share one NamedType; both must be distinct")
	}
	if rootP.Path != "a::P" {
		t.Errorf("root P mangled path = %q, want %q", rootP.Path, "a::P")
	}
	if wrapP.Path != "a::wrap::P" {
		t.Errorf("nested P mangled path = %q, want %q", wrapP.Path, "a::wrap::P")
	}
	// The bare-name slot can hold only one of the two; the first declaration to
	// be resolved (the root module, visited before its child) keeps it.
	if got := prog.Symbols.Types["P"]; got != rootP {
		t.Errorf("bare name `P` resolves to %v, want the root declaration %v", got, rootP)
	}
}

// TestSameShortNameEnumAcrossModules pins the same rule for enums, which go
// through resolveEnum and lookupEnumType.
func TestSameShortNameEnumAcrossModules(t *testing.T) {
	mainSrc := `mod a
fn main() {
    let x = a::E::A(1)
    let y = a::wrap::E::A(2)
    println(x)
    println(y)
}`
	aSrc := `pub enum E { A(i32) }
mod wrap { pub enum E { A(i32) } }`

	prog, bag := analyzeModFiles(t, []string{"", "a"}, []string{mainSrc, aSrc})
	requireNoErrors(t, bag)
	if prog.Symbols.Types["a::E"] == nil || prog.Symbols.Types["a::wrap::E"] == nil {
		t.Fatalf("enum declarations not registered by path; got %v", typeKeys(prog))
	}
}

// TestGenuineDuplicateTypeStillRejected checks that a real redeclaration inside
// one module -- which mangles to the same path -- is still an error, for every
// declaration kind.
func TestGenuineDuplicateTypeStillRejected(t *testing.T) {
	cases := []struct {
		name string
		src  string
		want string
	}{
		{
			"two structs in one module",
			`struct P { v: i32 }
struct P { w: i32 }
fn main() {}`,
			"duplicate type P",
		},
		{
			"two enums in one module",
			`enum E { A }
enum E { B }
fn main() {}`,
			"duplicate type E",
		},
		{
			"two traits in one module",
			`trait T { fn f(self) -> i32; }
trait T { fn g(self) -> i32; }
fn main() {}`,
			"duplicate type T",
		},
		{
			"two type aliases in one module",
			`type A = i32
type A = bool
fn main() {}`,
			"duplicate type A",
		},
		{
			"struct and enum sharing a name in one module",
			`struct X { v: i32 }
enum X { A }
fn main() {}`,
			"duplicate type X",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, bag := analyze(t, tc.src)
			if !hasMessage(bag, tc.want) {
				t.Fatalf("expected %q, got %v", tc.want, bag.All())
			}
		})
	}
}

// typeKeys returns the registered type paths, for failure messages.
func typeKeys(prog *Program) []string {
	var out []string
	for k, nt := range prog.Symbols.Types {
		if nt != nil && k == nt.Path {
			out = append(out, k)
		}
	}
	return out
}
