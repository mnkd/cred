# Plan 025: Proof of concept for Secure Enclave protected secrets

## Problem

Any process running as the user can read a secret stored by cred without asking the user (issue #25).

- `cred get <KEY>` prints the value
- go-keyring stores items through `/usr/bin/security`, so `security find-generic-password -w` reads them without a prompt
- A check inside cred alone does not help, because the value can be read without going through cred

The candidate design keeps the secret encrypted at rest and needs the user's presence to decrypt it. The decryption key lives in the Secure Enclave, so the hardware, not cred's code, enforces the check. Several parts of this design are unverified. This plan covers only the proof of concept that decides whether to build it.

## Candidate design under test

- A Secure Enclave P-256 key agreement key, created with CryptoKit
  - Access control: `.privateKeyUsage` and `.userPresence`, `kSecAttrAccessibleWhenUnlockedThisDeviceOnly`
  - CryptoKit returns the key as `dataRepresentation`, a blob that only this Secure Enclave can use. It can be stored outside the keychain, so no entitlement or provisioning profile should be needed (age-plugin-se works this way)
- Each secret is encrypted with ECDH (an ephemeral key and the Secure Enclave public key), HKDF-SHA256 and AES-256-GCM
  - The additional authenticated data binds the ciphertext to the format version, algorithm, key ID, namespace and key name
- The ciphertext is stored through go-keyring as before. Reading it with `security` returns only ciphertext
- The Swift code is built as a static library and called from Go through cgo

Alternatives that were considered and set aside:

- A check inside cred with `LAContext` only: the stored value can still be read without cred
- The data protection keychain with `SecAccessControl`: needs a provisioning profile, so cred would have to ship inside an app-like bundle
- Limiting the file-based keychain's access list to cred: cred itself still reads without a prompt, the prompt asks for the login password, and "Always Allow" removes it

## Questions to answer

1. Can a Developer ID signed and notarized CLI, with no app bundle, create and use a Secure Enclave key with user presence?
2. Does every decryption need a new user presence check, including from a separate process and right after unlocking the Mac?
3. Can another program that reads the key blob use the key? If so, what does its Touch ID prompt show?
4. How many prompts does a user see in daily use, for example when a desktop app starts or switches sessions and starts several MCP servers?
5. After cred injects a value into an MCP server, how easily can another process of the same user read it?

## Test matrix

| ID | Test and expected result |
| --- | --- |
| SE-01 | Encrypt and decrypt a dummy secret. Reading the keychain item with `security` returns only ciphertext |
| SE-02 | The key cannot be used without a new user presence check, from cred or from a separate program that reads the key blob |
| SE-03 | Corrupted ciphertext, a changed AAD field, or ciphertext swapped between two keys is rejected |
| SE-04 | Replacing the stored public key or key blob is detected or prevented. Decide where the root of trust lives |
| SE-05 | The key blob does not work on another Mac. On a Mac without a Secure Enclave, cred fails without falling back to plaintext |
| AU-01 | Several secrets of one request are decrypted with one authentication |
| AU-02 | An authentication is not reused by another process, another request, or a request running in parallel |
| AU-03 | A new authentication is needed right after unlocking the Mac with Touch ID. Check the default and the maximum of `touchIDAuthenticationAllowableReuseDuration` |
| AU-04 | A secret added to the request after authentication is not decrypted |
| AU-05 | Record what the prompt shows for cred and for another program using the same key: process name, icon, reason text |
| AU-06 | On cancel, failure or timeout, the command is not started |
| AU-07 | The fallback to the login password works when Touch ID is unavailable |
| RT-01 | Only the requested values are injected, and no value appears in command arguments |
| RT-02 | Measure whether another process of the same user can read the environment or memory of cred and of the command it starts |
| RT-04 | No value appears in errors or logs, on either side of the Swift and Go boundary |
| RT-05 | Injection works for MCP servers in Node and Python, and for a shell script |
| RT-06 | Count prompts and measure start-up delay for repeated runs, long runs, and desktop app session changes (see below) |
| DI-01 | The release build (Developer ID signature, Hardened Runtime, notarization, cgo with Swift) builds and runs from the Homebrew cask |

Migration of existing items, the final behavior of `cred get`, and the authentication of `set` and `delete` are left to the implementation plan.

### Observation so far for RT-02

A quick check on macOS showed that another process of the same user can read the environment of a process started from a Homebrew `node` with `ps eww -p <pid>`. It could not read the environment of Apple's `/bin/sleep`. Most MCP servers run on Node or Python, so a value injected by `cred run` is likely readable while the server runs. RT-02 measures this in detail first, because it decides how much the design can promise.

### Procedure for RT-06

Desktop apps such as Claude Desktop may start MCP servers again when a session starts or is switched. 1Password CLI shows its prompt in such cases, under conditions not yet known. cred does not reuse an authentication across requests, so each start would ask once per MCP server that uses cred. Compare with 1Password CLI to estimate how often cred would ask.

1. Record the MCP configuration: how many servers start through cred and how many through `op`
2. Before each action, record the related processes

   ```bash
   ps -axo pid,ppid,tty,lstart,command | grep -E '[o]p |[c]red run'
   ```

3. Do one action in the desktop app and count the prompts by kind: Touch ID, keychain access, other
4. Record the processes again and count the new PIDs
5. Repeat 2 to 4 for each action
   - Start a new session
   - Switch to an existing session
   - Restart the app
   - An action more than 10 minutes, and more than 12 hours, after the last approval

Record for each action:

- The kind of action and the time
- The number of new processes, their parent process and whether they have a TTY
- The number and kind of prompts
- The time since the last approval

Check that the recorded command lines contain no secret before saving them.

If the prompts match the new processes, the app authenticates once per start, and cred would ask as many times as it has MCP servers in each action. Otherwise, find the conditions for reuse (time, parent process, TTY) in the records.

## Setup

- A Mac with a Secure Enclave (Apple silicon or T2), in a GUI login session
- Dummy random values only. No real API key and no external service
- A mock command that prints which variables it received, without their values
- Record the macOS version, the hardware, the cred commit and signature, and the versions of the desktop apps and MCP runtimes

The PoC code is exploratory and is not merged into cred. It is not written test-first. The implementation that follows Gate 1 gets its own plan and follows TDD.

## Gate 1

- Go
  - Decryption without user presence is refused, including from another program
  - The key and the stored data are protected from replacement
  - The release build works
- Conditional Go
  - Storage is protected, but a value is easy to read after injection (RT-02), or prompts are too frequent (RT-06)
  - The promise is limited to protection at rest, and the supported uses are narrowed
- No Go
  - The key can be used without user presence, or a path to the plaintext remains

## Deliverables

1. `docs/research/secure-enclave-poc.md` — the environment, results, evidence and decision for each test ID
2. A new ADR with the Gate 1 decision
   - It changes ADR-001 (cred has no authentication of its own) and supersedes ADR-006 (code signing deferred), which the signed cask already contradicts
   - It also decides whether the protection is opt-in, as issue #25 asks, or applies to every secret

## Steps

1. DI-01 and SE-01 first, with a minimal Swift library called from Go. If a signed CLI without an app bundle cannot use the Secure Enclave key, stop and report
2. SE-02, AU-05 and RT-02, which decide whether the design holds
3. The remaining SE and AU tests
4. RT-01, RT-04, RT-05 and RT-06
5. Write the research note and the ADR
