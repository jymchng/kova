package harness

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The memory runtime, by source inspection.
//
// The pivot replaced a tracing collector with reference counting plus a cycle
// collector. Two things about that are only visible in the runtime *source*, so
// they are asserted here rather than through a program:
//
//   - the conservative root scan is gone. A program cannot observe whether the
//     collector scans the stack, so no fixture can fail if it comes back; a
//     grep can.
//   - the count operations and the owned allocator exist. `kova_gc_alloc_owned`
//     is what makes a boxing coercion reclaimable at all -- a box allocated
//     with count 0 is never freed by design -- and the emitted IR calls it
//     (pkg/e2e/e2e_rc_test.go), so a rename or a deletion has to fail here
//     rather than only at link time.
//
// The source it reads is `std/runtime/*.kova`: the managed heap moved out of
// `runtime/kova.c` into `std/runtime/gc.kova`, but the properties did not move
// with it, so the assertions do not either. When `runtime/` is gone this test
// keeps working unchanged, which is the point of reading the Kova side.

func readRuntimeSource(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(repoRoot(t), "std", "runtime")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read %s: %v", dir, err)
	}
	var b strings.Builder
	var found int
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".kova") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			t.Fatalf("read %s: %v", e.Name(), err)
		}
		b.Write(data)
		b.WriteString("\n")
		found++
	}
	if found == 0 {
		t.Fatalf("no .kova sources under %s", dir)
	}
	return b.String()
}

// TestRuntimeHasNoTracingOrStackScanningCollector pins the removal. Each name
// here belonged to the mark-and-sweep collector: `gc_mark_slot` marked from a
// scanned word, and a scanned root set is what made interior pointers and
// `__builtin_frame_address` part of the design. The `setjmp` and
// `/proc/self/maps` entries are the two halves of that scan -- a register save
// area and the stack VMA -- and they are here because of the reclaim-count
// episode spec/07-memory.md §7.4 records: with a scan in place the bytes a
// collection reports depend on what the C compiler left in dead stack slots, so
// the same program reported 54 457 bytes under gcc 15 and 1 234 110 under
// gcc 13. Reference counts have no such input.
func TestRuntimeHasNoTracingOrStackScanningCollector(t *testing.T) {
	src := readRuntimeSource(t)
	for _, gone := range []string{
		"gc_mark_slot",
		"gc_scan_stack",
		"scan_stack",
		"__builtin_frame_address",
		"pthread_attr_getstack",
		"gc_roots",
		"gc_stack_high",
		"setjmp",
		"/proc/self/maps",
		"malloc_usable_size",
	} {
		if strings.Contains(src, gone) {
			t.Errorf("the runtime sources still contain %q: the collector is a cycle "+
				"collector over reference counts, not a tracing collector with a "+
				"conservative root scan", gone)
		}
	}
}

// TestRuntimeCountsAndCycleCollects pins the operations the emitter relies on.
// A missing one is a link error or a leak, and both arrive late.
func TestRuntimeCountsAndCycleCollects(t *testing.T) {
	src := readRuntimeSource(t)
	for _, want := range []string{
		"pub extern \"C\" fn kova_retain(p: *u8) -> *u8",
		"pub extern \"C\" fn kova_release(p: *u8)",
		"pub extern \"C\" fn kova_gc_alloc_owned(size: i64) -> *u8",
		"pub extern \"C\" fn kova_gc_set_children_at(p: *u8, stride: i64, off: i64)",
		"pub extern \"C\" fn kova_gc_collect() -> i64",
		"pub fn gc_unlink(obj: *GcObject)",
	} {
		if !strings.Contains(src, want) {
			t.Errorf("the runtime sources have no `%s`", want)
		}
	}
	// Trial deletion is the algorithm `gc_collect()` has to use; the phases are
	// named in its comment so the intent survives a rewrite of the body.
	if !strings.Contains(src, "Trial deletion") && !strings.Contains(src, "trial deletion") {
		t.Error("the runtime sources do not describe `gc_collect()` as trial deletion; " +
			"the cycle collector is the one thing a count cannot replace, so a " +
			"rewrite that loses it must say so here")
	}
	// `kova_release` must resolve its argument, not assume it: the emitter
	// legitimately releases a string literal (a pointer into .rodata) and a
	// count-0 object, and both have to be ignored rather than freed.
	if !strings.Contains(src, "(*(obj)).rc <= 0") {
		t.Error("`kova_release` no longer ignores an unowned object, so a release of " +
			"a value no owner ever claimed would free it")
	}
}
