# ADR-009: Keep Go and add a Swift bridge for the Secure Enclave

## Status

Accepted

## Context

ADR-008 needs Apple APIs that Go cannot call directly: CryptoKit for the Secure Enclave key, LocalAuthentication for the prompt, and the Security framework to store the key blob so that only cred can read it.

cred is written in Go: the CLI (cobra), keychain access (go-keyring), configuration, output masking and process handling in `cred run`, the tests, and the release through GoReleaser. cred is macOS only, so Go's cross-platform support brings nothing.

The proof of concept of plan 025 called the Apple APIs from a Swift static library through cgo. Leaving out the diagnostic and test functions, the bridge needs about ten small C functions. The result is still one executable that links only to system libraries.

### Options considered

1. **Keep Go, and call a small Swift library through cgo** — adds only the Secure Enclave part. Go 1.27 rejects a section `swiftc` emits when the library is named in a `#cgo LDFLAGS` directive, so the library has to be passed through `CGO_LDFLAGS`
2. **Rewrite cred in Swift** — calls the Apple APIs directly and could drop go-keyring, but means writing the whole tool again, including the masking and process handling, the tests and the release pipeline, which GoReleaser cannot build

## Decision

Keep Go and add a Swift bridge (option 1).

- The bridge stays small: it only exposes the operations that need Apple APIs, and keeps no state of its own beyond a request's authentication
- Values cross the bridge as byte buffers, and errors as strings; Go owns the logic

Revisit this decision if any of these happens:

- Go stops accepting the library through `CGO_LDFLAGS` as well
- The Swift part grows, for example if every keychain item moves to the Security framework
- A requirement appears that Go handles poorly, such as reliably clearing values from memory

## Consequences

- The build needs cgo, the Swift compiler and macOS runners, and a step that builds the Swift library before `go build`
- The release still produces one executable
- The lowest supported macOS version is set by the Apple APIs the bridge uses
- Code that needs the Secure Enclave or a prompt cannot run in unit tests; it sits behind an interface, and is covered by manual checks
