# 01 — Lexical Structure

This chapter defines how a Kova source file is divided into tokens. It is
normative. The grammar in chapter 02 consumes the token kinds defined here.

## 1. Source text

A Kova source file is a sequence of bytes, conventionally UTF-8. The compiler
does not validate the file as UTF-8. Identifiers are ASCII (§3); a character
literal decodes one UTF-8 scalar value; the contents of a string, raw string,
or byte string are preserved as bytes, with escape sequences decoded where the
literal form defines them. Bytes inside a byte string are preserved exactly,
even when they are not valid UTF-8. A UTF-8 byte-order mark at the start of a
file is **not** skipped: its bytes are not valid token starts, and each is
reported as `E-LEX-005` (`unexpected character`).

Lines are separated by `\n`. A `\r` immediately before `\n` is whitespace and is
not part of any token. A lone `\r` is also whitespace. There is no
line-continuation token: a construct that is not complete at a newline is
reported as a syntax error unless the grammar explicitly allows the newline
(for example, inside a block or after an operator).

A source file SHOULD end with a newline. The compiler accepts a final line
without one.

## 2. Whitespace and comments

Whitespace is one or more spaces (`U+0020`), tabs (`U+0009`), carriage returns,
or newlines. Whitespace separates tokens but is not otherwise significant,
except where the grammar says a statement ends at a newline.

Two comment forms are supported:

- **Line comment:** `//` through the end of the line. The newline is not part of
  the comment.
- **Block comment:** `/* ... */`. Block comments nest: every `/*` opens a level
  and every `*/` closes one. An unterminated block comment is
  `E-LEX-007` (`unterminated block comment`).

Comments are not tokens. A comment may appear wherever whitespace may appear,
including inside an expression. A comment does not extend a string or character
literal; comment markers inside a literal are ordinary literal bytes.

## 3. Tokens

The lexer produces these token classes:

| Class | Examples |
| --- | --- |
| identifier | `main`, `count`, `_tmp`, `String` |
| keyword | `fn`, `let`, `match`, `Self`, `nova` |
| integer literal | `42`, `0xFF`, `0b1010`, `1_000_000`, `42u64` |
| float literal | `3.14`, `1e10`, `1.5e-3`, `2.5f32` |
| string literal | `"hello"`, `r"raw"`, `r#"a "quoted" b"#` |
| byte string literal | `b"bytes"`, `br"\x41"`, `br#"..."#` |
| character literal | `'a'`, `'\n'`, `'\u{1F600}'` |
| boolean literal | `true`, `false` |
| null literal | `null` |
| interpolation literal | `f"x={x}"` |
| operator / punctuation | `+`, `->`, `::`, `..=`, `[`, `{`, ... |
| attribute marker | `@derive`, `@my.ns` |
| end of file | EOF |

`TokenNewline` exists in the lexer for contexts that request newline tokens, but
the parser's normal mode treats a newline as whitespace. Grammar rules that are
newline-sensitive are described in chapter 02 §12.

## 4. Keywords

The following spellings are reserved keywords. They MUST NOT be used as
identifiers, item names, field names in a declaration, or path segments. (A
keyword MAY appear after `.` in a field access where the grammar permits it; see
chapter 04 §6.)

```
as        async     attribute  await      break      catch
comptime  const     continue   dyn        else       enum
extern    false     finally    fn         for        if
impl      in        let        loop       macro      match
mod       move      mut        nova       null       pub
ref       return    self       Self       static     struct
super     trait     true       try        type       unreachable
use       where     while      with
```

`crate` is deliberately **not** a keyword. It is an ordinary identifier that the
parser rejects as a path prefix with `E-NAME-008`, so the diagnostic can name
`nova` as the replacement.

A keyword used where a name is required is a syntax error that names the
keyword, for example:

```
error[E-PARSE-028]: expected function name, found keyword `use`
```

## 5. Identifiers

An identifier starts with an ASCII letter `[A-Za-z]` or `_`, and continues with
ASCII letters, digits, or `_`. Kova identifiers are ASCII-only and
case-sensitive. `Self` and `self` are distinct keywords. A name beginning with
`_` is an ordinary identifier, except that the single token `_` is the wildcard
pattern in pattern position (chapter 05 §6).

There is no name shadowing restriction at the lexical level; scoping rules are
in chapters 05 and 06.

## 6. Integer literals

### 6.1 Forms

An integer literal is written in one of four bases:

```
decimal     0 | [1-9][0-9_]*
hexadecimal 0[xX][0-9a-fA-F_]+
octal       0[oO][0-7_]+
binary      0[bB][01_]+
```

Underscores MAY appear between digits and are ignored. An underscore MAY also
appear immediately after the base prefix or immediately before the suffix; the
implementation strips every `_` before parsing the magnitude. A base prefix with
no digits is a lexical error.

An integer literal MAY carry a type suffix naming a built-in integer type:
`i8`, `i16`, `i32`, `i64`, `isize`, `u8`, `u16`, `u32`, `u64`, `usize`. The
suffix is part of the literal token. A suffix that does not name an integer type
is not a suffix; it is an identifier that follows the number and is reported by
the parser as an unexpected token.

### 6.2 Type and value

An unsuffixed integer literal is typed from its value, in this order:

1. if it fits in `i32`, it has type `i32`;
2. otherwise, if it fits in `i64`, it has type `i64`;
3. otherwise, if it fits in `u64`, it has type `u64`;
4. otherwise the literal is out of range for every Kova integer type.

A suffixed literal has exactly the named type. The magnitude MUST fit that type,
or the checker reports `integer literal <value> does not fit in <type>`
(`E-TYPE-005`). The magnitude is carried as an unsigned 64-bit value, so the
whole of `u64`'s domain is writable:

<!-- kova:program -->
<!-- kova:output
42
2147483648
9000000000
4294967296
42
255
18446744073709551615
-->
```kova
fn main() {
    println(42)                        // i32
    println(2147483648)                // i64
    println(9000000000)                // i64
    println(0x100000000)               // i64
    println(42u64)                     // u64
    println(0xFFu8)                    // u8, 255
    println(18446744073709551615u64)   // u64::MAX
}
```

A leading `-` is a unary operator, not part of the literal. `-9223372036854775808`
is therefore a negated literal whose magnitude is `9223372036854775808`; the
checker accepts it as `i64::MIN` when the surrounding type is `i64`. The literal
`18446744073709551616` is out of range for every integer type and is rejected
with `integer literal ... is out of range for u64`.

An unsuffixed literal written where an integer type is already expected takes
that type whenever the value fits, even if the default rule above would have
chosen another type. This applies to a `let` annotation, a call argument, a
struct or enum field, an array element, a tuple element, a return value, an
assignment target, and the sibling operand of an arithmetic or comparison
expression. A literal is only ever widened or computed in the promoted type; a
pair with no lossless common type keeps the left operand's type and reports a
range error if the literal does not fit.

The primitive integer types also define the associated constants `MAX` and
`MIN` (chapter 05 §7.2).

## 7. Float literals

A float literal has one of these forms:

```
digits '.' digits [exponent] [suffix]
digits exponent [suffix]
```

where `exponent` is `[eE][+-]?[0-9_]+`. At least one digit is required on each
side of the decimal point, and a decimal point followed by no digit is not a
float literal. A float MAY carry the suffix `f32` or `f64`; without a suffix it
has type `f64` unless a surrounding annotation says otherwise. `f16` and `f128`
are accepted as primitive type names by the parser but are not part of the
supported runtime surface; see chapter 11.

```kova
let a = 3.14          // f64
let b = 1e10          // f64
let c = 1.5e-3        // f64
let d = 2.5f32        // f32
```

A float literal MUST NOT be used where an integer is required, and an integer
literal MUST NOT be used where a float is required, without an explicit cast.
The mixed-width arithmetic rules are in chapter 04 §8.3.

## 8. Character literals

A character literal is written between single quotes and denotes exactly one
Unicode scalar value of type `char`:

```kova
'a'      '\n'      '\t'      '\r'      '\\'      '\''      '"'
'\0'     '\u{1F600}'
```

The escape set is `\n`, `\t`, `\r`, `\\`, `\'`, `\"`, `\0`, `\xNN`, and
`\u{...}`. `\xNN` denotes the byte with the two given hexadecimal digits;
`\u{...}` denotes the Unicode scalar value written in hexadecimal and MUST be a
valid scalar value (not a surrogate, not above `U+10FFFF`). A raw character
literal may contain one UTF-8 encoded scalar value directly. An empty literal,
a literal containing more than one scalar value, or a missing closing quote is
`E-LEX-004` or `E-LEX-010`.

`char` is represented as a 32-bit integer at run time (chapter 08 §4.1). A
character literal is not a string literal; `'a'` and `"a"` have different types.

## 9. String literals

### 9.1 Ordinary strings

An ordinary string literal is written between double quotes and has type
`&str`:

```kova
"hello"
"line one\nline two"
"quote: \" and backslash: \\"
"byte \x41 and scalar \u{1F600}"
```

The recognized escapes are:

| Escape | Meaning |
| --- | --- |
| `\n` | line feed (0x0A) |
| `\t` | tab (0x09) |
| `\r` | carriage return (0x0D) |
| `\\` | backslash |
| `\"` | double quote |
| `\'` | single quote |
| `\0` | NUL (0x00) |
| `\xNN` | the byte with hexadecimal value `NN` |
| `\u{...}` | the UTF-8 encoding of the Unicode scalar value |

Any other escaped character stands for itself (the backslash is dropped). A
string literal MAY contain arbitrary bytes via `\xNN`, including bytes that are
not valid UTF-8; UTF-8 validity is a library-level property, checked by
`std::string`, not by the lexer. A newline directly inside an ordinary string is
`E-LEX-011` (`unterminated string literal`); write `\n` instead.

An ordinary string literal's value is its decoded bytes. Its static type is
`&str`, a borrowed view; an owned `String` is produced by conversion
(`String::from_utf8`, `a + ""`, or a `String`-typed context). See chapter 03
§5.4.

### 9.2 Raw strings

A raw string starts with `r"` and ends with the next `"`:

```kova
r"\d+\.\d+"       // eight bytes, no escape processing
r"a\nb"           // four bytes: a, backslash, n, b
```

A raw string MAY span multiple lines; a newline inside it is content. No escape
is processed, so a backslash is an ordinary byte. To include a `"` in a raw
string, open it with one or more `#` characters and close it with `"` followed
by the same number of `#`:

```kova
r#"{"name": "Ada"}"#      // {"name": "Ada"}
r##"see "a"#b"##          // see "a"#b
```

The closing delimiter's `#` count MUST equal the opening count. A mismatch is
`E-STR-DELIM`; a missing closing delimiter is `E-STR-RAWTERM`. Indentation is
never stripped from a raw string.

### 9.3 Byte strings

A byte string is written `b"..."` or `br"..."` (with optional `#` delimiters on
the raw form). It denotes a fixed-size array `[u8; N]`, where `N` is the number
of bytes in the literal:

```kova
b"GET / HTTP/1.1\r\n"     // escapes processed
br"\x41"                  // four bytes: \, x, 4, 1
b"\xFF\x00"               // two bytes: 255, 0
```

`b"..."` processes the same escapes as an ordinary string. `br"..."` processes
none. The resulting array is an ordinary `[u8; N]`: `len`, indexing (which
yields `u8`), and the array-to-slice view all work. A byte string used where
text (`&str` or `String`) is required is `E-BYTES-TYPE`:

```
error[E-BYTES-TYPE]: a byte string is bytes, not text: it cannot be used where &str is required; use a string literal for text or [u8; 3] for the bytes
```

## 10. Interpolated strings (f-strings)

### 10.1 Form

An f-string is written `f"..."`. Its literal text is decoded like an ordinary
string, and `{expression}` interpolates a value:

```kova
let name = "Ada"
let n = 7
println(f"hello {name}, n={n}")
println(f"{{literal braces}}")          // {literal braces}
```

`{{` and `}}` are literal braces. A single `}` that does not close an
interpolation is `E-FMT-BRACE`. An unclosed `{` is `unterminated interpolation
in f-string`.

An interpolation body is a full expression, not a restricted grammar. It MAY
contain:

- paths and module-qualified calls: `f"{io::eof()}"`;
- nested calls and literals: `f"len={byte_len(io::read_line())}"`;
- string or character literals that use the same quote as the f-string, when
  the braces make the boundary unambiguous: `f"{string::is_valid_utf8("a:b")}"`;
- a format spec after `:`: `f"{n:02x}"`.

The split between the expression and the format spec is the first `:` that is
not part of `::`, not nested inside brackets, and not inside a string or
character literal. This is why `f"{io::eof()}"` is a qualified call rather than
an expression `io` with the spec `eof()`.

### 10.2 Format specs

The grammar of a format spec is:

```
[[fill]align][0][width][.precision][type]
```

| Part | Spellings | Applies to |
| --- | --- | --- |
| `fill` | one character other than `{` or `}`; only when `align` follows | all |
| `align` | `<` left, `>` right (default), `^` centre | all |
| `0` | zero padding, after any sign or base prefix | integers and floats |
| `width` | minimum field width, at most 1048576 | all |
| `.precision` | digits after the decimal point | floats only |
| `type` | `d`, `x`, `X`, `o`, `b` (integer); `f`, `e`, `g` (float); `s` (text) | per kind |

A base type writes its prefix: `x` renders `0xff`, `X` renders `0XFF`, `o`
renders `0o377`, `b` renders `0b11111111`. The `0` flag inserts zeros after the
prefix and after a sign, so a negative value in hex is `-0x0002a`. Text pads but
never truncates; a precision or the `0` flag on text is rejected. A reference
formats its pointee. Unit contributes nothing. A struct, enum, or array has no
text form and is rejected with `E-FMT-DISPLAY`.

| Broken spec | Code and message |
| --- | --- |
| `f"{n:.2f}"` on an integer | `E-FMT-SPEC`: `f` is not an integer format type: use `d`, `x`, `X`, `o` or `b` |
| `f"{s:0s}"` on text | `E-FMT-SPEC`: the `0` flag pads with zeros, which applies to a number, not to text |
| `f"{f:.}"` | `E-FMT-SPEC`: precision needs at least one digit: write `.2`, not `.` |
| `f"point={p}"` on a struct | `E-FMT-DISPLAY`: `Point` has no text form, so it cannot be interpolated in an f-string |
| `f"a}b"` | `E-FMT-BRACE`: `}` does not close an interpolation in this f-string; write `}}` for a literal brace |

The default rendering with no spec is the same text `println` produces: an
integer as decimal, a float as `%g`, a bool as `true`/`false`, a `String` or
`&str` as its bytes, and a `char` as the character itself (not its code point).

## 11. Operators and punctuation

The following spellings are tokens. Maximal munch applies: the lexer consumes the
longest spelling that is a valid token.

```
->   =>   ==   !=   <=   >=   <    >    +    -    *    /    %
=    &&   ||   &    |    ^    ~    !    <<   >>
+=   -=   *=   /=   %=   &=   |=   ^=   <<=  >>=
?    ::   :    ;    .    ..   ..=  ,    (    )
{    }    [    ]    @    $    _    #
```

`&` is both the bitwise-and operator and the borrow sigil; `&&` is logical and.
`|` is both bitwise-or and the or-pattern separator; `||` is logical or.
`*` is both multiplication and the raw-pointer type prefix. The parser
disambiguates by position, not the lexer.

An unrecognized byte is `E-LEX-005` (`unexpected character <quoted>`).

## 12. Attribute markers

`@` followed by an identifier is an attribute marker used at item level:
`@derive(Debug)`, `@decorator(f)`, `@my.namespace`. The lexer emits a single
`@` token followed by the attribute path; the parser consumes the parenthesized
arguments. A bare `@` is a syntax error. Attributes are described in chapter 05
§3.

## 13. Lexical diagnostics

| Code | Condition |
| --- | --- |
| `E-LEX-001` | `\u` escape without `{ ... }` |
| `E-LEX-002` | invalid `\u{...}` escape |
| `E-LEX-003` | invalid `\x` escape |
| `E-LEX-004` | invalid character literal |
| `E-LEX-005` | unexpected character |
| `E-LEX-006` | unterminated `\u{...}` escape |
| `E-LEX-007` | unterminated block comment |
| `E-LEX-008` | unterminated escape in a character literal |
| `E-LEX-009` | unterminated escape in a string |
| `E-LEX-010` | unterminated character literal |
| `E-LEX-011` | unterminated string literal |
| `E-STR-RAWTERM` | unterminated raw string |
| `E-STR-DELIM` | raw-string delimiter count mismatch |
| `E-BYTES-TYPE` | byte string used where text is required |
| `E-FMT-SPEC` | invalid or inapplicable format spec |
| `E-FMT-DISPLAY` | value has no text form for interpolation |
| `E-FMT-BRACE` | unmatched `}` in an f-string |

The lexer reports the first error at the offending span and then continues, so a
file can produce more than one lexical diagnostic. The parser's error budget and
deduplication rules are in chapter 09 §7.

## 14. Implementation evidence

- Token kinds and keyword table: `pkg/lexer/lexer.go` (`TokenKind`, `keywordMap`).
- Number lexing: `pkg/lexer/lexer.go` `lexNumber`; suffix split:
  `pkg/parser/parser_expressions.go` `splitIntDigits`, `parseIntRaw`.
- String, raw, byte, and interpolation lexing: `pkg/lexer/lexer.go`
  `lexString`, `lexRawDelim`, `lexRune`, `nestedStringEnd`.
- Interpolation splitting and nested literals: `pkg/parser/parser_interp_test.go`,
  `tests/integration/test_interp_qualified_call.kova`,
  `test_interp_nested_string_literal.kova`.
- Format specs: `pkg/sema/format_spec.go`, `pkg/sema/format_spec_test.go`,
  `tests/integration/test_interp_format_spec.kova`.
- Raw and byte strings: `pkg/lexer/lexer_raw_bytes_test.go`,
  `tests/integration/test_raw_and_byte_strings.kova`.
- Literal typing and range: `pkg/sema/checker_intlit_magnitude_test.go`,
  `tests/integration/test_int_lit_u64_magnitude.kova`.

## 15. Known limits and deviations

- Identifiers are ASCII-only. There is no Unicode normalization.
- `f16` and `f128` are recognized type names but not supported runtime types.
- Ordinary and raw strings may contain invalid UTF-8, via `\xNN` or raw source
  bytes; `E-STR-UTF8` is deliberately not implemented so `std::string` can
  validate bytes at run time.
- A UTF-8 byte-order mark at the start of a source file is not skipped; its
  bytes are reported as `E-LEX-005`.
- A raw string is not indentation-stripped, even when it spans lines.
- The lexer emits `TokenNewline` only in modes that request it; the normal
  grammar does not use newline tokens.
