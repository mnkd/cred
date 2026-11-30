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

// Authentication contexts opened by cred_se_auth_open. A context stays in the
// table after it is invalidated, so a later use can be checked to fail.
nonisolated(unsafe) private var contexts: [Int32: LAContext] = [:]
nonisolated(unsafe) private var nextContextID: Int32 = 1

/// Authenticates the user once for a request and returns a handle to the
/// context, or -1. Key operations that pass the handle do not ask again until
/// the context is invalidated with cred_se_auth_close.
@_cdecl("cred_se_auth_open")
public func credSEAuthOpen(
    _ reason: UnsafePointer<CChar>,
    _ errOut: UnsafeMutablePointer<UnsafeMutablePointer<CChar>?>
) -> Int32 {
    let context = LAContext()
    let text = String(cString: reason)
    context.localizedReason = text
    let done = DispatchSemaphore(value: 0)
    var failure: Error?
    context.evaluatePolicy(.deviceOwnerAuthentication, localizedReason: text) { ok, error in
        if !ok { failure = error ?? NSError(domain: "cred", code: 1) }
        done.signal()
    }
    done.wait()
    if let failure {
        setError("authenticate: \(failure)", errOut)
        return -1
    }
    let id = nextContextID
    nextContextID += 1
    contexts[id] = context
    return id
}

@_cdecl("cred_se_auth_close")
public func credSEAuthClose(_ handle: Int32) {
    contexts[handle]?.invalidate()
}

/// Runs ECDH with an authenticated context from cred_se_auth_open.
@_cdecl("cred_se_ecdh_ctx")
public func credSEECDHCtx(
    _ handle: Int32,
    _ blob: UnsafePointer<UInt8>, _ blobLen: Int,
    _ peer: UnsafePointer<UInt8>, _ peerLen: Int,
    _ outSecret: UnsafeMutablePointer<UnsafeMutablePointer<UInt8>?>,
    _ outSecretLen: UnsafeMutablePointer<Int>,
    _ errOut: UnsafeMutablePointer<UnsafeMutablePointer<CChar>?>
) -> Int32 {
    guard let context = contexts[handle] else {
        setError("unknown context", errOut)
        return 1
    }
    // Fail instead of showing a new prompt when the context cannot be used.
    context.interactionNotAllowed = true
    do {
        let key = try SecureEnclave.P256.KeyAgreement.PrivateKey(
            dataRepresentation: Data(bytes: blob, count: blobLen),
            authenticationContext: context
        )
        let peerKey = try P256.KeyAgreement.PublicKey(x963Representation: Data(bytes: peer, count: peerLen))
        let shared = try key.sharedSecretFromKeyAgreement(with: peerKey)
        copyOut(shared.withUnsafeBytes { Data($0) }, outSecret, outSecretLen)
        return 0
    } catch {
        setError("ecdh: \(error)", errOut)
        return 1
    }
}

/// Returns the public key (X9.63) of a key blob, without using the private key.
@_cdecl("cred_se_public_key")
public func credSEPublicKey(
    _ blob: UnsafePointer<UInt8>, _ blobLen: Int,
    _ out: UnsafeMutablePointer<UnsafeMutablePointer<UInt8>?>,
    _ outLen: UnsafeMutablePointer<Int>,
    _ errOut: UnsafeMutablePointer<UnsafeMutablePointer<CChar>?>
) -> Int32 {
    do {
        let key = try SecureEnclave.P256.KeyAgreement.PrivateKey(dataRepresentation: Data(bytes: blob, count: blobLen))
        copyOut(key.publicKey.x963Representation, out, outLen)
        return 0
    } catch {
        setError("public key: \(error)", errOut)
        return 1
    }
}

/// Creates a Secure Enclave key that does NOT need user presence. Only the
/// second program uses it, to play an attacker that replaces cred's key.
@_cdecl("cred_se_create_key_without_presence")
public func credSECreateKeyWithoutPresence(
    _ outBlob: UnsafeMutablePointer<UnsafeMutablePointer<UInt8>?>,
    _ outBlobLen: UnsafeMutablePointer<Int>,
    _ outPub: UnsafeMutablePointer<UnsafeMutablePointer<UInt8>?>,
    _ outPubLen: UnsafeMutablePointer<Int>,
    _ errOut: UnsafeMutablePointer<UnsafeMutablePointer<CChar>?>
) -> Int32 {
    var cfErr: Unmanaged<CFError>?
    guard let access = SecAccessControlCreateWithFlags(
        nil, kSecAttrAccessibleWhenUnlockedThisDeviceOnly, [.privateKeyUsage], &cfErr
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

/// Checks that a key cannot be used without authentication: runs ECDH with a
/// fresh context that may not show a prompt. Returns 1 if the key refused
/// (it needs user presence), 0 if it worked without any authentication, and
/// -1 on another error.
@_cdecl("cred_se_requires_presence")
public func credSERequiresPresence(
    _ blob: UnsafePointer<UInt8>, _ blobLen: Int,
    _ errOut: UnsafeMutablePointer<UnsafeMutablePointer<CChar>?>
) -> Int32 {
    let context = LAContext()
    context.interactionNotAllowed = true
    defer { context.invalidate() }
    do {
        let key = try SecureEnclave.P256.KeyAgreement.PrivateKey(
            dataRepresentation: Data(bytes: blob, count: blobLen),
            authenticationContext: context
        )
        let peer = P256.KeyAgreement.PrivateKey().publicKey
        _ = try key.sharedSecretFromKeyAgreement(with: peer)
        return 0
    } catch {
        setError("\(error)", errOut)
        return 1
    }
}

/// Diagnostic only: describes the access list of a generic password item in
/// the file-based keychain. Uses the deprecated SecAccess APIs to read the
/// list; cred itself must not depend on them.
@_cdecl("cred_kc_describe_access")
public func credKCDescribeAccess(
    _ service: UnsafePointer<CChar>, _ account: UnsafePointer<CChar>,
    _ out: UnsafeMutablePointer<UnsafeMutablePointer<CChar>?>
) -> Int32 {
    let query: [String: Any] = [
        kSecClass as String: kSecClassGenericPassword,
        kSecAttrService as String: String(cString: service),
        kSecAttrAccount as String: String(cString: account),
        kSecReturnRef as String: true,
        kSecMatchLimit as String: kSecMatchLimitOne,
    ]
    var ref: CFTypeRef?
    let status = SecItemCopyMatching(query as CFDictionary, &ref)
    guard status == errSecSuccess, let item = ref else {
        out.pointee = strdup("SecItemCopyMatching: \(status)")
        return 1
    }
    var access: SecAccess?
    let s1 = SecKeychainItemCopyAccess(item as! SecKeychainItem, &access)
    guard s1 == errSecSuccess, let access else {
        out.pointee = strdup("SecKeychainItemCopyAccess: \(s1)")
        return 1
    }
    var list: CFArray?
    SecAccessCopyACLList(access, &list)
    var lines: [String] = []
    for case let acl as SecACL in (list as? [Any]) ?? [] {
        var apps: CFArray?
        var desc: CFString?
        var prompt = SecKeychainPromptSelector()
        SecACLCopyContents(acl, &apps, &desc, &prompt)
        let auths = (SecACLCopyAuthorizations(acl) as? [String]) ?? []
        var appNames: [String] = []
        if let apps = apps as? [SecTrustedApplication] {
            for app in apps {
                var data: CFData?
                SecTrustedApplicationCopyData(app, &data)
                let path = (data as Data?).flatMap { String(data: $0, encoding: .utf8) }?
                    .trimmingCharacters(in: CharacterSet(charactersIn: "\0")) ?? "?"
                appNames.append(path)
            }
        }
        let appsText = apps == nil ? "any application" : "[\(appNames.joined(separator: ", "))]"
        lines.append("authorizations=\(auths.joined(separator: ",")) apps=\(appsText) description=\(desc as String? ?? "")")
    }
    out.pointee = strdup(lines.joined(separator: "\n"))
    return 0
}

/// Reports the default and the maximum Touch ID reuse duration, in seconds.
@_cdecl("cred_se_reuse_durations")
public func credSEReuseDurations(_ defaultOut: UnsafeMutablePointer<Double>, _ maxOut: UnsafeMutablePointer<Double>) {
    defaultOut.pointee = LAContext().touchIDAuthenticationAllowableReuseDuration
    maxOut.pointee = LATouchIDAuthenticationMaximumAllowableReuseDuration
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
