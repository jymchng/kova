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

// An element read is a *copy*, not a fresh handle.
//
// `isFreshHandleRef` decides whether storing a handle-typed expression into a
// new owner must retain it: a fresh value (a call, a concatenation, a builtin
// that builds something) carries its own reference and is moved, a copy
// (variable read, field read, index read, and a container's element reader)
// names an object something else still owns and must be retained.
//
// The list of element readers was written with the *source* spellings
// (`get`, `last`, ...) while the HIR carries the normalized `BuiltinName`
// (`vec_get`, `vec_last`, ...), so it matched nothing and every element read
// stored into another container went in without a retain. Measured before the
// fix, copying a `Vec[String]` through `out.push(names.get(i))` printed
// `v2,v2` and `v3,v3,v3` instead of the copied prefixes: the source Vec's
// release freed each string the copy still named, and the next call reused the
// block. The two tables below are the guard: the readers must be classified as
// copies, and a builder must stay fresh so this fix cannot be "solved" by
// retaining everything.
func TestElementReadersAreCopiesNotFreshHandles(t *testing.T) {
	copies := []string{"vec_get", "vec_first", "vec_last", "hashmap_get"}
	for _, name := range copies {
		mc := &sema.MethodCallExpr{IsBuiltin: true, BuiltinName: name}
		if isFreshHandleRef(mc) {
			t.Errorf("isFreshHandleRef(%s) = true; an element read hands back a copy, so the store must retain it", name)
		}
	}
	builders := []string{"string_to_upper", "string_split", "vec_map", "to_string", "string_concat"}
	for _, name := range builders {
		mc := &sema.MethodCallExpr{IsBuiltin: true, BuiltinName: name}
		if !isFreshHandleRef(mc) {
			t.Errorf("isFreshHandleRef(%s) = false; a builtin that builds a value carries its own reference", name)
		}
	}
}

// TestElementReaderListMatchesTheEmitter is the rot guard for the list above.
//
// The classification is only correct while it names the labels the emitter
// actually dispatches on, so the test reads `emitter_calls.go` and fails when a
// case label that lowers to an element read (`call i8* @kova_vec_get`, ...) is
// missing from `isFreshHandleRef`. Reading the source is deliberate: the
// defect was a *spelling* mismatch between two files, and only a test that
// looks at both files can catch the next one.
func TestElementReaderListMatchesTheEmitter(t *testing.T) {
	src, err := os.ReadFile("emitter_calls.go")
	if err != nil {
		t.Fatalf("read emitter_calls.go: %v", err)
	}
	// A case label whose body calls one of the runtime's element readers.
	label := regexp.MustCompile(`case "([a-z_0-9]+)":`)
	reader := regexp.MustCompile(`@kova_(vec_get|vec_first|vec_last|hashmap_get)\(`)
	text := string(src)
	var reads []string
	locs := label.FindAllStringSubmatchIndex(text, -1)
	for i, m := range locs {
		end := len(text)
		if i+1 < len(locs) {
			end = locs[i+1][0]
		}
		if reader.MatchString(text[m[1]:end]) {
			reads = append(reads, text[m[2]:m[3]])
		}
	}
	if len(reads) == 0 {
		t.Fatal("found no element-read call sites in emitter_calls.go; the scan is not looking at the file it thinks it is")
	}
	for _, name := range reads {
		mc := &sema.MethodCallExpr{IsBuiltin: true, BuiltinName: name}
		if isFreshHandleRef(mc) {
			t.Errorf("emitter_calls.go lowers %q through a runtime element reader, but isFreshHandleRef treats it as a fresh handle and the stored copy is never retained", name)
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
	if !strings.Contains(mustReadFile(t, "emitter_rc.go"), `"vec_get"`) {
		t.Fatal(`emitter_rc.go no longer names "vec_get"; the element-read classification has moved or been dropped`)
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
