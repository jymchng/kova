package sema

import (
	"strings"
	"testing"
)

// TestReturnIntegerWidthCoercion pins the rule that a `return` expression
// whose type is an integer of a different width/signedness than the declared
// return type is accepted: the LLVM backend truncates or extends the value.
//
// This is a regression guard for `return len(s)` inside a function declared
// `-> i32` (len is usize), which used to be rejected with
// "cannot return usize from a function declared to return i32".
func TestReturnIntegerWidthCoercion(t *testing.T) {
	cases := []struct {
		name string
		src  string
	}{
		{
			"usize -> i32",
			"fn size(s: String) -> i32 { return len(s) }\nfn main() { let n = size(\"hi\"); }",
		},
		{
			"usize -> i64",
			"fn wide(s: String) -> i64 { return len(s) }\nfn main() { let n = wide(\"hi\"); }",
		},
		{
			"i32 literal -> i64",
			"fn wide() -> i64 { return 1 }\nfn main() { let n = wide(); }",
		},
		{
			"i32 -> usize (narrow signed -> wide unsigned)",
			"fn f(n: i32) -> usize { return n }\nfn main() { let x = f(3); }",
		},
		{
			"u64 -> u8 (narrowing)",
			"fn f(n: u64) -> u8 { return n }\nfn main() { let x = f(3); }",
		},
		{
			"integer arithmetic result -> i32",
			"fn f(s: String) -> i32 { return len(s) + 1 }\nfn main() { let x = f(\"hi\"); }",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			bag := checkCtorSrc(t, c.src)
			if bag.HasErrors() {
				t.Fatalf("expected no errors, got: %v", bag.Errors())
			}
		})
	}
}

// TestReturnTypeMismatchStillRejected makes sure relaxing integer width
// mismatches did not disable the return-type check altogether: values whose
// types are structurally incompatible with the declared return type must
// still be reported.
func TestReturnTypeMismatchStillRejected(t *testing.T) {
	cases := []struct {
		name string
		src  string
		want string
	}{
		{
			"&str returned as i32",
			"fn f() -> i32 { return \"hi\" }\nfn main() { let x = f(); }",
			"cannot return",
		},
		{
			"bool returned as i32",
			"fn f() -> i32 { return true }\nfn main() { let x = f(); }",
			"cannot return",
		},
		{
			"structurally different Result returned",
			"fn f() -> Result<String, String> { return Ok(42); }\nfn main() { let x = f(); }",
			"cannot return",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			bag := checkCtorSrc(t, c.src)
			if !bag.HasErrors() {
				t.Fatalf("expected an error containing %q, got none", c.want)
			}
			var found bool
			for _, d := range bag.Errors() {
				if strings.Contains(d.Message, c.want) {
					found = true
					break
				}
			}
			if !found {
				t.Fatalf("expected an error containing %q, got: %v", c.want, bag.Errors())
			}
		})
	}
}
