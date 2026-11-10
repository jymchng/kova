# Front-end parity contract (stage-0 Go front end vs the Kova front end)

Goal: the Kova-written front end under `compiler/` must produce byte-identical
token streams and AST dumps to stage-0 (`pkg/lexer`, `pkg/parser`, `pkg/ast`) for
every `.kova` file in `tests/integration` and `tests/acceptance`.

Both sides speak one text protocol so a plain byte diff is the test.

## Driver protocol (stdin -> stdout)

The Kova program reads all of stdin. The first line is the mode, every following
line is a path:

```
MODE tokens
tests/integration/foo.kova
tests/acceptance/bar/main.kova
```

Mode is one of `tokens`, `ast`, `both`. For each input path the program writes
exactly one block and nothing else:

```
@@FILE <path>
@TOKENS
<token lines>
@AST
<ast lines>
@DIAG
<diagnostic lines>
@@END
```

`@TOKENS`, `@AST` and `@DIAG` are present only in the modes that ask for them
(`both` emits all three, in that order). Section headers carry no indentation
and no trailing spaces.

## Token lines

```
t <sl>:<sc>-<el>:<ec>@<so>-<eo> <KIND> "<escaped value>"
```

* `sl:sc` is the 1-indexed line and column of the token's start, `el:ec` of its
  end; `so`/`eo` are the raw 0-indexed byte offsets. Column = `offset -
  lineStart + 1`, computed over bytes (see `pkg/source/source.go` `Resolve`), so
  a tab counts as one column.
* `<KIND>` is stage-0's `lexer.TokenKind.String()` spelling: `EOF`, `ERROR`,
  `NL`, `IDENT`, `INT`, `FLOAT`, `STRING`, `RAWSTRING`, `RUNE`, `BOOL`, `NULL`,
  `FSTRING`, the keyword spelling for keywords (`fn`, `let`, ..., `with`,
  `static`, `extern`, `dyn`, `nova`), the operator spelling for operators
  (`->`, `=>`, `==`, ..., `<<=`, `?`, `::`, `:`, `;`, `.`, `..`, `..=`, `,`,
  `(`, `)`, `{`, `}`, `[`, `]`, `@`, `$`, `_`, `#`), and `BYTESTRING` /
  `RAWBYTESTRING`.
* The value is the token's raw `Value` string, escaped as described below.

## AST lines

The dump is a generic, purely structural rendering of the AST value: no node
knows about the dump, the same rules apply to every type.

* A struct value renders as one line holding its Go type name (for a node, the
  concrete type of the interface value), then each field, in declaration order.
* A field renders as `<indent><Name>:` followed by
  * a scalar on the same line - `"text"` for a string, a decimal number for an
    integer, `true`/`false` for a bool;
  * nothing, when the value is a struct, pointer-to-struct, slice or interface
    that is dumped on the lines below at `indent+4`;
  * `nil` for a nil pointer or nil interface;
  * `[<len>]` for a slice, whose elements follow on lines at `indent+4`.
* A `diagnostics.Span` renders on one line as
  `<sl>:<sc>-<el>:<ec>@<so>-<eo>` (the `File` of each `Position` is not printed:
  every span in one file names that file).
* Indentation is two spaces per level. There are no blank lines and no trailing
  spaces. A slice element renders as a value at the element indent: a struct
  starts with its type-name line, a scalar prints alone on its line.

Example (a `*ast.File` holding one `*ast.FnDecl` with no body):

```
File
  Base:
    S: 1:1-3:2@0-20
  Path: "a.kova"
  Items: [1]
    FnDecl
      Base:
        S: 1:1-3:2@0-20
      Visibility: 0
      IsAsync: false
      ...
      Body: nil
  ModuleDocs: ""
```

## Diagnostic lines

```
d <CODE> <sl>:<sc>-<el>:<ec>@<so>-<eo> "<escaped message>"
```

One line per entry of stage-0's `diagnostics.Bag`, in bag order. The Kova front
end must produce the same codes, spans and message text, so the messages are
built from the same format strings.

## Escaping

Strings (token values and diagnostic messages) are printed between `"` and `"`
with this exact escaping, on both sides:

* `\` -> `\\`, `"` -> `\"`, `\n` -> `\n`, `\r` -> `\r`, `\t` -> `\t`;
* bytes 0x20..0x7E otherwise print as themselves;
* every other byte prints as `\xNN` with lowercase hex digits (`\x00`, `\xff`).

## Reference implementation

`./frontdump` (built from `cmd/frontdump`) is the stage-0 side of the protocol.
`compiler/main.kova` is the Kova side, built with `./kova build
compiler/main.kova -o /tmp/kfront`. `pkg/harness/frontend_parity_test.go` runs
both over the fixture corpus and fails on the first divergence, reporting the
file, the line and the construct.
