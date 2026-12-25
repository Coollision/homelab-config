# shared-lib

Helm library chart that renders a whole app (workload, Service, ingress, storage, Multus networks, ...)
from one `values.yaml`. An app is a small chart whose `templates/app.yaml` contains only:

```yaml
{{ include "shared-lib.all" . }}
```

`arr-lib` and `longhorn-storage-lib` build on this library. Release name = chart directory name and the
namespace = its parent directory (see the ApplicationSets), so `fullname` below is normally the dir name.

## Values reference

Every top-level key read by `lib/shared-lib/templates/`. "Default" is what the template does when the key is
absent. Exactly one of `deployment` / `statefulset` is required (the render fails otherwise).

### Workload

| Key | Type | Default | Purpose |
|---|---|---|---|
| `deployment` | map | none | Renders a Deployment. Keys: `image{repository,tag,digest,imagePullPolicy}`, `ports` (map name -> port number, or `{port, protocol}`), `command`, `args`, `lifecycle`, `strategy` (default `Recreate`). |
| `statefulset` | map | none | Renders a StatefulSet instead; same keys as `deployment` (except `strategy`). |
| `replicaCount` | int | `1` | Pod replicas. |
| `config` | map | none | Container env. Value is a scalar, `{secretKeyRef: {name, key}}` or `{configMapKeyRef: {name, key}}`. Rendered sorted by key. |
| `resources` | map | `{}` | Container requests/limits (required by repo convention). |
| `securityContext` | map | none | Container securityContext. |
| `podSecurityContext` | map | none | Pod securityContext. |
| `probes` | map | none | `liveness`, `readiness`, `startup`: raw probe specs. `preset: slow-start` + `port` (+ optional `path` for httpGet, else tcpSocket) fills in startup 5s x 60, readiness 10s, liveness 30s x 5; explicit `liveness`/`readiness`/`startup` maps are merged over it (setting its own `exec`/`httpGet`/`tcpSocket`/`grpc` replaces the preset handler). `port`/`path` without `preset` fail the render. |
| `profile` | string | none | `linuxserver`: adds `TZ: Europe/Brussels`, `PUID: 1000`, `PGID: 1000` to `config` (keys set in `config` win). Unknown profile fails the render. |
| `initContainers` | list | none | Raw init containers. |
| `sidecars` | list | none | Raw extra containers (Deployment and StatefulSet). |
| `podAnnotations` / `podLabels` | map | none | Extra pod template metadata. |
| `labels` | map | none | Extra labels on every object. |
| `hostNetwork` | bool | false | `hostNetwork: true`. |
| `dnsPolicy` | string | unset | Pod dnsPolicy. |
| `dnsConfig` | map | none | Pod `dnsConfig` passed through as-is (Deployment and StatefulSet). Pair with `dnsPolicy: None` for custom nameservers. |
| `hostAliases` | list | none | Pod `hostAliases` (Deployment and StatefulSet). |
| `serviceAccountName` | string | unset | Pod service account (Deployment and StatefulSet). |
| `automountServiceAccountToken` | bool | `false` | Pods get no API token unless this is true. |
| `keel` | map | none | `{policy, pollSchedule}`: Keel auto-update annotations (`pollSchedule` default `@hourly`; `policy: force` also adds `keel.sh/match-tag`). |
| `affinity` | map | none | `node`, `pod`, `podAnti`, each `{required, preferred}`; see below. |
| `priorityClassName` | string | unset (priority 0) | Scheduling tier: `homelab-critical` or `homelab-low` (defined in `system/kube-system/node-feature-discovery-descheduler`). Changing it restarts the pod. See `wiki/01-platform/cluster-housekeeping.md`. |
| `avoidSlowNodes` | bool | false | Preferred (soft) node affinity against `type=rpi` nodes, added to `affinity.node.preferred`. |
| `multusAutoNodeAffinity` | bool | true | Set `false` to stop deriving a `vlanN-trunk` node label requirement from `multusNetworks`. |
| `nameOverride` / `fullnameOverride` | string | unset | Override chart name / full resource name. |
| `syncWave` | int/string | unset | ArgoCD sync-wave on most generated objects. |
| `imagePreSync` | any | none | Truthy: kubefledged ImageCache + wait Job for the app image (hook wave `-2 - syncWave`, see Known issues). |

```yaml
deployment:
  image: {repository: ghcr.io/example/app, tag: "1.2.3"}
  ports: {web: 8080, dns: {port: 53, protocol: UDP}}
config: {TZ: Europe/Amsterdam, TOKEN: {secretKeyRef: {name: app, key: token}}}
```

Affinity keys (`affinity.node.required` entries are `{matchExpressions: [...]}`, `preferred` entries are
`{weight, matchExpressions}`; `pod` / `podAnti` pass the lists through as-is):

```yaml
affinity:
  node:
    required: [{matchExpressions: [{key: some-label, operator: In, values: ["true"]}]}]
  podAnti:
    preferred: [{weight: 100, podAffinityTerm: {labelSelector: {matchLabels: {app: x}}, topologyKey: kubernetes.io/hostname}}]
```

### Service and ingress

| Key | Type | Default | Purpose |
|---|---|---|---|
| `disableService` | bool | false | Skip the Service (`<fullname>-service`, ports taken from the workload `ports`). |
| `serviceIp` | string | unset | Makes the Service a LoadBalancer with this IP. |
| `externalTrafficPolicy` | string | unset | Only with `serviceIp`. |
| `clusterIP` | string | unset | Fixed clusterIP. |
| `ingress_internal` | map | none | Traefik IngressRoute (web entrypoint). `{host, port, additionalRules}`; `port` is a key of `ports` and may be omitted when the workload has exactly one port (more than one: the render fails). |
| `ingress_internal_secure` | map | none | Same on websecure with TLS; also `serversTransport` (renders an insecure-skip-verify transport, backend scheme https). |
| `ingress_external_secure` | map | none | Same, external entrypoint. `{host, port, additionalRules}`. |
| `homepage` | map | none | Homepage discovery annotations on ingresses: `name, group, icon, description, href, widget, hidden`. |
| `scaleToZero` | map | none | `enabled: true` adds a Sablier middleware and labels. Optional `sessionDuration (30m), strategy (dynamic|blocking), blockingTimeout (1m), theme (hacker-terminal), refreshFrequency (5s)`. Ignore-diff blocks are generated by `scripts/gen-scale-to-zero-ignores.sh`. |

```yaml
ingress_internal_secure: {host: app.<internal-domain>, port: web}
```

### Storage, config objects, networks

| Key | Type | Default | Purpose |
|---|---|---|---|
| `storage` | list | none | Volumes mounted into the container. `type`: `longhorn`, `nfs-client`, `existingClaim`, `secret`, `configMap`, `emptyDir`. Common: `nameSuffix` (PVC/volume name `<fullname>-<nameSuffix>`; renaming renames the PVC), `mountPath, subPath, readOnly, size`. Longhorn: `volumeName` (data identity, never derive), `storageClass, replicas, protect (true), backup, snapshots, dataLocality, accessModes, reclaimPolicy, fsType, volumeAccessMode (rwo; rwx for `longhorn-shared`), staleReplicaTimeout (30; 1440 for `longhorn-shared`), annotations, labels` (extra annotations / labels on the Longhorn Volume CR). NFS (`nfs-client`, needs the disabled provisioner in `system/storage/disabled-nfs`): `storagePath, storageClass`. `existingClaim`: `claimName`. `secret`: `secretName`. `configMap`: `configMapName`. `emptyDir`: `medium, sizeLimit`. |
| `configMaps` | list | none | `{name, data: {file: content}}` ConfigMaps; content change rolls the pod (checksum annotation). |
| `secrets` | list | none | `{name, secret_kv: {key: value}}` Secrets (values may be `<secret:kv/...>`); content change rolls the pod. |
| `multusNetworks` | list | none | Multus NetworkAttachmentDefinitions + pod annotation. Required `name, parentInterface`; optional `interface, mac, dhcpHostname, dhcpHostnameFromPodName (exclusive with dhcpHostname), ipam{type,routes,provide}, type (macvlan), mode (bridge), acceptRa, chainedPlugins, defaultRoute, ips, namespace, cniArgs, cniVersion (0.3.1), nodeLabelKey (derived from `parentInterface`/`name` as `vlanN-trunk`), syncWave`. `ipam` may be omitted (DHCP). `namespace, interface, mac, ips, defaultRoute, cniArgs` switch the pod annotation to the JSON selection form. MAC scheme: see comment at the top of `_multus.yaml`. |

```yaml
storage:
  - {type: longhorn, nameSuffix: data, mountPath: /data, size: 1Gi, volumeName: <ns>-<app>-data}
multusNetworks:
  - {name: app-vlan5, interface: net1, parentInterface: vlan5, mac: "02:05:67:9d:64:99"}
```

### `networkPolicy` (opt-in default-deny)

| Key | Type | Default | Purpose |
|---|---|---|---|
| `enabled` | bool | false | Render one `NetworkPolicy` `<fullname>` selecting the app's pod selector labels. Absent/false = nothing rendered. |
| `allowDns` | bool | true | Egress UDP+TCP 53 to the CoreDNS pods (`kube-system`, `k8s-app=kube-dns`). A pod selector is required: kube-router evaluates egress after DNAT, so the Service IP does not match. |
| `allowTraefik` | bool | true | Ingress from Traefik in `kube-system` (`app.kubernetes.io/instance` = `traefik-kube-system` for `ingress_internal*`, `traefik-external` for `ingress_external_secure`) to the TCP port numbers the ingress blocks target. Only when the app has such an ingress. |
| `ingress` | list | `[]` | Extra standard NetworkPolicy ingress rules, appended verbatim. |
| `egress` | list | `[]` | Extra standard NetworkPolicy egress rules, appended verbatim. |

`policyTypes` is always Ingress and Egress; without an ingress block and without extras ingress is deny-all
(`ingress: []`), likewise egress with `allowDns: false` and no extras.

```yaml
networkPolicy:
  enabled: true
  ingress:
    - from: [{namespaceSelector: {matchLabels: {kubernetes.io/metadata.name: <ns>}}, podSelector: {matchLabels: {app.kubernetes.io/name: <app>}}}]
      ports: [{protocol: TCP, port: 8080}]
```

Caveats:
- With `allowDns: false` the pod has no cluster DNS: combine with `vpnEgress.dns: technitium`. VPN download pods
  need egress `none` (default-deny plus `allowDns: false`); their traffic leaves over `net1`.
- In-cluster clients that reach the app through its Service are blocked unless listed under `ingress:` (e.g. the arr apps calling the download clients, homepage widgets). Anything the pod itself must reach on `eth0` needs an `egress:` rule.
- NetworkPolicy does not apply to the Multus leg (`net1`): it only governs `eth0`. Traffic over `net1` is not filtered.
- kubelet probes come from the node and are allowed by kube-router; no rule needed.
- When both internal and external ingress exist, both Traefik instances may reach all targeted ports (one merged rule).
- Ports are resolved to numbers (NetworkPolicy ports are post-DNAT container ports).

### `vpnEgress` (all pod egress through the VPN-only VLAN)

```yaml
vpnEgress:
  mac: 02:60:67:9d:64:71   # only required key
```

When `vpnEgress.mac` is set the library renders on an adjusted copy of the values: it PREPENDS a
`multusNetworks` entry (`<fullname>-vlan60`, macvlan/bridge, DHCP, `acceptRa: false`, no `sbr` on purpose)
and a `vpn-route` init container (keeps the cluster CIDRs on eth0, removes eth0's default route, so a pod
without a working VPN leg has no way out). The app's own `multusNetworks` / `initContainers` are kept
after the generated entries. Node affinity for the VLAN trunk label follows from the multus entry.

| Key | Default | Purpose |
|---|---|---|
| `mac` | required | MAC of the VPN leg (scheme: top of `_multus.yaml`). |
| `hostname` | `_stub_<fullname>-vpn` | DHCP hostname. |
| `parentInterface` | `vlan60` | Parent interface of the macvlan. |
| `nodeLabelKey` | `vlan60-trunk` | Node label for the auto node affinity. |
| `interface` | `net1` | Pod interface name. |
| `image` | `busybox:1.38` | Init container image. |
| `dns` | `cluster` | `cluster`: no DNS change. `technitium`: `dnsPolicy: None` + `dnsConfig` with the three Technitium IPs (`<secret:kv/data/shared/network~technitium-N-ip>`) and `ndots: 1`. |

`dnsConfig` is also a plain pass-through key (see Workload); with `dns: technitium` it is set by the library.

### `arrXmlPostgres` (arr-lib)

`arr-lib.all` (instead of `shared-lib.all`) adds two init containers that wait for the Postgres bootstrap and
write the connection into the app's `config.xml` (Sonarr/Radarr/Lidarr/Prowlarr).

| Key | Default | Purpose |
|---|---|---|
| `enabled` | false | Add the init containers. |
| `userKey`, `passwordKey`, `mainDbKey`, `logDbKey` | `<chart>_user`, `<chart>_password`, `<chart>_database`, `<chart>_database_logs` | Keys in the Secret / ConfigMap below. |
| `apiKeyKey` | unset | Secret key with the pinned ApiKey (optional; setting it enables the ApiKey upsert). |
| `secretName` / `configMapName` | `services-db` / `service-db` | Secret (user, password) and ConfigMap (host, port, DB names). |
| `hostKey` / `portKey` | `host` / `port` | ConfigMap keys. |
| `waitImage`, `waitImagePullPolicy`, `waitTimeoutSeconds` | `postgres:16-alpine`, `IfNotPresent`, `900` | Wait container. |
| `image`, `imagePullPolicy` | the app image | Config-writing container (needs `xmlstarlet`). |
| `configFile`, `configMountPath`, `configStorageNameSuffix` | `/config/config.xml`, `/config`, `config` | Where the app keeps `config.xml`. |
| `requireExistingConfig` | false | `true` blocks startup until `config.xml` exists instead of skipping. |
| `authenticationMethod` | unset | Upserted as `AuthenticationMethod`. |

## Values guard

`shared-lib.render` first runs `shared-lib.validateValues` (`templates/_validate.tpl`) and fails on keys the
library does not read, so a typo (`livenessProbe:` for `probes.liveness`, `namesuffix:` for `nameSuffix`) is an
error instead of being silently dropped. Checked: top-level keys, every `storage[]` and `multusNetworks[]`
entry, `ingress_internal` / `ingress_internal_secure` / `ingress_external_secure` (`host, port, additionalRules`,
plus `serversTransport` on the secure internal one) and `probes` (`liveness, readiness, startup, preset, port, path`).
The error names the offending key. Helm's own `global` and `shared-lib` / `arr-lib` keys and the arr-lib
`arrXmlPostgres` block are allowed at the top level. The allowlists live in `_validate.tpl`: when a template starts
reading a new key, add it to the README tables and to the list there. Escape hatch: `allowUnknownValues: true`
turns the check off for one app. Nested blocks other than the ones above (e.g. `deployment`, `homepage`) are not checked.

## Known issues

- `imagePreSync` sync-wave: the ImageCache is rendered at wave `-2 - syncWave` and the wait Job / RBAC at
  `-1 - syncWave` (`sub -2 <syncWave>`), so a positive `syncWave` moves the pre-sync objects EARLIER, not
  relative to the app as one would expect (`syncWave - 2` was probably meant). Left as is: changing the sign
  changes the live homeassistant render.
- `imagePreSync` objects `image-cache-wait-sa`, `image-cache-wait-role`, `image-cache-wait-rolebinding` have fixed
  names (not prefixed with the fullname): two apps with `imagePreSync` in one namespace would collide.
  Same reason as above for not renaming them now.

Removed (unused) in the cleanup: `containerSecurityContext` helper and the ServiceMonitor template.

## How to add a feature

Follow the `arr-lib` pattern (`lib/arr-lib/templates/_all.tpl`): normalise first, then render.

1. Write a helper that takes the context, deep-copies `.Values`, adjusts the copy (add an init container,
   a network, default a key) and returns a context with the adjusted `Values`.
2. Call `shared-lib.all` (or the render entry) with that adjusted context, so the existing templates stay
   unaware of the new key.
3. Prove it with `scripts/render-diff.sh` (CI runs it with `STRICT=1` on PRs that touch `lib/`; label the PR `render-diff-expected` for an intended diff): apps that do not use the feature must render byte-identically
   (`EXPECT_DIFF=1` only when a change is intended, and list the affected apps in the PR).
4. Run `scripts/validate-charts.sh` and document the new key in the table above.

## Rule: master first, then the `tests` branch

`applications/set-tests.yaml` renders `tests/` apps from the `tests` branch, and their `file://` dependency
resolves to `lib/` on that branch. Change the library on `master` first, then copy it:
`git checkout master -- lib/ && git commit -m "chore(tests): sync lib from master"`. Never edit `lib/`
on `tests`. `scripts/render-diff.sh` overlays the `tests` apps onto both trees, so a master lib change that
would break a tests app shows up before the sync.
