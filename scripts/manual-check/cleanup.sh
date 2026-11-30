#!/bin/sh
# Removes what setup.sh and protect-setup.sh added. Unregister the MCP
# servers first.
KIT="${XDG_CACHE_HOME:-$HOME/.cache}/cred-manual-check"
NS=cred-manual-check-protected
security delete-generic-password -s cred:cred-manual-check -a DEMO_TOKEN >/dev/null 2>&1 && echo "removed the dummy keychain value"
if [ -x "$KIT/cred-dev" ] && "$KIT/cred-dev" ns list 2>/dev/null | grep -q " $NS "; then
	"$KIT/cred-dev" ns delete "$NS" --force
fi
# Only the key item that protect-setup.sh created, while README.md has not
# deleted it yet; another one may protect real values.
if [ -f "$KIT/created-key-item" ]; then
	security delete-generic-password -s cred-se -a key >/dev/null 2>&1 && echo "removed the Secure Enclave key item"
fi
rm -rf "$KIT" && echo "removed $KIT"

cat <<MSG

If still registered, unregister the MCP servers:

  claude mcp remove cred-manual-check -s user
  claude mcp remove cred-manual-check-protected -s user
  codex mcp remove cred-manual-check
MSG
