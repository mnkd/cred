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
| SE-03 | Passed. A flipped ciphertext or tag byte, a ciphertext stored under another name, and a swapped ephemeral key or salt all failed AES-GCM authentication. A different key ID or format version was rejected before the key was used | `selftest` |
| SE-04 | Partly passed. Another program can delete the key item without a prompt and add its own, but cred then cannot read the item and stops. See "Replacing the key" | Replacement run |
| SE-05 | Passed for a damaged key blob: the Secure Enclave refused it and nothing fell back to plaintext. Another Mac and a Mac without a Secure Enclave are not tested | `selftest` |
| AU-01 | Passed. Three secrets were decrypted after one prompt, using one `LAContext` evaluated with `.deviceOwnerAuthentication` | `selftest`, `run` |
| AU-02 | Passed for separate processes. Each run of `get` showed a new prompt | Repeated runs |
| AU-03 | Passed. Right after unlocking the Mac with Touch ID, decrypting still showed a prompt. `touchIDAuthenticationAllowableReuseDuration` is 0 s by default; its maximum is 300 s | Manual run, `pubcheck` |
| AU-04 | Passed for the mechanism. After the request's context was invalidated, using it again failed with no new prompt. Freezing the list of secrets is up to the implementation | `selftest` |
| AU-05 | The prompt cannot tell cred from another program. cred can name the command and the secrets in the reason text | See "What the prompt shows" |
| AU-06 | Passed. On cancel, the command ended with an error and printed no value | Signed build |
| AU-07 | The prompt offers "Use Password…", so the login password works instead of Touch ID | Screenshot |
| RT-01 | Passed. The values did not appear in the command line of the started processes | `run` |
| RT-02 | Values injected with `cred run` are readable with `ps eww -p <pid>` by another process of the same user when the command is a Homebrew `node` or Homebrew `python3` (both ad-hoc signed). They were not readable for `/usr/bin/python3`, a stub that starts the Xcode Python, so it is unclear which process was measured. Memory access is not tested | `run` |
| RT-04 | Passed within the PoC. Errors and logs name secrets but print no values | Output of all runs |
| RT-05 | Passed. Node and Python received the injected values | `run` |
| No TTY | Passed. From a shell started by the Claude desktop app, with no TTY, the Touch ID prompt appeared and decryption worked | `get` |

Not tested yet: RT-06, memory access in RT-02, SE-05 on another Mac, notarization and the Homebrew cask.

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

## Replacing the key

Deleting the key item needed no prompt from any program. Overwriting it with `security add-generic-password -U` did: `security` asked for the login keychain password to change the item's access ("security is trying to change the access of …"), and was denied.

An attacker would therefore delete the item and add its own. The second program did this with a Secure Enclave key that needs no user presence, and added the item with `-A` (any program may read it):

| Step | Result |
| --- | --- |
| Delete cred's item, add the attacker's item | No prompt |
| `cred-se-poc` reads the key | A keychain prompt titled `cred-se-poc`. On deny, `SecItemCopyMatching` failed with -128 and cred stopped |
| `cred-se-poc put` | Same. Nothing was encrypted with the attacker's key |
| cred's presence check on the attacker's key | The key worked without authentication, so the check reports it. `put` refuses such a key |

`-A` did not let cred read the attacker's item without a prompt. The likely reason is the partition list: an item added by `security` belongs to Apple's tools, not to cred's team. This is not confirmed.

The presence check runs ECDH with a fresh `LAContext` whose `interactionNotAllowed` is set. A key cred created refuses; a key that needs no user presence works, and so is not cred's.

Lessons:

- Deleting the item is silent and destroys every secret encrypted with that key. This is a denial of service (TH-08), not a leak. Recovery means registering the secrets again
- After a replacement, cred fails loudly: a keychain prompt that names cred appears where none should, and every command fails
- The first version of the PoC fell back to an older key stored through go-keyring when it could not read the native item. That hid the replacement. cred must fall back only when the item does not exist, never when it cannot be read (TH-07)

## Unexplained observations

- After the denied overwrite attempt, the genuine `cred-se-poc` was also asked for the keychain password when it read its own item. The failed access change may have altered the item's access list. Deleting and creating the item again fixed it
- When `cred-se-poc` ran from a shell started by the Claude desktop app, keychain prompts appeared but `SecItemCopyMatching` returned -128 at once instead of waiting for the answer. Touch ID prompts from the same shell did wait

