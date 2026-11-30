# ADR-008: Opt-in Secure Enclave protection per namespace

## Status

Accepted. Amends ADR-001. Supersedes ADR-006.

## Context

Any process running as the user can read a secret stored by cred without asking the user (issue #25). `cred get` prints it, and `security find-generic-password -w` reads the keychain item directly, because go-keyring stores items through `/usr/bin/security`. An AI agent runs commands as the user, so it can do either on its own.

Other CLIs that do not ask either, such as gh, rely on short-lived tokens their service can revoke. cred holds long-lived API keys issued by other services, so it cannot.

The proof of concept of plan 025 (`docs/research/secure-enclave-poc.md`) showed that a plain CLI can encrypt secrets with a Secure Enclave key that needs Touch ID or the login password for every use, without entitlements or an app bundle.

### Options considered

1. **A Touch ID check inside cred only** — the stored value can still be read without cred
2. **Limit each keychain item's access list to cred** — cred itself still reads silently, and "Always Allow" removes the check
3. **Data protection keychain** — needs a provisioning profile, so cred would have to ship as an app bundle
4. **Encrypt with a Secure Enclave key that needs user presence** — the hardware enforces the check
5. **Reuse an approval for a while, as 1Password CLI does** — while it is valid, an agent can use it too

## Decision

Build option 4, as an opt-in per namespace. Gate 1 of plan 025 is Conditional Go: the promise is limited to what the proof of concept showed.

- Namespaces that are not protected behave as before
- Every path that releases a value of a protected namespace asks: `cred get` and `cred run`
- Each cred invocation asks once and reuses no approval from an earlier one
- cred never falls back to plaintext or to another key when it cannot decrypt
- The key blob is stored so that only cred can read it, which requires release builds signed with a Developer ID

## Consequences

- A protected value cannot be read without the user's presence, by cred or by any other program
- It is not protected after injection: the environment of a command started by `cred run` is readable by other processes of the same user
- Any program can delete the key item, which makes every protected value unrecoverable. This is a denial of service, not a leak
- Protected namespaces need a Mac with a Secure Enclave and a GUI session, and their values cannot move to another Mac
- Users see one prompt per MCP server on every start
- The build needs cgo and Swift, and release builds must be signed and notarized
- ADR-001 still holds for namespaces that are not protected
