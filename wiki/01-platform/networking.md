# Networking

[← Back to Home](../Home.md) · Platform: [Storage](storage.md) · [Secrets](secrets-vault.md) · [Cluster housekeeping](cluster-housekeeping.md)

Networking is the most-tuned, most-incident-prone part of this platform — see
[Known Issues](../05-operations/known-issues.md) for the long tail of things that have
gone wrong here. This page covers the steady-state design.

## The pieces, and how traffic actually flows

```text
Internet ──▶ Cloudflare Tunnel ──▶ "external" Traefik ──▶ ingress objects opting into
                (cloudflared)         (2nd instance)        ingressClass: traefik-external

LAN/VLAN5 ──▶ MetalLB LB IP ──▶ "internal" Traefik ──▶ every normal IngressRoute
                                  (the main one)

IoT devices (VLAN 40) ──▶ Multus MACVLAN leg on the relevant pod ──▶ e.g. matter-server,
                                                                        ESPHome, mdns-reflector
```

### MetalLB — `system/metallb-system/metallb`
Plain **L2 mode** (FRR/BGP explicitly disabled) — one `IPAddressPool` + `L2Advertisement`.
This is what hands out LoadBalancer IPs to the internal Traefik, the NUT UPS server, and
anything else needing a real LAN IP.

### Multus — `system/kube-system/multus`
The enabling layer for **secondary network interfaces per pod**. Deployed as a thick-plugin
DaemonSet with delegate plugins `macvlan`, `dhcp`, `ipvlan`, `sbr` (source-based routing),
`tuning`. Any pod that needs to be L2-adjacent to a VLAN — to do mDNS discovery, to talk
Thread, to reach IoT devices directly — gets a `net1`/`net2` MACVLAN leg defined in its
`shared-lib` `multusNetworks` values block.

**The MAC-addressing convention** (`lib/shared-lib/templates/_multus.yaml`): every stub MAC
follows `02:{40|05}:67:9d:64:XX` — second octet `40` = VLAN 40 (IoT), `05` = VLAN 5
(Intern) — so you can tell which VLAN a pod's stub belongs to at a glance in the UniFi
client list. See [Matter & Thread](../02-smarthome/matter-thread.md) and
[ESPHome](../02-smarthome/esphome.md) (and [Music Assistant](../03-media-stack/music.md), which uses a
VLAN 5 leg to reach Sonos) for concrete users of this pattern, and
[Known Issues](../05-operations/known-issues.md#multus-dhcphostname-is-a-dead-end) for why
naming these stubs needs a UniFi alias, not the chart's `dhcpHostname` field.

**Delegate plugins live in `/var/lib/rancher/k3s/data/cni`, never in `data/current/bin`.** An init
container installs them when a Multus pod starts, and skips the download when this version is
already there (see [the cold-boot deadlock](../05-operations/known-issues.md#multus-cold-boot-deadlock)). `data/current` points to a new directory after
every k3s upgrade, so plugins installed there are gone until Multus restarts: running pods keep
working, but every new MACVLAN pod hangs in `ContainerCreating` with `macvlan: no such file or
directory`. k3s keeps extra files in `data/cni` across upgrades. The `kube-multus` container
mounts the whole `data` directory, because the k3s plugins in `data/cni` are absolute symlinks into
the versioned directory; without that mount no new pod on the node gets a network.

**IPv6 RA tuning is chained automatically.** k3s enables IPv6 forwarding on the node and pods
inherit it, so the kernel ignores Router Advertisements unless `accept_ra=2`; without that a
MACVLAN leg never gets its SLAAC address. `_multus.yaml` therefore always chains a `tuning`
plugin that sets `accept_ra=2` on the leg. Set `acceptRa: false` on a network to opt out.

**The `sbr` chained plugin is load-bearing, not optional.** Without it, a MACVLAN's DHCP
lease installs a *competing default route*, hijacking the pod's egress and breaking access
to cluster DNS/the internet. `sbr` confines that VLAN's routes to a separate source-keyed
routing table so `eth0` stays the default route. This bit ESPHome specifically (see
[Known Issues](../05-operations/known-issues.md#esphome-vlan40-mdns-oom)).

### Traefik — `system/kube-system/traefik` (internal) and `system/kube-system/cloudflare-tunnel` (external)
Two separate Traefik instances exist on purpose:

- **Internal Traefik** gets a MetalLB LB IP and serves every normal in-cluster Ingress.
  It carries the default TLS cert (the cert-manager wildcard, see
  [Certificates](certificates.md)) and the Sablier scale-to-zero Traefik plugin (see
  [Cluster housekeeping](cluster-housekeeping.md)).
- **Cloudflare Tunnel** (`cloudflared`, 2 replicas) terminates the tunnel from Cloudflare's
  edge and forwards everything to a **second, dedicated "external" Traefik instance**
  (aliased `traefik-external`). Only ingress objects that explicitly opt into
  `ingressClass: traefik-external` are internet-reachable at all — everything else is
  internal-only by default. This second Traefik also carries the Sablier plugin, so
  externally-exposed scale-to-zero apps (e.g. BabyBuddy) still wake correctly through this
  extra hop.
  Renovate updates these apps daily and everything else weekly: a newly exposed app has to be
  added to the internet-facing rule in `renovate.json`.

### Technitium DNS — `system/dns/technitium`
A clustered, ad-blocking, authoritative DNS server (primary + secondary in-cluster, plus
a tertiary Docker container on the NAS as a manual break-glass). The full non-obvious
config — MACVLAN-only communication, DANE/TLSA cert validation, catalog-zone notify
inheritance, IPv6 recursion ACLs — is substantial enough to live entirely in
[Known Issues → Technitium](../05-operations/known-issues.md#technitium-dns-cluster). The
short version (the overall split-horizon/Cloudflare picture is on the [DNS page](dns.md)): **every DNS-cluster node talks over its VLAN 30 MACVLAN IP, never a
ClusterIP or node IP**, because the off-cluster NAS node can't route to Kubernetes
ClusterIPs and the API won't let a primary's advertised IP change after init.

## VLAN map (as encoded in the repo)

| VLAN | Role | Who's on it |
|---|---|---|
| 5 | Intern | Home Assistant, matter-server (2nd leg), thread-border-router (2nd leg, mDNS only), mdns-reflector |
| 30 | Servers | Technitium DNS cluster, Mosquitto's LoadBalancer IP |
| 40 | IoT | matter-server (primary), thread-border-router (primary/Thread backbone), mdns-reflector, ESPHome |
| 60 | VPN-only | qBittorrent, SABnzbd, slskd (one MACVLAN leg each); the gateway routes the whole VLAN through the VPN client, see [VPN-only VLAN](#vpn-only-vlan) |
| 120 | TV | Proximus TV decoders (routed, own firewall zone, IGMP proxy via a 2nd WAN) — not cluster-related, see [Routed IPTV](iptv.md) |

The **mdns-reflector** (`workload/smarthome/mdns-reflector`) exists purely to bridge
mDNS announcements between VLAN 40 and VLAN 5, so phones on the LAN can discover IoT
devices. Its implementation choice (a dumb L2 repeater, not a re-publishing responder) is
the single most important lesson from the Matter mesh's history — see
[Known Issues → the mDNS reflector conflict loop](../05-operations/known-issues.md#mdns-reflector-must-not-re-publish).

## One uplink name on every node {#uplink-name}

Every cluster node calls its primary NIC `uplink0` (the VLAN sub-interfaces are `vlan40` / `vlan5` everywhere too). Anything
that sits directly on the uplink therefore uses one value on every node: the Technitium macvlan legs (VLAN 30 is untagged, so
there is no sub-interface to attach to), `k3s_flannel_iface` and the `parent_interface` of the VLAN trunk. Before this, the
name was `enp1s0` / `enp3s0` / `eth0` per host, and a pod scheduled on a node with another name got `Link not found`.

- **How it is pinned:** the Ansible role `uplink_name` writes `/etc/systemd/network/10-uplink.link`, which matches the NIC by
  its *permanent* MAC (VLAN sub-interfaces share the parent's MAC, a plain MAC match would rename them too) and sets
  `Name=uplink0`. udev applies it at boot, independent of ifupdown, networkd or NetworkManager, so a network-stack change
  or Debian upgrade keeps the name. MAC, DHCP lease and the router reservation are untouched.
- **Staying uniform:** `uplink_name`'s `guard` phase is read-only and runs in every playbook that can introduce drift. It
  asserts the inventory (flannel + trunk parents) says `uplink0`, the `.link` file exists, and, on a running node, that the
  default route and flannel use `uplink0`.

  | Playbook | When the guard runs |
  |---|---|
  | `node_setup.yml` | a new node without k3s is pinned and rebooted once; a *live* unpinned node is refused (use `uplink_name.yml`) |
  | `k3s_setup.yml`, `vlan_trunk_setup.yml` | before any k3s or VLAN config is written |
  | `cluster_update.yml`, `distro_upgrade.yml` | static part before the drain, full check after the reboot and **before uncordon** |

- **Changing an existing node** (only needed if a node is ever found unpinned): `uplink_name.yml` stages it one node per run,
  then `cluster_update.yml -e node_update_force_reboot=true` reboots it drained; `-e uplink_name_phase=verify` checks it.
  Cleanup of the old-name fallback config is `-e uplink_name_phase=cleanup -e uplink_legacy_name=<old>`. See
  [Ansible](../00-setup/ansible.md).
- Prometheus network series use `device="uplink0"`; graphs from before the cutover (2026-10-30) carry the old names.

## Host network stack: systemd-networkd {#network-stack}

The x86 cluster nodes run **systemd-networkd** (moved off ifupdown on 2026-10-30/31); `networking.service` is disabled
and `/etc/network/interfaces` holds only `lo`. The Raspberry Pi node stays on NetworkManager. The reason was the DHCP
client, not ifupdown: ISC dhclient is end-of-life and Debian 13's ifupdown prefers `dhcpcd`, which sends a different
client identifier. networkd settles that with one line.

- **Uplink** (`10-uplink.network`, matches the pinned `uplink0`): `DHCP=ipv4` (IPv6 stays RA-only, as before),
  `ClientIdentifier=mac` (the router reservation is keyed on the MAC, so the lease and IP do not change),
  `KeepConfiguration=dhcp-on-stop`, and `RequiredForOnline=routable` + `RequiredFamilyForOnline=ipv4` (see the boot-order
  note below).
- **VLAN legs:** `vlan40` / `vlan5` from `vlan_trunk_interfaces`, same file names and templates as the `vlan_trunk` role,
  with no node IP and no IPv6 (`LinkLocalAddressing=no`, `IPv6AcceptRA=no`). Only pods use them, through macvlan children.
  Each leg also needs a `VLAN=<name>` line in `10-uplink.network`, or it is gone after a reboot. The `vlan_trunk` role
  adds that line; before 2026-12-25 it did not, and `vlan60` was missing after the first reboot.
- **Kubernetes links stay unmanaged:** a `networkd.conf.d` drop-in sets `ManageForeignRoutes=no`,
  `ManageForeignRoutingPolicyRules=no` and `ManageForeignNextHops=no`; there is no catch-all `[Match]`, so `cni0`,
  `flannel.1`, `veth*` and macvlan children are untouched.
- **DNS:** `systemd-resolved` provides the stub (`/etc/resolv.conf` is a symlink to it) with mDNS and LLMNR **off** so it
  cannot clash with the mDNS reflector or Matter on UDP 5353. k3s hands the kubelet resolved's upstream file, not the stub.
  NTP from DHCP is native (`UseNTP=yes`).
- **k3s node IP is pinned** (`node-ip` in the k3s config, from `host_ip_address`), so the node/etcd address never depends
  on which address comes up first.

**Rolling it out** (role `networkd_migrate`, playbook `networkd_migrate.yml`, one node per run with `--limit`, shared
cluster-side maintenance lock):

- **Phases** (`-e networkd_migrate_phase=...`): `stage` (default; renders the networkd files into a staging dir, backs up
  the ifupdown / `resolv.conf` state, writes the revert script and timer; nothing live changes), `cutover` (drain, arm
  the revert timer, install `systemd-resolved`, swap the stack, reboot, then `finish`), `finish` (gates, cancel the
  timer, uncordon, wait for pods and Longhorn; also the way to resume after a gate failed once the node is healthy),
  `verify` (read-only gates), `revert` (restores ifupdown and `resolv.conf`, reboots), `cleanup` (drops the revert unit,
  backups and state dir once the rollout has proven stable).
- **Confirmation:** `cutover`, `revert` and `cleanup` need `-e networkd_migrate_confirm=<inventory hostname>`.
- **Safety net:** a reboot-surviving revert timer fires 15 minutes after the *next boot* unless the gates cancelled it.
- **Drain:** the cutover cordons and drains (same cycle as `cluster_update.yml`, including CNPG maintenance windows for
  pinned single-instance clusters), refuses on degraded Longhorn, and uncordons after the gates pass. On any failure the
  node stays cordoned.
- **Gates:** same IPv4 and gateway, default route and DNS, networkd manages only the uplink and VLANs, no node IPv6 on the
  VLANs and only the uplink has a default route, flannel present, k3s InternalIP is the uplink IPv4, node Ready.
- **Order:** the VM node, then the VLAN/Multus node, the control-plane node last (about 5 minutes without an API server;
  take an etcd snapshot and copy it off the node first). The netboot restore of a bare-metal node has never been tested:
  do not count on it as a fallback.

Lessons from the rollout, each also in [Known Issues](../05-operations/known-issues.md#node-stack-gotchas):
`wait-online` is satisfied by a SLAAC IPv6 address alone, so k3s can start before the DHCPv4 lease and pick the IPv6;
installing the `systemd-resolved` package replaces `resolv.conf` with a stub symlink immediately; and a mis-templated
`KillMode` made every k3s restart kill all containers on the node.

## Updating the UniFi gateway console {#unifi-console-update}

A UniFi OS update reboots the gateway, so **every VLAN loses routing, DHCP, DNS redirect and the
site-to-site tunnel for roughly 5-15 minutes**, and the camera/NVR app on the same console stops
recording meanwhile. Nothing in the cluster needs a drain (k3s tolerates a short network loss; the
nodes keep their static addressing), but do not run it while another maintenance task is in flight.

**What lives on the console and can be lost or reset**

| Thing | Where documented | After the update |
|---|---|---|
| TV multicast→unicast watchdog (`/data/custom/tv-m2u`) | [IPTV](iptv.md#keeping-it-on-the-watchdog) | Check the timer is active; if not, `sh /data/custom/tv-m2u/install.sh` |
| IGMP proxy / WAN2 for the ISP box LAN | [IPTV](iptv.md) | Live TV on both decoders |
| Thread static IPv6 route + Matter/mDNS settings | `workload/smarthome/thread-border-router/values.yaml` | Route still present; Matter devices available in HA |
| DNS DNAT redirect rules (all VLANs/VPNs) | [DNS](dns.md) | A non-Technitium `dig` from a LAN client still answers from Technitium |
| Technitium static DHCP leases + IPv6 ULA / extra advertised IPs | [DNS](dns.md) | Both DNS pods keep their addresses |
| Zone-based firewall policies, IPS suppressions, SSH toggle | repo has none; config snapshot taken before the update | Policy order/chain names may change in a major release; confirm the SSH-scan IPS suppression survived; spot-test one allow per zone pair (TV → media server, Servers → NAS) |
| Site-to-site (SD-WAN) tunnel to the family site | [Observability](observability.md) (SNMP) | Tunnel status connected; NAS SNMP `up` |
| Smart Queues on both WANs (tunnel bufferbloat fix) | [Known issues](../05-operations/known-issues.md) | Still enabled with the tuned rates |
| Anything running from the gateway's RAM disk (`/dev/shm`: ad-hoc traffic recorders, captures) | operator notes | Lost on reboot: collect and copy it off **before** updating; kernel packet counters also reset to 0 |
| UniFi syslog to Loki, Homepage widget API key, HA integration | [Observability](observability.md) | Logs flowing, widget loads, HA UniFi trackers update |

**Procedure**

1. Pre-checks (all read-only): cluster nodes Ready and ArgoCD apps Healthy; no Longhorn volume degraded;
   tunnel status connected; all UniFi devices online (an already-offline device is not the update's fault, note it).
2. Take a **fresh console backup** in the UniFi UI (the auto-backup may be days old) and save a config
   snapshot via the API (networks, routes, firewall policies, NAT, settings, clients; strip secret fields).
3. Update the console during a quiet window (not 04:15-05:45 backup window; not the nightly Plex/Hyper Backup bump).
4. Post-checks: the table above, then `kubectl get pods -A | grep -v Running`, HA repairs, NAS SNMP.
5. Update switches/APs **separately and afterwards**, one at a time, never in the same step as the console.

**Rollback:** not verified. Assume a major-version jump is one-way and that going back means reinstalling the
previous firmware and restoring the console backup. That is why step 2 is not optional.

## Design rationale worth keeping in mind

- **Why a second Traefik instance for the tunnel, instead of one Traefik with two
  entrypoints?** Isolation: the external path (internet-facing) and internal path
  (LAN-only) are fully separate Deployments, so an internal-only app can never
  accidentally become internet-reachable just by a routing mistake — it has to explicitly
  opt into the external ingress class.
- **Why MACVLAN and not a CNI overlay for IoT traffic?** mDNS and Thread border-router
  discovery are fundamentally L2 protocols; an overlay network (Flannel) can't participate
  in VLAN-scoped multicast the way a MACVLAN leg — a real, VLAN-tagged NIC as far as the
  switch is concerned — can.

## VPN-only VLAN (VLAN 60) {#vpn-only-vlan}

A dedicated VLAN whose whole subnet the UniFi gateway routes through a WireGuard VPN client (policy-based route with
Kill Switch). The download clients (`qbittorrent`, `sabnzbd`, `slskd`) get a MACVLAN leg on it (`multusNetworks`,
parent `vlan60`, node label `vlan60-trunk=true` on every node that carries the VLAN trunk) so their internet traffic
never shows the home address.

- **Firewall:** its own custom zone. Out of it only DNS to the resolvers and the internet are allowed; Gateway, Servers,
  Internal, IoT and TV are blocked, IPv6 is blocked, and DoT/DoQ plus public resolvers are blocked like on the other VLANs.
  The per-VLAN DNS redirect also exists for it. Use `<vpn-vlan-subnet>` in docs; the real values live in the UniFi config.
- **Pod routing:** no `sbr`. The DHCP lease installs the VLAN default route on `net1`; an init container (`vpn-route`,
  `NET_ADMIN`) keeps the pod and service ranges on `eth0` and removes `eth0`'s default route. A pod without a working
  VLAN leg therefore has no way out (fails closed). The downloads share is mounted by the kubelet, so it needs no pod route.
- **Limits:** inbound is not possible (no port forwarding at the provider), so torrent seeding and Soulseek sharing are
  passive-only. DNS lookups still go through the cluster resolver and leave via the home connection (names only).
- **Operational rule:** the gateway fails **open** if the VPN client is disabled or deleted (the route and its marks are
  removed and the VLAN uses the normal WAN). Scale the three pods to 0 before touching the VPN client.
- **Node role gotcha:** on NetworkManager-managed nodes the `vlan_trunk` role used to delete and re-add the VLAN
  connections on every run, killing the macvlan legs of the pods on that node; fixed by comparing without a trailing space.
