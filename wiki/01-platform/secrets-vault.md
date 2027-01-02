# Secrets — Vault

[← Back to Home](../Home.md) · Platform: [Databases](databases.md) · [GitOps structure](../00-setup/gitops-structure.md)

HashiCorp Vault (`system/secrets/vault`, namespace `secrets`) is the **root of trust for
every secret in this repo.** No password, API key, or credential is ever committed to
Git — instead, `values.yaml` files across the whole repo are full of placeholders like:

```yaml
password: <secret:kv/data/workload/smarthome/n8n~password>
```

At render time, ArgoCD's `argocd-lovely-plugin` Config Management Plugin runs each
chart's `helm template`/`kustomize build` output through a sidecar called **`avp`**
(`ghcr.io/crumbhole/lovely-vault-ver`), which resolves every `<secret:...>` placeholder
against Vault's KV v2 store before the manifest is ever applied. This means: **if Vault
is down or sealed, essentially nothing in the cluster can be freshly rendered or synced**
— it's a hard dependency for the entire GitOps pipeline, not just for apps that obviously
need a secret.

## Auto-unseal, without resident credentials

Vault keeps its **Shamir seal** (5 shares, threshold 3) — no KMS/transit auto-unseal.
Instead, a sidecar container named `unsealer` (`curlimages/curl`) shares the Vault pod and
polls `/v1/sys/seal-status` every 30 seconds. When it sees Vault sealed, it fetches the
unseal keys **on demand** from a Kubernetes Secret via the K8s API (using the pod's own
ServiceAccount token, RBAC-scoped to `get` *only* that one Secret), submits them, and
never persists them anywhere — not in its env, not on disk.

The three unseal keys live in a Secret (`vault-unseal-keys`) that is **manually created
and never committed to Git.** If it's ever lost, it has to be recreated from the original
`vault operator init` output:

```bash
kubectl create secret generic vault-unseal-keys -n secrets \
  --from-literal=VAULT_UNSEAL_KEY_1=... \
  --from-literal=VAULT_UNSEAL_KEY_2=... \
  --from-literal=VAULT_UNSEAL_KEY_3=...
```

Two gotchas worth knowing before touching this again:
1. **`envFrom` is unreliable in the `secrets` namespace** — Kubernetes' automatic
   service-link env vars for the `vault`/`vaultwarden` Services collide with `VAULT_*`
   names and silently corrupt anything injected via `envFrom`. Always use explicit
   `valueFrom` here.
2. **The Kubernetes API returns pretty-printed JSON** (a space after every colon) — a
   naive compact-JSON grep will silently match nothing.

The Vault StatefulSet uses `OnDelete` update strategy, so a Renovate image bump does
**not** roll the pod automatically — after a version bump you must
`kubectl delete pod -n secrets vault-0` yourself; the sidecar re-unseals it on the way
back up.

## Argo ↔ Vault trust

Vault's own `readme.md` documents the bootstrap: `vault operator init` → unseal →
`vault login` → enable the Kubernetes auth method → create policy `argocd-policy` (read
`kv/data/*`) → bind it to role `argocd-role` scoped to the `argocd` namespace's
ServiceAccount → enable KV v2 at path `kv`. This role is what `argocd/values.yaml`
references (`vault.role: argocd-role`) to let the `avp` sidecar authenticate.

**A known landmine for future Vault upgrades:** the `lovely-vault-ver` plugin has a
JWT-audience incompatibility with Vault ≥1.21 — the current workaround is a Vault role
with **no** `audience` field set, which only works cleanly with the Vault 1.20.4-era auth
flow. Don't blindly bump Vault's major version without checking this first.

## Path & key convention

Vault holds one KV v2 mount, `kv`. Every secret path **mirrors the repo directory of the chart
that owns it**, so "where does this secret live?" and "who uses it?" are answerable from the
file tree alone:

```text
kv/
  system/<namespace>/<app>     ← repo dir system/<namespace>/<app>
  workload/<namespace>/<app>   ← repo dir workload/<namespace>/<app>
  shared/<topic>               ← values with no single owning chart
```

| Rule | Detail |
|---|---|
| Path = owning chart dir | The chart that *defines* the secret owns the path. Other charts that merely consume it (e.g. a DB role password used by a database chart) reference the owner's path rather than copying it. |
| `disabled-` prefix dropped | `workload/apps/disabled-wishlist` uses `workload/apps/wishlist`, so re-enabling an app never changes its Vault path. |
| `shared/` is for cross-cutting values | Currently `domains`, `network` (cross-cutting IPs), `nfs` (NAS mount details) and `iscsi`. Don't put app credentials here. |
| Keys are kebab-case | Role goes in a suffix: `-password`, `-user`, `-api-key`, `-token`, `-ip`. Exceptions: real file names (`cert.pem`, `credentials.json`) and indexed lists (`credential-1`, `master-ip-0`). |
| Prefix when one path holds two concerns | e.g. `db-password` next to `admin-token` in the same app path. |
| Placeholders | `<secret:kv/data/<path>~<key>>`; add `\| base64` where the manifest needs it. |

### Adding or changing a secret

1. Write it: `vault kv patch -mount=kv workload/<ns>/<app> new-key=...` (use `put` only for a brand-new
   path, since it replaces every key at that path).
2. Reference it from the chart's `values.yaml` / template.
3. Render locally (`helm template`) and check the placeholder resolves before pushing.
4. Run `scripts/vault-audit.sh`. It lists, by name only, anything `MISSING` (referenced but not in
   Vault), `UNUSED` (in Vault but referenced nowhere) and `NAMING` (violating the rules above).
   After a clean-up it should print nothing except documentation examples.

"Unused" only means unused *by this repo*; check for out-of-repo consumers before deleting. KV v2
keeps old versions, so `vault kv delete` is recoverable with `vault kv undelete`.

## History

Vault's auto-unseal design went through three iterations in a single day
(2026-07-04): a CronJob submitting Shamir keys → refactored into an in-pod sidecar →
refactored again to fetch keys on-demand instead of holding them resident → then a
same-day fix for the pretty-printed-JSON parsing gotcha. The end state (described above)
was a deliberate choice to avoid any resident credential, not the first design tried.

## Audit log and cluster session access {#audit-log}

A `file` audit device writes to stdout (enabled by hand on 2026-12-31, not in git). Values are hashed; paths,
operations, times and callers are readable. In Loki: `{namespace="secrets", pod="vault-0"} |= "\"type\":\"response\""`.
Keep stdout as the target: Vault refuses requests when its only audit device cannot write. Remove it with
`vault audit disable file`.

Cluster Claude sessions (policy `claude-session`) read everything under `kv/`, write only
`claude-session/{memory-inbox,rescue,state}/*`, and may create but never change a secret under `workload/` and `system/`.
Adding a key to an existing secret therefore has to be done from the laptop.

## Network policy {#network-policy}

Only three callers reach Vault on port 8200 (`system/secrets/vault/templates/networkpolicy.yaml`): the ArgoCD repo server,
the Claude session pods and the internal Traefik, which carries the laptop and the web page. **A new caller needs a rule
there.** The policy selects the Vault server pod only; Vaultwarden shares the namespace and is not covered.

- A pod that has just started can be refused for a second or two, until the rules know its address. Retry the first call.
- `kubectl -n secrets port-forward svc/vault 8200` and `kubectl exec` into `vault-0` keep working.
- After a bump of ArgoCD, Traefik or Vault, check that the labels in the policy still match the pods.

If it blocks too much, ArgoCD cannot render the fix, because rendering needs Vault. Open Vault **first** with this extra
policy (policies add up, and ArgoCD leaves it alone), then revert the commit, wait for the sync, and delete it again:

```sh
kubectl apply -f - <<'YAML'
apiVersion: networking.k8s.io/v1
kind: NetworkPolicy
metadata: {name: emergency-allow-vault, namespace: secrets}
spec:
  podSelector: {matchLabels: {app.kubernetes.io/name: vault, component: server}}
  policyTypes: [Ingress]
  ingress: [{}]
YAML
```

## SSH certificates for Claude {#ssh-ca}

The mount `ssh-claude` is an SSH CA. Role `session` signs a key made in a session pod for 8 hours; role `laptop` does the
same for Claude on the laptop. The machines trust it through `ansible/playbooks/setup-ssh-ca.yml` and check the source
address themselves. The CA's private key exists only in Vault's data volume: disabling the mount destroys it, and every
machine then needs a new public half. Certificates depend on the clock: a Raspberry Pi that lost power can refuse them
until its time is synchronised, the owner's own key still works then.
