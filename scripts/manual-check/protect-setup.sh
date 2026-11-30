#!/bin/sh
# Prepares the manual check of protected namespaces (see README.md in this
# directory). Run setup.sh first.
#
# Creates a namespace with two dummy values and protects it with cred-dev,
# which creates the Secure Enclave key item. That item trusts only the
# cred-dev binary, and there is one key per user, so this refuses to run when
# a key item exists already: it may belong to a cred that protects real
# values.
set -e
KIT="${XDG_CACHE_HOME:-$HOME/.cache}/cred-manual-check"
NS=cred-manual-check-protected

if [ ! -x "$KIT/cred-dev" ]; then
	echo "run setup.sh first" >&2
	exit 1
fi
# Reads only the item's attributes, so it asks for nothing.
if security find-generic-password -s cred-se -a key >/dev/null 2>&1; then
	echo "a Secure Enclave key item (service cred-se) exists already; not touching it" >&2
	exit 1
fi

"$KIT/cred-dev" ns create "$NS" -d "cred manual check (dummy values)"
"$KIT/cred-dev" set DEMO_TOKEN cred-manual-check-dummy-token -n "$NS"
"$KIT/cred-dev" set DEMO_SECOND cred-manual-check-dummy-second -n "$NS"
"$KIT/cred-dev" ns protect "$NS"
# cleanup.sh removes the key item only when this file exists.
touch "$KIT/created-key-item"

cat <<MSG

Register the MCP server with the protected value:

  claude mcp add cred-manual-check-protected -s user -e DEMO_TOKEN=cred://$NS/DEMO_TOKEN -- '$KIT/cred-dev' run -- '$KIT/mcpserver'
MSG
