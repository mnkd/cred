# Plan 026: Opt-in Secure Enclave protection per namespace

## Problem

ADR-008 decided to protect the values of a namespace with a Secure Enclave key that needs the user's presence, as an opt-in. ADR-009 decided to keep Go and call a small Swift library for the Apple APIs. This plan decides how to build it. The proof of concept was in `poc/secure-enclave/` until the second pull request, and its results are in `docs/research/secure-enclave-poc.md`.

## Behavior

### Commands

One command is added. Nothing else changes for namespaces that are not protected.

- `cred namespace protect NAME`
  - Creates the Secure Enclave key if there is none yet and no namespace holds protected values. If the key is gone while protected values exist, it fails instead, since a new key would hide that they cannot be recovered
  - Encrypts every value of the namespace and replaces its keychain item, then marks the namespace as protected in `config.yml`
  - Asks once, with `protect namespace <NAME>`, to confirm the key before any value is encrypted with it (see "The Secure Enclave key"). Encryption itself needs only the public key
  - Can be run again after an interruption; values that are already encrypted are skipped, after checking that they belong to the current key

Protection is one way. There is no command to turn it off:

- Without one, no command weakens the protection, and only one direction of migration exists
- To stop protecting a namespace, delete it with `cred namespace delete`, create it again, and register its values again. This is expected to be rare
- An `unprotect` command can be added later if it turns out to be needed

There is no `--protected` flag on `namespace create`; protecting an empty namespace is the same command.

### Existing commands on a protected namespace

| Command | Behavior |
| --- | --- |
| `cred get` | Asks once, then prints the value as today |
| `cred run` | Asks once for every protected value the invocation needs (see below) |
| `cred set`, `cred import` | Encrypt the new value, and say `(protected)` in their message. No prompt |
| `cred delete`, `cred namespace delete` | Unchanged. No prompt |
| `cred list`, `cred namespace list` | Show which namespaces are protected |
| `cred doctor` | Checks the Secure Enclave and that the key can be read, without a prompt. Checks protected values for their format only, without decrypting |

`set` and `delete` do not ask: they release no value, and any program can delete a keychain item without a prompt anyway.

### One prompt per invocation

`cred run` reads values in two steps:

1. Read every item it needs, as today: the namespace's keys, `cred://` references, and references in `--env-file`. References may point to several namespaces, protected or not
2. If any item is encrypted, authenticate once and decrypt all of them with the same `LAContext`, then invalidate it before the command starts

The prompt's reason names the command and the keys, e.g. `run npx with NOTION_TOKEN, GITHUB_TOKEN`. Long lists are shortened with a count. `cred get` uses `read <namespace>/<KEY>`.

Values decrypted this way are secrets for output masking (ADR-007), like values read from the keychain today.

### What decides protection

- A value is protected if its keychain item holds an envelope (the value starts with `cred-se:v1:`). Decryption depends on this, not on `config.yml`
- The mark in `config.yml` decides how new values are written
- A namespace that already holds an envelope is treated as protected when writing, even if `config.yml` says otherwise. Removing the mark from `config.yml` must not make new values plaintext
  - Any envelope among the namespace's values counts, so a plaintext item added next to them changes nothing. A value that cannot be read is skipped
  - Removing the namespace's keys from `config.yml` as well does make new values plaintext. go-keyring cannot list a service's items, so this is not covered

### Failures

cred never falls back to plaintext or to another key.

| Situation | Behavior |
| --- | --- |
| Prompt cancelled or failed | Error, the command is not started |
| The Secure Enclave is not available, or no GUI session | Error for protected values. Namespaces that are not protected work |
| The key item is missing while envelopes exist | Error that says the key is gone, the protected values cannot be recovered, and how to register them again |
| The key item exists but cannot be read | Error that says the key may have been replaced or access was denied. No fallback |
| The key works without user presence | `set`, `import` and `protect` refuse to encrypt with it |
| The key does not work after the user authenticated | `protect` refuses to encrypt with it: cred did not create it |
| The key is not the one that encrypted the namespace's existing values | `set` and `import` refuse to store new values |
| An envelope fails to decrypt, or has an unknown version or key ID | Error naming the key; the command is not started |

## Storage

### The Secure Enclave key

- One P-256 key agreement key per user on the Mac
  - Access control: `.privateKeyUsage` and `.userPresence`, `kSecAttrAccessibleWhenUnlockedThisDeviceOnly`
- The key blob (`dataRepresentation`) is stored with `SecItemAdd`, as a generic password with service `cred-se` and account `key`, in the file-based keychain with the default access list. Only cred can read it
  - The public key is derived from the blob without a prompt, so it is not stored and cannot disagree with the blob
- Before encrypting, cred checks that the key refuses to work without authentication (ECDH with a context whose `interactionNotAllowed` is set). A key that works is not cred's
- That check alone does not show that the key needs the user: a key that someone else put in the item can also fail it and still be usable without the user, for example one unlocked by a password its creator knows. So cred checks the key where it starts to trust it and where it keeps using it:
  - `namespace protect` authenticates the user once and runs a test ECDH with that authentication, comparing the result with one computed from the public key. A key that is not unlocked by the user's presence fails
  - `set` and `import` show no prompt, so they compare the key's ID with the key ID of the namespace's existing envelopes instead. A key item replaced after `protect` is refused
  - Not covered: a protected namespace with no value yet has no envelope to compare with, so a key replaced before its first `set` is not noticed

### Envelope

- `cred-se:v1:` followed by base64 of JSON:
  - `kid`: the first 8 bytes of SHA-256 of the public key, in hex
  - `epk`: the ephemeral public key (X9.63)
  - `salt`: 32 random bytes
  - `nonce`: 12 random bytes
  - `ct`: AES-256-GCM ciphertext followed by the tag
- Key: HKDF-SHA256 of the ECDH shared secret with `salt`, info `cred secret v1`, 32 bytes
- Additional authenticated data: `cred|v1|p256-ecdh-hkdf-sha256-aes256gcm|<len>:<kid>|<len>:<namespace>|<len>:<key>`, where `<len>` is the byte length of the field that follows
  - The lengths keep names that contain `|` apart: without them, (`a|b`, `c`) and (`a`, `b|c`) would give the same data
- The envelope is stored through go-keyring in the existing item (`cred:<namespace>`, account `<key>`)

## Code

### Packages

- `internal/enclave` (new) — the Swift bridge (ADR-009)
  - `bridge.swift`: C functions for: availability, creating the key, the public key of a blob, the presence check, opening and closing an authenticated context, ECDH with that context, and adding and reading the key item with `SecItemAdd`. Nothing deletes the key item; `cred` has no command that needs it
  - `enclave.go`: cgo wrappers. Values cross as byte buffers, errors as strings
  - No cred logic
- `internal/protect` (new) — pure Go, unit-tested
  - `Seal` and `Open` for envelopes, `IsEnvelope`
  - Key management: create, load, the presence check, the errors in the table above
  - Uses an interface for the Secure Enclave, so tests run with a fake:

    ```go
    type Enclave interface {
        Available() bool
        CreateKey() (blob []byte, err error)
        PublicKey(blob []byte) ([]byte, error)
        RequiresPresence(blob []byte) bool
        Authenticate(reason string) (Session, error)
        LoadKeyItem() ([]byte, error)  // errors tell "missing" from "unreadable"
        StoreKeyItem(data []byte) error
    }

    type Session interface {
        ECDH(blob, peer []byte) ([]byte, error)
        Close()
    }
    ```

- `cmd`
  - `namespace.go`: `protect`
  - `run.go`: read raw items first, then decrypt with one session (the two steps above). `getSecret` returns the raw item; decryption is a separate step
  - `get.go`, `set.go`, `import.go`, `doctor.go`, `list.go`: as in the table
- `internal/config`: `Namespace.Protected bool` (`protected` in YAML)

### Build

- `make swift` builds `internal/enclave/swift/` into `build/swift/libcredenclave.a` with `swiftc -parse-as-library -c` and `ar`, for `arm64` only (ADR-010)
  - `make build`, `make test`, `make lint` and `make vulncheck` depend on it, and the Makefile passes the library to the linker through `CGO_LDFLAGS`
  - The library is passed through `CGO_LDFLAGS`, not a `#cgo LDFLAGS` directive (ADR-009)
- The `swiftc` deployment target is `MACOS_MIN` in the Makefile, cred's own minimum (ADR-010)
- CI (`ci.yml`, `govulncheck.yml`): run through the Makefile targets instead of plain `go` commands
- GoReleaser: a `before` hook runs `make swift`, and the build sets `CGO_LDFLAGS` to the library
- `poc/secure-enclave/` is removed in the second pull request

## Tests

Written first, following TDD.

1. `internal/protect`
   - Envelope round trip; `IsEnvelope`
   - Tampering, from the PoC's self test: a changed byte of ciphertext or tag, a value stored under another key or namespace, a swapped ephemeral key or salt, a different key ID, an unknown version
   - Refusing a key that works without presence
   - Missing and unreadable key item give different errors; neither falls back
2. `cmd` (with the fake)
   - `protect` encrypts every value, marks the namespace, and skips values already encrypted on a second run
   - `set` encrypts on a protected namespace, and on a namespace that holds an envelope while `config.yml` says it is not protected
   - `run` authenticates once for several protected values across namespaces, mixes them with plain values, passes decrypted values to masking, and starts nothing when authentication fails
   - `get` authenticates once and prints the value
   - The reason text
3. Integration (local only)
   - Values of namespaces that are not protected behave as before
4. Manual (`scripts/manual-check/`, extended)
   - One prompt per `cred run`, also for an MCP server started by a desktop app
   - Cancel starts nothing
   - Deleting the key item gives the "key is gone" error
   - A release build installed from the cask: signed, notarized, and able to use the key across an update

## Docs

- README: protecting a namespace, the requirements (Secure Enclave, GUI session, signed build), what is and is not protected (from ADR-008), and the commands
- `CLAUDE.md`: `internal/enclave` and `internal/protect` in the architecture list, and the Swift build
- `scripts/manual-check/README.md`: the new checks

## Pull requests

Each pull request is a unit that makes sense on its own; smaller steps are separate commits.

1. Plan and build
   - This plan
   - `internal/enclave` with availability only, shown by `cred doctor`
   - `make swift`, CI and GoReleaser
   - README and `CLAUDE.md`: build with `make`; `go install` no longer works
2. Protection
   - `internal/protect` and the rest of `internal/enclave`
   - `namespace protect`, `set`, `import`, `list`, the config mark
   - `get`, `run` and `doctor`
   - README, `CLAUDE.md` and the manual checks; remove `poc/secure-enclave/`
   - Suggested commits: encryption and keys, `protect` and writes, `get`/`run`/`doctor`, docs

After the second pull request is merged, a release checks the cask: signed, notarized, and able to use the key across an update.

Dropping the `amd64` build is a separate pull request, after the first one.

## Not covered

- Why a denied overwrite of the key item by another program made it unreadable for cred in the PoC. If it happens, the "cannot be read" error covers it
- Moving protected values to another Mac
- Restricting the key item to the login keychain. The item is looked up through the user's keychain search list, and a review raised that an item in another keychain, set up by another program, might be read without the keychain prompt the PoC saw. This was not tested. Restricting the lookup needs the deprecated `SecKeychain` API, so it is left out; the checks in "The Secure Enclave key" do not depend on where the item is
