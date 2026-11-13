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

Both sides are *built from this working tree* by default: `go build
./cmd/frontdump` and `./kova build compiler/main.kova`, with the resulting
binaries written to a scratch directory outside the repository. That is the
whole point of the script -- a corpus number is only meaningful for the commit
it was measured on, and a driver frozen in /root/gotmp described that binary
rather than HEAD, which is how "same=171 diverge=17" was once reported as the
state of a tree that had already moved on. The report header names the commit,
the build time of each side and the newest source file each side was built
from, so a number in a commit message can be reproduced exactly:

    make parity                     # rebuild both sides, then classify
    scripts/parity-corpus.py        # reuse a build that is still fresh
    scripts/parity-corpus.py --rebuild
    scripts/parity-corpus.py --why tests/integration/foo.kova

A binary passed with --ref/--driver is checked against the sources it must
reflect. If it is older than any of them the script refuses to run (exit 2)
instead of printing a number for a stale snapshot; --allow-stale is the
explicit escape hatch for measuring a frozen snapshot on purpose.

Usage:
    scripts/parity-corpus.py [--ref PATH] [--driver PATH] [--rebuild]
                             [--build-dir DIR] [--jobs N] [--allow-stale]
                             [--json OUT] [--why FILE] [--quiet]
"""

import argparse
import collections
import concurrent.futures
import glob
import json
import os
import re
import subprocess
import sys
import tempfile
import time

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
ROOTS = ["tests/integration", "tests/acceptance"]

# Source trees each side has to reflect. stage-0 is a Go program (a change to
# any package it links, or to go.mod, can change its output), while the driver
# is compiled from compiler/*.kova against std/*.kova by the Kova CLI, which is
# itself built from cmd/ + pkg/ -- so a change anywhere in either tree makes a
# cached driver stale.
GO_SOURCE_DIRS = ["cmd", "pkg"]
GO_SOURCE_FILES = ["go.mod", "go.sum"]
KOVA_SOURCE_DIRS = ["compiler", "std"]
KOVA_SOURCE_SUFFIXES = (".kova", ".shape")

# The two binaries this script builds and the env var that bounds the caller's
# taste. KOVA_PARITY_BUILD_DIR mirrors KOVA_TEST_TMPDIR's role for the
# integration suite: on a machine whose /tmp is full or read-only the caller
# needs one documented way to point the build somewhere writable.
BUILD_ENV = "KOVA_PARITY_BUILD_DIR"


def corpus(root):
    files = []
    for rel in ROOTS:
        files += glob.glob(os.path.join(root, rel, "**", "*.kova"), recursive=True)
    return sorted(f for f in files if os.path.isfile(f))


def root_path():
    return ROOT


def run(binary, path, mode="both"):
    stdin = "MODE %s\n%s\n" % (mode, os.path.abspath(path))
    return subprocess.run([binary], input=stdin, text=True,
                          capture_output=True, cwd=root_path())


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


# --------------------------------------------------------------------------
# Building both sides from the working tree
# --------------------------------------------------------------------------

def _walk_sources(rel_dirs, suffixes):
    out = []
    for rel in rel_dirs:
        base = os.path.join(ROOT, rel)
        if not os.path.isdir(base):
            continue
        for dirpath, dirnames, filenames in os.walk(base):
            dirnames[:] = sorted(d for d in dirnames if d != ".git")
            for name in filenames:
                if name.endswith(suffixes):
                    out.append(os.path.join(dirpath, name))
    return out


def go_sources():
    paths = _walk_sources(GO_SOURCE_DIRS, (".go",))
    for name in GO_SOURCE_FILES:
        path = os.path.join(ROOT, name)
        if os.path.isfile(path):
            paths.append(path)
    return sorted(set(paths))


def kova_sources():
    return sorted(set(_walk_sources(KOVA_SOURCE_DIRS, KOVA_SOURCE_SUFFIXES)))


def newest(paths):
    """Return (mtime, repo-relative path) of the newest file in `paths`."""
    if not paths:
        return 0.0, "<none>"
    path = max(paths, key=os.path.getmtime)
    return os.path.getmtime(path), os.path.relpath(path, ROOT)


def iso(mtime):
    return time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime(mtime))


def git_identity():
    """Return (short commit, 'clean'/'dirty') for the working tree."""
    try:
        head = subprocess.run(["git", "rev-parse", "--short", "HEAD"], cwd=ROOT,
                              capture_output=True, text=True, check=True).stdout.strip()
        status = subprocess.run(["git", "status", "--porcelain"], cwd=ROOT,
                                capture_output=True, text=True, check=True).stdout
    except (OSError, subprocess.CalledProcessError):
        return "unknown", "unknown"
    return head, ("dirty" if status.strip() else "clean")


def fail(msg):
    print(msg, file=sys.stderr)
    sys.exit(2)


def scratch_dir(requested):
    """Create (or reuse) the build directory, naming the env var on failure."""
    path = requested or os.environ.get(BUILD_ENV) or \
        os.path.join(tempfile.gettempdir(), "kova-parity-build")
    path = os.path.abspath(path)
    try:
        os.makedirs(path, exist_ok=True)
        probe = os.path.join(path, ".write-probe")
        with open(probe, "w") as fh:
            fh.write("ok")
        os.unlink(probe)
    except OSError as exc:
        fail("parity-corpus: cannot use build directory %s (%s).\n"
             "  Set %s to a writable directory outside the repository."
             % (path, exc, BUILD_ENV))
    return path


def run_build(argv, what, cwd, env=None):
    proc = subprocess.run(argv, cwd=cwd, text=True, capture_output=True, env=env)
    if proc.returncode != 0:
        fail("parity-corpus: building %s failed (exit %d):\n  %s\n%s%s"
             % (what, proc.returncode, " ".join(argv),
                proc.stdout, proc.stderr))
    return proc


def needs_rebuild(binary, stamp, key, sources_newest, head, force):
    if force or not os.path.isfile(binary):
        return True, "missing" if not os.path.isfile(binary) else "--rebuild"
    if not stamp or stamp.get(key + "_commit") != head:
        return True, "the recorded build is from %s, not %s" % (
            (stamp or {}).get(key + "_commit", "<unknown>"), head)
    built = os.path.getmtime(binary)
    if built < sources_newest:
        return True, "a source file is newer than the binary"
    return False, ""


def build_side(name, build_dir, force, head):
    """Build one side into `build_dir` unless the cached build is still fresh.

    Returns a dict describing the binary: path, build time, commit it was built
    at and the newest source file it reflects.
    """
    if name == "frontdump":
        sources = go_sources()
        binary = os.path.join(build_dir, "frontdump")
        argv = ["go", "build", "-buildvcs=false", "-o", binary, "./cmd/frontdump"]
    else:  # kfront
        sources = kova_sources() + go_sources()
        binary = os.path.join(build_dir, "kfront")
        cli = os.path.join(build_dir, "kova")
        argv = None  # the driver is built in two steps below

    sources_newest, sources_file = newest(sources)
    stamp_path = os.path.join(build_dir, "build.json")
    try:
        with open(stamp_path) as fh:
            stamp = json.load(fh)
    except (OSError, ValueError):
        stamp = {}

    rebuild, why = needs_rebuild(binary, stamp, name, sources_newest, head, force)

    if not rebuild:
        return {"path": binary, "mtime": os.path.getmtime(binary),
                "commit": stamp.get(name + "_commit", head),
                "sources_newest": sources_newest, "sources_file": sources_file,
                "rebuilt": False, "why": "cached"}

    if name == "frontdump":
        run_build(argv, "stage-0's frontdump", ROOT)
    else:
        # The Kova CLI is the tool that builds the driver; build it with the
        # Makefile's build-time root baked in so std/ is found from anywhere.
        if not os.path.isfile(cli) or force or \
                os.path.getmtime(cli) < newest(go_sources())[0]:
            run_build(["go", "build", "-buildvcs=false",
                       "-ldflags", "-X main.buildRootDir=" + ROOT,
                       "-o", cli, "./cmd/kova"], "the Kova CLI", ROOT)
        env = dict(os.environ)
        env["KOVA_STD"] = os.path.join(ROOT, "std")
        # Build from the scratch directory so no .ll/.o/a.out lands in the repo.
        run_build([cli, "build", os.path.join(ROOT, "compiler/main.kova"),
                   "-o", binary], "the Kova front-end driver", build_dir, env)

    stamp[name + "_commit"] = head
    stamp[name + "_mtime"] = os.path.getmtime(binary)
    stamp[name + "_sources_newest"] = iso(sources_newest)
    try:
        with open(stamp_path, "w") as fh:
            json.dump(stamp, fh, indent=1, sort_keys=True)
    except OSError:
        pass  # the binary is usable; the stamp only makes reuse cheaper
    return {"path": binary, "mtime": os.path.getmtime(binary), "commit": head,
            "sources_newest": sources_newest, "sources_file": sources_file,
            "rebuilt": True, "why": why}


def check_given(role, path, sources, flag, allow_stale):
    """Refuse to measure a binary that cannot reflect the working tree."""
    if not os.path.isfile(path):
        fail("parity-corpus: %s %s does not exist (from %s)" % (role, path, flag))
    sources_newest, sources_file = newest(sources)
    built = os.path.getmtime(path)
    stale = built < sources_newest
    if stale and not allow_stale:
        fail(
            "parity-corpus: refusing to run: the %s %s\n"
            "  was built %s, which is older than its newest source %s (%s).\n"
            "  A corpus number measured with it describes that frozen binary,\n"
            "  not this working tree. Drop %s so the script builds one, rebuild\n"
            "  it, or pass --allow-stale to measure the snapshot on purpose."
            % (role, path, iso(built), sources_file, iso(sources_newest), flag))
    return {"path": path, "mtime": built,
            "commit": "given (%s)" % flag,
            "sources_newest": sources_newest, "sources_file": sources_file,
            "rebuilt": False, "why": "stale, --allow-stale" if stale else "fresh"}


def describe(role, side, given):
    line = "  %-12s %s" % (role, side["path"])
    if given:
        line += "  (supplied by %s, built %s)" % (given, iso(side["mtime"]))
    else:
        line += "  (%s at %s from %s)" % (
            "built" if side["rebuilt"] else "reused",
            iso(side["mtime"]), side["commit"])
    return line


def report_header(ref, driver, head, dirty, given_ref, given_driver, build_dir):
    print("front-end corpus classification")
    print("  measured at  %s" % iso(time.time()))
    print("  git          %s (%s)" % (head, dirty))
    if build_dir:
        print("  build dir    %s" % build_dir)
    print(describe("frontdump", ref, given_ref))
    print("  %-12s newest %s (%s)" % (
        "go sources", ref["sources_file"], iso(ref["sources_newest"])))
    print(describe("kfront", driver, given_driver))
    print("  %-12s newest %s (%s)" % (
        "kova sources", driver["sources_file"], iso(driver["sources_newest"])))
    print()


def main():
    ap = argparse.ArgumentParser(
        description="Classify the front-end parity corpus, building both sides "
                    "from the working tree by default.")
    ap.add_argument("--ref", metavar="PATH",
                    help="frontdump to use instead of building ./cmd/frontdump")
    ap.add_argument("--driver", metavar="PATH",
                    help="kfront to use instead of building compiler/main.kova")
    ap.add_argument("--rebuild", action="store_true",
                    help="rebuild both sides even when a cached build is fresh")
    ap.add_argument("--build-dir", metavar="DIR",
                    help="where the two binaries are built (default: $%s or "
                         "<tmp>/kova-parity-build)" % BUILD_ENV)
    ap.add_argument("--jobs", type=int, default=min(32, (os.cpu_count() or 4)),
                    metavar="N", help="files classified concurrently (default: %(default)s)")
    ap.add_argument("--allow-stale", action="store_true",
                    help="measure a --ref/--driver older than its sources anyway "
                         "(the number then describes that binary, not HEAD)")
    ap.add_argument("--json", help="write the per-file rows and header as JSON")
    ap.add_argument("--why", metavar="FILE",
                    help="print the classification and driver message for one file")
    ap.add_argument("--quiet", action="store_true", help="no progress on stderr")
    args = ap.parse_args()

    head, dirty = git_identity()
    build_dir = None
    if args.ref:
        ref = check_given("frontdump", os.path.abspath(args.ref), go_sources(),
                          "--ref", args.allow_stale)
    if args.driver:
        driver = check_given("kfront", os.path.abspath(args.driver),
                             kova_sources() + go_sources(), "--driver",
                             args.allow_stale)
    if not args.ref or not args.driver:
        build_dir = scratch_dir(args.build_dir)
    if not args.ref:
        ref = build_side("frontdump", build_dir, args.rebuild, head)
    if not args.driver:
        driver = build_side("kfront", build_dir, args.rebuild, head)

    files = corpus(ROOT)
    if args.why:
        report_header(ref, driver, head, dirty, bool(args.ref), bool(args.driver),
                      build_dir)
        kind, msg = classify(ref["path"], driver["path"], args.why)
        print("%s: %s" % (kind, msg))
        return 0

    report_header(ref, driver, head, dirty, bool(args.ref), bool(args.driver),
                  build_dir)

    started = time.time()
    rows = [None] * len(files)
    done = 0
    with concurrent.futures.ThreadPoolExecutor(max_workers=max(1, args.jobs)) as pool:
        futures = {pool.submit(classify, ref["path"], driver["path"], f): i
                   for i, f in enumerate(files)}
        for fut in concurrent.futures.as_completed(futures):
            i = futures[fut]
            kind, msg = fut.result()
            rows[i] = {"file": os.path.relpath(files[i], ROOT),
                       "kind": kind, "msg": msg}
            done += 1
            if not args.quiet and done % 100 == 0:
                print("  ... %d/%d" % (done, len(files)), file=sys.stderr)
    elapsed = time.time() - started

    counts = collections.Counter(r["kind"] for r in rows)
    print("%d files in %.1fs: %s" % (
        len(rows), elapsed,
        "  ".join("%s=%d" % (k, counts[k]) for k in
                  ("same", "diverge", "refused", "crash"))))
    print("  measured at commit %s (%s); both sides built from this tree"
          % (head, dirty))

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
        header = {
            "measured_at": iso(time.time()),
            "seconds": round(elapsed, 2),
            "git": {"commit": head, "tree": dirty},
            "frontdump": {k: ref[k] for k in ("path", "commit", "sources_file")},
            "kfront": {k: driver[k] for k in ("path", "commit", "sources_file")},
            "frontdump_built": iso(ref["mtime"]),
            "kfront_built": iso(driver["mtime"]),
            "counts": dict(counts),
            "rows": rows,
        }
        with open(args.json, "w") as fh:
            json.dump(header, fh, indent=1)
    return 0


if __name__ == "__main__":
    sys.exit(main())
