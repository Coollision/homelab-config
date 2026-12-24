# Misc apps

[← Back to Home](../Home.md) · See also: [AWS proxies](aws-proxies.md)

Everything that doesn't fit the smarthome or media-stack families.

## BabyBuddy — `workload/apps/babybuddy`

A baby-tracking web app (feeding/sleep/diaper logs), backed by a plain SQLite file on its
own volume — no external database. Runs an init container that patches the container
image's own web-server config (to enable compression/caching) and tunes SQLite's
`PRAGMA`s directly against the database file on every pod start. This is idempotent but
fragile in principle — it depends on exact text matching inside the upstream image's
config files, so a future image update could make it silently stop applying. Exposed
both internally and externally.

**Deliberately excluded from Sablier scale-to-zero** — it was tried, but the app is used
often enough that the wake delay wasn't worth the memory savings, so it was reverted.

## BrickTracker — `workload/apps/bricktracker`

A LEGO collection tracker (sets, parts, minifigures via the Rebrickable API). It only
supports a plain SQLite file, so it does **not** use the shared CNPG Postgres clusters; the
database, CSVs, images and uploaded instruction PDFs all live on one Longhorn volume
mounted at `/app/data` (the single data folder since 1.3). Internal-only (secure ingress)
and enrolled in Sablier scale-to-zero (1h idle window), with a TCP readiness probe so the
wake page only redirects once the app listens. `BK_DOMAIN_NAME` is deliberately unset (it
breaks Socket.IO behind a proxy) and the timezone is set with `BK_TIMEZONE`, not `TZ`.
Needs the Vault key `kv/workload/apps/bricktracker` → `rebrickable-api-key`. Image is
pinned: minor upgrades can require a one-off database migration (Admin → Database), so
read the release notes before bumping.

## ke-wedding-geocache — `workload/apps/ke-wedding-geocache`

A small self-built web app (image on GHCR), exposed both internally and externally.

## CloudBeaver — `workload/databases/cloudbeaver`

A web-based SQL admin UI. Internal-only, enrolled in scale-to-zero. It has **no
pre-wired database connections in this repo** — every connection it actually uses is
configured by hand through its own UI and stored on its workspace volume, invisible to
Git. It can, in principle, reach any Postgres/MariaDB cluster on the cluster network (no
network policy restricts it), so "what databases CloudBeaver can currently see" is
operational knowledge that lives only in its own workspace state, not something this
wiki can describe as a fixed list.

## Vaultwarden — `workload/secrets/vaultwarden`

A self-hosted password manager (Bitwarden-compatible), backed by its own dedicated
MariaDB instance (kept on MariaDB deliberately — it was not part of the CNPG
consolidation described in [Databases](../01-platform/databases.md)). Both its data and
database volumes carry Longhorn's daily-backup + 2-hourly-snapshot labels, so recovery
doesn't depend on an application-level dump.

**A real config gotcha already fixed here, worth knowing if you ever touch this app
again:** Vaultwarden persists its admin-panel settings (signup toggle, admin token, SMTP
config) to a JSON file on its data volume, and **that file always wins over environment
variables** for those specific settings — env vars for them are dead configuration and
have been removed rather than left as misleading no-ops. Only settings Vaultwarden never
exposes in its admin UI (timezone, the database connection string, mobile push-relay
URLs) are still set via environment variables here.

Exposed both internally and externally, as you'd expect for a password manager that also
needs to serve mobile apps and browser extensions from outside the LAN.
The admin panel (`/admin`) is the exception: the external route excludes it, so it only
works from inside the network. The admin token is stored in Vault (`admin-token` in the app's
secret); `config.json` holds only its Argon2 hash. To rotate it, put a new token in Vault,
hash it with `/vaultwarden hash`, replace `admin_token` in `config.json` and restart the pod.

## WordPress — `workload/wordpress`

Both site folders here are disabled (excluded from deployment by the
`disabled-*` naming convention — see [GitOps structure](../00-setup/gitops-structure.md)).
They're small, unrelated side-project client sites hosted on this cluster as a
convenience, each a standalone WordPress + MariaDB pair backed by NFS storage rather than
Longhorn (unlike everything else in this repo) — parked rather than torn down. If either
is ever re-enabled, double-check its Vault secret path actually matches its own site
before assuming the credentials are wired correctly; one of them still
reads its database credentials from the other site's Vault path (a copy-paste
leftover), so fix that before enabling it.

## Disabled apps — `workload/apps`

`disabled-wishlist` is parked (excluded from deployment by the `disabled-*` convention).
