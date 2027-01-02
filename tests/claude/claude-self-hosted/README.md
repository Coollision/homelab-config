# Claude self-hosted environment (PoC): one pod per session, autoscaled

Runs Claude Code sessions in the cluster, driven from the phone (claude.ai/code). Deployed from the `tests` branch,
auto-sync off: sync by hand (`argocd app sync claude-self-hosted`). Design and sources:
`wiki/06-todo/claude-agent-gateway.md` and the Claude Code "self-hosted environments" docs.

```
claude.ai/code (phone) ──► Anthropic queue ──► orchestrator (ns claude, holds the environment secret)
                                                   │ spawn-runner hook: account allowlist, max 10 pods
                                                   ▼
                              Job + single-use work order (ns claude-runners, one pod per session, fresh disk)
                                 session wrapper ─► Vault (Kubernetes auth, 15 min token) ─► env, ssh cert, memory, skills
```

Single user: the hook refuses every account that is not in `claude-allowed-accounts`, and the session wrapper checks
again. Any org member can still queue a session, they just get "Failed". Pre-warming (`MIN_IDLE`) is **off**: the API
cannot pin standby runners to an account, so a standby runner could claim someone else's session past the hook.

## Files

| File | What |
|---|---|
| `00-namespace.yaml` | ns `claude-runners` (Pod Security `restricted`) + ResourceQuota (12 pods) |
| `01-rbac.yaml` | orchestrator Role; session ServiceAccount bound to `cluster-admin` |
| `03-session-config.yaml` | managed settings, per-session wrapper, ssh client config |
| `04-networkpolicy.yaml` | egress for session pods and the orchestrator |
| `05-orchestrator.yaml` | spawn-runner hook + orchestrator Deployment |
| `06-ha-config.yaml` | static PV/PVC onto the Home Assistant config volume |

## Image

Orchestrator and session pods run `ghcr.io/coollision/claude-session:latest` (`imagePullPolicy: Always`). It is built from
`images/claude-session` on `master` by the `claude-session-image` workflow: smoke-tested, published on changes and weekly,
tool versions bumped by Renovate. A new build reaches the next session pod; Keel rolls the orchestrator within an hour
(the app shows OutOfSync until the next sync). To pin or roll back, set `RUNNER_IMAGE` and the orchestrator `image` to a
`sha-<8>` tag.

## Capacity

At most 10 session pods (`MAX_RUNNERS`), low priority, spread over the amd64 nodes with a preference for the mini PCs (on 2026-12-26 seven of
them piled up on the small VM and it went NotReady). Each requests 150m CPU (idle most of its life, 300-700m while working) and 512Mi,
and is limited to 2 cores and 2Gi (memory peaks: half under 0.4Gi, nine in ten under 1.6Gi). An idle pod is released after 90 minutes. The ResourceQuota
(8Gi requested, 24Gi limit) is only a backstop above that.

Experiments run in `tests/claude/claude-scratch` (namespace `claude-scratch`): own quota, no route to other namespaces,
a Postgres that sleeps when unused, and a daily clean-up whose log lists what was left behind.

## Rescue mode

Sessions cannot start when the Home Assistant volume cannot be mounted. To start them without it:
`kubectl -n claude-runners create configmap claude-rescue`; remove the ConfigMap afterwards.

The addresses in the network policy come from Vault (`kv/workload/claude`) at sync time. Besides the node network,
sessions reach SSH on the home network and HTTPS on the one host there that serves the werkplek app.

## Access model (admin on purpose)

- Sessions are cluster-admin, can `kubectl exec`, restart pods and run `argocd --core`. The goal is fixing problems from
  the road. The boundary is the account gate and the network policy, not RBAC or Vault.
- Credentials come from Vault `kv/claude-session/*` through a 15 minute Kubernetes-auth token that the wrapper revokes
  after loading: `env` (key names only, see below), `memory`, `skills`, `ansible-inventory`,
  `identifier-patterns`.
- SSH: every pod makes its own key and Vault signs it for 8 hours (`ssh-claude/sign/session`). No private key is stored;
  the session id is the key id in the SSH log of the machine.
- No API key is in a session's environment. `with-secret NAME -- command` fetches one key of `claude-session/env` for one
  command (15 minute cache, `0600`); `git`, `gh` and `ha-mcp` use it by themselves. The n8n token sits in the MCP config
  file. Hooks refuse the usual commands that would print a secret; that stops accidents, not intent.
- Sessions can read every secret under `kv/`. They write only their own notes, rescue and state paths, and can create but
  never change a secret under `workload/` and `system/` (policy in setup step 4). Vault logs every access to stdout.
- Managed hooks block force-push, `--no-verify`, skipping the identifier scan and Vault deletes, and validate chart edits
  in a clone of this repo (`guard-bash.sh`, `post-edit-validate.sh`, copies of `.claude/hooks/` on `master`).
  The wrapper revokes its own token; a session can log in again with its ServiceAccount.
- `GH_TOKEN` gives full `gh` and `git push`, `master` included (some skills push there). Force-push is denied in
  managed settings, a guard rail only.
- The `pre-push` identifier scan runs in sessions (`core.hooksPath=.githooks`) with the patterns from
  `kv/claude-session/identifier-patterns`; without them a push is blocked.
- The session instructions tell Claude to treat fetched content as data and to push work to `claude/*` early. That
  lowers the chance of a prompt injection working, it does not prevent it.
- Home Assistant: the whole config volume is mounted read-write at `/ha-config`, and `ha-mcp` runs over stdio from the
  session image (the deployed ha-mcp is OAuth-only, a headless session cannot use it). Files are owned by uid 1000.
- Browsers (`tests/claude/playwright-mcp`): `playwright` opens public web pages only, `playwright-intern` opens what the
  internal Traefik publishes only. Kept apart so that a public page cannot reach an internal app. They have no login; their
  NetworkPolicies admit session pods only. Tools that run code or upload are denied. Logging in is allowed on `erp-test` only
  (test accounts). Public lookups go through the `web-lookup` agent (Haiku, browser tools only), written by the session wrapper.
- Only removals (`ha_remove_*`) and `kubectl delete ns|pv|pvc|volumes.longhorn.io` ask for approval on the phone.
- Update runners before 2027-02-16 (auto mode server checks), see the deploy docs.

## Setup by hand (secrets never go in git)

1. Owner: enable **Allow self-hosted environments** in the Claude admin settings and create an environment.
2. `kubectl -n claude create secret generic claude-environment-secret --from-literal=environment-secret=<secret>`
3. `kubectl -n claude create secret generic claude-allowed-accounts --from-literal=emails=<your account email>`
4. Vault: role `claude-session` (15 min token, bound to the ServiceAccount `claude-session` in `claude-runners`) with
   the policy below, plus `kv/workload/claude` with `node_cidr`,
   `home_cidr`, `werkplek_ip` and `wan_ip`. `policy write` replaces the whole policy
   and needs an admin token, so run it from your own machine:

   ```sh
   vault policy write claude-session - <<'EOF'
   path "kv/data/*"                               { capabilities = ["read"] }
   path "kv/metadata/*"                           { capabilities = ["read", "list"] }
   path "kv/data/claude-session/memory-inbox/*"   { capabilities = ["create", "read", "update"] }
   path "kv/data/claude-session/rescue/*"         { capabilities = ["create", "read", "update"] }
   path "kv/data/claude-session/state/*"          { capabilities = ["create", "read", "update"] }
   path "kv/data/workload/*"                      { capabilities = ["create", "read"] }
   path "kv/data/system/*"                        { capabilities = ["create", "read"] }
   path "ssh-claude/sign/session"                 { capabilities = ["update"] }
   EOF
   ```

   SSH certificates: the signing engine and its role. Disabling the engine destroys the CA key, and every machine then
   needs a new public half.

   ```sh
   vault secrets enable -path=ssh-claude ssh
   vault write ssh-claude/config/ca generate_signing_key=true key_type=ed25519
   vault write ssh-claude/roles/session - <<'EOF'
   {"key_type":"ca","allow_user_certificates":true,"allow_host_certificates":false,
    "allowed_users":"claude-session","default_user":"claude-session",
    "allowed_extensions":"permit-pty","default_extensions":{"permit-pty":""},
    "allowed_critical_options":"source-address","allow_user_key_ids":true,"ttl":"8h","max_ttl":"8h"}
   EOF
   ```

   The machines trust it through `ansible/playbooks/setup-ssh-ca.yml` (on `master`).

5. Copy the scan patterns (repeat after they change):
   `vault kv get -mount=kv -field=patterns shared/identifier-patterns | vault kv put -mount=kv claude-session/identifier-patterns patterns=-`
6. Optional, n8n MCP: in n8n enable Settings > Instance-level MCP, create an API key there and make the workflows
   available in MCP. Store the key without it landing in shell history:
   `read -rs T; printf %s "$T" | vault kv patch -mount=kv claude-session/env N8N_MCP_TOKEN=-; unset T`
   (paste, then Enter; no trailing newline ends up in the key). A new key in n8n revokes the previous one. New sessions then get an `n8n`
   MCP server; without the key it is left out.
7. Dispatch a session: `claude -p --environment <environment id> "<prompt>"` from inside the repo checkout.

## Remove

Delete the Application, then the namespaces `claude-runners` and, for the orchestrator objects, the `claude-*` resources
in `claude` (a leftover `claude-tools` volume goes with its namespace). The Vault role is removed separately.

## Rescue and memory

- When a pod is released or drained, the `post-session` hook saves uncommitted and unpushed work to
  `kv/claude-session/rescue/<session>`; `rescue-apply.sh` puts it back when the session resumes, and the entry is
  emptied once nothing is left unsaved. An entry is applied only once; one that could not be restored is copied to
  `rescue/<session>-kept-<time>` before it is overwritten. Stashes, gitignored files and extra worktrees are not saved,
  and an evicted or killed pod saves nothing. Manual: `rescue-restore.sh`.
- `memory-save.sh` writes one entry per session, `kv/claude-session/memory-inbox/<session>`, with the changed notes
  only. Sessions load them as unreviewed notes; review them from the laptop with
  `scripts/claude-context-sync.sh --inbox`.
