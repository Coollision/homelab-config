# Tests

This folder contains applications deployed from the `tests` branch via the `tests` ApplicationSet. It allows rapid iteration without committing to `master`.

## Auto-sync is off by default

Apps from the `tests` branch are created with auto-sync **disabled** (`spec.syncPolicy.automated.enabled: false`, set in `applications/set-tests.yaml`).
That is intentional: with `selfHeal` on, ArgoCD reverts live edits within seconds, which
breaks experiments that patch ConfigMaps or run by-hand tests. After pushing to the `tests` branch, sync by hand (`argocd app sync <app>`). Turn
auto-sync on for a single app only when you want GitOps behaviour for it and no live edits are in flight.

## Moving an app from `tests` to `system` or `workload`

When an app is ready to move to production (`system/` or `workload/` on `master`), the ArgoCD Application is **owned** by the `tests` ApplicationSet. The `system-config` or `workloads` ApplicationSet can't adopt it while that ownership exists.

### Steps to transfer without downtime

The `tests` set has `applicationsSync: create-update` and `preserveResourcesOnDeletion: true`: it never deletes an
Application or its resources, but it keeps re-adding the ownerReference (and the finalizer) for as long as the app's dir
exists on the `tests` branch. So the **order matters**: master copy first, then remove the test dir, then release ownership.

1. **Copy** the app folder to its new location on `master` (e.g. `workload/arr-stack/<app>/`; `Chart.yaml` dependency
   paths stay valid because the depth is the same), drop test-only wording, validate (`scripts/validate-charts.sh`) and push.
   Chart.lock and charts/ are gitignored, do not add them.

2. **Remove the test dir from the `tests` branch** (`git rm -r tests/<ns>/<app>`, commit, push to `tests`). The Application
   stays alive (create-update). Wait ~3-6 min; `kubectl annotate applicationset tests -n argocd argocd.argoproj.io/application-set-refresh=true`
   speeds it up. Check the Application has no `deletionTimestamp` and the pods are untouched.

3. **Remove the ownerReference**, one app at a time (apps with a PVC after one without):

   ```bash
   kubectl patch application <app-name> -n argocd --type=json \
     -p='[{"op": "remove", "path": "/metadata/ownerReferences"}]'
   ```

4. The target ApplicationSet (`system-config` or `workloads`) adopts the Application within ~3 minutes (tracking ids only
   contain the app name, so nothing is recreated). Verify `ownerReferences[0].name`, `spec.project`, `spec.source.path`
   and that pod UIDs/restart counts are unchanged.

5. If auto-sync was disabled (`spec.syncPolicy.automated.enabled: false`, e.g. in the UI), re-enable it once the app is Synced.

**Backup before you start** (outside the repo, Secrets inside): `kubectl get application,sts,deploy,pvc -o yaml` exports
plus `kubectl get pv`/Longhorn volumes. Longhorn volumes carry `Delete=false,Prune=false`, PVs are `Retain`, so data survives
an accidental cascade; the workload objects (StatefulSet, Services, NetworkPolicies) would not.

**Never** delete `applications/set-tests.yaml` or the `tests` set while it still owns apps, and never remove the test dir
while the `tests` set lacks `preserveResourcesOnDeletion` (the Application finalizer would cascade-delete everything).
If an app must be removed from the `tests` branch for good, `kubectl delete application <app>` by hand (resources stay
because of `preserveResourcesOnDeletion`; delete them yourself if you want them gone).

## Maintenance mode

All three ApplicationSets (`system-config`, `workloads`, `tests`) have `ignoreApplicationDifferences` set for `.spec.syncPolicy`. This means you can **disable auto-sync directly in the ArgoCD UI** and it will stick — the ApplicationSet won't overwrite it back.


<!-- http://thread-border-router-service.smarthome.svc.cluster.local:8081 -->