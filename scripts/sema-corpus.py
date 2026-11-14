#!/usr/bin/env python3
"""scripts/sema-corpus.py - measure compiler/sema.kova against stage-0 sema.

`go test ./pkg/harness -run TestSemaParityWholeCorpus` answers one question:
does every fixture either match stage-0 byte for byte or refuse cleanly? That
is the contract's verdict, but it is a *single* number, and the next slice has
to be aimed at the largest class of refusals rather than at a fixture someone
remembers. This script prints the classification *and* the histogram of
refusal reasons, so "a `struct` declaration" being the biggest arm is a
measurement instead of a guess.

Both sides are rebuilt from the working tree by default (`--no-rebuild` reuses
the binaries), because a count measured against a stale driver is not a count
of this commit: the same mistake cost this project a whole corpus report once
(scripts/parity-corpus.py's frozen `--ref`).

    scripts/sema-corpus.py                 # classification + histogram
    scripts/sema-corpus.py --list diverge  # name every fixture in one class
    scripts/sema-corpus.py --json out.json # machine-readable rows

The refusal reasons are the driver's own words (`kfront: the analyzer does not
cover <construct>; see compiler/PARITY-SEMA.md`), so adding an arm to
compiler/sema.kova's catch-all is what makes the histogram finer.
"""
import argparse
import json
import os
import re
import shutil
import subprocess
import sys
import tempfile
from collections import Counter
from concurrent.futures import ThreadPoolExecutor

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))


def corpus():
    rels = []
    for base in ("tests/integration", "tests/acceptance"):
        for dirpath, _dirs, names in os.walk(os.path.join(ROOT, base)):
            for n in names:
                if n.endswith(".kova"):
                    rels.append(os.path.relpath(os.path.join(dirpath, n), ROOT))
    return sorted(rels)


def build(bindir):
    env = dict(os.environ)
    tmp = os.path.join(bindir, "tmp")
    os.makedirs(tmp, exist_ok=True)
    env["TMPDIR"] = tmp
    env["GOTMPDIR"] = tmp
    kova = os.path.join(bindir, "kova")
    semadump = os.path.join(bindir, "semadump")
    kfront = os.path.join(bindir, "kfront")
    run([ "go", "build", "-o", kova, "./cmd/kova"], env)
    run(["go", "build", "-o", semadump, "./cmd/semadump"], env)
    run([kova, "build", "compiler/main.kova", "-o", kfront], env)
    return kova, semadump, kfront


def run(argv, env=None, stdin=b""):
    r = subprocess.run(argv, cwd=ROOT, capture_output=True, env=env, input=stdin)
    if r.returncode != 0:
        sys.stderr.write("%s failed: %s\n" % (" ".join(argv), r.stderr.decode()[:2000]))
        sys.exit(1)
    return r


def stage0(semadump, rels):
    """One batched semadump run: stage-0's @DIAG body for every fixture."""
    inp = ("MODE sema\n" + "\n".join(rels) + "\n").encode()
    r = run([semadump], stdin=inp)
    blocks, cur = {}, None
    for line in r.stdout.decode("utf-8", "replace").splitlines():
        if line.startswith("@@FILE "):
            cur = line[len("@@FILE "):]
            blocks[cur] = []
        elif line == "@END":
            cur = None
        elif cur is not None and line.startswith("d "):
            blocks[cur].append(line)
    return blocks


def drive(kfront, rel):
    env = dict(os.environ)
    env["KOVA_STD"] = os.path.join(ROOT, "std")
    p = subprocess.run([kfront], cwd=ROOT, capture_output=True, env=env,
                       input=("MODE sema\n" + rel + "\n").encode())
    body = None
    if p.returncode == 0:
        body, inside = [], False
        for line in p.stdout.decode("utf-8", "replace").splitlines():
            if line == "@DIAG":
                inside = True
            elif line == "@END":
                inside = False
            elif inside and line.startswith("d "):
                body.append(line)
    return {"rel": rel, "rc": p.returncode, "body": body,
            "stdout": p.stdout.decode("utf-8", "replace"),
            "stderr": p.stderr.decode("utf-8", "replace").strip()}


def classify(rows, blocks):
    for d in rows:
        want = blocks.get(d["rel"])
        d["want"] = want
        if want is None:
            d["state"] = "stage0-missing"
        elif d["rc"] == 0:
            d["state"] = "same" if d["body"] == want else "diverge"
        elif d["rc"] == 2:
            if "PARITY-SEMA.md" in d["stderr"]:
                d["state"] = "refuse-analyzer"
                m = re.search(r"does not cover (.*?); see", d["stderr"])
                d["reason"] = m.group(1) if m else d["stderr"][:80]
            elif "PARITY.md" in d["stderr"]:
                d["state"] = "refuse-parser"
            else:
                d["state"] = "refuse-unnamed"
        else:
            d["state"] = "crash"


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--bindir", default="", help="where the three binaries live (default: a temp dir)")
    ap.add_argument("--no-rebuild", action="store_true")
    ap.add_argument("--json", default="", help="write every row here")
    ap.add_argument("--list", default="", help="print the fixtures of one class")
    ap.add_argument("--jobs", type=int, default=16)
    args = ap.parse_args()

    rels = corpus()
    bindir = args.bindir or tempfile.mkdtemp(prefix="sema-corpus.")
    os.makedirs(bindir, exist_ok=True)
    if args.no_rebuild:
        kfront = os.path.join(bindir, "kfront")
        semadump = os.path.join(bindir, "semadump")
    else:
        _kova, semadump, kfront = build(bindir)

    blocks = stage0(semadump, rels)
    with ThreadPoolExecutor(max_workers=args.jobs) as ex:
        rows = list(ex.map(lambda r: drive(kfront, r), rels))
    classify(rows, blocks)

    counts = Counter(d["state"] for d in rows)
    if args.list:
        for d in rows:
            if d["state"] == args.list:
                print(d["rel"])
        return

    stage0_accept = sum(1 for d in rows if d["want"] == [])
    positives = [d for d in rows if d["want"] == []]
    negatives = [d for d in rows if d["want"]]
    print("corpus=%d (stage-0 accepts %d, rejects %d)" % (len(rows), stage0_accept, len(negatives)))
    print("classification: " + ", ".join("%s=%d" % kv for kv in sorted(counts.items())))
    print("positives: same=%d diverge=%d refused=%d"
          % (sum(1 for d in positives if d["state"] == "same"),
             sum(1 for d in positives if d["state"] == "diverge"),
             sum(1 for d in positives if d["state"].startswith("refuse"))))
    print("negatives: same=%d diverge=%d refused=%d"
          % (sum(1 for d in negatives if d["state"] == "same"),
             sum(1 for d in negatives if d["state"] == "diverge"),
             sum(1 for d in negatives if d["state"].startswith("refuse"))))

    reasons = Counter()
    for d in rows:
        if d["state"] == "refuse-analyzer":
            reasons[(d.get("reason", "?"), "pos" if d["want"] == [] else "neg")] += 1
    print("refusal reasons (count, whether stage-0 accepts the fixture):")
    for (reason, kind), n in reasons.most_common():
        print("  %4d %s  %s" % (n, kind, reason))

    if args.json:
        with open(args.json, "w") as f:
            json.dump({"root": ROOT, "rows": rows}, f)
        print("wrote " + args.json)


if __name__ == "__main__":
    main()
