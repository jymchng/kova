package sema

import (
	"strings"
	"testing"
)

// Tests for how a nominal type is rendered in a type-mismatch message.
//
// Every declaration is registered under a module-qualified path (`net::Socket`)
// so that two same-named types stay distinguishable, and the resolver builds the
// root module's qualifier from filepath.Base("") - which is "." - so a type
// declared in the root module carries the path `.::S`. Diagnostics print the
// path, so the two messages a reader meets most often named the type with a
// qualifier that no source file can spell:
//
//	struct S { n: i32 }
//	fn f(s: S) {}
//	let x: S = 1        // E-TYPE-014: cannot assign i32 to .::S
//	f(1)                // E-CALL-112: ... the parameter has type .::S
//
// Type.String trims that prefix (see displayTypePath); a type from a non-root
// module keeps its qualifier, which is real information.

// rootModuleTypeCases is one declaration plus the spelling a program writes to
// name the type it declares.
var rootModuleTypeCases = []struct {
	kind    string
	decl    string
	written string // the annotation a program writes
	want    string // the name the diagnostic must print
}{
	{
		kind:    "struct",
		decl:    "struct S { n: i32 }",
		written: "S",
		want:    "S",
	},
	{
		kind:    "enum",
		decl:    "enum E { A }",
		written: "E",
		want:    "E",
	},
	{
		// `type Al = S` is transparent: resolving the annotation yields `S`,
		// which is the same type, so the message names the type the value
		// actually has. What matters here is that the name is neither `S`
		// nor `<unknown>`.
		kind:    "alias",
		decl:    "struct S { n: i32 }\ntype Al = S",
		written: "Al",
		want:    "S",
	},
}

// TestRootModuleTypeRendersWithoutQualifier pins the exact text of the two
// messages every type mismatch goes through, for a root-module struct, enum and
// alias: no ``, no `<unknown>`, just the type's name.
func TestRootModuleTypeRendersWithoutQualifier(t *testing.T) {
	for _, tc := range rootModuleTypeCases {
		t.Run(tc.kind, func(t *testing.T) {
			src := tc.decl + `
fn take(v: ` + tc.written + `) -> i32 { return 0 }

fn main() {
    let x: ` + tc.written + ` = 1;
    take(1)
}
`
			_, bag := analyze(t, src)
			requireErrorContaining(t, bag,
				"cannot assign i32 to "+tc.want)
			requireErrorContaining(t, bag,
				"type mismatch in call to `take`: argument 1 has type i32, but the parameter has type "+tc.want)
			// Nothing else may reintroduce the qualifier, and the declared
			// type must never be printed as `<unknown>`.
			for _, d := range bag.All() {
				if strings.Contains(d.Message, ".::") {
					t.Fatalf("diagnostic still carries the root module's qualifier: %q", d.Message)
				}
				if strings.Contains(d.Message, "<unknown>") {
					t.Fatalf("diagnostic names no type: %q", d.Message)
				}
			}
		})
	}
}

// TestPrivateRootModuleTypeRendersWithoutQualifier covers the one diagnostic
// that prints a named type's path itself rather than going through
// Type.String: E-USE-PRIVATE. Reaching a root-module type from a child module
// spells it `nova::Secret`, and the message must name the type as `Secret`, not
// by the resolver's `.::` prefix.
func TestPrivateRootModuleTypeRendersWithoutQualifier(t *testing.T) {
	modSrc := `pub fn peek(s: nova::Secret) -> i32 { return s.v }
`
	mainSrc := `
struct Secret { v: i32 }
mod inner

fn main() {
    println(inner::peek(0))
}
`
	bag, _ := analyzeModulePair(t, "inner", modSrc, mainSrc)
	requireErrorContaining(t, bag, "type Secret is private and cannot be accessed from module inner")
	for _, d := range bag.All() {
		if strings.Contains(d.Message, ".::") {
			t.Fatalf("diagnostic still carries the root module's qualifier: %q", d.Message)
		}
	}
}

// TestNonRootModuleTypeKeepsQualifier is the other half of the rule: trimming
// the root module's empty qualifier must not drop a real one, because
// `inner::T` and a root-module `T` are different types and the message has to
// say which it means.
func TestNonRootModuleTypeKeepsQualifier(t *testing.T) {
	modSrc := `pub struct T { m: i32 }
`
	mainSrc := `
mod inner use T

fn take(v: T) -> i32 { return v.m }

fn main() {
    let x: T = 1;
    take(1)
}
`
	bag, _ := analyzeModulePair(t, "inner", modSrc, mainSrc)
	requireErrorContaining(t, bag, "cannot assign i32 to inner::T")
	requireErrorContaining(t, bag,
		"type mismatch in call to `take`: argument 1 has type i32, but the parameter has type inner::T")
}
