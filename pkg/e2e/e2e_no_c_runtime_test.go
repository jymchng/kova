package e2e

// The C runtime is gone: every `kova_*` symbol the emitter calls is now a
// definition in the same module, emitted from std/runtime/*.kova. This file is
// the IR half of the guard (the filesystem half is
// pkg/harness/no_c_runtime_test.go).
//
// What "gone" has to mean in the emitted module:
//
//   - no `declare` line names a `kova_*` symbol. A declaration is a promise that
//     something outside the module will provide the implementation, and the only
//     thing that ever did was runtime/kova.c / libkova.a.
//   - every `kova_*` referenced anywhere in the module is defined by a `define`
//     line in that same module. Together with the previous point this is the
//     property that matters: the object file links against libc and nothing
//     else, so the link step in cmd/kova (which no longer adds anything) is the
//     proof that the runtime is self-contained.
//
// The program below deliberately touches every area of the ported runtime -
// printing and formatting, strings, containers, the collector, and the
// future/poll pair - so one module covers the whole surface instead of the test
// passing because the program happened to need only `println`.

import (
	"regexp"
	"sort"
	"strings"
	"testing"
)

const noCRuntimeProgram = `
fn main() {
    let mut v: Vec[i32] = Vec::new[i32]()
    v.push(1)
    v.push(2)
    let mut m: HashMap[i32, i32] = HashMap::new[i32, i32]()
    m.insert(1, 10)
    let mut s: Set[i32] = Set::new[i32]()
    s.insert(7)
    let text = "kova" + "-runtime"
    println(f"{text} {v.len()} {m.get(1)} {s.contains(7)}")
    println(text.to_upper())
    println(f"{3.5:.2f}")
    let fut = make_future(20)
    println(block_on(fut))
    let _ = gc_live_bytes()
}
`

// kovaSym matches a referenced `@kova_something` symbol.
var kovaSym = regexp.MustCompile(`@(kova_[A-Za-z0-9_]+)`)

// definedSyms returns the set of module-level symbols the module defines: every
// `define`d function and every `@name = ...` global. Both count, because both
// are definitions inside the module; what must not appear is a *reference* to a
// name that neither line introduces, since such a name has to be resolved by
// the linker - which is exactly what the C runtime used to do.
func definedSyms(ir string) map[string]bool {
	def := map[string]bool{}
	for _, line := range strings.Split(ir, "\n") {
		line = strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, "define "):
			if m := kovaSym.FindStringSubmatch(line); m != nil {
				def[m[1]] = true
			}
		case strings.HasPrefix(line, "@"):
			// A global definition: `@name = global ...`, `@name = internal
			// global ...`, `@name = external global ...` (a declaration, but of
			// a *variable* the linker owns - those are libc's, never kova_*).
			if eq := strings.Index(line, " = "); eq > 0 {
				def[strings.TrimPrefix(line[:eq], "@")] = true
			}
		}
	}
	return def
}

// TestNoEmittedKovaSymbolIsDeclaredExternally is the first half: a `declare` for
// a kova_* symbol would mean the module still expects the C runtime.
func TestNoEmittedKovaSymbolIsDeclaredExternally(t *testing.T) {
	r := CompileOK(t, noCRuntimeProgram, true)
	if !r.HasIR {
		t.Fatal("expected IR to be emitted")
	}
	if strings.Contains(r.LLVMIR, "@kova_block_on") ||
		strings.Contains(r.LLVMIR, "@kova_make_ready_future") ||
		strings.Contains(r.LLVMIR, "@kova_spawn_future") {
		t.Errorf("IR still references a task/future runtime symbol that only a C runtime defined")
	}
	for _, line := range strings.Split(r.LLVMIR, "\n") {
		if strings.HasPrefix(line, "declare") && strings.Contains(line, "@kova_") {
			t.Errorf("runtime symbol declared externally instead of defined in the module:\n  %s", line)
		}
	}
}

// TestEveryEmittedKovaSymbolIsDefinedInTheModule is the second half, and the
// one that survives a future rename: whatever the runtime symbols are called,
// none of them may be expected from outside the module.
func TestEveryEmittedKovaSymbolIsDefinedInTheModule(t *testing.T) {
	r := CompileOK(t, noCRuntimeProgram, true)
	if !r.HasIR {
		t.Fatal("expected IR to be emitted")
	}
	def := definedSyms(r.LLVMIR)
	missing := map[string]bool{}
	for _, m := range kovaSym.FindAllStringSubmatch(r.LLVMIR, -1) {
		if !def[m[1]] {
			missing[m[1]] = true
		}
	}
	if len(missing) > 0 {
		names := make([]string, 0, len(missing))
		for n := range missing {
			names = append(names, n)
		}
		sort.Strings(names)
		t.Errorf("emitted module references %d kova_* symbol(s) it does not define, so they would have to come from a linked-in runtime:\n  %s",
			len(names), strings.Join(names, "\n  "))
	}
	// And the module really does carry the ported runtime, not just the few
	// symbols this program calls: these are the tranches that used to be C.
	for _, want := range []string{
		"@kova_panic",
		"@kova_str_concat",
		"@kova_vec_push",
		"@kova_hashmap_insert",
		"@kova_gc_alloc",
	} {
		if !def[strings.TrimPrefix(want, "@")] {
			t.Errorf("emitted module does not define %s (the Kova runtime should be compiled in)", want)
		}
	}
	// The poll function of a `make_future` future is the Kova-side replacement
	// for the C `kova_ready_poll`: the emitter takes its address, so it has to be
	// defined in the same module.
	if !strings.Contains(r.LLVMIR, "define i8* @__ready_poll(") {
		t.Errorf("emitted module does not define @__ready_poll (the Kova poll function for make_future)")
	}
}

// TestRuntimeIsKovaSourceNotAnArchive pins where the definitions come from: the
// runtime is Kova source in std/runtime, and it is part of the program the
// compiler checks - a type error there is a compile error for every program.
func TestRuntimeIsKovaSourceNotAnArchive(t *testing.T) {
	r := CompileOK(t, `fn main() { println("ok") }`, true)
	if !r.HasIR {
		t.Fatal("expected IR to be emitted")
	}
	if !strings.Contains(r.LLVMIR, "define void @kova_println_str") &&
		!strings.Contains(r.LLVMIR, "define void @kova_print_str") {
		t.Errorf("expected the printing helpers to be defined in the module by std/runtime/format.kova")
	}
}
