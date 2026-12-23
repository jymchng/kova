# Codegen parity contract (stage-0's LLVM emitter vs the Kova back end)

Goal: the LLVM IR the Kova-written back end under `compiler/` emits must be
byte-identical to stage-0's (`pkg/codegen/llvm`, reached through
`kova ir FILE -o OUT.ll`) for the programs the slice covers.

This is the back end's counterpart of `PARITY.md` (tokens/AST) and
`PARITY-SEMA.md` (diagnostics): the same staged shape, the same rule that a
construct outside the slice is **refused**, never approximated.

## What is compared

`kova ir` writes one whole module: a fixed prelude (target header, runtime
declarations, runtime globals, debug metadata) followed by the functions of
`std/runtime/*.kova`, then the functions of the fixture's own source, then the
`@main` wrapper. The runtime is Kova source compiled into every program, not
the program under test, and reproducing it is not code generation - it is
copying a prelude. So the compared unit is **the fixture's own IR**:

* every `define ... @<name>(...) { ... }` block in stage-0's module whose
  function comes from the fixture's source, and
* the fixed `@main` wrapper stage-0 appends.

The prelude and the runtime functions are excluded by name: stage-0 gives the
fixture's functions their own LLVM names (`main` becomes `__kova_main`, every
other name is mangled from its module path), and the harness selects exactly
the blocks in the fixture's own region. The document records the exclusion
because it is the one place this contract is weaker than "the whole file":
everything that depends on the runtime's contents is out of scope until the
back end emits it.

## Driver protocol (stdin -> stdout)

The driver reads all of stdin. The first line is the mode, every following
line is a path:

```
MODE codegen
tests/integration/foo.kova
```

For each input path the program writes exactly one block and nothing else:

```
@@FILE <path>
@IR
<ir lines>
@@END
```

The IR lines are the fixture's functions rendered exactly as stage-0 renders
them (`define` header, `entry:` label, one indented instruction per line, the
closing `}` and the blank line after it). A refusal writes **no block at all**:
it exits 2 with a message on standard error naming this document and the
construct, because a partial IR block could diff clean against a shorter
module and report agreement that does not exist.

## What a refusal means

Exit 2, a message of the form

```
kfront: the code generator does not cover <construct>; see compiler/PARITY-CODEGEN.md
```

and nothing on standard output. Anything the slice cannot decide - another
function shape, another item, a type it does not lower - is refused by name.
A crash (a signal, a non-2 exit) is not a refusal and the harness fails it.

## The first slice

`compiler/codegen.kova` covers exactly one program:

```kova
fn main() -> i32 {
    return 0
}
```

whose fixture is `pkg/harness/testdata/codegen/main_return_zero.kova`. It emits

```
define i32 @__kova_main() {
entry:
  ret i32 0
}

define i32 @main(i32 %argc, i8** %argv) {
entry:
  call void @kova_set_args(i32 %argc, i8** %argv)
  %r = call i32 @__kova_main()
  ret i32 %r
}
```

Everything else refuses: a parameter, a generic, an attribute, another return
type, another body, another item.

## The measurement

Measured over the 872 `.kova` fixtures under `tests/integration` and
`tests/acceptance` plus the one codegen fixture, with both sides built from
the tree: **1 of 873 fixtures byte-identical** to stage-0, 0 diverging, 855
refused cleanly by the code generator (naming this document) and 17 refused by
the Kova parser (grammar outside `compiler/parser.kova`'s slice, so they never
reach code generation). The one is the fixture above; the rest are refused
because they are outside the slice, not because they are wrong.

## Reference implementation

The stage-0 side is `cmd/kova ir` (`pkg/codegen/llvm` behind it);
`pkg/harness/codegen_parity_test.go` builds both sides from the working tree
and diffs the selected blocks.
