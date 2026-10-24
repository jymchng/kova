#!/usr/bin/env python3
"""Write the release archive ``kova-compiler.zip`` deterministically.

The archive *is* the release: a reader unpacks it, builds it and runs the suites
from it, so the packaging step sits inside the verification loop (see
``pkg/harness/package_test.go``). Two runs over an unchanged source tree must
therefore produce byte-identical archives -- otherwise "the archive that was
verified" and "the archive that was shipped" can silently differ, which is the
same false-success shape the test harness guards against elsewhere.

``zip(1)`` cannot promise that: it stamps every entry with the file's own mtime,
records the packaging machine's local time zone, and is not installed everywhere.
This module writes the archive with ``zipfile`` instead, setting every field that
could otherwise vary:

* one fixed timestamp for every entry (:data:`FIXED_DATE_TIME`), never a file's
  mtime;
* the file's on-disk permission bits, so the scripts stay executable in the
  archive (``Makefile``, ``scripts/*.sh``, ``tests/run_*.sh``) while data files
  stay plain -- the mode travels in the ZIP external-attributes field, which is
  why ``create_system`` is pinned to Unix (3);
* entries in ascending name order, at the archive root, with no wrapping
  directory and no stored directory entries;
* the build outputs are never packaged (:data:`EXCLUDED_FILES`): the archive is
  source, not a build product;
* no ``.git``/``__pycache__`` directory is walked, so packaging a git checkout
  does not ship its repository metadata.

Byte-identity holds for a fixed Python/zlib, which is what the test pins by
building the archive twice on one machine. The compression level is pinned
explicitly so a change of zlib's *default* level cannot silently change the
output.

Usage::

    scripts/package_zip.py --root DIR --output FILE

Use ``scripts/package.sh`` (or ``make package``) for the whole procedure --
building, ``unzip -t``, the size/sha256 report and installing the deliverables.
"""

from __future__ import annotations

import argparse
import os
import stat
import sys
import zipfile

# One timestamp for every entry: the reproducible-builds rule, the same idea as
# SOURCE_DATE_EPOCH. ZIP stores DOS *local* time, so this is a fixed tuple rather
# than a reading of any clock, and it is the stamp the previous releases were
# published with. It has to be >= 1980-01-01 for the DOS format.
FIXED_DATE_TIME = (2026, 10, 16, 0, 0, 0)

# Pinned so the archive does not depend on zlib's default compression level.
COMPRESS_LEVEL = 9

# Build outputs, never part of the release archive. Archive-relative paths with
# "/" separators.
EXCLUDED_FILES = frozenset(
    {
        "kova",  # `make build`
        "a.out",  # `kova build <file>` default output
        "out.ll",  # `kova ir <file>` default output
        "runtime/kova.o",  # `make runtime`
        "runtime/libkova.a",  # `make runtime`
    }
)

# Directory names that are never walked: VCS metadata and Python bytecode caches
# are not part of the source tree.
EXCLUDED_DIRS = frozenset({".git", "__pycache__"})


def collect(root: str) -> list[str]:
    """Return the archive-relative paths to package, in ascending order."""
    names: list[str] = []
    for dirpath, dirnames, filenames in os.walk(root):
        dirnames[:] = sorted(d for d in dirnames if d not in EXCLUDED_DIRS)
        rel_dir = os.path.relpath(dirpath, root)
        for filename in filenames:
            rel = filename if rel_dir == "." else os.path.join(rel_dir, filename)
            rel = rel.replace(os.sep, "/")
            if rel in EXCLUDED_FILES:
                continue
            path = os.path.join(dirpath, filename)
            # lstat, not stat: a symlink is not a regular file *of the tree*, and
            # os.walk(followlinks=False) has not descended through it either.
            if not stat.S_ISREG(os.lstat(path).st_mode):
                print("package: skipping non-regular file %s" % rel, file=sys.stderr)
                continue
            names.append(rel)
    names.sort()
    return names


def build(root: str, output: str) -> list[str]:
    """Write the archive of *root* to *output*; return the entry names."""
    names = collect(root)
    if not names:
        raise SystemExit("package: refusing to write an empty archive from %s" % root)
    with zipfile.ZipFile(
        output, "w", zipfile.ZIP_DEFLATED, compresslevel=COMPRESS_LEVEL
    ) as archive:
        for rel in names:
            path = os.path.join(root, rel)
            # The full Unix mode, file-type bits included (S_IFREG), exactly as
            # the previous releases carried it: ZIP's external-attributes field
            # holds a `stat.st_mode` value in its high 16 bits, so an extractor
            # that restores permissions sees a regular file with these bits.
            mode = os.stat(path).st_mode & 0xFFFF
            entry = zipfile.ZipInfo(rel, date_time=FIXED_DATE_TIME)
            entry.compress_type = zipfile.ZIP_DEFLATED
            entry.create_system = 3  # Unix: external_attr carries the mode
            entry.external_attr = mode << 16
            entry.internal_attr = 0
            entry.extra = b""
            entry.comment = b""
            with open(path, "rb") as source:
                data = source.read()
            archive.writestr(
                entry,
                data,
                compress_type=zipfile.ZIP_DEFLATED,
                compresslevel=COMPRESS_LEVEL,
            )
    return names


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(
        description="Write kova-compiler.zip deterministically."
    )
    parser.add_argument(
        "--root",
        required=True,
        help="directory whose contents become the archive root",
    )
    parser.add_argument("--output", required=True, help="archive to write")
    args = parser.parse_args(argv)

    root = os.path.abspath(args.root)
    if not os.path.isdir(root):
        parser.error("--root is not a directory: %s" % root)

    names = build(root, args.output)
    print("%d entries" % len(names))
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
