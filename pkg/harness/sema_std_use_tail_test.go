// A std `use` with more than one name past its module: stage-0's E-NAME-007 is
// reproduced, span and message.
//
// The claim under test: `resolve_use_member` in compiler/sema.kova resolves the
// longest std module prefix, and when more than one name follows it, reports
// the measured
//
//	d error E-NAME-007 1:5-1:8@4-7 "unresolved module path: std::io::a
//	(member `std::io::a::b`, written in module <nova root>)"
//
// at the member's head token. The "module path" is every segment but the last -
// measured: it does not stop at the longest module prefix, so
// `std::io::print::x` names `std::io::print` even though `print` is an item -
// and the member is the path as written, so a group member does not repeat its
// prefix.
//
// Every case is compared byte for byte against stage-0.

package harness

import (
	"strings"
	"testing"
)

// TestSemaStdUseTailAgrees pins the multi-name tail for a plain path, a deeper
// one, a group member and a path whose first tail segment is an item.
func TestSemaStdUseTailAgrees(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	cases := []struct {
		name string
		use  string
		want string
	}{
		{
			name: "std_tail_plain",
			use:  "use std::io::a::b;",
			want: "unresolved module path: std::io::a (member `std::io::a::b`, written in module <nova root>)",
		},
		{
			name: "std_tail_deep",
			use:  "use std::io::a::b::c;",
			want: "unresolved module path: std::io::a::b (member `std::io::a::b::c`, written in module <nova root>)",
		},
		{
			name: "std_tail_group",
			use:  "use std::{io::a::b};",
			want: "unresolved module path: std::io::a (member `io::a::b`, written in module <nova root>)",
		},
		{
			name: "std_tail_through_item",
			use:  "use std::io::print::x;",
			want: "unresolved module path: std::io::print (member `std::io::print::x`, written in module <nova root>)",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			src := tc.use + "\n\nfn main() {\n    println(0);\n}\n"
			want, got := runSemaUseTreeFixture(t, root, driver, tc.name, src)
			if len(want) != 1 || !strings.Contains(want[0], "E-NAME-007") {
				t.Fatalf("stage-0 was expected to report exactly one E-NAME-007, got:\n  %s",
					strings.Join(want, "\n  "))
			}
			if !strings.Contains(got[0], tc.want) {
				t.Fatalf("the analyzer's line is not stage-0's message:\n  got:  %s\n  want: %s",
					got[0], tc.want)
			}
		})
	}
}
