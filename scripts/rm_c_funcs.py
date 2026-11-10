#!/usr/bin/env python3
"""Remove named C function definitions (plus their leading comment block) from
runtime/kova.c, so the Kova definition is the only one left.

Usage: rm_c_funcs.py name1 name2 ...
Prints how many were removed and fails loudly if a name is not found.
"""
import re
import sys

PATH = "runtime/kova.c"


def main(names):
    lines = open(PATH).read().split("\n")
    removed = []
    missing = []
    for name in names:
        pat = re.compile(r"\b" + re.escape(name) + r"\s*\(")
        start = None
        for i, line in enumerate(lines):
            if line.startswith("//") or line.startswith(" ") or line.startswith("\t"):
                continue
            if pat.search(line) and ";" not in line:
                start = i
                break
        if start is None:
            missing.append(name)
            continue
        # Walk forward to the line that is exactly "}" (definition bodies in
        # kova.c close at column 0).
        end = None
        for j in range(start, len(lines)):
            if lines[j] == "}":
                end = j
                break
        if end is None:
            missing.append(name)
            continue
        # Also drop the contiguous comment block directly above the signature.
        cstart = start
        while cstart > 0 and (lines[cstart - 1].startswith("//") or lines[cstart - 1].startswith("static const")):
            cstart -= 1
        del lines[cstart:end + 1]
        removed.append(name)
    open(PATH, "w").write("\n".join(lines))
    print("removed %d, missing %d" % (len(removed), len(missing)))
    for m in missing:
        print("  MISSING:", m)
    return 1 if missing else 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
