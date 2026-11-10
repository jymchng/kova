package e2e

import (
	"strings"
	"testing"
)

// IR checks for PRD p4-09 archetype construction and field defaults.
//
// pkg/sema pins which constructions are accepted and which are rejected; these
// tests pin what comes out of the backend, because that is where the defect this
// PRD fixed actually lived: `struct V { x: i32 = 5 }` with `V {}` type-checked
// and printed 0, since the literal never named the field and nothing else stored
// one. A sema-only test cannot tell "the default was checked" from "the default
// was stored", and the runtime fixtures cannot tell which instruction stored it.
//
// The assertions name constants and the LLVM struct type, so a default that stops
// being applied, is applied at the wrong slot, or loses its conversion shows up
// as a missing or differently typed store rather than as a passing test.

// archetypeDefaultProgram: three fields, three kinds of default. `n` and `count`
// are integer constants, `name` is a `&str` literal in an owned `String` field
// (the conversion case), and nothing is supplied by the literal.
const archetypeDefaultProgram = `
struct Record {
    n: i32 = 5,
    count: i32 = 7,
    name: String = "d",
}

fn main() {
    let r = Record {}
    println(f"{r.n} {r.count} {r.name}")
}
`

// TestArchetypeLayoutIsDeclarationOrder: a struct is one LLVM slot per field in
// declaration order, with no reordering and no packing. This is the layout the
// field gets and the offset a default is stored at, so it is asserted once here
// rather than inferred from an offset arithmetic test.
func TestArchetypeLayoutIsDeclarationOrder(t *testing.T) {
	r := CompileOK(t, archetypeDefaultProgram, true)
	if !r.HasIR {
		t.Fatal("expected IR")
	}
	if !strings.Contains(r.LLVMIR, "{i32, i32, { i8*, i64, i64 }}") {
		t.Fatalf("expected the struct type {i32, i32, { i8*, i64, i64 }} (i32, i32, String in declaration order); IR:\n%s",
			firstLines(r.LLVMIR, 40))
	}
}

// TestArchetypeDefaultsAreStored: each omitted field is stored from its default,
// in the field's own slot. Before the fix no store existed for any of them.
func TestArchetypeDefaultsAreStored(t *testing.T) {
	r := CompileOK(t, archetypeDefaultProgram, true)
	if !r.HasIR {
		t.Fatal("expected IR")
	}
	for _, want := range []string{
		"store i32 5, i32*",       // n: i32 = 5
		"store i32 7, i32*",       // count: i32 = 7
		"store { i8*, i64, i64 }", // name: String = "d" -> an owned String slot
	} {
		if !strings.Contains(r.LLVMIR, want) {
			t.Fatalf("expected the default to be stored (%q); IR:\n%s", want, firstLines(r.LLVMIR, 60))
		}
	}
}

// TestArchetypeStringDefaultIsConverted: the `&str` literal in a `String` field
// must reach the slot as an owned three-word String. Checking the default without
// converting it is what produced the observed llc failure
// ("'%sval2.21' defined with type '{ ptr, i64 }' but expected '{ ptr, i64, i64 }'"),
// so this test asserts the two-word form never appears as a struct-field store
// type while the three-word form does.
func TestArchetypeStringDefaultIsConverted(t *testing.T) {
	r := CompileOK(t, archetypeDefaultProgram, true)
	if !r.HasIR {
		t.Fatal("expected IR")
	}
	if !strings.Contains(r.LLVMIR, "@kova_str_concat") {
		t.Fatalf("expected the &str default to be materialised as an owned String (kova_str_concat); IR:\n%s",
			firstLines(r.LLVMIR, 60))
	}
	if strings.Contains(r.LLVMIR, "store { i8*, i64 }") {
		t.Fatalf("a two-word &str was stored as a struct field, which llc rejects; IR:\n%s",
			firstLines(r.LLVMIR, 60))
	}
}

// TestArchetypeProvidedFieldReplacesDefault: an explicit field must be stored
// instead of its default, not in addition to it. The two fields left out keep
// their defaults, so this is the mixed case a "default always wins" or "literal
// wins for every field" bug would fail.
func TestArchetypeProvidedFieldReplacesDefault(t *testing.T) {
	const src = `
struct Record {
    n: i32 = 5,
    count: i32 = 7,
}

fn main() {
    let r = Record { n := 1 }
    println(f"{r.n} {r.count}")
}
`
	r := CompileOK(t, src, true)
	if !r.HasIR {
		t.Fatal("expected IR")
	}
	// Scope the three assertions to the program's own body: the runtime is Kova
	// source compiled into the same module now, so a "store i32 5" anywhere in
	// the module could belong to a runtime helper rather than to this literal.
	main := functionBody(t, r.LLVMIR, "i32 @__kova_main")
	if !strings.Contains(main, "store i32 1, i32*") {
		t.Fatalf("expected the explicit value to be stored; IR:\n%s", firstLines(r.LLVMIR, 60))
	}
	if !strings.Contains(main, "store i32 7, i32*") {
		t.Fatalf("expected the omitted field to keep its default; IR:\n%s", firstLines(r.LLVMIR, 60))
	}
	if strings.Contains(main, "store i32 5, i32*") {
		t.Fatalf("the default of a field the literal supplied must not be stored at all; IR:\n%s",
			firstLines(r.LLVMIR, 60))
	}
}
