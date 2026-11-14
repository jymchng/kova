# 06 — Modules and Novas

This chapter defines how a Kova program is assembled from source files: the
**nova** (the compilation unit), the **module tree**, file discovery, `mod`
declarations, `use` declarations, path resolution, visibility, and module-level
diagnostics. The syntax of `mod` and `use` is summarized here and specified in
chapter 02; name binding inside a module is in chapter 05 §14; memory, references
and captures are in chapter 07.

The key words MUST, MUST NOT, SHOULD, SHOULD NOT, and MAY are used as described
in chapter 00.

## 1. Terminology

- A **nova** is the unit the compiler is invoked on and compiles as a whole: one
  entry file, every module reachable from it, and one linked binary.
- A **module** is one node of the module tree: the entry file (the **root
  module**), a file reached by `mod name;`, or an inline `mod name { ... }`
  body.
- A **package** is a directory containing a `kova.toml` manifest. Every package
  contains exactly one nova today; the two are not otherwise distinguished.

The word `nova` is a keyword (chapter 01 §3). It is also the name of the path
prefix that denotes the nova root (§6.2). No module, type, function, constant, or
local binding may be named `nova`.

## 2. Compilation units and entry points

### 2.1 Entry modes

The compiler accepts three input shapes:

| Input | Loading mode |
| --- | --- |
| a single `.kova` file | module mode, rooted at that file's directory |
| a directory containing `kova.toml` | module mode, rooted at the manifest's entry file |
| a directory without `kova.toml` | **flat walk** mode (§8) |

In module mode the directory of the entry file is the **nova root**. In flat
walk mode the directory argument is the nova root and every `.kova` file under it
is loaded (§8).

The entry file is the root module. Its full path is the empty string. A file
named `main.kova` or `lib.kova` also denotes the root module when it is reached
through the module walk: `modulePathForFile` maps `main` and `lib` to the empty
path.

### 2.2 Program structure

A conforming program has exactly one root module and one `main` function in it
(chapter 05 §2.1). The reference implementation does not enforce the presence or
signature of `main` at type-check time; a missing `main`, or a `main` with
parameters, is accepted by `check` and fails at link time (chapter 11).

The module graph is resolved before type checking. A missing module file, a
duplicate module name, an import cycle, or an unreadable module file is reported
as a module diagnostic rather than as a cascade of undefined-name errors in
function bodies.

## 3. Declaring modules

### 3.1 File modules

```ebnf
mod-decl   = [ "pub" ] { "@" attribute } "mod" IDENT ( ";" | "{" { item } "}" | ) ;
```

`mod name;` declares a child module loaded from a file. The search is relative to
the **declaring file's directory** and tries, in order:

1. `name.kova`;
2. `name/mod.kova`.

The first hit wins. A file module is therefore preferred over a directory module
when both exist.

The terminator is optional: `mod name` with neither `;` nor `{` is accepted as a
file module. This spelling appears in the repository's fixtures; conforming
programs SHOULD write `mod name;`.

A `mod name;` whose file is absent is `E-MOD-NOTFOUND` at the `mod`
declaration. The diagnostic names both candidate paths:

```
error[E-MOD-NOTFOUND]: module 'util' not found: no util.kova or util/mod.kova found
```

A file that is found but cannot be read is `E-MOD-001` at the `mod` declaration.
A module that fails to load for any reason is never treated as loaded.

### 3.2 Inline modules

`mod name { ... }` declares a module inline. The body is a list of **items**,
not a block of statements: `let`, expressions, and control flow are not
statements of a module body. The body may contain any item kind, including
nested inline modules and `use` declarations.

Inline modules nest to any depth. Their full paths are dotted:

<!-- kova:program -->
<!-- kova:output
7
-->
```kova
mod outer {
    mod inner {
        pub fn f() -> i32 { return 7 }
    }
}

fn main() {
    println(outer::inner::f())
}
```

`outer` has path `outer`; `inner` has path `outer::inner`.

A module name may be declared only once. A second `mod tools { ... }` (or a file
module colliding with an inline module) claims the same dotted path and is
`E-MOD-DUP` at the second `mod`:

```
error[E-MOD-DUP]: duplicate module "tools": a module of that name is already declared
```

`E-MOD-DUP` is reported by the module-expansion pass, after the file loader has
loaded the files named by `mod name;`. Two different files that resolve to the
same module path are therefore also a duplicate.

### 3.3 Module paths

A module's full path is derived from its **location in the nova**, not from the
`mod` declaration that first reaches it:

- the entry file, `main.kova`, and `lib.kova` map to the root, `""`;
- `utils.kova` maps to `utils`;
- `sub/x.kova` maps to `sub::x`;
- `foo/mod.kova` maps to `foo`.

This rule gives one file one identity even when several `mod` declarations reach
it. `main.kova`'s `mod a;` and `b.kova`'s `mod a;` both resolve to the root-level
`a.kova` and both name the module `a`; the file is read, parsed, and registered
once. A file outside the nova root (for example a standard-library module
installed elsewhere) has no nova-relative identity and is named by the declaring
module's path plus the child name.

Inline modules are named by their enclosing module's path plus the inline name.
An inline module's `mod util;` is resolved relative to the file the body is
written in and names the nova-relative `util`, exactly as if it had been written
at the top level of that file.

## 4. Module loading

### 4.1 Load states

Every module path and every canonical source file has one of four load states:

| State | Meaning |
| --- | --- |
| `Unseen` | not loaded yet |
| `Loading` | on the active import stack |
| `Loaded` | loaded completely, including every module it imports |
| `Failed` | loading started but did not complete |

A module path that is already `Loaded` is reused as is. A path that is `Failed`
keeps its one diagnostic and is not reported again per importer. A file that is
reached again while still `Loading` is an import cycle (§5).

### 4.2 Depth-first loading

Loading starts at the entry file. The loader parses the file, appends it to the
module list, and then follows every file `mod` declaration in source order,
descending into inline module bodies. A module reaches `Loaded` only when it and
every module it imports loaded completely; otherwise it and its importers are
`Failed`.

The loader also follows `use std::X;` declarations and loads the corresponding
standard-library module at path `std::X` (§9).

### 4.3 Repeated imports and shared dependencies

Importing the same module twice is valid and idempotent. The second import binds
the same file; it does not duplicate declarations. A shared dependency reached
through several paths is loaded once.

## 5. Import cycles

A cycle is a chain of `mod` declarations that leads back to a file that is still
being loaded. It is `E-MOD-CYCLE`, reported at the `mod` declaration that closes
the cycle, and the message names the whole chain:

```
error[E-MOD-CYCLE]: import cycle detected: a.kova -> b.kova -> a.kova
```

Cycle detection is keyed by resolved **file**, not only by module path. This
matters because a module path can grow without repeating: `a.kova` containing
`mod a;` resolves back to `a.kova`, and `main.kova -> a.kova -> b.kova ->
a.kova` produces the fresh paths `a`, `a::b`, `a::b::a` for the same files.
Following either chain would recurse without bound; the file key stops it.

A cycle diagnostic is emitted once per cycle signature even when several
importers close the same cycle. A failed module is never reported as loaded, so a
program with a cycle cannot type-check successfully.

## 6. Paths

### 6.1 Path syntax

A path is one or more identifiers separated by `::`:

```ebnf
path       = segment { "::" segment } ;
segment    = IDENT | "self" | "super" | "nova" ;
```

In a **use path** (the path in a `use` declaration) the leading segment may be
one of the path keywords `self`, `super`, or `nova`. In an expression or type
path the checker recognizes `Self` (inside an `impl` or trait) and a leading
`nova`/`super`/`self` as well, following the rules below.

The retired prefix `crate` is **not** a path root (`E-NAME-008`). Writing `crate::x` in a use
path is `E-NAME-008`:

```
error[E-NAME-008]: `crate::` is not a Kova path prefix; write `nova::` for the nova root
```

The check applies to the first segment of a use path only. A later segment
spelling `crate` is an ordinary unresolved name.

### 6.2 Path prefixes

A path resolves against a **base module**. The prefixes select the base:

| Prefix | Base |
| --- | --- |
| `nova::a::b` | the nova root, then child `a`, then child `b` |
| `super::a` | the parent of the current module, then `a` |
| `super::super::a` | the grandparent, then `a` |
| `self::a` | the current module, then `a` |
| `a::b` (unprefixed) | the current module first, then each ancestor, then the root |

`nova::` is the only root prefix. Each leading `super` climbs exactly one
parent. A `super` that would climb above the root is an unresolved module path
(`E-NAME-007`).

An unprefixed use path is **relative**: the resolver tries the current module,
then its parent, then the grandparent, and finally the root. This means an inner
module shadows an outer one for an unprefixed import, matching ordinary name
lookup. If no module prefix in the path resolves through the tree, the resolver
also tries a registered module whose full path is an exact prefix of the
segments (this is how standard-library modules registered as `std::string` are
found even when the tree does not list them).

For `use self::...`, a leading `self` is folded away by use-tree expansion and
the remaining path is resolved relative to the current module. `use self;` on its
own names the current module, which has no local name to bind, and expands to
nothing.

### 6.3 Item paths

Once the longest module prefix of a path has been resolved, the remaining
segments name an item inside that module. A use path names exactly one trailing
item (or a module, when the path is consumed entirely by module names). A path
with a module prefix plus one item is the ordinary form:

```kova
use nova::utils::add;
use super::config::Config;
use self::local::helper;
```

A bare `use Name;` has no module part. It first looks for `Name` in the current
module, then falls back to a nova-wide search for a `pub` item of that name, in
module order. This preserves the pre-module-system short-name reach.

## 7. Use declarations

### 7.1 Forms

```ebnf
use-decl   = [ "pub" ] { "@" attribute } "use" use-tree { "," use-tree } ";"? ;
use-tree   = use-segment { "::" ( use-segment | "*" | "{" use-tree { "," use-tree } [ "," ] "}" ) }
             [ "as" IDENT ] ;
use-segment = IDENT | "self" | "super" | "nova" ;
```

A `use` declaration is a **tree**, not a flat list. Every member is imported:

- a plain path imports one item or module;
- a group `a::{b, c}` inherits the prefix `a` and imports `a::b` and `a::c`;
- a nested group `a::{b::{self, c}}` imports `a::b` (the `self` member) and
  `a::b::c`;
- an alias `a::b as c` binds the local name `c`;
- a glob `a::*` is parsed but not enabled in this version (`E-USE-GLOB`);
- a leading `self::` denotes the current module and is folded away;
- `super::` and `nova::` are kept and resolved as described in §6.2.

A trailing comma is allowed in a group. A `use` declaration is an **item**: it
appears at the top level of a file or in an inline module body, not in a block.
A `use` inside a function body is a parse error.

### 7.2 Binding and selection

A successful import binds a **local name** in the importing module. The local
name is the alias if one is written, otherwise the last segment of the path (or
the module's name for a module import). The binding is usable in value position,
type position, constant position, and as a path qualifier:

```kova
use nova::utils::add as sum;
use nova::utils::Widget as W;
use std::string as str_util;

fn main() {
    let w: W = W { w: 4 };
    println(sum(1, 2));
    println(str_util::is_ascii("abc"));
}
```

An import **selects**: the name it binds means exactly the item the declaration
names, ahead of the nova-wide short-name reach that a `pub` item otherwise has.
If two modules each declare `value` and the program writes
`use nova::right::value;`, the bare name `value` denotes `right`'s function, not
whichever declaration the nova-wide lookup would have found. Names the module did
not import keep the fallback.

The same item may be imported twice under the same local name; the duplicate is
idempotent. Binding two **different** items to one local name is `E-USE-DUP`:

```
error[E-USE-DUP]: duplicate imported name `value`: already bound to `left::value`
```

A glob import is rejected with `E-USE-GLOB` in this version; name the imported
items explicitly. Glob imports are parsed so that a future version can enable
them without a grammar change.

### 7.3 Re-exports

A `pub use` **re-exports** what it names: other modules can import the name
through the re-exporting module. Re-exports are collected in a pass before any
import is resolved, so the order in which modules are visited does not matter.

```kova
// facade.kova
pub use nova::utils::{plus as increment, Padding};
```

A module can also re-export a **module**, not only an item:

```kova
// facade.kova
pub use nova::io;
```

Then `use facade::io::shout;` resolves `io` through the re-export and reaches
`shout`. A re-export chain is followed link by link. A chain that revisits a link
is `E-USE-CYCLE`:

```
error[E-USE-CYCLE]: re-export cycle: `x` in module `a` re-exports itself
```

### 7.4 Import diagnostics

| Code | Condition |
| --- | --- |
| `E-NAME-007` | the module part of a use path names no module |
| `E-USE-UNRESOLVED` | the module resolves but declares no item of that name and no re-export supplies one |
| `E-USE-DUP` | one local name is bound to two different items |
| `E-USE-VIS` | the item exists but is private to another module |
| `E-USE-PRIVATE` | a private function, constant, or type is reached from another module by a qualified path |
| `E-USE-CYCLE` | a `pub use` chain re-exports itself |
| `E-USE-GLOB` | a glob import is used (not enabled) |
| `E-NAME-008` | the retired `crate::` prefix is written |

The diagnostics are reported at the `use` declaration, at the span of the
offending member. When a group member fails, the message names both the expanded
path and the member as written, so a bad member of a nested group is findable.

## 8. Flat walk mode

When a directory has no `kova.toml`, the compiler compiles every `.kova` file
under it as one nova:

- the walk is lexical (sorted) order;
- each file's module path is its path relative to the directory, extension
  dropped, separators replaced by `::`;
- `main.kova` and `lib.kova` map to the root module;
- the walk **does not follow** `mod` declarations: it compiles the files it
  found, whatever they declare;
- the `mod` graph of the walked files is still validated, with the same load
  states and the same `E-MOD-CYCLE` message as module mode. A missing `mod` file
  is reported at the `mod` declaration and is never followed, so it cannot
  invent a cycle;
- `use std::X;` is resolved exactly as in module mode.

Flat walk mode is intended for loose-file fixtures and library-style directories.
A nova with an entry file SHOULD use module mode.

## 9. The standard library namespace

`use std::X;` loads the standard-library module at `<std-dir>/X.kova` (or
`<std-dir>/X/mod.kova`) under the module path `std::X`. The standard-library
search directories are, in priority order:

1. `$KOVA_STD`, when set;
2. directories derived from the running executable: `<exe-dir>/std`,
   `<exe-dir>/../std`, and `<exe-dir>/../share/kova/std`;
3. `<build-root>/std`, the project root baked in at build time;
4. `<dir>/std` walking up to eight parent directories from the current working
   directory;
5. `/usr/local/share/kova/std`.

`$KOVA_STD` is an instruction, not a hint. When it is set and the directory it
names holds no standard-library source -- no `<name>.kova` module, no
`<name>/mod.kova` directory module, and no `runtime/*.kova` runtime source -- the
compiler refuses to build, with `E-CLI-007` (chapter 09, appendix A.8) naming
the variable and the path. The driver does not skip a `KOVA_STD` it cannot use
and fall through to the directories below: a misspelt path would then compile
against a different standard library than the invocation asked for, and the exit
status the caller measured would describe the repository rather than the request.
The remaining directories are the default, used when `$KOVA_STD` is unset or
empty.

The executable's own directory deliberately comes before the current working
directory, so `kova run` finds the standard library from any directory. A module
that is not found is `E-MOD-NOTFOUND` naming every searched path and a
`KOVA_STD` hint; it is never silently resolved to a built-in. A module that is
found but cannot be loaded is `E-MOD-002`.

The longest prefix of a use path that names an existing standard-library module
is the module loaded; the rest names an item in it. Thus
`use std::collections::HashMap as Map;` loads `std/collections.kova` and leaves
`HashMap` to the resolver, and `use std::io::{self, Read};` loads `std/io.kova`
once for both members.

The standard-library contents are specified in chapter 10.

## 10. Visibility

An item declared without `pub` is **private** to its module. A `pub` item is
reachable from another module by a qualified path or through a `use` import.

`pub` governs **cross-module** access only: inside the module that declares an
item, every item is visible, whether or not it is `pub`. A private helper is
called by the module's own functions with a bare name, exactly as a `pub` one is,
and a private `extern "C" fn` declaration is callable from the module that
declares it. (The reference implementation resolved a bare name only through the
program-wide short-name slot, which the resolver fills for `pub` items, so a
private helper of a child module was `E-CALL-114 unknown function` inside its own
module; every internal helper of the standard library's runtime modules had to be
made `pub` for that reason alone.)

Visibility is enforced on **qualified paths** (`m::item`) and on imports. A bare
name is shared across modules: the root module's declaration wins a name
collision, so a bare name is not the way to cross a module boundary. Write
`m::item` (or import the item) and the visibility check applies.

<!-- kova:program -->
<!-- kova:output
42
-->
```kova
mod hidden {
    struct Secret { value: i32 }   // private to `hidden`
    pub fn make() -> i32 { return 42 }
}

fn main() {
    // let s: hidden::Secret = ...   // E-USE-PRIVATE
    println(hidden::make())          // fine: `pub fn`
}
```

A private item reached from another module is `E-USE-PRIVATE` (qualified path)
or `E-USE-VIS` (import). The rule covers functions, constants, statics, types,
traits, and type aliases. Submodules are treated as public in the reference
implementation, and type aliases are treated as `pub` by the export lookup even
without a `pub` keyword; conforming programs SHOULD mark every item they intend
to share as `pub` (chapter 11).

Struct **fields** are public by default in this version. Field-level `pub` is
accepted and recorded but does not restrict access across modules (chapter 11).

## 11. Module and visibility diagnostics

| Code | Meaning |
| --- | --- |
| `E-MOD-001` | a module file was found but could not be loaded (I/O or parse failure) |
| `E-MOD-002` | a standard-library module was found but could not be loaded |
| `E-MOD-CYCLE` | the module graph contains an import cycle; the message carries the chain |
| `E-MOD-DUP` | two modules claim the same dotted path |
| `E-MOD-NOTFOUND` | `mod name;` resolves to no file, or `use std::name` resolves to no std module |
| `E-NAME-007` | the module part of a path names no module |
| `E-NAME-008` | the retired `crate::` prefix is written |
| `E-USE-PRIVATE` | a private item is reached from another module by a qualified path |
| `E-USE-UNRESOLVED` | a use path names no declared or re-exported item |
| `E-USE-DUP` | one local name is bound to two different items |
| `E-USE-VIS` | a private item is imported from another module |
| `E-USE-CYCLE` | a re-export chain cycles |
| `E-USE-GLOB` | a glob import is used (not enabled) |

## 12. Deviations and known limits

1. **Submodules are always treated as public** by the export lookup. A private
   `mod` can still be reached through a path; conforming programs MUST mark a
   module `pub` when other modules are meant to use it.
2. **Type aliases are always treated as public** by the export lookup, even
   without `pub`.
3. **Struct fields are public by default**, and field-level `pub` has no effect.
4. **A bare name is shared across modules** with the root declaration winning a
   collision. Conforming programs MUST use qualified paths or imports to cross a
   module boundary.
5. **Glob imports are not enabled** (`E-USE-GLOB`).
6. **`mod name` without a terminator is accepted** as a file module. Conforming
   programs SHOULD write `mod name;`.
7. **`use` is item-level only**; there is no block-local import.
8. **`crate::` is rejected** (`E-NAME-008`), not accepted as an alias for `nova::`.
9. **A `mod` cycle is diagnosed by file identity**, so the reported chain may
   show the same file under different module-path spellings.
10. **Flat walk mode does not follow `mod` declarations**; it compiles every
    `.kova` file it finds. A `mod` declaration that points at a file outside the
    walked set is validated (and may be missing) but not loaded by the walk.

## 13. Implementation evidence

- Module discovery, search order, load states, cycle detection, and flat walk:
  `pkg/modloader/modloader.go` (`Load`, `loadModule`, `findModuleFile`,
  `modulePathForFile`, `LoadDirectory`, `LoadWalk`, `checkWalkImports`,
  `loadStdUses`).
- Module expansion and duplicate detection: `pkg/sema/sema.go`
  (`expandInlineModules`, `buildModuleTree`).
- Use-tree expansion, path resolution, visibility, and re-exports:
  `pkg/sema/use_tree.go` (`expandUseTree`, `lookupUseModule`, `bindUse`,
  `collectReexports`, `followReexport`, `bindName`).
- Parser: `pkg/parser/parser_declarations.go` (`parseMod`, `parseModuleBody`,
  `parseUse`, `parseUsePath`, `parseUseSegment`, `rejectPathPrefix`).
- Diagnostics: `pkg/diagnostics/codes.go` (`EMod001`, `EMod002`, `EModCycle`,
  `EModDup`, `EModNotFound`, `EUsePrivate`, `EUseUnresolved`, `EUseDup`,
  `EUseVis`, `EUseCycle`, `EUseGlob`, `EName007`, `EName008`).
- Executable evidence: `pkg/modloader/*_test.go` (cycle, inline module, sibling
  import, std search, use-tree std), `pkg/sema/checker_qualify_test.go`,
  `pkg/sema/use_tree_test.go`, `pkg/sema/checker_dyn_xmod_test.go`, and
  `tests/acceptance/program5_use_tree/` (the grouped-import, alias, `self`,
  re-export, and prefix program quoted in the README).
- The inline-module, visibility, and duplicate-module examples in this chapter
  were checked with the reference `./kova` binary during writing.
