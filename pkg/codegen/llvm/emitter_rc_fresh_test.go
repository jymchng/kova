package llvm

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/kova/kova-compiler/pkg/sema"
)

// An element read is a *copy* -- unless it removes the element.
//
// `isFreshHandleRef` decides whether storing a handle-typed expression into a
// new owner must retain it: a fresh value (a call, a concatenation, a builtin
// that builds something) carries its own reference and is moved, a copy
// (variable read, field read, index read, and most of a container's element
// readers) names an object something else still owns and must be retained.
//
// The list of element readers was written with the *source* spellings
// (`get`, `last`, ...) while the HIR carries the normalized `BuiltinName`
// (`vec_get`, `vec_last`, ...), so it matched nothing and every element read
// stored into another container went in without a retain. Measured before the
// fix, copying a `Vec[String]` through `out.push(names.get(i))` printed
// `v2,v2` and `v3,v3,v3` instead of the copied prefixes: the source Vec's
// release freed each string the copy still named, and the next call reused the
// block.
//
// The last two readers, `option_unwrap` and `result_unwrap`, were left out of
// the fix when it landed (`97285a3`) because they do not go through a runtime
// function at all: their lowering extracts the payload word out of the
// option's own `{ tag, payload }` aggregate. That makes them copies for the
// same reason `vec_get` is one, and the measurement agrees. One program, one
// compiler, a one-line edit to the list per row: push `o.unwrap()` into a Vec,
// let the Option and the local that fed it die inside a block, allocate 50
// same-size strings, then read the Vec. Classified fresh it prints
// `ZZZZ-ZZZZ-ZZZZ` / `false`; classified as a copy, `oooo-oooo-oooo` / `true`.
// The Option has to be built inline from a live local for the comparison to be
// about this row: an Option *returned* from a function currently hands back a
// payload the callee already released, so a program written that way prints
// `ZZZZ` under either classification and measures that other defect instead.
//
// `vec_pop` is the one element reader that is *not* a copy. `kova_vec_pop`
// removes the element and clears the vacated slot, so the caller receives the
// reference the buffer used to hold: it is a transfer, and retaining it again
// leaks. Both classifications print every value correctly, so this row is
// pinned by a byte count rather than by output -- and the count only moves once
// the buffers are gone: 100 push-then-pop iterations inside one function,
// `gc_live_bytes()` sampled before and after the call, leaves 0 bytes
// classified fresh and 1500 classified as a copy (15 per iteration, one
// payload block each). Sampling inside the loop instead reads 0 for both
// builds, because the destination Vec still owns every element at that point.
//
// The table below is that classification, and the two tests that follow are
// its guard: one drives `isFreshHandleRef` directly, the other reads
// `emitter_calls.go` and fails when a label that lowers to an element read is
// missing from the table.
var elementReadClassification = map[string]struct {
	fresh  bool
	reason string
}{
	"vec_get":       {false, "an index read hands back a copy of the element the buffer owns"},
	"vec_first":     {false, "an index read hands back a copy of the element the buffer owns"},
	"vec_last":      {false, "an index read hands back a copy of the element the buffer owns"},
	"hashmap_get":   {false, "a key read hands back a copy of the value the map owns"},
	"option_unwrap": {false, "extractvalue aliases the payload the option still owns (measured: fresh prints a freed string)"},
	"result_unwrap": {false, "extractvalue aliases the payload the result still owns (measured: fresh prints a freed string)"},
	"vec_pop":       {true, "kova_vec_pop clears the vacated slot, so the popped element is a transfer (measured: copied, 1500 bytes left after 100 iterations)"},
}

// TestElementReadClassification checks the table above against the function it
// describes.
func TestElementReadClassification(t *testing.T) {
	for name, want := range elementReadClassification {
		mc := &sema.MethodCallExpr{IsBuiltin: true, BuiltinName: name}
		if got := isFreshHandleRef(mc); got != want.fresh {
			if want.fresh {
				t.Errorf("isFreshHandleRef(%s) = false; this read is a transfer (%s), so the store must not retain it",
					name, want.reason)
			} else {
				t.Errorf("isFreshHandleRef(%s) = true; this read is a copy (%s), so the store must retain it",
					name, want.reason)
			}
		}
	}
	// A builder must stay fresh, so this fix cannot be "solved" by retaining
	// everything.
	builders := []string{"string_to_upper", "string_split", "vec_map", "to_string", "string_concat"}
	for _, name := range builders {
		mc := &sema.MethodCallExpr{IsBuiltin: true, BuiltinName: name}
		if !isFreshHandleRef(mc) {
			t.Errorf("isFreshHandleRef(%s) = false; a builtin that builds a value carries its own reference", name)
		}
	}
}

// TestElementReadClassificationMatchesTheEmitter is the rot guard for the
// table above.
//
// The classification is only correct while it names the labels the emitter
// actually dispatches on, so the test reads `emitter_calls.go` and looks for
// two shapes of element read:
//
//	a case label whose body calls a runtime reader  (`@kova_vec_get(`, ...)
//	a case label whose body extracts a payload word (`extractvalue { i8, ...,
//	                                                  1`, the option/result
//	                                                  unwraps)
//
// and fails when one of them is missing from the table or classified
// differently there. Reading the source is deliberate: the original defect was
// a *spelling* mismatch between two files, and only a test that looks at both
// files can catch the next one.
func TestElementReadClassificationMatchesTheEmitter(t *testing.T) {
	src, err := os.ReadFile("emitter_calls.go")
	if err != nil {
		t.Fatalf("read emitter_calls.go: %v", err)
	}
	label := regexp.MustCompile(`case "([a-z_0-9]+)":`)
	// A label is an element read when its body names the runtime entry point
	// that copies an element out of a container, or when it extracts the
	// payload word of a `{ tag, payload }` aggregate itself (`option_unwrap` /
	// `result_unwrap` do not call into the runtime at all). The symbol
	// spellings have to cover the keyed ones too - `hashmap_get` picks
	// `kova_hashmap_get` or `kova_hashmap_get_str` through keyedSymbol, so it
	// appears as a quoted prefix rather than as a literal call.
	reader := regexp.MustCompile(`@kova_vec_get\(|@kova_vec_pop\(|"kova_hashmap_get"`)
	// The payload index stays inside the format string literal (`[^"]*`) so a
	// `, 1` from another statement on the same line cannot be mistaken for it,
	// and the tag index (`, 0`, the is_some/is_ok tests) is deliberately not a
	// read.
	payload := regexp.MustCompile(`extractvalue \{ i8,[^"]*, 1`)
	text := string(src)
	kinds := map[string]string{}
	locs := label.FindAllStringSubmatchIndex(text, -1)
	for i, m := range locs {
		end := len(text)
		if i+1 < len(locs) {
			end = locs[i+1][0]
		}
		body := text[m[1]:end]
		name := text[m[2]:m[3]]
		switch {
		case reader.MatchString(body):
			kinds[name] = "runtime reader"
		case payload.MatchString(body):
			kinds[name] = "payload extractvalue"
		}
	}
	if len(kinds) == 0 {
		t.Fatal("found no element-read call sites in emitter_calls.go; the scan is not looking at the file it thinks it is")
	}
	for name, kind := range kinds {
		want, ok := elementReadClassification[name]
		if !ok {
			t.Errorf("emitter_calls.go lowers %q through a %s, but elementReadClassification does not classify it: decide by measurement whether the store must retain it and add it to the table", name, kind)
			continue
		}
		mc := &sema.MethodCallExpr{IsBuiltin: true, BuiltinName: name}
		if got := isFreshHandleRef(mc); got != want.fresh {
			t.Errorf("emitter_calls.go lowers %q through a %s, but isFreshHandleRef disagrees with the table: %s", name, kind, want.reason)
		}
	}
	// Non-vacuity for the three reads this change is about: if one of them is
	// renamed, or its body stops looking like a read, the scan above would go
	// quiet about it rather than fail.
	for _, name := range []string{"vec_pop", "option_unwrap", "result_unwrap"} {
		if _, ok := kinds[name]; !ok {
			t.Errorf("the scan did not find a case label %q in emitter_calls.go; the label this classification was measured on has moved or changed shape", name)
		}
	}
	// The rest of the table (`vec_first`, `vec_last`, `hashmap_get`) is lowered
	// without a runtime call this scan can recognise, so its rot guard is the
	// other end of the pipe: every name in the table has to be a name sema
	// actually produces, or the classification is describing a BuiltinName
	// nothing emits.
	semaSrc, err := os.ReadFile("../../sema/checker_calls.go")
	if err != nil {
		t.Fatalf("read ../../sema/checker_calls.go: %v", err)
	}
	for name := range elementReadClassification {
		if !strings.Contains(string(semaSrc), "BuiltinName: \""+name+"\"") {
			t.Errorf("elementReadClassification classifies %q, but pkg/sema never builds a call with that BuiltinName", name)
		}
	}
}

// TestFreshHandleListIsStillFindable keeps the source-scan test honest: if the
// classification function ever moves, the scan above would silently keep
// passing against a table nothing reads.
func TestFreshHandleListIsStillFindable(t *testing.T) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "emitter_rc.go", nil, 0)
	if err != nil {
		t.Fatalf("parse emitter_rc.go: %v", err)
	}
	found := false
	ast.Inspect(f, func(n ast.Node) bool {
		fn, ok := n.(*ast.FuncDecl)
		if ok && fn.Name != nil && fn.Name.Name == "isFreshHandleRef" {
			found = true
		}
		return true
	})
	if !found {
		t.Fatal("isFreshHandleRef is no longer declared in emitter_rc.go; move the guards in this file with it")
	}
	source := mustReadFile(t, "emitter_rc.go")
	for _, name := range []string{`"vec_get"`, `"option_unwrap"`, `"result_unwrap"`} {
		if !strings.Contains(source, name) {
			t.Fatalf("emitter_rc.go no longer names %s; the element-read classification has moved or been dropped", name)
		}
	}
	// `vec_pop` must not appear in the copy list: it is the transfer. Checked
	// against the table's own expectation rather than against the file text, so
	// a future reader cannot "fix" the pop by adding it there and be told the
	// file is fine.
	if elementReadClassification["vec_pop"].fresh {
		if strings.Contains(source, `"vec_pop",`) {
			t.Fatal(`emitter_rc.go lists "vec_pop" among the copies, but the measurement says kova_vec_pop transfers: the element is cleared from the slot and the caller owns it`)
		}
	}
}

func mustReadFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(b)
}
