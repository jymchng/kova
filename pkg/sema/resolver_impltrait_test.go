package sema

import (
	"strings"
	"testing"
)

// Tests for the validation of an impl block's trait reference
// (resolver.linkImplTraits).
//
// The important case is error conversion: `impl From<X> for Y` is only usable
// by the `?` operator if the program also declares `trait From[T]`, and a
// missing declaration used to be accepted silently - the impl's Trait stayed
// nil, the conversion was never registered, and the only complaint was a
// `?`-site error claiming that no `impl From<X> for Y` conversion is declared
// even though that very impl was written in the same file.

// trySiteFromSrc is the goal's reproduction: one `impl From<IoErr> for AppErr`
// and no `trait From[T]` anywhere.
const trySiteFromSrc = `
struct AppErr { code: i32 }
struct IoErr  { code: i32 }

impl From<IoErr> for AppErr {
    fn from(v: IoErr) -> Self { return AppErr { code: v.code + 100 }; }
}

fn read() -> Result<i32, IoErr> { return Err(IoErr { code: 1 }); }

fn run() -> Result<i32, AppErr> {
    let a: i32 = read()?;
    return Ok(a);
}

fn main() {
    match run() {
        Ok(v) => println(v),
        Err(e) => println(e.code),
    }
}`

// TestFromImplWithoutTraitDeclarationIsDiagnosedAtTheImplSite pins the fix: the
// missing `From` declaration is reported where the impl is written, with the
// trait named, and the source location is the impl's trait reference rather
// than the `?` site.
func TestFromImplWithoutTraitDeclarationIsDiagnosedAtTheImplSite(t *testing.T) {
	_, bag := analyze(t, trySiteFromSrc)
	const want = "the `From` trait is not declared, so `impl From<IoErr> for AppErr` cannot be used as an error conversion"
	requireErrorContaining(t, bag, want)

	// The diagnostic must be anchored on the impl's trait reference, i.e. the
	// line holding `impl From<IoErr>`, not on the `let a: i32 = read()?` line.
	implLine := 0
	for i, line := range strings.Split(trySiteFromSrc, "\n") {
		if strings.Contains(line, "impl From<IoErr>") {
			implLine = i + 1
			break
		}
	}
	if implLine == 0 {
		t.Fatal("test source no longer contains the impl line")
	}
	found := false
	for _, d := range bag.Errors() {
		if strings.Contains(d.Message, want) {
			found = true
			if got := d.Span.Start.Line; got != implLine {
				t.Errorf("diagnostic reported at line %d, want the impl's line %d", got, implLine)
			}
		}
	}
	if !found {
		t.Fatalf("no error containing %q, got: %v", want, bag.Errors())
	}

	// The note must tell the user how to fix it.
	var note string
	for _, d := range bag.All() {
		if strings.Contains(d.Message, "declare `trait From[T]") {
			note = d.Message
		}
	}
	if note == "" {
		t.Fatalf("expected a note explaining how to declare `From`, got: %v", bag.All())
	}
}

// TestFromImplWithoutTraitDeclarationHasNoMisleadingTryDiagnostic is the other
// half of the goal: the user must not be told that no conversion "is declared"
// when that conversion is written right there in the file. The impl-site error
// stops the pipeline, so the `?` site is never reached.
func TestFromImplWithoutTraitDeclarationHasNoMisleadingTryDiagnostic(t *testing.T) {
	_, bag := analyze(t, trySiteFromSrc)
	for _, d := range bag.All() {
		if strings.Contains(d.Message, "? operator error type") {
			t.Fatalf("the misleading ?-site diagnostic is still reported: %s", d.Message)
		}
	}
}

// TestFromImplWithTraitDeclarationStillWorks guards the other direction: the
// very same program with `trait From[T]` declared keeps type-checking cleanly.
// (The conversion then really runs; see tests/integration/test_from_two_sources
// and pkg/e2e for the executable coverage.)
func TestFromImplWithTraitDeclarationStillWorks(t *testing.T) {
	src := strings.Replace(trySiteFromSrc,
		"impl From<IoErr> for AppErr {",
		"trait From[T] { fn from(v: T) -> Self; }\n\nimpl From<IoErr> for AppErr {", 1)
	_, bag := analyze(t, src)
	requireNoErrors(t, bag)
}

// TestImplOfUndeclaredTraitIsRejected covers the general form of the hole: an
// impl of a trait that does not exist anywhere in the program was accepted
// silently, leaving the impl with a nil Trait.
func TestImplOfUndeclaredTraitIsRejected(t *testing.T) {
	const src = `
struct C { x: i32 }

impl NopeTrait for C {
    fn f(self) -> i32 { return self.x; }
}

fn main() { println(1); }`
	_, bag := analyze(t, src)
	requireErrorContaining(t, bag, "unknown trait `NopeTrait`: no trait named `NopeTrait` is declared in this program")
}

// TestImplOfNonTraitNameIsRejected: the impl's trait reference resolving to a
// struct is equally wrong, and used to be accepted too.
func TestImplOfNonTraitNameIsRejected(t *testing.T) {
	const src = `
struct C { x: i32 }
struct NotATrait { y: i32 }

impl NotATrait for C {
    fn f(self) -> i32 { return self.x; }
}

fn main() { println(1); }`
	_, bag := analyze(t, src)
	requireErrorContaining(t, bag, "`NotATrait` is not a trait, so `impl NotATrait for C` cannot be checked")
}

// TestImplTraitDeclaredAfterImplIsLinked is the regression test for the ordering
// half of linkImplTraits: an impl written before its `trait` block must still
// end up linked to that trait, because dyn dispatch finds the implementation
// through the trait's method list.
func TestImplTraitDeclaredAfterImplIsLinked(t *testing.T) {
	const src = `
struct Circle { r: i32 }

impl Shape for Circle {
    fn area(self) -> i32 { return self.r * self.r * 3; }
}

trait Shape {
    fn area(self) -> i32;
}

fn main() {
    let d: dyn Shape = Circle { r: 2 };
    println(d.area());
}`
	prog, bag := analyze(t, src)
	requireNoErrors(t, bag)
	impls := prog.Modules[0].Impls
	if len(impls) != 1 {
		t.Fatalf("expected 1 impl, got %d", len(impls))
	}
	if impls[0].Trait == nil {
		t.Fatal("impl written before its `trait` declaration was left with a nil Trait")
	}
	if got := len(impls[0].Trait.Methods); got == 0 {
		t.Fatal("the trait has no methods attached: dyn dispatch would not find the implementation")
	}
}

// TestBuiltinDeriveImplIsNotAnUnknownTrait guards the exemption that keeps
// `@derive(Debug|Clone|PartialEq)` working: the compiler synthesises those
// `impl` blocks itself, so their traits are never declared with a `trait` block
// and must not be reported as unknown.
func TestBuiltinDeriveImplIsNotAnUnknownTrait(t *testing.T) {
	const src = `
@derive(Debug)
@derive(Clone)
@derive(PartialEq)
struct Point { x: i32 }

fn main() { println(1); }`
	_, bag := analyze(t, src)
	requireNoErrors(t, bag)
}
