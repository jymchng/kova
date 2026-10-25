package sema

import (
	"testing"

	"github.com/kova/kova-compiler/pkg/diagnostics"
)

// Tests for named call arguments and default parameter values (PRD p2-02).
//
// The binder itself is older than these tests; what was *not* pinned is the
// declaration-time half of section 12. `validateParamDefaults` documented that
// it checks "default expressions type-check against their parameter's declared
// type" but only ever enforced the ordering rule, so `fn f(x: i32 = "s")` was
// accepted until the day somebody called it -- and then the mismatch surfaced
// at the call site, where the message points at the caller rather than at the
// declaration that is actually wrong.
//
// E-CALL-120 closes that. The tests below pin both directions: the mismatch is
// reported, and every legitimate default -- one naming an earlier parameter,
// one naming a module constant, one that is merely a different integer width --
// stays accepted.

func TestDefaultValueIsCheckedAgainstItsParameterType(t *testing.T) {
	_, bag := analyze(t, `
fn f(x: i32 = "not an int") -> i32 { return x }

fn main() {
    println(f());
}
`)
	if !hasCode(bag, diagnostics.ECall120) {
		t.Fatalf("a string default for an i32 parameter must report E-CALL-120, got: %v", bag.All())
	}
}

func TestDefaultValueDiagnosticNamesBothTypes(t *testing.T) {
	_, bag := analyze(t, `
fn f(x: i32 = "not an int") -> i32 { return x }

fn main() {
    println(f());
}
`)
	msg := messageOfCode(bag, diagnostics.ECall120)
	if msg == "" {
		t.Fatalf("no E-CALL-120 was produced: %v", bag.All())
	}
	// The reader has to be told which declaration is wrong *and* why, without
	// going to look up the parameter's type.
	for _, want := range []string{"x", "i32", "&str"} {
		if !contains(msg, want) {
			t.Errorf("E-CALL-120 must name %q, got %q", want, msg)
		}
	}
}

// A default that names a parameter declared before it is legal (section 8) and
// must not be mistaken for an undefined name. The declaration-time probe has to
// put the earlier parameters in scope for exactly this case.
func TestDefaultValueMayNameAnEarlierParameter(t *testing.T) {
	_, bag := analyze(t, `
fn configure(base: i32, doubled: i32 = base * 2) -> i32 { return doubled }

fn main() {
    println(configure(10));
}
`)
	if bag.HasErrors() {
		t.Fatalf("`doubled: i32 = base * 2` must be accepted, got: %v", bag.All())
	}
}

// A default may name a module constant (section 4).
func TestDefaultValueMayNameAModuleConstant(t *testing.T) {
	_, bag := analyze(t, `
const PORT: i32 = 8080;

fn connect(host: i32, port: i32 = PORT) -> i32 { return port }

fn main() {
    println(connect(1));
}
`)
	if bag.HasErrors() {
		t.Fatalf("a default naming a module constant must be accepted, got: %v", bag.All())
	}
}

// A default of a different integer width is usable at the parameter type, the
// same leniency a call argument gets; the probe must not invent a mismatch.
func TestDefaultValueOfAnotherIntegerWidthIsAccepted(t *testing.T) {
	_, bag := analyze(t, `
fn f(x: i64 = 1) -> i64 { return x }

fn main() {
    println(f());
}
`)
	if bag.HasErrors() {
		t.Fatalf("an integer default must be accepted at any integer parameter type, got: %v", bag.All())
	}
}

// The four call-site diagnostics of section 12, each asserted by code so a
// renumbered or dropped report cannot pass as "some error".
func TestNamedArgumentDiagnostics(t *testing.T) {
	cases := []struct {
		name string
		code diagnostics.Code
		src  string
	}{
		{
			name: "unknown name",
			code: diagnostics.ECall117,
			src:  "fn f(a: i32, b: i32) -> i32 { return a + b }\nfn main() { println(f(1, zzz: 2)); }",
		},
		{
			name: "duplicate name",
			code: diagnostics.ECall069,
			src:  "fn f(a: i32, b: i32) -> i32 { return a + b }\nfn main() { println(f(a: 1, a: 2)); }",
		},
		{
			name: "missing required",
			code: diagnostics.ECall094,
			src:  "fn f(a: i32, b: i32) -> i32 { return a + b }\nfn main() { println(f(1)); }",
		},
		{
			name: "positional after named",
			code: diagnostics.ECall099,
			src:  "fn f(a: i32, b: i32) -> i32 { return a + b }\nfn main() { println(f(b: 1, 2)); }",
		},
		{
			name: "required after defaulted",
			code: diagnostics.ECall098,
			src:  "fn f(a: i32 = 1, b: i32) -> i32 { return a + b }\nfn main() { println(f(1, 2)); }",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, bag := analyze(t, tc.src)
			if !hasCode(bag, tc.code) {
				t.Fatalf("%s: expected %s, got: %v", tc.name, tc.code, bag.All())
			}
		})
	}
}

// Keyword arguments are resolved by name, not by position: supplying them out
// of declaration order has to bind the right parameter (section 13).
func TestNamedArgumentsBindRegardlessOfOrder(t *testing.T) {
	_, bag := analyze(t, `
fn make(a: i32, b: i32, c: i32) -> i32 { return a * 100 + b * 10 + c }

fn main() {
    println(make(c: 3, a: 1, b: 2));
    println(make(1, c: 3, b: 2));
}
`)
	if bag.HasErrors() {
		t.Fatalf("named arguments must bind out of order, got: %v", bag.All())
	}
}

// A function that declares defaults may still be called with every argument
// supplied positionally.
func TestDefaultsDoNotForbidPositionalCalls(t *testing.T) {
	_, bag := analyze(t, `
fn connect(host: i32, port: i32 = 8080, tls: i32 = 1) -> i32 { return host + port + tls }

fn main() {
    println(connect(1));
    println(connect(1, 2));
    println(connect(1, 2, 3));
}
`)
	if bag.HasErrors() {
		t.Fatalf("positional calls must remain valid, got: %v", bag.All())
	}
}

// messageOfCode returns the message of the first diagnostic carrying code, or
// "" when there is none.
func messageOfCode(bag *diagnostics.Bag, code diagnostics.Code) string {
	for _, d := range bag.All() {
		if d.Code == code {
			return d.Message
		}
	}
	return ""
}

func contains(s, sub string) bool {
	if len(sub) == 0 {
		return true
	}
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}

// A call written with no arguments at all still has to bind: binding is what
// reports a parameter that has no default, so `f()` for a one-parameter
// function is a missing argument, not a call with an empty argument list.
//
// The dispatch in the checker used to be `len(rawArgs) > 0`, which sent the
// zero-argument call down the legacy positional path; that path performs no
// missing-argument check, so `f()` type-checked and then called through a
// garbage slot.
func TestZeroArgumentCallReportsAMissingRequiredParameter(t *testing.T) {
	_, bag := analyze(t, `
fn f(a: i32) -> i32 { return a }

fn main() {
    println(f());
}
`)
	msg := messageOfCode(bag, diagnostics.ECall094)
	if msg == "" {
		t.Fatalf("a zero-argument call to a function with a required parameter must report E-CALL-094, got: %v", bag.All())
	}
	if !contains(msg, "`a`") || !contains(msg, "f") {
		t.Errorf("E-CALL-094 must name the parameter and the callee, got %q", msg)
	}
}

// The same shape when the callee also declares a default: only the parameter
// without a default is missing.
func TestZeroArgumentCallReportsOnlyTheDefaultlessParameter(t *testing.T) {
	_, bag := analyze(t, `
fn g(a: i32, b: i32 = 2) -> i32 { return a * 100 + b }

fn main() {
    println(g());
}
`)
	missing := 0
	for _, d := range bag.All() {
		if d.Code == diagnostics.ECall094 {
			missing++
			if !contains(d.Message, "`a`") {
				t.Errorf("the missing parameter is `a`, the message names %q", d.Message)
			}
		}
	}
	if missing != 1 {
		t.Fatalf("exactly one parameter is missing, got %d report(s): %v", missing, bag.All())
	}
}

// A keyword naming a parameter that a positional argument already filled is a
// second binding of the same parameter. It used to be dropped by the
// `if bound[idx]` guard, so `g(1, a: 5)` compiled and silently used the 1.
func TestNamedArgumentCannotRebindAPositionalParameter(t *testing.T) {
	_, bag := analyze(t, `
fn g(a: i32, b: i32 = 2) -> i32 { return a * 100 + b }

fn main() {
    println(g(1, a: 5));
}
`)
	msg := messageOfCode(bag, diagnostics.ECall069)
	if msg == "" {
		t.Fatalf("a keyword rebinding a positional parameter must report E-CALL-069, got: %v", bag.All())
	}
	if !contains(msg, "`a`") {
		t.Errorf("E-CALL-069 must name the parameter, got %q", msg)
	}
}

// A keyword for a parameter *after* the positional ones is not a duplicate,
// so the new check must not turn `g(1, b: 5)` into an error.
func TestNamedArgumentAfterThePositionalOnesIsNotADuplicate(t *testing.T) {
	_, bag := analyze(t, `
fn g(a: i32, b: i32 = 2) -> i32 { return a * 100 + b }

fn main() {
    println(g(1, b: 5));
}
`)
	if bag.HasErrors() {
		t.Fatalf("a keyword for an unbound parameter must be accepted, got: %v", bag.All())
	}
}

// Calling a function whose parameters all have defaults with no arguments is
// legal, and every parameter is filled by its default.
func TestZeroArgumentCallFillsEveryDefault(t *testing.T) {
	_, bag := analyze(t, `
fn pair(a: i32 = 4, b: i32 = 5) -> i32 { return a * 10 + b }

fn main() {
    println(pair());
}
`)
	if bag.HasErrors() {
		t.Fatalf("a zero-argument call to an all-defaults function must be accepted, got: %v", bag.All())
	}
}

// The zero-argument shape through a method call: the receiver is not an
// argument, so `s.m()` with `fn m(self, a: i32)` is still missing `a`.
func TestZeroArgumentMethodCallReportsAMissingRequiredParameter(t *testing.T) {
	_, bag := analyze(t, `
struct S { v: i32 }

impl S {
    fn m(self, a: i32, b: i32 = 3) -> i32 { return a * 100 + b }
}

fn main() {
    let s = S { v: 1 };
    println(s.m());
}
`)
	if !hasCode(bag, diagnostics.ECall094) {
		t.Fatalf("a zero-argument method call with a required parameter must report E-CALL-094, got: %v", bag.All())
	}
}
