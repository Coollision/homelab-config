# TODO: HTTPS for the last internal UIs, personal SSH keys in Vaultwarden {#internal-https-ssh-keys}

[← Back to Home](../Home.md) · Related: [Certificates](../01-platform/certificates.md) · [DNS](../01-platform/dns.md) · [Ansible](../00-setup/ansible.md) · [Claude SSH identity](claude-ssh-identity.md)

> **Status (2026-12-27): idea only, nothing built.** Checked against the repo on that date, not against the live
> cluster or the private inventory. The two parts are independent.

## What is already there {#already-there}

- One Let's Encrypt wildcard for `*.<domain>`, the default certificate in Traefik's `TLSStore`. A route on `websecure`
  with `tls: {}` needs no certificate or DNS work.
- The private service zone (`*.<service-zone>`) has no TLS. No public CA can issue for it, so HTTPS there would need an
  own root CA on every phone and computer. **Not worth it:** use `<app>.<domain>` instead.
- The `setup_ssh_key` role already manages `authorized_keys`: `ssh_public_key`, `ssh_extra_keys`, `ssh_revoke_keys`
  and opt-in `setup_ssh_key_exclusive`. No new playbook needed.

## Part 1: HTTPS for the last HTTP-only UIs {#https}

Active apps that only have a plain-HTTP route on the service zone:

| App | Where to change it |
|---|---|
| Tautulli | `workload/arr-stack/tautulli/values.yaml`: add `ingress_internal_secure` (shared-lib) |
| Vault (HTTPS route added, HTTP route still there) | own template, `system/secrets/vault/templates/ingress-route.yaml` |
| Grafana, Prometheus, Alertmanager | own templates in `system/monitoring/monitoring/templates/ingresses/`, plus `externalUrl` / `root_url` in `values.yaml` |
| Traefik dashboard | `ingressRoute.dashboard` in `system/kube-system/traefik/values.yaml` |

- [ ] Tautulli first: smallest change, low risk.
- [ ] Vault next: tokens and secrets cross the LAN unencrypted when the UI or CLI uses the HTTP route. The HTTPS
      route (`vault.<domain>`) is in the chart: check that it works, switch `VAULT_ADDR` on the laptop, then drop the
      HTTP route. ArgoCD uses the in-cluster address and is not affected.
- [ ] Grafana, Prometheus and Alertmanager: change route and external URL together, otherwise alert links break.
- [ ] Traefik dashboard.
- [ ] Update the links in `workload/apps/homepage/values.yaml`.
- [ ] Decide whether the apps that have both routes keep the HTTP one. Check first what still uses it (integrations, API
      clients, bookmarks).

The service zone itself **stays**: node records, `k3s.<service-zone>` and the `ingress.<service-zone>` target of the
`*.<domain>` wildcard depend on it.

## Part 2: personal SSH keys in Vaultwarden {#ssh-keys}

Vaultwarden holds the private keys, the Bitwarden **desktop** app is the SSH agent, and Ansible keeps distributing the
public keys. This is only for the owner's own keys: Claude uses short-lived certificates
([Vault](../01-platform/secrets-vault.md#ssh-ca)).

- [ ] **Break-glass key first:** passphrase-protected, stored offline, public half in `ssh_extra_keys`. Vaultwarden runs
      on the cluster these nodes host, so it must never be the only way in.
- [ ] Trial with one new Ed25519 key: create it as an *SSH key* item, enable the agent with confirmation on use, point
      `SSH_AUTH_SOCK` at the app's socket and check with `ssh-add -L`.
- [ ] Put the public keys in the private inventory (never in git) and run `playbooks/setup-ssh-keys.yml`, one node first.
- [ ] Test a login and an Ansible run through the agent, and a login with the break-glass key.
- [ ] Remove the old key with `ssh_revoke_keys`. Use `setup_ssh_key_exclusive=true` only after checking that
      `ssh_extra_keys` holds every key to keep, Claude's included.
- [ ] Replace `SSH_PUBLIC_KEY_PLACEHOLDER` with the new key at the next preseed install.

Limits: the mobile app is not an SSH agent, so a phone needs its own key. Cron jobs and other unattended logins need
their own restricted key, because the agent needs an unlocked desktop app.

**Claude sessions do not use this agent.** Sessions on the own cluster load a dedicated key from Vault. Never put a
personal private key or the Vaultwarden master password in a Claude environment. Short-lived certificates are worked
out in [Claude SSH identity](claude-ssh-identity.md).
