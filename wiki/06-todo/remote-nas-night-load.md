# TODO: packet loss to the remote site, pod limit, double backups {#remote-nas-night-load}

[← Back to Home](../Home.md) · Related: [Observability](../01-platform/observability.md) · [Sleeping-volume backups](longhorn-sleeping-volume-backups.md)

> **Status (2026-12-28): part 2 done on the node, part 3 fixed, part 1 cause confirmed, fix still to do.** The parts are independent.

## Part 1: `SynologyUnreachable` for the remote-site NAS {#nas-alert}

The alert fired at 03:26 local, and also on 23 and 25 December. The NAS was up. Cause: **the Hyper Backup job fills the
line to the remote site**, packets get lost and the SNMP walk misses its 25 s scrape timeout.

| Ping from a node, 28 December | 03:45 local, during the backup | 14:00 local, no backup |
|---|---|---|
| Remote NAS | 6-10% loss | 0% |
| Remote site router | 10% loss | 0% |
| Own router, public internet | 0% | 0% |

- The remote router loses as much as the NAS, so the NAS itself is not the cause of the loss. Round-trip time stays
  stable at about 17 ms.
- **Confirmed 2026-12-28:** the backup from the home NAS to the remote NAS sent a steady 28 Mbit/s from about 03:10 to
  04:40 local. The scrapes failed in that same window and recovered when the traffic stopped.
- It does not run at that size every night. Nights with that traffic (25 and 28 December) had about 50 failed minutes
  between 03:00 and 06:00 local; the nights of 24, 26 and 27 December had 0 to 4.
- A few single scrapes also fail in the daytime without backup traffic. Too short for an alert, cause not checked.
- The load on the remote NAS itself comes mostly from Plex: two loudness-analysis transcodes at about 90% CPU each,
  part of its nightly maintenance. These use CPU, not the line.
- Disks, RAID, power and fans were OK at the last good scrape. The Longhorn backups go to the other NAS.

- [x] Ping the remote router again in the daytime, with no backup running. Done 2026-12-28: no loss.
- [ ] Give the Hyper Backup task a speed limit (start at about 20 Mbit/s, then measure the loss again).
- [ ] Optional: turn off loudness analysis in Plex on the remote NAS, or move its maintenance window.
- [ ] Only if the alert still fires after that: let it wait longer (idea: 45 minutes without one good scrape,
      `TargetDown` adjusted too). Downside: a real outage is reported later.

## Part 2: pod limit on the Raspberry Pi worker, update the Ansible inventory {#pod-limit}

Done 2026-12-28: `max-pods` on the node raised from 40 to 50. All 40 places were in use; over 7 days CPU stayed below
37% for 95% of the time and at least 4.6 GB memory was free. Changed on the node by hand (one line plus a k3s restart,
no pod restarted), because the inventory copy in Vault still had an older `k3s_version` than the cluster runs. That
copy (`kv/claude-session/ansible-inventory`) now has both values.

- [ ] Bring the private inventory on the PC in line (`k3s_max_pods: 50` for this node, k3s version, mirrors, labels):
      steps in [Ansible housekeeping](ansible-housekeeping.md). Never bump only `k3s_version`: that removes the image
      mirrors on every node at the next run.
- [ ] Remove the backup `/etc/rancher/k3s/config.yaml.bak-maxpods-20261228` on the node when all is well.

## Part 3: volumes backed up twice in one night {#double-backups}

Solved 2026-12-28: `snapshot-2h` and `backup-daily` both started at 02:00 and met on a detached volume, see
[Known Issues](../05-operations/known-issues.md#longhorn-backup-snapshot-race). `snapshot-2h` moved to odd hours, :15.

- [ ] After a few nights: check that every volume has one `backup-daily` backup per night.
