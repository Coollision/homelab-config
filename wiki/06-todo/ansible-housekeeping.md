# TODO — Ansible housekeeping

[← Back to Home](../Home.md) · Related: [Ansible](../00-setup/ansible.md) · [Distro upgrade](../00-setup/distro-upgrade.md)

> **Status (2026-12-28):** small cleanups; the inventory copy in Vault is up to date, the PC copy still has to follow. None of them block anything today;
> delete this page once they are done.

- [ ] **Decide whether etcd needs an off-node backup (control-plane rebuild path is untested).** The `k3s_master`
      config only uses the k3s defaults for etcd snapshots (local disk of the control-plane node, default schedule and
      retention, no off-node copy). The documented recovery from a lost control plane is a full new cluster provision
      (`k3s_setup`) followed by a Longhorn restore; that path has been written down but never rehearsed. Open question:
      is an etcd snapshot worth having at all? Manifests come back from Git via ArgoCD and data from Longhorn backups,
      so the unique state in etcd is mostly Secrets that were created by hand and are not in Git. Either rehearse the
      rebuild once and list what is lost, or set an explicit snapshot schedule/retention plus an off-node target.
- [ ] **Bring the private inventory on the PC in line with the live nodes BEFORE the next `k3s_setup` run and before
      running `scripts/claude-context-sync.sh`** (PC only, about 15 minutes). The copy in Vault
      (`kv/claude-session/ansible-inventory`) was updated on 2026-12-28; the sync script overwrites it with the PC copy.
      With that copy the rendered `registries.yaml` is byte-identical to the file on all four nodes. It now has:
    - `k3s_version: "v1.37.4+k3s1"` (was `v1.36.8+k3s1`).
    - `k3s_registries` pointing at `k3s_registries_zot` (all mirrors, rewrites and the mirror login), with the old
      entries kept as `k3s_registries_direct`. **Never bump only the version:** without the mirrors the next run would
      remove them on every node.
    - `k3s_max_pods: 50` for the Pi worker.
    - No `kubefledged.io/cache=true` label any more, in all 5 `host_vars` files.

    Steps:
    - [ ] Unpack the Vault copy in an empty directory and compare; the PC copy may already be newer for the mirrors:
          `vault kv get -mount=kv -field=tgz_b64 claude-session/ansible-inventory | base64 -d | tar -xzf - -C <dir>`, then
          `diff -ru ansible/inventory <dir>/inventory`. The output shows logins. Do not copy `group_vars/nodes.yml`: the
          Vault copy leaves out the lookup of the Claude SSH key on purpose.
    - [ ] Take over what is missing on the PC, then run `scripts/claude-context-sync.sh`.
    - [ ] Confirm with `k3s_setup.yml --check --diff --limit <node-name>`. `registries.yaml` is `no_log`, so only look at
          changed / ok there. In check mode the `k3s_master` role stops with "has no filesystem": `blkid` is skipped
          under `--check`, so this is a false alarm. Never set `longhorn_disk_allow_format` because of it.
    - [ ] Run it for real in the daytime. Expected per node, with a k3s restart: the kube-fledged label line goes; the
          workers get the kube-proxy metrics address on the node IP instead of `0.0.0.0`; the mini worker gets
          `vlan60-trunk` in its config; the Pi worker gets `longhorn` and `vlan60-trunk` and loses `vlan30-trunk`. The
          node objects already have the labels that are added.
    - [ ] After that run, remove the leftover labels, a config change alone does not delete them:
          `kubectl label node <node-name> kubefledged.io/cache-` (control plane and Pi worker) and `vlan30-trunk-` (Pi
          worker). Checked 2026-12-28: no workload uses either label. Before the run they come back at every k3s restart.
- [ ] **Inventory changes for a third mini node (control plane HA)** (added 2026-12-25; only once the hardware is there,
      and only after the item above is done). Goal: the three minis as servers, so one can fail.
    - [ ] `hosts`: add the new node under `mini` and `k3smaster`; move the existing mini worker from `k3sworkers` to
          `k3smaster`. Keep `k3s_primary_master` as it is.
    - [ ] `host_vars/<node-name>.yml` for the new node: copy from an existing mini, then set the address, node name,
          `longhorn_disk_device` and the VLAN ids. Leave out the kube-fledged label.
    - [ ] Decide on a fixed API address (for example kube-vip). `k3s_master_domain_name` must not depend on one node.
    - [ ] Converting the worker to a server is not covered by the roles: drain, uninstall the agent, delete the node
          object, join as server, with healthy Longhorn volumes before and after. Do it soon after the new node has
          joined: two etcd members tolerate no failure at all.
    - [ ] Link speed: the minis run at 2.5 Gbit/s (2.34 measured between them), the VM worker only reaches about
          0.8-0.9 Gbit/s. Longhorn writes wait for every replica, so move the replicas from the VM worker to the new
          node, and give that node 2.5 GbE too.
