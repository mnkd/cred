# Manual checks for `cred run`

These checks cover what `make test` and `make test-integration` cannot: real MCP clients, Ctrl-C in a terminal, and the Secure Enclave prompt. Run them when process handling, output masking, or protected namespaces change.

- An MCP server wrapped with `cred run` connects in Claude Code and Codex (CLI and desktop app), and its output is masked
- Ctrl-C stops a command running under masked `cred run`
- A protected namespace asks once per `cred run`, and cancelling starts nothing

The injected value is a dummy, not a secret.

## Files

- `setup.sh`
  - Builds cred and the MCP server from this checkout into `~/.cache/cred-manual-check/` (`$XDG_CACHE_HOME` if set)
  - Stores the dummy value for `cred://cred-manual-check/DEMO_TOKEN` in the keychain
  - Prints the commands to register the MCP server
- `mcpserver/` — a minimal stdio MCP server
  - `ping_cred` returns `pong from cred-manual-check`
  - `show_token` returns `DEMO_TOKEN=<concealed by cred>` when masking works
  - It writes `DEMO_TOKEN` to stderr at start, so the client's MCP log shows whether stderr is masked
- `ctrlc-check.sh` — the Ctrl-C check
- `protect-setup.sh`
  - Creates the namespace `cred-manual-check-protected` with two dummy values and protects it with the cred built by `setup.sh`
  - Refuses to run when a Secure Enclave key item exists already, since there is one key per user and it may protect real values
- `cleanup.sh` — removes the dummy values, the namespace, the key item that `protect-setup.sh` created, and the cache directory

## 1. Set up

```bash
scripts/manual-check/setup.sh
```

## 2. Claude Code

Register the server with the `claude mcp add` command that `setup.sh` printed. The user scope is shared by the CLI and the desktop app.

- CLI
  - `claude mcp list` shows `cred-manual-check` as connected
  - In a new session, calling `ping_cred` of `cred-manual-check` returns `pong from cred-manual-check`
  - Calling `show_token` returns `DEMO_TOKEN=<concealed by cred>`
- Desktop app: the same two tools return the same results in a new session

## 3. Codex

Register the server with the `codex mcp add` command that `setup.sh` printed. It is added to `~/.codex/config.toml`, which the CLI and the desktop app share.

- CLI
  - `/mcp` in `codex` lists `cred-manual-check` and its two tools
  - `ping_cred` and `show_token` return the same results as in Claude Code
- Desktop app: the same two tools return the same results in a new thread

## 4. Ctrl-C

Run this in a terminal and press Ctrl-C once each time `press Ctrl-C` appears.

```bash
scripts/manual-check/ctrlc-check.sh
```

- Both cases print `token=<concealed by cred>`
- 1/2 (`sleep 30`) stops at once and reports exit code 130
- 2/2 (SIGINT handler) prints `got SIGINT` once, stops, and reports exit code 7
  - The command receives SIGINT from the terminal and from `cred run`; the handler exits on the first one

## 5. Protected namespaces

Needs a Mac with Touch ID or a login password, in a GUI session. The cred built by `setup.sh` is not signed with a Developer ID, so the key item it creates is only for this check; `cleanup.sh` removes it.

```bash
scripts/manual-check/protect-setup.sh
```

The commands below use the cred built by `setup.sh`.

```bash
KIT="${XDG_CACHE_HOME:-$HOME/.cache}/cred-manual-check"
```

- `protect-setup.sh` asks once, with `protect namespace cred-manual-check-protected`, when it protects the namespace. Its two `cred set` calls before that print no `(protected)`
- `"$KIT/cred-dev" set DEMO_THIRD cred-manual-check-dummy-third -n cred-manual-check-protected` asks for nothing and prints `(protected)`
- `"$KIT/cred-dev" ns list` shows `cred-manual-check-protected (3 keys, protected)`
- `"$KIT/cred-dev" doctor` shows the values as `(protected)` and `✓ Key: readable`, without a prompt
- `"$KIT/cred-dev" run -n cred-manual-check-protected -- env | grep DEMO_`
  - One prompt, whose text includes `run env with DEMO_SECOND, DEMO_THIRD, DEMO_TOKEN`
  - The three values are printed as `<concealed by cred>`
- The same command, cancelling the prompt
  - An error ending with `command not started`, and no `DEMO_` line
- `"$KIT/cred-dev" get DEMO_TOKEN -n cred-manual-check-protected`
  - One prompt for `read cred-manual-check-protected/DEMO_TOKEN`, then the dummy value
- Register the MCP server with the `claude mcp add` command that `protect-setup.sh` printed, and start a new session in the Claude Code desktop app
  - One prompt when the server starts, whose text includes `run mcpserver with DEMO_TOKEN`
  - `show_token` of `cred-manual-check-protected` returns `DEMO_TOKEN=<concealed by cred>`
- Last, delete the key item and run the same `cred run` again

  ```bash
  security delete-generic-password -s cred-se -a key && rm -f "$KIT/created-key-item"
  ```

  - The second command tells `cleanup.sh` that the key item is gone, so it does not delete one that another cred creates later

  - An error that says the Secure Enclave key is gone, with no prompt

## 6. Clean up

Unregister the MCP servers, then run `cleanup.sh`.

```bash
claude mcp remove cred-manual-check -s user
```

```bash
claude mcp remove cred-manual-check-protected -s user
```

```bash
codex mcp remove cred-manual-check
```

```bash
scripts/manual-check/cleanup.sh
```

## Troubleshooting

- The server does not connect
  - Look at the server's stderr in the client's MCP log
  - `→ Resolved 1 reference(s)` means cred resolved the dummy value
- `Error: failed to load config: ... $HOME is not defined`
  - The client did not pass `HOME`. Add `HOME` to the server's `env` to narrow it down
