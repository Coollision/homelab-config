# TODO — Backups of scale-to-zero (Sablier) volumes {#top}

[← Back to Home](../Home.md) · Related: [Storage](../01-platform/storage.md) · [Observability](../01-platform/observability.md)

> **Status (2026-12-16):** found while checking log-surge alerts. Four apps scale to zero with Sablier, and
> Longhorn skips recurring snapshot/backup jobs for detached volumes
> (`allow-recurring-job-while-volume-detached=false`). Their last Longhorn backups are weeks to months old.
> Not fixed yet: it needs a proper design, not a one-line setting flip.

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

- Turning on `allow-recurring-job-while-volume-detached` only affects volumes that are detached at job time (the
  other ~35 are untouched), but it is a cluster-wide setting.
- Longhorn then attaches the volume itself. If Sablier wakes the app at the same moment, expect a failed backup
  or a pod start delayed by seconds to minutes (the pod's attachment takes priority).
- Unchecked: how the smb-operator reacts to a volume Longhorn attached for a job (possible share mount errors).
- It conflicts with the UPS shutdown plan, which requires the setting to stay off
  ([UPS graceful shutdown](ups-graceful-shutdown.md), line ~364).
- Manual backups carry no recurring-job label, so `retain` never deletes them; remove them by hand later.

## Left to do {#left-to-do}

- [x] `esphome`: manual backup `manual-backup-esphome-20261216` taken 2026-12-16 (Snapshot + Backup CRs in `storage`, 15.4 GB, Completed). Remove by hand when no longer needed.
- [ ] **Take a one-off manual backup of `ha-mcp`** (still open: its volume was stuck attaching during the Longhorn 1.13.1 rollout on 2026-12-16, see Findings) and of the others
      — originally: `esphome` and `ha-mcp` now while they are attached (Longhorn UI: Volume →
      Create Backup). `vscode-server` and `cloudbeaver-workspace` need waking first (open their URL), or attaching
      in maintenance mode and detaching afterwards.
- [ ] **Fix the esphome source of truth:** give the git repo in `/config` a private remote, keep `secrets.yaml` in
      Vault. This protects the one dataset that really matters, independent of Longhorn.
- [ ] **Decide the recurring approach**, compare:
      a daytime recurring job group ("backup-awake", e.g. `0 12,20 * * *`, small `retain`) for ha-mcp,
      vscode-server and cloudbeaver (leave esphome out because of the cache churn);
      the cluster-wide setting (rejected for now, see above);
      not scaling these apps to zero; or backing up their contents some other way.
- [ ] Inspect what is actually on `vscode-server` before deciding how much it deserves.
- [ ] Check smb-operator behaviour during a Longhorn-triggered attach if the setting is ever enabled.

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
