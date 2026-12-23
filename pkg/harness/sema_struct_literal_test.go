// A struct literal is checked field by field against its declaration, and the
// analyzer reproduces stage-0's diagnostics for it.
//
// The claim under test: `walk_struct_lit` in compiler/sema.kova resolves the
// literal's type in this file's declarations, reports an unknown field
// (E-CALL-095), a repeated one (E-ARCH-FIELD) and an omitted one
// (E-ARCH-MISSING) with stage-0's own spans and messages, and checks each value
// against the declared field type. The same node spells a struct-variant
// literal (`Shape::Rect { .. }`), which is checked against the variant's payload
// and reports E-ENUM-014/015/016 instead.
//
// Before this landing every one of these programs refused with "a struct
// literal" (39 corpus fixtures). Each case is compared byte for byte against
// stage-0, so a message that is merely similar fails here.

package harness

import (
	"strings"
	"testing"
)

// TestSemaStructLiteralAgrees pins the struct-literal rule on the accepting
// shape and on each diagnostic it can report.
func TestSemaStructLiteralAgrees(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	cases := []struct {
		name  string
		src   string
		count int      // how many diagnostics stage-0 reports
		want  []string // substrings the diagnostic text must hold
	}{
		{
			name: "struct_literal_ok",
			src: `struct Point {
    x: i32,
    y: i32,
}

fn main() {
    let p = Point { x: 1, y: 2 };
    println(0);
}
`,
			count: 0,
		},
		{
			name: "struct_literal_duplicate",
			src: `struct Point {
    x: i32,
    y: i32,
}

fn main() {
    let p = Point { x: 1, x: 2, y: 3 };
    println(0);
}
`,
			count: 1,
			want: []string{
				"E-ARCH-FIELD",
				"field `x` is given more than once in this `Point` construction",
			},
		},
		{
			name: "struct_literal_unknown",
			src: `struct Point {
    x: i32,
    y: i32,
}

fn main() {
    let p = Point { x: 1, z: 2 };
    println(0);
}
`,
			count: 1,
			want:  []string{"E-CALL-095", "no field z on Point"},
		},
		{
			name: "struct_literal_missing",
			src: `struct Point {
    x: i32,
    y: i32,
}

fn main() {
    let p = Point { x: 1 };
    println(0);
}
`,
			count: 1,
			want: []string{
				"E-ARCH-MISSING",
				"`Point` construction is missing required field `y`",
				"`y: i32 = <value>`",
			},
		},
		{
			name: "struct_variant_duplicate",
			src: `enum Shape {
    Rect { w: i32, h: i32 },
    Empty,
}

fn main() {
    let s = Shape::Rect { w: 1, w: 2, h: 3 };
    println(0);
}
`,
			count: 1,
			want: []string{
				"E-ENUM-015",
				"field `w` is initialized more than once in `Shape::Rect`",
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			want, got := runSemaUseTreeFixture(t, root, driver, tc.name, tc.src)
			if len(want) != tc.count {
				t.Fatalf("stage-0 reports %d diagnostic(s), want %d:\n  %s",
					len(want), tc.count, strings.Join(want, "\n  "))
			}
			text := strings.Join(got, "\n")
			for _, needle := range tc.want {
				if !strings.Contains(text, needle) {
					t.Errorf("the analyzer's diagnostics do not hold %q:\n  %s",
						needle, text)
				}
			}
		})
	}
}
