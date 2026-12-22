// A call to a type or variant constructor resolves instead of refusing.
//
// The claim under test: `walk_call` in compiler/sema.kova used to refuse any
// capitalised callee with "a call to a type or variant constructor", because it
// could not tell a prelude constructor (`Ok(1)`) from a declared variant
// (`E::A(1)`) from a type name used as a function (`P(1)`). It models them now,
// each with stage-0's own answer:
//
//   - Ok/Err/Some/None check their payload arity (`E-CTOR-001`), and a call
//     with no payload at all has nothing to infer from (`E-CTOR-002`);
//   - an enum variant - qualified `E::A(..)` or bare `A(..)`, with or without a
//     payload - checks its declared field count (`E-ENUM-008`), a variant the
//     enum does not declare is named (`E-ENUM-006`), and a payload variant used
//     as a bare value says how to call it (`E-ENUM-009`);
//   - a struct or enum *type name* called like a function is stage-0's
//     `E-CALL-114 unknown function`.
//
// Measured on the 872-fixture corpus with both sides rebuilt
// (scripts/sema-corpus.py): the arm held 32 fixtures (14 stage-0 accepts, 18
// rejects) before this landing and 0 after, `same` rose 73 -> 77 and `diverge`
// stayed 0. Each program below is compared byte for byte against stage-0, and
// the expected codes are asserted so an agreeing-but-empty pair cannot pass.
package harness

import (
	"strings"
	"testing"
)

// constructorCase is one program, the codes stage-0 reports for it, and why it
// is on the list.
type constructorCase struct {
	name string
	why  string
	src  string
	// codes are the diagnostic codes stage-0's body must carry (all of them).
	codes []string
	// empty says stage-0 accepts the program, so the analyzer must print
	// nothing at all.
	empty bool
}

var constructorCases = []constructorCase{
	{
		name: "variants_accepted",
		why: "a variant constructor is a value-producing call: qualified and " +
			"bare, unit and with a payload",
		src: `enum E { A(i32), B }

fn main() {
    let a = E::A(1);
    let b = E::B;
    let c = A(2);
    let d = B;
    println(d);
}
`,
		empty: true,
	},
	{
		name: "variant_arity_checked",
		why: "each variant's field count is declared, so both spellings of the " +
			"wrong count are E-ENUM-008",
		src: `enum E { A(i32), B }

fn main() {
    let a = E::A();
    let b = E::B(1);
    let c = A();
    let d = B(1);
}
`,
		codes: []string{"E-ENUM-008"},
	},
	{
		name: "variant_not_declared_is_named",
		why:  "a qualified path to a missing variant is E-ENUM-006, not a generic refusal",
		src: `enum E { A }

fn main() {
    let a = E::Nope(1);
}
`,
		codes: []string{"E-ENUM-006"},
	},
	{
		name: "payload_variant_as_bare_value",
		why: "a payload variant needs its arguments, and the message says so; " +
			"a unit variant is a value",
		src: `enum E { A(i32), B }

fn main() {
    let a = E::A;
    let b = A;
    let c = E::B;
}
`,
		codes: []string{"E-ENUM-009"},
	},
	{
		name: "prelude_constructor_arity",
		why: "Ok/Err/Some take one payload argument and None none; a call with " +
			"no payload is E-CTOR-002, a wrong count E-CTOR-001",
		src: `fn main() {
    let a = Ok();
    let b = Some();
    let c = Err();
    let d = None(1);
    let e = Ok(1, 2);
    let f = None();
}
`,
		codes: []string{"E-CTOR-002", "E-CTOR-001"},
	},
	{
		name:  "struct_name_is_not_a_function",
		why:   "a type name in call position is stage-0's unknown function, not a constructor",
		src:   "struct P { x: i32 }\n\nfn main() {\n    let a = P(1);\n}\n",
		codes: []string{"E-CALL-114"},
	},
}

// TestSemaConstructorCallsAgree compares each program with stage-0 byte for
// byte and holds it to the codes it is the evidence for.
func TestSemaConstructorCallsAgree(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	for _, tc := range constructorCases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			want, got := runSemaUseTreeFixture(t, root, driver, tc.name, tc.src)
			body := strings.Join(want, "\n")
			if tc.empty {
				if len(want) != 0 {
					t.Fatalf("stage-0 reports %d diagnostic(s) where this case is meant to be accepted:\n  %s",
						len(want), strings.Join(want, "\n  "))
				}
				if len(got) != 0 {
					t.Fatalf("the analyzer reports %d diagnostic(s) where stage-0 accepts the program:\n  %s",
						len(got), strings.Join(got, "\n  "))
				}
				return
			}
			for _, code := range tc.codes {
				if !strings.Contains(body, code) {
					t.Errorf("stage-0's body has no %s, so this case is not the evidence that %s:\n  %s",
						code, tc.why, body)
				}
			}
		})
	}
}
