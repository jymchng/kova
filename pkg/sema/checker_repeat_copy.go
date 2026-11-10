package sema

// This file decides the rule for the *repeat* form of an array literal when the
// element owns heap storage.
//
// `[value; count]` fills `count` slots from one lowered `value`. For a Copy
// element (a primitive, a reference, or a composite of those) that is exactly
// right: copying the representation copies the value. For an *owning* element
// it is not. The lowering evaluates the element **once** and stores that one
// representation into every slot, so
//
//	let a: [String; 3] = ["hi"; 3]
//
// used to make all three slots share a single heap buffer (the emitted IR shows
// one `@kova_str_concat` result stored into the array `count` times), which is
// the aliasing Rust rejects with its `Copy` bound for `[expr; n]`. Kova has no
// move tracking - `let t = s` leaves `s` usable, and memory is reclaimed at run
// time - so nothing else in the language rules the sharing out. The form is
// rejected here on the array's own terms: `[expr; n]` promises `n` elements that
// can be written independently, and one buffer behind all of them cannot keep
// that promise. A Copy element has no buffer to share, so it stays accepted.
//
// The decision taken here is to *reject* the repeat of an owning element when
// the count is greater than one, with a source-spanned diagnostic that names
// the element type, and to keep the form for every Copy element:
//
//   - count 0 and count 1 stay accepted for *every* type, because they never
//     duplicate ownership (`[s; 1]` and `[s; 0]` are meaningful);
//   - a scalars-only struct, an `&str`, an array of those, and a nested repeat
//     (`[[1; 3]; 2]`) all stay accepted, so the existing behaviour of
//     `tests/integration/test_array_repeat.kova` is preserved;
//   - `String`, `Vec`, `HashMap`, `Set`, and any struct/enum/tuple/Option/Result
//     that *contains* one, are rejected, naming the type in the message.
//
// The alternative - generating `count` genuinely independent copies - was
// rejected: the language has no destructor and never frees an owned value
// (`grep` finds no `free` call in pkg/codegen/llvm), so a per-slot deep copy
// would allocate `count` buffers that nothing ever releases, and the copies
// could not even be observed apart, because Kova strings are immutable and
// there is no pointer-identity operation on them. Rejecting the duplication is
// the honest description of what the form can mean today.

// repeatElementOwnsHeap reports whether values of type t own heap storage that
// the repeat form `[value; count]` would share between its slots.
//
// The walk mirrors the type's value layout: it follows value fields
// (struct/enum/tuple elements, array/slice elements, the payload of
// Option/Result) and stops at references and pointers, because copying a
// reference does not copy what it points at. A cycle cannot occur through value
// fields - an infinitely-sized type is rejected earlier by
// pkg/sema/checker_rectypes.go - but the `seen` set makes the walk safe
// regardless, and shared interned nodes are visited once.
func repeatElementOwnsHeap(t *Type) bool {
	return repeatElementOwnsHeapIn(t, make(map[*Type]bool))
}

func repeatElementOwnsHeapIn(t *Type, seen map[*Type]bool) bool {
	if t == nil || seen[t] {
		return false
	}
	seen[t] = true
	switch t.Kind {
	case TypeString, TypeVec, TypeHashMap, TypeSet:
		// The value owns a heap buffer. Copying the representation would make
		// every slot alias that one buffer.
		return true
	case TypeArray, TypeSlice:
		return repeatElementOwnsHeapIn(t.Elem, seen)
	case TypeTuple, TypeStruct:
		for _, f := range t.Fields {
			if repeatElementOwnsHeapIn(f.Type, seen) {
				return true
			}
		}
	case TypeEnum:
		for _, v := range t.Variants {
			for _, f := range v.Fields {
				if repeatElementOwnsHeapIn(f.Type, seen) {
					return true
				}
			}
		}
	case TypeOption:
		return repeatElementOwnsHeapIn(t.Elem, seen)
	case TypeResult:
		if repeatElementOwnsHeapIn(t.Elem, seen) {
			return true
		}
		return repeatElementOwnsHeapIn(t.Output, seen)
	}
	// Primitives, references, pointers, `&str`, function pointers, the never
	// type and anything else this walk does not model do not own heap storage
	// of their own, so they keep the repeat form.
	return false
}
