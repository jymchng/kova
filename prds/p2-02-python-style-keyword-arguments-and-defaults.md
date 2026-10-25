# PRD: Python-Style Keyword Arguments and Default Values

## Priority and Implementation Order

- **Priority:** P2-02 (tier 2 of 4 — Fast ergonomics)
- **Tier rationale:** High value, low risk. Small parser/sema surface with few dependencies, done while the front end is stable.
- **Why this position:** Pure call-site and argument-lowering work with no type-system dependency. It removes boilerplate from the stdlib APIs that later PRDs use, so it should precede them.
- **Must be implemented after:** P1-00
- **Unblocks:** no other PRD in this set (leaf feature)
- **Sequencing rule:** do not start this PRD until every PRD listed under "Must be implemented after" has landed and its acceptance criteria are green in CI.


## 1. Executive Summary

Add named parameters with defaults and keyword call syntax so APIs with many options remain readable, refactorable, and backward compatible.

## 2. Status and Relationship to Existing Kova

**Status: implemented** (`feat(p2-02)`), with the deviations recorded in
section 21. Requires parser, sema, codegen and metadata changes but no
mandatory runtime ABI change.

## 3. Problem Statement

Kova calls with several positional arguments are hard to read and easy to mis-order. Adding an optional parameter is a breaking change. Python-style keyword arguments and defaults solve both, provided the compiler validates names and duplicate arguments.

## 4. Goals

- Allow default parameter values.
- Allow call sites to pass arguments by name.
- Allow positional arguments first, then keyword arguments.
- Reject unknown, duplicate, and missing required arguments.
- Preserve parameter names in function types and docs.
- Support defaults that reference earlier parameters and module constants.

## 5. Non-Goals

- Arbitrary `**kwargs` dictionaries.
- Runtime reflection over parameter names.
- Overloading solely by keyword names without type rules.
- Positional-only or keyword-only markers in v1.

## 6. Target Users and Use Cases

- Library authors evolving APIs.
- Application developers calling configuration-heavy functions.
- Tooling authors generating docs and IDE hints.

## 7. Proposed Syntax

```kova
fn connect(host: str, ?port: i32 = 8080, ?tls: bool = true) -> Result[Conn, IoError] { ... }

connect("example.com")
connect("example.com", ?port := 443, ?tls := true)
```

## 8. Semantics

- Parameters prefixed with `?` are optional and must have a default unless later made required by the type.
- Keyword arguments use `?name := value` syntax.
- After the first keyword argument, all remaining arguments must be keyword arguments.
- Defaults are evaluated at call time in the callee's definition scope, not at declaration time.
- A function with defaults is a subtype of the same function type without those parameters.

## 9. Implementation Approach

- Parse `?name: Type = expr` parameters and `?name := expr` call arguments.
- Represent arguments as an ordered list with optional names in the AST.
- Sema builds a parameter table, resolves names, and inserts defaults at call sites.
- Codegen emits arguments in declaration order and fills omitted defaults.
- Emit parameter names in metadata for diagnostics and docs.

## 10. Compiler Changes

- Parser: extend parameter and call-argument grammars.
- Sema: detect duplicate names, unknown names, missing required args, and positional-after-keyword.
- Type checker: preserve optionality and default compatibility in function types.
- Codegen: lower calls to ordinary positional calls after default insertion.
- Diagnostics: point at the call site and the parameter declaration.

## 11. Runtime and Standard Library Changes

- No runtime support required for ordinary defaults.
- Reflection metadata is optional and only for tooling.
- Default expressions may allocate; normal GC rules apply.

## 12. Diagnostics and Error Messages

- `E-KW-UNKNOWN`: unknown keyword argument.
- `E-KW-DUP`: duplicate argument.
- `E-KW-MISSING`: missing required parameter.
- `E-KW-ORDER`: positional argument after a keyword argument.
- `E-KW-DEFAULT`: default expression has an incompatible type.

## 13. Acceptance Criteria

- Calling with all defaults works.
- Calling with a subset of keyword arguments works.
- Arguments may be supplied in any keyword order.
- A missing required parameter is rejected.
- A function with defaults is assignable to the corresponding function type.

## 14. Test Coverage

- Parser tests for parameter and call syntax.
- Sema tests for resolution and all diagnostics.
- Codegen tests for default insertion.
- Integration tests with multiple defaults and overrides.
- Function-type compatibility tests.

## 15. Migration and Compatibility

Additive. Existing positional calls remain valid. A lint may suggest keyword arguments for calls with many booleans.

## 16. Safety and Security

Defaults must not capture mutable state unsafely. Evaluation order and side effects must be documented. Duplicate arguments must never be silently accepted.

## 17. Performance Considerations

Default insertion happens at compile time. Keyword resolution should not add runtime overhead. Avoid duplicating large default expressions at every call site when possible.

## 18. Risks and Mitigations

- Python-like syntax may be confused with Kova's existing `?` operator.
- Default evaluation timing can surprise users.
- Function-type subtyping with optional names is subtle.
- Large defaults may bloat call sites.

## 19. Rollout Plan

Implement required-after-optional validation and simple defaults first, then keyword calls, then function-type compatibility.

## 20. Open Questions

- Should defaults be evaluated at declaration time or call time?
- Should positional-only parameters be supported?
- How do keyword arguments interact with trait method dispatch?

## 21. Recorded deviations (implementation notes)

This feature was already implemented when the PRD came to be verified against
the tree. The sections below record where the shipped implementation differs
from this document, and why, so that the document and the compiler cannot drift
apart silently.

### 21.1 Call and parameter spelling

Section 7 proposes `?port: i32 = 8080` at the declaration and `?port := 443` at
the call site. The implementation spells the same two things `port: i32 = 8080`
and `port: 443`, and the call form is documented in the README ("Named
arguments", "Default argument values").

The section 7 spelling is **not** implemented, deliberately:

- optionality is already implied by the presence of `= default`, so the `?`
  marker would spell the same fact twice;
- `?` is already Kova's try operator, and section 18 of this PRD names exactly
  that confusion as a risk;
- `:=` is not a token in the lexer at all, so the call form would require a new
  operator to be introduced for one syntactic position.

Re-spelling the shipped surface would have broken every existing fixture, the
README examples and any program already written against it, in exchange for no
change in meaning.

### 21.2 Diagnostic names

Section 12 proposes `E-KW-UNKNOWN`, `E-KW-DUP`, `E-KW-MISSING`, `E-KW-ORDER` and
`E-KW-DEFAULT`. The registry introduced by P1-00 makes a code immutable once it
is issued, and the four call-site conditions were already carrying `E-CALL-*`
codes. The mapping is:

| Section 12 | Implemented |
| ---------- | ----------- |
| `E-KW-UNKNOWN` | `E-CALL-117` unknown named argument |
| `E-KW-DUP` | `E-CALL-069` argument provided more than once |
| `E-KW-MISSING` | `E-CALL-094` missing required argument |
| `E-KW-ORDER` | `E-CALL-099` positional argument follows named argument |
| `E-KW-DEFAULT` | **`E-CALL-120`** (new in this PRD) |
| — | `E-CALL-098` required parameter after a defaulted one |

`E-KW-DEFAULT` was the one condition with no implementation at all:
`fn f(x: i32 = "not an int")` type-checked cleanly as long as nobody called it,
and only failed once a call site omitted the argument and the default was
substituted there. `validateParamDefaults` documented that it performed this
check but only enforced the ordering rule. It now performs the check, reporting
`E-CALL-120` at the declaration that is wrong.

### 21.3 Defaults naming a constant of a non-root module

Section 4 asks for defaults that "reference earlier parameters and module
constants". Both work, with one hole: a default resolves names in the **root**
module's scope, not in the scope of the module that declares the function. So

```kova
// k.kova (a non-root module)
const K: i32 = 5;
pub fn f(x: i32 = K) -> i32 { x }   // error[E-TYPE-035]: undefined name K
```

is rejected, while the same two lines in the root module are accepted, and a
function in any module may use a **root** constant as a default. Recorded as a
follow-up.

### 21.4 Function-type subtyping (section 8, last bullet; section 13, bullet 5)

Section 8 says "a function with defaults is a subtype of the same function type
without those parameters". The program

```kova
fn greet(name: i32, greeting: i32 = 100) -> i32 { return greeting + name }
let f: fn(i32) -> i32 = greet;
println(f(1));            // prints garbage, not 101
```

**type-checks and then miscompiles**: the coercion is accepted, but calling
through the `fn` value passes one argument to a two-parameter function and the
missing default is never filled. A correct implementation needs a thunk that
captures the default expression at the coercion site; that is a distinct piece
of codegen and is recorded as a follow-up rather than claimed here.

### 21.5 Call shapes that bypassed binding (sections 12 and 13)

Sections 12 and 13 require the call site to reject a missing required argument
and a duplicate one. Two shapes escaped both checks, because argument binding
was selected by `len(rawArgs) > 0` rather than by "this call has a parameter
list to bind":

```kova
fn f(a: i32, b: i32) -> i32 { return a * 100 + b }
f()                          // accepted, printed 809833164

fn g(a: i32, b: i32 = 2) -> i32 { return a * 100 + b }
g(1, a: 5)                   // accepted, printed 102 (the 5 was dropped)
```

The first took the legacy positional path, which never reports a parameter that
has no default and never substitutes one that has; the second was invisible to
the duplicate scan, which compared named arguments with each other but not with
the positional ones already bound. Both now report (`E-CALL-094`, `E-CALL-069`),
and a call written with no arguments binds like any other call, so `f()` for an
all-defaults function fills every default instead of reading uninitialised
slots. Covered by `pkg/sema/args_keyword_test.go` and the
`keyword_args_zero_*`, `keyword_args_positional_named_dup` and
`keyword_args_method_zero_missing` integration fixtures.
