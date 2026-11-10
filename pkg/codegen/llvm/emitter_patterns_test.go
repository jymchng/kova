package llvm

import (
	"strings"
	"testing"
)

// TestEmitBuiltinPatternSubpatterns verifies that a top-level built-in
// Result pattern really tests its sub-pattern, not just the is_ok
// discriminant byte.
//
// Before the fix, `emitPatternTest` sent a top-level `BuiltinVariantPat`
// through `emitBuiltinVariantTest`, which compared only the discriminant, so
// `Ok(0)` matched every `Ok` value and the first arm always won. The IR for
// that shape contains no `and i1` at all; after routing the case through
// `emitPatternCond` the arm tests the discriminant *and* the extracted
// payload.
func TestEmitBuiltinPatternSubpatterns(t *testing.T) {
	ir, _ := compileToIR(t, `
fn classify(r: Result<i32, String>) -> i32 {
    return match r {
        Ok(0) => 1,
        Ok(_) => 2,
        Err(_) => 3,
    }
}
fn main() {
    println(classify(Ok(0)))
}
`)
	// The Ok(0) arm must conjoin the discriminant test with a literal
	// comparison against the extracted payload.
	if !strings.Contains(ir, "and i1") {
		t.Error("expected the Ok(0) arm to conjoin a payload comparison (and i1); got none")
	}
	if !strings.Contains(ir, "icmp eq i32 0, ") {
		t.Error("expected a literal payload comparison `icmp eq i32 0, <payload>`")
	}
	// The `Ok(_)` arm tests only the discriminant, so exactly one payload
	// comparison is emitted for the two Ok arms.
	if n := strings.Count(ir, "icmp eq i32 0, "); n != 1 {
		t.Errorf("expected exactly 1 literal payload comparison, got %d", n)
	}
}

// TestEmitBuiltinPatternNestedSubpatterns verifies that nested built-in
// sub-patterns are tested recursively: `Ok(Some(1))` must test the outer
// discriminant, the inner discriminant and the inner literal, which shows up
// as two nested conjunctions.
//
// The match is written out in full (`Ok(None)` included) because nested payload
// coverage is judged on the patterns: `Ok(Some(..))` plus `Err(..)` leaves
// `Ok(None)` open, which is E-MATCH-003 (see
// pkg/sema/checker_exhaustive_nested.go). What this test pins is the lowering of
// the nested sub-patterns, so the coverage has to be complete for it to reach
// codegen at all.
func TestEmitBuiltinPatternNestedSubpatterns(t *testing.T) {
	ir, _ := compileToIR(t, `
fn f(r: Result<Option<i32>, String>) -> i32 {
    return match r {
        Ok(Some(1)) => 100,
        Ok(Some(n)) => n,
        Ok(None) => 200,
        Err(_) => 300,
    }
}
fn main() {
    println(f(Ok(Some(1))))
}
`)
	if n := strings.Count(ir, "and i1"); n < 2 {
		t.Errorf("expected nested conjunctions for Ok(Some(1)); got %d `and i1`", n)
	}
	if !strings.Contains(ir, "icmp eq i32 1, ") {
		t.Error("expected the nested literal payload comparison `icmp eq i32 1, <payload>`")
	}
}

// TestEmitBuiltinPatternOptionSubpatterns is the Option counterpart of
// TestEmitBuiltinPatternSubpatterns: `Some(1)` must not be confused with
// `Some(_)`.
func TestEmitBuiltinPatternOptionSubpatterns(t *testing.T) {
	ir, _ := compileToIR(t, `
fn opt(o: Option<i32>) -> i32 {
    return match o {
        Some(1) => 10,
        Some(_) => 20,
        None => 30,
    }
}
fn main() {
    println(opt(Some(1)))
}
`)
	if !strings.Contains(ir, "icmp eq i32 1, ") {
		t.Error("expected a literal payload comparison `icmp eq i32 1, <payload>` for Some(1)")
	}
	if !strings.Contains(ir, "and i1") {
		t.Error("expected the Some(1) arm to conjoin the discriminant and payload tests")
	}
}

// TestEmitStringLiteralPattern verifies that a literal pattern on a `str`
// scrutinee is lowered to a real string comparison, never to `icmp` on a
// struct value (which `llc` rejects with "icmp requires integer operands").
func TestEmitStringLiteralPattern(t *testing.T) {
	ir, _ := compileToIR(t, `
fn f(s: &str) -> i32 {
    return match s {
        "a" => 1,
        _ => 2,
    }
}
fn main() {
    println(f("a"))
}
`)
	if !strings.Contains(ir, "call i32 @kova_str_eq") {
		t.Error("expected the string literal pattern to call @kova_str_eq")
	}
	if strings.Contains(ir, "icmp eq { i8*, i64 }") || strings.Contains(ir, "icmp eq { i8*, i64, i64 }") {
		t.Error("a string literal pattern must not use icmp on a struct value")
	}
}

// TestEmitStringLiteralPatternOnString verifies the same for an owned String
// scrutinee, where the literal is a `&str` ({ i8*, i64 }) but the scrutinee is
// a String ({ i8*, i64, i64 }); both operands must be extracted by their own
// type.
func TestEmitStringLiteralPatternOnString(t *testing.T) {
	ir, _ := compileToIR(t, `
fn f(s: String) -> i32 {
    return match s {
        "hi" => 1,
        _ => 2,
    }
}
fn main() {
    println(f("hi"))
}
`)
	if !strings.Contains(ir, "call i32 @kova_str_eq") {
		t.Error("expected @kova_str_eq for a String scrutinee")
	}
	if !strings.Contains(ir, "icmp ne i32") {
		t.Error("expected the @kova_str_eq result to be compared against 0")
	}
}

// TestEmitNestedStringLiteralPattern verifies that a string literal nested
// inside a built-in Result pattern (Ok("ok")) also uses the real string
// comparison, i.e. it goes through the same recursive path.
func TestEmitNestedStringLiteralPattern(t *testing.T) {
	ir, _ := compileToIR(t, `
fn f(r: Result<String, String>) -> i32 {
    return match r {
        Ok("ok") => 1,
        _ => 2,
    }
}
fn main() {
    println(f(Ok("ok")))
}
`)
	if !strings.Contains(ir, "call i32 @kova_str_eq") {
		t.Error("expected @kova_str_eq for a string literal nested in an Ok pattern")
	}
}
