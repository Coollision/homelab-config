# TODO — kube-fledged: keep, fork or drop

[← Back to Home](../Home.md) · Related: [Registry mirror](../01-platform/registry-mirror.md) · [Cluster housekeeping](../01-platform/cluster-housekeeping.md)

> **Status (2026-12-25):** the mirror is live, so dropping kube-fledged is likely; one measurement left.

## Is kube-fledged still worth keeping?

Open question. It pre-pulls the Home Assistant image onto 3 nodes so failover skips the ~85 s ghcr pull. That
is a small part of a real node failure (default not-ready eviction ~5 min, plus Longhorn RWO detach/attach), and
it costs a controller, a webhook, a wait job, node labels and permanent `Failed` status noise. The
[Zot mirror](../01-platform/registry-mirror.md) now makes a failover pull a LAN copy: 403 MB took about 5 s to a node
(download only, without unpacking), so the 692 MB Home Assistant image should take around 10 s.

- [ ] Time a real Home Assistant pull on a node that does not have the image. If it is within ~15 s, remove kube-fledged
      (ImageCache in shared-lib `_imagePreSync.yaml`, `system/kube-system/kube-fledged`, `kubefledged.io/cache`
      node labels in ansible host_vars, wiki) and skip the fork below.

## Fork kube-fledged to make the image-delete timeout configurable

Root cause of the `Failed` / `DeadlineExceeded` noise (checked against upstream `master`, 2026-11-03):
`pkg/images/image_manager.go` builds the delete Job in `newImageDeleteJob` with
`crictl --runtime-endpoint=... --image-endpoint=... rmi <image>` (two spots, one per runtime branch) and **no
`--timeout`**, so crictl's default of 2 s applies. Containerd on these nodes needs longer to remove an image.

Plan:

- [ ] Fork `senthilrch/kube-fledged`; add a controller flag `--image-delete-timeout` (default keeps today's
      behaviour) and pass it as `crictl --timeout=<n>s` in both `rmi` commands. Wire it through the chart as
      `args.controllerImageDeleteTimeout`.
- [ ] Add/extend a unit test in `pkg/images/image_manager_test.go` for the generated Job args.
- [ ] Build the controller image (multi-arch amd64 + arm64, one worker is a Pi) and publish it to a registry the
      cluster can pull; point the chart's controller image at it.
- [ ] Open the PR upstream; drop the fork once a release includes the flag. If kube-fledged is dropped (see above),
      skip all of this.

Cheaper stop-gap: ignore the `Failed` status (cleanup of the old tag only; kubelet GC removes it later).
