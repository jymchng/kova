// Package llvm implements Kova's LLVM IR backend.
//
// The emitter consumes a fully-typed HIR Program and produces textual LLVM
// IR (one .ll file per module). The .ll is then handed to llc / opt / clang
// for native code generation. The runtime (in /runtime/) provides the GC,
// string, array, and async support via a C archive that the final link
// step pulls in.
package llvm

import (
	"fmt"
	"strings"

	"github.com/kova/kova-compiler/pkg/sema"
)

// Emitter produces LLVM IR for a Program.
type Emitter struct {
	prog            *sema.Program
	out             strings.Builder
	decls           strings.Builder // forward declarations
	lateGlobals     strings.Builder // global constants created on demand during codegen
	trapStrCount    int             // number of non-exhaustive-match trap strings interned
	strs            []stringConst
	freshId         int
	funcSig         map[string]string // mangled name -> signature
	declared        map[string]string // function symbol -> its `declare` line, emitted once
	cur             *funcCtx
	emittedClosures map[string]bool // tracks which closure fns have been emitted
	// closureToFnSites maps each CoerceExpr (TypeClosure -> TypeFn) site to
	// a unique ID used to generate per-site globals + thunk.
	closureToFnSites        map[*sema.CoerceExpr]int
	closureToFnCounter      int
	closureToFnEmitted      map[int]bool // tracks which site globals have been emitted
	closureToFnThunkEmitted map[int]bool // tracks which site thunks have been emitted
	// fnTraitVtables caches LLVM global names for Fn/FnMut/FnOnce trait
	// object vtables, keyed by (kind, src_type_kind, signature). Each
	// entry is a [1 x i8*] global containing a pointer to a call thunk
	// appropriate for the source callable type (TypeFn or TypeClosure).
	fnTraitVtables map[string]string
	// enumPayloadCache memoises the payload size of enum types (keyed by the
	// interned *sema.Type). enumPayloadBusy tracks enums whose layout is
	// currently being computed, so a self-referential enum payload cannot
	// recurse forever.
	enumPayloadCache map[*sema.Type]int64
	enumPayloadBusy  map[*sema.Type]bool
	// tryStack holds the `try` regions currently being lowered, innermost
	// last. A `?` uses it to find the clause it transfers to; `return`, `break`
	// and `continue` use it to run the `finally` blocks of the regions they
	// leave. See emitter_try_catch.go.
	tryStack []*tryFrame
}

type stringConst struct {
	Name  string
	Value string
}

type funcCtx struct {
	fn       *sema.Function
	bb       int
	bbs      []*basicBlock
	varSlots map[*sema.LocalVar]string // var -> alloca register (or GEP into state struct for async)
	curBB    *basicBlock
	// allocas holds every `alloca` instruction this function body emitted,
	// in emission order. They are written at the top of the entry block
	// instead of at the point where the lowering asked for them, so a `let`
	// inside a loop body does not make llc move the stack pointer on every
	// iteration. See emitf and emitBlocks.
	allocas []string
	// prevBBLabel tracks the label of the most recently closed basic
	// block. Used by match-expression lowering to record which block
	// produced each arm's value (for the phi instruction).
	prevBBLabel string
	// captureModes records the capture mode for variables that are
	// captured by a closure being emitted in this context. Used to
	// distinguish ref captures (need double-load) from value captures
	// (single load).
	captureModes map[*sema.LocalVar]sema.CaptureMode
	// heapSlots records the locals of this context whose storage already lives
	// on the managed heap: async state-struct fields, a nested closure's
	// captures (they point into the enclosing environment), and any local
	// emitter_capture_box.go has moved out of the frame. A local in this set is
	// never moved a second time - a second box would split one variable into two
	// and hide a mutation from one of the two views.
	heapSlots map[*sema.LocalVar]bool

	// rcScopes is the stack of lexical scopes whose owned handle-typed
	// locals must be released when the scope ends. See emitter_rc.go, which
	// also documents the copy points where a retain is emitted.
	rcScopes []*rcScope
	// rcUninit holds the slots of `let` bindings without an initializer, so
	// the first assignment to one does not release uninitialised storage.
	rcUninit map[string]bool

	// ---- Loop context (for break/continue) ----
	// loopStack is a stack of (continueLabel, breakLabel) pairs, one
	// entry per enclosing loop. `break` branches to breakLabel;
	// `continue` branches to continueLabel.
	loopStack []loopLabels

	// ---- Async state-machine context ----
	// When fn.IsAsync is true, the poll function takes a single i8* parameter
	// (the state struct pointer). All locals live inside the state struct;
	// varSlots maps each LocalVar to a GEP expression like "%state.X.Y" that
	// yields the address of the field holding the variable.
	// stateFields collects the LLVM type strings of the fields, in order.
	isAsync     bool
	stateTyName string // e.g. "%kova.async.foo.state"
	stateFields []asyncField
	stateParam  string // the register name of the i8* poll param (e.g. "%st.0")
	awaitIdx    int    // counter for await points (state discriminator)
}

// loopLabels holds the basic-block labels used by break/continue inside
// a single enclosing loop.
type loopLabels struct {
	continueLabel string
	breakLabel    string
	// tryDepth is len(e.tryStack) when the loop was entered. A `break` or
	// `continue` leaves exactly the try regions opened inside the loop, so
	// their `finally` blocks run and the loop's own enclosing ones do not.
	tryDepth int
}

// asyncField describes one field of an async fn's state struct.
type asyncField struct {
	Name string
	Ty   string
}

type basicBlock struct {
	id         int
	label      string
	code       strings.Builder
	terminated bool
}

// New constructs an Emitter.
func New(prog *sema.Program) *Emitter {
	return &Emitter{
		prog:                    prog,
		funcSig:                 make(map[string]string),
		declared:                make(map[string]string),
		emittedClosures:         make(map[string]bool),
		closureToFnSites:        make(map[*sema.CoerceExpr]int),
		closureToFnEmitted:      make(map[int]bool),
		closureToFnThunkEmitted: make(map[int]bool),
		fnTraitVtables:          make(map[string]string),
	}
}

// Emit produces the full LLVM IR text.
func (e *Emitter) Emit() string {
	// Header
	e.out.WriteString("; ModuleID = 'kova'\n")
	e.out.WriteString("source_filename = \"kova\"\n")
	e.out.WriteString("target datalayout = \"e-m:e-p270:32:32-p271:32:32-p272:64:64-i64:64-i128:128-f80:128-n8:16:32:64-S128\"\n")
	e.out.WriteString("target triple = \"x86_64-pc-linux-gnu\"\n\n")

	// Declare external runtime functions
	e.emitRuntimeDecls()

	// Emit string constants table
	for _, s := range e.prog.Strings {
		name := fmt.Sprintf("@.str.%d", len(e.strs))
		// We need to escape the value as a C string literal.
		esc := llvmEsc(s.Val)
		e.out.WriteString(fmt.Sprintf("%s = private unnamed_addr constant [%d x i8] c\"%s\\00\"\n",
			name, len(s.Val)+1, esc))
		e.strs = append(e.strs, stringConst{Name: name, Value: s.Val})
		s.Index = len(e.strs) - 1
	}
	e.out.WriteString("\n")

	// Emit DICompileUnit metadata for debug info
	e.emitDebugMetadata()
	// Emit vtable globals for all impl Trait for Type declarations
	e.emitVtables()
	// Emit module-level storage for `static` items: one address for the whole
	// run, which is what a runtime written in Kova keeps its state in.
	e.emitStatics()
	e.out.WriteString("\n")

	// Emit each module
	for _, m := range e.prog.Modules {
		e.emitModule(m)
	}

	// Emit "module-level" main wrapper that calls kova_main
	e.emitMainWrapper()

	// Emit global constants that were created on demand while generating
	// function bodies — for example the message of a non-exhaustive-match
	// trap (see emitUnmatchedMatchTrap). LLVM IR is order-independent, so a
	// global may be defined after the instructions that reference it.
	if g := e.lateGlobals.String(); g != "" {
		e.out.WriteString("\n; Late global constants (created on demand during code generation)\n")
		e.out.WriteString(g)
	}

	// Flush forward declarations (e.g. closure-to-fn thunk globals)
	// that were collected during module emission. We append them at
	// the END of the file because LLVM IR allows globals to be
	// declared after their first reference.
	declsStr := e.decls.String()
	if declsStr != "" {
		e.out.WriteString("\n; Forward declarations (closure-to-fn globals)\n")
		e.out.WriteString(declsStr)
	}

	return e.out.String()
}

// declare writes one function `declare` line, at most once per symbol.
//
// LLVM rejects a second declaration of a symbol it has already seen
// ("invalid redefinition of function 'putchar'"), and the emitter pre-declares
// every libc and runtime symbol it emits call sites for. A program that
// declares `extern "C" fn putchar(c: i32) -> i32` therefore reached llc with
// two declarations and failed to build, on an error naming a symbol the
// program had written only once - the extern declarations are the whole point
// of the libc substrate, so this had to stop at emission rather than at the
// linker.
//
// The first declaration wins: it is the one the emitter's own call sites were
// generated against. A later declaration that disagrees is dropped and noted
// in a comment, so a program that spells a C signature wrongly gets a visible
// mismatch instead of a silent reinterpretation.
func (e *Emitter) declare(line string) {
	name := declSymbol(line)
	if name == "" {
		e.out.WriteString(line)
		return
	}
	if prev, ok := e.declared[name]; ok {
		if prev != line {
			e.out.WriteString(fmt.Sprintf(
				"; skipped duplicate declaration of @%s: %q differs from %q\n",
				name, strings.TrimSpace(line), strings.TrimSpace(prev)))
		}
		return
	}
	e.declared[name] = line
	e.out.WriteString(line)
}

// declSymbol returns the @symbol a `declare` line defines, or "" if the line
// does not name one.
func declSymbol(line string) string {
	at := strings.IndexByte(line, '@')
	if at < 0 {
		return ""
	}
	rest := line[at+1:]
	end := strings.IndexAny(rest, "( \t\n")
	if end < 0 {
		return ""
	}
	return rest[:end]
}

// emitRuntimeDecls lists the C and Kova runtime symbols the emitter emits call
// sites for.
func (e *Emitter) emitRuntimeDecls() {
	// Standard C library functions used by Kova runtime
	e.out.WriteString("; Runtime declarations\n")
	e.declare("declare i32 @printf(i8*, ...)\n")
	e.declare("declare i32 @puts(i8*)\n")
	e.declare("declare i32 @fflush(i8*)\n")
	e.declare("declare i32 @fprintf(i8*, i8*, ...)\n")
	e.declare("declare i8* @malloc(i64)\n")
	e.declare("declare void @free(i8*)\n")
	e.declare("declare void @exit(i32)\n")
	e.declare("declare i64 @strlen(i8*)\n")
	e.declare("declare i64 @write(i32, i8*, i64)\n")
	// Kova runtime helpers
	e.declare("declare i8* @kova_gc_alloc(i64)\n")
	e.declare("declare i8* @kova_gc_alloc_owned(i64)\n")
	e.declare("declare void @kova_gc_set_children_at(i8*, i64, i64)\n")
	e.declare("declare void @kova_panic(i8*)\n")
	e.declare("declare void @kova_print_str(i8*, i64)\n")
	e.declare("declare void @kova_print_int(i64)\n")
	e.declare("declare void @kova_print_u64(i64)\n")
	e.declare("declare void @kova_print_float(double)\n")
	e.declare("declare void @kova_print_bool(i32)\n")
	e.declare("declare void @kova_print_char(i32)\n")
	e.declare("declare void @kova_println_str(i8*, i64)\n")
	e.declare("declare i64 @kova_str_len(i8*, i64)\n")
	e.declare("declare i32 @kova_str_cmp(i8*, i64, i8*, i64)\n")
	e.declare("declare i8* @kova_str_concat(i8*, i64, i8*, i64)\n")
	e.declare("declare void @kova_int_to_str(i64, i8*)\n")
	e.declare("declare i8* @kova_fmt_int(i64, i64, i64, i64, i64, i64, i64, i64*)\n")
	e.declare("declare i8* @kova_fmt_uint(i64, i64, i64, i64, i64, i64, i64, i64*)\n")
	e.declare("declare i8* @kova_fmt_f64(double, i64, i64, i64, i64, i64, i64, i64*)\n")
	e.declare("declare i8* @kova_fmt_str(i8*, i64, i64, i64, i64, i64*)\n")
	e.declare("declare i64 @kova_char_to_utf8(i32, i8*)\n")
	e.declare("declare void @kova_u64_to_str(i64, i8*)\n")
	e.declare("declare i64 @kova_str_to_int(i8*, i64)\n")
	e.declare("declare void @kova_abort_with_msg(i8*)\n")
	e.declare("declare i32 @putchar(i32)\n")
	e.declare("declare i32 @fputc(i32, i8*)\n")
	// Async runtime
	e.declare("declare i8* @kova_block_on({ i8* (i8*, i32*)*, i8* })\n")
	e.declare("declare void @kova_spawn_future({ i8* (i8*, i32*)*, i8* })\n")
	e.declare("declare { i8* (i8*, i32*)*, i8* } @kova_make_ready_future(i8*)\n")
	// GC runtime
	e.declare("declare i64 @kova_gc_collect()\n")
	// Reference counting: retain at a copy point, release when an owner dies,
	// record a buffer's child layout for the cycle collector, and expose the
	// counters the memory fixtures assert on. See emitter_rc.go.
	e.declare("declare i8* @kova_retain(i8*)\n")
	e.declare("declare void @kova_release(i8*)\n")
	e.declare("declare void @kova_gc_set_children(i8*, i64)\n")
	e.declare("declare i64 @kova_gc_live_bytes()\n")
	e.declare("declare i64 @kova_gc_freed_bytes()\n")
	e.declare("declare i64 @kova_gc_alloc_count()\n")
	e.declare("declare i64 @kova_gc_free_count()\n")
	// Vec runtime
	e.declare("declare i8* @kova_vec_new()\n")
	e.declare("declare i8* @kova_vec_push(i8*, i64*, i64*, i64, i8*)\n")
	e.declare("declare i8* @kova_vec_get(i8*, i64, i64, i64)\n")
	e.declare("declare i32 @kova_vec_pop(i8*, i64*, i64, i8*)\n")
	e.declare("declare i64 @kova_vec_len(i64)\n")
	e.declare("declare i32 @kova_vec_is_empty(i64)\n")
	// HashMap runtime
	e.declare("declare i8* @kova_hashmap_new()\n")
	e.declare("declare i8* @kova_hashmap_insert(i8*, i64*, i64*, i64, i64, i8*, i8*)\n")
	e.declare("declare i8* @kova_hashmap_get(i8*, i64, i64, i64, i8*)\n")
	e.declare("declare i32 @kova_hashmap_contains(i8*, i64, i64, i64, i8*)\n")
	e.declare("declare i32 @kova_hashmap_remove(i8*, i64, i64, i64, i8*, i64*)\n")
	e.declare("declare i64 @kova_hashmap_len(i64)\n")
	e.declare("declare i32 @kova_hashmap_is_empty(i64)\n")
	// Set runtime
	e.declare("declare i8* @kova_set_new()\n")
	e.declare("declare i8* @kova_set_insert(i8*, i64*, i64*, i64, i8*)\n")
	e.declare("declare i32 @kova_set_contains(i8*, i64, i64, i8*)\n")
	e.declare("declare i32 @kova_set_remove(i8*, i64, i64, i8*, i64*)\n")
	// std.fs runtime: file I/O (using output parameters, not struct returns)
	e.declare("declare i32 @kova_fs_read_file(i8*, i64, i8**, i64*)\n")
	e.declare("declare i32 @kova_fs_write_file(i8*, i64, i8*, i64)\n")
	e.declare("declare i32 @kova_fs_append_file(i8*, i64, i8*, i64)\n")
	// result-aware variants: void funcs that fill *out_written / *out_err
	e.declare("declare void @kova_fs_read_to_string(i8*, i64, i8**, i64*, i32*)\n")
	e.declare("declare void @kova_fs_write_string(i8*, i64, i8*, i64, i64*, i32*)\n")
	e.declare("declare void @kova_fs_append_string(i8*, i64, i8*, i64, i64*, i32*)\n")
	e.declare("declare i32 @kova_fs_exists(i8*, i64)\n")
	e.declare("declare i32 @kova_fs_mkdir(i8*, i64)\n")
	e.declare("declare i32 @kova_fs_remove(i8*, i64)\n")
	e.declare("declare i32 @kova_fs_rename(i8*, i64, i8*, i64)\n")
	e.declare("declare i64 @kova_fs_file_size(i8*, i64)\n")
	// std.string runtime: string operations
	e.declare("declare i32 @kova_str_starts_with(i8*, i64, i8*, i64)\n")
	e.declare("declare i32 @kova_str_ends_with(i8*, i64, i8*, i64)\n")
	e.declare("declare i32 @kova_str_contains(i8*, i64, i8*, i64)\n")
	e.declare("declare i64 @kova_str_find(i8*, i64, i8*, i64)\n")
	e.declare("declare i32 @kova_str_eq(i8*, i64, i8*, i64)\n")
	e.declare("declare i64 @kova_str_trim_start(i8*, i64)\n")
	e.declare("declare i64 @kova_str_trim_end(i8*, i64)\n")
	e.declare("declare i8* @kova_str_to_lower(i8*, i64)\n")
	e.declare("declare i8* @kova_str_to_upper(i8*, i64)\n")
	// kova_split_result: { i8* parts, i64 count }
	// parts points to array of { i8* ptr, i64 len }
	e.declare("declare { i8*, i64 } @kova_str_split(i8*, i64, i8*, i64)\n")
	e.declare("declare i8* @kova_str_repeat(i8*, i64, i64)\n")
	e.declare("declare i8* @kova_str_replace(i8*, i64, i8*, i64, i8*, i64)\n")
	// std.io runtime: stdin / stderr
	// kova_str_slice: { i8* ptr, i64 len }
	e.declare("declare { i8*, i64 } @kova_io_read_line()\n")
	// Result-aware line reader: void func that fills *out_data, *out_len,
	// *status_out (0=EOF, 1=Ok(Some), 2=Err), *out_err.
	e.declare("declare void @kova_io_read_line_result(i8**, i64*, i32*, i32*)\n")
	e.declare("declare { i8*, i64 } @kova_io_read_all()\n")
	e.declare("declare i32 @kova_io_eof()\n")
	e.declare("declare i64 @kova_io_write_bytes(i8*, i64)\n")
	e.declare("declare void @kova_eprint_str(i8*, i64)\n")
	e.declare("declare void @kova_eprintln_str(i8*, i64)\n")
	// Byte-level runtime functions
	e.declare("declare i32 @kova_bytes_cmp(i8*, i64, i8*, i64)\n")
	e.declare("declare i32 @kova_bytes_eq(i8*, i64, i8*, i64)\n")
	e.declare("declare void @kova_bytes_copy(i8*, i8*, i64)\n")
	e.declare("declare void @kova_bytes_fill(i8*, i64, i32)\n")
	e.declare("declare i64 @kova_bytes_find_byte(i8*, i64, i32)\n")
	e.declare("declare i64 @kova_bytes_count_byte(i8*, i64, i32)\n")
	// Vec search operations
	e.declare("declare i32 @kova_vec_contains(i8*, i64, i64, i8*)\n")
	e.declare("declare i64 @kova_vec_index_of(i8*, i64, i64, i8*)\n")
	// UTF-8 operations
	e.declare("declare i32 @kova_str_is_ascii(i8*, i64)\n")
	e.declare("declare i32 @kova_is_valid_utf8(i8*, i64)\n")
	e.declare("declare i64 @kova_utf8_decode_at(i8*, i64, i64, i32*)\n")
	e.declare("declare i64 @kova_utf8_char_count(i8*, i64)\n")
	e.declare("declare { i8*, i64 } @kova_string_from_utf8(i8*, i64)\n")
	e.out.WriteString("\n")
	// Global stderr pointer
	e.out.WriteString("@stderr = external global i8*\n")
	// Format string constants for fprintf
	e.out.WriteString("@.fmt_s = private unnamed_addr constant [3 x i8] c\"%s\\00\"\n")
	e.out.WriteString("\n")
}

func (e *Emitter) emitMainWrapper() {
	e.out.WriteString("define i32 @main() {\n")
	e.out.WriteString("entry:\n")
	e.out.WriteString("  %r = call i32 @__kova_main()\n")
	e.out.WriteString("  ret i32 %r\n")
	e.out.WriteString("}\n\n")
}

func (e *Emitter) emitModule(m *sema.Module) {
	// Emit each function
	for _, f := range m.Functions {
		e.emitFunction(f)
	}
	// Emit each method
	for _, im := range m.Impls {
		for _, m := range im.Methods {
			e.emitFunction(m)
		}
	}
}

// ---- Types ----

func (e *Emitter) llvmType(t *sema.Type) string {
	if t == nil {
		return "void"
	}
	switch t.Kind {
	case sema.TypeUnit:
		return "{}"
	case sema.TypeBool:
		return "i1"
	case sema.TypeI8, sema.TypeU8:
		return "i8"
	case sema.TypeI16, sema.TypeU16:
		return "i16"
	case sema.TypeI32, sema.TypeU32:
		return "i32"
	case sema.TypeI64, sema.TypeU64, sema.TypeISize, sema.TypeUSize:
		return "i64"
	case sema.TypeF16:
		return "half"
	case sema.TypeF32:
		return "float"
	case sema.TypeF64:
		return "double"
	case sema.TypeChar:
		return "i32"
	case sema.TypeStrRef:
		// { i8*, i64 }
		return "{ i8*, i64 }"
	case sema.TypeString:
		// { i8*, i64, i64 } -- ptr, len, capacity
		return "{ i8*, i64, i64 }"
	case sema.TypeArray:
		return fmt.Sprintf("[%d x %s]", t.Len, e.llvmType(t.Elem))
	case sema.TypeSlice:
		return "{ i8*, i64 }"
	case sema.TypeTuple:
		var parts []string
		for _, f := range t.Fields {
			parts = append(parts, e.llvmType(f.Type))
		}
		return "{" + strings.Join(parts, ", ") + "}"
	case sema.TypeStruct:
		var parts []string
		for _, f := range t.Fields {
			parts = append(parts, e.llvmType(f.Type))
		}
		return "{" + strings.Join(parts, ", ") + "}"
	case sema.TypeEnum:
		// { i32 tag, [M x i64] payload }: M is the payload size in words,
		// derived from the largest variant payload (see emitter_enums.go).
		return fmt.Sprintf("{ i32, %s }", e.enumPayloadArrayType(t))
	case sema.TypeRef, sema.TypePtr:
		return e.llvmType(t.Elem) + "*"
	case sema.TypeFn:
		// function pointer
		var params []string
		for _, p := range t.Params {
			params = append(params, e.llvmType(p))
		}
		ret := e.llvmType(t.Ret)
		if ret == "{}" {
			ret = "void"
		}
		return ret + " (" + strings.Join(params, ", ") + ")*"
	case sema.TypeClosure:
		// Capturing closure: fat pointer { i8* fn_ptr, i8* env_ptr }
		return "{ i8*, i8* }"
	case sema.TypeNever:
		return "void"
	case sema.TypeFuture:
		// Future<T> = { i8* (i8*, i32*)*, i8* }
		// poll_fn: takes (state_ptr, status_out_ptr), returns result_ptr (or NULL)
		// state:   opaque pointer to the async fn's state struct
		return "{ i8* (i8*, i32*)*, i8* }"
	case sema.TypeTraitObj:
		// dyn Trait = { i8* vtable, i8* data } — fat pointer
		return "{ i8*, i8* }"
	case sema.TypeVec:
		// Vec<T> = { i8* data, i64 len, i64 cap }
		return "{ i8*, i64, i64 }"
	case sema.TypeHashMap, sema.TypeSet:
		// HashMap<K,V> and Set<T> = { i8* buckets, i64 len, i64 cap }
		return "{ i8*, i64, i64 }"
	case sema.TypeOption:
		// Option<T> = { i1 is_some, T value }
		// For simplicity, we represent as { i8 is_some, T value } to avoid
		// alignment issues with i1.
		if t.Elem != nil {
			return "{ i8, " + e.llvmType(t.Elem) + " }"
		}
		return "{ i8 }"
	case sema.TypeResult:
		// Result<T,E> = { i8 is_ok, T value, E error }
		if t.Elem != nil && t.Output != nil {
			return "{ i8, " + e.llvmType(t.Elem) + ", " + e.llvmType(t.Output) + " }"
		}
		return "{ i8 }"
	}
	return "i8*"
}
