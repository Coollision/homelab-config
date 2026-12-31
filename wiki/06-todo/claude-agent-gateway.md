# TODO: Claude agent gateway and remote sessions {#claude-agent-gateway}

[← Back to Home](../Home.md) · Related: [Voice](../02-smarthome/voice.md) · [Home Assistant](../02-smarthome/home-assistant.md) · [Windmill pilot](windmill-pilot.md)

> **Status (2026-12-22): a self-hosted environment PoC is running** from the `tests` branch, see
> [Self-hosted environment](#self-hosted). It covers the main use case (drive Claude Code sessions in the cluster from
> the phone) and replaces the planned Remote Control pod (`claude-remote`). The **small gateway** (a Home Assistant
> chat agent plus text clean-up for n8n) is still planned, nothing deployed. The sections after the PoC keep the
> design decisions of 2026-11-22; where they differ from the PoC, the PoC is what runs.

## Self-hosted environment (PoC) {#self-hosted}

claude.ai/code sessions that run on our own cluster: one Job and pod per session, fresh disk. Manifests and setup steps
are on the `tests` branch in `tests/claude/claude-self-hosted/` (README there). ArgoCD app `claude-self-hosted`,
auto-sync off.

| Part | What runs |
|---|---|
| Orchestrator | Deployment in namespace `claude`; holds the environment secret; the spawn hook creates a Job in `claude-runners` (max 10 sessions at 512Mi requested and 2Gi limit each, 8 hour deadline, low priority, kept off the DNS node when possible). Creating ConfigMap `claude-rescue` in `claude-runners` starts sessions without the Home Assistant volume |
| Account gate | Allowlist in the Secret `claude-allowed-accounts`, checked by the spawn hook and again by the session wrapper. Other org members can queue a session, it fails |
| Access | **Admin on purpose** (replaces the "no cluster credentials" rule in [Common rules](#common)): the session ServiceAccount is bound to `cluster-admin`, plus `argocd --core`, ansible and SSH with a dedicated key |
| Vault | Kubernetes auth, role `claude-session`, read and write on `kv/*` without delete or destroy (command in the README on the `tests` branch), token revoked after loading. Paths: `env` (API keys, `GH_TOKEN`, `HA_TOKEN`; only the names are loaded, `with-secret` fetches a value for one command), `ssh`, `memory` (reviewed notes), `memory-inbox` (sessions save notes back, one entry per session, loaded as unreviewed), `skills`, `ansible-inventory`, optional `k8s-mcp`. `kv/workload/claude` holds the node CIDR and WAN IP for the NetworkPolicy |
| GitHub | `GH_TOKEN` gives full `gh` and `git push` (replaces the separate push identity in [Pushing changes](#remote-push)). Pushing to `master` is intended (skills such as `/promote-test-app` do it); only the allowlisted account can start a session. Force-push is denied in managed settings, a guard rail only |
| Home Assistant | The live config volume is mounted read-write at `/ha-config` (replaces "never mount" in [Parked](#parked)), and `ha-mcp` runs over stdio inside the session pod |
| Permissions | Managed settings from a ConfigMap; removals in Home Assistant and `kubectl delete` of namespaces, PVs, PVCs and Longhorn volumes ask on the phone. Prefix rules like these are guard rails, not a security boundary |
| Deadline | Update the runners before 2027-02-16 (auto mode server checks) |
| Image | `ghcr.io/coollision/claude-session` for the session and orchestrator pods, built from `images/claude-session/` on `master` (on changes and weekly), published only after a smoke test. Renovate automerges minor and patch bumps of its tool versions. Pods use `latest` with `imagePullPolicy: Always` |
| Memory inbox | `scripts/claude-context-sync.sh --inbox` diffs what cloud sessions wrote (`kv/claude-session/memory-inbox`) against the local reviewed memory, changing nothing. Once a tidied entry (`memory-inbox/_tidy`) exists, only that and newer entries are shown and loaded into sessions (`--inbox --all` shows everything) |

Open for the PoC:

- [x] **Leftovers of the first `claude-remote` experiment** in namespace `claude`: removed 2026-12-22.
- [ ] **Security review follow-ups:** decided 2026-12-31 and laid out in phases in
      [Claude cluster sessions, hardening](claude-sessions-hardening.md). Then decide to keep it and promote with
      `/promote-test-app`.

## Goal and terms {#goal}

Use the already-paid Team seat for personal automation at a low rate: a few calls an hour from the gateway, and
interactive sessions on the phone through Remote Control.

**Terms (reviewed 2026-11-20, [Anthropic legal & compliance](https://code.claude.com/docs/en/legal-and-compliance)):**

- **Gateway:** the policy says Agent SDK developers should use API-key auth and does not allow intermediating
  Claude.ai credentials, and it may be enforced without notice. A FastAPI service in front of the SDK serving HA, n8n
  and other clients is the programmatic use that policy points at. Treat it as a risk taken knowingly, not as
  allowed. **Decision (2026-12-09): subscription only, no API key; the owner accepts that
  enforcement may stop the gateway without notice.** The Baby Buddy n8n flow uses an Anthropic API credential today
  and keeps working as is until it is migrated ([Baby Buddy](#babybuddy)).
- **Remote Control:** the unmodified `claude` binary used as documented, so a smaller question. A headless 24/7 pod
  with a login created on a laptop is less clear than an interactive terminal, so not risk-free either. There is
  **no API-key fallback**: Remote Control rejects API keys.
- **Seat:** the repo owner is the Team Owner (confirmed 2026-11-22), so no third-party approval is needed. The traffic
  and transcripts still sit under the org's commercial terms and retention (what an admin can see is
  *unconfirmed*), and the automation shares the seat's usage limits with your own Claude Code work.

## Requirements and coverage {#requirements}

| Requirement | Covered by | State |
|---|---|---|
| 1. A Claude endpoint that Home Assistant, the Baby Buddy n8n flow and later clients can call | `claude-gateway` profiles `ha-chat`, `extract`, `transcript-cleanup` | HA chat is plausible; HA tool passthrough is an unproven experiment; Baby Buddy needs the `extract` profile and a flow change |
| 2. Manage the homelab and Home Assistant with chat commands from the phone (checks, fixes, improvements) | `claude-remote` plus read-only live access ([below](#remote-live-access)) plus GitOps pull requests | Repo edits and PRs from the start; live reads of cluster, logs and HA through read-only MCP servers; every change to live state goes through git, never through a write credential |

## Phases {#phases}

| | v1: testing | v2: production |
|---|---|---|
| Where | `tests/claude/claude-remote` and `tests/claude/claude-gateway`, deployed from the `tests` branch (see `tests/README.md`) | Promoted to `workload/claude/` with the documented ownerReference handover (`/promote-test-app`) |
| Image | Stock Python image, dependencies installed at start into a per-architecture venv on the PVC | Small image built in CI (same path as the storage operator), multi-arch, no runtime install |
| Start/stop | CronJob scale plus manual `kubectl scale` | Go operator, see [Phase 2](#phase-2-operator) |
| Review gate | Use it for a few weeks first | Start v2 once v1 has proven itself |

**Namespace: a new dedicated `claude` namespace** (decided 2026-11-22, for maximum separation: its own NetworkPolicy
scope, quotas, secrets and RBAC, away from `smarthome`). The `tests` ApplicationSet derives the namespace from the
second path segment and sets `CreateNamespace=true`, so `tests/claude/<app>` creates it, and both AppProjects allow
any destination. HA and n8n call the gateway across namespaces through its Service name; the namespace's egress
policy only restricts what the claude pods themselves reach. Vault paths follow the repo-dir convention, which does not define `tests/`: use
`workload/claude/...` from the start so promotion needs no copy and no delete. A pushed `tests` branch on a public
repo is public too.

**The `tests` branch is stale.** On 2026-11-22 `origin/tests` is 134 commits behind `master` (last commit 2026-11-03)
and its `shared-lib` has no `automountServiceAccountToken` (verified), so the "no service-account token" rule below
would silently not apply. First v1 step: merge `master` into `tests` (a merge, never a force-push) and keep `tests`
tracking master's `lib/` for as long as v1 runs.

## Common rules for both pods {#common}

| Topic | Decision |
|---|---|
| Egress | NetworkPolicy (flannel/kube-router cannot match hostnames, so `ipBlock` only): allow the public internet with `0.0.0.0/0` **except RFC1918, the pod and service CIDRs, the node network and the home WAN IP** (the WAN IP is public, and the NAS forwards 443/5001/6690 on purpose, so hairpin NAT would otherwise reach it; take the value from Vault with the `<secret:...>` placeholder). **DNS is a separate peer**: `namespaceSelector` for `kube-system` plus `podSelector` `k8s-app: kube-dns`, UDP and TCP 53 (an `ipBlock` on the kube-dns Service IP never matches, the destination is already rewritten). The existing `cert-push` policy is the opposite pattern (a /32 allowlist with no DNS rule), so it is only a syntax example. This stops reaching the LAN and cluster services; it does **not** stop sending a token to a public host. A hostname allowlist (egress proxy or Cilium) is a v2 option. |
| Ingress | The gateway gets an ingress policy admitting only the HA and n8n namespaces (otherwise any pod in the cluster can call it and only the bearer keys protect it). The remote pod has no Service. Use the shared-lib `networkPolicy` block (it adds the kube-dns peer by default; `workload/arr-stack/slskd` already uses it) and name the caller namespaces explicitly. |
| Cluster access | The pod itself stays tokenless (`automountServiceAccountToken: false`, also the shared-lib default; verify it on the `tests` branch), no kubeconfig; live reads go through read-only MCP servers, see [Live read-only access](#remote-live-access). Non-root, read-only root filesystem if the CLI tolerates it (untested: `HOME` and `CLAUDE_CONFIG_DIR` on the PVC, `/tmp` emptyDir). Both `HOME` and `CLAUDE_CONFIG_DIR` set; where `~/.claude.json` lands relative to `CLAUDE_CONFIG_DIR` is *unverified*, so check isolation. |
| Strategy | `Recreate` (RWO PVC; one replica; the in-process locks assume one process). |
| Memory | The docs suggest about 1 GiB per agent (*unverified*). The tightest node has about 6Gi **total**, much less free. Starting guess, to be measured in v1: gateway request 256Mi, limit about 2.5Gi with two slots (Python plus two CLI processes); remote pod limit about 2Gi with `--capacity 1` (the CLI plus helm and git children); anti-affinity away from the tightest node until measured. |
| Tools in the pod | Each pod is on the stock Python image with runtime installs (pinned, per architecture, on the PVC): the `claude` CLI (SDK wheel or its installer) in both; in the remote pod also `git`, `helm`, `yamllint` and `yq` for the allowlisted checks. Without these the first phone session cannot run any allowlisted command, so list the exact versions in the values. |
| Backups | Longhorn backups of the PVCs will contain the credential file; keep that in mind for the backup target. |
| Transcripts and worktrees | One-shot gateway calls and phone sessions leave transcripts on the PVC; phone sessions (remote pod only, the gateway has no git) also leave git worktrees. Set a transcript cleanup period and prune worktrees. |

## Remote sessions: `claude-remote` {#remote-sessions}

> **Superseded by the [self-hosted environment](#self-hosted)** (2026-12-22): no pod holds a claude.ai login. Kept for
> the reasoning.

Full Claude Code sessions that run **in the cluster**, driven from the Claude mobile app or claude.ai/code. Researched
2026-11-22 from the [Remote Control docs](https://code.claude.com/docs/en/remote-control); items marked *unconfirmed*
were not in the docs. It is Anthropic's own `claude remote-control` (server mode) in its own Deployment; the gateway
code is not involved.

| Topic | Decision / finding |
|---|---|
| Auth | Needs a full claude.ai `/login` credential (`.credentials.json` under `CLAUDE_CONFIG_DIR`). `setup-token` tokens, API keys, Bedrock/Vertex and a custom `ANTHROPIC_BASE_URL` all fail. Unset those variables in this pod. |
| Credential source | **Vault seeds once, the PVC is authoritative.** An init step copies the Vault credential onto the PVC only if no credentials file exists, and never overwrites it (the CLI rewrites the file on refresh, and re-seeding a stale copy could log the pod out; rotation behaviour *unconfirmed*). Recovery after PVC loss or expiry is a fresh `/login` on the laptop and a new Vault value. |
| Expiry | A `/login` has an end date (`claude auth status --text`, `Sign-in ends:`); Remote Control disconnects after it passes. Total length and silent refresh are *unconfirmed*. The end date is not secret: when you log in, put it as an epoch in the app's values and render a `PrometheusRule` from it (for example `time() > <end_epoch> - 14*86400`). Prometheus cannot read Vault and nothing else in the repo moves a Vault value into a metric, so do not store the date only in Vault. Nothing needs to exec into the pod. |
| Admin | The Owner (you) must enable Remote Control in the Claude Code admin settings (off by default). Not available under Zero Data Retention. Leave Trusted Devices off (probably blocks a headless pod, *unconfirmed*). |
| Command | `claude remote-control --spawn worktree --capacity 1 --settings <file>` from a stable working directory (own clone of the repo on the PVC). Each phone session gets its own worktree. |
| First start | The trust prompt and "Enable Remote Control?" need a terminal (without a TTY it exits with `Workspace not trusted`). One `kubectl exec -it` after the first deploy. **This gates the CronJob design:** if the accepted state does not survive a restart, every scheduled start (and every start after PVC loss) needs a terminal. Test it first; the fallback is an init step that pre-seeds the accepted-trust flag in `.claude.json` (*unverified* that it works for this prompt). |
| Supervision | After about 10 minutes without network the process exits (docs), so rely on the Kubernetes restart. Sessions can be resumed for about 4 hours after a stop (docs), only if config dir and workspace are on the PVC. A longer stop ends the sessions, but the repo clone and uncommitted work survive. A crashed session is revived by sending it a message. |
| Start/stop (v1) | **No Sablier** (no inbound HTTP to wake on, and the process must stay connected). A CronJob scales the Deployment on a schedule through a ServiceAccount that can only scale that one Deployment; ad-hoc start/stop is `kubectl scale`. ArgoCD must ignore `/spec/replicas` for this app. `set-tests.yaml` has no generated region and the generator only scans `workload/` and `system/`, so add a hand-written `ignoreDifferences` entry for this Deployment in `applications/set-tests.yaml` on `master` (that file affects the whole cluster: show the diff first); on promotion, move it to `applications/set-workloads.yaml` **outside** the autogen markers, like the existing `kubernetes-mcp-server` entry. shared-lib renders `replicas: {{ .Values.replicaCount \| default "1" }}`, so `replicaCount: 0` renders 1: git can never hold "stopped", the CronJob and `kubectl scale` own it. |
| Network | Outbound HTTPS only, no Service or ingress. Hosts the CLI needs: `api.anthropic.com`, `claude.ai`, `platform.claude.com` (and `claude.com` for login) on 443. They are all public, so the common egress policy already allows them; the list is recorded for a later hostname allowlist. The streaming channel's host is *unconfirmed*; note it from a test session. Do not set `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC` (disables Remote Control). Set `ENABLE_CLAUDEAI_MCP_SERVERS=false`. |
| Permissions | **Prompts go to the phone.** Default permission mode with a tight allowlist in **managed settings** (`/etc/claude-code/managed-settings.json` from a read-only ConfigMap; path and precedence confirmed in the docs 2026-12-09, but server-managed settings from the claude.ai console can take precedence: check with `claude doctor` in the pod), not in a file the agent can write: user settings under `CLAUDE_CONFIG_DIR` live on the PVC, so also deny edits to `$CLAUDE_CONFIG_DIR/**`. The rules: allow read-only commands (git status/diff/log, grep, `helm template`, the validate script run from a read-only copy), deny edits to `.claude/**` and to git config, `disableBypassPermissionsMode: "disable"`, no cluster credentials. No `denyInsteadOfPrompting` (it would turn phone approvals into silent denials; existence *unverified*). Sandbox mode inside a pod is untested (bubblewrap needs user namespaces): test it in v1 before relying on it. |
| Data | Files and commands stay in the pod; the session transcript is stored by Anthropic while connected. |

### Live read-only access {#remote-live-access}

Added 2026-12-09. Without this the pod can only edit the repo and open pull requests, so "checks and fixes of live
state" (what runs from the laptop today) would not work. Design: the pod stays **tokenless** and reaches read-only
MCP servers over HTTP. Fixes stay GitOps-only: a PR from `claude/**`, merged by hand, applied by ArgoCD.

| Topic | Decision |
|---|---|
| Cluster reads | A **second** kubernetes-mcp-server in the `claude` namespace. Not the existing one: that is bound to cluster-admin and protected only by Traefik basic auth, and it scales to zero with Sablier. The new one is always on (a ClusterIP caller never wakes Sablier), ClusterIP only, its ServiceAccount bound to the built-in `view` ClusterRole (the chart's `rbac.extraClusterRoleBindings` with an external roleRef; no secrets, no exec, but it does include configmaps and pod logs), config `read_only = true` and `disable_destructive = true` (upstream keys, *verify against the pinned version*). |
| Existing cluster-admin instance | Its ClusterIP has no auth; since 2026-12-24 a NetworkPolicy allows only the internal Traefik to reach the pod. Still never allow egress from `claude` towards it. |
| Loki | `scripts/loki-logs.sh` reaches the Loki Service in `monitoring` (port 3100, tenant header, no auth), and direct access also allows **push**. Options: Grafana MCP with a Viewer service account, a small GET-only proxy, or accept the push risk. Decide in v1; logs can contain secrets. |
| Home Assistant | HA runs in-cluster. ha-mcp is not OAuth-only by nature: the existing instance *chooses* the OAuth variant and is Sablier-scaled. Add a **second ha-mcp instance**: always on, ClusterIP only, its own pod (so the token is not in the agent's environment), a static long-lived token of a **non-admin HA user**. A non-admin user does **not** make it read-only (it can still call services on every entity, locks and alarm included), so read-only comes from managed rules: allow only the get, search and list tools; deny `ha_call_service`, `ha_bulk_control`, `ha_config_set_*`, `ha_config_remove_*`, `ha_set_*`, `ha_remove_*`, `ha_restart`, `ha_manage_*`. The static-HTTP start command of ha-mcp is *unverified*: check the image. Writes are a later, deliberate step. |
| MCP config in the pod | `/etc/claude-code/managed-mcp.json` from a read-only ConfigMap (no approval prompt, unlike a project `.mcp.json`), plus `allowManagedMcpServersOnly: true` with `allowedMcpServers`, and `disableClaudeAiConnectors: true`. Permission rules match `mcp__<server>__<tool>` and `mcp__<server>__*`; globs only work after the literal server prefix, so prefer explicit allowed tool names over a deny list. |
| Network | The common egress policy blocks RFC1918 and the pod and service CIDRs, so each target needs a narrow allow peer (ports are container ports, after DNAT): the read-only k8s MCP pod (8080), the second ha-mcp pod (8086), the Loki pod or the Grafana MCP pod (3100 for Loki; labels `app.kubernetes.io/name=loki`, `component=single-binary`). Each MCP server gets an ingress policy admitting only the `claude-remote` pod. |

### Pushing changes {#remote-push}

Decision: the pod gets a fine-grained token on the **public repo**, so pushes publish immediately. That is a chosen
trade-off, and these guards are required:

- **Separate push identity.** A fine-grained token acts as the user who created it and cannot be limited to branches,
  so a token created by the repo owner would inherit the owner's ruleset bypass and could push to `master`. Pushes come
  from a **separate identity**: a machine-user collaborator with Write access, or a GitHub App with `contents: write`
  and no `workflows`. Do not use a deploy key (it is not held back by the workflows restriction, *unverified*).
- **Ruleset:** limits that identity to `claude/**`, and it must not be able to create the `renovate/master-*`
  branches that `renovate-window.yml` auto-merges. The bypass list is the admin role only. Which bypass actors a
  user-owned repo's rulesets support is *unverified*: check before relying on it.
- **Workflows:** `helm-validate.yml` runs on every pushed branch and executes `scripts/gen-scale-to-zero-ignores.sh`
  and `scripts/mosquitto-clients-lint.sh` from the pushed commit, so the bot can run code in Actions without touching a
  workflow file. Impact is low (read-only token, no secrets used there); keep it that way.
- **Blocking identifier scan before every push: `scripts/identifier-scan.sh`** (written and committed 2026-11-22 as a laptop `pre-push` hook, 0176ac1a; before that the rule was held only by `CLAUDE.md` and by you reading diffs, since
  `.githooks/pre-commit` is just the wiki-sync hook and `.pre-commit-config.yaml` has no identifier check). It contains
  no patterns: it reads them from Vault (`kv/shared/identifier-patterns`, cached outside the repo), then a gitignored
  extras file, and `IDENTIFIER_PATTERNS_FILE` overrides everything; with no patterns it fails closed. It runs as a
  `pre-push` hook, masks matches in its output, and `SKIP_IDENTIFIER_SCAN=1`, `CI` and `--no-verify` skip it. **Pod
  wiring:** the pod has no Vault token, so mount the pattern list as a read-only Secret and set
  `IDENTIFIER_PATTERNS_FILE` to it; mount the script and the hook as a read-only ConfigMap with `core.hooksPath`
  pointing there (outside the agent-writable clone); never set `CI` in the pod. Tracked in the open questions.
- **It is a guard rail, not a wall:** the agent has Bash and can read the token, and the scan can be skipped with an
  environment variable or `--no-verify`, so a determined or steered session can bypass it. The phone approval of each
  push stays. Bash patterns like `git push` are not a control either (trivially bypassed). The real controls are the
  separate identity and the ruleset; the scan catches mistakes, not attacks.
- Never run the repo's validation or commit tooling from the writable clone: `scripts/validate-charts.sh` and any
  hook config can be edited by the agent, so run copies from a read-only path.

## Gateway: `claude-gateway` (v1, testing) {#gateway}

A deliberately small FastAPI service in front of the Claude Agent SDK (the `claude` CLI underneath). Following the
whisper bridge idea (script in a ConfigMap), but on the stock Python image the **dependencies are not already
present**: v1 installs them at start into a per-architecture venv on the PVC from a hash-pinned requirements file
(Renovate needs a regex manager for it; `DISABLE_AUTOUPDATER=1`). Expect a slow first start and a 157 MB+ download
after PVC loss; only `claude-agent-sdk` 0.2.186 on macOS arm64 was tried, not Linux (glibc only, so no Alpine). v2
replaces this with a built image.

The off-the-shelf `RichardAtCT/claude-code-openai-wrapper` was rejected (README read 2026-11-20): images become text
placeholders, no files or MCP, no published image, in-memory sessions for one hour, no per-path restrictions.

| Topic | v1 decision |
|---|---|
| Availability | **Always on, ClusterIP only, no scaleToZero, no ingress.** Sablier wakes only through the Traefik plugin, so a ClusterIP caller would hit a sleeping pod and never wake it, and voice cannot take a cold start. One pod serves all profiles. |
| Auth to Claude | `claude setup-token` on a laptop (inference-only, one year per the docs, works on Team; no claude.ai connectors), in Vault, passed as `CLAUDE_CODE_OAUTH_TOKEN`. Put the creation date as an epoch in the values and alert (`PrometheusRule`) 30 days **before** it reaches one year; when it expires every profile fails at once. A different credential from the remote pod's login, never shared. |
| Endpoints | `POST /p/<profile>/v1/chat/completions` and `GET /p/<profile>/v1/models` only. `response_format` (`json_schema`) is mapped to the SDK's structured output (`output_format`) for the `extract` profile. No Anthropic-style endpoint, no `/files`, no session API (see [Parked](#parked)). |
| Gate | URL path selects a **profile**; unknown profile = 404. Each profile has its own bearer key from Vault (held as hashes); a profile with no key refuses all requests. A request may only narrow a profile (lower `max_turns`, fewer tools, model from the profile's allowlist), with the explicit exception of HA's `tools` in passthrough mode. |
| Isolation | No profile in v1 has `Read` or `Bash`, so no profile can read another's keys from the process environment. Pass the CLI a minimal explicit environment anyway. If a profile with file tools is ever added, deny `Read` on `/proc/**` and anything outside its working directory. One config dir per profile. |
| Sessions | One-shot per request. HA resends its history each turn, so there is no CLI session to resume. (Named sessions are parked.) |
| Streaming | HA's integrations send `stream: true` with `stream_options.include_usage`. v1 sends the whole answer in one SSE delta but as a complete stream: `tool_calls` deltas with an `index`, a `finish_reason` chunk, a usage chunk, `[DONE]`, and keepalive comments during the multi-second run. |
| Concurrency | 2 slots (raised from 1 on 2026-12-09; confirm against measured memory) and a per-profile timeout (at least 240 s for `extract`). One slot is reserved for `ha-chat` so voice never waits behind an extract run. Still one process, so the in-process locks hold; the usage counter must be async-safe, and two CLIs must not share one config dir (`.claude.json` write races, *unverified*), so one config dir per running slot. |
| Quota | No API is known to report the seat's remaining limit (*unconfirmed*; the SDK may surface rate-limit events). Count `ResultMessage.usage` per profile and cap per day as a rough guard; the seat's windows are 5-hour and weekly, so a daily count is only approximate. |

```yaml
profiles:
  ha-chat:             # Home Assistant conversation agent
    tools: []
    tool_passthrough: true   # profile *allows* it; it only happens when the request carries `tools` (chat-only otherwise)
    model: <model>
    key_env: KEY_HA_CHAT
  transcript-cleanup:  # whisper text in, notes / punctuation / action items out
    tools: []
    model: <model>
    key_env: KEY_CLEANUP
  extract:             # Baby Buddy: text + schema in, JSON out (see Baby Buddy below)
    tools: []
    structured_output: true  # maps the request's response_format json_schema to the SDK output_format
    timeout: 240
    model: <model>
    key_env: KEY_EXTRACT
```

Custom keys such as `profiles` or an expiry epoch must live under `config`/`configMaps` (or `allowUnknownValues: true`),
because the shared-lib values guard (commit 4aa986e9) fails on unknown keys.

### Home Assistant voice and tool passthrough (experiment) {#home-assistant}

HA's conversation agent sends text and, for device control, its own function definitions as `tools`, and HA executes
the calls. **Integration (checked 2026-11-20):** core `openai_conversation` uses the Responses API and only works with
the official endpoint, so it is out. The HACS integrations
[`extended_openai_conversation`](https://github.com/jekalmin/extended_openai_conversation) and
[`hass_local_openai_llm`](https://github.com/skye-harris/hass_local_openai_llm) take a custom base URL and use chat
completions with tools, so only `/v1/chat/completions` and a complete stream are needed.

- **Chat only** (no `tools` in the request): plain answers; HA's local intents still handle "turn on the light".
- **Tool-call passthrough (shipped in v1 as an experiment, default off per request).** The earlier "capture the first
  tool call and abort" idea does not work: it leaves an unanswered `tool_use`, drops multi-device commands, and HA's
  history cannot continue a CLI session. Corrected design: **stateless per HA turn**; render HA's history and tools
  into a fresh run, collect **all** `tool_use` blocks of the turn, return them as OpenAI `tool_calls`, and let HA run
  them and send the results next turn. Local measurement of the plain prompt-emulation variant on Haiku: 3 turns,
  14.4 s, about 26k cache-creation tokens, and no calls returned, so v1 is a measurement exercise first.
- **Safety:** entity names and calendar text reach the prompt, so injected text could produce actions. Expose to this
  agent only an allowlist of entities that excludes locks, garage, alarm and other security domains.
- **Voice latency:** every call spawns an agent loop, so expect seconds; keep `max_turns` low and measure against the
  [voice benchmark](../02-smarthome/voice-benchmark.md).

## Baby Buddy flow and the `extract` profile {#babybuddy}

**Today** (read-only look at the n8n workflow, 2026-12-09): the Denderkind-to-Baby-Buddy flow calls the Anthropic
Messages API directly with an API credential. It sends the report PDF as a base64 `document` block, asks for JSON with
`output_config.format: json_schema` (Sonnet, 240 s timeout), and a Code node parses `content[].text`. The contract is
a client-supplied Dutch prompt plus a schema with required fields `date`, `departure`, `changes`, `sleep`, `feedings`,
`solids`, `other`, `pedagogie`, `summary`, `knowledgeSuggestion`.

**Migration to the gateway:**

- The `extract` profile takes the prompt and schema from the request (`response_format`), runs with no tools, and
  returns the JSON string as the message content. The SDK side is `output_format` and `ResultMessage.structured_output`;
  how `tools: []` and a low `max_turns` interact with the injected structured-output tool is *unverified*: test it.
- Input is text: files and PDFs are parked, so n8n must extract the PDF text first (today it only base64-encodes the
  file). Text may be worse than native PDF reading: validate on past reports before switching.
- The n8n parser changes from `content[].text` to `choices[0].message.content`.
- Until the migration is validated the flow keeps its API credential.

## Speech-to-text {#stt}

Not possible through the subscription: Claude does not accept audio input and the apps' mic button is client-side
dictation. STT stays on `whisper-cpp` (see [Voice](../02-smarthome/voice.md)); Claude only post-processes the text
(the `transcript-cleanup` profile).

## Phase 2: operator and single credential source {#phase-2-operator}

Planned for **v2**, expected to follow quickly if v1 works. It replaces the v1 CronJob and hand-written Deployments.
Same pattern as the Go storage operator. Review this design before building (contradictions the 2026-11-22 review
found are already fixed below).

| Topic | Design |
|---|---|
| Component | Small Go operator, own namespace, RBAC limited to Deployments, PVCs, Secrets, NetworkPolicies and CRs in its target namespace. **No `pods/exec`.** |
| CRD | `ClaudeAgent`: `spec.kind` (`remote` or `gateway`), credential reference, workspace and PVC size, settings file, limits, `spec.schedule`, `spec.override` (`state` plus `until`). Actual state is written to `status`, never into `spec`. |
| Start and stop | Schedule windows are handled in the operator. A manual start or stop is an `override` with an expiry, which wins over the schedule until it expires, so a 10:00 stop inside a 07:00 to 23:00 window is not undone. Stopping keeps the PVC. |
| Credentials | Vault is the **bootstrap** source only, read by the operator through a Kubernetes-auth Vault role (to be defined). It seeds the remote pod's PVC once and never overwrites it (same rule as v1). The `setup-token` goes to the gateway pod. The login is held by **one** `remote` agent at a time; the operator rejects a second `remote` CR for it. The login is never shared across pods. |
| Expiry | From the end date (an epoch in the `ClaudeAgent` CR or values, not only in Vault) and a Prometheus rule, same as v1. |
| GitOps | Git holds the operator and the `ClaudeAgent` CRs. Pods and PVCs are created by the operator; do **not** copy ArgoCD's tracking label onto children (ArgoCD would prune them as orphans). The CRD must sync before any CR (put it in an earlier app or sync wave). Because `spec` carries the override, an `ignoreDifferences` for it is needed; accept that git is then not the truth for whether the agent is running. |
| Failure | Operator down: running pods keep running; only start/stop and credential changes pause. Pod crash: Kubernetes restarts it. |
| Out of scope | Session sharing, an operator-side Claude proxy, auto-renewal of the login. |

Still to specify before building v2 (found by the second review):

- How the seed reaches the PVC: an init container mounting an operator-created Secret, which means the login then also
  sits in a Secret object. Say so, or have the operator write the file some other way.
- How "reject a second `remote` CR" is enforced (validating webhook or only a status condition).
- Where the operator lives (repo path, namespace) and how it is released (same path as the storage operator).
- A direct Vault Kubernetes-auth role is a second secret path next to the lovely-plugin placeholders, against the
  "fewer components" preference: justify it, or reuse lovely-rendered Secrets and keep Vault out of the operator.
- Schedule timezone.
- CRD before CR: a separate app or `SkipDryRunOnMissingResource`, not only a sync wave.

## Parked (not in v1 or v2 scope) {#parked}

Cut on 2026-11-22 because Remote Control covers interactive repo work with a human approving each step (and, since
2026-12-09, read-only live checks through [read-only MCP servers](#remote-live-access)), and these were the riskiest
parts of the first design. Revisit only if Remote Control proves unusable or a
client needs them.

- **Slack bot that edits the repo (`homelab-edit`)**, and committing/pushing from the gateway. If revived: sessions
  keyed to Slack threads, ack within 3 seconds and dedupe on `event_id`, one allowed user and channel, the agent never
  commits (gateway code does), `setting_sources=[]` and no edits to `.claude/**` or `.git/**`, validation and hook
  tooling run from read-only copies, push credential kept **out** of the gateway pod, the pre-push scan above, a
  `claude/**`-scoped token without `workflows`, no cluster credentials, and per-profile blast-radius caps.
- **`ha-edit` (write access to Home Assistant) through ha-mcp.** Read-only access is in scope (see
  [Live read-only access](#remote-live-access)); writes are parked. The existing ha-mcp instance runs the OAuth
  variant by choice, so writes would use a separate static-token instance with explicit allowed tools. Never mount the HA config
  volume (it holds `secrets.yaml` and auth tokens that would reach the model and its transcripts).
- **Named sessions** (`session: <name>`; use a per-profile namespace uuid for `uuid5`, not string concatenation, and
  reject raw uuids from other profiles), **files / PDFs / images** (content blocks, `/files`), the **Anthropic-style
  `/v1/messages`** endpoint and `DELETE /sessions`.
- **Self-hosted environments for cloud sessions**: no longer parked, see [Self-hosted environment](#self-hosted).

## Open questions {#open-questions}

- [x] **Seat owner:** the repo owner is the Team Owner (2026-11-22).
- [x] **Namespace:** dedicated `claude` (`tests/claude/...`, later `workload/claude/...`). HA and n8n reach the gateway
      across namespaces; the gateway's own ingress policy admits them explicitly (the shared-lib `networkPolicy` is
      already used under `workload/arr-stack`).
- [ ] **Remote Control checks** (moot while the self-hosted PoC is used, like the other `claude-remote` items below): flip the admin toggle, keep Trusted Devices off; does a `.credentials.json` made on the
      laptop work headless, how long does a login last, does the first-start prompt state persist, which hosts does the
      streaming channel use?
- [x] **Replicas ignore for the CronJob:** hand-written entry for `claude-remote` in `applications/set-tests.yaml`
      (no autogen region there), moved to `applications/set-workloads.yaml` outside the markers on promotion (see
      `claude-remote` Start/stop). Remaining: get your OK on that cluster-wide file change.
- [ ] **Trust prompt vs CronJob:** does the accepted state survive a restart? This decides whether the daily CronJob
      is viable (see `claude-remote` First start).
- [x] **Stale `tests` branch:** merge `master` into `tests` first (see Phases). Done (checked 2026-11-28: `tests` has every `master` commit).
- [ ] **Memory:** measure the real footprint of both pods in v1, then set limits and node placement.
- [ ] **Sandbox and read-only root filesystem** in a pod: test that they work with the CLI.
- [ ] **Linux:** verify the pinned wheel set installs on both mini architectures (only macOS arm64 was tried).
- [ ] **Passthrough** with a real HACS integration: measure latency and correctness; define the entity allowlist.
- [ ] **Identifier scan:** done on the laptop (script committed, `pre-push` hook live, patterns seeded in Vault, 2026-11-22). Left: wire it into the
      pod (read-only Secret + `IDENTIFIER_PATTERNS_FILE`, read-only hook).
- [ ] **Push identity and ruleset:** a separate machine user or GitHub App (not the owner's token), limited to
      `claude/**`, no `renovate/master-*` creation, no `workflows`, bypass for the admin role only (check what a
      user-owned repo supports).
- [ ] **Remote pod tools:** pin `git`, `helm`, `yamllint`, `yq` and the `claude` CLI per architecture.
- [ ] **Egress policy test:** DNS works through the `kube-system` peer, the WAN IP and LAN are blocked, HA reaches the
      gateway.
- [ ] **Live read-only access:** verify `read_only`/`disable_destructive` against the pinned kubernetes-mcp-server
      version; choose the Loki route (Grafana MCP, GET-only proxy, or accept push); find the static-HTTP command of
      ha-mcp; check `claude doctor` for console-managed settings overriding the ConfigMap.
- [ ] **Baby Buddy `extract`:** test structured output with `tools: []`; compare text-only against native PDF on past
      reports; change the n8n parser.
- [x] **Existing cluster-admin kubernetes-mcp-server:** ingress NetworkPolicy added 2026-12-24 (internal Traefik only).
- [ ] **Per-profile daily quota numbers** for the gateway.

## Build checklist {#build-checklist}

v1 (testing, `tests` branch):

- [x] **First (merge part done, checked 2026-11-28):** merge `master` into the `tests` branch (merge, no force-push) so `shared-lib` is current, and get the
      `applications/set-tests.yaml` replicas-ignore diff approved.
- [ ] ~~`claude-remote`~~ (replaced by the [self-hosted PoC](#self-hosted)): values, PVC, Vault-seeded credential (seed once), settings file with the allowlist, egress
      policy, one-time `kubectl exec -it` bootstrap, CronJob scaler, expiry alert, push token and scan.
- [ ] `claude-gateway`: script, profile config, values (small neighbour such as `whisper`, remembering its dependencies
      are not preinstalled), Vault keys, egress policy; test chat, then passthrough with entity allowlist.
- [ ] Local render check for both, then deploy and test: a phone session, a restart and resume, an expired-network
      reconnect, one HA chat turn, one passthrough turn.
- [ ] Wiki page under `02-smarthome/` or `05-operations/` with the real facts; keep this TODO for the leftovers.

v2 (production):

- [ ] Review the operator design; build the small CI image; promote both apps from `tests` to `workload/`; remove
      the CronJob.
