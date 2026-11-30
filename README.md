# cred - Credential Manager for Local Development

A CLI tool that centrally manages API keys scattered across `.env` files using the OS keyring.
Inspired by the credential management architecture of GitHub CLI (`gh`).

## Features

- **No sign-in session**: Uses macOS Keychain — nothing like `op signin` to keep alive. Only protected namespaces ask you, once per command
- **macOS only**: Designed specifically for local development on macOS
- **Namespace organization**: Group credentials by project or environment
- **Env injection**: Automatically inject as environment variables with `cred run -- python app.py`
- **References**: Keep only `cred://<namespace>/<KEY>` in MCP server configs and dotenv files; `cred run` resolves them at launch
- **Output masking**: `cred run` replaces injected secrets in the command's output with `<concealed by cred>`, like `op run`
- **.env import**: Bulk migrate from existing `.env` files
- **Protected namespaces**: Opt in to encrypt a namespace's values with the Secure Enclave, so reading them needs Touch ID or your login password

## Installation

cred requires a Mac with Apple silicon running macOS 26 or later. Intel Macs are not supported.

### Homebrew

```bash
brew install mnkd/tap/cred
```

cred is distributed as a cask, and the binary is signed with a Developer ID and notarized by Apple.

If you installed cred as a formula (0.2.x or earlier), `brew update` reports that it has been migrated to a cask. If Homebrew does not install the cask for you, run:

```bash
brew trust --cask mnkd/tap/cred
brew install --cask mnkd/tap/cred
brew uninstall --formula --force cred
```

`/opt/homebrew/bin/cred` stays the same, so MCP configs that use it need no change.

### Build from source

Requires Go 1.26 or later and Xcode (for the Swift compiler). cred links a small Swift library for the Secure Enclave, which `make` builds first, so `go install` and plain `go build` do not work.

```bash
git clone https://github.com/mnkd/cred.git
cd cred
make build
```

The Secure Enclave key of protected namespaces trusts only the cred that created it, so do not use a build of your own and the Homebrew release with the same protected namespaces (see [Protected namespaces](#protected-namespaces)).

## Usage

### `cred set` — Store a secret

```bash
# Enter value via input prompt (input is hidden)
cred set OPENAI_API_KEY

# Store with value specified directly
cred set OPENAI_API_KEY sk-xxxxxxxxxxxx

# Store with a description
cred set OPENAI_API_KEY sk-xxxxxxxxxxxx -d "OpenAI dev"

# Read from stdin (pipe)
echo "sk-xxxx" | cred set OPENAI_API_KEY -
cat token.txt | cred set GITHUB_TOKEN -

# Store in a specific namespace
cred set ANTHROPIC_API_KEY -n work

# Update an existing key's value (description is preserved)
cred set OPENAI_API_KEY sk-new-key
```

### `cred get` — Retrieve a secret

```bash
# Output value to stdout (no trailing newline)
cred get OPENAI_API_KEY

# Copy to clipboard via pipe (macOS)
cred get OPENAI_API_KEY | pbcopy

# Retrieve from a specific namespace
cred get DB_PASSWORD -n work

# Use in scripts
curl -H "Authorization: Bearer $(cred get GITHUB_TOKEN)" https://api.github.com/user
```

To pass a secret to a command as an environment variable, use [`cred run`](#cred-run--run-a-command-with-injected-environment-variables) rather than `export VAR=$(cred get ...)`. An exported value reaches the current shell and every process it starts, and `cred run` does not mask it.

#### Why a `%` appears at the end of the output

The value is printed without a trailing newline. Command substitution strips trailing newlines on its own, so the `$(cred get ...)` examples above behave the same either way. What the omission protects are the paths that carry the bytes through verbatim: piping to `pbcopy` and pasting the value somewhere else, or redirecting it to a file. A newline that survives those paths ends up inside the header value or the token being compared.

Because the output does not end with a newline, zsh appends a reverse-video `%` before drawing the next prompt. That marker comes from zsh (the `PROMPT_SP` option), not from `cred`, and is not part of the stored value. Other shells such as bash show nothing and simply continue with the prompt on the same line.

```bash
# Confirm there is no trailing newline (no 0a at the end of the output)
cred get OPENAI_API_KEY | xxd | tail -1

# Append a newline when reading the value in a terminal
cred get OPENAI_API_KEY && echo
```

### `cred delete` — Delete a secret

```bash
# Delete from both keyring and config file
cred delete OPENAI_API_KEY

# Aliases (rm / remove) work the same
cred rm OPENAI_API_KEY
cred remove OPENAI_API_KEY

# Delete from a specific namespace
cred delete AWS_SECRET_KEY -n work
```

### `cred list` — List registered keys

```bash
# List keys in the current namespace
cred list

# Alias
cred ls

# List keys in a specific namespace
cred list -n work

# List keys across all namespaces
cred list --all
cred ls -a
```

- Without `--all`, the output shows the update time of each key
  - A key not updated for more than 90 days gets a warning such as `⚠ 120 days since last update`
  - The header names the namespace, with `(protected)` for a protected namespace
- `--all` shows only the namespace, the key, and the description: no update time, no warning, and no `(protected)`

### `cred import` — Import from .env file

```bash
# Bulk register .env file contents into the keyring
cred import .env

# Preview (dry run, nothing is saved)
cred import .env --dry-run

# Overwrite existing keys
cred import .env --overwrite

# Import into a specific namespace
cred import .env.local -n dev

# Preview then overwrite
cred import .env --dry-run
cred import .env --overwrite
```

### `cred run` — Run a command with injected environment variables

```bash
# Inject all credentials from the current namespace as environment variables
cred run -- python app.py
cred run -- node server.js

# Inject from a specific namespace
cred run -n work -- ./run-local.sh

# Verify injected environment variables (the value is shown as <concealed by cred>)
cred run -- env | grep OPENAI
# OPENAI_API_KEY=<concealed by cred>

# Pass to Docker
cred run -- docker run --env OPENAI_API_KEY app:latest

# Run multiple commands via shell (the echo prints key=<concealed by cred>)
cred run -- sh -c 'echo "key=$OPENAI_API_KEY" && python app.py'

# Turn off masking, e.g. for an interactive command that needs a terminal
cred run --no-masking -- ./interactive-tool
```

#### `cred://` references

Instead of injecting a whole namespace, you can pass only the secrets a command needs. Write a reference `cred://<namespace>/<KEY>` as the value of an environment variable, and `cred run` replaces it with the secret from the keyring before starting the command.

```bash
# The variable name may differ from the key
API_TOKEN=cred://work/JIRA_TOKEN cred run -- ./sync.sh
```

- `<namespace>` and `<KEY>` are the names used with `cred set -n <namespace> <KEY>`
  - They may contain letters, digits, `_`, `.` and `-`
- A value that starts with `cred:/` or `cred//` but is not in this form is an error
  - This catches typos such as `cred:/work/KEY` or `cred//work/KEY` before the command starts, instead of passing them on as plain values
  - A plain value that starts with `cred:/` or `cred//` cannot be passed through `cred run`
  - Other values that start with `cred:`, such as `cred:work`, are passed as plain values
- Without `-n`, using references (or `--env-file`) turns off namespace injection
  - Only the referenced secrets reach the command
  - Add `-n <namespace>` to inject a namespace as well

#### `--env-file`

Load variables from a dotenv file. Values may be plain values or references, like `op run --env-file`.

```bash
# .env.cred
API_TOKEN="cred://work/JIRA_TOKEN"  # Jira
LOG_LEVEL=debug
```

```bash
cred run --env-file .env.cred -- python my_script.py
```

- One `KEY=value` per line
  - Blank lines and lines starting with `#` are skipped
  - A `#` after whitespace, or after the closing quote, starts a comment
  - Surrounding `"` / `'` are removed, and an `export ` prefix is allowed
  - `KEY` must be a valid environment variable name (letters, digits and `_`, not starting with a digit)
- `--env-file` can be repeated. Later files win

#### Precedence and errors

Later layers win:

1. The inherited environment
2. Namespace injection (`-n`, or the default namespace when no references and no `--env-file` are used)
3. `--env-file`, in the order given

References are resolved after the layers are merged, and each resolved value is used as-is (never resolved again).

If any reference cannot be resolved, the command is not started and `cred` exits with code 1. Error messages show only variable names and references, never values.

```
✗ Cannot resolve API_TOKEN (cred://work/JIRA_TOKEN): not found in keyring
```

#### Output

All `cred` messages go to stderr. stdout belongs to the command, so `cred run` can wrap MCP stdio servers that speak JSON-RPC over stdout.

#### Masking

By default, `cred run` replaces secrets in the command's stdout and stderr with `<concealed by cred>`, so a command that prints them (`env`, `curl -v`, `set -x`, ...) does not leave them in logs or in an AI agent's conversation history. `--no-masking` turns this off.

- Masked values are the values `cred run` read from the keyring
  - Values injected from a namespace
  - Values of resolved `cred://` references
  - Plain values in `--env-file` are not masked
- Matching is on the exact bytes of a value
  - Encoded forms (base64, URL encoding, JSON escaping, ...) are not masked
  - Values shorter than 8 bytes are not masked, so that unrelated output is not corrupted
- Output is passed on as soon as it is read
  - Only a tail that could be the start of a secret is held back until the next output, so that a secret split across two reads is still masked
  - A line that ends with a newline is not delayed, unless a secret contains a newline
  - A prompt that does not end with a newline may be held back; use `--no-masking` for interactive commands
- The command's stdout and stderr become pipes instead of a terminal
  - Some commands drop colors or interactive output. Use `--no-masking` for them
  - stdin is still passed as is
  - When nothing needs masking (`--no-masking`, or no value of 8 bytes or more), `cred run` replaces itself with the command as before
- Signals (`SIGINT`, `SIGTERM`, `SIGHUP`, `SIGQUIT`, `SIGUSR1`, `SIGUSR2`, `SIGWINCH`) are forwarded to the command
  - A signal that was ignored when `cred run` started, such as `SIGHUP` under `nohup`, stays ignored for the command
  - `cred run` exits with the command's exit code, or 128 + n if the command was killed by signal n
  - After the command exits, `cred run` writes the remaining output and stops once the pipes have been silent for 1 second, so a background process that inherited them does not keep it running
  - On Ctrl-C in a terminal, the command receives `SIGINT` both from the terminal and from `cred run`
- Masking prevents accidental disclosure; it is not a security boundary
  - A command can still reveal a secret, e.g. by encoding it or writing it to a file
  - Secrets that reach the command another way, such as `export $(cred get ...)` in a shell profile, are not masked
- With MCP servers, a tool that returns an injected secret returns `<concealed by cred>` instead. The replacement contains no characters that need escaping in JSON

#### MCP server configuration

Put references in the server's `env` and wrap the server command with `cred run`.

Codex (`~/.codex/config.toml`):

```toml
[mcp_servers.example]
command = "/opt/homebrew/bin/cred"
args = ["run", "--", "/opt/homebrew/bin/npx", "-y", "example-mcp-server@1.2.3"]
env = { EXAMPLE_TOKEN = "cred://work/EXAMPLE_TOKEN", PATH = "/opt/homebrew/bin:/usr/bin:/bin" }
```

Claude Code (an entry under `mcpServers` in `.mcp.json` or `~/.claude.json`):

```json
"example": {
  "command": "/opt/homebrew/bin/cred",
  "args": ["run", "--", "/opt/homebrew/bin/npx", "-y", "example-mcp-server@1.2.3"],
  "env": {
    "EXAMPLE_TOKEN": "cred://work/EXAMPLE_TOKEN",
    "PATH": "/opt/homebrew/bin:/usr/bin:/bin"
  }
}
```

- Write `command` as an absolute path. Find it with `which cred`
  - `/opt/homebrew/bin` is the Homebrew prefix on Apple silicon
- Desktop apps start MCP servers with a minimal `PATH`
  - `cred run` looks up the command in its own `PATH`, so use an absolute path for the command too
  - `npx` starts with `#!/usr/bin/env node`, so the examples set `PATH` in `env` to let it find `node`
- Write `--env-file` paths as absolute paths too
  - A relative path is resolved against the client's working directory, which differs between a terminal and a desktop app

### `cred namespace` — Namespace management

```bash
# List namespaces (* marks the current default)
cred ns list
# * default (2 keys)
#   work (1 keys, protected)

# Create a new namespace
cred ns create work
cred ns create dev -d "API keys for development"

# Show the default namespace
cred ns default

# Switch the default namespace
cred ns default work

# Delete a namespace (with confirmation prompt)
cred ns delete work

# Skip confirmation and delete
cred ns delete staging --force

# Operate with a specific namespace
cred set API_KEY -n work
cred get API_KEY -n work
cred list -n work
cred run -n work -- python app.py

# Encrypt a namespace's values with the Secure Enclave (see below)
cred ns protect work
```

### Protected namespaces

Without protection, any process running as you can read a value without asking you: `cred get` prints it, and `security find-generic-password -w` reads the keychain item directly. An AI agent runs commands as you, so it can do either on its own. A protected namespace closes that: its values are encrypted with a Secure Enclave key that needs Touch ID or your login password for every use.

![How cred reads a protected value: the AI client starts cred run, which reads the envelope and the key blob from the keychain, asks you once, runs ECDH in the Secure Enclave, and passes the values to the MCP server. An agent that reads the keychain directly gets only the envelope, and cred get prompts you; the environment of a running MCP server is not protected.](docs/images/protected-namespace.svg)

```bash
cred ns create work
cred set ACME_API_KEY -n work
cred ns protect work

cred get ACME_API_KEY -n work    # Asks once, then prints the value
cred run -n work -- acme-mcp     # Asks once for the whole run
```

- `cred ns protect` creates the key on its first run and encrypts every value of the namespace. It asks once, to confirm that the key is cred's before trusting it
- New values of a protected namespace are encrypted too, by `cred set` and `cred import`, without a prompt. Their message ends with `(protected)`; if it does not for a namespace you protected, the value was stored as plaintext
- `cred get` and `cred run` ask once per invocation, also when the values come from several namespaces
  - The prompt names the command and the keys, e.g. `run acme-mcp with ACME_API_KEY`
  - If you cancel it, the command is not started
  - No approval is reused: each invocation asks again, even right after another one
- Protection cannot be turned off. To stop protecting a namespace, delete it with `cred ns delete`, create it again, and register its values again

With MCP servers:

- An MCP server wrapped with `cred run` asks when its client starts it, not when a tool is called
  - Using its tools again in the same session asks for nothing: the server keeps the values it got at start
  - It asks again when the server starts again, for example in a new session or after the app restarts
  - Whether switching sessions restarts servers depends on the client
- Each server is a separate `cred run`, so each asks once, even when they read the same namespace
  - Claude Code starts every enabled MCP server when a session starts; the desktop app starts them with the first message
  - So a session that uses two servers with protected values shows two prompts, one after the other
  - A server that gets only values of namespaces that are not protected asks for nothing
- The client waits only a limited time for a server to start. If you are slow to approve the prompt, the client may give up on the server
  - In Claude Code, raise the limit with the `MCP_TIMEOUT` environment variable (milliseconds), e.g. `MCP_TIMEOUT=30000 claude`
  - In Codex, set `startup_timeout_sec` in the server's entry

What is and is not protected:

- A protected value cannot be read without you, by cred or by any other program
- Once `cred run` has injected it, it is not protected: other processes running as you can read the environment of the command
- Any program can delete the key's keychain item, which makes every protected value unrecoverable. `cred doctor` reports it, and the values have to be registered again
- The values cannot move to another Mac

Requirements:

- A Mac with a Secure Enclave, in a GUI session (not over SSH)
- The release build from Homebrew. The key item trusts only the cred that created it, so do not mix it with a cred you built yourself: a key created by one is not meant to be used by the other

### Using cred with AI agents

An agent runs commands as you, so it can read every value of a namespace that is not protected. Protect the namespaces that hold secrets an agent should not see, and also keep the agent from running `cred` and `security` on its own.

Claude Code (`~/.claude/settings.json`, or `.claude/settings.json` in a project):

```json
{
  "permissions": {
    "deny": ["Bash(cred:*)", "Bash(security:*)"]
  }
}
```

- This does not stop MCP servers wrapped with `cred run`
  - The client starts them itself, not through the agent's Bash tool
- A deny rule is not a security boundary
  - It matches the command as written, so a different form of the same command, such as an absolute path or a script, may get through
  - Protected namespaces are what keep a value from the agent; the rule only keeps the agent from trying
- Other agents have similar settings for commands they must not run. Deny the same two commands there

Treat the prompt as a signal:

- Expect it only when you start something that reads a protected value: a client starting its MCP servers, or a `cred get` / `cred run` you typed
- If it appears at any other time, for example in the middle of an agent's task, cancel it
  - The prompt names the command and the keys, so check them before you approve
  - No approval is reused, so a command cannot borrow an earlier one; an unexpected prompt means something is trying to read the value now

### Shell integration examples

Do not export secrets from `.bashrc` / `.zshrc` with `$(cred get ...)`. Every process you start from the shell gets them, `cred run` does not mask them, and with a protected namespace each `cred get` asks for Touch ID every time a shell opens. Wrap the commands that need them with `cred run` instead.

```bash
# Copy to clipboard via pipe
cred get OPENAI_API_KEY | pbcopy

# Pass secrets to other tools
gh secret set OPENAI_API_KEY --body "$(cred get OPENAI_API_KEY)"

# Migrate from .env to cred
cred import .env --dry-run   # Preview first
cred import .env              # Import
rm .env                       # Remove the original file
```

### `cred version` — Show the version

```bash
cred version
# cred version 0.4.0
```

### `cred doctor` — Environment diagnostics

```bash
# Check keyring availability, config file, consistency, and the Secure Enclave.
# Protected values are checked for their format only, so nothing asks for Touch ID
cred doctor
# ✓ Keyring: accessible
# ✓ Config: ~/.config/cred/config.yml
# ✓ default/OPENAI_API_KEY
# ⚠ default/OLD_KEY: in config but not in keyring
# ✓ work/NOTION_TOKEN (protected)
# ✓ Secure Enclave: available
# ✓ Key: readable
```

## Config File

Metadata is stored in `~/.config/cred/config.yml`.
**Secret values are never stored in the config file** — they are stored only in the OS keyring.

```yaml
version: 1
default_namespace: default
namespaces:
  default:
    keys:
      OPENAI_API_KEY:
        description: "OpenAI API Key (dev)"
        created_at: "2026-03-31T00:00:00Z"
        updated_at: "2026-03-31T00:00:00Z"
      ANTHROPIC_API_KEY: {}
  work:
    description: "Work credentials"
    protected: true
    keys:
      AWS_ACCESS_KEY_ID: {}
```

`protected: true` decides how new values are written. Reading does not depend on it: an encrypted value is decrypted either way, and a namespace that holds an encrypted value stays protected even if the line is removed. This relies on the keys listed here: if a namespace's keys are removed from this file as well, cred no longer sees its encrypted values and stores new ones as plaintext.

## Testing

### Unit tests

```bash
make test
```

### Integration tests

Integration tests verify the full `cred run` flow (config → keyring → env injection → command execution) using the real OS keyring.

```bash
make test-integration
```

### Vulnerability check

Reports known vulnerabilities in dependencies and the standard library that the code actually calls. The standard library is checked against the Go version you run it with. CI runs it weekly and on PRs that change `go.mod` or `go.sum`.

```bash
make vulncheck
```

### Manual verification with `testcred`

`testcred` is a helper that prints specified environment variables as `KEY=VALUE` lines. Use it to manually verify `cred run` behavior.

```bash
# Build testcred
go build -o testcred ./cmd/testcred

# Basic usage: prints the value of each specified key
TEST_VAR=hello ./testcred TEST_VAR
# TEST_VAR=hello

# Verify cred run injects credentials (values are shown as <concealed by cred>)
cred run -- ./testcred OPENAI_API_KEY ANTHROPIC_API_KEY

# Show the values themselves
cred run --no-masking -- ./testcred OPENAI_API_KEY

# Verify a specific namespace
cred run -n work -- ./testcred AWS_ACCESS_KEY_ID

# Verify a reference (only API_TOKEN is set)
API_TOKEN=cred://work/JIRA_TOKEN cred run -- ./testcred API_TOKEN
```

### Manual checks with MCP clients and Ctrl-C

`scripts/manual-check/` checks what the automated tests cannot: that an MCP server wrapped with `cred run` connects in Claude Code and Codex with its output masked, that Ctrl-C stops a command under `cred run`, and that a protected namespace asks once per run. See [scripts/manual-check/README.md](scripts/manual-check/README.md).

## Architecture

```
cred
├── main.go                       # Entry point
├── cmd/
│   ├── root.go                   # Root command + global flags
│   ├── set.go                    # cred set
│   ├── get.go                    # cred get
│   ├── delete.go                 # cred delete
│   ├── list.go                   # cred list
│   ├── run.go                    # cred run -- COMMAND
│   ├── run_child.go              # cred run: child process with masked output
│   ├── exit.go                   # Exit code passed from the command to main
│   ├── import.go                 # cred import .env
│   ├── doctor.go                 # cred doctor
│   ├── namespace.go              # cred ns {list,create,default,delete,protect}
│   ├── protect.go                # Reading and writing values of protected namespaces
│   ├── environ.go                # Setting a variable in the environment passed to a command
│   ├── version.go                # cred version
│   └── testcred/
│       └── main.go               # Test helper: prints env vars as KEY=VALUE
├── integration/
│   └── integration_test.go       # Integration tests for cred run
├── scripts/
│   └── manual-check/             # Manual checks with MCP clients and Ctrl-C
└── internal/
    ├── enclave/
    │   ├── enclave.go            # Go side of the Swift bridge (cgo)
    │   └── swift/bridge.swift    # Secure Enclave calls, built by `make swift`
    ├── keyring/
    │   └── keyring.go            # OS keyring wrapper (3-second timeout)
    ├── config/
    │   ├── config.go             # YAML config file management
    │   └── migrate.go            # Config schema migrations
    ├── env/
    │   └── env.go                # .env file parser (import, run --env-file)
    ├── mask/
    │   └── mask.go               # Streaming secret masking (cred run output)
    ├── protect/
    │   ├── protect.go            # Secure Enclave key and decryption with one prompt
    │   ├── envelope.go           # Encrypted value format (cred-se:v1)
    │   └── protecttest/          # Software stand-in for the Secure Enclave in tests
    └── ref/
        └── ref.go                # cred:// reference parser
```

### Keyring storage format

```
service: "cred:{namespace}"    (e.g., "cred:default", "cred:work")
user:    "{key_name}"          (e.g., "OPENAI_API_KEY")
secret:  "{actual_value}"      (e.g., "sk-xxxxxxxxxxxx")
```

In a protected namespace, the secret is an envelope instead of the value: `cred-se:v1:` followed by base64 of JSON with the key ID, an ephemeral P-256 public key, a salt, a nonce, and the AES-256-GCM ciphertext. The key is derived with ECDH against the Secure Enclave key and HKDF-SHA256, and the namespace and key name are authenticated with the ciphertext, so an envelope moved to another item does not decrypt.

The Secure Enclave key's blob is a separate item, `cred-se` / `key`. cred stores it through the Security framework, not `/usr/bin/security`, so only cred can read it. The blob is usable only by this Mac's Secure Enclave, and only after Touch ID or the login password.

## Comparison with gh CLI

| Feature | gh CLI | cred |
|---------|--------|------|
| Backend | zalando/go-keyring | zalando/go-keyring, plus the Security framework for the Secure Enclave key |
| Key design | `gh:{hostname}` + `{username}` | `cred:{namespace}` + `{key_name}` |
| Purpose | GitHub tokens only | General-purpose (any API key) |
| Env injection | N/A | `cred run` |
| Output masking | N/A | `cred run` (on by default) |
| .env import | N/A | `cred import` |
| Touch ID before reading | N/A | Protected namespaces (opt-in) |

## Dependencies

- [spf13/cobra](https://github.com/spf13/cobra) — CLI framework
- [zalando/go-keyring](https://github.com/zalando/go-keyring) — Cross-platform keyring
- [go-yaml/yaml](https://github.com/go-yaml/yaml) — YAML parser
- [golang.org/x/term](https://pkg.go.dev/golang.org/x/term) — Secure prompt input

The Swift bridge for protected namespaces uses these system frameworks. They ship with macOS, but building the bridge needs Xcode:

- CryptoKit — Secure Enclave key and ECDH
- LocalAuthentication — Touch ID or login password prompt
- Security — Keychain item for the key blob

## License

MIT
