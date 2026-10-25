package sema

import (
	"strings"
	"testing"

	"github.com/kova/kova-compiler/pkg/diagnostics"
)

// An impl must match the trait it names, pinned in both directions.
//
// PRD p1-08 section 13 asks that "missing methods are rejected" and section 16
// that "vtable slots must match declarations". Neither held before these tests:
// the vtable is built from the trait *declaration*
// (buildTraitMethodList), so an impl that omits a method left a `null` slot
//
//	trait Shape { fn area(self) -> i32;  fn name(self) -> i32; }
//	impl Shape for Circle { fn area(self) -> i32 { .. } }        // accepted
//	let s: dyn Shape = Circle { r: 3 }
//	println(s.name())      // compiled, printed a blank line
//
// and an impl method whose signature disagreed with the declaration was accepted
// too, because the dyn call site took its type from the *impl*:
//
//	trait Shape { fn area(self) -> i32; }
//	impl Shape for Circle { fn area(self) -> String { .. } }
//	println(s.area())      // printed `wrong` for a call typed i32
//
// Both are rejected now (E-TRAIT-METHOD, E-TRAIT-IMPL). The accepted half below
// is what keeps the checks from over-reaching: an extra method the trait does not
// declare, a `-> Self` declaration implemented as the owner type, a trait method
// with no receiver, and a generic trait (whose declared types mention a type
// parameter and are therefore not compared) must all keep compiling.

func TestTraitImplMustImplementDeclaredMethods(t *testing.T) {
	cases := []struct {
		name string
		src  string
		// wantMethod is the declared method the diagnostic must name.
		wantMethod string
	}{
		{
			name: "second declared method missing",
			src: `trait Shape {
    fn area(self) -> i32;
    fn name(self) -> i32;
}

struct Circle { r: i32 }

impl Shape for Circle {
    fn area(self) -> i32 { return self.r * self.r }
}

fn main() {
    let s: dyn Shape = Circle { r: 3 }
    println(s.area())
    println(s.name())
}
`,
			wantMethod: "name",
		},
		{
			name: "only method missing",
			src: `trait Shape {
    fn area(self) -> i32;
}

struct Empty { x: i32 }

impl Shape for Empty {
}

fn main() {
    let e: dyn Shape = Empty { x: 1 }
    println(e.area())
}
`,
			wantMethod: "area",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			bag := checkCtorSrc(t, c.src)
			d, ok := findDiagnostic(bag, diagnostics.SeverityError, "does not implement")
			if !ok {
				t.Fatalf("expected a missing-method error, got: %v", bag.All())
			}
			if d.Code != diagnostics.ETraitMethod {
				t.Errorf("diagnostic code = %s, want %s", d.Code, diagnostics.ETraitMethod)
			}
			if !strings.Contains(d.Message, "`"+c.wantMethod+"`") {
				t.Errorf("message %q does not name `%s`", d.Message, c.wantMethod)
			}
			// The diagnostic has to sit on the impl, not on the call site: that
			// is the only place the fix can be made.
			assertLocatedOnLine(t, c.src, d, "impl Shape for")
		})
	}
}

func TestTraitImplMethodSignatureMustMatch(t *testing.T) {
	cases := []struct {
		name string
		src  string
		// want is a fragment the message must contain, so each case says which
		// half of the signature disagreed.
		want string
	}{
		{
			name: "return type",
			src: `trait Shape {
    fn area(self) -> i32;
}

struct Circle { r: i32 }

impl Shape for Circle {
    fn area(self) -> String { return "wrong" }
}

fn main() {
    let s: dyn Shape = Circle { r: 3 }
    println(s.area())
}
`,
			want: "returns `String`",
		},
		{
			name: "parameter type",
			src: `trait Scale {
    fn scale(self, k: i32) -> i32;
}

struct S { n: i32 }

impl Scale for S {
    fn scale(self, k: String) -> i32 { return self.n }
}

fn main() {
    let s: dyn Scale = S { n: 2 }
    println(s.scale(3))
}
`,
			want: "is `i32`",
		},
		{
			name: "parameter count",
			src: `trait Scale {
    fn scale(self, k: i32) -> i32;
}

struct S { n: i32 }

impl Scale for S {
    fn scale(self) -> i32 { return self.n }
}

fn main() {
    let s: dyn Scale = S { n: 2 }
    println(s.scale(3))
}
`,
			want: "takes 1 parameter(s), the impl takes 0",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			bag := checkCtorSrc(t, c.src)
			d, ok := findDiagnostic(bag, diagnostics.SeverityError, "does not match the signature")
			if !ok {
				t.Fatalf("expected a signature-mismatch error, got: %v", bag.All())
			}
			if d.Code != diagnostics.ETraitImpl {
				t.Errorf("diagnostic code = %s, want %s", d.Code, diagnostics.ETraitImpl)
			}
			if !strings.Contains(d.Message, c.want) {
				t.Errorf("message %q does not contain %q", d.Message, c.want)
			}
			// The diagnostic points at the impl method: that is the line to change.
			assertLocatedOnLine(t, c.src, d, "fn ")
		})
	}
}

func TestTraitMethodBodyIsRejected(t *testing.T) {
	src := `trait Greeter {
    fn hello(self) -> i32;
    fn twice(self) -> i32 { return self.hello() * 2 }
}

struct G { v: i32 }

impl Greeter for G {
    fn hello(self) -> i32 { return self.v }
    fn twice(self) -> i32 { return self.v * 2 }
}

fn main() {
    let g: dyn Greeter = G { v: 4 }
    println(g.twice())
}
`
	bag := checkCtorSrc(t, src)
	d, ok := findDiagnostic(bag, diagnostics.SeverityError, "declares a body")
	if !ok {
		t.Fatalf("expected a default-body error, got: %v", bag.All())
	}
	if d.Code != diagnostics.ETraitDefault {
		t.Errorf("diagnostic code = %s, want %s", d.Code, diagnostics.ETraitDefault)
	}
	if !strings.Contains(d.Message, "not dispatched yet") {
		t.Errorf("message %q does not say the body is not dispatched", d.Message)
	}
	// A body is rejected rather than ignored: an ignored body leaves the vtable
	// slot null for every impl that omits the method, which is the same hole
	// E-TRAIT-METHOD exists to close.
	assertLocatedOnLine(t, src, d, "fn twice(self) -> i32 { return self.hello() * 2 }")
}

func TestMatchingTraitImplIsAccepted(t *testing.T) {
	cases := []struct{ name, src string }{
		{
			name: "exact signature",
			src: `trait Shape {
    fn area(self) -> i32;
}

struct Circle { r: i32 }

impl Shape for Circle {
    fn area(self) -> i32 { return self.r * self.r }
}

fn main() {
    let s: dyn Shape = Circle { r: 3 }
    println(s.area())
}
`,
		},
		{
			name: "extra method the trait does not declare",
			src: `trait Shape {
    fn area(self) -> i32;
}

struct Circle { r: i32 }

impl Shape for Circle {
    fn area(self) -> i32 { return self.r }
    fn perimeter(self) -> i32 { return self.r * 6 }
}

fn main() {
    let c = Circle { r: 3 }
    println(c.perimeter())
    let s: dyn Shape = c
    println(s.area())
}
`,
		},
		{
			name: "Self return type spelled as the owner",
			src: `trait Dup {
    fn dup(self) -> Self;
}

struct T { v: i32 }

impl Dup for T {
    fn dup(self) -> T { return T { v: self.v + 1 } }
}

fn main() {
    let t: dyn Dup = T { v: 1 }
    println(t.dup().v)
}
`,
		},
		{
			name: "trait method with no receiver",
			src: `trait Counter {
    fn make() -> i32;
    fn value(self) -> i32;
}

struct C { v: i32 }

impl Counter for C {
    fn make() -> i32 { return 7 }
    fn value(self) -> i32 { return self.v }
}

fn main() {
    let c: dyn Counter = C { v: 5 }
    println(c.value())
    println(c.make())
}
`,
		},
		{
			// A generic trait's declared types mention `T`, so the signature is
			// not compared: without substitution a comparison would report a
			// mismatch that is not there.
			name: "generic trait",
			src: `trait Conv[T] {
    fn conv(v: T) -> i32;
}

struct A { x: i32 }

impl Conv[A] for A {
    fn conv(v: A) -> i32 { return v.x + 1 }
}

fn main() {
    println(A::conv(A { x: 41 }))
}
`,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			bag := checkCtorSrc(t, c.src)
			for _, d := range bag.All() {
				if d.Severity != diagnostics.SeverityError {
					continue
				}
				t.Fatalf("unexpected error %s: %s", d.Code, d.Message)
			}
		})
	}
}

// A trait whose method has its own type parameters cannot back a `dyn Trait`
// object: a vtable slot is one fixed function pointer and a generic method has
// no single instantiation to point it at. PRD p1-08 section 12 names
// E-TRAIT-OBJECT for this and section 16 says object safety "must be enforced".
//
// Before the check existed the trait object itself was accepted and the failure
// surfaced from a later pass as an *internal* error at no source location:
//
//	:0:0: error[E-TYPE-039]: unknown type T (env depth=0)
//
// which named a type parameter the user never wrote at a location they could not
// see, for every program that used such a trait object at all.
func TestTraitObjectRejectsGenericMethod(t *testing.T) {
	src := `trait Mapper {
    fn plain(self) -> i32;
    fn map_it[T](self, v: T) -> i32;
}

struct D { k: i32 }

impl Mapper for D {
    fn plain(self) -> i32 { return self.k }
    fn map_it[T](self, v: T) -> i32 { return self.k }
}

fn main() {
    let d: dyn Mapper = D { k: 2 }
    println(d.plain())
}
`
	bag := checkCtorSrc(t, src)
	d, ok := findDiagnostic(bag, diagnostics.SeverityError, "is not object-safe")
	if !ok {
		t.Fatalf("expected an object-safety error, got: %v", bag.All())
	}
	if d.Code != diagnostics.ETraitObject {
		t.Errorf("diagnostic code = %s, want %s", d.Code, diagnostics.ETraitObject)
	}
	// The reason names the offending method and its parameters, so the fix is
	// visible from the message alone.
	if !strings.Contains(d.Message, "`fn map_it`") || !strings.Contains(d.Message, "`T`") {
		t.Errorf("message %q does not name the generic method and its parameters", d.Message)
	}
	// It points at the `dyn` spelling: that is the line to change.
	assertLocatedOnLine(t, src, d, "let d: dyn Mapper = D { k: 2 }")
	// The unbound `T` is no longer resolved by a later pass, so the object-safety
	// error is the only error: an internal `unknown type T` would mean the check
	// fired after the damage instead of before it.
	for _, other := range bag.All() {
		if other.Severity == diagnostics.SeverityError && other.Code == diagnostics.EType039 {
			t.Errorf("internal error leaked past the object-safety check: %s", other.Message)
		}
	}
}

// The object-safety check must stay out of the way of a trait that *is* object
// safe, including one whose methods take generic *container* arguments (a
// `Vec[i32]` parameter mentions no type parameter of its own).
func TestTraitObjectAcceptsNonGenericMethods(t *testing.T) {
	src := `trait Shape {
    fn area(self) -> i32;
    fn scaled(self, k: i32) -> i32;
}

struct Circle { r: i32 }

impl Shape for Circle {
    fn area(self) -> i32 { return self.r * self.r }
    fn scaled(self, k: i32) -> i32 { return self.r * self.r * k }
}

fn main() {
    let s: dyn Shape = Circle { r: 2 }
    println(s.area())
    println(s.scaled(3))
}
`
	bag := checkCtorSrc(t, src)
	for _, d := range bag.All() {
		if d.Severity != diagnostics.SeverityError {
			continue
		}
		t.Fatalf("unexpected error %s: %s", d.Code, d.Message)
	}
}
