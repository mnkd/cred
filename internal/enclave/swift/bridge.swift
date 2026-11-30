// C functions that expose the Apple APIs cred needs for the Secure Enclave
// (ADR-009). They hold no cred logic; internal/enclave wraps them for Go.

import CryptoKit

@_cdecl("cred_enclave_available")
public func credEnclaveAvailable() -> Int32 {
    SecureEnclave.isAvailable ? 1 : 0
}
