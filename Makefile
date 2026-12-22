# Makefile for the Kova compiler.
#
# Typical workflow:
#   make	    # builds the `kova` binary
#   make ci	# runs everything the CI workflow runs, in the same order
#   make test	# runs all Go unit tests
#   make examples    # builds & runs every example program under examples/
#   make package     # rebuilds the release archive kova-compiler.zip
#   make install     # copies the `kova` binary into /usr/local/bin
#   make clean       # removes build artifacts

GO ?= go
# `-buildvcs=false` disables Go's VCS stamping. The compiler never embeds VCS
# metadata, but `go build` still tries to read the repository it is being built
# from and *aborts* with "error obtaining VCS status ... Use -buildvcs=false"
# when the sources sit in a directory tree that contains a broken .git -- for
# example a release copy unpacked under /tmp, where a parent /tmp/.git exists.
# Building from an extracted copy must work, so stamping is off by default.
# Override with e.g. `make build GOFLAGS=-mod=mod` if you need other flags.
GOFLAGS ?= -buildvcs=false
GCC ?= gcc
LLC ?= llc-19

# Directory of this Makefile. It is baked into the compiler with
# `-X main.buildRootDir=$(ROOT_DIR)` (see `build` below) so that a relocated
# binary can still find the standard library (std/): the module loader looks
# beside the running executable first and then falls back to <root>/std. There
# is no runtime archive to locate any more -- the runtime is std/runtime/*.kova,
# compiled into every program (pkg/rtsrc).
ROOT_DIR := $(abspath $(dir $(lastword $(MAKEFILE_LIST))))

# Prefix for `make install`.
PREFIX ?= /usr/local

.PHONY: all build test clean examples install fmt vet coverage test-integration test-acceptance spec ci package release release-dry-run parity

all: build

# build: compile the kova CLI binary into the project root.
#
# -X main.buildRootDir bakes this directory in as a fallback for locating the
# standard library. The compiler looks for std/ beside the running executable
# first (which is why `./kova run` works from any working directory), but a copy
# installed elsewhere -- `make install` -- is no longer sitting next to std/, so
# it falls back to this path.
build:
	$(GO) build $(GOFLAGS) -ldflags "-X main.buildRootDir=$(ROOT_DIR)" -o kova ./cmd/kova

# test: run the full Go test suite (lexer, parser, sema, etc.).
test:
	$(GO) test ./...

# test-integration: run end-to-end integration tests (compile + run + compare output).
test-integration:
	./tests/run_integration.sh

# test-acceptance: run the Section 8 acceptance programs (complete Kova
# programs, compiled and executed with the real compiler + runtime).
test-acceptance:
	./tests/run_acceptance.sh

# spec: check the specification's marked programs and conformance suites.
# With no flags spec/check.sh runs all four checks -- the marked examples and
# the unit, integration and acceptance suites. `make ci` runs only the marked
# examples (`spec/check.sh --spec`), because the workflow has already run the
# three suites as their own steps by then.
spec:
	./spec/check.sh

# ci: run the steps of .github/workflows/ci.yml, in the workflow's order, from
# one command.
#
# The workflow is the authority on what CI runs, but it is only readable as
# YAML, so reproducing a red run meant reading the workflow and remembering its
# environment. This target is that sequence: build, vet, unit tests, integration,
# acceptance and the specification's marked examples. It stops at the first
# failing step, names it, and ends with a one-line summary either way.
#
# pkg/harness/ci_make_target_test.go keeps the two in lockstep: every `run:`
# command of the workflow's check steps must appear here, in the same order, and
# every target this recipe invokes must be one the workflow names. The
# environment-provisioning steps (installing LLVM, verifying the toolchain) are
# the runner's, not the tree's, so they are not part of this target.
ci:
	@set -e; \
	run() { \
		name="$$1"; shift; \
		printf '==> ci: %s\n' "$$name"; \
		if ! "$$@"; then \
			printf 'ci: FAILED at step %s\n' "$$name"; \
			exit 1; \
		fi; \
	}; \
	run build $(MAKE) --no-print-directory build; \
	run vet $(MAKE) --no-print-directory vet; \
	run test $(MAKE) --no-print-directory test; \
	run test-integration $(MAKE) --no-print-directory test-integration; \
	run test-acceptance $(MAKE) --no-print-directory test-acceptance; \
	run spec ./spec/check.sh --spec; \
	printf 'ci: PASSED (build, vet, test, test-integration, test-acceptance, spec)\n'

# parity: classify the front-end parity corpus (compiler/PARITY.md) with both
# sides built from *this* working tree.
#
# scripts/parity-corpus.py used to default to a driver and a frontdump frozen in
# /root/gotmp, so re-running it after a parser change printed the numbers of the
# day those binaries were copied and a "corpus count" described a stale snapshot
# rather than the commit under discussion. The script now builds
# ./cmd/frontdump and compiler/main.kova into a scratch directory outside the
# repository, refuses to run against a binary older than the sources it must
# reflect, and prints the commit plus both build times in its header. `--rebuild`
# (implied here) makes the number reproducible: two `make parity` runs over one
# commit rebuild from the same sources before classifying.
#
#   make parity
#   make parity PARITY_ARGS="--jobs 8"
#   make parity PARITY_ARGS="--why tests/integration/foo.kova"
parity:
	@scripts/parity-corpus.py --rebuild $(PARITY_ARGS)

# coverage: measure statement coverage of all compiler packages.
# Writes a coverage profile and prints a per-package summary.
# Use `make coverage MODE=html` to generate an HTML report.
coverage:
	@scripts/coverage.sh $(if $(MODE),--$(MODE),)

# vet: run go vet across the module.
vet:
	$(GO) vet ./...

# fmt: run gofmt on the project sources.
fmt:
	$(GO) fmt ./...

# install: copy the freshly-built `kova` binary into $(PREFIX)/bin and install
# the standard library next to it under $(PREFIX)/share/kova/std.
#
# The standard library has to be installed too: std/runtime/*.kova is the
# runtime (there is no C runtime to install any more), and the module loader
# looks for std/ beside the binary first and falls back to the build-time root
# (see `build`), so an installed compiler needs its own copy. This may require
# elevated privileges (sudo make install).
install: build
	install -d "$(DESTDIR)$(PREFIX)/bin"
	install -m 0755 kova "$(DESTDIR)$(PREFIX)/bin/kova"
	install -d "$(DESTDIR)$(PREFIX)/share/kova/std"
	cp -R std/. "$(DESTDIR)$(PREFIX)/share/kova/std/"

# examples: build & run every example program under examples/ to verify they
# still work end-to-end.
#
# An "example program" is:
#   * any *.kova file directly under examples/ (a single-file example), and
#   * any main.kova inside an example directory (a multi-file nova such as
#     examples/multimod/main.kova, which pulls in math_utils.kova and
#     greetings.kova).
# The other modules of a nova (e.g. examples/multimod/math_utils.kova) have no
# entry point of their own and are compiled through their nova's main.kova, so
# they are deliberately not each run directly.
#
# Each program is run with the freshly built `kova` binary; the target fails
# (and halts) on the first example that errors out. It also fails when it
# discovers no example at all, so a broken discovery rule cannot silently turn
# the suite green.
examples: build
	@set -e; \
	n=0; \
	for f in $$(find examples -type f -name '*.kova' | sort); do \
		if [ "$$(dirname "$$f")" != "examples" ] && [ "$$(basename "$$f")" != "main.kova" ]; then \
			continue; \
		fi; \
		n=$$((n + 1)); \
		echo "==> $$f"; \
		./kova run "$$f"; \
	done; \
	if [ "$$n" -eq 0 ]; then \
		echo "error: no example programs found under examples/ (expected examples/*.kova and examples/**/main.kova)" >&2; \
		exit 1; \
	fi; \
	echo "==> $$n example program(s) ran successfully"

# package: rebuild the release archive `kova-compiler.zip` from this directory
# and install it at the deliverable locations (the repository's parent directory
# and /home/z/my-project/download).
#
# The archive is source only: `make build`'s ./kova and the object files it
# writes are never packaged, so this target needs no compiler toolchain beyond python3 and
# `unzip`. It is *reproducible* - two runs over an unchanged tree produce
# byte-identical archives, which is what lets the archive that was verified be
# the archive that is shipped. See scripts/package.sh for the procedure and
# scripts/package_zip.py for the format rules (one fixed timestamp per entry,
# on-disk permission bits, ascending names, entries at the archive root); the
# rules are pinned by pkg/harness/package_test.go.
#
# Extra arguments are forwarded, e.g.:
#   make package PACKAGE_ARGS="-o /tmp/kova-compiler.zip /tmp/dest"
package:
	@scripts/package.sh $(PACKAGE_ARGS)

# release: build the release artifacts for a version tag and publish them.
#
# The whole procedure lives in scripts/release.sh, which is also what the
# tag-triggered workflow (.github/workflows/release.yml) runs -- so the artifacts
# a release contains can be produced, inspected and checksummed locally before
# the tag exists. `make release VERSION=v1.2.3` publishes; `make release-dry-run`
# only builds and checksums. Both accept RELEASE_ARGS, e.g.
#   make release-dry-run VERSION=v0.1.0 RELEASE_ARGS="--dist /tmp/dist"
release:
	@scripts/release.sh $(if $(VERSION),--version $(VERSION),) $(RELEASE_ARGS)

release-dry-run:
	@scripts/release.sh --dry-run $(if $(VERSION),--version $(VERSION),) $(RELEASE_ARGS)

# clean: remove build artifacts and stray intermediate files emitted by the
# compiler driver (.ll, .o, a.out). The `kova` binary itself is also removed.
clean:
	rm -f kova *.o *.ll a.out
	rm -f out.ll
