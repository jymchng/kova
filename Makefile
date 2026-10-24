# Makefile for the Kova compiler.
#
# Typical workflow:
#   make	    # builds the `kova` binary
#   make test	# runs all Go unit tests
#   make runtime     # builds runtime/libkova.a (linked into native binaries)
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
# `-X main.buildRuntimeDir=$(ROOT_DIR)` (see `build` below) so that a relocated
# binary can still find the C runtime (runtime/kova.c) it was compiled with --
# `kova` resolves the runtime next to itself first, so the baked-in root is only
# a fallback (after `make install`, for example). The same root is what lets a
# relocated binary find the standard library (std/): the module loader looks
# beside the running executable first and then falls back to <root>/std.
ROOT_DIR := $(abspath $(dir $(lastword $(MAKEFILE_LIST))))

# Prefix for `make install`.
PREFIX ?= /usr/local

.PHONY: all build test clean examples install runtime fmt vet coverage test-integration test-acceptance package

all: build

# build: compile the kova CLI binary into the project root.
#
# -X main.buildRuntimeDir bakes this directory in as a fallback for locating
# runtime/kova.c. The compiler looks for the runtime beside the running
# executable first (which is why `./kova run` works from any working directory),
# but a copy installed elsewhere -- `make install` -- is no longer sitting next
# to the runtime, so it falls back to this path.
build:
	$(GO) build $(GOFLAGS) -ldflags "-X main.buildRuntimeDir=$(ROOT_DIR)" -o kova ./cmd/kova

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

# runtime: compile the C runtime into a static archive `runtime/libkova.a`.
# The compiler links this archive into every native executable so that
# built-in print/println, string allocation, and the bump-pointer GC are
# available to every Kova program.
runtime:
	$(GCC) -c -O2 -fPIC runtime/kova.c -o runtime/kova.o
	ar rcs runtime/libkova.a runtime/kova.o

# install: copy the freshly-built `kova` binary into $(PREFIX)/bin and install
# the C runtime source next to it under $(PREFIX)/share/kova/runtime.
#
# The runtime has to be installed too: the compiler locates runtime/kova.c to
# link it into every native binary, and an installed compiler is no longer next
# to the source tree. `$(PREFIX)/share/kova/runtime/kova.c` is exactly the
# system-wide location `findRuntime` looks in, so `make install` alone produces a
# usable compiler (not only the baked-in build directory, which stops being
# valid as soon as the source tree moves).
# This may require elevated privileges (sudo make install).
install: build
	install -d "$(DESTDIR)$(PREFIX)/bin"
	install -m 0755 kova "$(DESTDIR)$(PREFIX)/bin/kova"
	install -d "$(DESTDIR)$(PREFIX)/share/kova/runtime"
	install -m 0644 runtime/kova.c runtime/kova.h "$(DESTDIR)$(PREFIX)/share/kova/runtime/"

# examples: build & run every example program under examples/ to verify they
# still work end-to-end.
#
# An "example program" is:
#   * any *.kova file directly under examples/ (a single-file example), and
#   * any main.kova inside an example directory (a multi-file crate such as
#     examples/multimod/main.kova, which pulls in math_utils.kova and
#     greetings.kova).
# The other modules of a crate (e.g. examples/multimod/math_utils.kova) have no
# entry point of their own and are compiled through their crate's main.kova, so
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
# The archive is source only: `make build`'s ./kova and the runtime objects are
# never packaged, so this target needs no compiler toolchain beyond python3 and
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

# clean: remove build artifacts and stray intermediate files emitted by the
# compiler driver (.ll, .o, a.out). The `kova` binary itself is also removed.
clean:
	rm -f kova *.o *.ll a.out
	rm -f runtime/kova.o runtime/libkova.a
	rm -f out.ll
