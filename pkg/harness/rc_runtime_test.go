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
// collector. Two things about that are only visible in `runtime/kova.c`, so they
// are asserted here rather than through a program:
//
//   - the conservative root scan is gone. A program cannot observe whether the
//     collector scans the stack, so no fixture can fail if it comes back; a
//     grep can.
//   - the count operations and the owned allocator exist. `kovagc_alloc_owned`
//     is what makes a boxing coercion reclaimable at all -- a box allocated
//     with count 0 is never freed by design -- and the emitted IR calls it
//     (pkg/e2e/e2e_rc_test.go), so a rename or a deletion has to fail here
//     rather than only at link time.

func readRuntimeSource(t *testing.T) string {
	t.Helper()
	path := filepath.Join(repoRoot(t), "runtime", "kova.c")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(data)
}

// TestRuntimeHasNoTracingOrStackScanningCollector pins the removal. Each name
// here belonged to the mark-and-sweep collector: `gc_mark_slot` marked from a
// scanned word, and a scanned root set is what made interior pointers and
// `__builtin_frame_address` part of the design.
func TestRuntimeHasNoTracingOrStackScanningCollector(t *testing.T) {
	src := readRuntimeSource(t)
	for _, gone := range []string{
		"gc_mark_slot",
		"gc_scan_stack",
		"scan_stack",
		"__builtin_frame_address",
		"pthread_attr_getstack",
		"gc_roots",
	} {
		if strings.Contains(src, gone) {
			t.Errorf("runtime/kova.c still contains %q: the collector is a cycle "+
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
		"void *kova_retain(void *p)",
		"void kova_release(void *p)",
		"void *kova_gc_alloc_owned(int64_t size)",
		"void kova_gc_set_children_at(void *p, int64_t stride, int64_t off)",
		"int64_t kova_gc_collect(void)",
		"static void gc_unlink(gc_object_t *obj)",
	} {
		if !strings.Contains(src, want) {
			t.Errorf("runtime/kova.c has no `%s`", want)
		}
	}
	// Trial deletion is the algorithm `gc_collect()` has to use; the phases are
	// named in its comment so the intent survives a rewrite of the body.
	if !strings.Contains(src, "Trial deletion") && !strings.Contains(src, "trial deletion") {
		t.Error("runtime/kova.c does not describe `gc_collect()` as trial deletion; " +
			"the cycle collector is the one thing a count cannot replace, so a " +
			"rewrite that loses it must say so here")
	}
	// `kova_release` must resolve its argument, not assume it: the emitter
	// legitimately releases a string literal (a pointer into .rodata) and a
	// count-0 object, and both have to be ignored rather than freed.
	if !strings.Contains(src, "if (obj->rc <= 0) return;") {
		t.Error("`kova_release` no longer ignores an unowned object, so a release of " +
			"a value no owner ever claimed would free it")
	}
}
