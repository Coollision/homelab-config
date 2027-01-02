# K3s memory on the control plane

[← Back to Home](../Home.md) · Related: [Cluster housekeeping](cluster-housekeeping.md) · [k3s tuning](../06-todo/k3s-tuning.md) · [Known issues](../05-operations/known-issues.md)

The K3s server process holds the API server, etcd, scheduler, controllers, kubelet and networking. Here it normally
used 2.5 to 3.1 GB (peak 3.6 GB) against about 1.6 GB in the
[K3s benchmark](https://docs.k3s.io/reference/resource-profiling). Agents use only 0.2 to 0.3 GB each.

## Measurements (2027-01-02) {#measurements}

One run per setting, K3s v1.37, averaged over minute 6 to 10 after a restart. K3s grows further over the following
days, so compare these numbers with each other, not with a server that has been up for a week.

| Setting | Memory (RSS) | Live heap | CPU |
|---|---|---|---|
| Starting point | 2223 MB | 800 MB | 0.36 cores |
| 25 unused CRDs removed | 2041 MB | 716 MB | 0.33 cores |
| Also `GOGC=50` (**in use**) | 1690 MB | 722 MB | 0.37 cores |
| Also `GOGC=30` | 1555 MB | 722 MB | 0.41 cores |

- **`GOGC`** sets how far the heap may grow before Go cleans up (default 100%). It is set in
  `ansible/roles/k3s_master/templates/k3s.service.j2`, variable `k3s_server_gogc`. 30 was not chosen: it saves little
  more and costs CPU exactly when the API server is busy.
- **CRDs** cost memory for their schema, also without any object: about 300 of the 800 MB live heap.

## Removed CRDs {#removed-crds}

| CRDs | How they stay away |
|---|---|
| Traefik Hub (15) | `kustomization.yaml` in both `traefik` and `cloudflare-tunnel`, since both charts ship them |
| `prometheusagents`, `thanosrulers` | `kustomization.yaml` in `monitoring` |
| Gateway API (8) | Left over from an older chart; K3s' own copy is off (`disable: gateway-api-crd`) |

- **Keep `probes` and `alertmanagerconfigs`**, although they are empty: the Prometheus operator waits for both at startup.
- ArgoCD did not prune these CRDs (no tracking label), they were deleted by hand. Restart the Prometheus operator after
  removing one of its CRDs, it only checks which exist at startup.

## What does not help {#no-gain}

Disabling built-in parts: the Helm controller and the network policy controller use about 1 MB each.

## Measure again {#measure}

- Trend: `process_resident_memory_bytes{job="kubelet"}` for the control-plane node in Prometheus.
- Live heap and GC setting: `kubectl get --raw /metrics | grep -E '^go_gc_(heap_live|gogc)'`.
- What is in it: add `enable-pprof: true` in a file in `/etc/rancher/k3s/config.yaml.d/`, restart K3s, then
  `kubectl get --raw /debug/pprof/heap > heap.pb.gz` and `go tool pprof -top heap.pb.gz`. Remove the file afterwards.

Each restart takes the API down for about 30 seconds. Pods keep running, a few controllers restart once. Check first
that every Longhorn volume is healthy.
