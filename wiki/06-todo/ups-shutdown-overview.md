# UPS shutdown — the plan on one page

[← Back to Home](../Home.md) · Detail, evidence and review table: [UPS graceful shutdown](ups-graceful-shutdown.md) · Related: [Power / NUT](../01-platform/power-nut.md)

> **Outage of 2026-12-30: the real runtime was about 12 minutes, so the 8-minute trigger below is too late.** See
> [power outage follow-up](power-outage-followup.md) before building this.

> **Status (2026-12-24): "Layer A only" is proposed and waiting for approval; nothing is built.** Sequence, mechanism,
> tests and open decisions: [detail page §0](ups-graceful-shutdown.md#0-current-plan-layer-a-only-2026-11-18). Everything
> after the short summary below is the **paused** full design, kept for when the UPS is replaced. Delete this page together
> with the detail page once built and moved into [Power / NUT](../01-platform/power-nut.md).

## Current plan: Layer A only

When the UPS has been on battery for **8 minutes** (real runtime ≈ 18 min, not the reported ≈ 37), the NUT server raises
**FSD** and every host shuts itself down cleanly. Nothing is scaled or drained during the outage, so after power returns
everything just boots and starts as usual.

```mermaid
flowchart LR
  OB["Mains lost, UPS on battery"] -->|"back within 8 min"| N["Nothing happens"]
  OB -->|"8 min on battery"| F["NUT raises FSD"]
  F --> W["Pi and VM worker: kubelet stops apps and DBs, then Longhorn, poweroff"]
  F --> S["NAS: DSM safe mode, about 3 min"]
  F -->|"+45 s"| U["UPS node"]
  F -->|"+90 s"| C["Control-plane last"]
```

| Piece | What |
|---|---|
| Trigger | `upssched` timer, 8 min; backstop LB at 70 % charge; `DEADTIME 120` against driver stalls |
| Nodes | NUT `upsmon` secondary → `poweroff`, staggered with `FINALDELAY`; kubelet graceful shutdown by existing priority (150 s, then 60 s) |
| NAS | existing DSM NUT client, UPS support enabled |
| Databases | CNPG `smartShutdownTimeout: 30` |
| Gap (accepted) | mains back after the hosts are off but before the UPS is flat → power them on by hand |

---

*The full design (paused) follows.*

## 1. Goal and ground rules

1. **A power outage must never cost data.** Runtime is secondary.
2. Shed what nobody needs first, stop everything in dependency order, then **cycle the UPS** so every host sees a real
   "power came back" event and boots by itself.
3. Two layers: **Layer B** (smart, ordered, fires early) and **Layer A** (dumb safety net, fires late, needs no orchestrator).
4. Git is the source of truth. The orchestrator only scales things live and remembers the original replica counts.

## 2. Layers, triggers and phases

| Layer | What | Runs where | Needs |
|---|---|---|---|
| **B** orchestrator | staged shedding, hibernate DBs, UPS cycle, recovery | one CronJob in `nut` (every minute, one copy at a time), pinned away from the VM worker, state in the `ups-state` ConfigMap; form **reopened** (§2d: Go binary with a tested core + laptop CLI now, operator later) | k3s, kubectl |
| **A** safety net | FSD → every node and the NAS shut down as NUT secondaries, kubelet stops pods in tier order | NUT primary in the `nut` pod (follows the UPS via NFD), secondaries on the 4 nodes and the NAS | k3s on the UPS node (accepted risk) |

| Trigger (all require "on battery") | Layer | Action |
|---|---|---|
| on battery seen | B | phase `ARMED`, notify, no cluster change |
| on battery for 3 min (decided, was 90 s) | B | stage 1 |
| on battery 8 min **or** battery voltage ≤ 23.5 V **or** charge < 30 % (worn battery; 10 min / 23.2 V after the swap) (measured 2026-11-17, §2d R11) **[A]** | B | stage 2 |
| low battery, computed by NUT (`ignorelb`): ≈ charge < 75 % until the new battery (UPS % is optimistic; calibrated in Test 0) **[A]** | A | FSD, shutdown in tier order |
| no UPS data for more than 120 s (`DEADTIME`) while on battery | A | FSD, same as above |
| data stale for under 120 s (driver stall, about once an hour) | — | nothing; status `STALE` is never treated as "on mains" |

Battery charge falling, left to right. Stage 1 is time based and can happen at any charge; the thresholds below are the
current values, which **[A]** says must move up once the shutdown time is measured.

```mermaid
flowchart LR
  M["100 pct: mains or early outage"] --> B1["Layer B: stage 1 after 3 min on battery"]
  B1 -->|"8 min on battery or 23.5 V or charge 30 pct"| B2["Layer B: stage 2"]
  B2 -->|"reported charge about 75 pct"| LA["Layer A: low battery, FSD"]
  LA --> Z["0 pct"]
```

Phases (`ups-state`). Before stage 2 starts, returning mains **undoes** the shedding; from stage 2 on, it always runs to the
UPS cycle and then recovers. Every step re-checks the UPS first.

```mermaid
stateDiagram-v2
  [*] --> NORMAL
  NORMAL --> ARMED: on battery seen
  ARMED --> NORMAL: mains stable
  ARMED --> STAGE1: on battery 3 min
  STAGE1 --> UNDO: mains stable
  UNDO --> RECOVERING
  STAGE1 --> STAGE2: charge or runtime low, or on battery too long [A]
  STAGE2 --> CYCLING: UPS countdown confirmed [E]
  CYCLING --> RECOVERING: nodes off, outlets cycle
  RECOVERING --> NORMAL: verified
```

## 3. Tiers — who stops when

Importance decides who goes first; dependency decides who must outlive whom. Home Assistant matters most to you but still
stops before its database and storage. The same four tiers drive Layer B (scaled down in order) and the kubelet (stopped in
order when Layer A has to do it alone: Longhorn and the `nut` pod get `system-node-critical`, nodes use
`shutdownGracePeriodByPodPriority`).

| Tier | Stops | Who | Layer B | Kubelet grace |
|---|---|---|---|---|
| **1 Disposable** | first | arr stack **and its database `service-db-pg`** (only the arr stack uses it), Vaultwarden **and its MySQL**, music-assistant, slskd, cloudbeaver, ha-mcp, esphome, vscode-server, jellyseerr, tautulli, babybuddy, aws-tunnels, piper, whisper, SMB server, other `stage1` apps | stage 1 (NAS users first, then the rest, then the DBs of this tier hibernated) | 60 s |
| **2 Core** | second | Home Assistant, Zigbee2MQTT, Mosquitto, Matter server, Thread border router, Prometheus, Alertmanager, Grafana, Loki, n8n | stage 2 (`final`) | 60 s |
| **3 Databases** | third | `smarthome-db-pg` (Home Assistant's database), Vault | `smarthome-db-pg` hibernated after tier 2 | 180 s |
| **4 Plumbing** | last | Longhorn (manager, instance manager, CSI; existing `longhorn-critical` class), NUT, MetalLB speaker, Technitium DNS, the orchestrator | never touched | 60 s |

```mermaid
flowchart LR
  T1["Tier 1 Disposable"] --> T2["Tier 2 Core"] --> T3["Tier 3 Databases"] --> T4["Tier 4 Plumbing"]
```

Inside tier 1, the databases (`service-db-pg`, Vaultwarden's MySQL) get a priority just above their clients ("1b"), so the
kubelet stops the apps first and the DB right after, in the same 60 s tier. They never stop in parallel with their clients.

**Worst case, Layer A alone:** 60 + 60 + 180 + 60 = **360 s** of tier grace, plus OS shutdown, plus the NAS (2–3 min, in
parallel). Grace values are ceilings; Test 1 measures the real time. This number sets the UPS cycle delay (≈ 480 s) and, via
**[A]**, the battery thresholds.

**Frozen during an outage** (`power.homelab/shed=freeze`, label-driven): ArgoCD controller + applicationset controller,
Sablier, Keel, descheduler, Reloader are scaled to 0; app CronJobs are suspended. The orchestrator is `keep`. Everything
frozen is restored from the write-once `power.homelab/original-replicas` annotation.

**Hardware shed in stage 1:** VM worker (drained, then SSH poweroff), NAS, and two PoE ports (technical-room AP,
living-room switch). Saves ≈ 34 W of ≈ 124 W. Kept: office AP, cameras, gateway, rack switch.

## 4. Stage 1 — shed what nobody needs

```mermaid
flowchart TD
  A["Trigger: on battery 3 min"] --> B{"Still on battery?"}
  B -->|"no, mains stable"| U["Undo: unfreeze, PoE back, uncordon, wake NAS and VM"]
  B -->|"yes"| C["Freeze list: ArgoCD, Sablier, Keel, descheduler, CronJobs"]
  C --> D["Write original-replicas once"]
  D --> E["Scale tier 1 NAS users to 0"]
  E --> F["Wait: pods gone and volumes detached"]
  F --> G["Scale other tier 1 to 0, hibernate service-db-pg"]
  G --> H["PoE off via Home Assistant: technical-room AP, living-room switch"]
  H --> I{"Longhorn gate: every volume keeps a healthy replica elsewhere?"}
  I -->|"no"| S["Stop, notify, keep VM and NAS up"]
  I -->|"yes"| J["Cordon and drain VM worker"]
  J --> K["SSH poweroff VM worker, wait until off"]
  K --> L["Poweroff NAS"]
  L --> M["Phase STAGE1: about 34 W saved"]
```

"Still on battery" is re-checked before every irreversible step (freeze, VM poweroff, NAS poweroff). The drain follows the
existing ansible pattern (refuse on degraded Longhorn, cordon, drain with eviction disabled). The Longhorn rebuild that may
start 300 s after the VM goes is accepted and measured in Test 1. PoE ports are shed and restored through Home Assistant (decided 2026-11-17): the orchestrator calls an HA script to switch them off in stage 1 and another to switch them on in the undo path and in recovery phase 1 (§2d R8: after a short outage HA never restarts); an HA automation on HA start stays as a fallback.

## 5. Stage 2 — stop cleanly, then cycle the UPS

```mermaid
flowchart TD
  A["Trigger: charge or runtime low, or on battery too long [A]"] --> B{"Stage 1 done?"}
  B -->|"no"| C["Run stage 1 first"]
  B -->|"yes"| D
  C --> D["Stop tier 2 core, grace 60 to 120 s"]
  D --> E["Wait: pods gone and volumes detached"]
  E --> F["Hibernate smarthome-db-pg (tier 3)"]
  F --> CF{"cycleEnabled? off for 2026-11-20"}
  CF -->|"yes"| G["Send UPS cycle command, tracked, delay about 480 s"]
  CF -->|"no, default"| I
  G --> H{"Countdown confirmed?"}
  H -->|"no"| R["Restart driver, retry"]
  R --> H
  H -->|"still no after 3 tries [E]"| I2["Give up on the cycle: nodes stay idle, alert, Layer A shuts down at low battery"]
  H -->|"yes"| I["Schedule poweroff on all nodes in 30 s (mechanism open, §2d R7: set FSD)"]
  I --> J["Kubelet: tier 3 DBs and Vault 180 s, then tier 4 Longhorn, NUT, DNS 60 s"]
  J --> K["All nodes off"]
  K --> L["UPS cuts outlets when the delay ends"]
  L --> M["Outlets restore when mains is present"]
```

With the cycle off (the default for 2026-11-20) the nodes are powered off right after the databases are hibernated; the UPS then runs on the network load until it cuts out (a real AC loss), or mains returns first and the hosts are woken by hand (Wake-on-LAN). When the cycle is enabled, its last step is the real "power came back" event that boots the minis (BIOS AC-restore), the NAS (DSM Power Recovery)
and the VM (VMM autostart). **Which UPS command does this on battery is the open question for Test 0** (`shutdown.reboot`
has a fixed 10 s delay in the NUT source; `load.off.delay <s>` is the likely candidate).

## 6. Layer A — the safety net

```mermaid
flowchart TD
  A["upsmon primary in the nut pod"] --> B{"What happened?"}
  B -->|"stall under 120 s"| N["Nothing: watchdog restarts driver, status STALE"]
  B -->|"no data over 120 s while on battery"| F
  B -->|"low battery, computed"| F
  F["FSD flag set"] --> G["4 nodes and NAS shut down as NUT secondaries"]
  F --> H["Notify hook: idempotent UPS cycle script [F]"]
  F --> I["Layer B sees FSD and stands down"]
  G --> J["Each node: kubelet tiers 1 to 4, then poweroff"]
  G --> K["NAS: DSM safe mode, about 2 to 3 min"]
```

If k3s on the UPS node is itself broken, none of this starts. That risk is accepted (decision 4).

## 7. Recovery

```mermaid
flowchart TD
  A["Mains returns, UPS restores outlets"] --> B["Minis boot (BIOS), NAS boots (DSM), VM autostarts"]
  B --> C{"NAS and VM up?"}
  C -->|"no"| W["Wake-on-LAN and VM start over SSH"]
  W --> D
  C -->|"yes"| D["k3s up, nodes Ready, uncordon"]
  D --> E["Tier 4 runs again, triggers armed from boot"]
  E --> F{"Mains stable 2 min?"}
  F -->|"not yet"| F
  F -->|"yes"| P1["Phase 1 home control: wake smarthome-db-pg, then Mosquitto, Z2M, Home Assistant (restores the PoE ports on start), Matter server, Thread border router last"]
  P1 --> G{"Gate: charge 50 pct or more and mains stable 10 min"}
  G -->|"not yet"| G
  G -->|"yes"| I["Wake service-db-pg, wait Vault unsealed, Sablier back up"]
  I --> J["Unfreeze ArgoCD and freeze list: selfHeal restores the rest"]
  J --> K{"Converged after 5 min?"}
  K -->|"no"| L["Fallback: scale from original-replicas, tier 2 then tier 1"]
  K -->|"yes"| M
  L --> M["Verify, clear ups-state, notify with downtime"]
```

A second outage during recovery is handled like a first one, because the triggers are armed from boot. Start order for
Matter: server first, Thread border router last, then up to ~15 min of device re-registration (not a failure). **Phase 1
(your home control) comes back first**: the orchestrator scales it up itself from the recorded replica counts while ArgoCD is
still frozen, as soon as mains has been stable for 2 min. Monitoring and n8n come with phase 2. Phase 2 (arr stack, Vaultwarden,
the NAS users, the ArgoCD unfreeze) waits for 50 % charge and 10 min of stable mains.

## 8. What if…

| Situation | What the plan does |
|---|---|
| Mains returns while `ARMED` | Back to `NORMAL`, nothing was changed |
| Mains returns during stage 1, NAS still on | Undo: unfreeze, PoE back, uncordon, wake CNPG |
| Mains returns after the NAS/VM are off, before stage 2 | Undo including Wake-on-LAN + VM start; the whole rack is not cycled |
| Mains returns during stage 2 | Cycle on: runs on to the UPS cycle (mains present, so outlets restart), then recovers. **Cycle off (the 20th):** nodes power off and stay off, because AC never drops; wake by hand (WoL, power buttons, replug the Pi) |
| Mains flaps | One CronJob; mains must be stable to undo or recover; the recovery gate keeps heavy steps off a weak battery |
| Driver stalls 15–40 s while on battery | Status `STALE`, no transitions, timers keep running, no FSD (`DEADTIME` 120 s) |
| Driver silent over 120 s while on battery | upsmon declares comms loss → FSD → Layer A shuts down in tier order (safe, not coordinated) |
| UPS cycle command lost | Tracked command + read-back + retry; after 3 tries nodes stay idle and Layer A shuts down at low battery **[E]** |
| Orchestrator dead or stuck | Layer A acts at low battery; the CronJob resumes from the phase when it runs again |
| k3s on the UPS node down | **No coordination** (accepted risk): nodes and NAS run until the battery dies |
| GitHub/internet down at recovery | ArgoCD cannot render; after 5 min the `original-replicas` fallback scales things back |
| NAS does not boot after SSH poweroff | Wake-on-LAN, then VM start over SSH (tested in Test 1) |

## Backup wake: ESPHome WoL node (idea)

Covers the gap where the hosts are off but the outlets never lost power (cycle failed, or mains came back early). Idea: a
small ESPHome device on a **non-UPS** mains socket. It loses power with the outage and boots when mains returns; while the
UPS-fed network is still up it sends Wake-on-LAN packets, which are harmless to hosts that are already running.

```yaml
# sketch, placeholders only
esphome:
  on_boot:
    priority: -100
    then:
      - delay: 12min        # must be longer than the UPS cycle delay + margin, else it boots hosts just before the cut
      - repeat:
          count: 15
          then:
            - button.press: wol_node_a
            - button.press: wol_node_b
            - button.press: wol_nas
            - delay: 60s

button:
  - platform: wake_on_lan
    id: wol_node_a
    name: "WoL node a"
    target_mac_address: "<mac>"
```

- **Same L2 segment.** A magic packet is a broadcast: the ESP must sit in the same VLAN as the nodes and the NAS. ESPHome
  devices elsewhere (e.g. an IoT VLAN) will not reach them. Verify the VLANs before building.
- **Timing is coupled to the cycle.** The first packet must come after the UPS has cut and restored the outlets.
- **Covers:** the two minis (NIC supports it, see below) and the NAS (WoL enabled in DSM). **Does not cover** the Pi (no WoL; it
  needs a real power loss, so check how it is powered) or the VM (started by DSM VMM autostart once the NAS is up).
- **Make WoL explicit.** The minis' NICs have magic-packet WoL enabled by the driver default; add `WakeOnLan=magic` to the
  systemd link config in ansible so it survives. BIOS-side WoL and AC-restore are not readable from the OS: test live
  (drain one mini, power off, send a packet; unplug and replug power).

## Before anything is built

| Who | What |
|---|---|
| **Test 0** (bench, bulb as load) | Which UPS command cycles the outlets with mains **absent**; its maximum delay; countdown read-back; LB flips at the raised thresholds (`ignorelb`); a driver restart does not cancel a running countdown |
| **Test 1 / 2** (dry-run, agent with safeguards: dead-man alert, phone hotspot, kubeconfig by IP) | Watts saved per rung; real shutdown time per tier (sets delay and thresholds); Longhorn rebuild after the VM goes; Wake-on-LAN + VM start; ArgoCD unfreeze on the small node |
| **You** | BIOS power-on after AC loss on both minis; DSM Power Recovery + VMM autostart; DSM UPS settings and the 2026 safe-mode events; replace the battery before trusting thresholds |
