# HomeLabConfig Wiki

This is the internal wiki for this repository: a k3s cluster fully managed by ArgoCD,
running on a small fleet of nodes at home. Everything the cluster runs — from DNS to
Home Assistant to a media stack — is declared here in Git and reconciled automatically.
This wiki explains **how it's built, why it's built that way, and how to operate it.**

> **Docs vs. this wiki:** the pre-existing `docs/` folder holds narrow runbooks for
> specific one-off procedures (DNS bootstrap, a Flannel IPAM bug, the HA→CNPG migration).
> This `wiki/` folder is the map of the whole system — start here, and follow links out
> to `docs/` when a page points you at a detailed runbook.

## Start here

- **New to this repo?** Read [Setup → Bootstrap](00-setup/bootstrap.md) first — it walks
  through how a blank node becomes a working cluster node, and how the cluster then
  bootstraps ArgoCD, which takes over everything else.
- **Want the "why", not just the "what"?** Read [History & Evolution](05-operations/history.md) —
  a narrative of how this repo grew from a flat 2024 layout into its current shape, mined
  from ~1900+ commits.
- **Something's broken?** Go straight to [Known Issues & Troubleshooting](05-operations/known-issues.md) —
  every hard-won lesson from real incidents, organized by symptom.
- **Need a command, not an explanation?** [Ansible cheat sheet](05-operations/ansible-cheatsheet.md) ·
  [kubectl / cluster cheat sheet](05-operations/kubectl-cheatsheet.md)

## Map of the wiki

### 00 · Setup
How a bare machine becomes a cluster node, and how the cluster bootstraps itself.

| Page | Covers |
|---|---|
| [Bootstrap](00-setup/bootstrap.md) | Preseed → Ansible → k3s → Helm bootstrap of storage/Vault/ArgoCD |
| [Ansible](00-setup/ansible.md) | Every role, what it does, inventory groups |
| [GitOps structure](00-setup/gitops-structure.md) | `argocd/`, `applications/`, `lib/` — how the "app of apps" tree works |

### 01 · Platform
The infrastructure layer every workload depends on — all under `system/`.

| Page | Covers |
|---|---|
| [Networking](01-platform/networking.md) | MetalLB, Multus/VLANs, Traefik, Cloudflare Tunnel, Technitium DNS |
| [Storage](01-platform/storage.md) | Longhorn, the SMB operator, NFS, PV reclaimer |
| [Secrets — Vault](01-platform/secrets-vault.md) | Vault, auto-unseal, the `<secret:...>` templating scheme |
| [Databases](01-platform/databases.md) | CloudNativePG, and the shared-Postgres pattern used everywhere |
| [Observability](01-platform/observability.md) | kube-prometheus-stack, Loki/Alloy, SNMP, dashboards |
| [Cluster housekeeping](01-platform/cluster-housekeeping.md) | Keel, Reloader, Sablier scale-to-zero, NFD/descheduler |
| [K3s memory](01-platform/k3s-memory.md) | What the control plane uses, `GOGC`, removed CRDs, how to measure |
| [Registry mirror](01-platform/registry-mirror.md) | Zot on the NAS: pull-through cache for every registry, logins, retention |
| [DNS](01-platform/dns.md) | Split-horizon design, Technitium cluster, Cloudflare view, enforcement, audit gaps |
| [Certificates](01-platform/certificates.md) | cert-manager + the Cloudflare DNS-01 wildcard cert |
| [cert-push](01-platform/cert-push.md) | Daily job that pushes the wildcard to the NAS and UniFi console and verifies what they serve |
| [Power — NUT](01-platform/power-nut.md) | UPS monitoring, PeaNUT dashboard, planned auto-shutdown |
| [Routed IPTV](01-platform/iptv.md) | Proximus TV on its own UniFi VLAN/zone: WAN2 on the ISP box LAN, IGMP proxy, multicast→unicast over WiFi mesh + watchdog |

### 02 · Smart Home
Home Assistant and everything wired into it — all under `workload/smarthome/`.

| Page | Covers |
|---|---|
| [Home Assistant](02-smarthome/home-assistant.md) | The core app, VLANs, DB, ingress |
| [Matter & Thread](02-smarthome/matter-thread.md) | matter-server, thread-border-router, mDNS reflector, the fragile mesh |
| [UniFi Matter sync (n8n)](02-smarthome/unifi-matter-sync.md) | n8n workflow (daily + manual): sync Home Assistant names into UniFi's Matter nodes and enrol missing Thread devices |
| [Zigbee](02-smarthome/zigbee.md) | Zigbee2MQTT, Mosquitto MQTT broker |
| [ESPHome](02-smarthome/esphome.md) | Firmware dashboard, VLAN40 mDNS discovery |
| [Voice](02-smarthome/voice.md) | Whisper (STT) + Piper (TTS) |
| [Automation & MCP](02-smarthome/automation-mcp.md) | n8n, ha-mcp, kubernetes-mcp-server |
| [Smarthome database](02-smarthome/database.md) | The shared CNPG cluster backing HA + n8n |

### 03 · Media Stack
The Radarr/Sonarr/Prowlarr automation pipeline — `workload/arr-stack/`.

| Page | Covers |
|---|---|
| [Overview & topology](03-media-stack/overview.md) | Request flow, every app, the shared DB and NFS libraries |
| [Music](03-media-stack/music.md) | Music Assistant (Sonos, Spotify), slskd, the legacy library and its tag cleanup |

### 04 · Apps
Everything else — `workload/apps/`, `workload/databases/`, `workload/secrets/`, `workload/proxies/`.

| Page | Covers |
|---|---|
| [Misc apps](04-apps/misc-apps.md) | BabyBuddy, CloudBeaver, Vaultwarden, WordPress, the wedding geocache site |
| [Homepage](04-apps/homepage.md) | Landing-page dashboard, auto-discovered from IngressRoute annotations |
| [AWS proxies](04-apps/aws-proxies.md) | aws-tunnels — SSM-based tunnels into AWS |
| [Guest Wi-Fi approval](04-apps/guest-wifi.md) | Slack-approved guest network; code in the orphan branch `guest-wifi` |

### 05 · Operations

| Page | Covers |
|---|---|
| [History & Evolution](05-operations/history.md) | How this repo got here — narrative from commit history |
| [Known Issues & Troubleshooting](05-operations/known-issues.md) | Every real incident and its root cause, by symptom |
| [Ansible cheat sheet](05-operations/ansible-cheatsheet.md) | Ad-hoc commands: uptime, reboot, facts, targeting a subset of nodes |
| [kubectl / cluster cheat sheet](05-operations/kubectl-cheatsheet.md) | Draining nodes, restarting crashy pods, ArgoCD cache-busting, Sablier status |

### 06 · TODO
Planned work that is not built yet. Pages move to their normal section once done.

| Page | Covers |
|---|---|
| [Music stack](06-todo/music-stack.md) | First-rollout checklist, library cleanup run, slskd trial, deferred intake tooling |
| [k3s tuning](06-todo/k3s-tuning.md) | Faster image pulls, graceful node shutdown, system-upgrade-controller + the KillMode question |
| [zram](06-todo/zram.md) | Compressed swap on the nodes: researched, not worth it now; pro/con, gain estimate, canary plan, dashboard |
| [Power outage follow-up](06-todo/power-outage-followup.md) | Findings of the outage of 2026-12-30, sorted from urgent to cosmetic: UPS timing, images, shutdown hang, Pi clock, NAS disk |
| [UPS shutdown — one-page plan](06-todo/ups-shutdown-overview.md) | Readable summary with flow diagrams, tiers, triggers, recovery and the open decisions |
| [UPS graceful shutdown](06-todo/ups-graceful-shutdown.md) | Reviewed design: staged load shedding, label tiers, data-safe shutdown, UPS cycle + auto-recovery |
| [Bazarr subtitle gaps](06-todo/bazarr-subtitle-gaps.md) | Missing Dutch subtitles: investigate Lingarr, provider cleanup, optional Whisper |
| [Sleeping-volume backups](06-todo/longhorn-sleeping-volume-backups.md) | Scale-to-zero volumes (esphome, ha-mcp, vscode-server, cloudbeaver) are skipped by Longhorn backups: manual backup now, esphome git remote, recurring approach |
| [Recurring checks](06-todo/recurring-checks.md) | Things to look at from time to time with a due date: NAS NVMe wear and latency every 4 months (next 2027-03-23) |
| [Future ideas](06-todo/future-ideas.md) | Vetted backlog: UniFi Poller, ntfy, Paperless, BLE presence; hardware-gated LLM + heating |
| [UniFi OS 6 re-check](06-todo/unifi-os6-recheck.md) | After the console update: does UniFi's mDNS proxy still re-publish? Is `mcast_to_unicast` still needed / does the watchdog still run? |
| [Windmill pilot](06-todo/windmill-pilot.md) | Possible n8n replacement (Go/Python): free-tier findings, RAM + isolation checks, pilot plan |
| [Claude agent gateway](06-todo/claude-agent-gateway.md) | Claude on the cluster: a Remote Control pod for phone sessions (v1 testing, `tests` branch) plus a small always-on gateway (HA chat with tool-call passthrough experiment, transcript clean-up); operator in v2, Slack editing parked |
| [Claude cluster sessions, hardening](06-todo/claude-sessions-hardening.md) | Decisions of the 2026-12-31 review in three phases: Vault policy and audit, sizing, keys on demand, scratch namespace and database, SSH certificates; plus later investigations |
| [Claude browser login](06-todo/claude-browser-login.md) | Log in to websites with Vaultwarden credentials on request: waiting for phone approval in Bitwarden Agent Access |
| [Internal HTTPS and SSH keys](06-todo/internal-https-ssh-keys.md) | HTTPS for the last HTTP-only UIs (Vault, monitoring, Traefik, Tautulli); personal SSH keys in Vaultwarden, still distributed by Ansible |
| [Remote site packet loss](06-todo/remote-nas-night-load.md) | Nightly Hyper Backup probably fills the site link, so the remote NAS looks unreachable; update the PC inventory after the Pi worker pod limit change; volumes backed up twice |

### 07 · Rejected
Ideas that were looked at and deliberately not built, with the reasoning.

| Page | Covers |
|---|---|
| [Remote-access proxy](07-rejected/remote-access-proxy.md) | Why a browser-only mTLS forward proxy lost (locked-down corporate client); spike findings and the parked NAS real-IP idea |
| [Spegel embedded registry](07-rejected/spegel-embedded-registry.md) | Why k3s' peer-to-peer image mirror lost to a local NAS mirror |
| [Single sign-on](07-rejected/sso.md) | Why full SSO isn't worth it, and why an external-only auth gate is parked |

## The one-paragraph mental model

Three physical/VM nodes run k3s (one control-plane node, two workers — see the
[Ansible page](00-setup/ansible.md) for the DNS-name-vs-k3s-name split). Ansible turns a
bare Debian install into a joined k3s node and nothing more; **everything above the OS is
Git.** ArgoCD watches this repo and, via three `ApplicationSet`s
([GitOps structure](00-setup/gitops-structure.md)), turns every `system/<ns>/<app>` and
`workload/<ns>/<app>` directory into a running Kubernetes app — the **namespace is
literally the folder name.** Almost no app hand-writes Kubernetes YAML: three tiny Helm
*library* charts in `lib/` (`shared-lib`, `arr-lib`, `longhorn-storage-lib`) turn a
`values.yaml` file into a Deployment/StatefulSet + Service + Ingress + storage + secrets,
so each app's chart is just data. Secrets never live in Git — every `values.yaml` points
at a Vault path (`<secret:kv/data/...>`), resolved at render time by an ArgoCD plugin
sidecar. On top of that platform, three workload families run: a **smart-home stack**
(Home Assistant + Matter/Thread + Zigbee + voice), a **media-automation stack**
(Radarr/Sonarr/Prowlarr/Lidarr plus the music stack), and a grab-bag of **standalone apps**.
