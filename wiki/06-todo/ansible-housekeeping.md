# TODO — Ansible housekeeping

[← Back to Home](../Home.md) · Related: [Ansible](../00-setup/ansible.md) · [Distro upgrade](../00-setup/distro-upgrade.md)

> **Status (2026-12-30):** the inventory is in sync and applied to all nodes. Neither item left blocks anything today;
> delete this page once they are done.

- [ ] **Decide whether etcd needs an off-node backup (control-plane rebuild path is untested).** The `k3s_master`
      config only uses the k3s defaults for etcd snapshots (local disk of the control-plane node, default schedule and
      retention, no off-node copy). The documented recovery from a lost control plane is a full new cluster provision
      (`k3s_setup`) followed by a Longhorn restore; that path has been written down but never rehearsed. Open question:
      is an etcd snapshot worth having at all? Manifests come back from Git via ArgoCD and data from Longhorn backups,
      so the unique state in etcd is mostly Secrets that were created by hand and are not in Git. Either rehearse the
      rebuild once and list what is lost, or set an explicit snapshot schedule/retention plus an off-node target.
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
