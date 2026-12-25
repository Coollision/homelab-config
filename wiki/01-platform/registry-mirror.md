# Registry mirror — Zot

[← Back to Home](../Home.md) · Related: [Cluster housekeeping](cluster-housekeeping.md) · [Ansible](../00-setup/ansible.md) · [Observability](observability.md) · Rejected alternative: [Spegel](../07-rejected/spegel-embedded-registry.md)

One [Zot](https://zotregistry.dev) container on the NAS is the pull-through cache for every registry the cluster uses. All
nodes pull through it since 2026-12-25; it replaced a `registry:2` that only covered docker.io.

- A pull after a node failure comes from the LAN (403 MB in about 5 s to a node, instead of ~1.8 MB/s per download from ghcr).
- Images that are cached keep working when the internet or an upstream is down.
- It runs outside the cluster on purpose: a mirror inside k3s would need itself to start.

## How a pull works {#how-a-pull-works}

```
containerd ──► https://<mirror-host>/<prefix>/<repo>   (registries.yaml: mirror + rewrite)
                     │  NAS reverse proxy (TLS) ──► Zot :5050 ──► upstream, only when not cached
                     └─ mirror down: containerd falls back to the upstream itself, without the rewrite
```

| Upstream | Path prefix | Login needed on Zot |
|---|---|---|
| docker.io | *(none)* | no |
| ghcr.io | `ghcr` | yes |
| registry.gitlab.com | `gitlab` | yes |
| quay.io | `quay` | no |
| registry.k8s.io | `k8s` | no |
| public.ecr.aws, ecr-public.aws.com | `ecr` | no |
| lscr.io | `lscr` | no |
| gcr.io | `gcr` | no |
| gitea.baerentsen.space | `gitea-baerentsen` | no |

A registry that is not in this table is pulled directly, uncached. To add one: a `registries` entry in Zot's config (plus its
prefix in the docker.io `exclude` list, otherwise docker.io is asked for it too) and an entry in `k3s_registries_zot`.

## On the NAS {#on-the-nas}

Service `zot` in the NAS docker compose, files in the `zot` folder next to it: `config.json`, `credentials.json` (upstream
logins), `htpasswd` (Zot users) and `data`. There is no admin page: everything is in `config.json`, then restart the container.
The web UI on the mirror URL is for browsing; log in as `nodes` to see ghcr and gitlab images.

| Zot user | May | Password |
|---|---|---|
| anonymous | pull everything except `ghcr/**` and `gitlab/**` | |
| `nodes` | pull everything | Vault `homelab-env/zot_node_pass` |
| `metrics` | read `/metrics` only | Vault `system/monitoring/monitoring`, `zot-metrics-password` |

Vault only holds copies. Zot and the nodes read local files, so pulls do not depend on Vault.

Settings that look odd but matter:

- `stream: true` and `writeTimeout: 30m`: without them Zot answers only after the whole image is synced, and the 60 s default
  cuts off the first pull of a large image.
- `manifestCheckTimeout: 20s`: 5 s gave false 404s on a busy line. It is also the longest delay for a cached tag when the
  internet hangs.
- Pinned to one core with low priority: the NAS also runs the k3s VM worker, and DSM has no CPU quota support. Idle use is
  about 0.2 % CPU and 90 MB RAM.
- The image tag is bumped by hand; Renovate does not see the NAS compose.

### Retention {#retention}

Zot keeps the 3 most recently pulled tags per image and deletes the rest. It only sees pulls, not what is running, so there is no
"unused for a month" rule: that would delete long-running images. Untagged manifests keep 9 per image, because the
amd64 and arm64 parts of a kept tag are stored as separate untagged entries (3 tags x index + 2 platforms).

## On the nodes {#on-the-nodes}

`/etc/rancher/k3s/registries.yaml` is rendered from `k3s_registries` in the private inventory, which points at
`k3s_registries_zot`. Apply changes with:

```
ansible-playbook playbooks/k3s_registries.yml [--limit <node>] [--check]
```

It touches only that file, restarts k3s one node at a time without a drain, and waits for pods and Longhorn. The output is
hidden because the file holds logins.

The ghcr and gitlab tokens stay on the nodes on purpose: they are what makes the fallback work for private images.

- **Roll back:** set `k3s_registries` to `k3s_registries_direct` and run the playbook.
- **Check that a node uses it:** the Zot log shows the node IP in `X-Forwarded-For` with a `containerd` user agent.
- **Testing with pods:** use one pod with `priorityClassName: homelab-low`. A batch of test pods on a node near its
  pod limit preempts low-priority apps.

## Why there is no image pre-caching {#no-pre-caching}

kube-fledged used to pre-pull the Home Assistant image onto every node that can run it. It was dropped on 2026-12-25
because the mirror makes a failover pull short enough. Measured with the image removed first (692 MB):

| Node | Cold pull |
|---|---|
| amd64 mini (first choice after a failure) | 24 s |
| Raspberry Pi (last choice) | 4 min 14 s |

- A node failure already costs about 5 minutes before the pod is evicted, plus the volume re-attach.
- **Accepted cost:** a new Home Assistant version is not in the mirror yet, so an update keeps it down for the full
  upstream pull (~85 s was measured from ghcr).
- It also reported `Failed` on all nodes after each refresh although the pulls succeeded.

## Monitoring {#monitoring}

`zotMetrics` in `system/monitoring/monitoring` scrapes it; dashboard "Zot image mirror" shows RAM, CPU, requests, storage and
the largest images. No alert: when Zot is down, pulls fall back to the upstream.
