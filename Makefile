BINARY := cred

GOVULNCHECK_VERSION := v1.9.0
GOVULNCHECK         := go run golang.org/x/vuln/cmd/govulncheck@$(GOVULNCHECK_VERSION)

# Swift bridge for the Secure Enclave (ADR-009), built as a static library for
# arm64 only: cred supports Apple silicon Macs, not Intel Macs.
SWIFT_SRC  := internal/enclave/swift/bridge.swift
SWIFT_DIR  := build/swift
SWIFT_LIB  := $(SWIFT_DIR)/libcredenclave.a
# The oldest macOS that cred supports (ADR-010). Without it, cgo objects and
# the final link default to the macOS of the build machine. Keep it in sync
# with .goreleaser.yml (CGO flags and the cask's depends_on) and README.md,
# and at or above the oldest macOS that the Go toolchain supports.
MACOS_MIN := 26.0

# Passed through the environment, not a #cgo LDFLAGS directive: Go rejects the
# section swiftc emits in objects named by a directive (see internal/enclave).
# CGO_CFLAGS is part of Go's build cache key, so objects built for another
# macOS version are not reused.
# Go records CGO_LDFLAGS for every cgo package, runtime/cgo included, so the
# final link gets the library twice and ld warns about it. The linker skips
# the second copy, so only the warning is turned off. Passing the library
# through -extldflags instead avoids the duplicate, but only works because Go
# tolerates the failed link of internal/enclave's _cgo_.o.
export CGO_CFLAGS  := -mmacosx-version-min=$(MACOS_MIN)
export CGO_LDFLAGS := -mmacosx-version-min=$(MACOS_MIN) $(CURDIR)/$(SWIFT_LIB) -Wl,-no_warn_duplicate_libraries

# The library is arm64 only, so the Go build must target arm64 even when the
# Go toolchain is x86_64 (run under Rosetta) or GOARCH is set in the shell.
# Setting GOARCH alone would turn cgo off for that cross build, so CGO_ENABLED
# is set too.
export GOARCH      := arm64
export CGO_ENABLED := 1

.PHONY: all build install clean test test-integration lint vulncheck fmt tidy swift help

all: build

swift: $(SWIFT_LIB)

# Depends on the Makefile so that a change to MACOS_MIN rebuilds the library.
$(SWIFT_LIB): $(SWIFT_SRC) Makefile
	mkdir -p $(SWIFT_DIR)
	swiftc -parse-as-library -c -O -module-name CredEnclave \
		-target arm64-apple-macos$(MACOS_MIN) \
		-o $(SWIFT_DIR)/bridge.o $(SWIFT_SRC)
	rm -f $@
	ar rcs $@ $(SWIFT_DIR)/bridge.o

build: tidy swift
	go build -o $(BINARY) .

install: tidy swift
	go install .

clean:
	rm -f $(BINARY)
	rm -rf $(SWIFT_DIR)

test: swift
	go test ./...

test-integration: swift
	go test -tags integration -v -count=1 ./integration/

lint: swift
	go vet ./...

# Not part of lint: the result depends on that day's vulnerability database,
# not on the code. CI runs it via .github/workflows/govulncheck.yml.
# The standard library is checked against the Go version running this.
vulncheck: swift
	$(GOVULNCHECK) ./...

fmt:
	gofmt -w .

tidy:
	go mod tidy

help:
	@echo "Usage:"
	@echo "  make build   - Build binary (go mod tidy + go build)"
	@echo "  make install - Install to GOPATH/bin (go install)"
	@echo "  make test    - Run tests"
	@echo "  make lint    - Run go vet"
	@echo "  make vulncheck - Check for known vulnerabilities (govulncheck)"
	@echo "  make fmt     - Run gofmt"
	@echo "  make tidy    - Run go mod tidy"
	@echo "  make swift   - Build the Swift bridge for the Secure Enclave"
	@echo "  make clean   - Remove binary and build outputs"
