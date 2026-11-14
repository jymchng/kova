package sema

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/kova/kova-compiler/pkg/ast"
	"github.com/kova/kova-compiler/pkg/diagnostics"
	"github.com/kova/kova-compiler/pkg/meta"
)

func (c *checker) checkCall(v *ast.CallExpr) Expr {
	// Identify callee
	if id, ok := v.Callee.(*ast.Ident); ok {
		// `Self::assoc(...)`: rewrite the literal head segment "Self" to the
		// current impl owner so it resolves like `Owner::assoc(...)`.
		id.Path = c.selfQualifiedPath(id.Path)
		name := id.Path[len(id.Path)-1]
		// If the call has a module prefix (e.g. `string::is_valid_utf8`),
		// skip the built-in dispatch below and resolve as a user function
		// via the full path. This lets standard-library modules shadow
		// built-in names without ambiguity.
		//
		// We only do this for NON-generic functions, because generic
		// functions need the full monomorphization flow below (which
		// handles turbofish type args). We also avoid short-circuiting
		// the special built-in type-constructors (String::new, Vec::new,
		// HashMap::new, Set::new) which are recognized by name.
		if len(id.Path) > 1 {
			fullPath := strings.Join(id.Path, "::")
			// If `Owner::method` has several impl-method candidates (several
			// impls of one trait for one owner type declaring the same method
			// name), pick the one whose parameter types accept the argument
			// types. Functions[fullPath] alone only holds the last-registered
			// impl, which would silently run the wrong conversion.
			if e, handled := c.tryResolveOverloadedStaticCall(v, id, name, fullPath); handled {
				return e
			}
			if f := c.lookupQualifiedFunction(id.Path); f != nil && !f.IsGeneric {
				// Visibility check: if the function is private (not pub),
				// it cannot be accessed from a different module. We exempt
				// methods (functions inside `impl` blocks) since they are
				// accessed via their owner type's namespace and are subject
				// to the type's own visibility rules; the current model
				// treats struct methods as accessible.
				if f.Visibility == ast.VisPrivate && !f.IsMethod && c.cur != nil && c.cur.FullPath != f.ModulePath() {
					c.bag.Error(diagnostics.EUsePrivate, v.S, "function %s is private and cannot be accessed from module %s",
						fullPath, c.cur.FullPath)
					return &UnitLit{SpanV: v.S}
				}
				c.validateParamDefaults(f, f.Decl)
				params := nonSelfParams(f.Decl)
				args := c.callArgList(v.RawArgs, v.Args, params, nil, f.Decl, v.S, name)
				return &CallExpr{SpanV: v.S, Callee: f, Args: args, Ty: f.RetType}
			}
			// Fall through to the regular path (which handles
			// generics, type constructors, and user functions).
		}
		// Built-in functions
		switch name {
		case "print", "println", "eprint", "eprintln":
			args := make([]Expr, len(v.Args))
			for i, a := range v.Args {
				args[i] = c.checkExpr(a)
			}
			return &BuiltinExpr{SpanV: v.S, Name: name, Args: args, Ty: c.prog.Types.Unit}
		case "panic":
			// panic(msg) -> Never. The Never type unifies with
			// any other type in if/match/return positions, so
			// `if cond { 42 } else { panic("...") }` type-checks
			// as i32.
			args := make([]Expr, len(v.Args))
			for i, a := range v.Args {
				args[i] = c.checkExpr(a)
			}
			return &BuiltinExpr{SpanV: v.S, Name: "panic", Args: args, Ty: c.prog.Types.Never}
		case "assert":
			// assert(cond[, msg]) -> Never on failure.
			// The condition must be Bool. The optional message
			// is a &str or String expression.
			if len(v.Args) < 1 || len(v.Args) > 2 {
				c.bag.Error(diagnostics.ECall074, v.S, "assert expects 1 or 2 arguments (cond[, msg])")
				return &UnitLit{SpanV: v.S}
			}
			condArg := c.checkExpr(v.Args[0])
			if condArg.Type() != nil && !condArg.Type().IsBool() {
				c.bag.Error(diagnostics.ECall073, v.S, "assert condition must be bool, got %s", condArg.Type())
			}
			var msgArg Expr
			if len(v.Args) == 2 {
				msgArg = c.checkExpr(v.Args[1])
			}
			return &BuiltinExpr{SpanV: v.S, Name: "assert", Args: []Expr{condArg, msgArg}, Ty: c.prog.Types.Unit}
		case "debug_assert":
			// debug_assert(cond[, msg]) — same as assert in v1.
			// Build configurations are not yet implemented; debug_assert
			// is always active. When build configs are added, this can
			// be conditionally compiled out.
			if len(v.Args) < 1 || len(v.Args) > 2 {
				c.bag.Error(diagnostics.ECall082, v.S, "debug_assert expects 1 or 2 arguments (cond[, msg])")
				return &UnitLit{SpanV: v.S}
			}
			condArg := c.checkExpr(v.Args[0])
			if condArg.Type() != nil && !condArg.Type().IsBool() {
				c.bag.Error(diagnostics.ECall081, v.S, "debug_assert condition must be bool, got %s", condArg.Type())
			}
			var msgArg Expr
			if len(v.Args) == 2 {
				msgArg = c.checkExpr(v.Args[1])
			}
			return &BuiltinExpr{SpanV: v.S, Name: "debug_assert", Args: []Expr{condArg, msgArg}, Ty: c.prog.Types.Unit}
		case "len":
			if len(v.Args) != 1 {
				c.bag.Error(diagnostics.ECall092, v.S, "len() takes exactly one argument")
			}
			arg := c.checkExpr(v.Args[0])
			return &BuiltinExpr{SpanV: v.S, Name: "len", Args: []Expr{arg}, Ty: c.prog.Types.USize}
		case "block_on":
			// block_on(future: Future<T>) -> T
			// Drives the future to completion synchronously and returns its result.
			if len(v.Args) != 1 {
				c.bag.Error(diagnostics.ECall076, v.S, "block_on takes exactly one argument")
				return &UnitLit{SpanV: v.S}
			}
			arg := c.checkExpr(v.Args[0])
			argTy := arg.Type()
			if argTy == nil || !argTy.IsFuture() {
				c.bag.Error(diagnostics.ECall075, v.S, "block_on expects a Future<T>, got %s", argTy)
				return &BuiltinExpr{SpanV: v.S, Name: "block_on", Args: []Expr{arg}, Ty: c.prog.Types.Unit}
			}
			out := argTy.FutureOutput()
			if out == nil {
				out = c.prog.Types.Unit
			}
			return &BuiltinExpr{SpanV: v.S, Name: "block_on", Args: []Expr{arg}, Ty: out}
		case "spawn":
			// spawn(future: Future<T>) -> ()
			// Schedules the future on the runtime executor. v1: same as block_on
			// (single-threaded, runs to completion immediately).
			if len(v.Args) != 1 {
				c.bag.Error(diagnostics.ECall100, v.S, "spawn takes exactly one argument")
			}
			arg := c.checkExpr(v.Args[0])
			argTy := arg.Type()
			if argTy != nil && !argTy.IsFuture() {
				c.bag.Warning(diagnostics.WCall001, v.S, "spawn expects a Future<T>, got %s (will still run)", argTy)
			}
			return &BuiltinExpr{SpanV: v.S, Name: "spawn", Args: []Expr{arg}, Ty: c.prog.Types.Unit}
		case "make_future":
			// make_future(value: T) -> Future<T>
			// Wraps an already-computed value into an immediately-Ready future.
			// Useful for testing async lowering without real I/O: an async fn
			// that awaits make_future(x) is a real await of a real Future<T>,
			// so the surrounding async fn gets the state-machine treatment.
			if len(v.Args) != 1 {
				c.bag.Error(diagnostics.ECall093, v.S, "make_future takes exactly one argument")
				return &UnitLit{SpanV: v.S}
			}
			arg := c.checkExpr(v.Args[0])
			argTy := arg.Type()
			if argTy == nil {
				argTy = c.prog.Types.Unit
			}
			return &BuiltinExpr{SpanV: v.S, Name: "make_future", Args: []Expr{arg}, Ty: c.prog.Types.makeFuture(argTy)}
		}
		// String::new() -> String
		if name == "new" && len(id.Path) >= 2 && id.Path[len(id.Path)-2] == "String" {
			return &BuiltinExpr{SpanV: v.S, Name: "string_new", Args: nil, Ty: c.prog.Types.String}
		}
		// Built-in generic enum constructors: Ok / Err / Some / None.
		// Handles both the inferred form `Ok(42)` and the explicit
		// turbofish form `Ok[i32, String](42)`.
		if _, isCtor := ctorFor(name); isCtor {
			if e, ok := c.checkBuiltinCtor(v, id); ok {
				return e
			}
		}
		// User-defined enum variant constructors: `Message::Number(42)`
		// (and the unqualified `Number(42)` form when unambiguous).
		if e, ok := c.checkEnumVariantCtor(v, id); ok {
			return e
		}
		// gc_collect() -> i64 (bytes freed)
		//
		// With reference counting this reclaims cycles only: acyclic garbage
		// is freed the moment its last owner releases it, so a collection has
		// work to do exactly when objects keep each other alive. The return
		// value is the number of bytes reclaimed.
		if name == "gc_collect" {
			return &BuiltinExpr{SpanV: v.S, Name: "gc_collect", Args: nil, Ty: c.prog.Types.I64}
		}
		// arg_count() -> usize and arg(i: usize) -> String: the program's
		// command-line arguments, recorded by the `@main` wrapper before user
		// code runs (see emitMainWrapper and std/runtime/args.kova). Index 0 is
		// the program's own name; an out-of-range index yields "".
		//
		// A user declaration wins over the built-in. Without that rule
		// tests/integration/test_if_value_dyn_trait.kova - which declares its own
		// `fn arg(n: i32) -> i32` and calls `arg(0)`/`arg(1)` - silently ran the
		// built-in and printed the executable's own path instead of 12 and 9, so
		// the fall-through below is a correctness rule, not a nicety.
		if !c.userDeclaresFunction(id.Path) {
			if name == "arg_count" {
				if len(v.Args) != 0 {
					c.bag.Error(diagnostics.ECall092, v.S, "arg_count() takes no arguments")
					return &UnitLit{SpanV: v.S}
				}
				return &BuiltinExpr{SpanV: v.S, Name: "arg_count", Args: nil, Ty: c.prog.Types.USize}
			}
			if name == "arg" {
				if len(v.Args) != 1 {
					c.bag.Error(diagnostics.ECall092, v.S, "arg(i) takes exactly one argument")
					return &UnitLit{SpanV: v.S}
				}
				idx := c.checkExpr(v.Args[0])
				if t := idx.Type(); t != nil && !t.IsInteger() {
					c.bag.Error(diagnostics.ECall091, v.S, "arg() index must be an integer, but got %s", t)
					return &UnitLit{SpanV: v.S}
				}
				return &BuiltinExpr{SpanV: v.S, Name: "arg", Args: []Expr{idx}, Ty: c.prog.Types.String}
			}
		}
		// Reference-counting counters, so a program (and the memory fixtures)
		// can observe reclamation instead of trusting it:
		//   gc_live_bytes()  bytes currently held by managed allocations
		//   gc_freed_bytes() bytes returned to the allocator at refcount zero
		//   gc_alloc_count() allocations ever made from the managed heap
		//   gc_free_count()  objects ever freed because their count hit zero
		switch name {
		case "gc_live_bytes", "gc_freed_bytes", "gc_alloc_count", "gc_free_count":
			return &BuiltinExpr{SpanV: v.S, Name: name, Args: nil, Ty: c.prog.Types.I64}
		}
		// ---- std.fs built-in functions ----
		// fs_read_file(path: &str) -> String
		// Reads entire file. Returns empty string on error.
		if name == "fs_read_file" {
			if len(v.Args) != 1 {
				c.bag.Error(diagnostics.ECall087, v.S, "fs_read_file takes exactly 1 argument (path)")
				return &UnitLit{SpanV: v.S}
			}
			arg := c.checkExpr(v.Args[0])
			return &BuiltinExpr{SpanV: v.S, Name: "fs_read_file", Args: []Expr{arg}, Ty: c.prog.Types.String}
		}
		// fs_write_file(path: &str, data: &str) -> i32 (0=ok, 1=error)
		if name == "fs_write_file" {
			args := make([]Expr, len(v.Args))
			for i, a := range v.Args {
				args[i] = c.checkExpr(a)
			}
			return &BuiltinExpr{SpanV: v.S, Name: "fs_write_file", Args: args, Ty: c.prog.Types.I32}
		}
		// fs_append_file(path: &str, data: &str) -> i32
		if name == "fs_append_file" {
			args := make([]Expr, len(v.Args))
			for i, a := range v.Args {
				args[i] = c.checkExpr(a)
			}
			return &BuiltinExpr{SpanV: v.S, Name: "fs_append_file", Args: args, Ty: c.prog.Types.I32}
		}
		// fs_exists(path: &str) -> bool
		if name == "fs_exists" {
			arg := c.checkExpr(v.Args[0])
			return &BuiltinExpr{SpanV: v.S, Name: "fs_exists", Args: []Expr{arg}, Ty: c.prog.Types.Bool}
		}
		// fs_mkdir(path: &str) -> i32
		if name == "fs_mkdir" {
			arg := c.checkExpr(v.Args[0])
			return &BuiltinExpr{SpanV: v.S, Name: "fs_mkdir", Args: []Expr{arg}, Ty: c.prog.Types.I32}
		}
		// fs_remove(path: &str) -> i32
		if name == "fs_remove" {
			arg := c.checkExpr(v.Args[0])
			return &BuiltinExpr{SpanV: v.S, Name: "fs_remove", Args: []Expr{arg}, Ty: c.prog.Types.I32}
		}
		// fs_rename(old: &str, new: &str) -> i32
		if name == "fs_rename" {
			args := make([]Expr, len(v.Args))
			for i, a := range v.Args {
				args[i] = c.checkExpr(a)
			}
			return &BuiltinExpr{SpanV: v.S, Name: "fs_rename", Args: args, Ty: c.prog.Types.I32}
		}
		// ---- result-aware file I/O built-ins ----
		//
		// These mirror the std::fs::read_to_string / write_string /
		// append_string public API but expose the runtime directly.
		// They return Result<T, i32> where the i32 is an errno-mapped
		// KOVA_IO_ERR_* code (0 = success).
		//
		// fs_read_to_string_result(path: &str) -> Result<String, i32>
		if name == "fs_read_to_string_result" {
			if len(v.Args) != 1 {
				c.bag.Error(diagnostics.ECall088, v.S, "fs_read_to_string_result takes exactly 1 argument (path)")
				return &UnitLit{SpanV: v.S}
			}
			arg := c.checkExpr(v.Args[0])
			return &BuiltinExpr{SpanV: v.S, Name: "fs_read_to_string_result", Args: []Expr{arg},
				Ty: c.prog.Types.makeResult(c.prog.Types.String, c.prog.Types.I32)}
		}
		// fs_write_string_result(path: &str, data: &str) -> Result<i32, i32>
		// Ok(n) on success (n = bytes written), Err(errno_code) on failure.
		if name == "fs_write_string_result" {
			if len(v.Args) != 2 {
				c.bag.Error(diagnostics.ECall089, v.S, "fs_write_string_result takes 2 arguments (path, data)")
				return &UnitLit{SpanV: v.S}
			}
			args := make([]Expr, 2)
			args[0] = c.checkExpr(v.Args[0])
			args[1] = c.checkExpr(v.Args[1])
			return &BuiltinExpr{SpanV: v.S, Name: "fs_write_string_result", Args: args,
				Ty: c.prog.Types.makeResult(c.prog.Types.I32, c.prog.Types.I32)}
		}
		// fs_append_string_result(path: &str, data: &str) -> Result<i32, i32>
		if name == "fs_append_string_result" {
			if len(v.Args) != 2 {
				c.bag.Error(diagnostics.ECall086, v.S, "fs_append_string_result takes 2 arguments (path, data)")
				return &UnitLit{SpanV: v.S}
			}
			args := make([]Expr, 2)
			args[0] = c.checkExpr(v.Args[0])
			args[1] = c.checkExpr(v.Args[1])
			return &BuiltinExpr{SpanV: v.S, Name: "fs_append_string_result", Args: args,
				Ty: c.prog.Types.makeResult(c.prog.Types.I32, c.prog.Types.I32)}
		}
		// fs_file_size(path: &str) -> i64 (-1 on error)
		if name == "fs_file_size" {
			arg := c.checkExpr(v.Args[0])
			return &BuiltinExpr{SpanV: v.S, Name: "fs_file_size", Args: []Expr{arg}, Ty: c.prog.Types.I64}
		}
		// ---- std.string built-in functions ----
		// str_starts_with(s: &str, prefix: &str) -> bool
		if name == "str_starts_with" {
			args := make([]Expr, len(v.Args))
			for i, a := range v.Args {
				args[i] = c.checkExpr(a)
			}
			return &BuiltinExpr{SpanV: v.S, Name: "str_starts_with", Args: args, Ty: c.prog.Types.Bool}
		}
		if name == "str_ends_with" {
			args := make([]Expr, len(v.Args))
			for i, a := range v.Args {
				args[i] = c.checkExpr(a)
			}
			return &BuiltinExpr{SpanV: v.S, Name: "str_ends_with", Args: args, Ty: c.prog.Types.Bool}
		}
		if name == "str_contains" {
			args := make([]Expr, len(v.Args))
			for i, a := range v.Args {
				args[i] = c.checkExpr(a)
			}
			return &BuiltinExpr{SpanV: v.S, Name: "str_contains", Args: args, Ty: c.prog.Types.Bool}
		}
		if name == "str_find" {
			args := make([]Expr, len(v.Args))
			for i, a := range v.Args {
				args[i] = c.checkExpr(a)
			}
			return &BuiltinExpr{SpanV: v.S, Name: "str_find", Args: args, Ty: c.prog.Types.I64}
		}
		if name == "str_eq" {
			args := make([]Expr, len(v.Args))
			for i, a := range v.Args {
				args[i] = c.checkExpr(a)
			}
			return &BuiltinExpr{SpanV: v.S, Name: "str_eq", Args: args, Ty: c.prog.Types.Bool}
		}
		if name == "str_to_lower" {
			arg := c.checkExpr(v.Args[0])
			return &BuiltinExpr{SpanV: v.S, Name: "str_to_lower", Args: []Expr{arg}, Ty: c.prog.Types.String}
		}
		if name == "str_to_upper" {
			arg := c.checkExpr(v.Args[0])
			return &BuiltinExpr{SpanV: v.S, Name: "str_to_upper", Args: []Expr{arg}, Ty: c.prog.Types.String}
		}
		if name == "str_trim" {
			arg := c.checkExpr(v.Args[0])
			return &BuiltinExpr{SpanV: v.S, Name: "str_trim", Args: []Expr{arg}, Ty: c.prog.Types.String}
		}
		if name == "str_replace" {
			args := make([]Expr, len(v.Args))
			for i, a := range v.Args {
				args[i] = c.checkExpr(a)
			}
			return &BuiltinExpr{SpanV: v.S, Name: "str_replace", Args: args, Ty: c.prog.Types.String}
		}
		if name == "str_repeat" {
			args := make([]Expr, len(v.Args))
			for i, a := range v.Args {
				args[i] = c.checkExpr(a)
			}
			return &BuiltinExpr{SpanV: v.S, Name: "str_repeat", Args: args, Ty: c.prog.Types.String}
		}
		if name == "str_split" {
			args := make([]Expr, len(v.Args))
			for i, a := range v.Args {
				args[i] = c.checkExpr(a)
			}
			return &BuiltinExpr{SpanV: v.S, Name: "str_split", Args: args, Ty: c.prog.Types.makeVec(c.prog.Types.Str)}
		}
		// ---- std.io built-in functions ----
		if name == "io_read_line" {
			return &BuiltinExpr{SpanV: v.S, Name: "io_read_line", Args: nil, Ty: c.prog.Types.String}
		}
		// io_read_line_result() -> Result<Option<String>, i32>
		//   Ok(Some(line)) : a line was read (may be empty)
		//   Ok(None)       : EOF
		//   Err(errno)     : I/O error
		if name == "io_read_line_result" {
			inner := c.prog.Types.makeOption(c.prog.Types.String)
			return &BuiltinExpr{SpanV: v.S, Name: "io_read_line_result", Args: nil,
				Ty: c.prog.Types.makeResult(inner, c.prog.Types.I32)}
		}
		// io_read_all() -> String — reads the entire stdin stream.
		if name == "io_read_all" {
			return &BuiltinExpr{SpanV: v.S, Name: "io_read_all", Args: nil, Ty: c.prog.Types.String}
		}
		// io_eof() -> bool — checks if stdin is at EOF (does not consume).
		if name == "io_eof" {
			return &BuiltinExpr{SpanV: v.S, Name: "io_eof", Args: nil, Ty: c.prog.Types.Bool}
		}
		// io_write_bytes(bytes: &str) -> i64 — writes raw bytes to stdout.
		// Returns the number of bytes written (may be less than input on error).
		if name == "io_write_bytes" {
			arg := c.checkExpr(v.Args[0])
			return &BuiltinExpr{SpanV: v.S, Name: "io_write_bytes", Args: []Expr{arg}, Ty: c.prog.Types.I64}
		}
		if name == "eprint" {
			args := make([]Expr, len(v.Args))
			for i, a := range v.Args {
				args[i] = c.checkExpr(a)
			}
			return &BuiltinExpr{SpanV: v.S, Name: "eprint", Args: args, Ty: c.prog.Types.Unit}
		}
		if name == "eprintln" {
			args := make([]Expr, len(v.Args))
			for i, a := range v.Args {
				args[i] = c.checkExpr(a)
			}
			return &BuiltinExpr{SpanV: v.S, Name: "eprintln", Args: args, Ty: c.prog.Types.Unit}
		}
		// ---- Byte-level built-in functions ----
		// byte_at(s: &str, index: i64) -> u8
		if name == "byte_at" {
			args := make([]Expr, len(v.Args))
			for i, a := range v.Args {
				args[i] = c.checkExpr(a)
			}
			return &BuiltinExpr{SpanV: v.S, Name: "byte_at", Args: args, Ty: c.prog.Types.U8}
		}
		// byte_len(s: &str) -> i64
		if name == "byte_len" {
			arg := c.checkExpr(v.Args[0])
			return &BuiltinExpr{SpanV: v.S, Name: "byte_len", Args: []Expr{arg}, Ty: c.prog.Types.I64}
		}
		// bytes_equal(a: &str, b: &str) -> bool
		if name == "bytes_equal" {
			args := make([]Expr, len(v.Args))
			for i, a := range v.Args {
				args[i] = c.checkExpr(a)
			}
			return &BuiltinExpr{SpanV: v.S, Name: "bytes_equal", Args: args, Ty: c.prog.Types.Bool}
		}
		// bytes_copy(dst: &mut [u8], src: &str, n: i64) -> ()
		if name == "bytes_copy" {
			args := make([]Expr, len(v.Args))
			for i, a := range v.Args {
				args[i] = c.checkExpr(a)
			}
			return &BuiltinExpr{SpanV: v.S, Name: "bytes_copy", Args: args, Ty: c.prog.Types.Unit}
		}
		// bytes_fill(dst: &mut [u8], n: i64, val: u8) -> ()
		if name == "bytes_fill" {
			args := make([]Expr, len(v.Args))
			for i, a := range v.Args {
				args[i] = c.checkExpr(a)
			}
			return &BuiltinExpr{SpanV: v.S, Name: "bytes_fill", Args: args, Ty: c.prog.Types.Unit}
		}
		// find_byte(s: &str, val: u8) -> i64
		if name == "find_byte" {
			args := make([]Expr, len(v.Args))
			for i, a := range v.Args {
				args[i] = c.checkExpr(a)
			}
			return &BuiltinExpr{SpanV: v.S, Name: "find_byte", Args: args, Ty: c.prog.Types.I64}
		}
		// count_byte(s: &str, val: u8) -> i64
		if name == "count_byte" {
			args := make([]Expr, len(v.Args))
			for i, a := range v.Args {
				args[i] = c.checkExpr(a)
			}
			return &BuiltinExpr{SpanV: v.S, Name: "count_byte", Args: args, Ty: c.prog.Types.I64}
		}
		// is_valid_utf8(bytes: &str) -> bool
		// Returns true iff every byte sequence in `bytes` constitutes
		// valid UTF-8 according to RFC 3629 (rejects overlongs,
		// surrogates, code points > U+10FFFF, truncated sequences,
		// and invalid continuation bytes).
		if name == "is_valid_utf8" {
			arg := c.checkExpr(v.Args[0])
			return &BuiltinExpr{SpanV: v.S, Name: "is_valid_utf8", Args: []Expr{arg}, Ty: c.prog.Types.Bool}
		}
		// utf8_char_count(s: &str) -> i64
		// Returns the number of Unicode scalar values in `s`, or -1
		// if `s` is not valid UTF-8.
		if name == "utf8_char_count" {
			arg := c.checkExpr(v.Args[0])
			return &BuiltinExpr{SpanV: v.S, Name: "utf8_char_count", Args: []Expr{arg}, Ty: c.prog.Types.I64}
		}
		// String::from_utf8(bytes: &str) -> String
		// Returns an empty String if `bytes` is not valid UTF-8.
		// (Caller should call is_valid_utf8 first if it needs to
		// distinguish the error case.)
		if name == "from_utf8" && len(id.Path) >= 2 && id.Path[len(id.Path)-2] == "String" {
			arg := c.checkExpr(v.Args[0])
			return &BuiltinExpr{SpanV: v.S, Name: "string_from_utf8", Args: []Expr{arg}, Ty: c.prog.Types.String}
		}
		// Vec::new() -> Vec<T> (requires turbofish for type inference)
		if name == "new" && len(id.Path) >= 2 && id.Path[len(id.Path)-2] == "Vec" {
			if len(id.TurbofishTypeArgs) > 0 {
				elem := c.resolveType(id.TurbofishTypeArgs[0])
				return &BuiltinExpr{SpanV: v.S, Name: "vec_new", Args: nil, Ty: c.prog.Types.makeVec(elem)}
			}
			c.bag.Error(diagnostics.ECall066, v.S, "Vec::new requires turbofish: Vec::new[T]()")
			return &UnitLit{SpanV: v.S}
		}
		// HashMap::new() -> HashMap<K,V> (requires turbofish)
		if name == "new" && len(id.Path) >= 2 && id.Path[len(id.Path)-2] == "HashMap" {
			if len(id.TurbofishTypeArgs) >= 2 {
				key := c.resolveType(id.TurbofishTypeArgs[0])
				val := c.resolveType(id.TurbofishTypeArgs[1])
				return &BuiltinExpr{SpanV: v.S, Name: "hashmap_new", Args: nil, Ty: c.prog.Types.makeHashMap(key, val)}
			}
			c.bag.Error(diagnostics.ECall004, v.S, "HashMap::new requires turbofish: HashMap::new[K,V]()")
			return &UnitLit{SpanV: v.S}
		}
		// Set::new() -> Set<T> (requires turbofish)
		if name == "new" && len(id.Path) >= 2 && id.Path[len(id.Path)-2] == "Set" {
			if len(id.TurbofishTypeArgs) > 0 {
				elem := c.resolveType(id.TurbofishTypeArgs[0])
				return &BuiltinExpr{SpanV: v.S, Name: "set_new", Args: nil, Ty: c.prog.Types.makeSet(elem)}
			}
			c.bag.Error(diagnostics.ECall052, v.S, "Set::new requires turbofish: Set::new[T]()")
			return &UnitLit{SpanV: v.S}
		}
		// User function - resolve the (possibly module-relative, possibly
		// generic) name. `wrap::shout` written in a.kova names the function of
		// the module `a::wrap` that the inline body declares, not the
		// enclosing module's own `shout` of the same name; see
		// qualifiedCandidates for why the spelling has to be tried relative to
		// the current module first.
		var fn *Function
		if len(id.Path) > 1 {
			fn = c.lookupQualifiedFunction(id.Path)
		}
		// A bare name is resolved through the module's own declarations first
		// (lookupFunctionName): a private helper of the module the call is
		// written in is visible there, whatever its visibility, because `pub`
		// governs cross-module access only.
		//
		// Then a name the module brought into scope with `use` names a function
		// of the module its `use` points at; see pkg/sema/checker_imports.go.
		// This is consulted before the nova-wide short-name slot because an
		// import *selects*: `use nova::right::value;` must call right's
		// `value` even when another module's `value` is what the nova-wide
		// slot happens to hold. The nova-wide slot is the fallback for a name
		// the module did not declare or import -- checking it first made an
		// explicit import silently call an unrelated function of the same
		// name, and it holds only `pub` functions (the resolver registers
		// nothing else there for a child module), so a bare call to a private
		// function of *another* module still reports `unknown function`.
		if fn == nil {
			fn = c.lookupFunctionName(name)
		}
		if fn != nil {
			// Validate parameter declaration ordering (defaults after required).
			c.validateParamDefaults(fn, fn.Decl)
			// If the function is generic, monomorphize it.
			if fn.IsGeneric {
				// Check for turbofish: Stack::make[i32](args) or scale[2](10)
				var typeArgs []*Type
				var comptimeVals map[string]int64
				if len(id.TurbofishArgs) > 0 {
					// Raw turbofish args: distinguish types from values.
					for _, ta := range id.TurbofishArgs {
						if ta.IsType {
							typeArgs = append(typeArgs, c.resolveType(ta.Type))
						}
						// Comptime value args are handled below.
					}
					// Match comptime value args to params by position.
					genericParams := fn.GenericParams
					if len(genericParams) == 0 && fn.Decl != nil {
						genericParams = fn.Decl.Generics
					}
					comptimeVals = make(map[string]int64)
					valueArgIdx := 0
					for _, gp := range genericParams {
						if gp.IsComptimeValue {
							// Find the i-th value arg in turbofish.
							vi := 0
							for _, ta := range id.TurbofishArgs {
								if !ta.IsType {
									if vi == valueArgIdx {
										val, ok := c.resolveComptimeIntOk(ta.Expr)
										if !ok {
											c.bag.Error(diagnostics.EConstEval, ta.Expr.Span(),
												"const generic argument %s cannot be evaluated at compile time", gp.Name)
										} else {
											if vt, isInt := intPrimName(gp.ValueType); isInt && !constFits(vt, val) {
												c.bag.Error(diagnostics.EConstRange, ta.Expr.Span(),
													"const generic value %d is out of range for %s", val, vt)
											}
											comptimeVals[gp.Name] = val
										}
										break
									}
									vi++
								}
							}
							valueArgIdx++
						}
					}
					// Also populate typeArgs from TurbofishTypeArgs (back-compat).
					if len(typeArgs) == 0 && len(id.TurbofishTypeArgs) > 0 {
						for _, ta := range id.TurbofishTypeArgs {
							typeArgs = append(typeArgs, c.resolveType(ta))
						}
					}
					// Instantiate *first*: the arguments have to be checked
					// against the instantiated parameter types, not against the
					// declaration's own `T` (see bindCallArgsAt).
					gotValues := 0
					for _, ta := range id.TurbofishArgs {
						if !ta.IsType {
							gotValues++
						}
					}
					if !c.checkTurbofishArity(fn, name, len(typeArgs), gotValues, v.S) {
						return &UnitLit{SpanV: v.S}
					}
					spec := c.monomorphizeWithComptime(fn, typeArgs, comptimeVals)
					params := nonSelfParams(fn.Decl)
					args := c.callArgList(v.RawArgs, v.Args, params, paramTypesOf(spec), fn.Decl, v.S, name)
					return &CallExpr{SpanV: v.S, Callee: spec, Args: args, Ty: spec.RetType}
				}
				if len(id.TurbofishTypeArgs) > 0 {
					// Back-compat: explicit type args only (no comptime values).
					for _, ta := range id.TurbofishTypeArgs {
						typeArgs = append(typeArgs, c.resolveType(ta))
					}
					// Instantiate first, for the same reason as above.
					spec := c.monomorphize(fn, typeArgs)
					params := nonSelfParams(fn.Decl)
					args := c.callArgList(v.RawArgs, v.Args, params, paramTypesOf(spec), fn.Decl, v.S, name)
					return &CallExpr{SpanV: v.S, Callee: spec, Args: args, Ty: spec.RetType}
				}
				// Infer from argument types
				argsForInfer := c.checkArgs(v.Args, fn.Decl)
				typeArgs = c.inferTypeArgs(fn, argsForInfer)
				if typeArgs == nil {
					c.bag.Error(diagnostics.ECall080, v.S, "could not infer type arguments for generic function %s; use turbofish: %s[type](args)", name, name)
					return &UnitLit{SpanV: v.S}
				}
				// Const generic parameters have no type argument to infer:
				// their value comes from the argument's array length, so
				// `dot(a, b)` instantiates `dot[3]` from `a`'s type.
				comptimeVals = c.inferComptimeArgs(fn, argsForInfer, v.S)
				// Bind named/positional args + defaults using the
				// monomorphized signature.
				spec := c.monomorphizeWithComptime(fn, typeArgs, comptimeVals)
				params := nonSelfParams(spec.Decl)
				var args []Expr
				switch {
				case len(v.RawArgs) > 0:
					// Bind against the inferred instantiation's parameter types
					// rather than re-resolving `T` from the caller's environment.
					args = c.bindCallArgsAt(v.RawArgs, params, paramTypesOf(spec), v.S, name)
				case len(v.Args) == 0:
					// A call written with no arguments still binds, so an omitted
					// default is filled and a missing required argument is reported.
					args = c.bindCallArgsAt(nil, params, paramTypesOf(spec), v.S, name)
				default:
					args = argsForInfer
				}
				return &CallExpr{SpanV: v.S, Callee: spec, Args: args, Ty: spec.RetType}
			}
			// Non-generic call: bind named/positional args + defaults.
			params := nonSelfParams(fn.Decl)
			args := c.callArgList(v.RawArgs, v.Args, params, nil, fn.Decl, v.S, name)
			return &CallExpr{SpanV: v.S, Callee: fn, Args: args, Ty: fn.RetType}
		}
		// Check if it's a local variable holding a function/closure type.
		if sym := c.scope.Lookup(name); sym != nil {
			if sym.Kind == SymLocal && sym.Var != nil && sym.Var.Type != nil &&
				(sym.Var.Type.Kind == TypeFn || sym.Var.Type.Kind == TypeClosure ||
					(sym.Var.Type.Kind == TypeTraitObj && sym.Var.Type.IsFnTraitObject())) {
				// Indirect call through a function-typed, closure-typed,
				// or Fn-trait-object-typed local variable.
				callee := &VarExpr{SpanV: v.S, Var: sym.Var}
				// The arguments have to be usable at the callable type's own
				// parameter list; without this comparison a mismatched argument
				// was accepted and reinterpreted by the backend.
				args := c.checkIndirectCallArgs(name, v.Args, sym.Var.Type.Params)
				retTy := sym.Var.Type.Ret
				if retTy == nil {
					retTy = c.prog.Types.Unit
				}
				return &CallExpr{SpanV: v.S, Callee: nil, CalleeExpr: callee, Args: args, Ty: retTy, IsFnTraitCall: sym.Var.Type.Kind == TypeTraitObj}
			}
		}
		c.bag.Error(diagnostics.ECall114, v.S, "unknown function %s", name)
		return &UnitLit{SpanV: v.S}
	}
	// Indirect call (function pointer or closure)
	callee := c.checkExpr(v.Callee)
	var retTy *Type
	calleeTy := callee.Type()
	var params []*Type
	if calleeTy != nil {
		params = calleeTy.Params
	}
	args := c.checkIndirectCallArgs(calleeNameOf(v.Callee), v.Args, params)
	if calleeTy != nil {
		if calleeTy.Kind == TypeFn || calleeTy.Kind == TypeClosure {
			retTy = calleeTy.Ret
		} else if calleeTy.Kind == TypeTraitObj && calleeTy.IsFnTraitObject() {
			retTy = calleeTy.Ret
		} else {
			retTy = c.prog.Types.Unit
		}
	} else {
		retTy = c.prog.Types.Unit
	}
	// If the callee is a closure expression, store its function name
	// so the codegen can emit a direct call to the generated function.
	if cl, ok := callee.(*ClosureExpr); ok {
		// Find the generated function in the symbol table.
		if fn, ok := c.prog.Symbols.Functions[cl.FnName]; ok {
			return &CallExpr{SpanV: v.S, Callee: fn, Args: args, Ty: retTy}
		}
	}
	isFnTraitCall := calleeTy != nil && calleeTy.Kind == TypeTraitObj && calleeTy.IsFnTraitObject()
	return &CallExpr{SpanV: v.S, Callee: nil, CalleeExpr: callee, Args: args, Ty: retTy, IsFnTraitCall: isFnTraitCall}
}

func (c *checker) checkArgs(args []ast.Expr, decl *ast.FnDecl) []Expr {
	out := make([]Expr, len(args))
	// Resolve param types once so we can apply tryCoerce per-arg. This is
	// required so that a capturing-closure argument can be coerced into a
	// fn-typed parameter (TypeClosure -> TypeFn), and similarly for trait
	// object arguments.
	//
	// We use a speculative resolve: if resolving a param type would emit
	// errors (because it references an unbound generic type parameter,
	// e.g. `T` in a generic function or method on a generic struct), we
	// discard those errors via Bag.DiscardAfter and skip coercion for
	// that param. This is safe because such params are always passed the
	// correct type (inferred from the call site) anyway.
	allDiags := len(c.bag.All())
	var paramTypes []*Type
	// The argument list never contains a receiver, so the parameter list it has
	// to line up with is the one without `self`. Indexing decl.Params directly
	// shifted every method argument by one slot: the receiver's declared type
	// was used for the first real argument, so the coercion below was applied
	// against the wrong type (and the mismatch check at the end of this loop
	// would have named it).
	params := nonSelfParams(decl)
	if decl != nil {
		paramTypes = make([]*Type, len(params))
		for i, p := range params {
			if p.Type == nil {
				continue
			}
			// Snapshot the diagnostic count; if resolving emits errors,
			// rewind and skip this param.
			snap := len(c.bag.All())
			pt := c.resolveType(p.Type)
			if len(c.bag.All()) != snap {
				// Resolution failed (likely unbound generic type param);
				// discard the spurious errors and skip coercion.
				c.bag.DiscardAfter(snap)
				continue
			}
			paramTypes[i] = pt
		}
	}
	// If speculative resolution introduced any net new diagnostics
	// (defensive — should not happen), rewind to the snapshot.
	if len(c.bag.All()) != allDiags {
		c.bag.DiscardAfter(allDiags)
	}
	for i, a := range args {
		// If the argument is a closure expression and the corresponding
		// parameter has a known callable (TypeFn / TypeClosure) type,
		// propagate the expected parameter types so that unannotated
		// closure parameters can be inferred from context. This is
		// contextual (bidirectional) type checking.
		var checked Expr
		if i < len(paramTypes) && paramTypes[i] != nil {
			pt := paramTypes[i]
			// Only propagate for callable types with at least one
			// parameter slot. TypeFn with nil Params is treated as
			// a generic callable and falls through to plain checkExpr.
			// Either way the argument has to be usable at the parameter's
			// type, so a match in argument position unifies its arms there.
			if (pt.Kind == TypeFn || pt.Kind == TypeClosure) && pt.Params != nil {
				checked = c.checkExprAs(a, pt, pt.Params)
			} else {
				checked = c.checkExprAs(a, pt, nil)
			}
		} else {
			checked = c.checkExpr(a)
		}
		if i < len(paramTypes) && paramTypes[i] != nil {
			checked = c.tryCoerce(checked, paramTypes[i])
			// Whatever the coercion above could not make fit is a type error:
			// report it here rather than storing a value of the wrong type
			// into the parameter slot.
			c.checkArgValue(declName(decl), checked, paramTypes[i], i+1)
		}
		out[i] = checked
	}
	return out
}

// checkIndirectCallArgs checks the arguments of a call through a *value* of a
// callable type against that type's parameter list: a closure or
// function-pointer local (`let f = |x: i64| println(x); f("hi")`) and any other
// expression whose type is `fn(..) -> ..`, a closure, or an `Fn`-trait object.
//
// Such a call reaches neither bindCallArgs nor checkArgs - the callee is not a
// declared function - so before this helper the arguments were lowered with no
// expectation installed and were never compared with the callable's parameters:
// `let f = |x: i64| println(x); f("hi")` type-checked (rc=0) and printed the
// `&str`'s pointer bits (94917825777671), and a fn-typed local whose body
// returned its parameter failed in llc (`'%tmp.5' defined with type 'i64' but
// expected 'i32'`) instead of at check time. `params` is the callee type's
// parameter list (Type.Params); it may be nil or shorter than the argument list
// when the callable type carries no parameter information, in which case the
// arguments are checked exactly as before.
//
// `calleeName` names the callable in the diagnostic (the local's name, or a
// placeholder for a computed callee).
func (c *checker) checkIndirectCallArgs(calleeName string, rawArgs []ast.Expr, params []*Type) []Expr {
	out := make([]Expr, len(rawArgs))
	for i, a := range rawArgs {
		var pt *Type
		if i < len(params) {
			pt = params[i]
		}
		// Mirror checkArgs: propagate a callable parameter's own parameter
		// types so an unannotated closure argument can be inferred from
		// context, then coerce and compare against the parameter type.
		var checked Expr
		if pt != nil {
			checked = c.checkExprAs(a, pt, callableParams(pt))
			checked = c.tryCoerce(checked, pt)
		} else {
			checked = c.checkExpr(a)
		}
		// A value the coercion could not make usable at the parameter type is a
		// type error; report it here rather than letting the backend store it in
		// the wrong LLVM type.
		c.checkArgValue(calleeName, checked, pt, i+1)
		out[i] = checked
	}
	return out
}

// calleeNameOf renders a name for an indirect callee expression, for use in an
// argument-mismatch diagnostic. A plain identifier or a field access names the
// value; anything else (a call result, an index, ...) has no natural name and
// gets a placeholder.
func calleeNameOf(e ast.Expr) string {
	switch v := e.(type) {
	case *ast.Ident:
		if len(v.Path) > 0 {
			return v.Path[len(v.Path)-1]
		}
	case *ast.FieldExpr:
		return v.Field
	}
	return "<function value>"
}

// checkArgValue checks one call argument against the parameter type it was
// lowered at and reports a disagreement.
//
// Arguments used to be typed *at* the parameter type and then stored without
// any comparison with it, so `fn f(x: i64) { println(x) }` accepted `f("hi")`
// and printed the string's pointer bits (100224092274695) instead of failing to
// type-check, and a value of any unrelated scalar type was accepted in any
// argument position just as silently (`fn f(x: f64)` called as `f(3)` printed
// `0`).
//
// Everything that already denotes a supported conversion stays accepted:
//   - assignability, which covers integer widening, concrete -> dyn Trait,
//     closure -> fn, and the Result/Option slot rebuilds;
//   - payloadConvertible, the struct/enum payload conversion;
//   - a *literal* that does not fit the parameter is left to checkIntLitFits
//     (run by tryCoerce), which names the value and the type precisely - the
//     generic message would only repeat it;
//   - an integer of a different width or signedness is deliberately not an
//     error, exactly as at the return boundary and in array elements (see
//     checkDeclaredReturn): that mix has an ordinary meaning in this language
//     and the backend converts it at the store, so `g(n)` for `n: usize` and a
//     parameter declared `i32` keeps working.
//
// One case is deliberately left alone, because the checker's own type for the
// argument does not describe the value that is actually passed:
//
//   - A unit parameter. A parameter declared `Self` resolves to unit when the
//     declaration is checked outside its own impl context - a derived method's
//     `other: Self` (pkg/meta/derive.go) or the monomorphized `Self` slot of a
//     generic method, which is only substituted while the body is checked.
//     There is nothing to compare against, so no comparison is made.
//
// A composite *argument* for a *scalar* parameter is compared, because the two
// sides cannot agree: a scalar parameter's LLVM representation is fully
// determined by its type, so there is no conversion for the emitter to apply and
// the store just reads the aggregate's first word - `struct P { a: i32, b: i32 }`
// passed to `fn f(x: i64)` printed `7` (field `b` dropped) and `[1, 2, 3]`
// printed `1`, both accepted at check time. Every supported conversion is still
// consulted first, so `assignable` (closure -> fn, concrete -> `dyn Trait`,
// `Never`) and the literal-fit check keep working.
//
// A composite *argument* for a *composite* parameter is compared as well, by
// compositeArgCompatible below. That half of the check used to be skipped
// entirely (every composite parameter was exempt), so a value of one aggregate
// type was accepted at a parameter of another and the emitter - which passes an
// aggregate argument through unchanged - stored it as-is and the callee read the
// wrong fields: `struct A { x: i32 }` + `struct B { y: i32 }` accepted
// `take(B { y: 10 })` at `fn take(a: A) -> i32 { return a.x }` and printed `10`,
// a `(i32, i32)` argument was accepted at a `(i64, i64)` parameter, `[1, 2]` was
// accepted at a `fn take(a: A)` parameter, and `&b` (a `&B`) was accepted at a
// `&A` parameter. Every supported conversion is consulted first, so `&str` ->
// `String`, concrete -> `dyn Trait`, `&[T; N]`/`&Vec[T]` -> `&[T]`, closure ->
// `fn`, the Result/Option slot rebuilds and the integer leniency keep working.
//
// A generic slot (`T`) is skipped for the same reason the coercion loops skip
// it: the argument's own type is not what that parameter denotes, and the
// monomorphized body re-checks the call with concrete types.
//
// It is reached from both argument paths: bindCallArgs (the ordinary one, taken
// whenever the call site has arguments and resolves each parameter type before
// lowering the argument at it) and checkArgs (the fallback for a call whose
// argument list carries no raw source form). `callee` names the function in the
// diagnostic and `pos` is the 1-based argument position.
func (c *checker) checkArgValue(callee string, arg Expr, pt *Type, pos int) {
	if arg == nil || pt == nil {
		return
	}
	at := arg.Type()
	if at == nil || at.Kind == TypeTypeParam || pt.Kind == TypeTypeParam || pt.Kind == TypeFuture {
		return
	}
	if pt.Kind == TypeUnit || at.Kind == TypeUnit {
		return
	}
	if !scalarArgType(pt) {
		// A composite *parameter* is an aggregate whose representation is fully
		// determined by its type, exactly like a scalar: the emitter passes the
		// argument through unchanged, so the two types have to agree. Compare
		// them structurally (see compositeArgCompatible).
		if c.compositeArgCompatible(at, pt) {
			return
		}
		if c.byteStringAsText(arg, pt, arg.Span()) {
			return
		}
		c.bag.Error(diagnostics.ECall112, arg.Span(), "type mismatch in call to `%s`: argument %d has type %s, but the parameter has type %s",
			callee, pos, at, pt)
		return
	}
	switch {
	case c.assignable(at, pt):
		return
	case c.payloadConvertible(at, pt):
		return
	case bothIntegerLike(at, pt):
		return
	case c.intLitDoesNotFit(arg, pt):
		return
	}
	// A byte string passed where the parameter is text says what it is rather
	// than naming the two types (PRD p3-06 section 12).
	if c.byteStringAsText(arg, pt, arg.Span()) {
		return
	}
	c.bag.Error(diagnostics.ECall112, arg.Span(), "type mismatch in call to `%s`: argument %d has type %s, but the parameter has type %s",
		callee, pos, at, pt)
}

// checkMethodArgs checks the arguments of a built-in method whose parameter
// types are fixed by the receiver (`HashMap.insert`, `HashMap.get`,
// `Set.contains`, ...). `params` lists those parameter types in order; an
// argument beyond the list is left as checked.
//
// It does what a declared signature would do: the same coercions checkArgs
// applies for a real declaration (so a `&str` literal key becomes the owned
// `String` that a `HashMap[String, V]` bucket slot holds) and the same
// E-CALL-112 mismatch when the argument cannot be converted at all. The
// emitter stores the argument into a slot of the declared type, so a value of
// another type is not convertible by construction - it used to be passed
// through and produced invalid IR instead of a diagnostic.
func (c *checker) checkMethodArgs(callee string, args []ast.Expr, params ...*Type) []Expr {
	out := c.checkArgs(args, nil)
	for i := range out {
		if i >= len(params) || params[i] == nil {
			continue
		}
		out[i] = c.tryCoerce(out[i], params[i])
		c.checkArgValue(callee, out[i], params[i], i+1)
	}
	return out
}

// compositeArgCompatible reports whether an argument of type `at` can be passed
// at a *composite* parameter of type `pt`.
//
// The parameter and the argument are compared structurally, one slot at a time,
// because the emitter passes an aggregate argument through unchanged: there is
// no conversion that would rebuild a struct, a tuple or a fixed-length array at
// the callee's declared type, so a value of a different aggregate type is
// stored as-is and the callee reads whatever field happens to sit at the same
// offset. Before this predicate existed every composite parameter was exempt, so
// `struct A { x: i32 }` + `struct B { y: i32 }` accepted `take(B { y: 10 })` at
// `fn take(a: A) -> i32 { return a.x }` and printed `10` (B's field read as A's),
// `fn take(t: (i64, i64))` accepted `take((1, 2))` (an i32 tuple), `fn take(a: A)`
// accepted `take([1, 2])`, `fn take(a: [i32; 3])` accepted `take([1, 2])` and
// read past the argument's end, and `fn take(a: &A)` accepted `take(&b)` for a
// `b: B` and read B's memory as an A.
//
// Accepted, in order:
//
//   - the identical type, and every conversion the language already supports,
//     consulted first through `assignable` (identical nominal types, integer
//     widening, concrete -> `dyn Trait`, closure -> `fn`,
//     `&[T; N]`/`&Vec[T]` -> `&[T]`) and `payloadConvertible` (`&str` <->
//     `String`, the Result/Option slot rebuilds);
//   - a generic slot (`T`) or a unit slot on either side, which denotes no
//     concrete type: the monomorphized body re-checks the call with concrete
//     types, and an unresolved constructor leaves unit behind its payload
//     (`Ok(0)` is `Result<i32, ()>` while the parameter is
//     `Result<i64, String>`), which the emitter rebuilds;
//   - a callable or trait-object slot, which `assignable` has already compared
//     (closure -> `fn`, concrete -> `dyn Trait`, `dyn Sub` -> `dyn Super`) and
//     which is deliberately left as lenient as it was before composites were
//     compared;
//   - two slots of the same container kind, compared element-wise: Result,
//     Option, Vec, slice, HashMap, Set, tuple (same arity), reference/pointer
//     (same pointee) and array (same element type *and* the same length).
//
// A reference is a bare pointer, so its pointee has to agree; `assignable` on
// its own cannot decide that, because it treats any two references as
// compatible (neither has a named back-reference).
//
// Two integer-like slots, by contrast, have to have the *same* representation:
// the integer leniency (a width or signedness difference converted at the
// store) applies between two scalar arguments, but an aggregate argument is
// passed through unchanged, so an `i32` element is not an `i64` element. That
// is what makes `fn take(t: (i64, i64))` reject `take((1, 2))` instead of
// reading the i32 pair as two i64s. The char/i32 pair shares one
// representation, exactly as it does in `isCharI32Identity`, so it stays
// accepted.
//
// Anything else - two different structs, two different enums, a tuple of
// another arity, an array of another length, an array at a struct parameter, a
// reference at a non-reference parameter - is a genuine mismatch and is
// reported by checkArgValue with the argument's source span.
func (c *checker) compositeArgCompatible(at, pt *Type) bool {
	if at == nil || pt == nil {
		return true
	}
	at = c.aliasExpandingType(at)
	pt = c.aliasExpandingType(pt)
	if at == pt {
		return true
	}
	// A reference is passed through as a pointer, so compare the pointees.
	// This has to happen before `assignable`, which accepts any two references
	// (`&A` at a `&B` parameter used to read B's memory as an A).
	if at.Kind == TypeRef && pt.Kind == TypeRef {
		return c.compositeArgCompatible(at.Elem, pt.Elem)
	}
	if at.Kind == TypePtr && pt.Kind == TypePtr {
		return c.compositeArgCompatible(at.Elem, pt.Elem)
	}
	// An element slot of an aggregate that is passed through unchanged has to
	// have the same representation. (At the top level both sides cannot be
	// integer-like: a scalar parameter takes the scalar path in checkArgValue.)
	if intLikeType(at) && intLikeType(pt) {
		return at.Kind == pt.Kind || isCharI32Identity(at, pt)
	}
	// The length of a fixed-size array is part of its value, and `assignable`
	// compares only the element type, so `[1, 2]` was accepted at a
	// `[i32; 3]` parameter and the third slot was read from the stack.
	// A parameter whose length is still unresolved (Len < 0) is a const
	// generic that inference has not bound yet, so its length cannot be
	// compared at this point: `fn dot[const N: usize](a: [f64; N], ...)`
	// resolves to `[f64; -1]` before the call is instantiated. Treat the
	// unknown length as a wildcard here; the instantiated signature is
	// compared again, with both lengths known, by the caller.
	if at.Kind == TypeArray && pt.Kind == TypeArray && pt.Len >= 0 && at.Len != pt.Len {
		return false
	}
	if c.assignable(at, pt) || c.payloadConvertible(at, pt) {
		return true
	}
	if at.Kind == TypeTypeParam || pt.Kind == TypeTypeParam {
		return true
	}
	if at.Kind == TypeUnit || pt.Kind == TypeUnit {
		return true
	}
	switch at.Kind {
	case TypeFn, TypeClosure, TypeTraitObj, TypeFuture, TypeNever:
		return true
	}
	if at.Kind != pt.Kind {
		return false
	}
	switch at.Kind {
	case TypeResult:
		return c.payloadSlotCompatible(at.Elem, pt.Elem) &&
			c.payloadSlotCompatible(at.Output, pt.Output)
	case TypeOption:
		return c.payloadSlotCompatible(at.Elem, pt.Elem)
	case TypeArray:
		// The length is part of the value: `[1, 2]` at a `[i32; 3]` parameter
		// left the third slot uninitialised and the callee read the stack.
		if at.Len != pt.Len {
			return false
		}
		return c.compositeArgCompatible(at.Elem, pt.Elem)
	case TypeTuple:
		if len(at.Fields) != len(pt.Fields) {
			return false
		}
		for i := range at.Fields {
			if !c.compositeArgCompatible(at.Fields[i].Type, pt.Fields[i].Type) {
				return false
			}
		}
		return true
	case TypeVec, TypeSlice:
		return c.compositeArgCompatible(at.Elem, pt.Elem)
	case TypeHashMap, TypeSet:
		return c.compositeArgCompatible(at.Elem, pt.Elem) &&
			c.compositeArgCompatible(at.Output, pt.Output)
	}
	// Structs and enums: a matching nominal type was accepted by `assignable`
	// above, so two different ones are a real mismatch.
	return false
}

// payloadSlotCompatible compares one payload slot of a Result or an Option
// against the parameter's.
//
// Result and Option are the one composite the emitter can rebuild for a
// parameter type (`IsResultOkRebuild`, `IsResultErrRebuild`,
// `IsOptionSomeRebuild`), and their payload slots are exactly where the
// checker's leniency is documented: `Ok(0)` is typed `Result<i32, ()>` because
// the constructor cannot resolve its error slot, while the parameter is
// `Result<i64, String>` - and that program has always compiled and run. The
// integer leniency therefore applies to a payload slot exactly as it does
// between two scalar arguments, on top of every ordinary rule.
func (c *checker) payloadSlotCompatible(at, pt *Type) bool {
	if c.compositeArgCompatible(at, pt) {
		return true
	}
	return bothIntegerLike(at, pt)
}

// intLikeType reports whether a type is one of the integer-like scalars that
// share the iN representation family (the integer types and `char`), which is
// the set the language's numeric promotion and the `char`/i32 identity rule are
// defined over.
func intLikeType(t *Type) bool {
	return t != nil && (t.IsInteger() || t.Kind == TypeChar)
}

// scalarArgType reports whether a type's LLVM representation is completely
// determined by the type itself, which is what makes comparing an argument
// against a parameter type meaningful. It gates the *parameter* side of the
// comparison in checkArgValue: every other parameter kind is an aggregate the
// emitter builds at the callee's declared type, or a placeholder (`T`, `Self`
// outside its impl, the unit slot an enum constructor leaves unresolved).
func scalarArgType(t *Type) bool {
	if t == nil {
		return false
	}
	switch t.Kind {
	case TypeBool,
		TypeI8, TypeI16, TypeI32, TypeI64, TypeISize,
		TypeU8, TypeU16, TypeU32, TypeU64, TypeUSize,
		TypeF16, TypeF32, TypeF64, TypeF128,
		TypeChar, TypeStrRef, TypeString:
		return true
	}
	return false
}

// declName returns the name of a function or method declaration for use in a
// diagnostic, or a placeholder when there is none.
func declName(decl *ast.FnDecl) string {
	if decl == nil || decl.Name == "" {
		return "<anonymous>"
	}
	return decl.Name
}

// paramTypesOf returns the resolved, already-substituted parameter types of an
// instantiated function, in declaration order and without the receiver. It is
// what a call's arguments must be checked against once the callee has been
// monomorphized: the declaration's own type expressions still mention the
// generic parameters, and resolving those again picks up whoever else binds the
// same name.
func paramTypesOf(fn *Function) []*Type {
	if fn == nil {
		return nil
	}
	out := make([]*Type, len(fn.Params))
	for i, p := range fn.Params {
		if p != nil {
			out[i] = p.Type
		}
	}
	return out
}

// receiverArgFor builds the HIR receiver expression a resolved method call must
// pass, given the method's declared receiver kind.
//
// The receiver has already been dereferenced for *lookup* (see derefReceiver in
// checkMethodCall), so the value it denotes is the owner type - while a method
// that declares `&self` or `&mut self` expects the *address* of that owner.
// Both directions are spelled here as ordinary RefExpr/DerefExpr nodes, so a
// call through an auto-reference is lowered exactly like the hand-written
// `(&s).get()` or `(*r).get()`, so the two spellings lower identically:
//
//   - a reference receiver for a method that wants a value is dereferenced;
//   - a method that wants a reference gets the address taken.
//
// Before this, the emitter always passed the receiver by value while the
// callee's signature - built from the declared receiver type - took a pointer,
// so `fn get(&self) -> i32 { return self.v }` type-checked and then died with
// SIGSEGV: the call put the field's *value* in the argument register and the
// callee dereferenced it. The two halves were each right; only the reference
// that joins them was missing.
func (c *checker) receiverArgFor(recv Expr, declared *LocalVar) Expr {
	if recv == nil || recv.Type() == nil || declared == nil || declared.Type == nil {
		// Nothing is known about the declared receiver (a declaration stub, or
		// a body the checker has already reported on), so the receiver is
		// passed as written rather than given a shape it may not have.
		return recv
	}
	wantRef := declared.Type.Kind == TypeRef
	haveRef := recv.Type().Kind == TypeRef
	switch {
	case wantRef && !haveRef:
		return &RefExpr{
			SpanV:     recv.Span(),
			Inner:     recv,
			IsMut:     declared.Type.IsMut,
			IsAutoRef: true,
			Ty: &Type{
				Kind:  TypeRef,
				Elem:  recv.Type(),
				IsMut: declared.Type.IsMut,
				Size:  8,
				Align: 8,
			},
		}
	case !wantRef && haveRef:
		return &DerefExpr{SpanV: recv.Span(), Inner: recv, Ty: recv.Type().Elem}
	}
	return recv
}

func (c *checker) checkMethodCall(v *ast.MethodCallExpr) Expr {
	// `Type.member()` is not a method call: a type name is not a value, so the
	// member is an associated function and is reached with `::`. Reported here,
	// before the receiver is checked, so the reader gets the rule instead of
	// `undefined name Vec` plus `unknown method new on type ?`.
	if id, ok := c.typeNameInValuePosition(v.Recv); ok {
		name := strings.Join(id.Path, "::")
		c.bag.Error(diagnostics.EType046, id.S,
			"%s is a type, not a value: %s.%s is not a method call - an associated item is reached with `::`, so write %s::%s",
			name, name, v.Method, name, v.Method)
		return &MethodCallExpr{SpanV: v.S, Recv: &UnitLit{SpanV: id.S}, Method: nil, Ty: c.prog.Types.Unit}
	}
	recvWritten := c.checkExpr(v.Recv)
	recv := recvWritten
	// Method lookup follows a reference receiver, the way struct-field,
	// tuple-field and index receivers already do (see derefReceiver): `r.get()`
	// on a `&S` finds `S::get`, and `s.area()` on a `&dyn Shape` parameter
	// finds the trait method - the spelling PRD p1-08 section 7 writes, which
	// used to be rejected as `unknown method area on type &dyn Shape` because
	// the lookups below matched the receiver's type literally. The inserted
	// DerefExpr is exactly the node the explicit `(*r).get()` spelling names,
	// so the checker and the emitter both see the shape a hand-written
	// dereference would produce.
	recv = c.derefReceiver(recv)
	// Trait object dispatch: if the receiver is a dyn Trait, look up the
	// method in the trait's method list and mark it for vtable dispatch.
	if recv.Type() != nil && recv.Type().Kind == TypeTraitObj && recv.Type().Trait != nil {
		trait := recv.Type().Trait
		for _, tm := range trait.Methods {
			if tm.Name == v.Method {
				// Find an actual impl method with this name. The vtable dispatch
				// uses the trait method's index, not the impl method's, so any
				// implementor supplies the same signature; what is needed here are
				// the resolved parameter and return types. The impl may be
				// declared in another module (the trait is imported and the
				// dispatch site is in the importing module), so this is a
				// program-wide lookup.
				implMethod := c.traitImplMethod(trait, v.Method)
				if implMethod == nil {
					// No impl in the program (e.g. an abstract trait with no
					// implementor): fall back to the declaration stub, whose
					// index still identifies the vtable slot.
					implMethod = tm
				}
				params := nonSelfParams(implMethod.Decl)
				args := c.callArgList(v.RawArgs, v.Args, params, nil, implMethod.Decl, v.S, v.Method)
				return &MethodCallExpr{
					SpanV:       v.S,
					Recv:        recv,
					Method:      implMethod,
					Args:        args,
					Ty:          implMethod.RetType,
					IsBuiltin:   true,
					BuiltinName: "__vtable_dispatch",
				}
			}
		}
		c.bag.Error(diagnostics.ECall105, v.S, "trait %s has no method %s", trait.Name, v.Method)
		return &MethodCallExpr{SpanV: v.S, Recv: recv, Ty: c.prog.Types.Unit}
	}
	// Look up method on receiver's type
	if recv.Type() != nil && recv.Type().Named != nil {
		owner := recv.Type().Named
		for _, m := range owner.Methods {
			if m.Name == v.Method {
				c.validateParamDefaults(m, m.Decl)
				// If the method is generic, monomorphize it based on the
				// receiver's concrete type args.
				if m.IsGeneric {
					spec := c.monomorphizeMethodForRecv(m, recv.Type())
					if spec != nil {
						params := nonSelfParams(spec.Decl)
						args := c.callArgList(v.RawArgs, v.Args, params, nil, spec.Decl, v.S, v.Method)
						return &MethodCallExpr{SpanV: v.S, Recv: c.receiverArgFor(recv, spec.Receiver), Method: spec, Args: args, Ty: spec.RetType}
					}
				}
				params := nonSelfParams(m.Decl)
				args := c.callArgList(v.RawArgs, v.Args, params, nil, m.Decl, v.S, v.Method)
				return &MethodCallExpr{SpanV: v.S, Recv: c.receiverArgFor(recv, m.Receiver), Method: m, Args: args, Ty: m.RetType}
			}
		}
	}
	// Built-in methods for String
	if recv.Type() != nil && (recv.Type().Kind == TypeString || recv.Type().Kind == TypeStrRef) {
		switch v.Method {
		case "push_str":
			args := c.checkArgs(v.Args, nil)
			return &MethodCallExpr{SpanV: v.S, Recv: recv, Method: nil, Args: args, Ty: c.prog.Types.Unit, IsBuiltin: true, BuiltinName: "string_push_str"}
		case "len":
			return &MethodCallExpr{SpanV: v.S, Recv: recv, Method: nil, Args: nil, Ty: c.prog.Types.USize, IsBuiltin: true, BuiltinName: "string_len"}
		case "is_empty":
			return &MethodCallExpr{SpanV: v.S, Recv: recv, Method: nil, Args: nil, Ty: c.prog.Types.Bool, IsBuiltin: true, BuiltinName: "string_is_empty"}
		case "startswith":
			args := c.checkArgs(v.Args, nil)
			return &MethodCallExpr{SpanV: v.S, Recv: recv, Method: nil, Args: args, Ty: c.prog.Types.Bool, IsBuiltin: true, BuiltinName: "string_starts_with"}
		case "endswith":
			args := c.checkArgs(v.Args, nil)
			return &MethodCallExpr{SpanV: v.S, Recv: recv, Method: nil, Args: args, Ty: c.prog.Types.Bool, IsBuiltin: true, BuiltinName: "string_ends_with"}
		case "contains":
			args := c.checkArgs(v.Args, nil)
			return &MethodCallExpr{SpanV: v.S, Recv: recv, Method: nil, Args: args, Ty: c.prog.Types.Bool, IsBuiltin: true, BuiltinName: "string_contains"}
		case "find":
			args := c.checkArgs(v.Args, nil)
			return &MethodCallExpr{SpanV: v.S, Recv: recv, Method: nil, Args: args, Ty: c.prog.Types.I64, IsBuiltin: true, BuiltinName: "string_find"}
		case "trim":
			return &MethodCallExpr{SpanV: v.S, Recv: recv, Method: nil, Args: nil, Ty: c.prog.Types.String, IsBuiltin: true, BuiltinName: "string_trim"}
		case "trim_start":
			return &MethodCallExpr{SpanV: v.S, Recv: recv, Method: nil, Args: nil, Ty: c.prog.Types.String, IsBuiltin: true, BuiltinName: "string_trim_start"}
		case "trim_end":
			return &MethodCallExpr{SpanV: v.S, Recv: recv, Method: nil, Args: nil, Ty: c.prog.Types.String, IsBuiltin: true, BuiltinName: "string_trim_end"}
		case "to_lower":
			return &MethodCallExpr{SpanV: v.S, Recv: recv, Method: nil, Args: nil, Ty: c.prog.Types.String, IsBuiltin: true, BuiltinName: "string_to_lower"}
		case "to_upper":
			return &MethodCallExpr{SpanV: v.S, Recv: recv, Method: nil, Args: nil, Ty: c.prog.Types.String, IsBuiltin: true, BuiltinName: "string_to_upper"}
		case "replace":
			args := c.checkArgs(v.Args, nil)
			return &MethodCallExpr{SpanV: v.S, Recv: recv, Method: nil, Args: args, Ty: c.prog.Types.String, IsBuiltin: true, BuiltinName: "string_replace"}
		case "repeat":
			args := c.checkArgs(v.Args, nil)
			return &MethodCallExpr{SpanV: v.S, Recv: recv, Method: nil, Args: args, Ty: c.prog.Types.String, IsBuiltin: true, BuiltinName: "string_repeat"}
		case "split":
			args := c.checkArgs(v.Args, nil)
			return &MethodCallExpr{SpanV: v.S, Recv: recv, Method: nil, Args: args, Ty: c.prog.Types.makeVec(c.prog.Types.Str), IsBuiltin: true, BuiltinName: "string_split"}
		case "eq":
			args := c.checkArgs(v.Args, nil)
			return &MethodCallExpr{SpanV: v.S, Recv: recv, Method: nil, Args: args, Ty: c.prog.Types.Bool, IsBuiltin: true, BuiltinName: "string_eq"}
		case "byte_at":
			args := c.checkArgs(v.Args, nil)
			return &MethodCallExpr{SpanV: v.S, Recv: recv, Method: nil, Args: args, Ty: c.prog.Types.U8, IsBuiltin: true, BuiltinName: "string_byte_at"}
		case "len_bytes":
			return &MethodCallExpr{SpanV: v.S, Recv: recv, Method: nil, Args: nil, Ty: c.prog.Types.I64, IsBuiltin: true, BuiltinName: "string_len_bytes"}
		case "as_bytes":
			return &MethodCallExpr{SpanV: v.S, Recv: recv, Method: nil, Args: nil, Ty: c.prog.Types.Str, IsBuiltin: true, BuiltinName: "string_as_bytes"}
		case "is_ascii":
			return &MethodCallExpr{SpanV: v.S, Recv: recv, Method: nil, Args: nil, Ty: c.prog.Types.Bool, IsBuiltin: true, BuiltinName: "string_is_ascii"}
		case "bytes_eq":
			args := c.checkArgs(v.Args, nil)
			return &MethodCallExpr{SpanV: v.S, Recv: recv, Method: nil, Args: args, Ty: c.prog.Types.Bool, IsBuiltin: true, BuiltinName: "string_bytes_eq"}
		case "find_byte":
			args := c.checkArgs(v.Args, nil)
			return &MethodCallExpr{SpanV: v.S, Recv: recv, Method: nil, Args: args, Ty: c.prog.Types.I64, IsBuiltin: true, BuiltinName: "string_find_byte"}
		case "count_byte":
			args := c.checkArgs(v.Args, nil)
			return &MethodCallExpr{SpanV: v.S, Recv: recv, Method: nil, Args: args, Ty: c.prog.Types.I64, IsBuiltin: true, BuiltinName: "string_count_byte"}
		case "is_valid_utf8":
			// text.is_valid_utf8() -> bool
			// Validates the bytes of the string according to RFC 3629.
			// For a value already typed String/&str this is normally
			// true, but the API is provided so users can validate
			// bytes obtained from external sources and stored as &str.
			return &MethodCallExpr{SpanV: v.S, Recv: recv, Method: nil, Args: nil, Ty: c.prog.Types.Bool, IsBuiltin: true, BuiltinName: "string_is_valid_utf8"}
		case "chars":
			// text.chars() -> &str (identity view, used as the
			// iterable form of `text` in `for ch in text.chars()`).
			// Kova's for-loop over a &str/String performs UTF-8
			// scalar-value iteration (see emitter_statements.go).
			// Returning the receiver itself preserves ownership
			// and avoids an allocation.
			return &MethodCallExpr{SpanV: v.S, Recv: recv, Method: nil, Args: nil, Ty: recv.Type(), IsBuiltin: true, BuiltinName: "string_chars"}
		case "concat":
			args := c.checkArgs(v.Args, nil)
			return &MethodCallExpr{SpanV: v.S, Recv: recv, Method: nil, Args: args, Ty: c.prog.Types.String, IsBuiltin: true, BuiltinName: "string_concat"}
		case "strip_prefix":
			args := c.checkArgs(v.Args, nil)
			return &MethodCallExpr{SpanV: v.S, Recv: recv, Method: nil, Args: args, Ty: c.prog.Types.String, IsBuiltin: true, BuiltinName: "string_strip_prefix"}
		case "strip_suffix":
			args := c.checkArgs(v.Args, nil)
			return &MethodCallExpr{SpanV: v.S, Recv: recv, Method: nil, Args: args, Ty: c.prog.Types.String, IsBuiltin: true, BuiltinName: "string_strip_suffix"}
		}
	}
	// Built-in methods for Option<T>
	if recv.Type() != nil && recv.Type().IsOption() {
		switch v.Method {
		case "unwrap":
			return &MethodCallExpr{SpanV: v.S, Recv: recv, Method: nil, Args: nil, Ty: recv.Type().Elem, IsBuiltin: true, BuiltinName: "option_unwrap"}
		case "is_some":
			return &MethodCallExpr{SpanV: v.S, Recv: recv, Method: nil, Args: nil, Ty: c.prog.Types.Bool, IsBuiltin: true, BuiltinName: "option_is_some"}
		case "is_none":
			return &MethodCallExpr{SpanV: v.S, Recv: recv, Method: nil, Args: nil, Ty: c.prog.Types.Bool, IsBuiltin: true, BuiltinName: "option_is_none"}
		case "unwrap_or":
			// opt.unwrap_or(default: T) -> T
			if len(v.Args) != 1 {
				c.bag.Error(diagnostics.ECall019, v.S, "Option.unwrap_or expects 1 argument (default value)")
				return &MethodCallExpr{SpanV: v.S, Recv: recv, Ty: recv.Type().Elem}
			}
			args := c.checkArgs(v.Args, nil)
			// Validate that the default matches T.
			if args[0].Type() != nil && !c.typesCompatible(args[0].Type(), recv.Type().Elem) {
				c.bag.Error(diagnostics.ECall018, v.S, "Option.unwrap_or default type %s does not match element type %s",
					args[0].Type(), recv.Type().Elem)
			}
			return &MethodCallExpr{SpanV: v.S, Recv: recv, Method: nil, Args: args,
				Ty: recv.Type().Elem, IsBuiltin: true, BuiltinName: "option_unwrap_or"}
		case "unwrap_or_else":
			// opt.unwrap_or_else(fn() -> T) -> T
			// The closure must take no params and return T.
			if len(v.Args) != 1 {
				c.bag.Error(diagnostics.ECall022, v.S, "Option.unwrap_or_else expects 1 argument (a closure)")
				return &MethodCallExpr{SpanV: v.S, Recv: recv, Ty: recv.Type().Elem}
			}
			expected := []*Type{} // no params
			arg := c.checkExprWithExpected(v.Args[0], expected)
			argTy := arg.Type()
			if argTy == nil || (argTy.Kind != TypeFn && argTy.Kind != TypeClosure) || len(argTy.Params) != 0 {
				c.bag.Error(diagnostics.ECall020, v.S, "Option.unwrap_or_else closure must take no parameters")
			} else if !c.typesCompatible(argTy.Ret, recv.Type().Elem) {
				c.bag.Error(diagnostics.ECall021, v.S, "Option.unwrap_or_else closure return type %s does not match element type %s",
					argTy.Ret, recv.Type().Elem)
			}
			return &MethodCallExpr{SpanV: v.S, Recv: recv, Method: nil, Args: []Expr{arg},
				Ty: recv.Type().Elem, IsBuiltin: true, BuiltinName: "option_unwrap_or_else"}
		case "expect":
			// opt.expect(msg: &str) -> T: panics with msg if None.
			if len(v.Args) != 1 {
				c.bag.Error(diagnostics.ECall011, v.S, "Option.expect expects 1 argument (a message string)")
				return &MethodCallExpr{SpanV: v.S, Recv: recv, Ty: recv.Type().Elem}
			}
			args := c.checkArgs(v.Args, nil)
			return &MethodCallExpr{SpanV: v.S, Recv: recv, Method: nil, Args: args,
				Ty: recv.Type().Elem, IsBuiltin: true, BuiltinName: "option_expect"}
		case "map":
			// opt.map(fn(T) -> U) -> Option<U>
			if len(v.Args) != 1 {
				c.bag.Error(diagnostics.ECall014, v.S, "Option.map expects 1 closure argument")
				return &MethodCallExpr{SpanV: v.S, Recv: recv, Ty: c.prog.Types.makeOption(c.prog.Types.Unit)}
			}
			elemTy := recv.Type().Elem
			expected := []*Type{elemTy}
			arg := c.checkExprWithExpected(v.Args[0], expected)
			argTy := arg.Type()
			if argTy == nil || (argTy.Kind != TypeFn && argTy.Kind != TypeClosure) || len(argTy.Params) != 1 {
				c.bag.Error(diagnostics.ECall012, v.S, "Option.map closure must take exactly one parameter")
				return &MethodCallExpr{SpanV: v.S, Recv: recv, Ty: c.prog.Types.makeOption(c.prog.Types.Unit)}
			}
			if !c.typesCompatible(argTy.Params[0], elemTy) {
				c.bag.Error(diagnostics.ECall013, v.S, "Option.map closure parameter type %s does not match element type %s",
					argTy.Params[0], elemTy)
			}
			outTy := argTy.Ret
			if outTy == nil {
				outTy = c.prog.Types.Unit
			}
			return &MethodCallExpr{SpanV: v.S, Recv: recv, Method: nil, Args: []Expr{arg},
				Ty: c.prog.Types.makeOption(outTy), IsBuiltin: true, BuiltinName: "option_map"}
		case "and_then":
			// opt.and_then(fn(T) -> Option<U>) -> Option<U>
			if len(v.Args) != 1 {
				c.bag.Error(diagnostics.ECall010, v.S, "Option.and_then expects 1 closure argument")
				return &MethodCallExpr{SpanV: v.S, Recv: recv, Ty: c.prog.Types.makeOption(c.prog.Types.Unit)}
			}
			elemTy := recv.Type().Elem
			expected := []*Type{elemTy}
			arg := c.checkExprWithExpected(v.Args[0], expected)
			argTy := arg.Type()
			if argTy == nil || (argTy.Kind != TypeFn && argTy.Kind != TypeClosure) || len(argTy.Params) != 1 {
				c.bag.Error(diagnostics.ECall008, v.S, "Option.and_then closure must take exactly one parameter")
				return &MethodCallExpr{SpanV: v.S, Recv: recv, Ty: c.prog.Types.makeOption(c.prog.Types.Unit)}
			}
			if !c.typesCompatible(argTy.Params[0], elemTy) {
				c.bag.Error(diagnostics.ECall009, v.S, "Option.and_then closure parameter type %s does not match element type %s",
					argTy.Params[0], elemTy)
			}
			if argTy.Ret == nil || !argTy.Ret.IsOption() {
				c.bag.Error(diagnostics.ECall007, v.S, "Option.and_then closure must return Option<U>")
				return &MethodCallExpr{SpanV: v.S, Recv: recv, Ty: c.prog.Types.makeOption(c.prog.Types.Unit)}
			}
			return &MethodCallExpr{SpanV: v.S, Recv: recv, Method: nil, Args: []Expr{arg},
				Ty: argTy.Ret, IsBuiltin: true, BuiltinName: "option_and_then"}
		case "or_else":
			// opt.or_else(fn() -> Option<T>) -> Option<T>
			if len(v.Args) != 1 {
				c.bag.Error(diagnostics.ECall017, v.S, "Option.or_else expects 1 closure argument")
				return &MethodCallExpr{SpanV: v.S, Recv: recv, Ty: recv.Type()}
			}
			expected := []*Type{}
			arg := c.checkExprWithExpected(v.Args[0], expected)
			argTy := arg.Type()
			if argTy == nil || (argTy.Kind != TypeFn && argTy.Kind != TypeClosure) || len(argTy.Params) != 0 {
				c.bag.Error(diagnostics.ECall015, v.S, "Option.or_else closure must take no parameters")
			} else if !c.typesCompatible(argTy.Ret, recv.Type()) {
				c.bag.Error(diagnostics.ECall016, v.S, "Option.or_else closure return type %s does not match Option type %s",
					argTy.Ret, recv.Type())
			}
			return &MethodCallExpr{SpanV: v.S, Recv: recv, Method: nil, Args: []Expr{arg},
				Ty: recv.Type(), IsBuiltin: true, BuiltinName: "option_or_else"}
		}
	}
	// Built-in methods for Result<T,E>
	if recv.Type() != nil && recv.Type().IsResult() {
		switch v.Method {
		case "unwrap":
			return &MethodCallExpr{SpanV: v.S, Recv: recv, Method: nil, Args: nil, Ty: recv.Type().Elem, IsBuiltin: true, BuiltinName: "result_unwrap"}
		case "is_ok":
			return &MethodCallExpr{SpanV: v.S, Recv: recv, Method: nil, Args: nil, Ty: c.prog.Types.Bool, IsBuiltin: true, BuiltinName: "result_is_ok"}
		case "is_err":
			return &MethodCallExpr{SpanV: v.S, Recv: recv, Method: nil, Args: nil, Ty: c.prog.Types.Bool, IsBuiltin: true, BuiltinName: "result_is_err"}
		case "unwrap_or":
			// res.unwrap_or(default: T) -> T
			if len(v.Args) != 1 {
				c.bag.Error(diagnostics.ECall047, v.S, "Result.unwrap_or expects 1 argument (default value)")
				return &MethodCallExpr{SpanV: v.S, Recv: recv, Ty: recv.Type().Elem}
			}
			args := c.checkArgs(v.Args, nil)
			if args[0].Type() != nil && !c.typesCompatible(args[0].Type(), recv.Type().Elem) {
				c.bag.Error(diagnostics.ECall046, v.S, "Result.unwrap_or default type %s does not match Ok type %s",
					args[0].Type(), recv.Type().Elem)
			}
			return &MethodCallExpr{SpanV: v.S, Recv: recv, Method: nil, Args: args,
				Ty: recv.Type().Elem, IsBuiltin: true, BuiltinName: "result_unwrap_or"}
		case "unwrap_or_else":
			// res.unwrap_or_else(fn(E) -> T) -> T
			if len(v.Args) != 1 {
				c.bag.Error(diagnostics.ECall051, v.S, "Result.unwrap_or_else expects 1 argument (a closure)")
				return &MethodCallExpr{SpanV: v.S, Recv: recv, Ty: recv.Type().Elem}
			}
			errTy := recv.Type().Output
			expected := []*Type{errTy}
			arg := c.checkExprWithExpected(v.Args[0], expected)
			argTy := arg.Type()
			if argTy == nil || (argTy.Kind != TypeFn && argTy.Kind != TypeClosure) || len(argTy.Params) != 1 {
				c.bag.Error(diagnostics.ECall048, v.S, "Result.unwrap_or_else closure must take exactly one parameter (the error)")
			} else if !c.typesCompatible(argTy.Params[0], errTy) {
				c.bag.Error(diagnostics.ECall049, v.S, "Result.unwrap_or_else closure parameter type %s does not match Err type %s",
					argTy.Params[0], errTy)
			} else if !c.typesCompatible(argTy.Ret, recv.Type().Elem) {
				c.bag.Error(diagnostics.ECall050, v.S, "Result.unwrap_or_else closure return type %s does not match Ok type %s",
					argTy.Ret, recv.Type().Elem)
			}
			return &MethodCallExpr{SpanV: v.S, Recv: recv, Method: nil, Args: []Expr{arg},
				Ty: recv.Type().Elem, IsBuiltin: true, BuiltinName: "result_unwrap_or_else"}
		case "expect":
			// res.expect(msg: &str) -> T: panics with msg if Err.
			if len(v.Args) != 1 {
				c.bag.Error(diagnostics.ECall028, v.S, "Result.expect expects 1 argument (a message string)")
				return &MethodCallExpr{SpanV: v.S, Recv: recv, Ty: recv.Type().Elem}
			}
			args := c.checkArgs(v.Args, nil)
			return &MethodCallExpr{SpanV: v.S, Recv: recv, Method: nil, Args: args,
				Ty: recv.Type().Elem, IsBuiltin: true, BuiltinName: "result_expect"}
		case "ok":
			// res.ok() -> Option<T>: Some(T) if Ok, None if Err.
			return &MethodCallExpr{SpanV: v.S, Recv: recv, Method: nil, Args: nil,
				Ty: c.prog.Types.makeOption(recv.Type().Elem), IsBuiltin: true, BuiltinName: "result_ok"}
		case "err":
			// res.err() -> Option<E>: Some(E) if Err, None if Ok.
			return &MethodCallExpr{SpanV: v.S, Recv: recv, Method: nil, Args: nil,
				Ty: c.prog.Types.makeOption(recv.Type().Output), IsBuiltin: true, BuiltinName: "result_err"}
		case "map":
			// res.map(fn(T) -> U) -> Result<U, E>
			if len(v.Args) != 1 {
				c.bag.Error(diagnostics.ECall037, v.S, "Result.map expects 1 closure argument")
				return &MethodCallExpr{SpanV: v.S, Recv: recv, Ty: c.prog.Types.makeResult(c.prog.Types.Unit, recv.Type().Output)}
			}
			okTy := recv.Type().Elem
			errTy := recv.Type().Output
			expected := []*Type{okTy}
			arg := c.checkExprWithExpected(v.Args[0], expected)
			argTy := arg.Type()
			if argTy == nil || (argTy.Kind != TypeFn && argTy.Kind != TypeClosure) || len(argTy.Params) != 1 {
				c.bag.Error(diagnostics.ECall035, v.S, "Result.map closure must take exactly one parameter")
				return &MethodCallExpr{SpanV: v.S, Recv: recv, Ty: c.prog.Types.makeResult(c.prog.Types.Unit, errTy)}
			}
			if !c.typesCompatible(argTy.Params[0], okTy) {
				c.bag.Error(diagnostics.ECall036, v.S, "Result.map closure parameter type %s does not match Ok type %s",
					argTy.Params[0], okTy)
			}
			outTy := argTy.Ret
			if outTy == nil {
				outTy = c.prog.Types.Unit
			}
			return &MethodCallExpr{SpanV: v.S, Recv: recv, Method: nil, Args: []Expr{arg},
				Ty: c.prog.Types.makeResult(outTy, errTy), IsBuiltin: true, BuiltinName: "result_map"}
		case "map_err":
			// res.map_err(fn(E) -> F) -> Result<T, F>
			if len(v.Args) != 1 {
				c.bag.Error(diagnostics.ECall040, v.S, "Result.map_err expects 1 closure argument")
				return &MethodCallExpr{SpanV: v.S, Recv: recv, Ty: c.prog.Types.makeResult(recv.Type().Elem, c.prog.Types.Unit)}
			}
			okTy := recv.Type().Elem
			errTy := recv.Type().Output
			expected := []*Type{errTy}
			arg := c.checkExprWithExpected(v.Args[0], expected)
			argTy := arg.Type()
			if argTy == nil || (argTy.Kind != TypeFn && argTy.Kind != TypeClosure) || len(argTy.Params) != 1 {
				c.bag.Error(diagnostics.ECall038, v.S, "Result.map_err closure must take exactly one parameter")
				return &MethodCallExpr{SpanV: v.S, Recv: recv, Ty: c.prog.Types.makeResult(okTy, c.prog.Types.Unit)}
			}
			if !c.typesCompatible(argTy.Params[0], errTy) {
				c.bag.Error(diagnostics.ECall039, v.S, "Result.map_err closure parameter type %s does not match Err type %s",
					argTy.Params[0], errTy)
			}
			outErrTy := argTy.Ret
			if outErrTy == nil {
				outErrTy = c.prog.Types.Unit
			}
			return &MethodCallExpr{SpanV: v.S, Recv: recv, Method: nil, Args: []Expr{arg},
				Ty: c.prog.Types.makeResult(okTy, outErrTy), IsBuiltin: true, BuiltinName: "result_map_err"}
		case "and_then":
			// res.and_then(fn(T) -> Result<U, E>) -> Result<U, E>
			if len(v.Args) != 1 {
				c.bag.Error(diagnostics.ECall027, v.S, "Result.and_then expects 1 closure argument")
				return &MethodCallExpr{SpanV: v.S, Recv: recv, Ty: c.prog.Types.makeResult(c.prog.Types.Unit, recv.Type().Output)}
			}
			okTy := recv.Type().Elem
			errTy := recv.Type().Output
			expected := []*Type{okTy}
			arg := c.checkExprWithExpected(v.Args[0], expected)
			argTy := arg.Type()
			if argTy == nil || (argTy.Kind != TypeFn && argTy.Kind != TypeClosure) || len(argTy.Params) != 1 {
				c.bag.Error(diagnostics.ECall025, v.S, "Result.and_then closure must take exactly one parameter")
				return &MethodCallExpr{SpanV: v.S, Recv: recv, Ty: c.prog.Types.makeResult(c.prog.Types.Unit, errTy)}
			}
			if !c.typesCompatible(argTy.Params[0], okTy) {
				c.bag.Error(diagnostics.ECall026, v.S, "Result.and_then closure parameter type %s does not match Ok type %s",
					argTy.Params[0], okTy)
			}
			if argTy.Ret == nil || !argTy.Ret.IsResult() {
				c.bag.Error(diagnostics.ECall024, v.S, "Result.and_then closure must return Result<U, E>")
				return &MethodCallExpr{SpanV: v.S, Recv: recv, Ty: c.prog.Types.makeResult(c.prog.Types.Unit, errTy)}
			}
			// The closure returns Result<U, E2>. E2 must be compatible with E.
			if !c.typesCompatible(argTy.Ret.Output, errTy) {
				c.bag.Error(diagnostics.ECall023, v.S, "Result.and_then closure error type %s does not match receiver error type %s",
					argTy.Ret.Output, errTy)
			}
			return &MethodCallExpr{SpanV: v.S, Recv: recv, Method: nil, Args: []Expr{arg},
				Ty: argTy.Ret, IsBuiltin: true, BuiltinName: "result_and_then"}
		case "or_else":
			// res.or_else(fn(E) -> Result<T, F>) -> Result<T, F>
			if len(v.Args) != 1 {
				c.bag.Error(diagnostics.ECall045, v.S, "Result.or_else expects 1 closure argument")
				return &MethodCallExpr{SpanV: v.S, Recv: recv, Ty: recv.Type()}
			}
			okTy := recv.Type().Elem
			errTy := recv.Type().Output
			expected := []*Type{errTy}
			arg := c.checkExprWithExpected(v.Args[0], expected)
			argTy := arg.Type()
			if argTy == nil || (argTy.Kind != TypeFn && argTy.Kind != TypeClosure) || len(argTy.Params) != 1 {
				c.bag.Error(diagnostics.ECall042, v.S, "Result.or_else closure must take exactly one parameter")
			} else if !c.typesCompatible(argTy.Params[0], errTy) {
				c.bag.Error(diagnostics.ECall044, v.S, "Result.or_else closure parameter type %s does not match Err type %s",
					argTy.Params[0], errTy)
			}
			if argTy.Ret == nil || !argTy.Ret.IsResult() {
				c.bag.Error(diagnostics.ECall041, v.S, "Result.or_else closure must return Result<T, F>")
				return &MethodCallExpr{SpanV: v.S, Recv: recv, Ty: recv.Type()}
			}
			// The closure returns Result<T2, F>. T2 must be compatible with T.
			if !c.typesCompatible(argTy.Ret.Elem, okTy) {
				c.bag.Error(diagnostics.ECall043, v.S, "Result.or_else closure ok type %s does not match receiver ok type %s",
					argTy.Ret.Elem, okTy)
			}
			return &MethodCallExpr{SpanV: v.S, Recv: recv, Method: nil, Args: []Expr{arg},
				Ty: argTy.Ret, IsBuiltin: true, BuiltinName: "result_or_else"}
		case "inspect":
			// res.inspect(fn(T) -> ()) -> Result<T, E>: calls fn on Ok, preserves original.
			if len(v.Args) != 1 {
				c.bag.Error(diagnostics.ECall031, v.S, "Result.inspect expects 1 closure argument")
				return &MethodCallExpr{SpanV: v.S, Recv: recv, Ty: recv.Type()}
			}
			okTy := recv.Type().Elem
			expected := []*Type{okTy}
			arg := c.checkExprWithExpected(v.Args[0], expected)
			argTy := arg.Type()
			if argTy == nil || (argTy.Kind != TypeFn && argTy.Kind != TypeClosure) || len(argTy.Params) != 1 {
				c.bag.Error(diagnostics.ECall029, v.S, "Result.inspect closure must take exactly one parameter")
			} else if !c.typesCompatible(argTy.Params[0], okTy) {
				c.bag.Error(diagnostics.ECall030, v.S, "Result.inspect closure parameter type %s does not match Ok type %s",
					argTy.Params[0], okTy)
			}
			return &MethodCallExpr{SpanV: v.S, Recv: recv, Method: nil, Args: []Expr{arg},
				Ty: recv.Type(), IsBuiltin: true, BuiltinName: "result_inspect"}
		case "inspect_err":
			// res.inspect_err(fn(E) -> ()) -> Result<T, E>: calls fn on Err, preserves original.
			if len(v.Args) != 1 {
				c.bag.Error(diagnostics.ECall034, v.S, "Result.inspect_err expects 1 closure argument")
				return &MethodCallExpr{SpanV: v.S, Recv: recv, Ty: recv.Type()}
			}
			errTy := recv.Type().Output
			expected := []*Type{errTy}
			arg := c.checkExprWithExpected(v.Args[0], expected)
			argTy := arg.Type()
			if argTy == nil || (argTy.Kind != TypeFn && argTy.Kind != TypeClosure) || len(argTy.Params) != 1 {
				c.bag.Error(diagnostics.ECall032, v.S, "Result.inspect_err closure must take exactly one parameter")
			} else if !c.typesCompatible(argTy.Params[0], errTy) {
				c.bag.Error(diagnostics.ECall033, v.S, "Result.inspect_err closure parameter type %s does not match Err type %s",
					argTy.Params[0], errTy)
			}
			return &MethodCallExpr{SpanV: v.S, Recv: recv, Method: nil, Args: []Expr{arg},
				Ty: recv.Type(), IsBuiltin: true, BuiltinName: "result_inspect_err"}
		}
	}
	// Built-in methods for Vec<T>
	if recv.Type() != nil && recv.Type().IsVec() {
		switch v.Method {
		case "push":
			// Coerce the argument to the element type. The element slot is
			// where the value is stored, so the conversion that turns a `&str`
			// into the owned `String` the container holds has to happen here:
			// without it `v.push("lit")` on a `Vec[String]` kept the two-word
			// `&str` view, the emitter stored it into the three-word element,
			// and llc rejected the module ("'%sval2.12' defined with type
			// '{ ptr, i64 }' but expected '{ ptr, i64, i64 }'").
			//
			// Coerce only, do not compare. push stays lenient about the
			// *declared* element type: tests/integration/
			// test_rc_cycle_collected.kova builds a reference cycle with
			// `let a = Vec::new[Vec[i32]](); a.push(b)` where `b` is itself a
			// `Vec[Vec[i32]]` - an ill-typed pair whose two descriptors share
			// the same 24-byte layout, which is what makes it useful to the
			// collector and what an E-CALL-112 here would outlaw. So this adds
			// the conversion, not a rejection.
			//
			// This call is load-bearing, measured rather than inferred:
			// deleting it leaves `./kova ir` emitting the *same* store
			// instruction text - the emitter prints the destination type in a
			// store either way - while the value stored is the two-word `&str`
			// view, which llc-19 rejects. `pkg/e2e/ir_store_types.go` resolves
			// each store against the type the stored value's own definition
			// produces, so the container tests fail when this line goes.
			args := c.checkArgs(v.Args, nil)
			if len(args) == 1 {
				args[0] = c.tryCoerce(args[0], recv.Type().Elem)
			}
			return &MethodCallExpr{SpanV: v.S, Recv: recv, Method: nil, Args: args, Ty: c.prog.Types.Unit, IsBuiltin: true, BuiltinName: "vec_push"}
		case "pop":
			args := c.checkArgs(v.Args, nil)
			return &MethodCallExpr{SpanV: v.S, Recv: recv, Method: nil, Args: args, Ty: recv.Type().Elem, IsBuiltin: true, BuiltinName: "vec_pop"}
		case "len":
			return &MethodCallExpr{SpanV: v.S, Recv: recv, Method: nil, Args: nil, Ty: c.prog.Types.USize, IsBuiltin: true, BuiltinName: "vec_len"}
		case "is_empty":
			return &MethodCallExpr{SpanV: v.S, Recv: recv, Method: nil, Args: nil, Ty: c.prog.Types.Bool, IsBuiltin: true, BuiltinName: "vec_is_empty"}
		case "get":
			args := c.checkArgs(v.Args, nil)
			return &MethodCallExpr{SpanV: v.S, Recv: recv, Method: nil, Args: args, Ty: recv.Type().Elem, IsBuiltin: true, BuiltinName: "vec_get"}
		case "contains", "index_of":
			// The probe argument is compared against elements, so it is
			// materialised in the element type exactly as `push` does: the
			// lowering stores it into an alloca of that type, and an
			// uncoerced `&str` view made `v.contains("x")` on a
			// `Vec[String]` store a two-word value into a three-word slot
			// (llc: "'%sval2' defined with type '{ ptr, i64 }' but expected
			// '{ ptr, i64, i64 }'"). No rejection, for the same reason
			// `push` adds none.
			args := c.checkArgs(v.Args, nil)
			if len(args) == 1 {
				args[0] = c.tryCoerce(args[0], recv.Type().Elem)
			}
			if v.Method == "contains" {
				return &MethodCallExpr{SpanV: v.S, Recv: recv, Method: nil, Args: args, Ty: c.prog.Types.Bool, IsBuiltin: true, BuiltinName: "vec_contains"}
			}
			return &MethodCallExpr{SpanV: v.S, Recv: recv, Method: nil, Args: args, Ty: c.prog.Types.I64, IsBuiltin: true, BuiltinName: "vec_index_of"}
		case "first":
			return &MethodCallExpr{SpanV: v.S, Recv: recv, Method: nil, Args: nil, Ty: c.prog.Types.makeOption(recv.Type().Elem), IsBuiltin: true, BuiltinName: "vec_first"}
		case "last":
			return &MethodCallExpr{SpanV: v.S, Recv: recv, Method: nil, Args: nil, Ty: c.prog.Types.makeOption(recv.Type().Elem), IsBuiltin: true, BuiltinName: "vec_last"}
		case "map":
			// vec.map(|x: T| U) -> Vec<U>
			// The closure must accept the element type and return
			// any type U. The output is a fresh Vec<U>.
			// Contextual inference: if the closure's parameter
			// type is omitted, it is inferred from the Vec's
			// element type (e.g. Vec<i32>.map(|x| x * 2) infers x: i32).
			if len(v.Args) != 1 {
				c.bag.Error(diagnostics.ECall065, v.S, "Vec.map expects exactly one closure argument")
				return &MethodCallExpr{SpanV: v.S, Recv: recv, Ty: c.prog.Types.Unit}
			}
			elemTy := recv.Type().Elem
			expected := []*Type{elemTy}
			arg := c.checkExprWithExpected(v.Args[0], expected)
			argTy := arg.Type()
			if argTy == nil || (argTy.Kind != TypeFn && argTy.Kind != TypeClosure) || len(argTy.Params) != 1 {
				c.bag.Error(diagnostics.ECall063, v.S, "Vec.map closure must take exactly one parameter (the element)")
				return &MethodCallExpr{SpanV: v.S, Recv: recv, Ty: c.prog.Types.makeVec(c.prog.Types.Unit)}
			}
			// Validate / coerce the closure parameter type matches elemTy.
			// (For TypeClosure the param types are already concrete; for
			// TypeFn they are too. We just check compat.)
			if !c.typesCompatible(argTy.Params[0], elemTy) {
				c.bag.Error(diagnostics.ECall064, v.S, "Vec.map closure parameter type %s does not match element type %s",
					argTy.Params[0], elemTy)
			}
			outElemTy := argTy.Ret
			if outElemTy == nil {
				outElemTy = c.prog.Types.Unit
			}
			return &MethodCallExpr{SpanV: v.S, Recv: recv, Method: nil, Args: []Expr{arg},
				Ty:        c.prog.Types.makeVec(outElemTy),
				IsBuiltin: true, BuiltinName: "vec_map"}
		case "filter":
			// vec.filter(|x: T| bool) -> Vec<T>
			// Contextual inference: x's type comes from Vec's elemTy.
			if len(v.Args) != 1 {
				c.bag.Error(diagnostics.ECall057, v.S, "Vec.filter expects exactly one closure argument")
				return &MethodCallExpr{SpanV: v.S, Recv: recv, Ty: c.prog.Types.Unit}
			}
			elemTy := recv.Type().Elem
			expected := []*Type{elemTy}
			arg := c.checkExprWithExpected(v.Args[0], expected)
			argTy := arg.Type()
			if argTy == nil || (argTy.Kind != TypeFn && argTy.Kind != TypeClosure) || len(argTy.Params) != 1 {
				c.bag.Error(diagnostics.ECall055, v.S, "Vec.filter closure must take exactly one parameter (the element)")
				return &MethodCallExpr{SpanV: v.S, Recv: recv, Ty: c.prog.Types.makeVec(c.prog.Types.Unit)}
			}
			if !c.typesCompatible(argTy.Params[0], elemTy) {
				c.bag.Error(diagnostics.ECall056, v.S, "Vec.filter closure parameter type %s does not match element type %s",
					argTy.Params[0], elemTy)
			}
			if argTy.Ret == nil || argTy.Ret.Kind != TypeBool {
				c.bag.Error(diagnostics.ECall054, v.S, "Vec.filter closure must return bool, got %s", argTy.Ret)
			}
			return &MethodCallExpr{SpanV: v.S, Recv: recv, Method: nil, Args: []Expr{arg},
				Ty:        c.prog.Types.makeVec(elemTy),
				IsBuiltin: true, BuiltinName: "vec_filter"}
		case "fold":
			// vec.fold(init: A, |acc: A, x: T| A) -> A
			// Contextual inference: acc's type comes from init's type,
			// x's type comes from Vec's elemTy.
			if len(v.Args) != 2 {
				c.bag.Error(diagnostics.ECall062, v.S, "Vec.fold expects an initial value and a closure")
				return &MethodCallExpr{SpanV: v.S, Recv: recv, Ty: c.prog.Types.Unit}
			}
			initArg := c.checkExpr(v.Args[0])
			initTy := initArg.Type()
			elemTy := recv.Type().Elem
			expected := []*Type{initTy, elemTy}
			closureArg := c.checkExprWithExpected(v.Args[1], expected)
			closureTy := closureArg.Type()
			if closureTy == nil || (closureTy.Kind != TypeFn && closureTy.Kind != TypeClosure) || len(closureTy.Params) != 2 {
				c.bag.Error(diagnostics.ECall058, v.S, "Vec.fold closure must take (acc, x) parameters")
				return &MethodCallExpr{SpanV: v.S, Recv: recv, Ty: c.prog.Types.Unit}
			}
			// closure param 0 = acc type (matches init), param 1 = elem type.
			if !c.typesCompatible(closureTy.Params[0], initTy) {
				c.bag.Error(diagnostics.ECall059, v.S, "Vec.fold closure's accumulator type %s does not match initial value type %s",
					closureTy.Params[0], initTy)
			}
			if !c.typesCompatible(closureTy.Params[1], elemTy) {
				c.bag.Error(diagnostics.ECall060, v.S, "Vec.fold closure's element parameter type %s does not match element type %s",
					closureTy.Params[1], elemTy)
			}
			retTy := closureTy.Ret
			if retTy == nil {
				retTy = initTy
			}
			if !c.typesCompatible(retTy, initTy) {
				c.bag.Error(diagnostics.ECall061, v.S, "Vec.fold closure's return type %s does not match accumulator type %s",
					retTy, initTy)
			}
			return &MethodCallExpr{SpanV: v.S, Recv: recv, Method: nil, Args: []Expr{initArg, closureArg},
				Ty:        retTy,
				IsBuiltin: true, BuiltinName: "vec_fold"}
		}
	}
	// Built-in methods for HashMap<K,V>
	//
	// The key and value types are fixed by the receiver, so the arguments are
	// checked against them exactly as a declared parameter would be: without
	// that, `m.insert("apple", 1)` on a `HashMap[String, i32]` kept the `&str`
	// view for the key (a { i8*, i64 } value) while the emitter stores a
	// `String` (a { i8*, i64, i64 }) into the bucket slot, which llc rejects -
	// the String-keyed map could not be compiled at all - and a plainly wrong
	// key type produced garbage instead of a diagnostic.
	if recv.Type() != nil && recv.Type().IsHashMap() {
		mapTy := recv.Type()
		switch v.Method {
		case "insert":
			args := c.checkMethodArgs("HashMap.insert", v.Args, mapTy.Elem, mapTy.Output)
			return &MethodCallExpr{SpanV: v.S, Recv: recv, Method: nil, Args: args, Ty: c.prog.Types.Unit, IsBuiltin: true, BuiltinName: "hashmap_insert"}
		case "get":
			args := c.checkMethodArgs("HashMap.get", v.Args, mapTy.Elem)
			return &MethodCallExpr{SpanV: v.S, Recv: recv, Method: nil, Args: args, Ty: recv.Type().Output, IsBuiltin: true, BuiltinName: "hashmap_get"}
		case "contains":
			args := c.checkMethodArgs("HashMap.contains", v.Args, mapTy.Elem)
			return &MethodCallExpr{SpanV: v.S, Recv: recv, Method: nil, Args: args, Ty: c.prog.Types.Bool, IsBuiltin: true, BuiltinName: "hashmap_contains"}
		case "remove":
			args := c.checkMethodArgs("HashMap.remove", v.Args, mapTy.Elem)
			return &MethodCallExpr{SpanV: v.S, Recv: recv, Method: nil, Args: args, Ty: c.prog.Types.Bool, IsBuiltin: true, BuiltinName: "hashmap_remove"}
		case "len":
			return &MethodCallExpr{SpanV: v.S, Recv: recv, Method: nil, Args: nil, Ty: c.prog.Types.USize, IsBuiltin: true, BuiltinName: "hashmap_len"}
		case "is_empty":
			return &MethodCallExpr{SpanV: v.S, Recv: recv, Method: nil, Args: nil, Ty: c.prog.Types.Bool, IsBuiltin: true, BuiltinName: "hashmap_is_empty"}
		}
	}
	// Built-in methods for Set<T>
	if recv.Type() != nil && recv.Type().IsSet() {
		setTy := recv.Type()
		switch v.Method {
		case "insert":
			args := c.checkMethodArgs("Set.insert", v.Args, setTy.Elem)
			return &MethodCallExpr{SpanV: v.S, Recv: recv, Method: nil, Args: args, Ty: c.prog.Types.Unit, IsBuiltin: true, BuiltinName: "set_insert"}
		case "contains":
			args := c.checkMethodArgs("Set.contains", v.Args, setTy.Elem)
			return &MethodCallExpr{SpanV: v.S, Recv: recv, Method: nil, Args: args, Ty: c.prog.Types.Bool, IsBuiltin: true, BuiltinName: "set_contains"}
		case "remove":
			args := c.checkMethodArgs("Set.remove", v.Args, setTy.Elem)
			return &MethodCallExpr{SpanV: v.S, Recv: recv, Method: nil, Args: args, Ty: c.prog.Types.Bool, IsBuiltin: true, BuiltinName: "set_remove"}
		case "len":
			return &MethodCallExpr{SpanV: v.S, Recv: recv, Method: nil, Args: nil, Ty: c.prog.Types.USize, IsBuiltin: true, BuiltinName: "hashmap_len"}
		case "is_empty":
			return &MethodCallExpr{SpanV: v.S, Recv: recv, Method: nil, Args: nil, Ty: c.prog.Types.Bool, IsBuiltin: true, BuiltinName: "hashmap_is_empty"}
		}
	}
	// Built-in methods
	switch v.Method {
	case "to_string":
		_ = recv
		return &MethodCallExpr{SpanV: v.S, Recv: recv, Method: nil, Args: nil, Ty: c.prog.Types.String, IsBuiltin: true, BuiltinName: "to_string"}
	case "len":
		return &MethodCallExpr{SpanV: v.S, Recv: recv, Method: nil, Args: nil, Ty: c.prog.Types.USize, IsBuiltin: true, BuiltinName: "len"}
	case "push", "pop", "insert", "remove":
		args := c.checkArgs(v.Args, nil)
		return &MethodCallExpr{SpanV: v.S, Recv: recv, Method: nil, Args: args, Ty: c.prog.Types.Unit, IsBuiltin: true, BuiltinName: v.Method}
	}
	// The receiver was dereferenced for lookup, so `recv` names the pointee.
	// The diagnostic must name what the program wrote - `unknown method get on
	// type &S` for `r.get()` - otherwise it blames a type that does not appear
	// at the call site.
	c.bag.Error(diagnostics.ECall116, v.S, "unknown method %s on type %s", v.Method, recvWritten.Type())
	return &MethodCallExpr{SpanV: v.S, Recv: recv, Ty: c.prog.Types.Unit}
}

func (c *checker) checkField(v *ast.FieldExpr) Expr {
	// `Type.member` is not a field access: a type name is not a value, so the
	// member is an associated item and is reached with `::`. Reported before the
	// receiver is checked, so the reader gets the rule rather than
	// `E-TYPE-035: undefined name Vec` followed by `E-CALL-109: type ? has no
	// field new` - a pair that blames name resolution and then a receiver which
	// resolved to nothing.
	if id, ok := c.typeNameInValuePosition(v.Recv); ok {
		name := strings.Join(id.Path, "::")
		c.bag.Error(diagnostics.EType046, id.S,
			"%s is a type, not a value: %s.%s is not a field access - an associated item is reached with `::`, so write %s::%s",
			name, name, v.Field, name, v.Field)
		return &UnitLit{SpanV: v.S}
	}
	recv := c.checkExpr(v.Recv)
	if recv.Type() == nil {
		c.bag.Error(diagnostics.ECall109, v.S, "type %s has no field %s", recv.Type(), v.Field)
		return &UnitLit{SpanV: v.S}
	}
	// Auto-deref: if the receiver is a reference (&T or &mut T), look at
	// the pointed-to type T for field access.
	recvTy := recv.Type()
	if recvTy.Kind == TypeRef && recvTy.Elem != nil {
		recvTy = recvTy.Elem
	}
	// Look up the field in the concrete type's Fields first (which has
	// substituted types for monomorphized generics), then fall back to
	// Named.Fields (for non-generic types).
	for i := range recvTy.Fields {
		if recvTy.Fields[i].Name == v.Field {
			f := recvTy.Fields[i]
			return &FieldExpr{SpanV: v.S, Recv: recv, Field: &f, Ty: f.Type}
		}
	}
	if recvTy.Named != nil {
		for _, f := range recvTy.Named.Fields {
			if f.Name == v.Field {
				return &FieldExpr{SpanV: v.S, Recv: recv, Field: &f, Ty: f.Type}
			}
		}
		c.bag.Error(diagnostics.ECall096, v.S, "no field %s on type %s", v.Field, recvTy.Named.Name)
	} else {
		c.bag.Error(diagnostics.ECall109, v.S, "type %s has no field %s", recvTy, v.Field)
	}
	return &UnitLit{SpanV: v.S}
}

func (c *checker) checkIndex(v *ast.IndexExpr) Expr {
	recv := c.checkExpr(v.Recv)
	// `Type.member[T]` is not a subscript: the receiver of this index is a
	// `Type.member` field access that checkField has just rejected, and the
	// bracketed list there is the type-argument list of the associated function
	// the program meant to name. Checking it as an expression would add
	// `undefined name String` to a diagnostic that already names the mistake
	// (`Vec.new[String]()`), turning one rule into two findings.
	var idx Expr
	if c.assocDotIndex(v.Recv) {
		idx = &UnitLit{SpanV: v.S}
	} else {
		idx = c.checkExpr(v.Idx)
	}
	if recv.Type() == nil {
		return &IndexExpr{SpanV: v.S, Recv: recv, Idx: idx, Ty: c.prog.Types.Unit}
	}
	// A receiver that is a reference is dereferenced first - the same
	// DerefExpr, one per reference level, that the explicit spelling
	// `(*r)[i]` names - so `r[i]` on a `&[i32; 3]`, a `&[i32]` or a `&str`
	// reads the element of the value the reference points at. Struct fields
	// and tuple fields already work that way (checkField,
	// checkTupleFieldExpr); indexing was the one receiver position that
	// accepted only the bare type, so an array one dereference away was
	// reported as `cannot index type &[i32; 3]`.
	//
	// The dereference lives in the HIR rather than being guessed by the
	// backend, so the checker sees the plain array/slice/string it is about
	// to index and the emitter lowers the inserted node exactly like an
	// explicit `*` - on the value path and on the address path behind
	// `r[i] = x`, at any depth. A receiver whose type is unknown was already
	// returned above, so this never adds a second diagnostic.
	recv = c.derefReceiver(recv)
	// The index must be an integer. An index of any integer width is accepted
	// and widened to the pointer-index type by codegen (an i32 index - the
	// default integer type - used to be emitted as an i32 register into an i64
	// getelementptr operand, which llc rejected); anything else has no meaning
	// and must be diagnosed here instead of being lowered.
	if it := idx.Type(); it != nil && !it.IsInteger() {
		c.bag.Error(diagnostics.ECall091, v.S, "index must be an integer, but got %s", it)
		return &IndexExpr{SpanV: v.S, Recv: recv, Idx: idx, Ty: c.prog.Types.Unit}
	}
	switch recv.Type().Kind {
	case TypeArray, TypeSlice:
		return &IndexExpr{SpanV: v.S, Recv: recv, Idx: idx, Ty: recv.Type().Elem}
	case TypeStrRef, TypeString:
		// A string is indexed by *byte offset*: `s[i]` is the byte at offset
		// `i`, widened by the backend to the declared result type `char`
		// (i32). It is a byte view, not a Unicode scalar: on a multibyte
		// string an offset may land on a continuation byte, and the `char`
		// is then that byte's value rather than a character - `chars()`
		// iterates scalars and `byte_at` is the named byte accessor. An
		// offset at or past `byte_len(s)` is a runtime panic (the lowering
		// emits the bounds check), never a read past the string's buffer.
		return &IndexExpr{SpanV: v.S, Recv: recv, Idx: idx, Ty: c.prog.Types.Char}
	}
	c.bag.Error(diagnostics.ECall077, v.S, "cannot index type %s", recv.Type())
	return &IndexExpr{SpanV: v.S, Recv: recv, Idx: idx, Ty: c.prog.Types.Unit}
}

// maxArrayRepeatCount bounds the length a `[val; count]` literal may declare.
//
// The array is a value type allocated inline, so the length is part of its
// storage: a count in the billions is a well-formed type but an unusable
// program, and the backend would be asked for an alloca of gigabytes whose
// every element the lowering then fills. The limit is reported like any other
// unsupported count instead of being silently accepted.
const maxArrayRepeatCount = 1 << 20

// arrayRepeatCount evaluates the count of the repeat form `[val; count]`.
//
// The count must be an integer literal constant: the length of `[T; count]` is
// part of the array's type, so it has to be known while type-checking, and this
// language has neither const evaluation in the checker nor runtime-sized
// arrays. A variable, an arithmetic expression or a call therefore cannot
// supply it; each rejection is reported at the count's own source position, and
// the caller falls back to the length the surrounding position declares so the
// program does not also collect an assignability error for the array itself.
func (c *checker) arrayRepeatCount(cnt ast.Expr, ce Expr) (int, bool) {
	if cnt == nil {
		return 0, true
	}
	mag, ok := intLitMagOf(ce)
	if !ok {
		// A count written as arithmetic over literals (`[0; 4 + 4]`) or as a
		// shift (`[0; 1 << 6]`) is a compile-time integer just as much as a
		// literal or a named `const` is, and the same folder a `const`
		// initializer is checked with reduces it here. Without this the two
		// spellings disagreed: `const N: i32 = 4; [0; N]` worked while
		// `[0; 2 + 2]` was rejected with the message below, which tells the
		// reader their count is not a constant when a `const` with the same
		// expression is one.
		if folded := c.foldConstExpr(ce); folded != nil {
			ce = folded
			mag, ok = intLitMagOf(ce)
		}
	}
	if !ok {
		got := ce.Type()
		if got == nil {
			got = c.prog.Types.Unit
		}
		c.bag.Error(diagnostics.ECall071, cnt.Span(), "array repeat count must be an integer literal constant, but got %s", got)
		return 0, false
	}
	if mag.Neg {
		c.bag.Error(diagnostics.ECall072, cnt.Span(), "array repeat count must not be negative")
		return 0, false
	}
	if mag.M > maxArrayRepeatCount {
		c.bag.Error(diagnostics.ECall070, cnt.Span(), "array repeat count %s is too large (maximum %d)", mag, maxArrayRepeatCount)
		return 0, false
	}
	return int(mag.M), true
}

// checkByteStringLit lowers a byte string literal `b"..."` / `br#"..."#` to the
// `[u8; N]` array it denotes (PRD p3-06 section 8: "fixed-size array or byte
// slice according to context"; the array is chosen because the length is known
// at compile time and a `&[u8]` is one existing coercion away).
//
// Lowering to the *ordinary* array-literal HIR rather than to a new node is what
// makes the feature small: element typing, indexing, `len()`, Copy semantics,
// the array-to-slice coercion and codegen all already work for `[u8; N]`, so a
// byte string inherits them instead of reimplementing them. The only thing the
// marker adds is that E-BYTES-TYPE can recognise the value came from bytes.
//
// The elements are emitted as `u8` integer literals directly, so no element can
// widen the array's element type away from u8 the way `[1, 300]` widens to i32:
// a byte string's element type is fixed by its spelling.
func (c *checker) checkByteStringLit(v *ast.ByteStringLit) Expr {
	u8 := c.prog.Types.U8
	elems := make([]Expr, len(v.Bytes))
	for i, b := range v.Bytes {
		elems[i] = &IntLit{SpanV: v.S, Val: int64(b), UVal: uint64(b), Ty: u8}
	}
	return &ArrayLit{
		SpanV:          v.S,
		Elems:          elems,
		Ty:             c.prog.Types.makeArray(u8, len(v.Bytes)),
		FromByteString: true,
	}
}

func (c *checker) checkArrayLit(v *ast.ArrayLit, expected *Type) Expr {
	if v.RepeatVal != nil {
		// `[val; count]` is the repeat form: an array of `count` copies of
		// `val`. The count is part of the array's *type* (`[T; count]`), so it
		// must be a constant the checker can evaluate - an integer literal,
		// optionally signed. Anything else has no length to give the array and
		// is rejected here instead of being typed as a zero-length one, which
		// is what used to happen: `let r = [7; k]` became a `[i32; 0]` whose
		// every read went past the array, and the annotated spelling
		// `let r: [i32; 3] = [7; 2 + 1]` reached llc with "'%arrval.3' defined
		// with type '[0 x i32]' but expected '[3 x i32]'".
		//
		// Like a non-repeat element, the repeated value is lowered at the
		// element type the surrounding position declares when there is one, so
		// `let r: [u8; 2] = [7; 2]` stores bytes rather than i32s.
		var want *Type
		if expected != nil && (expected.Kind == TypeArray || expected.Kind == TypeSlice) && expected.Elem != nil {
			want = expected.Elem
		}
		var val Expr
		if want != nil {
			val = c.tryCoerce(c.expectExpr(v.RepeatVal, want), want)
		} else {
			val = c.checkExpr(v.RepeatVal)
		}
		cnt := c.checkExpr(v.RepeatCnt)
		n, ok := c.arrayRepeatCount(v.RepeatCnt, cnt)
		if !ok && expected != nil && expected.Kind == TypeArray && expected.Elem != nil {
			// The count itself is already reported; adopting the declared
			// length keeps the rejection from cascading into a second,
			// unrelated assignability error at the enclosing `let`.
			n = expected.Len
		}
		elemTy := val.Type()
		if elemTy == nil {
			elemTy = c.prog.Types.Unit
		}
		c.checkIntLitFits(val, elemTy)
		// `[value; count]` lowers `value` once and stores that one
		// representation into every slot, which is correct for a Copy element
		// and makes an owning element's slots share a single heap buffer.
		// Reject the duplication instead of emitting the aliasing array; see
		// checker_repeat_copy.go for the rule and why a per-slot deep copy was
		// not chosen.
		if n > 1 && repeatElementOwnsHeap(elemTy) {
			c.bag.Error(diagnostics.ECall078, v.RepeatVal.Span(), "cannot repeat a non-Copy element %d times: the element type %s owns heap storage, so every slot would share it; write the elements out explicitly (e.g. `[a, b, c]`) or use a count of 1", n, elemTy)
		}
		ty := c.prog.Types.makeArray(elemTy, n)
		return &ArrayLit{SpanV: v.S, RepeatVal: val, RepeatCnt: cnt, Ty: ty}
	}
	// The position an array literal lands in may fix its element type (`let a:
	// [T; n]`, a parameter slot, a return type), exactly like a tuple literal's
	// annotation. When it does, each element is lowered at that type and
	// coerced to it, so `let a: [String; 2] = ["a", "b"]` allocates the owned
	// Strings instead of storing two &str views in String slots (llc: "'%arrval.11'
	// defined with type '[2 x { ptr, i64 }]' but expected '[2 x { ptr, i64, i64 }]'").
	var want *Type
	if expected != nil && (expected.Kind == TypeArray || expected.Kind == TypeSlice) && expected.Elem != nil {
		want = expected.Elem
	}
	elems := make([]Expr, len(v.Elems))
	var elemTy *Type
	// elemTyIdx is the index of the element whose type elemTy currently is, so
	// the "these two elements disagree" diagnostics below can name the element
	// the array's element type came from as well as the one that contradicted
	// it. A widening replaces elemTy, so the index follows it.
	elemTyIdx := -1
	for i, e := range v.Elems {
		if want != nil {
			elems[i] = c.tryCoerce(c.expectExpr(e, want), want)
		} else {
			elems[i] = c.checkExpr(e)
		}
		et := elems[i].Type()
		if et == nil {
			continue
		}
		if elemTy == nil {
			elemTy = et
			elemTyIdx = i
			continue
		}
		// The element type of an array literal is the widest integer type of
		// its elements, widened by the same lossless numeric join the
		// arithmetic operators use (f32 -> f64 as well, so `[1.5f32, 2.5]` is
		// a [f64; 2] rather than "element 2 has type f64, but the array's
		// element type is f32"). Inferring it from the first element alone
		// meant the rest of `[1, 9000000000]` was stored in an i32 slot and
		// printed 410065408, while the same literal spelled first
		// (`[9000000000, 1]`) was a [i64; 2] - the printed value depended on
		// the element order.
		if w := widerArrayElemType(elemTy, et); w != nil {
			elemTy = w
			elemTyIdx = i
		}
	}
	if elemTy == nil {
		elemTy = c.prog.Types.Unit
	}
	// The elements must also agree with one another, not just with the widest
	// integer element. An element's type comes from the element itself, so
	// without this check the array's element type is simply the first
	// element's and every later element of a different type is stored into a
	// slot of the wrong LLVM type: `let a = [1, "x"]` type-checked and then
	// failed in llc with "'%sval2.6' defined with type '{ ptr, i64 }' but
	// expected 'i32'", `[1, 2.5]` printed the wrong value, and
	// `[A { x: 1 }, B { y: 2 }]` (two same-size structs) built and read a
	// field of the wrong variant. An element that is usable at the element
	// type is coerced to it (`[String::from("a"), "b"]` allocates both);
	// one that is not is reported at its own span.
	for i, el := range elems {
		et := el.Type()
		if et == nil {
			continue
		}
		// An array's length is part of its type ([T; N] and [T; M] are
		// different types, chapter 03 section 4.2), but that is a rule about
		// arrays in general and the message below would only report the two
		// rendered types. Nested literals are where the rule is easiest to
		// break by accident, so a pair of array elements that agree on
		// everything except the length gets the rule named: `let a = [[1, 2],
		// [3]]` used to type-check (rc=0) and then fail in llc with "'%arrval.10'
		// defined with type '[1 x i32]' but expected '[2 x i32]'", because the
		// element type was compared with the first element's and the length was
		// never looked at.
		if c.arrayElemLengthsDisagree(et, elemTy) {
			c.bag.Error(diagnostics.ECall121, el.Span(), "an array literal's elements must all have the same type and, for a nested array, the same length: element %d has type %s, but element %d has type %s", i+1, et, elemTyIdx+1, elemTy)
			continue
		}
		if c.assignable(et, elemTy) {
			continue
		}
		// Two integer-like elements always agree. An integer width or
		// signedness mix has an ordinary meaning in this language - it is what
		// `u32 + i64` and `usize - 1` do, typed as one operand and converted at
		// the store - and the backend coerces integer widths when a value is
		// stored into a typed slot (see Emitter.coerce), so `[1, 2u8]`,
		// `[1, 2u32]`, `[1, 2usize]`, `[1u8, 2]` and `[2u8, 1]` stay accepted
		// and print the right value. Only genuinely unrelated element types -
		// an integer beside a string, a float, a bool or another struct - reach
		// the diagnostic below.
		if bothIntegerLike(et, elemTy) {
			continue
		}
		// The same lossless widening applies to two float elements: f32
		// extends to f64 (CommonNumericType), and the store converts the
		// narrower element (`Emitter.coerce` emits `fpext`), so
		// `[1.5f32, 2.5]` is a [f64; 2] whose two elements print as written.
		// An integer beside a float is not covered: it has no common numeric
		// type and keeps the diagnostic below.
		if et.IsFloat() && elemTy.IsFloat() && et.CanBeLosslesslyConverted(elemTy) {
			continue
		}
		if c.intLitDoesNotFit(el, elemTy) {
			// A literal that does not fit the element type gets the precise
			// "integer literal ... does not fit in ..." diagnostic below
			// instead of this one.
			continue
		}
		if co := c.tryCoerce(el, elemTy); co.Type() != nil && c.assignable(co.Type(), elemTy) {
			elems[i] = co
			continue
		}
		c.bag.Error(diagnostics.ECall111, el.Span(), "type mismatch in array literal: element %d has type %s, but the array's element type is %s", i+1, et, elemTy)
	}
	// Every element must be representable by the element type. A literal that
	// is not is reported here, so `let a: [i32; 2] = [1, 9000000000]` gets the
	// precise "integer literal ... does not fit in i32" diagnostic instead of
	// a truncated element.
	for _, el := range elems {
		c.checkIntLitFits(el, elemTy)
	}
	ty := c.prog.Types.makeArray(elemTy, len(elems))
	return &ArrayLit{SpanV: v.S, Elems: elems, Ty: ty}
}

func (c *checker) checkTupleLit(v *ast.TupleLit, expected *Type) Expr {
	// The position a tuple literal lands in may fix its element types: a `let`
	// annotation, a parameter slot, a return type or an initialiser. When it
	// does, each element is lowered at its slot type and coerced to it, exactly
	// like a struct-field initialiser, so `let t: (i32, String) = (1, "x")`
	// allocates the String instead of storing the &str view in a String slot
	// (which llc rejected with "'%tupval.8' defined with type
	// '{ i32, { ptr, i64 } }' but expected '{ i64, { ptr, i64, i64 } }'").
	//
	// Element types that really disagree are deliberately left alone here: the
	// enclosing assignability check now compares tuple element types the same
	// way it compares array element types, so the program is rejected at check
	// time with a source-spanned "cannot assign (i64, i32) to (i32, i32)"
	// instead of emitting invalid IR.
	var want *Type
	if expected != nil && expected.Kind == TypeTuple && len(expected.Fields) == len(v.Elems) {
		want = expected
	}
	elems := make([]Expr, len(v.Elems))
	var fields []Field
	for i, e := range v.Elems {
		if want != nil {
			elems[i] = c.tryCoerce(c.expectExpr(e, want.Fields[i].Type), want.Fields[i].Type)
		} else {
			elems[i] = c.checkExpr(e)
		}
		fields = append(fields, Field{Name: strconv.Itoa(i), Type: tupleFieldType(elems[i], c.prog.Types), Index: i})
	}
	return &TupleLit{SpanV: v.S, Elems: elems, Ty: &Type{Kind: TypeTuple, Fields: fields, Size: 0, Align: 1}}
}

// tupleFieldType is the slot type of one tuple element.
//
// For an element that carries a value the element's own type is the answer, and
// every element keeps its own type. A unit element carries no value, and the HIR
// spells that as a nil type (`UnitLit.Type` returns nil; pkg/codegen/llvm's
// untypedByDesign reads the same nil the same way, and a test there keeps that
// list and pkg/sema/hir.go in step). Storing that nil in the tuple's field list
// left the aggregate with no width and no layout:
//
//	fn main() { let t = (1, ()); println(t.0) }
//
// checked clean and then died in llc with "void type only allowed for function
// results" on `alloca {i32, void}` - the emitter spells a nil field as `void`
// and a unit field as `{}`, so the arity agreed with sema but the layout did
// not exist. The same aggregate written as a struct (`struct S { a: i32, u: () }`)
// was already fine, because a struct's field types come from its declaration.
// The nil also leaked into the tuple's own type, so `let t: (i32, ()) = (1, ())`
// was rejected with E-TYPE-014 "cannot assign (i32, ?) to (i32, ())" and
// `fn mk() -> (i32, ()) { return (1, ()) }` with E-TYPE-015.
//
// Unit is a real type with a real representation - zero bytes, one-byte
// alignment, `{}` in IR, already spelled by the emitter's llvmType - so a unit
// element's field takes it. The field count and the field indices stay exactly
// what the source wrote, which is what makes `t.0` read the slot it names.
//
// A nil type on any *other* node is not unit: it is a checker gap (goal #74's
// rule), and it is left nil here so that it keeps failing loudly rather than
// being silently turned into a unit field.
func tupleFieldType(el Expr, types *TypeTable) *Type {
	if t := el.Type(); t != nil {
		return t
	}
	if _, ok := el.(*UnitLit); ok {
		return types.Unit
	}
	return nil
}

func (c *checker) checkInterp(v *ast.InterpString) Expr {
	parts := make([]InterpPart, len(v.Parts))
	for i, p := range v.Parts {
		if p.IsExpr {
			ex := c.checkExpr(p.Expr)
			part := InterpPart{IsExpr: true, Expr: ex, Format: p.Format, SpecSpan: p.FormatSpan}
			c.checkInterpFormat(&part, ex, p)
			parts[i] = part
		} else {
			parts[i] = InterpPart{Text: p.Text}
		}
	}
	return &InterpExpr{SpanV: v.S, Parts: parts, Ty: c.prog.Types.String}
}

// checkInterpFormat validates one interpolation part's format spec against the
// type of the expression it applies to (PRD p2-03 sections 8 and 12), and
// records the decoded spec for codegen.
//
// Before this, `{n:>8}` and `{n:02x}` printed the bare number: the parser
// carried the spec into `InterpPart.Format` and nothing ever read it. A spec
// nobody applies is worse than no feature, because the reader gets output that
// silently contradicts the format they wrote. So an unsupported spec is
// E-FMT-SPEC at the spec itself, and an expression with no text form at all is
// E-FMT-DISPLAY rather than the empty output the concatenation used to produce.
func (c *checker) checkInterpFormat(part *InterpPart, ex Expr, p ast.InterpPart) {
	if ex == nil || ex.Type() == nil {
		return
	}
	span := p.FormatSpan
	if span.Start.Line == 0 {
		span = p.Span
	}
	// Unit has no text form and never had one -- `f"{push(1)}"` contributes
	// nothing, which is exactly what a call with no result should contribute.
	// It is not a diagnosable mistake, unlike a struct or an enum, which the
	// reader expects to print and would otherwise get nothing for.
	if ex.Type().Kind == TypeUnit {
		return
	}
	kind := KindForType(ex.Type())
	if kind == FormatKindNone {
		c.bag.Error(diagnostics.EFmtDisplay, span,
			"`%s` has no text form, so it cannot be interpolated in an f-string", interpolatableName(ex.Type()))
		return
	}
	if p.Format == "" {
		return
	}
	spec, err := ParseFormatSpec(p.Format)
	if err != nil {
		c.bag.Error(diagnostics.EFmtSpec, span, "%s", err.Error())
		return
	}
	if err := spec.Check(kind); err != nil {
		c.bag.Error(diagnostics.EFmtSpec, span, "%s", err.Error())
		return
	}
	part.HasSpec = true
	part.SpecFields = spec.Fields(kind)
}

// interpolatableName renders a type the way a reader writes it, for
// E-FMT-DISPLAY. Type.String is already that spelling: it renders a named type
// by its bare name when it belongs to the root module (whose qualifier names no
// module - see displayTypePath) and keeps the qualifier of any other module.
func interpolatableName(t *Type) string {
	return t.String()
}

// checkPatternTypeArgs validates the explicit type arguments written on an
// enum-variant pattern. A pattern has no indexing, so the parser only records
// arguments when a `[` followed a path segment; the scrutinee remains the
// authority for the variant's field types. An unknown type name is reported by
// resolveType, and a generic enum with the wrong number of arguments is
// reported here.
func (c *checker) checkPatternTypeArgs(v *ast.EnumPattern, nt *NamedType) {
	if nt == nil || (len(v.TurbofishArgs) == 0 && len(v.TurbofishTypeArgs) == 0) {
		return
	}
	var astTypes []ast.Type
	for _, a := range v.TurbofishArgs {
		if a.IsType && a.Type != nil {
			astTypes = append(astTypes, a.Type)
		}
	}
	if len(astTypes) == 0 {
		astTypes = v.TurbofishTypeArgs
	}
	if len(nt.Generics) > 0 && len(astTypes) != len(nt.Generics) {
		c.bag.Error(diagnostics.ECall084, v.S, "enum `%s` expects %d type argument(s), got %d", nt.Name, len(nt.Generics), len(astTypes))
		return
	}
	for _, t := range astTypes {
		c.resolveType(t) // reports an unknown/invalid type name itself
	}
}

func (c *checker) checkPattern(p ast.Pattern, ty *Type) Pattern {
	switch v := p.(type) {
	case *ast.IdentPattern:
		if v.IsWild {
			return &WildPat{}
		}
		// A bare identifier that names one of the scrutinee's variants is a
		// *variant pattern*, not a binding:
		//
		//     match s { Circle => ... }   // tests Shape::Circle
		//     match o { None => ... }     // tests Option::None
		//
		// Only the parenthesised spellings (`Circle(r)`, `Some(x)`) reach the
		// *ast.EnumPattern branch above, so the bare forms are lowered here.
		// This is the form the language documentation and examples/enums.kova
		// use, and it is what makes unqualified patterns participate in
		// exhaustiveness checking instead of silently binding every value.
		// Payload variants are matched on the discriminant alone; write
		// `Shape::Circle(r)` to bind a payload. Every other identifier — and
		// every identifier when the scrutinee is not an enum/Option/Result —
		// stays an irrefutable binding.
		if pat, ok := c.bareVariantPattern(ty, v.Name); ok {
			return pat
		}
		lv := &LocalVar{Name: v.Name, Type: ty, IsMut: v.IsMut, IsRef: v.IsRef, Index: c.scope.NewSlot(), Span: v.S}
		c.scope.Define(v.Name, &Symbol{Kind: SymLocal, Name: v.Name, Typ: ty, Var: lv, IsMut: v.IsMut, Span: v.S})
		return &IdentPat{Name: v.Name, Var: lv, IsMut: v.IsMut, IsRef: v.IsRef}
	case *ast.WildPattern:
		return &WildPat{}
	case *ast.LitPattern:
		return &LitPat{Value: c.checkExpr(v.Value)}
	case *ast.TuplePattern:
		return c.checkTuplePattern(v, ty)
	case *ast.EnumPattern:
		// First check if this is a built-in Result/Option variant.
		name := v.Path[len(v.Path)-1]
		switch name {
		case "Ok":
			// Ok(x) matches Result<T, E> with is_ok=1, binding x: T
			if ty == nil || !ty.IsResult() {
				c.bag.Error(diagnostics.ECall006, v.S, "Ok pattern requires a Result<T, E> scrutinee, got %s", ty)
				return &WildPat{Rejected: true}
			}
			var subs []Pattern
			okTy := ty.Elem
			if okTy == nil {
				okTy = c.prog.Types.Unit
			}
			for _, s := range v.Subs {
				subs = append(subs, c.checkPattern(s, okTy))
			}
			return &BuiltinVariantPat{Variant: "Ok", Subs: subs}
		case "Err":
			// Err(e) matches Result<T, E> with is_ok=0, binding e: E
			if ty == nil || !ty.IsResult() {
				c.bag.Error(diagnostics.ECall003, v.S, "Err pattern requires a Result<T, E> scrutinee, got %s", ty)
				return &WildPat{Rejected: true}
			}
			var subs []Pattern
			errTy := ty.Output
			if errTy == nil {
				errTy = c.prog.Types.Unit
			}
			for _, s := range v.Subs {
				subs = append(subs, c.checkPattern(s, errTy))
			}
			return &BuiltinVariantPat{Variant: "Err", Subs: subs}
		case "Some":
			// Some(x) matches Option<T> with is_some=1, binding x: T
			if ty == nil || !ty.IsOption() {
				c.bag.Error(diagnostics.ECall053, v.S, "Some pattern requires an Option<T> scrutinee, got %s", ty)
				return &WildPat{Rejected: true}
			}
			var subs []Pattern
			someTy := ty.Elem
			if someTy == nil {
				someTy = c.prog.Types.Unit
			}
			for _, s := range v.Subs {
				subs = append(subs, c.checkPattern(s, someTy))
			}
			return &BuiltinVariantPat{Variant: "Some", Subs: subs}
		case "None":
			// None matches Option<T> with is_some=0
			if ty == nil || !ty.IsOption() {
				c.bag.Error(diagnostics.ECall005, v.S, "None pattern requires an Option<T> scrutinee, got %s", ty)
				return &WildPat{Rejected: true}
			}
			return &BuiltinVariantPat{Variant: "None"}
		}
		// Fall through to user-defined enum lookup. The pattern must
		// belong to the scrutinee's enum when the scrutinee type is
		// known; the matched variant's field list then drives the
		// sub-pattern types and the binding arity.
		info, ok := c.resolveEnumScrutinee(v.S, v.Path, ty)
		if !ok {
			if ty == nil || ty.Kind == TypeEnum {
				c.bag.Error(diagnostics.ECall113, v.S, "unknown enum variant %s", joinPath(v.Path))
			}
			return &WildPat{Rejected: true}
		}
		// A pattern may carry a turbofish (`Shape::Circle[i32](r)`,
		// `Maybe::Just[i32](x)`). The scrutinee's type already determines the
		// variant's field types, so the arguments are validated (count for a
		// generic enum, resolvable type names) but do not drive the match.
		c.checkPatternTypeArgs(v, info.nt)
		vi := variantIndexByName(info.nt, name)
		if vi < 0 || vi >= len(info.variants) {
			c.bag.Error(diagnostics.ECall083, v.S, "enum %s has no variant %s", info.nt.Name, name)
			return &WildPat{Rejected: true}
		}
		variant := info.variants[vi]
		if !restArityOK(len(v.Subs), len(variant.Fields), v.HasRest) {
			c.bag.Error(diagnostics.ECall085, v.S, "enum variant %s::%s binds %d field(s), but the pattern has %d",
				info.nt.Name, variant.Name, len(variant.Fields), len(v.Subs))
			return &WildPat{Rejected: true}
		}
		var subs []Pattern
		for i, sub := range v.Subs {
			fi := RestFieldIndex(i, len(v.Subs), len(variant.Fields), v.HasRest, v.RestIndex)
			var ft *Type
			if fi >= 0 && fi < len(variant.Fields) {
				ft = variant.Fields[fi].Type
			}
			if ft == nil {
				ft = c.prog.Types.Unit
			}
			subs = append(subs, c.checkPattern(sub, ft))
		}
		return &EnumPat{Named: info.nt, Variant: vi, Subs: subs, IsUnit: v.IsUnit,
			HasRest: v.HasRest, RestIndex: v.RestIndex}
	case *ast.StructPattern:
		// `Shape::Rect { w, h }` is a struct-variant pattern: the path names
		// an enum and one of its variants, and the payload is bound by field
		// name (lowered to EnumPat, reordered into declaration order).
		if ent, eidx := c.structVariantOfPath(v.Path); ent != nil {
			return c.checkStructVariantPattern(v, ent, ty, eidx)
		}
		name := v.Path[len(v.Path)-1]
		if nt := c.lookupNamedType(v.Path); nt != nil {
			// Every field the pattern names must exist. This used to be silent
			// whenever the pattern also wrote `..`: the count was in range, so no
			// arity check fired, the emitter's lookup returned -1 and the field was
			// skipped - and a shorthand bound a unit-typed local that read `undef`.
			names := make([]string, 0, len(nt.Fields))
			for _, ff := range nt.Fields {
				names = append(names, ff.Name)
			}
			if bad, ok := unknownStructPatternField(v.Fields, names); ok {
				c.bag.Error(diagnostics.EUnpackField, bad.Span,
					"struct pattern %s names no field called `%s`; its fields are %s",
					name, bad.Name, strings.Join(names, ", "))
				// The pattern is rejected, but the arm body still names the fields
				// the author wrote; introduce them so the one mistake is reported
				// once rather than followed by `undefined name` for each of them.
				c.defineStructPatternPlaceholders(v.Fields, nt)
				return &WildPat{Rejected: true}
			}
			// A struct pattern must name every field, or say `..` to stand for
			// the ones it does not. Silently accepting a short pattern bound
			// nothing for the omitted fields, which is the same "accepted but
			// meaningless" shape as the missing tuple rest.
			if !v.HasRest && len(v.Fields) != len(nt.Fields) {
				c.bag.Error(diagnostics.ECall102, v.S, "struct pattern %s binds %d field(s), but %s has %d (use `..` to ignore the rest)",
					name, len(v.Fields), name, len(nt.Fields))
				return &WildPat{Rejected: true}
			}
			if v.HasRest && len(v.Fields) > len(nt.Fields) {
				c.bag.Error(diagnostics.ECall103, v.S, "struct pattern %s binds %d field(s), but %s has only %d",
					name, len(v.Fields), name, len(nt.Fields))
				return &WildPat{Rejected: true}
			}
			var fields []StructPatField
			for _, f := range v.Fields {
				var sub Pattern
				var lv *LocalVar
				if f.IsShorthand {
					// Bind a variable with the same name as the field
					ty := c.prog.Types.Unit
					for _, ff := range nt.Fields {
						if ff.Name == f.Name {
							ty = ff.Type
							break
						}
					}
					lv = &LocalVar{Name: f.Name, Type: ty, Index: c.scope.NewSlot(), Span: f.Span}
					c.scope.Define(f.Name, &Symbol{Kind: SymLocal, Name: f.Name, Typ: ty, Var: lv, Span: f.Span})
					sub = &IdentPat{Name: f.Name, Var: lv}
				} else {
					ty := c.prog.Types.Unit
					for _, ff := range nt.Fields {
						if ff.Name == f.Name {
							ty = ff.Type
							break
						}
					}
					sub = c.checkPattern(f.Sub, ty)
				}
				fields = append(fields, StructPatField{Name: f.Name, Sub: sub, Var: lv})
			}
			return &StructPat{Named: nt, Fields: fields, HasRest: v.HasRest}
		}
		c.bag.Error(diagnostics.ECall118, v.S, "unknown type %s", name)
		return &WildPat{Rejected: true}
	case *ast.OrPattern:
		// Every alternative must bind the same names at the same types, and all
		// of them must write the *same* variables: the arm body is compiled once,
		// so a binding per alternative would leave it reading a slot that the
		// alternative which matched never wrote (PRD p2-07 section 8). Before the
		// unification, `(0, y) | (y, 0) => y` matched the tuple, bound nothing
		// that the body read, and answered 0 for every input.
		if len(v.Alts) == 0 {
			return &WildPat{Rejected: true}
		}
		first := c.checkPattern(v.Alts[0], ty)
		return &OrPat{Alts: c.unifyOrAlternatives(v.Alts[1:], ty, first)}
	case *ast.ArrayPattern:
		// A bracketed sequence pattern in an arm (PRD p2-07). An arm may fail,
		// so unlike the `let` form of p2-05 the arity is the arm's run-time
		// length test rather than something that must be provable.
		return c.checkSeqPattern(v, ty)
	default:
		// No other ast.Pattern kind is lowered. This branch used to be a
		// silent `return &WildPat{}`, which turned every *unhandled* pattern
		// kind into an irrefutable wildcard with no diagnostic at all: the arm
		// then matched every value and swallowed all the arms after it at run
		// time, while the exhaustiveness pass counted it as a catch-all. That
		// is the same defect goal #18 removed from the other side, where a
		// *rejected* pattern was read as a catch-all.
		//
		// The only kind that can reach this branch today is *ast.RangePattern
		// (`1..=5 => ...`), which the parser does not produce, so the guard is
		// defensive: it exists so a future pattern form cannot be accepted
		// silently. Report the form instead, and hand back the same
		// `WildPat{Rejected: true}` placeholder the enum/builtin/struct
		// rejections above use, so the rest of the arm is still checked and
		// the placeholder is never mistaken for a catch-all.
		return c.unsupportedPattern(p)
	}
}

// RestFieldIndex maps the i-th sub-pattern of a rest-aware sequence pattern
// (a tuple pattern or an enum payload pattern) to the index of the field it
// binds. Without a rest the mapping is the identity. With a rest at position
// restIdx, the sub-patterns written before it bind the leading fields and the
// ones written after it bind the trailing fields, so
//
//	(a, ..)        // i=0 -> field 0
//	(.., b)        // i=0 -> field n-1
//	(a, .., b)     // i=0 -> field 0, i=1 -> field n-1
//
// nFields is the scrutinee's field count and nSubs the number of sub-patterns
// written (the rest is not one of them).
func RestFieldIndex(i, nSubs, nFields int, hasRest bool, restIdx int) int {
	if !hasRest {
		return i
	}
	if i < restIdx {
		return i
	}
	// A sub-pattern written after the rest binds one of the trailing fields:
	// the last sub binds the last field, the one before it the second-to-last,
	// and so on.
	return nFields - (nSubs - i)
}

// restArityOK reports whether a rest-aware sequence pattern binds a
// representable number of fields: a pattern without a rest must spell every
// field, while one with a rest may spell any subset (the rest stands for the
// remainder, including none).
func restArityOK(nSubs, nFields int, hasRest bool) bool {
	if hasRest {
		return nSubs-1 <= nFields
	}
	return nSubs == nFields
}

// checkTuplePattern checks a tuple pattern against its scrutinee type, honouring
// an optional `..` rest element.
//
// Before this, a tuple pattern was checked by passing the *whole tuple type* to
// every sub-pattern (so `(a, b)` typed `a` as the tuple itself) and the emitter
// never bound anything: the arm matched and then read `undef`. A tuple behind a
// reference is dereferenced here, exactly like struct field access, so
// `match &t { (a, b) => ... }` binds the fields of the pointed-to tuple.
func (c *checker) checkTuplePattern(v *ast.TuplePattern, ty *Type) Pattern {
	// An unknown scrutinee type (a nested pattern whose outer type could not be
	// resolved) stays lenient: check the sub-patterns and report nothing more.
	if ty == nil {
		var subs []Pattern
		for _, sub := range v.Subs {
			subs = append(subs, c.checkPattern(sub, nil))
		}
		return &TuplePat{Subs: subs, HasRest: v.HasRest, RestIndex: v.RestIndex}
	}
	for ty.Kind == TypeRef && ty.Elem != nil {
		ty = ty.Elem
	}
	if ty.Kind != TypeTuple {
		c.bag.Error(diagnostics.ECall108, v.S, "tuple pattern requires a tuple scrutinee, got %s", ty)
		return &WildPat{Rejected: true}
	}
	nFields := len(ty.Fields)
	if !restArityOK(len(v.Subs), nFields, v.HasRest) {
		if v.HasRest {
			c.bag.Error(diagnostics.ECall106, v.S, "tuple pattern binds %d element(s), but the scrutinee is a %d-tuple (the `..` stands for the remaining element(s))",
				len(v.Subs)-1, nFields)
		} else {
			c.bag.Error(diagnostics.ECall107, v.S, "tuple pattern binds %d element(s), but the scrutinee is a %d-tuple (use `..` to ignore the tail)",
				len(v.Subs), nFields)
		}
		return &WildPat{Rejected: true}
	}
	var subs []Pattern
	for i, sub := range v.Subs {
		fi := RestFieldIndex(i, len(v.Subs), nFields, v.HasRest, v.RestIndex)
		var ft *Type
		if fi >= 0 && fi < nFields {
			ft = ty.Fields[fi].Type
		}
		if ft == nil {
			ft = c.prog.Types.Unit
		}
		subs = append(subs, c.checkPattern(sub, ft))
	}
	return &TuplePat{Subs: subs, HasRest: v.HasRest, RestIndex: v.RestIndex}
}

// unsupportedPattern reports a pattern form that checkPattern does not handle
// at the pattern's own span and returns the `WildPat{Rejected: true}`
// placeholder used for every other rejected pattern.
func (c *checker) unsupportedPattern(p ast.Pattern) Pattern {
	var sp diagnostics.Span
	form := "unknown"
	if p != nil {
		sp = p.Span()
		form = patternFormName(p)
	}
	c.bag.Error(diagnostics.ECall119, sp, "unsupported pattern form %s", form)
	return &WildPat{Rejected: true}
}

// patternFormName names a pattern kind for the "unsupported pattern form"
// diagnostic and, for the kinds the language deliberately does not have, says
// what to write instead. A range pattern is the one form the checker does not
// lower; a range is expressed with an arm guard.
func patternFormName(p ast.Pattern) string {
	switch p.(type) {
	case *ast.RangePattern:
		return "`lo..=hi` range pattern; match a range with an arm guard such as `n if n >= lo && n <= hi`"
	}
	return fmt.Sprintf("%T", p)
}

// checkComprehension lowers [expr for x in iter if cond] to a Vec<T>.
// The result is a ComprehensionExpr HIR node that codegen lowers to
// a Vec::new + nested loops + push.
//
// The clauses nest left to right, and so do their scopes: clause i's variable is
// visible to clause i's filters and to every clause after it, which is what makes
// `[(x, y) for x in xs for y in ys]` and `[y for x in xs for y in ys if y > x]`
// mean what they read as. Each clause binds in a scope of its own rather than in
// the enclosing block, for two reasons that were both live defects before p2-10:
// the variable leaked afterwards, and a second comprehension (or a second clause)
// reusing the name kept the first one's variable - `Scope.Define` refuses to
// overwrite a name, so the new `LocalVar` was carried but never resolved, and the
// body read the previous loop's slot. `[x * 2 for x in [1, 2, 3]]` followed by
// `[x * 3 for x in [10, 20, 30]]` collected 9, 9, 9 instead of 30, 60, 90.
func (c *checker) checkComprehension(v *ast.ComprehensionExpr) Expr {
	// The parser requires at least one `for`, so an empty list can only come
	// from a hand-built node.
	if len(v.Clauses) == 0 {
		c.bag.Error(diagnostics.ECall079, v.S, "a comprehension needs at least one `for` clause")
		return &UnitLit{SpanV: v.S}
	}
	oldScope := c.scope
	defer func() { c.scope = oldScope }()
	clauses := make([]ComprehensionClause, 0, len(v.Clauses))
	for _, ac := range v.Clauses {
		// The iterable is resolved in the scope of the clauses before it, so a
		// later clause may walk something derived from an earlier variable
		// (`[.. for row in rows for cell in row]`).
		iter := c.checkExpr(ac.Iter)
		if !isForIterable(iter.Type()) {
			c.bag.Error(diagnostics.ECall079, iter.Span(),
				"a comprehension needs an iterable type (an array, a slice, a `Vec` or a string), but this is %s", iter.Type())
			return &UnitLit{SpanV: v.S}
		}
		elemTy := c.forElemType(iter.Type())
		c.scope = NewScope(c.scope)
		c.scope.Func = oldScope.Func
		// Only an identifier pattern is reduced to a variable here; the other
		// pattern shapes shared with `for` are not part of this PRD's surface.
		var lv *LocalVar
		if ip, ok := ac.Pattern.(*ast.IdentPattern); ok {
			lv = &LocalVar{Name: ip.Name, Type: elemTy, Index: c.scope.NewSlot(), Span: ip.S}
			c.scope.Define(ip.Name, &Symbol{Kind: SymLocal, Name: ip.Name, Typ: elemTy, Var: lv, Span: ip.S})
		}
		// The filters belong to their own clause: they run once per element
		// this clause produced, before any later clause is entered.
		filters := make([]Expr, 0, len(ac.Filters))
		for _, f := range ac.Filters {
			cond := c.checkExpr(f)
			// A filter is a condition, so it is checked exactly as an `if`
			// condition is (PRD section 8: "filters are evaluated in source
			// order and short-circuit the current element"). Reporting it in
			// the comprehension rather than silently accepting an `i32` keeps
			// the promise the `for` expression makes about its domain: a
			// non-bool guard is a type error, not a truthiness rule this
			// language does not have.
			if ct := cond.Type(); ct != nil && ct.Kind != TypeBool {
				c.bag.Error(diagnostics.EType021, cond.Span(),
					"comprehension filter must be bool, got %s", ct)
			}
			filters = append(filters, cond)
		}
		clauses = append(clauses, ComprehensionClause{Iter: iter, Var: lv, Filters: filters})
	}
	// Both expressions of a map entry see every clause's variable, so they are
	// checked in the innermost scope. The key goes first because it is written
	// first: a key that fails to resolve is reported where the reader wrote it,
	// ahead of anything the value expression would have said.
	var key Expr
	if v.Kind == ast.CompMap {
		if v.Key == nil {
			c.bag.Error(diagnostics.ECall079, v.S,
				"a map comprehension needs a key expression, as `{k: v for x in xs}`")
			return &UnitLit{SpanV: v.S}
		}
		key = c.checkExpr(v.Key)
	}
	val := c.checkExpr(v.Expr)
	valTy := val.Type()
	if valTy == nil {
		valTy = c.prog.Types.Unit
	}
	// The bracket decided the collection when the program was parsed, so the
	// result type is the one the form names rather than always a vector.
	var resultTy *Type
	switch v.Kind {
	case ast.CompSet:
		resultTy = c.prog.Types.makeSet(valTy)
	case ast.CompMap:
		keyTy := key.Type()
		if keyTy == nil {
			keyTy = c.prog.Types.Unit
		}
		resultTy = c.prog.Types.makeHashMap(keyTy, valTy)
	case ast.CompTuple:
		n, ok := c.tupleComprehensionLen(v, clauses)
		if !ok {
			return &UnitLit{SpanV: v.S}
		}
		fields := make([]Field, n)
		for i := range fields {
			fields[i] = Field{Name: strconv.Itoa(i), Type: valTy, Index: i}
		}
		resultTy = &Type{Kind: TypeTuple, Fields: fields, Size: 0, Align: 1}
	default:
		resultTy = c.prog.Types.makeVec(valTy)
	}
	return &ComprehensionExpr{
		SpanV:   v.S,
		Kind:    v.Kind,
		Key:     key,
		Expr:    val,
		Clauses: clauses,
		Ty:      resultTy,
	}
}

// tupleComprehensionLen is the length a tuple comprehension's result must have,
// and whether the source can supply one at all. A tuple's arity is part of its
// type, so the walk has to be known to run a fixed number of times before the
// program runs: an array's length is in its type, a `Vec`'s, a slice's and a
// string's are not. Everything the rule refuses is refused here, with the reason
// the reader needs, rather than reached at codegen as a zero-length aggregate.
//
// A tuple comprehension also takes exactly one clause. Two clauses are a cross
// product, whose length would be the product of two run-time lengths; there is no
// fixed tuple to build, and the list form already collects that shape.
func (c *checker) tupleComprehensionLen(v *ast.ComprehensionExpr, clauses []ComprehensionClause) (int, bool) {
	if len(clauses) != 1 {
		c.bag.Error(diagnostics.ECall079, v.S,
			"a tuple comprehension takes one `for` clause, because its length is its source's length; write a list comprehension for a cross product")
		return 0, false
	}
	// A filter makes the number of iterations a run-time count, which is exactly
	// what a tuple's type cannot express: the arity was already fixed at the
	// source's length, so a rejected element leaves its field unwritten and the
	// tuple holds a zero nobody asked for. Refuse the form instead of building
	// that tuple - `(x for x in [1, 2, 3] if x > 1)` used to print `2 3 0`.
	if n := len(clauses[0].Filters); n > 0 {
		c.bag.Error(diagnostics.ECall079, clauses[0].Filters[0].Span(),
			"a tuple comprehension cannot filter, because its length is its source's length and a filter makes that a run-time count; write a list comprehension and index the result")
		return 0, false
	}
	src := clauses[0].Iter.Type()
	if src == nil || src.Kind != TypeArray {
		c.bag.Error(diagnostics.ECall079, clauses[0].Iter.Span(),
			"a tuple comprehension needs a fixed-length source (an array, whose length is in its type), but this is %s; a `Vec`, a slice and a string have a length only at run time, so write a list comprehension and index the result", src)
		return 0, false
	}
	if src.Len <= 0 {
		c.bag.Error(diagnostics.ECall079, clauses[0].Iter.Span(),
			"a tuple comprehension needs a source with at least one element, but this array has length %d", src.Len)
		return 0, false
	}
	return src.Len, true
}

// selfOwnerNamed returns the NamedType that the `Self` spelling denotes in the
// current context: the monomorphised owner recorded by curSelfTy while a
// generic method's body is checked, else the enclosing function's impl owner.
// It returns nil outside an impl block (and for a free function), which is what
// lets `Self { .. }` outside an impl be rejected with one clear diagnostic.
func (c *checker) selfOwnerNamed() *NamedType {
	if c.curSelfTy != nil && c.curSelfTy.Named != nil {
		return c.curSelfTy.Named
	}
	if c.curFn != nil && c.curFn.Owner != nil {
		return c.curFn.Owner
	}
	return nil
}

// selfQualifiedPath rewrites a path whose leading segment is the `Self` keyword
// (`Self::assoc`, `Self::CONST`) to name the current impl owner, so it resolves
// exactly like the `Owner::assoc` spelling that the impl's associated items are
// registered under. The parser keeps the literal head segment "Self" (it cannot
// know the owner type), and this rewrite is what makes `Self::make()` reach the
// same `Symbols.Functions["Owner::make"]` entry as `Owner::make()`.
//
// A path that does not begin with `Self`, a one-segment `Self`, or a `Self`
// outside an impl (no owner in scope) is returned unchanged, so the ordinary
// resolution path - and its diagnostic - still applies. The rewrite is
// idempotent (after it the head segment is the owner name, never "Self"), so a
// body re-checked during monomorphization rewrites to the same path.
func (c *checker) selfQualifiedPath(path []string) []string {
	if len(path) < 2 || path[0] != "Self" {
		return path
	}
	nt := c.selfOwnerNamed()
	if nt == nil || nt.Name == "" {
		return path
	}
	out := make([]string, len(path))
	copy(out, path)
	out[0] = nt.Name
	return out
}

// checkStructLit lowers a struct literal like `Point { x: 3, y: 4 }`.
// explicitTypeArgsOrNil resolves the explicit turbofish type arguments of a
// struct literal (`Box2[i32] { v: 1 }`) against a generic declaration. It
// returns nil when the literal carries no turbofish, and also when the
// turbofish is unusable (a count mismatch or an unknown type is reported once
// here) so the caller simply falls back to inference.
func (c *checker) explicitTypeArgsOrNil(nt *NamedType, v *ast.StructLit, name string) []*Type {
	if len(v.TurbofishArgs) == 0 && len(v.TurbofishTypeArgs) == 0 {
		return nil
	}
	// Prefer the raw list (it keeps types and comptime values apart); fall back
	// to the type-only list for producers that populate only that one.
	var astTypes []ast.Type
	for _, a := range v.TurbofishArgs {
		if a.IsType && a.Type != nil {
			astTypes = append(astTypes, a.Type)
		}
	}
	if len(astTypes) == 0 {
		astTypes = v.TurbofishTypeArgs
	}
	// A const value parameter is not a type argument: `B[T, const N: usize]`
	// expects one type argument and one value, so counting every generic
	// parameter reported `expects 2 type argument(s), got 1` for `B[i32, 3]`.
	wantTypes := 0
	for _, gp := range nt.Generics {
		if !gp.IsComptimeValue {
			wantTypes++
		}
	}
	if len(astTypes) != wantTypes {
		c.bag.Error(diagnostics.ECall101, v.S, "struct `%s` expects %d type argument(s), got %d", name, wantTypes, len(astTypes))
		return nil
	}
	errsBefore := len(c.bag.Errors())
	out := make([]*Type, len(astTypes))
	for i, t := range astTypes {
		out[i] = c.resolveType(t)
	}
	if len(c.bag.Errors()) > errsBefore {
		return nil
	}
	return out
}

func (c *checker) checkStructLit(v *ast.StructLit) Expr {
	// `Shape::Rect { w: 3.0, h: 4.0 }` is a struct-variant literal, not a
	// struct literal: the path names an enum and one of its variants. It
	// lowers to the same EnumLit the positional form builds.
	if ent, eidx := c.structVariantOfPath(v.Path); ent != nil {
		return c.checkStructVariantLit(v, ent, eidx)
	}
	name := v.Path[len(v.Path)-1]
	var nt *NamedType
	if name == "Self" {
		// `Self { .. }` names the impl's owner type. The parser cannot know which
		// type that is, so it emits the literal path "Self" and the resolution
		// happens here, mirroring the `*ast.SelfType` case of resolveType: prefer
		// the monomorphised owner recorded in curSelfTy (set while a generic
		// method's body is checked, e.g. `Wrapper$i32` for `impl[T] Wrapper[T]`)
		// and fall back to the enclosing function's impl owner. Resolving to the
		// *generic* owner NamedType is what makes the generic-inference path below
		// work exactly as it does for the explicit `Wrapper[T] { .. }` spelling.
		nt = c.selfOwnerNamed()
		if nt == nil {
			c.bag.Error(diagnostics.ECall067, v.S, "`Self { .. }` is only valid inside an impl block")
			return &UnitLit{SpanV: v.S}
		}
		name = nt.Name
	} else {
		nt = c.lookupNamedType(v.Path)
		if nt == nil {
			c.bag.Error(diagnostics.ECall118, v.S, "unknown type %s", name)
			return &UnitLit{SpanV: v.S}
		}
	}
	if nt.Kind != NamedStruct {
		c.bag.Error(diagnostics.ECall002, v.S, "%s is not a struct", name)
		return &UnitLit{SpanV: v.S}
	}
	// If the struct is generic, infer type args from the type env or
	// from field values, then monomorphize.
	var ty *Type
	if len(nt.Generics) > 0 {
		// First try to get type args from the current type env.
		var typeArgs []*Type
		envHasAll := true
		for _, gp := range nt.Generics {
			t := c.lookupTypeParam(gp.Name)
			if t != nil && t.Kind != TypeTypeParam {
				typeArgs = append(typeArgs, t)
			} else {
				envHasAll = false
				break
			}
		}
		if ta := c.explicitTypeArgsOrNil(nt, v, name); ta != nil {
			// An explicit turbofish on the literal (`Box2[i32] { v: 1 }`) names the
			// type arguments directly, so it wins over inference from the env or
			// from the field values.
			env := make(map[string]*Type)
			ti := 0
			for _, gp := range nt.Generics {
				if gp.IsComptimeValue {
					continue
				}
				if ti < len(ta) {
					env[gp.Name] = ta[ti]
					ti++
				}
			}
			// `B[i32, 3] { .. }` names the const value explicitly, in the
			// same position the declaration lists it.
			explicitVals := make(map[string]int64)
			var rawVals []ast.Expr
			for _, a := range v.TurbofishArgs {
				if !a.IsType && a.Expr != nil {
					rawVals = append(rawVals, a.Expr)
				}
			}
			vi := 0
			for _, gp := range nt.Generics {
				if !gp.IsComptimeValue {
					continue
				}
				if vi < len(rawVals) {
					if val, ok := c.resolveComptimeIntOk(rawVals[vi]); ok {
						explicitVals[gp.Name] = val
					} else {
						c.bag.Error(diagnostics.EConstEval, v.S,
							"const generic argument %s cannot be evaluated at compile time", gp.Name)
					}
					vi++
				}
			}
			ty = c.monomorphizeStructWithComptime(nt, env, ta, explicitVals)
		} else if envHasAll {
			env := make(map[string]*Type)
			for i, gp := range nt.Generics {
				env[gp.Name] = typeArgs[i]
			}
			ty = c.monomorphizeStructWithEnv(nt, env, typeArgs)
		} else {
			// Infer type args from field values.
			checkedValues := make(map[string]Expr)
			for _, f := range v.Fields {
				checkedValues[f.Name] = c.checkExpr(f.Value)
			}
			// The struct's declaration may live in another module, so the
			// lookup is program-wide (see structDeclFor).
			var astFields []ast.FieldDecl
			if sd := c.structDeclFor(nt); sd != nil {
				astFields = sd.Fields
			}
			env := make(map[string]*Type)
			for _, gp := range nt.Generics {
				for _, af := range astFields {
					if pt, ok := af.Type.(*ast.PrimitiveType); ok && pt.Name == gp.Name {
						if val, ok := checkedValues[af.Name]; ok && val.Type() != nil {
							env[gp.Name] = val.Type()
							break
						}
					}
					if nt2, ok := af.Type.(*ast.NamedType); ok && len(nt2.Path) == 1 && nt2.Path[0] == gp.Name {
						if val, ok := checkedValues[af.Name]; ok && val.Type() != nil {
							env[gp.Name] = val.Type()
							break
						}
					}
				}
			}
			// A const generic parameter is bound by the length of the
			// array it types: in `struct Buffer[T, const N: usize] {
			// data: [T; N] }`, the literal `Buffer { data: [1, 2, 3] }`
			// supplies N = 3, exactly as the argument does at a call.
			comptimeVals := make(map[string]int64)
			allComptime := true
			for _, gp := range nt.Generics {
				if !gp.IsComptimeValue {
					continue
				}
				found := false
				for _, af := range astFields {
					at, ok := af.Type.(*ast.ArrayType)
					if !ok {
						continue
					}
					id, ok := at.Len.(*ast.Ident)
					if !ok || len(id.Path) != 1 || id.Path[0] != gp.Name {
						continue
					}
					val, ok := checkedValues[af.Name]
					if !ok || val.Type() == nil {
						continue
					}
					if vt := val.Type(); vt.Kind == TypeArray && vt.Len >= 0 {
						comptimeVals[gp.Name] = int64(vt.Len)
						found = true
						break
					}
				}
				if !found {
					if gp.DefaultValue != nil {
						comptimeVals[gp.Name] = *gp.DefaultValue
					} else {
						allComptime = false
					}
				}
			}
			typeArgs = nil
			allInferred := allComptime
			for _, gp := range nt.Generics {
				if gp.IsComptimeValue {
					continue
				}
				if t, ok := env[gp.Name]; ok {
					typeArgs = append(typeArgs, t)
				} else {
					allInferred = false
					break
				}
			}
			if allInferred {
				ty = c.monomorphizeStructWithComptime(nt, env, typeArgs, comptimeVals)
			} else {
				ty = c.namedType(nt)
			}
		}
	} else {
		ty = c.namedType(nt)
	}
	var fields []StructLitField
	seen := make(map[string]bool, len(v.Fields))
	// malformed records that this literal already reported a field it cannot
	// bind (an unknown name, or the same name twice). When that happens the set
	// of bound fields is not trustworthy, so the default filling below stays
	// quiet: it would otherwise add "missing field x" to a literal whose real
	// mistake is the field it got wrong, and one mistake would be reported
	// twice under two codes.
	malformed := false
	for _, f := range v.Fields {
		// A literal sets each field exactly once. Two values for one field
		// used to be accepted with the second silently winning, because the
		// emitter stores every named field and the later store overwrote the
		// earlier one (PRD p4-09 section 11, E-ARCH-FIELD).
		if seen[f.Name] {
			c.bag.Error(diagnostics.EArchField, f.Span,
				"field `%s` is given more than once in this `%s` construction: a literal sets each field exactly once",
				f.Name, name)
			malformed = true
			continue
		}
		seen[f.Name] = true
		// Find the field before the value is lowered, so the value can be
		// checked against the declared field type (see the retyping note below).
		var fld *Field
		for i := range nt.Fields {
			if nt.Fields[i].Name == f.Name {
				fld = &nt.Fields[i]
				break
			}
		}
		if fld == nil {
			c.bag.Error(diagnostics.ECall095, f.Span, "no field %s on %s", f.Name, name)
			malformed = true
			continue
		}
		// If the struct was monomorphized, find the corresponding field
		// in the monomorphized type so the field type is concrete.
		if ty != nil && ty != c.namedType(nt) {
			for i := range ty.Fields {
				if ty.Fields[i].Name == f.Name {
					fld2 := ty.Fields[i]
					fld = &fld2
					break
				}
			}
		}
		// The field's declared type is the type the value must have, so it is
		// threaded into the value exactly the way a `let` annotation is (see
		// expectExpr). Without it an unsuffixed integer literal kept its i32
		// default, so `Box { v: 7 }` with `v: u8` was rejected with "type
		// mismatch in `Box`: field `v` has type u8, but the value has type i32"
		// even though the same literal is accepted in every other annotated
		// position (`let v: u8 = 7`, a `u8` call argument, an element of
		// `[u8; 2]`); the suffixed `Box { v: 7u8 }` worked, which is what
		// pinned the disagreement with the documented rule. The comparison and
		// coercion in checkStructFieldValue are unchanged and still report a
		// value that genuinely does not fit (an out-of-range literal through
		// checkIntLitFits, a value of another type through the generic
		// mismatch).
		val := c.expectExpr(f.Value, fld.Type)
		val = c.checkStructFieldValue(name, f.Span, fld, val)
		fields = append(fields, StructLitField{Field: fld, Value: val})
	}
	// Apply the declared field defaults for every field this literal left out,
	// and reject a construction that omits a field with no default (PRD p4-09
	// sections 4, 8 and 12). Before this, an omitted field was simply never
	// stored: the emitter allocates the struct and stores only the fields the
	// literal names, so `struct V { x: i32 = 5 }` with `V {}` read whatever the
	// stack slot happened to hold - measured as 0 on this tree, which is why the
	// ignored default stayed invisible.
	declared := nt.Fields
	if ty != nil && ty.Kind == TypeStruct && len(ty.Fields) == len(nt.Fields) {
		declared = ty.Fields
	}
	for i := range declared {
		if malformed {
			break
		}
		df := declared[i]
		if seen[df.Name] {
			continue
		}
		if df.Default == nil {
			c.bag.Error(diagnostics.EArchMissing, v.S,
				"`%s` construction is missing required field `%s`: give it a value, or declare a default on the field (`%s: %s = <value>`) so omitting it means something",
				name, df.Name, df.Name, df.Type)
			continue
		}
		// The default is lowered by exactly the path an explicit field value
		// takes, so a default of a convertible type (an unsuffixed literal in a
		// sized field, `"text"` in a `String` field) is coerced instead of being
		// stored at its own type. `title: String = "untitled"` reached the
		// backend as a `{ ptr, i64 }` value in a `{ ptr, i64, i64 }` slot before
		// this (`e-CLI-004`: "'%sval2.21' defined with type '{ ptr, i64 }' but
		// expected '{ ptr, i64, i64 }'"), because checking the default with
		// expectExpr alone only retypes the literal, it does not convert it.
		val := c.expectExpr(df.Default, df.Type)
		if val == nil {
			continue
		}
		if at := val.Type(); at != nil && df.Type != nil &&
			!c.assignable(at, df.Type) && !c.payloadConvertible(at, df.Type) {
			c.bag.Error(diagnostics.EArchDefault, v.S,
				"the default for field `%s` of `%s` has type %s, but the field has type %s",
				df.Name, name, at, df.Type)
			continue
		}
		val = c.checkStructFieldValue(name, v.S, &declared[i], val)
		fields = append(fields, StructLitField{Field: &declared[i], Value: val})
	}
	return &StructLit{SpanV: v.S, Named: nt, Fields: fields, Ty: ty}
}

// checkStructFieldValue checks one struct-literal initialiser against the
// declared type of the field it fills and returns the value to store.
//
// Field values used to be stored without being compared with the field type at
// all, so `P { n: 9000000000 }` with `n: i32` type-checked cleanly and the
// backend put the constant into an i32 slot: it printed 410065408, the low 32
// bits of 0x218711A00 - exactly the truncation the literal typing rule removes
// in every other position. An out-of-range literal now gets the precise
// diagnostic, a value that needs a supported conversion (integer widening,
// &str -> String, concrete -> dyn Trait) is coerced the same way a call
// argument is, and any other mismatch is reported here instead of reaching the
// backend as ill-typed LLVM IR (`P { n: x }` with `x: i64` used to fail in llc
// with "'%ld.4' defined with type 'i64' but expected 'i32'").
func (c *checker) checkStructFieldValue(structName string, span diagnostics.Span, fld *Field, val Expr) Expr {
	if fld == nil || fld.Type == nil || val == nil {
		return val
	}
	ft := fld.Type
	c.checkIntLitFits(val, ft)
	at := val.Type()
	switch {
	case at == nil:
		// error recovery: accept
	case c.assignable(at, ft):
		return c.tryCoerce(val, ft)
	case c.payloadConvertible(at, ft):
		return c.tryCoerce(val, ft)
	case c.intLitDoesNotFit(val, ft):
		// checkIntLitFits already reported this literal against this field
		// type; the generic message would only repeat it.
	default:
		// A byte string in a text field says what it is rather than naming the
		// two types (PRD p3-06 section 12).
		if c.byteStringAsText(val, ft, span) {
			return val
		}
		c.bag.Error(diagnostics.ECall110, span, "type mismatch in `%s`: field `%s` has type %s, but the value has type %s",
			structName, fld.Name, ft, at)
	}
	return val
}

func (c *checker) checkMacro(v *ast.MacroCallExpr) Expr {
	// First, try @func_macro functions (user-defined function-like proc macros).
	// These are compile-time callable and substitute a generated expression
	// at the call site. They take precedence over built-in macros so users
	// can override or extend the macro set without modifying the compiler.
	if c.prog.UserMacros != nil && c.prog.UserMacros.LookupFunc(v.Name) != nil {
		// Render the args as source text. For v1 we only support
		// single-string-literal args.
		argsText := renderMacroArgs(v.Args)
		expanded, errMsg := meta.InvokeUserFuncMacro(c.prog.UserMacros, c.prog.ProcMacros, v.Name, argsText, c.bag)
		if errMsg != "" {
			c.bag.Error(diagnostics.ECall001, v.S, "%s", errMsg)
			return &UnitLit{SpanV: v.S}
		}
		if expanded != nil {
			return c.checkExpr(expanded)
		}
	}
	// Next, try @proc_macro functions (legacy, literal-returning).
	if c.prog.ProcMacros != nil && c.prog.ProcMacros.Lookup(v.Name) != nil {
		expanded, errMsg := meta.ExpandProcMacro(c.prog.ProcMacros, v.Name, v.Args, c.bag)
		if errMsg != "" {
			c.bag.Error(diagnostics.ECall001, v.S, "%s", errMsg)
			return &UnitLit{SpanV: v.S}
		}
		if expanded != nil {
			return c.checkExpr(expanded)
		}
	}
	// Next try user-defined declarative macros from the macro table
	if c.prog.Macros != nil {
		if md := c.prog.Macros.Lookup(v.Name); md != nil {
			expanded, errMsg := meta.ExpandMacro(md, v.Args)
			if errMsg != "" {
				c.bag.Error(diagnostics.ECall001, v.S, "%s", errMsg)
				return &UnitLit{SpanV: v.S}
			}
			// Recursively check the expanded expression
			return c.checkExpr(expanded)
		}
	}
	// Built-in macros
	switch v.Name {
	case "println", "print", "eprintln", "eprint":
		// equivalent to built-in
		args := make([]Expr, len(v.Args))
		for i, a := range v.Args {
			args[i] = c.checkExpr(a)
		}
		return &BuiltinExpr{SpanV: v.S, Name: v.Name, Args: args, Ty: c.prog.Types.Unit}
	case "vec":
		// Build an array literal from the args
		elems := make([]Expr, len(v.Args))
		var elemTy *Type
		for i, a := range v.Args {
			elems[i] = c.checkExpr(a)
			if elemTy == nil {
				elemTy = elems[i].Type()
			}
		}
		if elemTy == nil {
			elemTy = c.prog.Types.Unit
		}
		return &ArrayLit{SpanV: v.S, Elems: elems, Ty: c.prog.Types.makeArray(elemTy, len(elems))}
	case "format":
		// Same as f-string: returns a String
		if len(v.Args) > 0 {
			first := c.checkExpr(v.Args[0])
			if is, ok := first.(*StringLit); ok {
				return &StringLit{SpanV: v.S, Val: is.Val, Ty: c.prog.Types.String, Index: is.Index}
			}
		}
	}
	c.bag.Error(diagnostics.ECall115, v.S, "unknown macro %s", v.Name)
	return &UnitLit{SpanV: v.S}
}

// assocDotIndex reports whether an index expression's receiver is written
// `Type.member` - the shape checkField has already rejected with E-TYPE-046.
// The test is the same one checkField makes, on the same receiver, so a
// subscript on a real value's field (`s.items[0]`) is never mistaken for a
// type's associated function.
func (c *checker) assocDotIndex(recv ast.Expr) bool {
	fe, ok := recv.(*ast.FieldExpr)
	if !ok {
		return false
	}
	_, isType := c.typeNameInValuePosition(fe.Recv)
	return isType
}

