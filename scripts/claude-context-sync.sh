#!/usr/bin/env bash
# Publish the local Claude context to Vault so cloud/self-hosted sessions start with the same memory and
# project-local skills as this machine (the session wrapper unpacks them at session start).
#   kv/claude-session/memory  <- auto-memory of this project   (MEMORY.md + topic files)
#   kv/claude-session/skills  <- git-ignored project skills     (.claude/skills/<name>/)
#   kv/claude-session/ansible-inventory <- private ansible/inventory (without the Vault lookup for the Claude SSH key)
# One-way (local -> Vault). Re-run after memory or those skills change. Needs the vault CLI and a login.
set -euo pipefail
cd "$(dirname "$0")/.."
PATH="$PATH:/opt/homebrew/bin"
root="$(pwd)"
cfg="${CLAUDE_CONFIG_DIR:-$HOME/.claude}"
slug="$(printf '%s' "$root" | sed 's#[/_.]#-#g')"
mem="${CLAUDE_MEMORY_DIR:-$cfg/projects/$slug/memory}"
[ -d "$mem" ] || { echo "memory dir not found: $mem (set CLAUDE_MEMORY_DIR)" >&2; exit 1; }

# --inbox: show what cloud sessions wrote (kv/claude-session/memory-inbox) compared with the local, reviewed memory.
# Nothing is changed: copy over what you accept, then run this script without arguments to publish it.
if [ "${1:-}" = --inbox ]; then
  out="$(mktemp -d "${TMPDIR:-/tmp}/claude-inbox.XXXXXX")"
  vault kv get -mount=kv -field=tgz_b64 claude-session/memory-inbox | base64 -d | tar -xzf - -C "$out"
  diff -ru "$mem" "$out" || true
  echo "inbox unpacked in $out (local memory: $mem)"
  exit 0
fi

tmp="$(mktemp -d)"; trap 'rm -rf "$tmp"' EXIT
tar -C "$mem" -czf "$tmp/memory.tgz" .

# only skills that git ignores (the tracked ones already come with the repo clone)
ignored=()
for d in .claude/skills/*/; do
  d="${d%/}"; git check-ignore -q "$d/" 2>/dev/null && ignored+=("$(basename "$d")")
done
if [ "${#ignored[@]}" -gt 0 ]; then tar -C .claude/skills -czf "$tmp/skills.tgz" "${ignored[@]}"; else : > "$tmp/skills.tgz"; fi

# private ansible inventory, so a session can run the playbooks (the pod has no vault CLI: drop the lookup block)
if [ -d ansible/inventory ]; then
  cp -R ansible/inventory "$tmp/inventory"
  python3 - "$tmp/inventory/group_vars/nodes.yml" <<'PY'
import re,sys
p=sys.argv[1]; t=open(p).read()
t=re.sub(r'\n# Dedicated Claude session key.*\Z','\n',t,flags=re.S)
open(p,'w').write(t)
PY
  tar -C "$tmp" -czf "$tmp/inventory.tgz" inventory
fi

put() { # name file
  python3 - "$1" "$2" <<'PY' | vault kv put -mount=kv "claude-session/$1" - >/dev/null
import base64,json,sys
print(json.dumps({"tgz_b64": base64.b64encode(open(sys.argv[2],'rb').read()).decode()}))
PY
  echo "kv/claude-session/$1: $(wc -c < "$2") bytes"
}
put memory "$tmp/memory.tgz"
[ -s "$tmp/skills.tgz" ] && { put skills "$tmp/skills.tgz"; echo "skills: ${ignored[*]}"; }
[ -s "$tmp/inventory.tgz" ] && put ansible-inventory "$tmp/inventory.tgz"
