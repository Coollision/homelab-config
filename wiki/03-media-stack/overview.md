# Media stack — overview & topology

[← Back to Home](../Home.md) · Platform: [Databases](../01-platform/databases.md) · [Storage](../01-platform/storage.md)

`workload/arr-stack/` is a media-automation pipeline (Radarr/Sonarr/Prowlarr family).
**Note:** this cluster's arr-stack is a separate, independent instance from any other
Radarr/Sonarr/Prowlarr deployment the household might also use elsewhere (e.g. on a NAS)
— never assume a matching service name or a working API key means it's the same library;
verify by content (item counts, a known title) before acting on it. See
[Known Issues → verify a service's actual location](../05-operations/known-issues.md#verify-where-a-service-actually-runs-before-acting-on-it).

Music is a separate, smaller stack (Music Assistant in `smarthome`; slskd, music-intake and
Lidarr here): see [Music](music.md).

## Request flow

```text
User ──▶ Jellyseerr (request UI)
              │
              ▼
        Radarr (movies) / Sonarr (TV)
              │  queries indexers synced from Prowlarr
              ▼
        Prowlarr (indexer manager) ──▶ Byparr (Cloudflare bypass,
              │                          only for indexers tagged for a solver)
              ▼
        download client (NOT part of this stack — lives outside it;
              Radarr/Sonarr only mount the shared downloads volume)
              ▼
        shared NFS media volumes ──▶ Radarr/Sonarr import ──▶ library
              ▼
        Bazarr (subtitles) ──reads the same library volumes
              ▼
        Tautulli (usage stats) ── monitors the media server, read-only
              ▼
        Prefetcharr — watches viewing sessions and pre-triggers a Sonarr
              search for the next season before the viewer catches up
```

Everything in this chain that isn't infrastructure (API keys between Prowlarr and
Radarr/Sonarr, indexer settings, download-client wiring) is configured through each app's
own web UI at runtime and lives in that app's own database — it is **not** expressed in
this repo's Helm values, deliberately. The one exception is each app's **own** API key
(Sonarr/Radarr/Lidarr/Prowlarr): `arr-lib` pins `ApiKey` in `config.xml` from Vault
(`kv/workload/arr-stack/<app>~api-key`, via the `services-db` Secret) at pod start, so Homepage
widgets and Prefetcharr can read the same value. Bazarr, Jellyseerr and Tautulli keep theirs in
their own config; the Vault copy is only for Homepage and must be updated by hand if regenerated.

## The apps

| App | Role | Storage | DB |
|---|---|---|---|
| **Jellyseerr** | Request UI | config PVC | native Postgres |
| **Radarr** | Movie library manager | config PVC + shared downloads/video NFS | Postgres via `arr-lib` XML rewrite |
| **Sonarr** | TV library manager | config PVC + shared downloads/series NFS | Postgres via `arr-lib` XML rewrite |
| **Prowlarr** | Indexer aggregator, syncs into Radarr/Sonarr | config PVC only | Postgres via `arr-lib` XML rewrite |
| **Bazarr** | Subtitle fetcher | config PVC + shared video/series NFS (read) | native Postgres |
| ~~Jackett~~ | Retired 2026-12-22 (dir `disabled-jackett`, config PVC kept for now); its indexers run natively in Prowlarr | — | — |
| ~~**FlareSolverr**~~ | Retired 2026-12-22, replaced by Byparr (dir kept as `disabled-flaresolverr`) | — | — |
| **Byparr** | Cloudflare solver for indexers (Firefox based, FlareSolverr API) | — | — |
| **Tautulli** | Media-server usage stats | config PVC | — |
| **Lidarr** | Music (artist albums) library manager | config PVC + shared downloads/music NFS | Postgres via `arr-lib` XML rewrite |
| **slskd** | Soulseek client (music inbox) | config PVC + downloads subPaths | — |
| **music-intake** | Tags and files finished slskd downloads into the music library | job-state PVC + downloads/music NFS | SQLite |
| **Prefetcharr** | Pre-fetches upcoming episodes based on viewing progress | — (no Service, outbound-only) | — |
| **Cleanuparr** | Removes stalled/failed/slow downloads from the arr queues and re-searches | config PVC | SQLite |
| **Spotweb** | Spotnet index (Dutch and Flemish Usenet releases), exposes a Newznab API | none (stateless) | native Postgres (own DB and role) |
| **spotnet-proxy** | Newznab title normaliser between Prowlarr and Spotweb | none (stateless, script in a ConfigMap) | — |

## The shared Postgres — `service-db-cnpg` {#the-shared-postgres-service-db-cnpg}

A single CloudNativePG cluster (`service-db-pg`) backs Radarr, Sonarr, Prowlarr, Lidarr,
Bazarr, Jellyseerr and Spotweb, following the same declarative pattern described in
[Platform → Databases](../01-platform/databases.md). Radarr/Sonarr/Prowlarr/Lidarr don't support
Postgres natively, so `lib/arr-lib` (a thin wrapper around `lib/shared-lib`) injects an
init container per pod that waits for Postgres, then rewrites the app's XML config file
in place to point at it instead of SQLite. Bazarr and Jellyseerr support Postgres
natively and just get plain environment variables.

This cluster was itself migrated onto CloudNativePG from an older, deprecated database
chart — see [Platform → Databases](../01-platform/databases.md#why-postgres-and-why-cloudnativepg-specifically)
for why, and [Known Issues](../05-operations/known-issues.md#argocd-repo-server-oom) for
the memory-pressure incident that triggered it.

## The shared media volumes

Five NFS-backed `PersistentVolumeClaim`s, all `ReadWriteMany`, defined once in
`workload/arr-stack/shared/` and mounted by whichever app needs that library:
video, series, downloads, music (used by Lidarr and music-intake), and a books volume
currently unused by any active app (kept around for a disabled book-management app). NFS keeps media zero-copy on the NAS — only
config/database data lives on Longhorn.

## History: the namespace migration

This stack used to live in a flat `workload/services/` layout with a self-managed
Postgres. In mid-2026 it was moved wholesale into its own `arr-stack` namespace on
Longhorn-backed config storage, with service names changing from a `-web` suffix to a
`-service` suffix in the process. Because [directory moves are in-place Application
mutations, not delete-and-recreate](../00-setup/gitops-structure.md), this required a
careful pause-then-cutover sequence rather than a simple git mv — the full mechanics
(and the runtime config each app needed hand-repointing afterward, since inter-app
hostnames aren't GitOps-managed) are written up in
[Known Issues → moving a workload between namespaces](../05-operations/known-issues.md#moving-a-workload-between-namespaces).

## Spotweb (Spotnet index) {#spotweb}

`workload/arr-stack/spotweb` runs the upstream Spotweb PHP app (image `erikdevries/spotweb`, pinned to a `sha-` tag
because the image publishes no semver tags). It reads the `free.pt` Spotnet group from the Usenet provider, builds
its own index and exposes a Newznab API that Prowlarr adds as a generic Newznab indexer (URL
`http://spotweb-service.arr-stack.svc.cluster.local`, API path `/api`, per-user API key from Spotweb). It is the
free route to Dutch and Flemish content that general indexers rarely carry.

- **Internal only.** Internal ingress routes only, no external route. The web UI ships with a default admin login:
  change it on first use.
- **Database.** Own database `spotweb` and role `spotweb_user` on the shared Postgres (password in Vault under
  `kv/workload/arr-stack/spotweb`). The shared volume was grown from 2Gi to 6Gi for this; keep an eye on it
  (`df` in the Postgres pod) because every arr app shares it.
- **Usenet login.** Entered once in Spotweb's settings UI and stored in its database, never in git. Retention is a
  UI setting too; the first sync is deliberately limited to recent spots (the group holds millions of articles).
- **Settings live in the Spotweb database, not in this repo**, so a rebuilt database needs them again:
  - Usenet server (header and NZB servers) with the provider login, TLS on port 563.
  - Retention 180 days, type `everything`, and `retrieve_newer_than` set to six months back so the first sync skips
    the millions of older articles. The first sync still walks the whole group once (about 45 minutes).
  - **Category filter:** a `BEFORE INSERT` trigger on `spots` (`spots_keep_only_wanted`) drops everything except
    movies, series, books and music (Spotnet category 0 with subcategory z0, z1 or z2, and category 1), so erotica,
    games, apps and pictures are never stored. Spotweb has no setting for this.
  - A dedicated API user `prowlarr`: Spotweb refuses the API for its built-in admin user, and a new user needs the
    anonymous/authenticated/trusted groups (2, 3 and 4) for search to work. Prowlarr uses it as a generic Newznab
    indexer (URL `http://spotweb-service.arr-stack.svc.cluster.local`, API path `/api`).

## Download clients (SABnzbd + qBittorrent) {#download-clients}

Production deployment (`workload/arr-stack/sabnzbd`, `workload/arr-stack/qbittorrent`), replacing Synology
Download Station, which cannot unpack or handle passworded Usenet sets (RAR sets were left unextracted, so Sonarr/Radarr
could not import them). Both run as linuxserver images (`PUID/PGID 1000`, no `securityContext`), internal ingress only,
a 1Gi Longhorn config volume each, and mount the same `arr-stack-downloads` claim at `/data/downloads` as the arrs, so
**no remote path mappings** are needed.

| App | Service | Folders on the downloads share |
|---|---|---|
| SABnzbd (Usenet, Eweka over SSL) | `sabnzbd-service:8080` | `usenet/incomplete`, `usenet/complete/{tv,movies,music}` |
| qBittorrent | `qbittorrent-service:8080` | `torrents/incomplete`, `torrents/{tv,movies,music}` |

Sonarr, Radarr, Lidarr and Prowlarr each have both as download clients (priority 1, *Remove Completed* and *Remove
Failed* on). The Download Station clients stay enabled at priority 25 only until their last queue entries are done, then
they are disabled and the Download Station remote path mapping is deleted.

**Egress through the VPN.** The three download clients (qBittorrent, SABnzbd and slskd) have a second network leg on the
VPN-only VLAN and send their internet traffic through the VPN client on the gateway, see
[VPN-only VLAN](../01-platform/networking.md#vpn-only-vlan). They stay reachable for the arrs over the normal pod network.
Inbound is not possible, so seeding and sharing are passive-only. Check that the Usenet provider accepts the VPN exit IP.

### First-boot bootstrap (done once, via `kubectl exec`, nothing in git)

- **SABnzbd**: the API key is read inside the pod; settings go through `/api?mode=set_config` from `localhost` (not by
  editing `sabnzbd.ini`, SABnzbd rewrites it). `host_whitelist` must contain `sabnzbd-service`,
  `sabnzbd-service.arr-stack.svc.cluster.local` and the ingress host, otherwise the arrs get *Hostname verification
  failed*. The Eweka login is sent on stdin (never as an argument). UI login, password and API key are in Vault
  `kv/workload/arr-stack/sabnzbd`.
- **Safety** (fail closed, the flow is automatic): unwanted-extension blacklist (`exe, scr, bat, cmd, com, lnk, vbs, js,
  msi, ps1, ...`) with action *abort*, encrypted RARs *abort* (`pause_on_pwrar=2`), hopeless jobs fail, samples ignored,
  deobfuscation on, history kept 7 days, `download_free`/`complete_free` 300G.
- **qBittorrent**: the linuxserver image prints a temporary WebUI password on every start until one is saved. It is read
  inside the pod, replaced right away through `/api/v2/app/setPreferences` by a random one stored in Vault
  `kv/workload/arr-stack/qbittorrent`. Host-header validation is on, so API calls from inside the pod must send a
  `Host` and matching `Referer` header (`qbittorrent-service`). Share limits: ratio 1.0 or 1440 min, then **stop**
  (not remove), max 3 active downloads.
- Prowlarr's `DownloadClients` table hit the same primary-key sequence bug as its indexers
  (`known-issues.md#prowlarr-indexer-id-sequence`): `setval` the `DownloadClients_Id_seq` to the table's max id.

### Guard rails for bulk searches

Run only *Missing* searches, in batches (Radarr `MoviesSearch` with explicit ids, Sonarr `EpisodeSearch`), never the
cutoff-unmet search. `maximumSize` (Settings > Indexers) is 25 GB in Radarr and 10 GB in Sonarr. Skip unreleased
movies (`isAvailable=false`): they only attract fake releases. Stop if a library volume has under 400 GB free.
Encrypted Spotnet sets are rejected on purpose; retry such a job by hand in SABnzbd with the password from the spot
description if it is wanted.

**Prefer smaller files at equal quality.** The quality size limits (MB per minute, preferred / max) were lowered so
the smaller release wins when quality is equal. Radarr: 2160p (HDTV/WEBRip/WEBDL/Bluray) 40 / 80, 1080p 25 / 60.
Sonarr: 2160p 60 / 120, 1080p 30 / 60. Remux, BR-DISK and Raw-HD are untouched. In Radarr profile
"download until 2160p - original lang" the x265 (HEVC) custom format scores +150, and four size formats
(resolution AND size, both required) steer upgrades: "Size: Compact 2160p" (1-8 GB) and "Size: Compact 1080p"
(1-3.5 GB) score +100, "Size: Oversized 2160p" (>= 12 GB) and "Size: Oversized 1080p" (>= 7 GB) score -100. The
profile's `cutoffFormatScore` is 250 so format-driven upgrades continue until a compact x265 release is reached
(`minUpgradeFormatScore` stays 1). These settings live only in the app databases, not in git: reapply them after a
database restore.

## Jackett retired {#jackett}

Jackett was removed on 2026-12-22: its only consumer in Prowlarr (`jackett-idope`) pointed at an indexer that was never
configured in Jackett and had failed since June 2024, and Radarr's direct `limetorrents` entry (last grab 2024-02) was replaced by
the native Prowlarr `LimeTorrents` indexer. Prowlarr has native definitions for the same public trackers. The directory is
renamed `workload/arr-stack/disabled-jackett` (excluded from discovery; ArgoCD removes the app, the Longhorn config volume
stays because the volumes carry `Delete=false`). Final cleanup after about a week without surprises: delete the directory and,
only with explicit OK, the PVC/volume `arr-stack-jackett-config`. Rollback: rename the directory back and re-create the Torznab entries.

## Byparr (Cloudflare solver) {#byparr}

`workload/arr-stack/byparr`: speaks the FlareSolverr API (`POST /v1`, port 8191), in-cluster Service only (no ingress,
no homepage entry). It replaced FlareSolverr on 2026-12-22 (`workload/arr-stack/disabled-flaresolverr` keeps the old config;
delete it after a few weeks). In Prowlarr it is a *FlareSolverr*-type indexer proxy (`http://byparr-service:8191`, tag `byparr`);
an indexer uses it when it carries the same tag. That setting lives only in Prowlarr's database.

- The port only opens after Byparr's start-up GeoIP download, so first start takes a moment (a TCP probe doubles as
  readiness; `/health` runs a real browser solve and is too heavy for a probe).
- Image tags have no `v` prefix. The image runs as uid 1000 itself and ignores PUID/PGID.
- Memory: 768Mi request / 2Gi limit, 1 CPU, 256Mi in-memory `/dev/shm` (counts against the limit). The first 1Gi/500m values OOM-killed
  it twice under load and once left it wedged while the TCP probe stayed green, so liveness is now `GET /` (cheap 301; `/health` runs a real solve).
- Measured 2026-12-22 against FlareSolverr (v3.5.2, 1Gi/500m): Byparr solves ~2-3x faster (nowsecure 10-12 s vs 26-32 s, cloudflare.com 18 s
  vs 41-43 s) and solved `kickasstorrents.to` (39 s) where FlareSolverr timed out at 65 s. A burst of 4 parallel solves fails on both (408/500 after
  ~90 s); Byparr then recovers by itself within ~2 minutes (peak 1.5Gi), 2 parallel solves are fine. Keep parallel solves at about 2 per solver.
- Indexer test with Byparr (2026-12-22, one search at a time, 3-12 s): `kickasstorrents.to` (413 of 589 results not found by the
  baseline TPB/Knaben/LimeTorrents/YTS, best seeders) and `1337x` are the worthwhile Cloudflare-tagged ones; `kickasstorrents.ws` (no solver,
  movies/music) and `Nyaa.si` (anime) also add unique releases. EZTV, ExtraTorrent.st, Torrent Downloads, SubsPlease, Magnet Cat (HTTP 429)
  and TorrentsCSV are not worth enabling. They stay disabled until enabled deliberately; the four Cloudflare-tagged ones are retagged to `byparr`.

## NAS arrs fed by the cluster Prowlarr {#nas-prowlarr}

The NAS Sonarr/Radarr (other site) get their indexers from the **cluster** Prowlarr: applications `Sonarr NAS` / `Radarr NAS`
(`fullSync`, tag `nas-<owner>`, tag id 3) sync only the indexers carrying that tag (The Pirate Bay, Knaben, YTS, LimeTorrents).
The NAS Prowlarr's own applications are set to `disabled` (container still running, to be stopped after an explicit go).
Synced entries are named `<indexer> (Prowlarr)`; two Prowlarrs must never both sync into one arr (name clash, flapping).

- Rollback: set the cluster apps to `disabled`, set the NAS Prowlarr apps back to `fullSync`, delete the cluster-synced entries
  first so names don't clash; the NAS Prowlarr config backup is the last resort.
- Prowlarr has a download client `nas-<owner>-download-station` (login in Vault `kv/workload/arr-stack/nas-download-station`, copied from his Sonarr
  client). It is only used for manual grabs from the Prowlarr UI; Prowlarr does not keep tags on download clients, so it is not tagged.
- His Prowlarr and FlareSolverr containers and their images are removed (compose entries commented out; `/volume1/docker/prowlarr/config` kept).
  Not done: cleanup of the old disabled `(Prowlarr)` entries on the NAS arrs.
- The Synology reverse proxy in front of the NAS arrs has a 60 s timeout. Cluster-to-NAS API calls take 0.04-2.6 s and NAS-originated calls
  (Prowlarr, Download Station, Bazarr) bypass the proxy, so it only matters for a slow interactive search in a browser. A 504 there means a slow
  indexer: disable it for interactive search or lower its timeout, do not raise the proxy.

## Configarr (config as code for Sonarr/Radarr) {#configarr}

`workload/arr-stack/configarr` is a CronJob that syncs our own custom formats and the profile `download until 2160p - original lang`
from `config.yml` to the cluster Sonarr/Radarr and, **formats only**, to the NAS Sonarr/Radarr (same versions, reachable from the
cluster). It ships **suspended with `DRY_RUN=true`**. Tested first in a scratch namespace on the `tests` branch (Radarr 7.0.3 and
Sonarr 4.0.20 both work, runs are idempotent, ~15-20 s, ~144 MB).

- Run by hand: `kubectl -n arr-stack create job --from=cronjob/configarr dry1`, then `kubectl -n arr-stack logs job/dry1`. The diff
  report lists per instance what would change; the expected result for the cluster is "up to date - no changes". Delete the job after.
- Keys come from Vault `kv/workload/arr-stack/<radarr|sonarr>~api-key` (NAS arrs share them). The NAS URLs live in Vault
  `kv/workload/arr-stack/configarr` (`nas-radarr-url`, `nas-sonarr-url`), never in git. A ~60 s proxy timeout sits in front of the NAS.
- Rules: no TRaSH includes and no `quality_definition` include (they rewrote quality sizes to no cap and added ~34 unused formats);
  `delete_unmanaged_*` stays **off** (it deleted formats we had not assigned, and the profile delete aborts on in-use profiles);
  same-name formats are adopted in place by name (ids stable), so do not add a name that already exists elsewhere; keep
  `STOP_ON_ERROR=true`, `tty: false`, `GIT_TERMINAL_PROMPT=0` (a wrong key exits 0 otherwise; without GitHub a TTY hangs on a credential prompt).
- The owned profile has its min/cutoff/upgrade settings, managed scores and quality order reset on every run. A quality disabled by hand
  on it is not re-enabled.
- NAS (real runs since 2026-12-22, CronJob `configarr-nas` still suspended, run it by hand): `config-nas.yml` names the definitions
  after his existing formats (`x265 HEVC`, `BR-DISK`, same regexes) so Configarr adopts them in place; only Remux -50 -> -200 changed on his
  7 profiles, and LQ Groups, YIFY/YTS, Dutch Audio (Sonarr also Language: Not Original) were created **unscored** on purpose: his profiles have
  `minFormatScore` 0, a negative score would reject those releases outright (YTS is an enabled indexer). Profiles, quality sizes and delete flags
  are not managed there. Before-state dumps of his formats/profiles were taken before the first real run (rollback = reapply those scores).
- Go live in two commits: set `DRY_RUN` to `"false"` and run one job by hand and check the diff, then `suspend: false` (weekly, Sunday 04:00).

## Cleanuparr (download queue cleanup) {#cleanuparr}

`workload/arr-stack/cleanuparr`, internal ingress only (`cleanuparr.<domain>`), 1Gi Longhorn config volume, port 11011.
Scope for now is **queue cleaning only**: it watches the Sonarr/Radarr/Lidarr queues and the two download clients and
removes stalled, failed, slow and metadata-stuck items (optionally blocklisting the release and triggering a new
search). It never touches the media files: keep **Malware Blocker**, **Download Cleaner** (seeding / hardlink
handling) and any unlinked/orphan handling disabled until that is decided deliberately.

Like the arrs, its settings live only in its own config volume (not in git). They were applied once through its API
(`/api/auth/setup/*`, `/api/configuration/*`, `/api/queue-rules/*`); the UI login is in Vault
`kv/workload/arr-stack/cleanuparr` (`user`, `password`). Reapply after a config volume loss:

- Arr instances: Sonarr (API version 4), Radarr (6), Lidarr (3) on `http://<app>-service:<port>`, API keys from Vault
  `kv/workload/arr-stack/<app>~api-key`. Failed-import strikes: 5 per arr.
- Extra instances "Sonarr NAS" / "Radarr NAS": the separate Sonarr/Radarr on the remote NAS (`http://<nas-sonarr-host>`,
  `<nas-radarr-host>`, reachable over the site link; its proxy first has to allow the cluster's source address). Same API
  keys as the cluster pair. Its only download client is Synology Download Station, which Cleanuparr does not support,
  so for these only arr-side checks can work (stalled/errored torrent cleanup needs a supported client).
- Download clients: qBittorrent `http://qbittorrent-service:8080` and SABnzbd `http://sabnzbd-service:8080`, credentials
  from their Vault entries. Their NetworkPolicies already allow ingress from the namespace.
- Queue cleaner: every 10 minutes. Stall rule for **public** torrents only (6 strikes, reset on progress), errored
  3 strikes, stuck on metadata 5 strikes, failed import 5 strikes. Private torrents are ignored and never deleted from
  the client. Strikes expire after 24 h without a hit (`strikeInactivityWindowHours`).
- Slack: no native provider, so an **Apprise (CLI mode)** provider "Slack" (the CLI ships in the image) posts to the
  same channel/webhook as the alerts (`kv/system/monitoring/monitoring~slack-webhook-url`, as an Apprise `slack://`
  URL). Only real actions notify: item removed, download stopped, category changed, force-imported, search triggered.
  Strike warnings are off on purpose (noise).
- Off on purpose: Seeker (it would trigger searches in the arrs), Malware Blocker, Download Cleaner, Blacklist sync,
  slow rule. Enable one by one only after deciding it deliberately.
- **Auth is off** (`general.auth.disableAuthForLocalAddresses`): Traefik reaches the pod from a private address, so
  everyone who can reach the internal ingress is admin without logging in. Keep it off any external ingress: the UI
  shows the arr and download-client credentials. The admin account stays in Vault for when auth is turned back on.
- Dry run was on until the queues were checked (empty at setup time, so nothing was exercised yet). `general.dryRun`
  switches it back on.

## Spotnet proxy (title normaliser) {#spotnet-proxy}

`workload/arr-stack/spotnet-proxy` is a small stateless Python proxy placed between Prowlarr and
Spotweb. Spotnet release names don't follow scene naming, so Sonarr/Radarr can't match them. The proxy forwards every
request to Spotweb and rewrites the `<title>` of search results: alias to canonical series title,
"Seizoen N" to `SNN`, "E01t/mE07" to `E01-E07`, and "NL Gesproken" to `DUTCH`. On the request side it converts
`t=tvsearch` to `t=search` (Spotweb finds nothing for Spotnet releases with `tvsearch`), drops the season/episode/id
filters and swaps the show name in `q` for the show's `search` term. Downloads and everything else pass
through, and if Spotweb is down the proxy answers 502 rather than partial data.

- **No image to build.** The script runs on the stock `python` alpine image and lives in a ConfigMap together with
  `aliases.json`.
- **Automatic aliases.** The proxy reads Sonarr's series list (title and alternate titles, through the Sonarr API
  key from Vault) every 10 minutes and builds the alias rules from it. Connector words (and/en/&/+), punctuation and
  a trailing year are ignored when matching. If Sonarr is unreachable it keeps the last rules.
- **Adding a show.** New shows in Sonarr are picked up automatically. `aliases.json` in the chart's `values.yaml`
  only holds manual overrides (canonical title, its alias spellings and a `search` term that Spotnet titles
  contain) and is checked before the automatic rules.
