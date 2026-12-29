# TODO: follow-up of the power outage of 2026-12-30 {#power-outage-followup}

[← Back to Home](../Home.md) · Related: [UPS one-page plan](ups-shutdown-overview.md) · [UPS graceful shutdown](ups-graceful-shutdown.md) · [Known issues: pods without `net1`](../05-operations/known-issues.md#multus-cold-boot-deadlock)

> **Status (2026-12-30):** everything recovered, no database damage found in the logs. Open points below, most important first.
> Already done: Multus starts without internet or DNS; the NAS resolver and netboot containers have restart policy `unless-stopped`.

## What happened (local time)

| Time | Event |
|---|---|
| 01:28:25 | Mains lost |
| 01:36 | Manual shutdown started: databases stopped first, then the nodes in stages |
| 01:36:58 | NAS starts DSM safe mode |
| 01:39:45 | UPS reports low battery, still claiming > 70 % charge shortly before |
| 01:40:20 - 01:41 | UPS empty: **about 12 minutes** of real runtime at ~19 % load |
| ~01:54:40 | Mains back, everything boots |
| ~02:07 | Internet back, about 12 minutes after the gateway booted |
| 02:13:51 | NAS resolver started by hand; Multus and image pulls recover from here |
| ~02:21 | Cluster resolvers back after a pod restart |

Neither mini finished its shutdown, the VM's data disk and two NAS volumes needed a journal replay, and DSM logged an improper shutdown.

## Urgent

- [ ] **1. Automatic shutdown on battery.** Nothing is built, and the [current plan](ups-graceful-shutdown.md) does not fit: it
      triggers at 8 minutes and ends at 13-14, the battery lasts about 12. The NAS needs more than 3 minutes for safe mode,
      a node about 2. Rewrite it: trigger after 2-3 minutes, NAS first, stop containers in parallel, shorter grace periods.
      The battery only gets worse, so replace it or the UPS as well.

## Important

- [ ] **2. Key services need the internet to start.** 14 images could not be pulled, among them Mosquitto (so no Zigbee),
      Vaultwarden with its database, and Matter. 8 of the 14 use pull policy `Always`; the other 6 were not on the node where
      the pod started. Pre-stage the key images on every node they can run on, and drop `Always` where it is not needed.
- [ ] **3. Nodes hang for 90 s at shutdown.** `KillMode=process` leaves the containers running, and some ignore SIGTERM (Home
      Assistant, the Thread border router), so systemd waits its default 90 s. Lower that to 20-30 s and use the kubelet's
      graceful shutdown ([k3s tuning](k3s-tuning.md)). Needed for point 1.
- [ ] **4. Clock of the Raspberry Pi worker.** It has no battery clock and only knows NTP servers by name, so it ran about
      18 minutes slow until DNS was back. It also runs the primary resolver. Point it at the NAS by IP, like the other nodes.
- [ ] **5. Pods can start without `net1`** (on hold by choice). Multus deletes its generated config when it stops. Fix: supply a
      fixed `00-multus.conf` instead of `auto`, test on one node first. Downside: with Multus broken, no normal pod starts on
      that node. Until then: delete the pods that lack `net1`.
- [ ] **6. NAS disk `sata4`: 40 reallocated sectors** on 2026-12-30. SMART passes, and the other half of the mirror has 0.
      Check monthly; replace the disk when the number grows.

## Check

- [ ] **7. Camera footage:** test exports of one camera came back empty for moments **before** the outage (00:30, 01:10, 01:28).
      Look at the Protect timeline from 23:30 to 01:29; it may be an export quirk.
- [ ] **8. NAS container restart policy:** the compose files already said `unless-stopped`, but the containers had `no`. Cause
      unknown. Check again after the next NAS reboot; if it is back to `no`, add a DSM boot task that starts them.
- [ ] **9. Bedroom access point and switch:** offline since 2026-12-20. Unplugged on purpose?

## Improve, no rush

- [ ] **10. Plex on the NAS starves the VM worker at night:** about 30 % CPU steal against 3.6 % on average. Probably the cause of
      the Longhorn engine-image restarts there ([known issue](../05-operations/known-issues.md#vm-worker-probe-loop)). Limit
      Plex's CPU or move its nightly maintenance.
- [ ] **11. NAS volumes 2 and 3 are on single disks** (media and downloads). Decide whether losing them is acceptable, and check
      whether they are backed up. The disk of volume 3 has about 9.6 years of power-on time.
- [ ] **12. About 60 Slack messages after the boot.** Group or mute alerts for the first 15 minutes after a cold boot.
- [ ] **13. The Raspberry Pi worker keeps no logs over a reboot** (`Storage=volatile`), so its shutdown cannot be checked.

## Cosmetic, no fix needed

| Finding | Why it can stay |
|---|---|
| Daily Longhorn backup job marked failed that night | Every volume in it still got a backup |
| `LonghornVolumeBackupStale` for `erp-test` | Weekly backup measured against a 2-day limit, older than the outage |
| Error lines from Vaultwarden, Thread and Spotweb | Same before the outage, the services work |
| `Nameserver limits exceeded` in the kubelet log | More than 3 resolvers configured; the first 3 are used |
| UPS driver drops out for up to a minute several times a day | The watchdog in the `nut` pod restarts it |
| Christmas tree lights offline in Home Assistant | Probably only the plug |
| `ups-mon.sh`, `ups-off.sh` and `ups-discharge.csv` on the nodes | Left from the manual shutdown, not running; can be deleted |
