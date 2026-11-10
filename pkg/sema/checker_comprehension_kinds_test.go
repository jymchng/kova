package sema

import "testing"

// The four comprehension forms and the collection their bracket names.
//
// A comprehension used to be one thing: `[expr for x in xs]`, always a `Vec<T>`.
// The bracket now decides the collection, so `{expr for ..}` is a `Set<T>`,
// `{key: value for ..}` is a `HashMap<K, V>` and `(expr for ..)` is a
// fixed-length tuple. The decision is made once, in the parser, and carried on
// the node as its Kind; the checker switches on it here and nowhere else.
//
// These tests pin the type of each form, because a checker that still returned
// `makeVec` for every kind type-checked perfectly and then produced the wrong
// collection at run time - `{x % 2 for x in [1, 2, 3, 4]}` printed 4, a `Vec`,
// where a set has two elements. The executable half of each rule is
// tests/integration/test_comprehension_set.kova, _map.kova and _tuple.kova.

// TestComprehensionKindDecidesTheResultType is the direct regression: the same
// head expression through four brackets is four different types.
func TestComprehensionKindDecidesTheResultType(t *testing.T) {
	prog, bag := analyze(t, `fn main() {
    let xs = [1, 2, 3]
    let list = [x for x in xs]
    let set = {x for x in xs}
    let map = {x: x + 1 for x in xs}
    let tup = (x for x in xs)
    println(len(list))
    println(len(set))
    println(len(map))
    println(tup.0)
}
`)
	requireNoErrors(t, bag)
	cases := []struct {
		stmt int
		kind ComprehensionKind
		what string
	}{
		{1, CompList, "list"},
		{2, CompSet, "set"},
		{3, CompMap, "map"},
		{4, CompTuple, "tuple"},
	}
	for _, c := range cases {
		ce := comprehensionOf(t, prog, c.stmt)
		if ce.Kind != c.kind {
			t.Errorf("the %s form's Kind = %v, want %v", c.what, ce.Kind, c.kind)
		}
		if ce.Ty == nil {
			t.Fatalf("the %s form has no type", c.what)
		}
	}
	if ty := comprehensionOf(t, prog, 1).Ty; ty.Kind != TypeVec {
		t.Errorf("`[x for x in xs]` has type %s, want Vec<i32>", ty)
	}
	if ty := comprehensionOf(t, prog, 2).Ty; ty.Kind != TypeSet {
		t.Errorf("`{x for x in xs}` has type %s, want Set<i32> - a set is not a "+
			"vector with duplicates, it is the collection that has one slot per "+
			"distinct element", ty)
	}
	if ty := comprehensionOf(t, prog, 3).Ty; ty.Kind != TypeHashMap {
		t.Errorf("`{x: x + 1 for x in xs}` has type %s, want HashMap<i32, i32>", ty)
	}
	if ty := comprehensionOf(t, prog, 4).Ty; ty.Kind != TypeTuple {
		t.Errorf("`(x for x in xs)` has type %s, want a tuple", ty)
	}
}

// TestComprehensionMapCarriesBothExpressions pins the map form's node: the key is
// its own expression, in the clauses' scope like the value, and neither is
// reachable from the other kind.
func TestComprehensionMapCarriesBothExpressions(t *testing.T) {
	prog, bag := analyze(t, `fn main() {
    let xs = [1, 2, 3]
    let m = {x: x * 10 for x in xs}
    println(len(m))
}
`)
	requireNoErrors(t, bag)
	ce := comprehensionOf(t, prog, 1)
	if ce.Key == nil {
		t.Fatal("the map form has no key expression, so the emitted insert has " +
			"nothing to key on")
	}
	keyVar := ce.Clauses[0].Var
	kv, ok := ce.Key.(*VarExpr)
	if !ok {
		t.Fatalf("the key expression is %T, want *VarExpr", ce.Key)
	}
	if kv.Var != keyVar {
		t.Fatalf("the key resolves to %v, not the clause variable %v",
			kv.Var, keyVar)
	}
	// The list and set forms have no key at all; a nil there is what stops the
	// emitter from reading an insert's second operand out of nowhere.
	prog2, bag2 := analyze(t, `fn main() {
    let xs = [1, 2, 3]
    let l = [x for x in xs]
    let s = {x for x in xs}
    println(len(l))
    println(len(s))
}
`)
	requireNoErrors(t, bag2)
	for _, i := range []int{1, 2} {
		if c := comprehensionOf(t, prog2, i); c.Key != nil {
			t.Errorf("statement %d's %v comprehension has a key expression", i, c.Kind)
		}
	}
}

// TestTupleComprehensionArityComesFromItsSource pins that a tuple comprehension's
// arity is the source array's static length, not a run-time count: a tuple's
// arity is part of its type, so reading `.2` off a three-element source has to be
// a field of the tuple the checker built.
func TestTupleComprehensionArityComesFromItsSource(t *testing.T) {
	prog, bag := analyze(t, `fn main() {
    let t = (x * 2 for x in [1, 2, 3])
    println(t.2)
}
`)
	requireNoErrors(t, bag)
	ty := comprehensionOf(t, prog, 0).Ty
	if ty == nil || ty.Kind != TypeTuple {
		t.Fatalf("the tuple comprehension's type is %v, want a tuple", ty)
	}
	if len(ty.Fields) != 3 {
		t.Fatalf("the tuple has %d fields, want 3 (the source's static length)",
			len(ty.Fields))
	}
	for i, f := range ty.Fields {
		if f.Type == nil || f.Type.Kind != TypeI32 {
			t.Errorf("field %d has type %v, want i32", i, f.Type)
		}
	}
}

// TestComprehensionRejections pins the four diagnostics the new forms add, so a
// form that cannot be built is refused where it is written rather than lowered as
// an empty aggregate.
func TestComprehensionRejections(t *testing.T) {
	cases := []struct {
		name string
		src  string
		want string
	}{
		{
			name: "a set is not assignable to a Vec",
			src: `fn main() {
    let xs = [1, 2, 3]
    let v: Vec[i32] = {x for x in xs}
    println(len(v))
}
`,
			want: "cannot assign",
		},
		{
			name: "a map is not assignable to a Vec",
			src: `fn main() {
    let xs = [1, 2, 3]
    let v: Vec[i32] = {x: x for x in xs}
    println(len(v))
}
`,
			want: "cannot assign",
		},
		{
			name: "a tuple comprehension needs a fixed-length source",
			src: `fn main() {
    let mut v = Vec::<i32>::new()
    v.push(1)
    let t = (x for x in v)
    println(t.0)
}
`,
			want: "fixed-length source",
		},
		// The other two length-at-run-time sources name themselves in the same
		// message: a slice is a view whose length lives in its descriptor, and a
		// string's length is a byte count only the value knows. Both are
		// iterable, so only the fixed-length rule refuses them - which is what
		// these two cases pin, since the message promises exactly that.
		{
			name: "a slice is not a fixed-length source either",
			src: `fn main() {
    let xs = [1, 2, 3, 4]
    let s = xs[0..2]
    let t = (x for x in s)
    println(t.0)
}
`,
			want: "fixed-length source",
		},
		{
			name: "a string is not a fixed-length source either",
			src: `fn main() {
    let t = (c for c in "ab")
    println(t.0)
}
`,
			want: "fixed-length source",
		},
		{
			name: "a tuple comprehension takes one clause",
			src: `fn main() {
    let xs = [1, 2, 3]
    let t = (x for x in xs for y in xs)
    println(t.0)
}
`,
			want: "one `for` clause",
		},
		{
			name: "a tuple comprehension cannot filter",
			src: `fn main() {
    let xs = [1, 2, 3]
    let t = (x * 2 for x in xs if x > 1)
    println(t.0)
}
`,
			want: "cannot filter",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, bag := analyze(t, c.src)
			if !bag.HasErrors() {
				t.Fatalf("the program was accepted; want an error containing %q", c.want)
			}
			requireErrorContaining(t, bag, c.want)
		})
	}
}
