# 11 — Conformance, Deviations, and Evidence

This chapter is the audit trail for the specification. It states what
conformance means, maps each normative area to executable evidence, records
every known deviation between the specification's ideal rules and the reference
implementation, and lists the features that are deliberately unsupported in
Kova v1.

The key words MUST, MUST NOT, SHOULD, SHOULD NOT, and MAY are used as described
in chapter 00.

## 1. Conformance classes

An implementation conforms to this specification when it satisfies all three
classes:

1. **Positive conformance.** It accepts every program in the positive
   conformance set and produces the specified observable behavior.
2. **Negative conformance.** It rejects every program in the negative
   conformance set with the specified diagnostic code (chapter 09 §4).
3. **Specification-example conformance.** Every complete program marked
   `<!-- kova:program -->` in this specification is accepted and, where an
   expected output is given, produces it.

The reference positive sets are:

- `tests/integration/` — one `.kova` program per condition, with an
  `.expected` file for output and optional `.stdin` input;
- `tests/acceptance/` — multi-file programs and end-to-end scenarios, with
  `.expected` files;
- the complete programs in this specification.

The reference negative set is the subset of the integration and acceptance
programs whose `.expected` file names an error code, plus the negative tests
under `pkg/**/*_test.go`.

A feature is **conforming** only when this specification states its rule, at
least one executable test exercises it, and the test passes on the reference
compiler. A feature that is implemented but unspecified is a documentation
defect; a feature that is specified but unimplemented is a conformance defect.
Both are recorded in §5 and §6.

## 2. Running the conformance suites

From the repository root:

```sh
# Unit tests for the compiler packages (lexer, parser, sema, codegen,
# diagnostics, modules, harness).
make test

# Integration programs: compile and run every tests/integration/*.kova,
# compare stdout with the .expected file, and check negative fixtures.
make test-integration

# Acceptance programs: multi-file and end-to-end scenarios.
make test-acceptance

# The specification's own marked examples, plus the three suites above.
spec/check.sh
```

`spec/check.sh` accepts the flags `--spec`, `--unit`, `--integration`,
`--acceptance`, and `--all` (the default). It builds the compiler if
`KOVA`/`./kova` is not already available, extracts every marked program into a
temporary directory, runs `kova check` on it, and then runs the selected
suites. A marked program that declares `fn main` is also run with `kova run`
when the marker includes an expected output:

```markdown
<!-- kova:program -->
<!-- kova:output
hello
-->
```kova
fn main() {
    println("hello")
}
```
```

The extractor writes each program to its own temporary directory, so a program
that uses `mod` or `use std::*` is checked with the same module loader as a
normal project. A marked program that does not compile is a specification
defect and fails the script.

## 3. Feature-to-evidence matrix

The matrix names representative evidence, not every test. A wildcard means the
whole family exists; the family is listed in §4.

### 3.1 Lexical structure (chapter 01)

| Feature | Status | Evidence |
| --- | --- | --- |
| Whitespace, line and block comments | Supported | `pkg/lexer/*_test.go`; every integration program |
| Identifiers, keywords, operators | Supported | `pkg/lexer/*_test.go`; `pkg/parser/*_test.go` |
| Integer literals, bases, separators, suffixes | Supported | `test_int_literal_*`, `test_int_suffix_*`, `test_annotated_int_*` |
| Float literals and suffixes | Supported | `test_float_literal_whole_number`, `pkg/lexer` tests |
| Char and string literals, escapes | Supported | `test_string_escapes`; `TestLexCharLiterals`, `TestLexUnclosedChar` in `pkg/lexer` |
| Raw and byte strings | Supported | `test_raw_and_byte_strings`, `test_raw_string_*`, `test_byte_string_*` |
| f-strings and format specs | Supported | `test_interp_*`, `test_panic_formatted` |
| Lexical diagnostics | Supported | `E-LEX-*` tests in `pkg/lexer/*_test.go` |

### 3.2 Grammar (chapter 02)

| Feature | Status | Evidence |
| --- | --- | --- |
| Complete item/statement/expression grammar | Supported | `pkg/parser/*_test.go`; every integration program |
| Bracket generics, turbofish | Supported | `test_turbofish`, `test_turbofish_pattern`, `test_parser_angle_generics` |
| Angle generics in type position | Supported (compatibility spelling) | `test_parser_angle_generics` |
| Operator precedence and associativity | Supported | `pkg/parser` precedence tests; arithmetic integration tests |
| Newline/semicolon rules | Supported | `pkg/parser` tests; integration programs |
| Parse recovery and error limit | Supported | `pkg/parser/parser_repeat_test.go`, `E-PARSE-023` |
| Reserved-but-unparsed words (`ref`, `unreachable`) | Rejected | `E-PARSE-016` probes; chapter 02 §12 |

### 3.3 Types (chapter 03)

| Feature | Status | Evidence |
| --- | --- | --- |
| Primitive types and layouts | Supported | `test_int_literal_*`, `test_mixed_width_arith*`, `test_zero_sized_return` |
| Tuples and tuple fields | Supported | `test_tuple_*`, `test_tuple_nested_field_*` |
| Arrays and fixed lengths | Supported | `test_array_*`, `test_array_repeat*`, `test_array_literal_jagged*` |
| Structs, fields, defaults | Supported | `archetype_*`, `test_generic_struct_*`, `test_struct_pattern_*` |
| Enums and variants | Supported | `test_enum_payload_*`, `test_enum_struct_variant*`, `test_exhaustive_*` |
| Explicit constructor type arguments, bracket and angle spelling | Supported | `program1_generic_constructors*`, `test_generic_ctor_angle_style*`, `pkg/parser/parser_angle_turbofish_test.go` |
| Nested payload coverage in exhaustiveness | Supported | `program3_nested_*`, `test_match_nested_*`, `pkg/sema/checker_exhaustive_nested.go` |
| A user type named `Value` | Supported | `program2_user_enums_value_shadowing`, `test_enum_value_shadows_builtin` |
| Traits, impls, static and vtable dispatch | Supported (no default bodies) | `test_trait_*`, `test_dyn_*`, `test_fn_trait_*` |
| Generic functions, structs, enums, methods | Supported | `test_generic_*`, `test_turbofish*` |
| `where` clauses and bounds | Supported (function/method bounds) | `test_where_*`, `test_generic_with_trait` |
| Associated types | Supported | `test_assoc_*`, `ergonomics_associated_types` |
| Const generics | Supported | `test_const_generic*`, `ergonomics_const_generics` |
| Type aliases | Supported | `test_type_alias_*` |
| `dyn Trait` and upcasting | Supported | `test_trait_upcast*`, `test_assign_dyn_trait*` |
| Assignability, coercions, return boundaries | Supported (with deviations) | `test_return_*`, `test_trailing_return_*`, `test_from_*` |

### 3.4 Expressions (chapter 04)

| Feature | Status | Evidence |
| --- | --- | --- |
| Literals, arrays, tuples, structs | Supported | `test_array_*`, `test_tuple_*`, `archetype_*` |
| Arithmetic and comparison | Supported | `test_mixed_width_arith*`, `test_annotated_int_*` |
| String `+` and comparison | Supported | `test_string_plus_*`, `test_string_compare`, `test_string_minus` |
| Calls, named arguments, defaults | Supported | `test_named_args_*`, `keyword_args*`, `test_default_args_*` |
| Field, index, slice | Supported (index unchecked) | `test_index_*`, `test_slice_*`, `test_array_index_*` |
| `if`/`match` as expressions | Supported | `test_if_value_*`, `test_match_*` |
| `for` expressions and comprehensions | Supported | `test_for_expr_*`, `test_comprehension_*` |
| Closures and captures | Supported | `test_closure_*`, `test_closures_combined` |
| Async/`await` | Supported (no real suspension) | `test_async_*`, `p4_01_async_await` |
| `?` operator and error conversion | Supported (`Result` only) | `test_from_*`, `test_std_result*`, `program4_error_conversion*` |
| `try`/`catch`/`finally` | Supported | `test_try_catch_*`, `ergonomics_try_catch` |
| `with` statements | Supported | `test_with_*`, `ergonomics_context_managers` |
| Slicing and UTF-8 boundaries | Supported | `test_slice_*`, `ergonomics_slicing` |

### 3.5 Items and statements (chapter 05)

| Feature | Status | Evidence |
| --- | --- | --- |
| Functions, parameters, defaults, named args | Supported | `test_generic_fn_basic`, `test_default_args_*`, `test_named_args_*` |
| `async fn`, `extern fn`, `comptime fn` | Supported (with limits) | `test_async_*`, `test_comptime_*`, `TestExternFn`, `TestParseExternFunction` |
| Structs, enums, traits, impls | Supported | `test_generic_struct_*`, `test_enum_*`, `test_trait_*` |
| Constants and const evaluation | Supported | `test_const_items`, `test_const_item_*`, `test_const_generic*` |
| Statics | Supported (constant initializer, no owned heap type) | `test_static_state`, `test_static_owned_rejected`; chapter 05 §8 |
| Macros and metaprogramming | Supported | `test_macro_*`, `test_func_macro`, `test_attr_macro*`, `test_proc_macro*` |
| Decorators | Supported | `test_decorator_*`, `ergonomics_decorators` |
| Derives | Supported | `test_derive_*` |
| Statements, blocks, scopes | Supported | `test_bare_block*`, integration programs |
| Patterns and destructuring | Supported (with limits) | `test_unpack_*`, `test_match_*`, `test_struct_pattern_*` |

### 3.6 Modules (chapter 06)

| Feature | Status | Evidence |
| --- | --- | --- |
| File modules and `mod name;` | Supported | `test_module_imports*`, `test_inline_mod`, `nova_basic` |
| Inline modules and nesting | Supported | `test_inline_mod`, `test_dup_inline_module`, `nova_nested` |
| `use` trees, groups, aliases, re-exports | Supported | `test_use*`, `program5_use_tree`, `program5_use_path_prefixes` |
| Path prefixes (`nova::`, `super::`, `self::`) | Supported | `program5_use_path_prefixes`, `pkg/sema/use_tree_test.go` |
| Cycles and missing modules | Supported | `program5_cycle_*`, `test_module_import_unknown_std` |
| Shared dependencies (a diamond, not a cycle) | Supported | `program5_imports_shared`, `test_import_shared_dependency` |
| Visibility | Partial | `private_type_xmod`, `pub_type_xmod`; chapter 06 §12 |
| Flat walk mode | Supported | `pkg/modloader` walk tests; chapter 06 §8 |
| Standard-library loading | Supported | `test_module_import_fs`, `test_module_import_io`, `e2e_nested_std_module` |

### 3.7 Memory and ownership (chapter 07)

| Feature | Status | Evidence |
| --- | --- | --- |
| Assignment and use after assignment | Supported | `test_ref_assignment_keeps_source`, `test_ref_reassign`, `test_unpack_move` |
| Shared and mutable references, overlapping | Supported | `test_ref_single_mut_ok`, `test_ref_multiple_shared_ok`, `test_ref_alias_shares_buffer` |
| References across blocks and control flow | Supported | `test_ref_nested_block`, `test_ref_mut_in_nested_block`, `test_ref_branch_else_ok` |
| Captured locals outliving their frame | Supported | `test_closure_return_byref_capture`, `test_closure_capture_mutates_outer` |
| Closure captures (by reference and `move`) | Supported | `test_closure_*` |
| Garbage collection | Supported | `test_gc_*` |
| `with` release order and edges | Supported | `test_with_*` |
| Panics and traps | Supported | `test_panic_*`, `test_assert_*`, `test_slice_runtime_*` |

### 3.8 Runtime and ABI (chapter 08)

| Feature | Status | Evidence |
| --- | --- | --- |
| Driver commands and options | Supported | `pkg/harness/cli_*_test.go` |
| `main` wrapper and exit status | Supported | `pkg/harness`, `test_kova_identity` |
| Symbol naming and monomorphization | Supported | `pkg/sema` mangle tests; `test_generic_*` |
| C ABI `extern` functions | Supported | `TestExternFn` in `pkg/e2e`, `TestParseExternFunction` in `pkg/parser` |
| Runtime library interface | Supported | `std/runtime/*.kova`, `pkg/rtsrc/rtsrc_test.go`, `pkg/codegen/llvm` tests |
| Builtins | Supported | `test_assert_*`, `test_panic_*`, `test_std_hello` |
| Futures and async execution | Supported (synchronous) | `test_async_*`, `p4_01_async_await` |
| Traps and process termination | Supported | `test_panic_runtime`, `test_slice_runtime_*` |
| Toolchain lookup | Supported | `pkg/harness/cli_*_test.go`, `requireTool` in `pkg/harness/harness_test.go` |

### 3.9 Diagnostics (chapter 09)

| Feature | Status | Evidence |
| --- | --- | --- |
| Rendered form, notes, related spans | Supported | `pkg/diagnostics/diagnostics_test.go`; borrow integration fixtures |
| Registry, grammar, stability | Supported | `pkg/diagnostics/codes_test.go` |
| Severity and exit behavior | Supported | `pkg/harness/cli_*_test.go`; negative fixtures |
| Parse limit and recovery | Supported | `pkg/parser/parser_repeat_test.go` |
| Complete code registry | Supported | Appendix A of chapter 09; `TestEveryRegisteredCodeIsEmitted` |

### 3.10 Standard library (chapter 10)

| Feature | Status | Evidence |
| --- | --- | --- |
| `std::collections` | Supported (`Vec[i32]`) | `test_std_collections`, `test_cross_module_collections` |
| `std::context` | Supported | `test_with_*`, `ergonomics_context_managers` |
| `std::fs` | Supported | `test_std_fs`, `test_fs_result_api`, `e2e_fs_read_write` |
| `std::io` | Supported | `test_module_import_io`, `e2e_io_*`, `program6_*`, `program7_end_to_end` |
| `std::result` | Documentation only | chapter 10 §6 |
| `std::string` | Supported | `test_std_string*`, `test_utf8_validation`, `e2e_utf8_validation` |
| `std::net::tcp`, `std::crypto::hash::sha256` | Placeholders | `e2e_nested_std_module`, `test_nested_std_*` |
| `String`, `Vec`, `HashMap`, `Set`, `Option`, `Result` methods | Supported (with deviations) | `test_string_*`, `test_vec_*`, `test_hashmap_*`, `test_set_basic`, `test_option_basic`, `test_result_basic` |

## 4. Test families

The following families are the bulk of the executable evidence. A family name
stands for every file matching the pattern.

| Family | Covers |
| --- | --- |
| `test_ref_*` | assignment, references, overlapping references, allocation sharing |
| `test_gc_*` | allocation, retention, collection, stress |
| `test_closure_*` | capture, move, inference, returns, escape |
| `test_generic_*`, `test_turbofish*` | generic declarations, inference, arity, monomorphization |
| `test_where_*`, `test_assoc_*` | bounds, predicates, associated types |
| `test_trait_*`, `test_dyn_*`, `test_fn_trait_*` | traits, impls, objects, dispatch, upcasting |
| `test_enum_*`, `test_exhaustive_*`, `test_match_*` | enum layout, variants, patterns, exhaustiveness |
| `test_unpack_*`, `test_struct_pattern_*`, `test_tuple_pattern_*` | destructuring and patterns |
| `test_try_catch_*`, `test_try_*` | `try`/`catch`/`finally` |
| `test_with_*` | context managers and release edges |
| `test_async_*`, `p4_01_async_await` | async functions, closures, `await`, futures |
| `test_slice_*` | slicing, bounds, UTF-8 cuts |
| `test_string_*`, `test_interp_*` | strings, f-strings, formatting |
| `test_vec_*`, `test_hashmap_*`, `test_set_*`, `test_option_*`, `test_result_*` | built-in containers and types |
| `test_std_*`, `e2e_*` | standard library and end-to-end programs |
| `test_module_*`, `test_inline_mod`, `program5_*` | modules, imports, paths, cycles |
| `test_macro_*`, `test_derive_*`, `test_decorator_*`, `test_proc_macro*` | metaprogramming |
| `test_int_*`, `test_float_*`, `test_mixed_width_arith*` | numeric literals, types, arithmetic |
| `test_named_args_*`, `keyword_args*`, `test_default_args_*` | call arguments and defaults |

The package tests add evidence the integration runner cannot express:

- `pkg/lexer/*_test.go` — token spans, literal decoding, lexical diagnostics;
- `pkg/parser/*_test.go` — grammar, precedence, recovery, turbofish;
- `pkg/sema/*_test.go` — type rules, bounds, traits, captures, modules;
- `pkg/codegen/llvm/*_test.go` — IR shape, layout, lowering, traps;
- `pkg/diagnostics/*_test.go` — registry integrity and rendering;
- `pkg/modloader/*_test.go` — discovery, search order, cycles, walk mode;
- `pkg/harness/*_test.go` — CLI behavior, runtime lookup, std search.

## 5. Implementation status

| Area | Status | Notes |
| --- | --- | --- |
| Lexing and parsing | Complete | The grammar of chapter 02 is accepted, including compatibility spellings. |
| Type checking | Complete for the specified rules | Assignability and reference/function-pointer compatibility are looser than the ideal rules (§6.3). |
| Traits and dynamic dispatch | Complete for static and vtable dispatch | Trait default bodies are rejected; object safety is checked. |
| Generics and monomorphization | Complete | Bounds are enforced for function/method calls; struct/enum instantiation bounds are not. |
| Const generics and compile-time evaluation | Complete for the specified forms | Limit of 1024 iterations for `comptime for`. |
| Memory and references | Complete for the specified rules | No borrow checker: assignment, arguments and projections never invalidate a source; overlapping references are accepted; captured locals are moved onto the managed heap. |
| Modules and imports | Complete for the specified rules | Visibility is partial; glob imports disabled; flat walk does not follow `mod`. |
| Runtime and ABI | Complete for x86-64 Linux | Native only; C ABI only; synchronous futures. |
| `std::convert::From` for user-defined error conversion | Supported | `program4_error_conversion_std`, `test_from_std_conversion` |
| Standard library | Partial | `std::result` is empty; `tcp` and `sha256` are placeholders; no env/process/time/math. |
| Diagnostics | Complete for the registered set | Registry is stable; messages are not. |

### 5.1 The reference implementation is stage-0, and stage-0 is a bootstrap

The compiler these tables describe is **stage-0**: a compiler for Kova written in
Go (`cmd/kova`, `pkg/...`). Every MUST in this specification is currently judged
against it, and it is the only compiler that exists — but it is explicitly a
*bootstrap*, not a target the language is committed to being implemented in.

The intended end state is a compiler written in Kova, built in three stages:

| Stage | Produced by | What it is |
| --- | --- | --- |
| stage-0 | `make build` (Go) | the bootstrap compiler in this repository |
| stage-1 | stage-0 compiling the Kova compiler source | the first Kova-hosted compiler |
| stage-2 | stage-1 compiling the same source | the fixed point: stage-1 and stage-2 MUST agree |

Conformance of a hosted compiler is judged by agreement with stage-0, not by
re-reading this specification: for every fixture, stage-1 MUST produce the same
token stream and AST dump (`compiler/PARITY.md`), the same diagnostics
(`compiler/PARITY-SEMA.md`), and byte-identical emitted IR.

What exists today, and is checked by the test suite:

- `compiler/ast.kova` and `compiler/ast.shape`, the AST mirror generated from
  `pkg/ast` and `pkg/diagnostics` by `cmd/astgen` and kept fresh by `make test`
  (the generator's `-check` mode fails when the mirror has drifted);
- `compiler/ast_selftest.kova`, a Kova program that builds, reads back and
  matches a nested tree, so the mirror is proven usable rather than merely
  parseable (`pkg/harness/ast_mirror_test.go`);
- the parity contracts above, with the stage-0 side implemented by
  `pkg/frontdump`/`cmd/frontdump` and `pkg/semadump`, so a Kova front end can be
  compared against stage-0 byte for byte before it can compile anything.

What does not exist yet: a Kova lexer, parser, semantic analyzer or emitter.
There is therefore no stage-1 binary, no `scripts/bootstrap.sh`, and no way to
build a self-hosted compiler today. `make build` produces stage-0 only. The
three-stage table above is the requirement a hosted compiler must satisfy; it is
not a description of a build you can run in this tree yet.

## 6. Deviations

This section consolidates the deviations recorded in chapters 03–10. Each is a
property of the reference implementation that a conforming program MUST NOT
depend on. An implementation that claims conformance to this specification MAY
fix a deviation only by updating the affected chapter and this list.

### 6.1 Types and conversions

1. `i128`/`u128` are recognized names but resolve to `()`.
2. `f16` has a type kind and representation but no literal suffix and no
   assignment from an `f64` literal; `f128` resolves to `()`.
3. Reference assignability is not structural: any `&T` is assignable to any
   `&U`, including `&mut T` to `&T` and the reverse. Write the exact reference
   type.
4. Function-pointer assignability is not structural in `let`/assignment; any
   `fn` type is assignable to any other. Closure-to-`fn` coercions do check the
   signature.
5. `as` was unchecked for non-numeric conversions; it is now validated, so a
   cast pair the backend has no conversion for is `E-TYPE-045` instead of a
   module llc rejects (`"x" as char`, `true as char`) or a value read from an
   uninitialised slot (`() as char`). A cast to an aggregate is rejected rather
   than emitted as a pass-through, even when the two aggregates are identical.
6. `null` parses but is unresolved; there is no null value.
7. Pointers cannot be dereferenced; `*T` is an opaque address type.
8. Struct and enum bounds are not enforced at instantiation; function and
   method bounds are.
9. Variadic type parameters (`...T`) have no variadic semantics.
10. `String`/`&str` compatibility inside containers is weaker than identity.
11. There is no `repr`, no lifetimes, no `?Sized`, no unsized types, and no
    variance.
12. Trait default method bodies are rejected (`E-TRAIT-DEFAULT`).

### 6.2 Expressions and control flow

13. `&&` and `||` do not short-circuit, and the checker does not enforce
    `bool` operands.
14. Unary `-` and `!` do not validate their operand types; `-true` is accepted
    and `!5` is a bitwise complement.
15. `Vec` cannot be indexed directly (`v[i]` is `E-CALL-077`); use
    `v[..][i]` or `.get`.
16. `?` accepts only `Result`, not `Option`.
17. `break` never carries a value (`E-EXPR-BREAK`).
18. `try` catch dispatch is static by error type, not a runtime exception
    mechanism.
19. `with` is a statement, not an expression.
20. Capturing closure-to-`fn` coercion uses one global slot per coercion site.
21. Closure escape is diagnosed only at `return`, not through every container
    or global.
22. Futures never answer `Pending`; a no-await `async fn` is sync-downgraded
    to return `T`.
23. There is no structural equality for structs or enums.
24. Integer overflow is not trapped; division by zero is undefined at the LLVM
    level.

### 6.3 Items, statements, and names

25. Mutability is not enforced: assigning to a binding declared without `mut`
    is accepted.
26. `break`/`continue` outside a loop are not diagnosed.
27. A bare `return` in a non-unit function is accepted and returns a zero
    value.
28. A missing `main`, or a `main` with parameters, is not diagnosed by
    `check`; the failure appears at link time.
29. `static` is implemented for constant initializers; a static may not hold an owned heap type, because a global owner would never be released.
30. Associated constants are not readable (`T::N` is undefined); only
    `MAX`/`MIN` on primitive integer types work.
31. Duplicate function definitions are not rejected by `check`; the backend
    fails when it emits two symbols.
32. Duplicate struct field names are not rejected.
33. A `for` pattern other than a single identifier binds nothing.
34. A non-iterable `for` domain silently runs zero times in statement
    position.
35. Struct field visibility is not enforced; field-level `pub` has no effect.
36. `mut` inside a pattern is not parsed (`let (mut a, b)` is a parse error);
    only `let mut` before the whole pattern is accepted.
37. Loop labels are not supported.
38. Range patterns are not supported.
39. Array patterns in `match` arms are not supported (`E-CALL-119`).
40. `comptime fn` is compile-time-only and cannot be called at run time.
41. `comptime let` binds a single name; it does not destructure.
42. `@inline`, `@deprecated`, and `@cfg` are recorded but have no effect in the
    reference backend.

### 6.4 Modules and visibility

43. Submodules are always treated as public by the export lookup.
44. Type aliases are always treated as public by the export lookup.
45. Struct fields are public by default.
46. A bare name is shared across modules with the root declaration winning a
    collision; use a qualified path or an import to cross a boundary.
47. Glob imports are not enabled (`E-USE-GLOB`).
48. `mod name` without a terminator is accepted as a file module.
49. `use` is item-level only; there is no block-local import.
50. `crate::` is rejected (`E-NAME-008`), not accepted as `nova::`.
51. A `mod` cycle is diagnosed by file identity; the reported chain may show
    the same file under different module-path spellings.
52. Flat walk mode does not follow `mod` declarations; it compiles every
    `.kova` file it finds and validates the `mod` graph separately.

### 6.5 Memory and ownership

53. There is **no borrow checker**: no move tracking, no exclusivity rule, no
    lifetime rule and no diagnostic for overlapping references.
54. `[value; count]` rejects an element whose representation owns heap storage
    when `count > 1`; counts of 0 and 1 stay accepted for every type.
55. Call arguments and receivers copy a heap-backed value's *descriptor*, so the
    callee's length and capacity diverge from the caller's.
56. A reference to inline stack storage is not checked against its frame; a
    program that stores one in a value that outlives the frame reads dead
    storage.
57. A by-reference closure capture is sound instead: the captured local is moved
    from the frame onto the managed heap when the closure is created.
58. `&mut` is not exclusive; any number of references may name one place.
59. A write through one handle or reference of an allocation is visible through
    every other.
60. Array and slice indexing are unchecked at run time.
61. There are no destructors or finalizers.
62. A panic terminates the process and skips `finally`/`with` cleanup.
63. A reference cycle is reclaimed only by a collection, not by the release that
    would have freed a chain: `gc_collect()`, or the automatic collection at the
    allocation threshold, is what frees it. Reclamation itself is exact — a
    value is freed when its last owner dies and never before, so an unreachable
    acyclic object does not survive a release.
64. Closure environments and captured cells are owned by the closure, not by the
    frame that created it: a closure kept alive by a global keeps its captures
    alive, and they die with the closure's last owner.

### 6.6 Runtime and standard library

65. Native x86-64 Linux is the only target.
66. The C ABI is the only foreign ABI; other ABI strings do not change the
    convention.
67. Variadic `extern` declarations are not supported.
68. `spawn` is synchronous and futures never suspend observably.
69. `exit` is not a builtin; return a value from `main`.
70. Closure-to-`fn` coercions at one site share a global environment slot.
71. Symbol names use the last module-path segment, so equal leaf names can
    collide in a flat walk.
72. Generated IR is not portable across targets.
73. `HashMap.get` returns `V`, not `Option[V]`; a missing key is undefined and
    typically crashes.
74. `Vec.get` is not bounds-checked.
75. `Vec.pop` on an empty vector returns the element type's zero value.
76. Built-in method argument types are largely unchecked.
77. String methods are accepted on `&str`, including mutating methods.
78. `HashMap`/`Set` have no iteration API.
79. `to_lower`/`to_upper` are ASCII-only; `trim` recognizes ASCII whitespace
    only; `split` with an empty separator splits by byte.
80. `std::collections` is limited to `Vec[i32]`.
81. There is no `std::env`, `std::process`, `std::time`, or `std::math`.
82. `fs_*`, `str_*`, `io_*`, and byte-level free functions are built-in
    spellings that bypass the module system.

### 6.7 Lexical

83. A UTF-8 byte-order mark at the start of a source file is not skipped; its
    bytes are reported as `E-LEX-005`. Write source files without a BOM.

## 7. Unsupported features and non-goals

The following are not implemented in Kova v1 and are not promised by this
specification. A program that uses them is not conforming; a compiler MAY
reject it with any appropriate diagnostic or fail at a later stage as noted.

| Feature | Status |
| --- | --- |
| `static` / `static mut` items | parsed, uses are `E-TYPE-035` |
| `exit(status)` builtin | not available (`E-CALL-114`) |
| `null` value | parsed, unresolved |
| Dereference of a value that is neither a reference nor a pointer | rejected (`E-TYPE-013`) |
| Glob imports | rejected (`E-USE-GLOB`) |
| Range patterns (`1..=5`) | unsupported |
| Array patterns in `match` | rejected (`E-CALL-119`) |
| Loop labels | unsupported |
| `mut` inside a pattern | parse error |
| Trait default method bodies | rejected (`E-TRAIT-DEFAULT`) |
| Structural equality for structs/enums | unsupported |
| Destructors, `Drop`, finalizers | unsupported; use `with` |
| `repr`, lifetimes, `?Sized`, unsized types, variance | unsupported |
| Variadic `extern` functions | unsupported |
| Non-C foreign ABIs | parsed but not honored |
| WebAssembly, Windows, macOS targets | unsupported |
| Real async I/O, concurrency, preemption | unsupported; `spawn` is synchronous |
| `std::env`, `std::process`, `std::time`, `std::math` | absent |
| Real networking or cryptography in `std` | placeholders only |
| `i128`/`u128` arithmetic | names resolve to `()` |
| `f16` literals, `f128` | unsupported (`f128` resolves to `()`) |
| Block-local `use` | parse error; `use` is item-level |
| `crate::` path prefix | rejected (`E-NAME-008`) |
| `if let` chains / `while let` chains beyond the specified forms | unsupported |

## 8. Evidence map by chapter

| Chapter | Primary source | Primary tests |
| --- | --- | --- |
| 00 Conventions | `pkg/diagnostics`, `pkg/source` | `pkg/diagnostics/*_test.go` |
| 01 Lexical | `pkg/lexer`, `pkg/source` | `pkg/lexer/*_test.go`, literal integration tests |
| 02 Grammar | `pkg/parser`, `pkg/ast` | `pkg/parser/*_test.go`, `test_turbofish*` |
| 03 Types | `pkg/sema/types.go`, `checker*.go` | `test_generic_*`, `test_trait_*`, `test_where_*`, `test_assoc_*` |
| 04 Expressions | `pkg/sema/checker_exprs.go`, `pkg/codegen/llvm` | `test_if_value_*`, `test_match_*`, `test_closure_*`, `test_try_*`, `test_with_*` |
| 05 Items/statements | `pkg/parser`, `pkg/sema/checker.go` | `test_const_*`, `test_macro_*`, `test_decorator_*`, `test_unpack_*` |
| 06 Modules | `pkg/modloader`, `pkg/sema/use_tree.go` | `test_module_*`, `program5_*`, `nova_*` |
| 07 Memory | `std/runtime/gc.kova`, `pkg/codegen/llvm/emitter_capture_box.go` | `test_ref_*`, `test_gc_*`, `test_with_*` |
| 08 Runtime/ABI | `cmd/kova`, `pkg/codegen/llvm`, `pkg/rtsrc`, `std/runtime/` | `pkg/harness/*_test.go`, `test_async_*`, `test_panic_*`, `test_extern_libc*` |
| 09 Diagnostics | `pkg/diagnostics` | `pkg/diagnostics/*_test.go`, negative fixtures |
| 10 Standard library | `std/*.kova`, `pkg/sema/checker_calls.go` | `test_std_*`, `test_string_*`, `test_vec_*`, `e2e_*` |

## 9. Reporting a discrepancy

A discrepancy between this specification and the compiler is a defect in one
of them. A report SHOULD include:

- the chapter and section that states the rule;
- a minimal program that demonstrates the behavior;
- the compiler's output, including the diagnostic code;
- the expected behavior and, when applicable, the test that pins it.

Do not silently follow the compiler when it contradicts a normative statement;
record the difference here and update the affected chapter. Do not silently
change a code's meaning or reuse a retired code; chapter 09 §4.3 is the
compatibility contract.

