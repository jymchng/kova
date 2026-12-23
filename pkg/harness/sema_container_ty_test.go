// A container type carries its element types, so the rules that need them can
// answer instead of refusing.
//
// The claim under test: `Ty` used to be a name and a class, so `Vec[i32]` was
// only the string "Vec<i32>" and every rule that needed the element type - a
// method like `Vec::get`, an index into an array - had to give up. `Ty` now
// carries its rendered type arguments (and their classes), bindings keep them,
// and the array/slice index rule and the simple Vec/Option/HashMap/Set method
// results read them.
//
// Each program below is compared byte for byte against stage-0 by
// runSemaUseTreeFixture: the point is that both sides now agree on an empty
// body, where the analyzer used to refuse at the method call or the index.
package harness

import "testing"

// TestSemaContainerTypeArgumentsAgree pins the three shapes the arguments
// unlock: a Vec method result, an array index result and a HashMap method.
func TestSemaContainerTypeArgumentsAgree(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	cases := []struct {
		name string
		src  string
	}{
		{
			name: "vec_get_returns_the_element",
			src: `fn first_of(v: Vec[i32]) -> i32 {
    return v.get(0)
}

fn main() {
    println(0)
}
`,
		},
		{
			name: "array_index_returns_the_element",
			src: `fn second(a: [i32; 3]) -> i32 {
    return a[1]
}

fn main() {
    println(0)
}
`,
		},
		{
			name: "hashmap_len",
			src: `fn size(m: HashMap[String, i32]) -> usize {
    return m.len()
}

fn main() {
    println(0)
}
`,
		},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			runSemaUseTreeFixture(t, root, driver, tc.name, tc.src)
		})
	}
}
