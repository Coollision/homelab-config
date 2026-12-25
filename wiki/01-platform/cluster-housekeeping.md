# Cluster housekeeping

[← Back to Home](../Home.md) · Platform: [Observability](observability.md) · [Storage](storage.md)

Five small controllers that keep the cluster tidy or make it cheaper to run idle.

## Keel — automated image updates

`system/kube-system/keel` runs the official image (`ghcr.io/keel-hq/keel`, version from the
chart) behind basic auth. Until 2026-12 it ran the `fardjad/keel` fork, chosen in 2024 only
because upstream had no arm64 image; upstream has been multi-arch since 0.22 and the fork is
unmaintained. Its ClusterRole has no `secrets` rule: registry credentials come from the
`keel-pull-secrets` environment variable. It's the mechanism behind any chart using a
`latest`/floating image tag with a `keel:` policy block (the self-built apps,
mobileraker-companion and Tautulli) — those get force-updated on a schedule rather than waiting
for a Renovate PR. Tautulli stays here on purpose: `linuxserver/tautulli` carries legacy numeric
tags (`114`-`133`, `2021.12.16`) that sort above `2.x`, so a pinned version makes Renovate propose
bogus major updates.

The Helm provider is off (ArgoCD deploys everything) and the default poll is every 5 minutes.

## kube-fledged — image pre-caching

`system/kube-system/kube-fledged` pre-pulls container images on nodes labelled
`kubefledged.io/cache=true` (set via `k3s_node_label` in ansible host_vars) through `ImageCache`
CRs. The CRs are rendered per workload by `shared-lib`'s image pre-sync template
(`imagePreSync: true` in the app's values), not centrally. Currently only Home Assistant uses it:
it keeps the new image on every node that can host the pod, so the pod restarts quickly after a
version bump (the pod itself uses `IfNotPresent`).

- **Which nodes are labelled:** only nodes the workload can actually schedule on. HA needs the
  `vlan5-trunk` label (Multus MACVLAN), so the VM worker (no VLAN trunk) is deliberately not
  labelled.
- **Wait job:** a sync-wave hook Job waits until the `ImageCache` leaves `Processing` before the
  pod rolls. `Failed` does not block the rollout.
- **Refresh:** `controllerImageCacheRefreshFrequency: 6h` re-pulls images that node image GC or
  `crictl rmi --prune` evicted from nodes where the pod isn't running.
- **Known noise:** the cache can report `Failed` when `crictl rmi` of the *old* tag times out
  (`DeadlineExceeded`) on a node. That is cleanup only; check `kubectl get imagecache -A -o yaml`
  failures for the real cause.
- **Upstream:** slow-moving single-maintainer project (v0.11.0, July 2026, after a 4-year gap),
  but still maintained. Idle footprint is a few MiB.

## Reloader — status unclear

`system/kube-system/reloader` is listed here for completeness, but as of this writing
the directory holds only a vendored `charts/reloader-*.tgz` — there is no `Chart.yaml` or
`values.yaml` — and no workload anywhere in the repo carries a `reloader.stakater.com/...`
annotation. **Don't assume this is
active** — verify against the live ArgoCD UI before relying on config-change-triggered
rollouts here.

## Node Feature Discovery + descheduler

One umbrella chart, two upstream projects bundled together because NFD's labels drive
the descheduler's placement logic:

- **NFD** runs custom USB-device detection rules that label nodes:
  `feature.node.kubernetes.io/iot-zigbee-coordinator`,
  `feature.node.kubernetes.io/iot-thread-border-router`,
  `feature.node.kubernetes.io/nut-ups-apc` — these are what let the Thread border router and UPS server pods
  (and formerly Zigbee2MQTT, now on a PoE coordinator over TCP) pin themselves to whichever physical node
  actually has that USB device plugged in, via required `nodeAffinity`.
- **Descheduler** runs three profiles (`mini-nodes`, `vm-nodes`, `hw-enforcement`) —
  the last one actively evicts any pod violating a required node affinity, which is the
  enforcement mechanism behind the USB-device pinning above. Only `mini-nodes` runs
  `LowNodeUtilization` (the profiles' evictor `nodeSelector` does not scope which nodes
  get classified, so a second balancer just doubled evictions). Pods younger than 30m are
  skipped, and the `storage` namespace is excluded from balancing. Pods with Longhorn
  volumes stay evictable on purpose (volumes follow the pod).

**Non-obvious tuning:** the descheduler balances on **actual metrics-server CPU/memory
usage**, not pod *requests* — a deliberate fix after the default requests-based algorithm
caused endless, futile eviction churn of 0-request BestEffort pods while a control-plane
node sat at 94% CPU by *requested* (not actual) load.

Balancing also ignores **pod count**: the 40-pod-cap Raspberry Pi node sat at 83-85% pods
with ~40% CPU/memory, so it was a permanent eviction source (~220 evictions/day, 98% from
that node, pods rescheduled straight back onto it). CPU target is 90% so short nightly
spikes don't trigger evictions. Found via Loki (`{app="descheduler"}`, log level v3).
Verified 2026-11-20: 0 evictions in 24 h and no overutilized node (before the fix: ~1,560 evictions in 7 days).

**Accepted risks:** single-instance StatefulSets (Mosquitto, Vault) may restart on a rare eviction, and
`maxNoOfPodsToEvictPerNamespace` stays at 6.

The descheduler runs every 10 minutes (was 2): it acts on a single metrics sample, so short build spikes
caused evictions.

### Scheduling tiers

Every pod has a priority. It decides three things: which pod the descheduler moves first on an overloaded
node, which pod the scheduler may push out when another one fits nowhere (preemption), and which pod the
kubelet evicts first under memory or disk pressure. **A pod without a class has priority 0**, so there are
three homelab tiers with only two classes to assign:

| Tier | Priority | `priorityClassName` | May preempt | Apps |
|---|---|---|---|---|
| system | 1e9 and up | `system-node-critical`, `system-cluster-critical`, `longhorn-critical` | yes | set by k3s and the charts themselves: CoreDNS, Traefik, Longhorn, CNI. Never descheduled |
| critical | 1000 | `homelab-critical` | yes | Home Assistant, Mosquitto, Zigbee2MQTT, Matter server, Thread border router, Technitium, Vault, `smarthome-db-pg` |
| default | 0 | none | yes | everything else, including charts we do not own (ArgoCD, monitoring, cert-manager) |
| low | -10 | `homelab-low` | no | arr-stack apps, echo |
| runners | -100 | `claude-session` | no | Claude session jobs (defined on the `tests` branch) |

**Which tier for a new app**

- Leave it unset unless there is a reason. The default tier is the safe one: forgetting the line never makes
  an app easier to push out.
- `homelab-critical`: the house stops working without it (home control, DNS, secrets), or it is pinned to one
  node and must be able to claim its place there.
- `homelab-low`: nobody notices a restart, and it may be pushed out to make room (media, test apps).

**How to set it**

- shared-lib apps: `priorityClassName: homelab-critical` (or `homelab-low`) at the top level of `values.yaml`.
- CNPG clusters: `spec.priorityClassName` in `cluster.yaml`.
- Third-party charts: the chart's own value (Vault: `vault.server.priorityClassName`).
- The classes live in `system/kube-system/node-feature-discovery-descheduler/templates/priorityclasses.yaml`.

**Rules and consequences**

- Changing a pod's class restarts it. A class must exist before a pod uses it, or the pod is rejected.
- `value` and `preemptionPolicy` of a class are immutable: changing them means delete and recreate.
- No class is `globalDefault`. That would silently reclassify every pod of every chart, also the ones not
  managed here.
- Within one overloaded node the descheduler evicts lowest priority first, then BestEffort, Burstable,
  Guaranteed. There is no ordering across nodes, and a critical pod is still evicted when nothing lower is
  evictable (too young, does not fit elsewhere, PDB). Longhorn share-managers and pods labelled
  `preventDeschedule: "true"` are never evicted.
- `homelab-critical` may preempt lower pods when it fits on no node (several of its apps are pinned to one
  node). Any pending pod of priority 0 or higher, CI runners included, can preempt `homelab-low` pods: the
  media stack is the first to make room. `homelab-low` and `claude-session` never preempt.
- CNPG primaries are additionally held by their PDB.
- `avoidSlowNodes: true` (shared-lib; the CNPG clusters use `spec.affinity.nodeAffinity`) is a soft
  preference against `type=rpi` nodes. It only acts when a pod is scheduled and does not move running pods.

## Sablier — scale-to-zero for idle apps

`system/kube-system/sablier` + a Traefik plugin (present in both Traefik instances) scale
idle web-UI Deployments to zero replicas and wake them on the next incoming request.
One shared Sablier controller serves every enrolled app.

**The plugin is vendored, not downloaded.** Its source lives in `lib/sablier-traefik-plugin`, is rendered
as a ConfigMap by both Traefik charts and loaded through `experimental.localPlugins`, so a Traefik start
does not depend on the plugin registry ([why](../05-operations/known-issues.md#traefik-plugin-download)).
Renovate does not track it. To update:

1. Copy `.traefik.yml`, `go.mod`, `config.go`, `main.go`, `version.go` (and `LICENSE`) of the new
   [release](https://github.com/sablierapp/sablier-traefik-plugin/releases) into the lib chart. If the release
   adds source files or dependencies, extend the list in `templates/configmap.yaml`.
2. Bump `version` in the lib's `Chart.yaml` and in the dependency of both Traefik charts.
3. Change the version suffix of the ConfigMap name in both `values.yaml` files (two places each). This is what
   rolls the pods.

**Currently enrolled** (via `shared-lib`'s `scaleToZero` block unless noted; default idle
timeout 30m): echo (test app, 2m), CloudBeaver, PeaNUT, BrickTracker (1h), vscode-server (1h), ESPHome
(3h — deliberately long to avoid interrupting batch firmware updates), ha-mcp (blocking
wait, 2m timeout), kubernetes-mcp-server, Longhorn UI, and the ArgoCD server itself (the
last three via hand-wired label patches since their upstream charts have no
`scaleToZero` knob). **BabyBuddy was tried and explicitly reverted** — used too often for
the wake delay to be worth it.

**The single most important operational fact about Sablier here:** its periodic
reconciliation loop lists Deployments, StatefulSets, *and* CNPG `Cluster` CRs in one
combined call, and a permissions error on **any** of the three silently breaks discovery
for **every** enrolled app, every cycle — not just CNPG-related ones. `rbac.cnpg: true`
must stay set even though this cluster never uses CNPG hibernation. See
[Known Issues](../05-operations/known-issues.md#sablier-scale-to-zero-gotchas) for the
full list of trade-offs this rollout surfaced (MCP session drops, Longhorn RWX detach
races, ArgoCD selfHeal fighting a manual scale).

## Practical tools

- `scripts/sablier-status.sh` — shows asleep/awake state, time-awake, and time-to-sleep
  per enrolled app.
- `scripts/gen-scale-to-zero-ignores.sh` — regenerates the ArgoCD `ignoreDifferences`
  block in `applications/set-*.yaml` for every `shared-lib` app with `scaleToZero.enabled`
  — hand-wired bespoke apps get a manually-maintained entry *outside* the autogen markers
  so the script doesn't delete them.
