#!/usr/bin/env python3
"""Categorise the front-end parity corpus for the Kova parser.

For every .kova file under tests/integration and tests/acceptance it runs
stage-0's front end (./frontdump) and the Kova driver (compiler/main.kova) in
`MODE both` and reports one of four outcomes:

    same     the driver's block is byte-identical to stage-0's
    diverge  both produced a block, but they differ
    refused  the driver exited 2 (a construct outside the implemented grammar)
    crash    the driver died on a signal or exited with an unexpected status

Refusals are grouped by the message the driver prints (it names the construct),
so the report says which grammar to write next rather than merely how many
files fail. `--why` prints the message for one file.

Usage:
    scripts/parity-corpus.py [--ref DIR] [--driver PATH] [--json OUT] [--why FILE]
"""

import argparse
import collections
import glob
import json
import os
import re
import subprocess
import sys

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
ROOTS = ["tests/integration", "tests/acceptance"]


def corpus(root):
    files = []
    for rel in ROOTS:
        files += glob.glob(os.path.join(root, rel, "**", "*.kova"), recursive=True)
    return sorted(f for f in files if os.path.isfile(f))


def run(binary, path, mode="both"):
    stdin = "MODE %s\n%s\n" % (mode, os.path.abspath(path))
    return subprocess.run([binary], input=stdin, text=True,
                          capture_output=True, cwd=root_path())


def root_path():
    return ROOT


def classify(ref, driver, path):
    r = run(ref, path)
    g = run(driver, path)
    if g.returncode == 0:
        return ("same" if r.stdout == g.stdout else "diverge"), g.stderr.strip()
    if g.returncode == 2:
        return "refused", g.stderr.strip()
    if g.returncode < 0 or g.returncode >= 128:
        return "crash", "signal %d" % (-g.returncode if g.returncode < 0 else g.returncode - 128)
    return "crash", "exit %d" % g.returncode


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--ref", default="/root/gotmp/v45/frontdump")
    ap.add_argument("--driver", default="/root/gotmp/v45/kfront")
    ap.add_argument("--json")
    ap.add_argument("--why", metavar="FILE")
    args = ap.parse_args()

    files = corpus(ROOT)
    if args.why:
        kind, msg = classify(args.ref, args.driver, args.why)
        print(kind, msg)
        return 0

    rows = []
    for f in files:
        kind, msg = classify(args.ref, args.driver, f)
        rows.append({"file": os.path.relpath(f, ROOT), "kind": kind, "msg": msg})

    counts = collections.Counter(r["kind"] for r in rows)
    print("%d files: %s" % (len(rows),
                           "  ".join("%s=%d" % (k, counts[k]) for k in
                                     ("same", "diverge", "refused", "crash"))))

    reasons = collections.Counter()
    for r in rows:
        if r["kind"] == "refused":
            m = re.sub(r" at .*", "", r["msg"])
            m = m.replace("kfront: the parser's first slice does not cover ", "")
            reasons[m] += 1
    print("\nrefusals by construct:")
    for msg, n in reasons.most_common():
        print("  %4d  %s" % (n, msg))

    for kind in ("diverge", "crash"):
        rs = [r for r in rows if r["kind"] == kind]
        if rs:
            print("\nfirst %s examples:" % kind)
            for r in rs[:15]:
                print("  %s %s" % (r["file"], r["msg"][:120]))

    if args.json:
        with open(args.json, "w") as fh:
            json.dump(rows, fh, indent=1)
    return 0


if __name__ == "__main__":
    sys.exit(main())
