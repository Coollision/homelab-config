# TODO — zram (compressed swap in RAM) on the K3s nodes

[← Back to Home](../Home.md) · Related: [Observability](../01-platform/observability.md) · [k3s tuning](k3s-tuning.md) · [Ansible](../00-setup/ansible.md)

> **Status (2026-12-31):** research draft, nothing applied;
> [re-measured 2026-12-31](#update-2026-12-31). Swap is off on every node today. Verdict: **not worth a
> cluster-wide rollout now**; at most a measured canary on one amd64 worker. Dashboard "Node Memory & Swap (zram)"
> (`grafana-dashboards/node-memory-zram.json`, uid `node-memory-zram`) is ready to show before/after.

Node names below are placeholders: **cp-16G** (amd64 control plane, embedded etcd), **w-16G** (amd64 worker),
**pi-8G** (Raspberry Pi worker), **vm-6G** (VM worker, 3 vCPU).

## 1. Current state (measured 2026-12-16) {#current-state}

| | cp-16G | w-16G | pi-8G | vm-6G |
|---|---|---|---|---|
| RAM (capacity) | 15.4 GiB | 15.4 GiB | 7.7 GiB | 5.8 GiB |
| MemAvailable now / 30-day min | 3.8 / 1.8 GiB | 6.3 / 4.4 GiB | 3.8 / 2.7 GiB | 1.8 / 0.9 GiB |
| Inactive anon (cold candidates) | 5.8 GiB | 3.3 GiB | 1.9 GiB | 1.4 GiB |
| Pod RSS Burstable / BestEffort | 4.7 / 1.0 GiB | 4.8 / 0.8 GiB | 2.1 / 0.5 GiB | 1.8 / 0.5 GiB |
| RSS outside pods (k3s service) | 3.8 GiB (incl. etcd) | 0.9 GiB | 0.6 GiB | 0.6 GiB |
| RSS eligible for LimitedSwap ¹ | 2.8 GiB | 3.1 GiB | 1.6 GiB | 0.4 GiB |
| Their requests as share of RAM ² | 43 % | 51 % | 62 % | 26 % |
| Memory PSI `some`, 7-day max (5m rate) | 0.4 % | 0.8 % | n/a ³ | 1.2 % |
| OOM kills 30 d (`node_vmstat_oom_kill`) | 58 | 33 | 13 | 12 |
| CPU busy, 7-day average | 30 % | 23 % | 38 % | 34 % |

¹ Burstable pods, container has a memory request that differs from its limit (request = limit gets no swap), not `system-*-critical`. The request≠limit filter is not applied to the numbers above (effect small, ~0.15 GiB of requests on cp-16G), so treat them as an upper bound. ² Sets each pod's swap quota under
LimitedSwap. ³ The Pi kernel has PSI off (`psi=1` missing from `cmdline.txt`).

- K3s v1.36, Debian 13 (kernels 6.12 amd64, 6.18 Pi), cgroup driver systemd (cgroup v2). Kubelet `failSwapOn: false`
  (K3s default), `memorySwap` unset, so `swapBehavior` is the default **NoSwap**. `NodeSwap` is GA, no feature gate.
- Swap off everywhere; the Pi role actively disables the Pi OS `rpi-swap` zram
  (`ansible/roles/rpi_common/tasks/disableRpiSwap.yml`).
- No node ever ran out of memory in 30 days. The OOM kills are **container-limit** kills (last-terminated OOMKilled:
  argocd application-controller, bazarr, ha-mcp, tautulli, a test squid) plus child processes, not global OOM.
- Longhorn instance-managers (1.3-1.7 GiB each) have **no memory request** (CPU only), so LimitedSwap gives them 0
  swap. 60 of 151 pods are BestEffort (also 0 swap). No pod is Guaranteed.

## Update 2026-12-31: pressure is real since the Claude sessions started {#update-2026-12-31}

Measured again after nine days of self-hosted sessions (from 2026-12-22). K3s is now v1.37; kernels unchanged.

| Last 14 days | cp-16G | w-16G | pi-8G | vm-6G |
|---|---|---|---|---|
| MemAvailable minimum | 1.6 GiB | 3.0 GiB | 1.5 GiB | **0.2 GiB** |
| Memory PSI `some`, worst 5 minutes | **84 %** | 12 % | n/a | **62 %** |
| Hours with PSI above 5 % | 9 | 1 | n/a | 20+ |
| Memory requests / allocatable (now) | 72 % | 63 % | 46 % | 31 % |

- **vm-6G ran out for real** (under 0.5 GiB available on several days, three session pods evicted on 2026-12-25). It is
  also the node where swap helps least: little eligible memory, 3 vCPU for compression. The fix there is placement:
  keep sessions and other overflow off it (a required, not preferred, affinity to the minis) or give the VM more RAM.
- **cp-16G shows high PSI while 1.6 GiB stays available**: that is reclaim inside containers at their own limit
  (build and test runs in session pods, the OOM kill bursts of 20 to 50 on the same days), not a full node. Swap adds
  only the pod's small quota on top of the limit (133 MiB for a session with 4 GiB of swap), so it delays those
  kills a little and fixes nothing. Those runs belong in the scratch namespace or the restricted environment.
- **Session pods as swap candidates:** see [pod swap for idle pods](claude-sessions-hardening.md#todo-swap):
  about 0.2 GiB per idle session with 8 GiB of zram, nothing without pressure.
- **Sizing changes with this:** `min(RAM/4, 4 GiB)` gives a session too little quota. If a canary runs, use 8 GiB of
  zram on the mini; worst case the pods fill about 5 GiB of it, which costs under 2 GiB of RAM at 3x.
- **Verdict now:** still no cluster-wide rollout. A canary on **w-16G** (zram 8 GiB, `LimitedSwap`,
  `MemorySwapMax=0` on `system.slice`) is cheap, easy to undo and answers the open points; expected gain on that node
  about 1 GiB under pressure. Gain for the whole cluster, minis only: 1.5 to 3 GiB of 44 GiB. A swap file on the
  SSD is out: 19 to 28 GiB free on the root disks, shared with Longhorn.

## 2. How swap would behave here {#semantics}

- **NoSwap (default) + zram on the host:** pods get `memory.swap.max=0`; only processes outside `kubepods` swap
  (k3s server/agent, containerd, journald, sshd). On cp-16G that includes the embedded **etcd**. Upstream advises
  `MemorySwapMax=0` on `system.slice` so system daemons stay in RAM; with that, NoSwap yields almost nothing.
- **LimitedSwap:** only Burstable pods swap, each up to `request / node RAM × swap size`. BestEffort, Guaranteed and
  `system-node/cluster-critical` pods get none. `longhorn-critical` (priority 1e9) is *not* excluded, but its pods have no
  memory request so the quota is 0 anyway.
- Scheduler: swap is not in allocatable. Requests do not change, so **no extra scheduling capacity**; the gain is real
  headroom (later eviction, fewer near-limit OOMs), not more pods on paper. Requests here are already low (26-62 %
  of RAM), so the scheduler is not the bottleneck.
- Container limits stay RAM limits; swap comes on top. A leaking pod then grows into swap before its OOM kill.
- Eviction (`memory.available<500Mi`) ignores swap. Swapping out lowers working set, so eviction comes later. But
  upstream advises setting the eviction threshold just below `vm.min_free_kbytes`, so the node swaps *before* the
  kubelet evicts; with 500Mi the kubelet may evict before global reclaim pushes anon pages to zram. Measure
  `min_free_kbytes` on the canary.
- **Accounting (unverified):** compressed zram pages are, to our knowledge, not charged to the pod's memcg (zswap is).
  A pod could then use limit + quota/ratio of real RAM outside its cgroup. Not checked for kernels 6.12/6.18.

## 3. Pros and cons {#pros-cons}

| Pro | Con |
|---|---|
| Cheap buffer against short peaks; vm-6G is closest to the eviction line (30-day min 0.9 GiB) | Under LimitedSwap vm-6G gains almost nothing: only 0.4 GiB of its RSS is eligible |
| Swap to RAM, not SSD: no disk wear, no contention with Longhorn on the same disk | CPU cost of (de)compression; vm-6G has 3 vCPU, the Pi is the slowest core |
| Prefers keeping page cache (Postgres/CNPG, Loki, Prometheus mmap) over cold heap | Go/.NET/Node/Python GCs walk their heaps: "cold" heap is often touched again, so less swappable than inactive anon suggests |
| Easy rollback (`swapoff`, remove config); Pi OS ships it ready | Host-level swap can hit etcd / k3s server latency on cp-16G unless `MemorySwapMax=0` on `k3s.service` |
| Turns some near-limit container OOMs into slowdowns | Hides memory leaks longer; OOM shows up later and as latency first |
| Kernel counters for swap already scraped | zram stats need a textfile exporter; per-container swap metric is dropped today |

**zswap instead?** zswap is a compressed cache in front of a *disk* swap device: needs a swap file/partition on the
node SSD (shared with Longhorn replicas), more moving parts, same kubelet rules. Only better when you want overflow to
disk; not needed here. **Nothing at all** is fine today: memory PSI is ~1 %, no global OOM.

## 4. Gain estimate (estimated, not measured) {#gain-estimate}

Assumptions: zram size `min(RAM/4, 4 GiB)` (deliberately conservative; zram-generator defaults to `min(ram/2, 4096)`);
zstd ratio 2.5-3x (typical, not measured on these workloads); only 20-40 % of eligible RSS is actually swapped
(the rest is hot, GC runtimes touch their heaps); net gain = swapped × (1 − 1/ratio).

| Node | zram size | LimitedSwap quota (pods) | Likely swapped | Net RAM gained |
|---|---|---|---|---|
| cp-16G | 4 GiB | 1.7 GiB | 0.6-1.1 GiB | ~0.35-0.75 GiB |
| w-16G | 4 GiB | 2.0 GiB | 0.6-1.2 GiB | ~0.4-0.8 GiB |
| pi-8G | 2 GiB | 1.2 GiB | 0.3-0.6 GiB | ~0.2-0.4 GiB |
| vm-6G | 1.5 GiB | 0.4 GiB | 0.1-0.15 GiB | ~0.05-0.1 GiB |

Cluster total roughly **1-2 GiB of ~44 GiB (2-5 %)**. NoSwap (host only) is **not counted**: it would let the k3s agent/containerd swap, which upstream advises
against (`MemorySwapMax=0` on `system.slice`), so it yields about nothing.

Who benefits: Burstable apps with a request and mostly idle heap: Home Assistant, n8n, technitium, music-assistant,
bazarr/sonarr/jellyseerr, babybuddy, Grafana, argocd application-controller. Who does not: Longhorn instance-managers
and BestEffort pods (0 quota), Postgres `shared_buffers` (would rather not swap), hot Prometheus/Loki heaps, Sablier
scale-to-zero apps (no memory when idle anyway). A bigger lever for vm-6G is moving or right-sizing pods, not zram.

## 5. Rollout plan if it goes ahead {#rollout}

1. **Metrics first (no node change):** enable the node_exporter textfile collector and an Ansible timer that writes
   `node_zram_*` from `/sys/block/zram*/mm_stat` (see [§6](#monitoring)); stop dropping `container_memory_swap`;
   add `psi=1` to the Pi `cmdline.txt`. Collect two weeks of "before" on the dashboard.
2. **Canary w-16G** (no etcd, most eligible RSS): new Ansible role/task, `systemd-zram-generator`:
   `zram-size = min(ram / 4, 4096)`, `compression-algorithm = zstd`, `swap-priority = 100`; sysctl
   `vm.swappiness=100` (defensive; the kernel allows up to 200 since 5.8 and 150-180 is common for zram),
   `vm.page-cluster=0`. On **all** nodes set `MemorySwapMax=0` on `system.slice` (or at least `k3s.service`) so
   system daemons never swap. Then go straight to `swapBehavior: LimitedSwap` via a kubelet config drop-in in
   `/var/lib/rancher/k3s/agent/etc/kubelet.conf.d/*.conf` (K3s >= 1.32, or `--kubelet-arg=config-dir=...`;
   source docs.k3s.io/installation/configuration). Also review the eviction threshold vs `vm.min_free_kbytes`
   (see [§2](#semantics)). Two weeks.
3. Go/no-go on the dashboard: compression ratio ≥ 2, swap-in stays low (no sustained thrash), PSI not higher,
   container-limit OOMs not more. Also watch Longhorn volume latency and app p95 where available.
4. Then pi-8G (re-enable `rpi-swap` with `Mechanism=zram` instead of `none`). cp-16G only with
   `MemorySwapMax=0` on `k3s.service` (keeps etcd and the apiserver in RAM). vm-6G last and only if pods there get
   memory requests; otherwise it gains nearly nothing.
5. **Rollback per node:** `swapoff /dev/zram0`, remove the generator config and kubelet drop-in, restart k3s (units
   use `KillMode=process`, pods keep running).

## 6. Monitoring {#monitoring}

Dashboard **Node Memory & Swap (zram)**: headroom (MemAvailable, 30-day min, active/inactive anon), PSI, major faults
and OOM kills, swap used and in/out rate, zram ratio / RAM gained / RAM cost, zswap pool, top containers in swap and
per-container PSI. The zram and container-swap panels stay empty until these config changes (not applied):

- node_exporter has **no zram collector**, and the diskstats default device filter skips `zram*`. Add
  `--collector.textfile.directory=/host/root/var/lib/node_exporter/textfile` to `prometheus-node-exporter.extraArgs`
  in `system/monitoring/monitoring/values.yaml`, plus an Ansible timer writing `node_zram_orig_data_size_bytes`,
  `node_zram_compr_data_size_bytes`, `node_zram_mem_used_total_bytes` (labels `device`) to that directory. Dashboard queries select
  `job="node-exporter"` so the arm-exporter's `node_textfile_*` cannot double count.
- `container_memory_swap` is dropped in the kubelet cAdvisor `metricRelabelings`
  (`container_memory_(mapped_file|swap)`); change it to `container_memory_mapped_file`.

**Alerts: none added.** Nothing on this page needs action within hours. The existing
`NodeMemoryMajorPagesFaults` already fires on swap thrash (swap-in counts as major faults). Revisit only after a canary
shows real thrash, with a 30-day backtest per `.claude/rules/alerts.md`.

## Open points {#open-points}

- [ ] Real compression ratio and cold fraction per app: only measurable after the canary.
- [x] K3s kubelet drop-in path: `/var/lib/rancher/k3s/agent/etc/kubelet.conf.d/` (K3s >= 1.32); LimitedSwap behaviour
      on v1.36 itself still to confirm on the canary.
- [ ] Is zram memory charged to the pod memcg on kernels 6.12/6.18? (unverified)
- [ ] Eviction threshold vs `vm.min_free_kbytes` on the canary.
- [ ] Exact high-priority cutoff for swap exclusion in kubelet 1.36 (assumed >= 2e9).
- [ ] Whether to give BestEffort pods (60) and the Longhorn instance-managers memory requests: needed anyway for
      scheduling hygiene, and the only way they could ever use swap. Likely a bigger lever than zram.
- [ ] Raise limits of the biggest container-OOM killers (argocd application-controller, bazarr): fixes those OOMs
      directly, no swap needed.
