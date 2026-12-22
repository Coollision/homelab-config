#!/usr/bin/env bash
# Rotate the dedicated Claude SSH key: new keypair into Vault (kv/claude-session/ssh, new version), push it to all
# nodes with the setup_ssh_key role and remove the old one. Run from the repo root on a machine with a Vault login
# and the private ansible inventory. The private key only ever exists in Vault (and in a 0700 temp dir during this run).
set -euo pipefail
cd "$(dirname "$0")/.."
PATH="$PATH:/opt/homebrew/bin"
SECRET=kv/claude-session/ssh
FROM_RESTRICT="${CLAUDE_SSH_FROM:-}"   # e.g. "<lan-cidr>,<pod-cidr>"; empty keeps the restriction already in Vault
tmp="$(mktemp -d)"; chmod 700 "$tmp"; trap 'rm -rf "$tmp"' EXIT

old_line="$(vault kv get -field=authorized_keys_line "$SECRET")"
old_key="$(printf '%s' "$old_line" | grep -oE '(ssh-ed25519|ssh-rsa|ecdsa-sha2-[a-z0-9]+) [A-Za-z0-9+/=]+' | head -1)"
if [ -z "$FROM_RESTRICT" ]; then
  FROM_RESTRICT="$(printf '%s' "$old_line" | sed -n 's/^from="\([^"]*\)".*/\1/p')"
fi

ssh-keygen -q -t ed25519 -N '' -C claude-session -f "$tmp/id"
new_pub="$(cut -d' ' -f1,2 "$tmp/id.pub")"
new_line="${FROM_RESTRICT:+from=\"$FROM_RESTRICT\" }$new_pub claude-session"

# 1) push the new key everywhere and drop the old one (the inventory reads the NEW line only after the Vault write, so write first)
python3 - "$tmp/id" "$tmp/id.pub" "$new_line" <<'PY' | vault kv put -mount=kv claude-session/ssh -
import json,sys
print(json.dumps({"id_ed25519": open(sys.argv[1]).read(), "id_ed25519.pub": open(sys.argv[2]).read().strip(), "authorized_keys_line": sys.argv[3]}))
PY
(cd ansible && ansible-playbook playbooks/setup-ssh-keys.yml -e "{\"ssh_revoke_keys\": [\"$old_key\"]}")
echo "Rotated. New sessions pick the new key up from Vault; the old key is removed from every node."
