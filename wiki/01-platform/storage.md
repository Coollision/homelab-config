# Storage

[← Back to Home](../Home.md) · Platform: [Networking](networking.md) · [Databases](databases.md)

Four pieces, each solving a different access pattern:

| Component | Path | Access pattern |
|---|---|---|
| Longhorn | `system/storage/longhorn` | Default RWO block storage for almost every app's config/data volume |
| SMB operator | `system/storage/longhorn-smb-operator` | Turns a Longhorn RWO volume into an RWX SMB share |
| NFS provisioner | `system/storage/disabled-nfs` | Disabled 2026-12-25: nothing used it, see [below](#nfs-provisioner) |
| PV reclaimer | `system/storage/longhorn-smb-operator` (storage-operator) | Auto-reclaims `Released` PVs so they don't pile up |

## Longhorn

Wraps the upstream chart with `replicaSoftAntiAffinity: false` — on a 3-node cluster this
means a 3-replica volume puts **exactly one replica per node**, maximizing redundancy but
also meaning storage load is spread evenly regardless of which node is "supposed to" be
the storage node (see [Known Issues → memory topology](../05-operations/known-issues.md#node-memory-asymmetry)
for the consequence of this on the control-plane node). Recurring jobs are declared in the
chart, not left as upstream defaults: 2-hourly snapshots (odd hours at :15), daily backups (02:00, 7
kept), weekly backups (Sunday 00:30, 4 kept), a daily system-backup, a weekly filesystem-trim
and a daily `snapshot-cleanup` (04:30) that only purges system-generated and removable snapshots.
`snapshot-2h` retains 24, so snapshot history reaches back 48 hours. (Until 2026-12 the cleanup
job deleted all snapshots nightly, so history never went past 04:30.)

Scale-to-zero (Sablier) apps leave their volumes detached. `allowRecurringJobWhileVolumeDetached`
makes Longhorn attach such a volume for its snapshot and backup jobs (trim and cleanup still skip
it); a waking workload takes priority over the job, which can then fail for that run.
`defaultBackupStore` points at an NFS target on the Synology NAS — so Longhorn backups
land off-cluster, on the same NAS that also serves the static NFS volumes below.

**Two StorageClasses exist:**
- the default (`Retain` reclaim, 3 replicas) — plain RWO block volumes.
- `longhorn-shared` — RWX, implemented by the SMB operator (below), used wherever an app
  needs a shared-write volume without going all the way to NFS.

**`volumeProtection.enabled: true`** blocks deletion of any volume labelled `protect=true`
— this is the safety net behind Vault's data volume, Technitium's config, and most
database PVCs. If a volume delete is ever refused, check for this label first (and see
[Known Issues → Longhorn volumes are GitOps-managed](../05-operations/known-issues.md#longhorn-volumes-are-gitops-managed)
before reaching for `kubectl patch` at all).

## The SMB operator: bridging Longhorn RWO to RWX

`system/storage/longhorn-smb-operator` is a thin wrapper chart around the standalone
`storage-operator` chart (OCI dependency, replacing the old in-repo Python/Kustomize
setup); build, config and runbook live on [Storage operator](storage-operator.md). The controller watches Longhorn `Volume` CRs, and for any
volume needing shared access, mounts its NFS export into a shared Samba gateway pod and
reconciles the share list live. Its single most important operating constraint —
learned the hard way in a 30-hour outage — is documented in
[Known Issues → the SMB operator's hard-mount trap](../05-operations/known-issues.md#smb-operator-hard-mount-trap):
**NFS endpoints must never be baked into the pod spec**, only into a ConfigMap the
in-pod reconciler reads live, because a Longhorn RWX volume detaches (and its backing
NFS server vanishes) every time its last consumer scales to zero via Sablier.

## NFS volumes (static) and the disabled provisioner {#nfs-provisioner}

The media libraries (`arr-stack-video`, `-series`, `-downloads`, `-books`, `-music`, see
[Media Stack](../03-media-stack/overview.md)) and the Music Assistant library are **static** PV/PVC pairs
on the NAS exports, defined next to the apps. They need no provisioner. The Synology NAS stays a hard,
load-bearing dependency: these volumes, Longhorn's backup target and the SMB operator's re-export path.

`nfs-subdir-external-provisioner` (`system/storage/disabled-nfs`, classes `nfs-client` and
`nfs-client-name-path`) was disabled on 2026-12-25: no PVC used either class, and `nfs-client-name-path`
pointed at a provisioner name that did not exist.

- **Never delete its old export folder on the NAS:** Longhorn's backups live inside it.
- Some `disabled-*` apps still ask for `nfs-client`. Before enabling one, move it to Longhorn or
  re-enable the provisioner (rename the directory back).

## PV reclaimer

The `storage-operator` chart (wrapped by `longhorn-smb-operator`) hosts a Go PV reclaimer that
watches for PVs stuck in `Released` phase and reclaims them automatically. It replaced the old
shell-based `pv-reclaimer` app (removed); see
[Storage operator](storage-operator.md#storage-operator-pv-reclaimer). The old webhook
notification was not ported, so there is no "PV reclaimed" alert.

## Practical notes

- **Snapshot counts stay around 25 per volume.** A runaway count or an instance-manager pinned
  above ~0.8 cores means snapshot cleanup is failing; both are alerted on. See
  [Known Issues → stuck snapshot cleanup](../05-operations/known-issues.md#longhorn-stuck-snapshot-cleanup).

- **The Music share has two PV/PVC pairs on the same NFS path**: a read-only one in `smarthome` for Music
  Assistant and a read-write one in `arr-stack` (`arr-stack-music`, in `shared/_storage.yaml`) for the intake, which
  files new albums into it.
- **Music shares are mounted read-only, with a `subPath`.** `workload/smarthome/music-assistant/templates/storage.yaml`
  defines its own PV/PVC pairs on the Music and Downloads NFS paths (a PV binds one PVC and PVCs are
  namespaced, so the arr-stack ones cannot be reused), and `shared-lib` storage entries accept optional
  `subPath` and `readOnly`. A `subPath` folder must exist on the share before a read-only mount of it can
  start. See [Music](../03-media-stack/music.md).
- **You cannot shrink a Longhorn PVC in place.** Downsizing means: pause the app, scale
  to zero, `rsync` data to a scratch PVC, delete the old PVC/PV/Volume, recreate smaller,
  `rsync` back. This exact procedure — and its sharp edges (a finished copy Job's PVC
  keeps a protection finalizer; the storage class is Retain-reclaim so a deleted scratch
  PVC leaves an orphan PV behind) — is written up in
  [Known Issues → resizing a Longhorn volume](../05-operations/known-issues.md#resizing-a-longhorn-pvc).
- **Replica count is a `values.yaml` field, not a `kubectl patch` target** — selfHeal
  reverts a live patch in seconds. See
  [Known Issues → Longhorn volumes are GitOps-managed](../05-operations/known-issues.md#longhorn-volumes-are-gitops-managed).
