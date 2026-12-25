# TODO — Zot: one pull-through mirror for every registry

[← Back to Home](../Home.md) · Parent: [Registry mirror](registry-mirror.md) · Rejected alternative: [Spegel](../07-rejected/spegel-embedded-registry.md) · Related: [Ansible](../00-setup/ansible.md), [k3s tuning](k3s-tuning.md)

> **Status (2026-12-25):** laptop spike done for ghcr (Zot v2.1.24), results under [Phases](#phases). Zot runs on
> the NAS on port 5050 behind the existing mirror URL, so all nodes already use it for docker.io. ghcr, quay and the rest
> go through it on one worker; the other nodes still pull those direct. The old `registry:2` (7777) is kept for rollback.
> Everything marked *verify* must still be checked.

## Goal

One small, always-on service on the NAS that caches every image the cluster pulls, from **all** upstreams
(docker.io, ghcr.io, quay.io, registry.k8s.io, ecr-public, registry.gitlab.com), so that:

- a pull after a node failure comes from the LAN, not the internet (the ~85 s Home Assistant ghcr pull becomes a
  LAN copy);
- cluster restarts and new nodes keep working when the internet or an upstream is down, for every image that was
  pulled at least once;
- registry tokens live in one place instead of in plaintext on every node;
- docker.io rate limits stop mattering.

Non-goals: quotas, vulnerability scanning, replacing kube-fledged on its own (see
[the kube-fledged question](registry-mirror.md)), pushing our own images.

## Why Zot

Zot is a single static OCI registry binary. Its `sync` extension can pull through on demand from several
upstreams in one process, each mapped to its own path prefix. The alternatives either mirror only one upstream
(`registry:2`, so five containers) or are far heavier (Harbor, Nexus).

## Target architecture

```
kubelet/containerd ──► registries.yaml mirror (per upstream, same host, rewrite prefix)
                          │  https://<mirror-host>/ghcr/<repo>
                          ▼
                    reverse proxy (existing, TLS)
                          ▼
                    Zot on the NAS  ── onDemand sync ──►  ghcr.io / quay.io / docker.io / ...
                          │
                    local disk (NAS volume)
```

| Upstream | Zot path prefix | Notes |
|---|---|---|
| docker.io | *(none)* | same paths as today's `registry:2`, so the nodes need no change; excludes the prefixes below |
| ghcr.io | `/ghcr` | needs the token currently written to the nodes |
| quay.io | `/quay` | anonymous |
| registry.k8s.io | `/k8s` | anonymous; also serves `k8s.gcr.io` redirects |
| public.ecr.aws | `/ecr` | anonymous |
| registry.gitlab.com | `/gitlab` | needs the GitLab token |

## Spike configuration (ghcr only)

Accepted by `zot verify` on v2.1.24. Run with `zot serve config.json`; sync needs the full binary/image, not `-minimal`.

```json
{
  "distSpecVersion": "1.1.1",
  "storage": {
    "rootDirectory": "/var/lib/zot",
    "gc": true,
    "gcDelay": "2h",
    "retention": {
      "policies": [
        { "repositories": ["**"], "deleteReferrers": false, "deleteUntagged": false,
          "keepTags": [{ "patterns": [".*"] }] }
      ]
    }
  },
  "http": { "address": "127.0.0.1", "port": "5055", "writeTimeout": "30m", "compat": ["docker2s2"] },
  "log": { "level": "info" },
  "extensions": {
    "sync": {
      "enable": true,
      "registries": [
        { "urls": ["https://ghcr.io"], "onDemand": true, "stream": true, "tlsVerify": true,
          "syncTimeout": "10m",
          "content": [{ "prefix": "**", "destination": "/ghcr" }] }
      ]
    }
  }
}
```

- `writeTimeout` matters: with the 60 s default the first cold pull of a large image is cut off (seen with Home
  Assistant). Zot by default only answers once the whole image is synced.
- `stream: true` passes layers on while they download. It cannot be combined with `maxRetries`/`retryDelay`.
- `deleteUntagged: false` matters: the default removes untagged manifests, which includes images pulled by digest.
- On the NAS: one `registries` entry per upstream, `manifestCheckTimeout: 20s` (5 s gave false 404s on a busy line),
  `maxConcurrentStreams: 128`, listening on `0.0.0.0`, and
  `extensions.sync.credentialsFile` (JSON keyed by registry host, holds the ghcr and GitLab logins, never in git).

## Credentials

Zot becomes the only place for the **upstream** pull credentials used by the nodes. Two consequences:

- **Zot needs its own access control.** It serves private images with its own token, so without auth anyone who can
  reach it can pull them. Use a read-only Zot login on the nodes (`configs.<mirror-host>.auth`), or restrict access
  to the node subnets.
- **No fallback for private images** once the upstream tokens leave the nodes: with the mirror down, only public
  images can still be pulled directly.

Out of scope: keel keeps its own registry secret (it polls upstream registries itself).

## Client side (k3s) changes

`ansible/roles/k3s_pre/templates/registries.yaml.j2` supports an optional `rewrite:` map and `auth`-only entries (for the
mirror host). The private inventory holds a prepared, inactive `k3s_registries_zot`; one node is switched with
`k3s_registries: "{{ k3s_registries_zot }}"` in its host_vars.

- In the `k3s_registries` group var, point each upstream at the mirror host with a rewrite so the request gets the
  right Zot prefix. List only the mirror: containerd always tries the default upstream last, without rewrites, unless
  `--disable-default-registry-endpoint` is set ([k3s docs](https://docs.k3s.io/installation/private-registry)):
  - endpoints: mirror only
  - rewrite: `"^(.*)$": "ghcr/$1"` (per upstream prefix)
- Replace the upstream `auth` blocks on the nodes with the Zot login once Zot holds the credentials, then rotate
  those tokens (see [Credentials](#credentials)).

The k3s key is `endpoint`; `endpoints` is only our Ansible variable name. *Verify* that library
images on docker.io (`library/alpine`) map to the right path.

## Phases

1. **Spike on a laptop, no cluster impact.** Done 2026-12-25, native macOS binary, plain HTTP on localhost:
   - [x] Home Assistant image (692 MB, amd64) in streaming mode: 175 s cold over the laptop's internet link, 0.7 s
         warm on localhost. LAN speed to a node is not measured yet.
   - [x] RAM in blocking mode: 98 MB idle, 112 MB peak during the pull. Streaming: 71 MB right after the pull.
   - [x] Upstream unreachable: a cached image is still served (6 s delay before the first answer, 10 s with
         retries); an uncached image gives a 503.
   - [x] Only the requested architecture is cached, so pre-warm both amd64 and arm64.
   - [ ] Try `manifestCheckTimeout` to shorten the offline delay.
2. **Deploy properly on the NAS.**
   - [x] Container `zot` (v2.1.24, 1 GB memory limit) in the NAS docker compose, config and data in a `zot` folder next to it.
   - [x] Reverse-proxy target switched from port 7777 to 5050 (rollback: switch it back), same URL. Test pulls from an
         amd64 node and the Pi went through Zot.
   - [ ] Renovate cannot see the NAS compose: decide how the tag gets bumped. Size the data volume for the working set
         (measure with a `crictl images` total across nodes first), restart policy, healthcheck.
   - [ ] Reverse-proxy host and TLS (cert must be trusted by the nodes; same trust path as the current mirror).
   - [ ] Credentials file stored on the NAS, backed up with the NAS config, not in git.
3. **Add all upstreams, still unused.**
   - [x] The six from the table plus lscr.io (`/lscr`), gcr.io (`/gcr`) and one gitea (`/gitea-baerentsen`).
         `ecr-public.aws.com` uses the `/ecr` prefix.
   - [x] ghcr, GitLab and Docker Hub logins in `credentials.json` on the NAS. `ghcr/**` and `gitlab/**` need the
         read-only Zot user `nodes` (password in Vault `homelab-env/zot_node_pass`); the rest is readable anonymously.
         No runtime dependency on Vault: Zot and the nodes read local files.
   - [x] Web UI on (`search` + `ui` extensions); about 170 MB process RSS while warming.
   - [x] Metrics: scraped by Prometheus (`zotMetrics` in `system/monitoring/monitoring`), dashboard "Zot image mirror".
   - [x] Pinned to one core with low CPU priority: the NAS also runs the k3s VM worker, and DSM has no CPU quota support.
   - [ ] Retention: keep the 3 most recently pulled versions per image (tags and digests). Runs with `dryRun: true`; check
         the log, then set it to `false`. Zot rules are OR, so "3 versions and pulled last month" is not possible.
   - [ ] Cache warm-up with all images in the cluster (amd64 + arm64): stopped at 32 of 124 on 2026-12-25 because the NAS
         and the VM worker were overloaded. Redo it at a quiet moment, one image at a time.
4. **Switch one node (all upstreams).** Done 2026-12-25 on one amd64 worker with `playbooks/k3s_registries.yml`, which
   only touches `registries.yaml`:
   - [x] No pod restarts. Pulls from docker.io, ghcr (public and private), quay, registry.k8s.io, ecr, lscr and gcr went
         through Zot. Not tested: a private GitLab image.
   - [x] With Zot stopped, a public image still pulled straight from upstream.
   - [ ] Cold and warm pull of the Home Assistant image on a node, compared to the direct-ghcr baseline (~85 s).
5. **Roll out to all nodes**, one at a time, no drain, waiting for Ready and Longhorn healthy in between.
6. **Clean up.**
   - [ ] Remove the old `registry:2` docker.io container once docker.io goes through Zot.
   - [ ] Remove the node-side tokens and rotate the ghcr/GitLab tokens.
   - [ ] Pre-warm: pull the critical images once through the mirror (Home Assistant, Longhorn, ArgoCD, Traefik,
         Vault, CNPG, Zot's own image) so an offline start works.
   - [ ] Update `wiki/00-setup/ansible.md` and the housekeeping page; delete this TODO and
         [Registry mirror](registry-mirror.md), fold the result into a platform page.

## Risks and open questions

| Risk / question | Mitigation or check |
|---|---|
| NAS becomes a dependency for every pull | containerd falls back to the default upstream (public images only once node tokens are gone); test it explicitly |
| Mirror down **and** internet down | only previously cached images work, so pre-warm the critical set |
| Cache grows without bound | measure working set; set retention; monitor volume usage with an alert |
| Image digests or media types change through the proxy | pin a Zot version that preserves upstream digests (v2.1.22+ per docs); keep `docker2s2` compat if needed, *verify* |
| Rewrite rules mis-map `library/` images or multi-segment repos | test every upstream with a real pull before touching nodes |
| k3s restart disturbs a node | `KillMode=process` keeps pods running; one node at a time, wait for Ready and Longhorn healthy |
| Private images readable by anyone who reaches Zot | read-only login for the nodes or a subnet restriction |
| Chicken-and-egg: Zot's own image is pulled from upstream | it runs on the NAS, outside the cluster; pin and keep a local copy |
| Slow first pull (NAS fetches, then serves) | expected; first pull through the mirror is not faster than direct |
| Zot memory on the NAS | measure in the spike; set a container memory limit |
| NAS reachable from nodes only on one VLAN | confirm routing/firewall from every node subnet before rollout |

## Decision gates

- After the spike: if idle RAM is high or the offline behaviour is bad, fall back to one `registry:2` per upstream
  (listed in [Registry mirror](registry-mirror.md)).
- After phase 4: if a warm mirror pull of the HA image is within ~15 s, decide about removing kube-fledged
  (same page, "Is kube-fledged still worth keeping?").

## Rough effort and downtime

- Rollout: per node a k3s restart without drain, then wait for Ready and Longhorn healthy. Running pods are not
  affected. Rollback is the same procedure with the original `registries.yaml`.
