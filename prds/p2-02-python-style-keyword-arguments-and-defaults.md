# PRD: Python-Style Keyword Arguments and Default Values

## Priority and Implementation Order

- **Priority:** P2-02 (tier 2 of 4 — Fast ergonomics)
- **Tier rationale:** High value, low risk. Small parser/sema surface with few dependencies, done while the front end is stable.
- **Why this position:** Pure call-site and argument-lowering work with no type-system dependency. It removes boilerplate from the stdlib APIs that later PRDs use, so it should precede them.
- **Must be implemented after:** nothing — this is an entry point of the plan
- **Unblocks:** no other PRD in this set (leaf feature)
- **Sequencing rule:** do not start this PRD until every PRD listed under "Must be implemented after" has landed and its acceptance criteria are green in CI.


## 1. Executive Summary

Add named parameters with defaults and keyword call syntax so APIs with many options remain readable, refactorable, and backward compatible.

## 2. Status and Relationship to Existing Kova

Proposed for Kova v1.x. Requires parser, sema, codegen, and metadata changes but no mandatory runtime ABI change.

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
