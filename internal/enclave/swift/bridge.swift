// C functions that expose the Apple APIs cred needs for the Secure Enclave
// (ADR-009). They hold no cred logic; internal/enclave wraps them for Go.
//
// Buffers and error strings returned through out parameters are allocated
// here and released by the caller with cred_enclave_free.

import CryptoKit
import Foundation
import LocalAuthentication
import Security

private func copyOut(
    _ data: Data,
    _ out: UnsafeMutablePointer<UnsafeMutablePointer<UInt8>?>,
    _ outLen: UnsafeMutablePointer<Int>
) {
    let buf = UnsafeMutablePointer<UInt8>.allocate(capacity: max(data.count, 1))
    data.copyBytes(to: buf, count: data.count)
    out.pointee = buf
    outLen.pointee = data.count
}

private func setError(_ message: String, _ errOut: UnsafeMutablePointer<UnsafeMutablePointer<CChar>?>) {
    errOut.pointee = strdup(message)
}

private func statusMessage(_ status: OSStatus) -> String {
    "\(status) \(SecCopyErrorMessageString(status, nil) as String? ?? "")"
}

@_cdecl("cred_enclave_free")
public func credEnclaveFree(_ p: UnsafeMutableRawPointer?) {
    // Buffers come from allocate(capacity:) and strings from strdup; both
    // are released with free on Apple platforms.
    free(p)
}

@_cdecl("cred_enclave_available")
public func credEnclaveAvailable() -> Int32 {
    SecureEnclave.isAvailable ? 1 : 0
}

/// Creates a P-256 key agreement key that needs user presence for every use
/// and returns its blob (dataRepresentation).
@_cdecl("cred_enclave_create_key")
public func credEnclaveCreateKey(
    _ out: UnsafeMutablePointer<UnsafeMutablePointer<UInt8>?>,
    _ outLen: UnsafeMutablePointer<Int>,
    _ errOut: UnsafeMutablePointer<UnsafeMutablePointer<CChar>?>
) -> Int32 {
    var cfErr: Unmanaged<CFError>?
    guard let access = SecAccessControlCreateWithFlags(
        nil,
        kSecAttrAccessibleWhenUnlockedThisDeviceOnly,
        [.privateKeyUsage, .userPresence],
        &cfErr
    ) else {
        setError("SecAccessControlCreateWithFlags: \(String(describing: cfErr?.takeRetainedValue()))", errOut)
        return 1
    }
    do {
        let key = try SecureEnclave.P256.KeyAgreement.PrivateKey(accessControl: access)
        copyOut(key.dataRepresentation, out, outLen)
        return 0
    } catch {
        setError("\(error)", errOut)
        return 1
    }
}

/// Returns the public key (X9.63) of a blob without using the private key.
@_cdecl("cred_enclave_public_key")
public func credEnclavePublicKey(
    _ blob: UnsafePointer<UInt8>, _ blobLen: Int,
    _ out: UnsafeMutablePointer<UnsafeMutablePointer<UInt8>?>,
    _ outLen: UnsafeMutablePointer<Int>,
    _ errOut: UnsafeMutablePointer<UnsafeMutablePointer<CChar>?>
) -> Int32 {
    do {
        let key = try SecureEnclave.P256.KeyAgreement.PrivateKey(
            dataRepresentation: Data(bytes: blob, count: blobLen))
        copyOut(key.publicKey.x963Representation, out, outLen)
        return 0
    } catch {
        setError("\(error)", errOut)
        return 1
    }
}

/// Returns 1 if the key refuses to work without authentication, 0 if it
/// worked. Uses a context that may not show a prompt.
@_cdecl("cred_enclave_requires_presence")
public func credEnclaveRequiresPresence(_ blob: UnsafePointer<UInt8>, _ blobLen: Int) -> Int32 {
    let context = LAContext()
    context.interactionNotAllowed = true
    defer { context.invalidate() }
    do {
        let key = try SecureEnclave.P256.KeyAgreement.PrivateKey(
            dataRepresentation: Data(bytes: blob, count: blobLen),
            authenticationContext: context
        )
        _ = try key.sharedSecretFromKeyAgreement(with: P256.KeyAgreement.PrivateKey().publicKey)
        return 0
    } catch {
        return 1
    }
}

/// Authenticates the user once and returns a retained LAContext, or nil.
/// Release it with cred_enclave_auth_close.
@_cdecl("cred_enclave_auth_open")
public func credEnclaveAuthOpen(
    _ reason: UnsafePointer<CChar>,
    _ errOut: UnsafeMutablePointer<UnsafeMutablePointer<CChar>?>
) -> UnsafeMutableRawPointer? {
    let context = LAContext()
    let text = String(cString: reason)
    let done = DispatchSemaphore(value: 0)
    var failure: Error?
    context.evaluatePolicy(.deviceOwnerAuthentication, localizedReason: text) { ok, error in
        if !ok { failure = error ?? NSError(domain: "cred", code: 1) }
        done.signal()
    }
    done.wait()
    if let failure {
        context.invalidate()
        setError(failure.localizedDescription, errOut)
        return nil
    }
    return Unmanaged.passRetained(context).toOpaque()
}

/// Invalidates and releases a context from cred_enclave_auth_open.
@_cdecl("cred_enclave_auth_close")
public func credEnclaveAuthClose(_ handle: UnsafeMutableRawPointer) {
    let context = Unmanaged<LAContext>.fromOpaque(handle).takeRetainedValue()
    context.invalidate()
}

/// Runs ECDH between the key and a peer public key (X9.63) with an
/// authenticated context, and returns the shared secret.
@_cdecl("cred_enclave_ecdh")
public func credEnclaveECDH(
    _ handle: UnsafeMutableRawPointer,
    _ blob: UnsafePointer<UInt8>, _ blobLen: Int,
    _ peer: UnsafePointer<UInt8>, _ peerLen: Int,
    _ out: UnsafeMutablePointer<UnsafeMutablePointer<UInt8>?>,
    _ outLen: UnsafeMutablePointer<Int>,
    _ errOut: UnsafeMutablePointer<UnsafeMutablePointer<CChar>?>
) -> Int32 {
    let context = Unmanaged<LAContext>.fromOpaque(handle).takeUnretainedValue()
    // Fail instead of asking again when the context cannot be used.
    context.interactionNotAllowed = true
    do {
        let key = try SecureEnclave.P256.KeyAgreement.PrivateKey(
            dataRepresentation: Data(bytes: blob, count: blobLen),
            authenticationContext: context
        )
        let peerKey = try P256.KeyAgreement.PublicKey(
            x963Representation: Data(bytes: peer, count: peerLen))
        let shared = try key.sharedSecretFromKeyAgreement(with: peerKey)
        copyOut(shared.withUnsafeBytes { Data($0) }, out, outLen)
        return 0
    } catch {
        setError("\(error)", errOut)
        return 1
    }
}

/// Adds a generic password item through the Security framework, so its
/// access list trusts this program instead of /usr/bin/security. Returns the
/// OSStatus of SecItemAdd; an existing item is not replaced.
@_cdecl("cred_enclave_item_add")
public func credEnclaveItemAdd(
    _ service: UnsafePointer<CChar>, _ account: UnsafePointer<CChar>,
    _ data: UnsafePointer<UInt8>, _ dataLen: Int,
    _ errOut: UnsafeMutablePointer<UnsafeMutablePointer<CChar>?>
) -> Int32 {
    let query: [String: Any] = [
        kSecClass as String: kSecClassGenericPassword,
        kSecAttrService as String: String(cString: service),
        kSecAttrAccount as String: String(cString: account),
        kSecValueData as String: Data(bytes: data, count: dataLen),
    ]
    let status = SecItemAdd(query as CFDictionary, nil)
    if status != errSecSuccess {
        setError("SecItemAdd: \(statusMessage(status))", errOut)
    }
    return status
}

/// Reads a generic password item. Returns the OSStatus of
/// SecItemCopyMatching, so the caller can tell a missing item apart.
@_cdecl("cred_enclave_item_get")
public func credEnclaveItemGet(
    _ service: UnsafePointer<CChar>, _ account: UnsafePointer<CChar>,
    _ out: UnsafeMutablePointer<UnsafeMutablePointer<UInt8>?>,
    _ outLen: UnsafeMutablePointer<Int>,
    _ errOut: UnsafeMutablePointer<UnsafeMutablePointer<CChar>?>
) -> Int32 {
    let query: [String: Any] = [
        kSecClass as String: kSecClassGenericPassword,
        kSecAttrService as String: String(cString: service),
        kSecAttrAccount as String: String(cString: account),
        kSecReturnData as String: true,
        kSecMatchLimit as String: kSecMatchLimitOne,
    ]
    var result: CFTypeRef?
    let status = SecItemCopyMatching(query as CFDictionary, &result)
    guard status == errSecSuccess else {
        setError("SecItemCopyMatching: \(statusMessage(status))", errOut)
        return status
    }
    guard let data = result as? Data else {
        setError("SecItemCopyMatching: the item holds no data", errOut)
        return errSecInternalError
    }
    copyOut(data, out, outLen)
    return 0
}
