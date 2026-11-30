# Exploratory build for plan 025. Not part of cred.

BIN := build/cred-se-poc
LIB := build/libcredse.a
# Developer ID identity for DI-01, e.g. make sign IDENTITY="Developer ID Application: ..."
IDENTITY ?=

.PHONY: build sign clean

$(LIB): swift/SecureEnclave.swift
	mkdir -p build
	swiftc -parse-as-library -c -O -module-name CredSE -o build/credse.o swift/SecureEnclave.swift
	rm -f $(LIB)
	ar rcs $(LIB) build/credse.o

# The library is passed through CGO_LDFLAGS, not a #cgo LDFLAGS directive.
# Go 1.27 inspects objects named in #cgo directives and rejects the
# __LLVM,__swift_modhash section that swiftc emits; CGO_LDFLAGS is trusted.
build: $(LIB)
	CGO_ENABLED=1 CGO_LDFLAGS="-L$(CURDIR)/build -lcredse" go build -o $(BIN) .

# Signs with the Hardened Runtime, as the release build does.
sign: build
	codesign --force --options runtime --timestamp --sign "$(IDENTITY)" $(BIN)
	codesign --verify --strict --verbose=2 $(BIN)

clean:
	rm -rf build
