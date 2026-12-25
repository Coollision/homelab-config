# TODO — Ansible housekeeping

[← Back to Home](../Home.md) · Related: [Ansible](../00-setup/ansible.md) · [Distro upgrade](../00-setup/distro-upgrade.md)

> **Status (2026-10-30):** small cleanups noticed during the October update day. None of them block anything today;
> delete this page once they are done.

- [ ] **Decide whether etcd needs an off-node backup (control-plane rebuild path is untested).** The `k3s_master`
      config only uses the k3s defaults for etcd snapshots (local disk of the control-plane node, default schedule and
      retention, no off-node copy). The documented recovery from a lost control plane is a full new cluster provision
      (`k3s_setup`) followed by a Longhorn restore; that path has been written down but never rehearsed. Open question:
      is an etcd snapshot worth having at all? Manifests come back from Git via ArgoCD and data from Longhorn backups,
      so the unique state in etcd is mostly Secrets that were created by hand and are not in Git. Either rehearse the
      rebuild once and list what is lost, or set an explicit snapshot schedule/retention plus an off-node target.
- [ ] **Remove the old kube-fledged label from the private inventory** (added 2026-12-25, laptop only, about 5 minutes).
      Delete the line `- kubefledged.io/cache=true` under `k3s_node_label` in the 5 `host_vars` files that have it
      (`grep -rl kubefledged <private-inventory>/host_vars`). The label is already gone from the live nodes, but
      `/etc/rancher/k3s/config.yaml` on three of them still lists it until the next Ansible run after this edit.
      Harmless until then: nothing uses the label since kube-fledged was removed.
      It does come back on a node whenever k3s restarts there (seen on the control plane on 2026-12-25, removed again).
- [ ] **Bring the private inventory in line with the live nodes BEFORE the next `k3s_setup` run** (added 2026-12-25,
      laptop only, about 15 minutes). Compared on 2026-12-25 against the inventory copy the cluster sessions get;
      check first whether the laptop copy is already newer. In `group_vars/k3scluster.yml`:
    - [ ] `k3s_version`: still `v1.36.8+k3s1`, all nodes run `v1.37.4+k3s1`. Until it is bumped `k3s_setup` stops on
          its downgrade guard. Do not work around that with `-e k3s_allow_downgrade=true`.
    - [ ] `k3s_registries`: only has `docker.io`, `ghcr.io` and `registry.gitlab.com` (the last two pointing straight
          upstream). The live `registries.yaml` on every node also has the Zot mirror for `ghcr.io`, `quay.io`,
          `gcr.io`, `registry.k8s.io`, `lscr.io`, `registry.gitlab.com`, `public.ecr.aws`, `ecr-public.aws.com` and
          the Gitea registry, with their `rewrite` rules, plus the login for the mirror itself. **Bumping only the
          version would make the next run remove those mirrors on every node.**
    - [ ] Refresh the inventory copy used by the cluster sessions, then confirm with
          `k3s_setup.yml --check --diff --limit <node-name>`. `registries.yaml` is `no_log`, so only look at
          changed / ok there. In check mode the `k3s_master` role stops with "has no filesystem": `blkid` is skipped
          under `--check`, so this is a false alarm. Never set `longhorn_disk_allow_format` because of it.
    - [ ] After that run, remove the leftover `vlan30-trunk` label from the Pi worker
          (`kubectl label node <node-name> vlan30-trunk-`): the inventory dropped it for `vlan60-trunk`, but the live
          node and its `config.yaml` still have it, and a config change alone does not delete a label. Check first that
          no `nodeSelector` / affinity still uses it.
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
