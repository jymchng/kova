package sema

import (
	"testing"
)

// TestIntSuffixSelectsLiteralType: a suffix that ends in a digit (`u8`, `i32`,
// `u64`) selects the literal's type exactly like a letter-ending one
// (`usize`). The check is direct - the HIR IntLit carries the type it was
// typed as, so no runtime test can hide a wrong width.
//
// Before the fix `intSuffix` scanned backward and returned "" the moment it
// met a digit, so `42u64` was typed i32: `let a: u64 = 42u64` was rejected
// with "cannot assign i32 to u64" and `let g = 42u64` inferred i32.
func TestIntSuffixSelectsLiteralType(t *testing.T) {
	src := `fn main() -> i32 {
    let a: u64 = 42u64;
    let b: u8 = 42u8;
    let c: i32 = 42i32;
    let d: i64 = 200i64;
    let e: usize = 42usize;
    let f: u8 = 0xFFu8;
    let g = 42u64;
    let h: u64 = g;
    return 0;
}`
	prog, bag := analyze(t, src)
	requireNoErrors(t, bag)

	want := map[string]TypeKind{
		"a": TypeU64,
		"b": TypeU8,
		"c": TypeI32,
		"d": TypeI64,
		"e": TypeUSize,
		"f": TypeU8,
		// Unannotated: the suffix is the only thing that can make this a u64.
		"g": TypeU64,
		"h": TypeU64,
	}

	fn := findFunction(t, prog, "main")
	seen := map[string]bool{}
	for _, st := range fn.Body.Stmts {
		let, ok := st.(*LetStmt)
		if !ok {
			continue
		}
		wk, ok := want[let.Name]
		if !ok {
			continue
		}
		seen[let.Name] = true
		got := let.Init.Type()
		if got == nil || got.Kind != wk {
			raw := ""
			if lit, ok := let.Init.(*IntLit); ok {
				raw = lit.Raw
			}
			t.Errorf("let %s = %s: initializer typed %v, want %v", let.Name, raw, got, wk)
		}
		// For the unannotated case the inferred local type must match too.
		if let.Name == "g" && (let.Ty == nil || let.Ty.Kind != TypeU64) {
			t.Errorf("let g has inferred type %v, want u64", let.Ty)
		}
	}
	for name := range want {
		if !seen[name] {
			t.Errorf("let %s was not found in the lowered body", name)
		}
	}
}

// TestIntSuffixMismatchIsRejected: the suffix really decides the type, so a u8
// literal is not silently accepted where an i32 is declared.
func TestIntSuffixMismatchIsRejected(t *testing.T) {
	_, bag := analyze(t, "fn main() -> i32 {\n    let x: i32 = 42u8;\n    return 0;\n}\n")
	requireErrorContaining(t, bag, "cannot assign u8 to i32")
}

// TestUnknownIntSuffixIsReported: an unknown suffix is a mistake in the
// literal, not a reason to keep the i32 default silently. `42zz` used to be
// accepted as an unsuffixed i32 with no diagnostic at all.
func TestUnknownIntSuffixIsReported(t *testing.T) {
	_, bag := analyze(t, "fn main() -> i32 {\n    let x = 42zz;\n    return 0;\n}\n")
	requireErrorContaining(t, bag, `unknown integer type suffix "zz"`)
}
