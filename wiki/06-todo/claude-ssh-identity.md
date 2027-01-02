# TODO: a dedicated Claude SSH identity, issued and rotated by Vault {#claude-ssh-identity}

[← Back to Home](../Home.md) · Related: [Ansible](../00-setup/ansible.md) · [Bootstrap](../00-setup/bootstrap.md) · [Claude agent gateway and remote sessions](claude-agent-gateway.md)

> **Status (2027-01-02): node side written, not the whole design.** The Ansible role `ssh_claude_ca`
> ([Ansible](../00-setup/ansible.md)) adds CA trust and principals for the **existing** Ansible user, not the separate
> user without sudo proposed below. The rest of this page is the design as of 2026-12-22, written while Claude logged in to the nodes with the owner's
> personal SSH key, loaded through the local environment. That is no bigger a gap than the owner's own access, but it has no
> separate identity: nothing in the node logs says "this was Claude", the key cannot be revoked without touching the
> owner's access, and it never expires. This page works out a dedicated, short-lived identity that Vault issues and
> that the default node setup trusts from the first boot.

## Goal {#goal}

- A separate Claude identity on the nodes (and other SSH hosts), visible in logs and revocable on its own.
- No long-lived private key to hand out or rotate by hand.
- Part of the **default setup** (preseed, Ansible node role, NAS), not a one-off fix.
- The personal key stays as the break-glass path and is never given to Claude.

## Options {#options}

| Option | How it works | Verdict |
|---|---|---|
| **A. Vault SSH secrets engine, signed certificates** | Vault runs an SSH CA. Nodes trust the CA public key (`TrustedUserCAKeys`). A client generates a keypair, asks Vault to sign the public key, and gets a certificate valid for minutes. | **Preferred.** Nothing per-node to rotate; expiry is automatic; the cert carries the identity. |
| B. Static key from Vault KV, pushed by Ansible | Generate a keypair, store it in Vault, `setup_ssh_key` writes the public half to `authorized_keys`; rotation = new key plus `setup_ssh_key_exclusive=true`. | Fallback. Needs a playbook run per rotation and a long-lived private key. |
| C. Vault SSH one-time passwords | A helper on every node checks Vault per login. | Rejected: a helper on every host and a hard Vault dependency at login. |

## Design for option A {#design-a}

**Vault**

- Enable the SSH secrets engine as a CA. The private CA key never leaves Vault.
- One role for Claude: `allowed_users` limited to the dedicated account, a short `ttl` (start with 15 minutes) and a
  small `max_ttl`, and restrictive `default_extensions`: `permit-pty` only, no port, agent or X11 forwarding.
- Optional critical options on the certificate: `source-address` limited to the caller (placeholder in docs, real
  value from Vault) and `force-command` for roles that only run one thing.
- A policy that allows only `update` on that signing path. Tokens for it are scoped and short-lived. Audit device on.
- Separate roles later if needed (for example read-only diagnostics versus maintenance), each with its own policy.

**Nodes (default setup)**

- An sshd drop-in with `TrustedUserCAKeys` (several CA lines are allowed, which makes CA rotation an overlap, not a
  cut-over) and `AuthorizedPrincipalsFile` mapping the Claude principal to a dedicated unix user.
- That user is **not** the existing admin user: no passwordless sudo. Start with no sudo at all, then add a narrow
  sudoers file for read-only diagnostics (`journalctl`, `systemctl status`, `dmesg`) if it proves needed.
- The CA public key is not secret, but keep it in the private inventory next to `ssh_public_key`, not in the repo.
- Where it lands: a new Ansible role next to `setup_ssh_key` (same inventory variable pattern), included in the node
  base role, and the preseed `late_command` that already injects the owner's key.
- Other SSH hosts (the NAS, any other box): same drop-in where sshd allows it. Whether the NAS's DSM keeps a
  custom `TrustedUserCAKeys` across updates is *unverified*; test on one DSM update before relying on it. Do not
  assume where a service runs, check the backing host first.

**Client side**

- A small helper that generates a throwaway keypair, signs it through Vault, and loads the result for that command
  only. The Claude session on the laptop uses it instead of the personal key.
- `ssh` picks up the certificate with `CertificateFile`, so the helper can be wired in once through `ProxyCommand` or
  a wrapper.

## Risks and decisions {#risks}

- **Vault availability:** if Vault is sealed or down, Claude cannot get a certificate. That is acceptable only
  because the personal break-glass key exists and the nodes still accept it. Check the circular dependency: Vault
  runs on the cluster these nodes host, so never make the CA the **only** way in.
- **Blast radius:** the signing policy is the real control. Anyone who can call the sign endpoint can mint a Claude
  certificate, so keep the policy narrow, the TTL short, and alert on signing outside expected hours.
- **The remote pod stays tokenless:** [claude-remote](claude-agent-gateway.md#remote-sessions) does not get Vault
  access or an SSH identity in v1. If it ever needs node access, the safer shape is a small SSH MCP pod that holds
  its own certificate flow and exposes only allowlisted read-only commands, so the secret goes to the tool and not to
  the model.
- **Revocation:** short TTL handles most cases. A `RevokedKeys` file or removing the principal mapping covers an
  emergency. Document the one-line revoke.
- **Audit:** the certificate's key id should name the requester and purpose, so sshd logs show it.

## Open questions {#open-questions}

- [ ] Does the NAS's sshd keep `TrustedUserCAKeys` across DSM updates, and does DSM allow the drop-in at all?
- [ ] Do other SSH hosts (for example the Home Assistant host) need this, or are they out of scope?
- [ ] Which TTL: 15 minutes, or longer for long sessions with a re-sign on demand?
- [ ] Does anything in the cluster need the personal key's `authorized_keys` entry beyond break-glass?
- [ ] Where does the signing helper live (repo script, or a local-only tool) and how does it authenticate to Vault?

## Build checklist {#build-checklist}

- [ ] Enable the Vault SSH CA and the Claude role and policy on a test mount first; sign a certificate by hand.
- [ ] Prove it on **one** node by hand: drop-in, principal mapping, dedicated user, log in with the certificate, check
      the key id in the sshd log, confirm the personal key still works.
- [ ] Ansible role (CA trust + user + sudoers) and the inventory variable; roll to the nodes one at a time.
- [ ] Add the CA public key to the preseed `late_command` and update the bootstrap page.
- [ ] Client helper and a revoke runbook; switch the local Claude workflow to it.
- [ ] NAS and other hosts, after the DSM question is answered.
- [ ] Wiki: move the real facts into `00-setup/ansible.md` and `00-setup/bootstrap.md`, keep this page for leftovers.
