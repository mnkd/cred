// Package enclave calls the Swift bridge in swift/bridge.swift for the Secure
// Enclave (ADR-009).
//
// The Swift code is built into a static library by `make swift`, and the
// Makefile passes it to the linker through CGO_LDFLAGS. A #cgo LDFLAGS
// directive cannot name it: Go rejects the __LLVM,__swift_modhash section that
// swiftc emits in objects named by a directive, while CGO_LDFLAGS is trusted.
package enclave

/*
#cgo LDFLAGS: -framework CryptoKit -framework Foundation
#include <stdint.h>

int32_t cred_enclave_available(void);
*/
import "C"

// Available reports whether this Mac has a Secure Enclave that cred can use.
func Available() bool {
	return C.cred_enclave_available() == 1
}
