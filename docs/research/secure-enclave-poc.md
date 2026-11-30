# Secure Enclave proof of concept: results

Results of the tests defined in plan 025. The PoC code is in `poc/secure-enclave/` and is not part of cred.

## Environment

- Mac15,8 (Apple M3 Max), macOS 26.7.3
- Go 1.27.4, Swift 6.4.2 (Xcode 27.2)
- PoC binaries
  - `cred-se-poc`: stores and reads dummy secrets. Tested ad-hoc signed and signed with a Developer ID and the Hardened Runtime, without entitlements. Not notarized
  - `other`: a second program, built ad-hoc signed under the name `cred`. It reads the stored items with `/usr/bin/security` and does not share code with `cred-se-poc` beyond the Swift bridge
- Only random dummy values were used

## Results

| ID | Result | Evidence |
| --- | --- | --- |
| DI-01 | Partly passed. Built and ran ad-hoc signed and Developer ID signed with the Hardened Runtime, no entitlements and no app bundle. Notarization and the Homebrew cask are not tested | See "Building Swift with cgo" |
| SE-01 | Passed | `security find-generic-password -w` returned the envelope (version, algorithm, key ID, ephemeral key, salt, nonce, ciphertext) and no plaintext. Decryption returned the stored value (SHA-256 prefix matched) |
| SE-02 | Passed with the key blob stored through the Security framework. Every use of the key needs user presence. With go-keyring storage, another program could read the blob and use the key | See "Another program can use the key" and "Keeping the key blob from other programs" |
| AU-02 | Passed for separate processes. Each run of `get` showed a new prompt | Repeated runs |
| AU-05 | The prompt cannot tell cred from another program | See "What the prompt shows" |
| AU-06 | Passed. On cancel, the command ended with an error and printed no value | Signed build |
| AU-07 | The prompt offers "Use Password…", so the login password works instead of Touch ID | Screenshot |
| RT-02 | Preliminary. The environment of a process started from a Homebrew `node` is readable by another process of the same user with `ps eww -p <pid>`. The environment of Apple's `/bin/sleep` was not | Dummy variable |

Not tested yet: SE-03, SE-04, SE-05, AU-01, AU-03, AU-04, RT-01, RT-04, RT-05, RT-06, the rest of RT-02.

## Findings

### No entitlement or app bundle is needed

CryptoKit created a Secure Enclave key agreement key with `.privateKeyUsage` and `.userPresence` from a plain command-line binary, ad-hoc signed, with no entitlement and no provisioning profile. Creating the key showed no prompt. The key is kept as its `dataRepresentation` blob in the keychain through go-keyring.

### Building Swift with cgo

Go 1.27 inspects object files named in `#cgo LDFLAGS` directives and rejects LTO sections. `swiftc` emits a `__LLVM,__swift_modhash` section, so linking a Swift static library through a `#cgo LDFLAGS` directive fails with `disallowed LTO section`. Passing the library through the `CGO_LDFLAGS` environment variable works, because Go trusts it. GoReleaser can set it in the build environment.

### What the prompt shows

- Title: the file name of the executable (`cred-se-poc`, or `cred` for the second program)
- Icon: the Touch ID icon with a generic `exec` badge
- Text: "<file name> is trying to: " followed by the reason string the program passes
- Buttons: "Use Password…" and "Cancel"

Everything in the prompt comes from the calling program. Whether signing with a Developer ID changes the prompt is not recorded yet.

### Another program can use the key

`other`, named `cred`, read the key blob and the ciphertext with `/usr/bin/security`, showed the same reason text as `cred-se-poc`, and decrypted the value after Touch ID. The key created by the ad-hoc build was also usable by the Developer ID build.

- The key blob is not bound to the program that created it, nor to its code signature
- What holds: no program can decrypt without the user's presence. A silent read, as with `cred get` or `security` today, is not possible
- What does not hold: the user cannot tell whether cred or another program asks. A program that can read the keychain can show a prompt that looks like cred's, for example while the user approves the prompts for MCP servers starting up

## Keeping the key blob from other programs

go-keyring stores items through `/usr/bin/security`, so `security` is the program the item trusts. The PoC stored the key blob through the Security framework instead (`SecItemAdd` in the file-based keychain, no explicit access list). The item then trusts the program that created it. This uses no deprecated `SecAccess*` API.

| Test | Result |
| --- | --- |
| `security find-generic-password -w` on the blob item | A keychain prompt titled `security`, with a padlock icon, asks for the login keychain password. "Allow" and "Always Allow" both need the password. On "Deny", nothing was printed |
| The second program (`other`, named `cred`) | Stopped at the same keychain prompt. On "Deny", `security` exited with 128 and no Touch ID prompt appeared |
| `cred-se-poc get` | No keychain prompt. Only the Touch ID prompt, then the value was decrypted |
| `cred-se-poc` rebuilt with a code change and signed again with the same Developer ID | The CDHash changed. The blob was read with no keychain prompt, because the designated requirement (identifier and Developer ID team) is unchanged |

With the blob kept this way, a program that wants to show a cred-like Touch ID prompt first has to get the user to type the login password into a keychain prompt that names `security` or that program. That prompt looks unlike cred's prompt, so it is itself a sign of abuse.

Remaining limits:

- "Always Allow" with the password adds the other program to the item's access list for good
- Not tested: an ad-hoc signed or unsigned build of cred (`go install`, local builds) has a different designated requirement for every build, so it is expected to get the keychain prompt after each rebuild. Development builds would need their own key or a stable signing identity
- Not tested: whether a program that knows the login password can change the item's access list without a prompt
- The public key and the ciphertext are still stored through go-keyring and readable by any program. Reading them gives nothing without the key
