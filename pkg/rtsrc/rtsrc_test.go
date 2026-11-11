package rtsrc

// These tests pin the invariant the runtime port lives or dies by: a runtime
// symbol is defined in exactly one place. A `kova_*` function that still has a
// C body in runtime/kova.c must not also have an `extern "C" fn` in
// std/runtime/*.kova, because both definitions end up in the same linked
// binary - and llc rejects the module outright if the *same* compilation both
// declares and defines it. Half-porting a function therefore fails here, in a
// unit test, instead of at link time in a user's build.

import (
	"os"
	"path/filepath"

	"github.com/kova/kova-compiler/pkg/modloader"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"testing"
)

// repoRoot walks up from this test file to the module root (the directory that
// holds go.mod), so the test works whatever the package's working directory is.
func repoRoot(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	dir := filepath.Dir(file)
	for i := 0; i < 10; i++ {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		dir = filepath.Dir(dir)
	}
	t.Fatal("no go.mod found above pkg/rtsrc")
	return ""
}

// kovaRuntimeSymbols returns the `kova_*` symbols defined by
// std/runtime/*.kova, i.e. every `extern "C" fn kova_x(...)` with a body. The
// `;` form is a declaration with no body (the libc externs the runtime itself
// calls), which defines nothing.
func kovaRuntimeSymbols(t *testing.T) []string {
	t.Helper()
	re := regexp.MustCompile(`(?m)^(?:pub\s+)?extern\s+"?C"?\s+fn\s+(kova_[A-Za-z0-9_]*)\s*\([^;\n]*\)\s*(->\s*[^{;\n]+)?\{`)
	files, err := modloader.RuntimeSources()
	if err != nil {
		t.Fatalf("RuntimeSources: %v", err)
	}
	seen := map[string]string{}
	for _, f := range files {
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatalf("read %s: %v", f, err)
		}
		for _, m := range re.FindAllStringSubmatch(string(src), -1) {
			if prev, ok := seen[m[1]]; ok {
				t.Errorf("%s is defined in both %s and %s", m[1], filepath.Base(prev), filepath.Base(f))
			}
			seen[m[1]] = f
		}
	}
	out := make([]string, 0, len(seen))
	for s := range seen {
		out = append(out, s)
	}
	sort.Strings(out)
	return out
}

// cRuntimeSymbols returns the `kova_*` functions still defined in
// runtime/kova.c. The file is removed when the port is complete; until then its
// remaining symbols are the port's to-do list, and the test still has to be
// able to run before the directory exists.
func cRuntimeSymbols(t *testing.T) map[string]bool {
	t.Helper()
	path := filepath.Join(repoRoot(t), "runtime", "kova.c")
	src, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		t.Fatalf("read %s: %v", path, err)
	}
	// A definition, not a call or a prototype: the line starts with a return
	// type at column 0 and the name is followed by `(` and ends with `{` on the
	// same line.
	re := regexp.MustCompile(`(?m)^[A-Za-z_][A-Za-z0-9_ \t\*]*\b(kova_[A-Za-z0-9_]*)\s*\([^;\n]*\)\s*\{`)
	defined := map[string]bool{}
	for _, m := range re.FindAllStringSubmatch(string(src), -1) {
		defined[m[1]] = true
	}
	return defined
}

// TestRuntimeHasKovaSources is the "the runtime really is Kova now" check: at
// least one source file is found, and it is found through the same search the
// compiler uses.
func TestRuntimeHasKovaSources(t *testing.T) {
	files, err := modloader.RuntimeSources()
	if err != nil {
		t.Fatalf("RuntimeSources: %v", err)
	}
	if len(files) == 0 {
		t.Fatal("RuntimeSources returned no files")
	}
	for _, f := range files {
		if !strings.HasSuffix(f, ".kova") {
			t.Errorf("runtime source %q is not a .kova file", f)
		}
		if _, err := os.Stat(f); err != nil {
			t.Errorf("runtime source %q does not exist: %v", f, err)
		}
	}
}

// TestPortedSymbolsAreKova is the concrete instance of the invariant: the four
// tranches that have moved (byte-level, UTF-8, the string predicates and trim
// offsets, and the managed heap) must be Kova and must be gone from the C file.
func TestPortedSymbolsAreKova(t *testing.T) {
	ported := map[string]bool{}
	for _, s := range kovaRuntimeSymbols(t) {
		ported[s] = true
	}
	c := cRuntimeSymbols(t)
	for _, s := range []string{
		"kova_bytes_cmp", "kova_bytes_eq", "kova_bytes_copy",
		"kova_bytes_fill", "kova_bytes_find_byte", "kova_bytes_count_byte",
		"kova_char_to_utf8", "kova_str_is_ascii", "kova_is_valid_utf8",
		"kova_utf8_decode_at", "kova_utf8_char_count",
		"kova_str_len", "kova_str_cmp", "kova_str_trim_start", "kova_str_trim_end",
		"kova_gc_alloc", "kova_gc_alloc_owned", "kova_gc_alloc_strided",
		"kova_gc_alloc_owned_strided", "kova_gc_set_children",
		"kova_gc_set_children_at", "kova_gc_stride_of", "kova_retain",
		"kova_release", "kova_gc_rc", "kova_gc_collect",
		"kova_gc_live_bytes", "kova_gc_freed_bytes", "kova_gc_alloc_count",
		"kova_gc_free_count", "kova_gc_collect_count",
		// Fifth tranche: the string builders and the conversions that used to
		// be C (concat, ordering predicates, case folding, repeat, replace,
		// split, from_utf8, the integer parsers and formatters).
		"kova_str_concat", "kova_str_eq", "kova_str_contains", "kova_str_find",
		"kova_str_starts_with", "kova_str_ends_with", "kova_str_to_lower",
		"kova_str_to_upper", "kova_str_repeat", "kova_str_replace",
		"kova_str_split", "kova_string_from_utf8", "kova_int_to_str",
		"kova_u64_to_str", "kova_str_to_int",
		// Sixth tranche: the containers. Vec, HashMap and Set are Kova in
		// std/runtime/collections.kova, including kova_hash, which used to be a
		// `static` helper inside the C file.
		"kova_vec_new", "kova_vec_push", "kova_vec_get", "kova_vec_pop",
		"kova_vec_len", "kova_vec_is_empty",
		"kova_hashmap_new", "kova_hashmap_insert", "kova_hashmap_get",
		"kova_hashmap_contains", "kova_hashmap_remove", "kova_hashmap_len",
		"kova_hashmap_is_empty",
		"kova_set_new", "kova_set_insert", "kova_set_contains", "kova_set_remove",
		"kova_hash",
		// Seventh tranche: formatting, printing and the panic path, plus the
		// Vec search helpers and std.io's raw stdout write. The print surface
		// writes fd 1 and fd 2 directly, so the emitter's `println` newline and
		// its `eprint` of a string now route through it too.
		"kova_fmt_pad", "kova_fmt_magnitude", "kova_fmt_int", "kova_fmt_uint",
		"kova_fmt_f64", "kova_fmt_str",
		"kova_print_str", "kova_println_str", "kova_print_int", "kova_print_u64",
		"kova_print_float", "kova_print_bool", "kova_print_bool_int",
		"kova_print_char", "kova_eprint_str", "kova_eprintln_str",
		// The stderr half of the print surface. `eprint` honours its stream for
		// text only if no other type has a stderr binding, so every printable
		// type gets one, and the emitter picks the family from the builtin.
		"kova_eprint_int", "kova_eprint_u64", "kova_eprint_float",
		"kova_eprint_bool", "kova_eprint_char",
		"kova_panic", "kova_abort_with_msg",
		"kova_vec_contains", "kova_vec_index_of", "kova_io_write_bytes",
		// Eighth tranche: std.fs and the stdin half of std.io. The C versions
		// went through stdio; these open descriptors and use read(2)/write(2),
		// so what was a FILE* error flag is now an errno the module maps.
		"kova_fs_read_file", "kova_fs_write_file", "kova_fs_append_file",
		"kova_fs_exists", "kova_fs_mkdir", "kova_fs_remove", "kova_fs_rename",
		"kova_fs_file_size",
		"kova_fs_read_to_string", "kova_fs_write_string", "kova_fs_append_string",
		"kova_io_read_line", "kova_io_read_line_result",
		"kova_io_read_all", "kova_io_eof",
	} {
		if !ported[s] {
			t.Errorf("%s is not defined in std/runtime/*.kova", s)
		}
		if c[s] {
			t.Errorf("%s is still defined in runtime/kova.c; porting a symbol means deleting the C body in the same change", s)
		}
	}
}

// TestNoRuntimeSymbolIsDefinedTwice states the invariant for every symbol, not
// just the ones ported so far: the intersection of the two implementations must
// stay empty as the port proceeds.
func TestNoRuntimeSymbolIsDefinedTwice(t *testing.T) {
	c := cRuntimeSymbols(t)
	for _, s := range kovaRuntimeSymbols(t) {
		if c[s] {
			t.Errorf("%s is defined in both std/runtime/*.kova and runtime/kova.c", s)
		}
	}
}
