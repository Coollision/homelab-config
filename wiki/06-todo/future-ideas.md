# TODO — Possible future ideas

[← Back to Home](../Home.md) · Related: [Rejected ideas](../07-rejected/README.md)

> **Status (2026-11-09):** brainstorm backlog. Nothing here is scheduled or built. Each idea was checked against the
> repo and Home Assistant when it was listed, so none duplicates existing work. Promote an idea to its own page
> when work starts.

## Worth exploring

- [x] **Restrict `kubernetes-mcp-server` access**: done 2026-12-24, a NetworkPolicy lets only the internal Traefik
      reach the pod. The laptop keeps working: it goes through the ingress.
- [ ] **Backup restore drill**: a scheduled job that restores a CNPG database and a Longhorn volume into a scratch
      namespace and checks the data. No restore has ever been tested (only the disabled `dr-test` chart exists), and
      CNPG has no WAL or logical backups, only Longhorn volume backups to the NAS.
      2026-12-24: not now, stays open.
- [ ] **UniFi Poller → Grafana**: network, client and WAN metrics next to the cluster dashboards.
      Related, decided 2026-11-28: a **Grafana dashboard from the UniFi syslog in Loki** is welcome (events: roaming and
      auth per AP, firewall blocks per rule, link changes, gateway memory), but **no new alerts** from it (see the alert
      policy in `.claude/rules/alerts.md`). To research first: is SNMP worth enabling next to it? SNMP is off on the home
      console. It would only add per-port counters and device CPU/memory, while UniFi Poller (API) also gives clients,
      radios and WAN, so compare both before enabling anything.
- [ ] **Technitium query analytics**: top clients, blocked domains and query trends from the DNS cluster.
- [ ] **IoT honeypot canary**: a fake IoT host on the IoT VLAN that alerts on any contact.
- [ ] **BabyBuddy wake-window insights**: derive wake windows from the logged sleep data.
- [ ] **Weekly house digest**: one summary message a week (energy, alerts, device health).
- [ ] **BLE proxies + Bermuda**: room-level presence from Bluetooth.
- [ ] **Paperless-ngx**: document scanning and archive.
- [ ] **ntfy**: self-hosted push notifications for alerts and automations.
- [ ] **Household inventory: Kept trial** (2027-01-02): [Kept](https://github.com/keptinventory/kept) runs from the
      `tests` branch (`tests/apps/kept`, internal only, secrets in Vault `kv/workload/apps/kept`). It was picked over
      Homebox for recurring maintenance. Open: fork and add a Dutch translation (ask upstream before a pull request),
      then run that build; decide on promotion to `workload/apps/kept` (same namespace, so the data stays).
- [ ] **HA event flight recorder**: keep a short rolling log of events around an incident for later replay.
- [ ] **CrowdSec + Traefik bouncer**: behaviour-based blocking of abusive IPs on the public entrypoints. Traefik is
      the only ingress and already runs a Yaegi plugin (Sablier), so the bouncer fits as a second plugin middleware
      fed by a CrowdSec LAPI in the cluster. Needs the real client IP to survive the proxy chain (Traefik uses
      `externalTrafficPolicy: Local` and trusted forwarded-header IPs today), a memory check on the small nodes,
      and a list of local ranges to never ban.
- [ ] **Kyverno**: policy engine for guardrails the GitOps repo cannot enforce on its own (required resource
      limits, no `latest` tags, no privileged pods, required labels), starting in audit mode. Check admission
      webhook memory on the small nodes and make sure a Kyverno outage cannot block ArgoCD syncs
      (`failurePolicy: Ignore`).
- [ ] **Zigbee2MQTT down alert from MQTT state**: alert when the bridge reports offline on `zigbee2mqtt/bridge/state`
      while its pod is still Ready (the pod alerts and the Mosquitto client-count alert do not catch that). Nothing in
      Home Assistant uses the bridge connection entity today. Options: an HA automation on the bridge connection
      binary sensor (offline for 2+ min), or a Prometheus/Grafana rule if the state is exported. Clean up the ~174
      `unavailable` entities before adding any "unavailable count" alert.
      Decision 2026-11-20: alert via Prometheus + Alertmanager like every other cluster alert, not an HA automation (HA down = no alert).
      Blocker: nothing exports the bridge state (mosquitto-exporter only reads `$SYS`), and an extra exporter would not catch a hung Z2M that keeps its MQTT connection, so it is not worth a new component yet. Revisit if a real stuck-Z2M signal exists (e.g. a Z2M health or last-message-age metric).

- [ ] **Restart pods when a Vault secret changes** (asked 2026-12-31): a general fix for all apps. A
      `checksum/secret` annotation does not work here: Helm hashes the `<secret:kv/...>` placeholder before
      argocd-lovely-plugin fills in the value, so the hash never changes and the pod needs a manual
      `kubectl rollout restart`. First candidate: [Stakater Reloader](https://github.com/stakater/Reloader), which
      watches the rendered Secret in the cluster (not deployed today). Seen on the `guest-wifi` branch after rotating
      its portal secret.

## Dated items and decisions

- [x] **Usenet (Eweka) + Spotweb for Dutch and kids content.** Done 2026-11-28: the Eweka account was bought in the Black
      Friday deal and SABnzbd (plus qBittorrent) runs as a trial from the `tests` branch, see
      [Media stack](../03-media-stack/overview.md#download-clients). Left: promote the trial apps from `tests` and retire
      Download Station once its queue is empty.
- [x] **ESPHome 2026.9.0 OTA migration: the Christmas-village device.** Done 2026-12-16: `kerstdorp` (2025.12.6) got a
      one-time plaintext OTA with its legacy `ota: password:` (taken from the device's git history), then a second OTA
      with `encryption:` restored. Now on 2026.11.3, encrypted OTA, config hash matches, HA entities are back.
- [ ] **Storage operator leftovers** (from the 2026-10-31 build report; check each against the live chart first): pin the
      `crazymax/samba` image (rolls the SMB pod), reconcile the Service in place instead of create-only, drop the
      deprecated config keys and the polling mode, remove the unused reclaimer webhook value, and decide whether the
      reclaimer should ever keep the claim name instead of clearing the whole `claimRef` (needs a check that nothing
      relies on another PVC picking up a released PV).

- [ ] **IP allowlist on the aws-tunnels database routes** (noted 2026-12-24): add a `MiddlewareTCP` allowlist to the
      three `IngressRouteTCP`s (dev, preprod, prod; see [AWS proxies](../04-apps/aws-proxies.md)), which have no
      middleware today. Leave for now, fix when I feel like it. The routes are not in this branch's charts (the
      operator manages them), so check where the middleware has to be set.

## Waiting on hardware

- [ ] **Local LLM stack** (Open WebUI plus a model, HA conversation agent, wiki Q&A, alert triage): waits for a Mac
      Studio M1 Max. The current nodes only fit 1-4B models and the iGPU is already used by Whisper. Benchmark it like
      the [voice benchmark](../02-smarthome/voice-benchmark.md) when the hardware arrives.
- [ ] **Smarter heating optimiser**: after the TRVs are installed and maintenance is done.

## Already ruled out

Do not re-propose: spoken announcements, cluster cost per app, Spoolman, Mealie, garden sensing, Immich (Synology
Photos is enough), nursery sensors, energy dashboard / peak alerts / waste / mailbox / window notifications (all done),
dynamic pricing and presence-based modes (done with n8n workflows and price checks), blackbox probes (parked on
purpose).

- **Grow the Prometheus volume to 25Gi** (asked 2026-12-24; it sits at ~91% with 35d retention). Order
  matters: Longhorn rejects a larger `spec.size` on the Volume while the PVC still requests 20Gi. First
  `kubectl -n monitoring patch pvc monitoring-prometheus-prometheus-monitoring-promstack-0 --type merge -p
  '{"spec":{"resources":{"requests":{"storage":"25Gi"}}}}'`, then merge the size change (`storage` entry and
  the Prometheus `volumeClaimTemplate` in `system/monitoring/monitoring/values.yaml`) right away, and check
  the filesystem size; restart Prometheus once if it did not grow.
