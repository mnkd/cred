// Exploratory code for plan 025. Not part of cred.
//
// Exposes the Secure Enclave operations that cannot be done in Go:
// creating a key agreement key and running ECDH with it. Encryption with the
// public key, HKDF and AES-GCM stay in Go.

import CryptoKit
import Foundation
import LocalAuthentication
import Security

private func copyOut(_ data: Data, _ out: UnsafeMutablePointer<UnsafeMutablePointer<UInt8>?>, _ outLen: UnsafeMutablePointer<Int>) {
    let buf = UnsafeMutablePointer<UInt8>.allocate(capacity: max(data.count, 1))
    data.copyBytes(to: buf, count: data.count)
    out.pointee = buf
    outLen.pointee = data.count
}

private func setError(_ message: String, _ errOut: UnsafeMutablePointer<UnsafeMutablePointer<CChar>?>) {
    errOut.pointee = strdup(message)
}

@_cdecl("cred_se_free")
public func credSEFree(_ p: UnsafeMutableRawPointer?) {
    free(p)
}

@_cdecl("cred_se_available")
public func credSEAvailable() -> Int32 {
    SecureEnclave.isAvailable ? 1 : 0
}

/// Creates a Secure Enclave P-256 key agreement key that needs user presence for every use.
/// Returns 0 on success. The blob is the key's dataRepresentation, the public key is X9.63.
@_cdecl("cred_se_create_key")
public func credSECreateKey(
    _ outBlob: UnsafeMutablePointer<UnsafeMutablePointer<UInt8>?>,
    _ outBlobLen: UnsafeMutablePointer<Int>,
    _ outPub: UnsafeMutablePointer<UnsafeMutablePointer<UInt8>?>,
    _ outPubLen: UnsafeMutablePointer<Int>,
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
        copyOut(key.dataRepresentation, outBlob, outBlobLen)
        copyOut(key.publicKey.x963Representation, outPub, outPubLen)
        return 0
    } catch {
        setError("create key: \(error)", errOut)
        return 1
    }
}

/// Stores data as a generic password in the file-based keychain through the
/// Security framework, so the item's access list trusts this program instead
/// of /usr/bin/security. Replaces an existing item.
@_cdecl("cred_kc_set")
public func credKCSet(
    _ service: UnsafePointer<CChar>, _ account: UnsafePointer<CChar>,
    _ data: UnsafePointer<UInt8>, _ dataLen: Int,
    _ errOut: UnsafeMutablePointer<UnsafeMutablePointer<CChar>?>
) -> Int32 {
    let base: [String: Any] = [
        kSecClass as String: kSecClassGenericPassword,
        kSecAttrService as String: String(cString: service),
        kSecAttrAccount as String: String(cString: account),
    ]
    SecItemDelete(base as CFDictionary)
    var add = base
    add[kSecValueData as String] = Data(bytes: data, count: dataLen)
    let status = SecItemAdd(add as CFDictionary, nil)
    if status != errSecSuccess {
        setError("SecItemAdd: \(status) \(SecCopyErrorMessageString(status, nil) as String? ?? "")", errOut)
        return 1
    }
    return 0
}

@_cdecl("cred_kc_delete")
public func credKCDelete(_ service: UnsafePointer<CChar>, _ account: UnsafePointer<CChar>) -> Int32 {
    let query: [String: Any] = [
        kSecClass as String: kSecClassGenericPassword,
        kSecAttrService as String: String(cString: service),
        kSecAttrAccount as String: String(cString: account),
    ]
    return SecItemDelete(query as CFDictionary)
}

@_cdecl("cred_kc_get")
public func credKCGet(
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
    guard status == errSecSuccess, let data = result as? Data else {
        setError("SecItemCopyMatching: \(status) \(SecCopyErrorMessageString(status, nil) as String? ?? "")", errOut)
        return 1
    }
    copyOut(data, out, outLen)
    return 0
}

/// Runs ECDH between the Secure Enclave key and a peer public key (X9.63).
/// A new LAContext is created for this call and invalidated afterwards, so the
/// authentication is not reused by a later call.
@_cdecl("cred_se_ecdh")
public func credSEECDH(
    _ blob: UnsafePointer<UInt8>, _ blobLen: Int,
    _ peer: UnsafePointer<UInt8>, _ peerLen: Int,
    _ reason: UnsafePointer<CChar>,
    _ outSecret: UnsafeMutablePointer<UnsafeMutablePointer<UInt8>?>,
    _ outSecretLen: UnsafeMutablePointer<Int>,
    _ errOut: UnsafeMutablePointer<UnsafeMutablePointer<CChar>?>
) -> Int32 {
    let context = LAContext()
    context.localizedReason = String(cString: reason)
    defer { context.invalidate() }
    do {
        let key = try SecureEnclave.P256.KeyAgreement.PrivateKey(
            dataRepresentation: Data(bytes: blob, count: blobLen),
            authenticationContext: context
        )
        let peerKey = try P256.KeyAgreement.PublicKey(x963Representation: Data(bytes: peer, count: peerLen))
        let shared = try key.sharedSecretFromKeyAgreement(with: peerKey)
        let raw = shared.withUnsafeBytes { Data($0) }
        copyOut(raw, outSecret, outSecretLen)
        return 0
    } catch {
        setError("ecdh: \(error)", errOut)
        return 1
    }
}
