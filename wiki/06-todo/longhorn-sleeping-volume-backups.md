# TODO — Backups of scale-to-zero (Sablier) volumes {#top}

[← Back to Home](../Home.md) · Related: [Storage](../01-platform/storage.md) · [Observability](../01-platform/observability.md)

> **Status (2026-12-24):** recurring backups solved in git with the Longhorn setting
> `allowRecurringJobWhileVolumeDetached: true` (`system/storage/longhorn`), live once merged and synced.
> Check after the first nights, then close. Background and open points below.

## Solution {#solution}

- Longhorn attaches a detached volume for `backup-daily`, `backup-weekly` and `snapshot-2h`. `filesystem-trim` and
  `snapshot-cleanup` still skip detached volumes
  ([v1.13.1 source](https://github.com/longhorn/longhorn-manager/blob/v1.13.1/app/recurringjob/volume.go),
  [setting](https://longhorn.io/docs/1.13.1/references/settings/)).
- A workload that wakes mid-job takes priority: on the same node it shares the attachment, on another node Longhorn
  interrupts the job
  ([controller](https://github.com/longhorn/longhorn-manager/blob/v1.13.1/controller/volume_attachment_controller.go)).
  The upstream docs are more cautious and say the workload waits for the job.
- A daytime "backup-awake" group was rejected: it only catches a volume that happens to be awake, so it guarantees
  nothing.
- `backup-weekly` moved from Sunday 02:00 to 00:30. Running next to `backup-daily`, volume backups timed out
  waiting to start, the job pods retried the whole run, and some volumes got three dailies in one night.
- Applies to every detached volume, not only Sablier apps (also e.g. `claude-tools`, which had no backup at all).

## What is affected {#affected}

| Volume | App | Last backup (2026-12-16) | Value of the data |
|---|---|---|---|
| `esphome` | esphome | 2 Oct | **High.** Only copy of the device YAMLs and `secrets.yaml`; the git repo inside `/config` has no remote. Build cache `.esphome` is ~8.5 GB of churn. |
| `ha-mcp` | ha-mcp | 17 Nov | Low. OAuth client registrations, an HMAC secret, backups of HA edits (clients can be re-paired). |
| `cloudbeaver-workspace` | cloudbeaver | 20 Jul | Low to medium. Saved DB connections and scripts, documented as existing nowhere else (`04-apps/misc-apps.md`). |
| `vscode-server` | vscode-server | 27 Nov | Low, **unverified** (pod was asleep, contents not inspected). |

Why the jobs miss them: `backup-daily` runs at 02:00 and `snapshot-cleanup` at 04:30 local, when these apps are
asleep. ha-mcp does get a `snapshot-2h` while awake, but a snapshot is not a backup. Longhorn version at the
time: v1.13.0.

## Findings from the review (Opus, read-only) {#findings}

- Manual backups carry no recurring-job label, so `retain` never deletes them; remove them by hand later.

## Left to do {#left-to-do}

- [x] `esphome`: manual backup `manual-backup-esphome-20261216` taken 2026-12-16 (Snapshot + Backup CRs in `storage`, 15.4 GB, Completed). Remove by hand when no longer needed.
- [ ] **Fix the esphome source of truth:** give the git repo in `/config` a private remote, keep `secrets.yaml` in
      Vault. This protects the one dataset that really matters, independent of Longhorn.
- [ ] After the first night (and first Sunday): check `lastBackupAt` of `cloudbeaver-workspace`, `vscode-server`,
      `ha-mcp`, `bricktracker` (daily) and `esphome` (weekly), and that no `snapshot-2h` / `backup-*` job failed.
      Check that the SMB share of `esphome` behaves while Longhorn has the volume attached (not tested).
- [ ] `snapshot-2h` now also attaches sleeping volumes every 2 hours. If that causes failed jobs or slow wake-ups,
      set `snapshots: false` on the storage entry of `bricktracker`, `cloudbeaver` and `ha-mcp`.
- [ ] The UPS shutdown plan expects the setting to be off, so volumes stay detached after shedding
      ([UPS graceful shutdown](ups-graceful-shutdown.md)). Before building it: have the orchestrator suspend the
      recurring CronJobs (or turn the setting off) during an outage.

## Related, not fixed: one-off Longhorn error burst {#error-burst}

- [ ] On 2026-12-15 at 00:15 UTC `longhorn-manager` logged ~2440 `Error syncing snapshot check task` lines in
      15 minutes across many volumes (technitium, prowlarr, qbittorrent, jellyseerr, service-db-pg, tautulli, ...).
      It did not repeat. Cause unknown; it may be what triggered the log-surge alert that day. The error-surge
      query still counts these lines on purpose.

## Context: the alert noise that led here {#context}

The two nightly noise sources found at the same time are handled in
[Observability](../01-platform/observability.md): Postgres `LOG` lines (Bazarr 1.6.3 opens one new connection per
item, harmless, ~2x slower nightly index) and Longhorn `snapshot-concurrent-limiter` warnings for the sleeping
volumes above.
