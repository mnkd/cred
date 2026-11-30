BINARY := cred

GOVULNCHECK_VERSION := v1.9.0
GOVULNCHECK         := go run golang.org/x/vuln/cmd/govulncheck@$(GOVULNCHECK_VERSION)

# Swift bridge for the Secure Enclave (ADR-009), built as one static library
# that holds both architectures, so either GOARCH links the same file.
SWIFT_SRC  := internal/enclave/swift/bridge.swift
SWIFT_DIR  := build/swift
SWIFT_LIB  := $(SWIFT_DIR)/libcredenclave.a
# The oldest macOS that Go's linker targets (Go 1.27: 13.0). Without it, cgo
# objects and the final link default to the macOS of the build machine, which
# raises cred's minimum. Check it when the Go toolchain changes.
MACOS_MIN := 13.0

# Passed through the environment, not a #cgo LDFLAGS directive: Go rejects the
# section swiftc emits in objects named by a directive (see internal/enclave).
# CGO_CFLAGS is part of Go's build cache key, so objects built for another
# macOS version are not reused.
export CGO_CFLAGS  := -mmacosx-version-min=$(MACOS_MIN)
export CGO_LDFLAGS := -mmacosx-version-min=$(MACOS_MIN) $(CURDIR)/$(SWIFT_LIB)

.PHONY: all build install clean test test-integration lint vulncheck fmt tidy swift help

all: build

swift: $(SWIFT_LIB)

$(SWIFT_LIB): $(SWIFT_SRC)
	mkdir -p $(SWIFT_DIR)
	for arch in arm64 x86_64; do \
		swiftc -parse-as-library -c -O -module-name CredEnclave \
			-target $$arch-apple-macos$(MACOS_MIN) \
			-o $(SWIFT_DIR)/bridge-$$arch.o $(SWIFT_SRC) || exit 1; \
		rm -f $(SWIFT_DIR)/libcredenclave-$$arch.a; \
		ar rcs $(SWIFT_DIR)/libcredenclave-$$arch.a $(SWIFT_DIR)/bridge-$$arch.o || exit 1; \
	done
	lipo -create -output $@ $(SWIFT_DIR)/libcredenclave-arm64.a $(SWIFT_DIR)/libcredenclave-x86_64.a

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
