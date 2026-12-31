#!/usr/bin/env bash
# PreToolUse(Bash) hook: hard-block commands the repo's rules forbid. Exit 2 = blocked,
# stderr is shown to Claude. Everything else passes untouched.
# Also copied into the cluster sessions (tests branch, ConfigMap claude-session-scripts): keep both the same.
cmd=$(jq -r '.tool_input.command // empty' 2>/dev/null)
[ -z "$cmd" ] && exit 0

if echo "$cmd" | grep -qE 'git[[:space:]]+(-C[[:space:]]+[^[:space:]]+[[:space:]]+)?push([[:space:]].*)?[[:space:]](-f|--force|--force-with-lease(=[^[:space:]]*)?|\+[^[:space:]]+)([[:space:]]|$)'; then
  echo "Blocked: never force-push unless the user explicitly asks. Use a plain 'git push'." >&2
  exit 2
fi
if echo "$cmd" | grep -qE 'git[[:space:]]+(commit|push)[[:space:]].*--no-verify'; then
  echo "Blocked: --no-verify skips the repo's pre-commit checks. Ask the user first." >&2
  exit 2
fi
if echo "$cmd" | grep -qE '(^|[;&|[:space:]])vault[[:space:]]+kv[[:space:]]+(delete|destroy|undelete|metadata[[:space:]]+delete)'; then
  echo "Blocked: Vault deletes/undeletes need explicit user approval (read wiki secrets page + scripts/vault-audit.sh first)." >&2
  exit 2
fi
# Cluster sessions only: on the laptop the owner may ask for these.
[ -n "${CLAUDE_CODE_REMOTE:-}" ] || exit 0
has() { grep -qiE -- "$1" <<<"$cmd"; }
deny() { echo "Blocked: $1" >&2; exit 2; }
keys_only='jq[[:space:]].*keys'

has '(^|[;&|[:space:]])SKIP_IDENTIFIER_SCAN=' && deny "the repo is public; fix the commit instead of skipping the identifier scan."

# The rest stops accidents that would put a secret value in the transcript. It is not a barrier against intent.
if has 'kubectl[^|;&]*[[:space:]](get|edit)[[:space:]]([^|;&]*[[:space:],])?secrets?([[:space:]/,]|$)' &&
  { has '(-o|--output)[=[:space:]]*(yaml|json|jsonpath|go-template|custom-columns)' || has 'kubectl[^|;&]*[[:space:]]edit[[:space:]]'; } &&
  ! has "$keys_only"; then
  deny "this prints secret values. Use 'kubectl describe secret <name>', '-o name', or '-o json | jq \".data|keys\"'."
fi
if has '(^|[;&|[:space:]])vault[[:space:]]+(kv[[:space:]]+get|read)[[:space:]]' &&
  ! has "$keys_only|\|[[:space:]]*vault[[:space:]]+kv[[:space:]]+(put|patch)|kubectl[^|]*create[[:space:]]+secret"; then
  deny "this prints secret values. Show names only (-format=json | jq '.data.data|keys'), or pipe straight into the command that needs it."
fi
if has 'curl' && has '/v1/kv/data/' && ! has "$keys_only|-X[[:space:]]*(POST|PUT)|[[:space:]](-d|--data[a-z-]*)[[:space:]=]"; then
  deny "this prints secret values. Pipe into jq '.data.data|keys', or run the command that needs a key through with-secret."
fi
if has 'curl[^|;&]*[[:space:]](-[a-z]*v[a-z]*|--verbose|--trace[a-z-]*)([[:space:]]|$)' &&
  has 'authorization|x-vault-token|api[-_]?key|token|[[:space:]]-u[[:space:]]'; then
  deny "curl -v prints the request headers with the key. Use -sS -w '%{http_code}'."
fi
if has "with-secret[^;&|]*--[[:space:]](([^;&|]*[[:space:]'\"])?(env|printenv)([[:space:]'\"|;>]|$)|[^;&|]*((echo|printf)[^|;&]*\\\$[^|;&]*($|[;&])|set[[:space:]]+-[a-z]*x|sh[[:space:]]+-[a-z]*x))"; then
  deny "this prints the key that with-secret hands to the command."
fi
if has '(^|[;&|[:space:]])(cat|head|tail|less|more|grep|rg|sed|awk|base64|xxd|od|strings|cp)[[:space:]][^|;&]*(\.secret-cache|session-mcp\.json|\.identifier-patterns|\.ssh/id_|\.scratch-db/|/proc/[^[:space:]]*/environ|ha-config/secrets\.yaml)'; then
  deny "that file holds secrets and would be printed. Use it without reading it out (with-secret, source, --from-env-file)."
fi
has 'gh[[:space:]]+auth[[:space:]]+(token|status[^|;&]*(--show-token|[[:space:]]-t([[:space:]]|$)))|credential[[:space:]]+fill' &&
  deny "this prints the GitHub token."
exit 0
