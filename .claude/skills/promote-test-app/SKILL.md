---
name: promote-test-app
description: Move an app from tests/<ns>/<app> (tests branch) to workload/ or system/ (master) without downtime by transferring ApplicationSet ownership. Use when a tests-branch experiment is ready for production.
argument-hint: <app-name>
disable-model-invocation: true
---

# Promote `$ARGUMENTS` from tests → production

**`tests/` apps have auto-sync OFF by default** (`automated.enabled: false`, set in `applications/set-tests.yaml`, by design so live edits survive a test run). A push to
the `tests` branch therefore needs a manual `argocd app sync <app>`. Do not turn auto-sync on for a test app while someone is iterating with live edits
(`selfHeal` reverts them in seconds). After promotion the target set's auto-sync applies (step 7).

Authoritative procedure: `tests/README.md` ("Moving an app from tests to system or workload"). Follow it; this skill adds guard rails.
**Order matters** (learned the hard way): master copy → remove the test dir on the `tests` branch → release ownerRef → verify. If you release
the ownerRef while the test dir still exists, the `tests` set re-adds ownerRef + finalizer within seconds.

1. **Preflight (read-only)**: target dir (`workload/<ns>/` or `system/<ns>/`) free; Application is `Synced/Healthy` and owned by `tests`;
   `kubectl get applicationset tests -n argocd -o jsonpath='{.spec.syncPolicy}'` must show `applicationsSync: create-update` and
   `preserveResourcesOnDeletion: true`. If not, fix `applications/set-tests.yaml` first (via git, `argocd-apps` syncs it; hard-refresh `argocd-apps`)
   and **wait until the Application's finalizers are gone** before touching the test dir.
2. **Backup** outside the repo (scratchpad or `~`, it can hold Secrets): `kubectl get application,sts,deploy,pvc -o yaml`, the PVs and Longhorn volumes; note pod UIDs
   (`kubectl get pod -o custom-columns=N:.metadata.name,UID:.metadata.uid`). Check PV `Retain` and a recent Longhorn backup (`status.lastBackupAt`).
3. **Copy** `tests/<ns>/$ARGUMENTS` (use `git show origin/tests:<path>`) to the target on `master`; drop test wording (Chart.yaml description, "trial" comments).
   Chart.lock and charts/ are gitignored: do not add them. `scripts/validate-charts.sh <target>`; `scripts/gen-scale-to-zero-ignores.sh` if scaleToZero is used.
   Update the wiki page (grep the app name in `wiki/`). Delegate the wiki edit to a Sonnet agent and an independent `chart-reviewer` pass in parallel.
4. Show the diff, **ask for OK** (unless the user already said to go), commit + plain `git push` to master (never force).
5. **Remove the test dir on the `tests` branch** via a temporary worktree (`git worktree add /tmp/tb -B tests-promote origin/tests`, `git rm -r`, commit, `git push origin tests-promote:tests`,
   remove the worktree + branch). The Application must survive: no `deletionTimestamp`, pods untouched. Wait ~3-6 min (`kubectl annotate applicationset tests -n argocd
   argocd.argoproj.io/application-set-refresh=true` speeds it up).
6. **Release ownership**, one app at a time (PVC-less app first): `kubectl patch application <app> -n argocd --type=json -p='[{"op":"remove","path":"/metadata/ownerReferences"}]'`;
   after ~2-3 min verify `ownerReferences[0].name` is `workloads` or `system-config`, `spec.project`/`spec.source.path`, `Synced/Healthy`, pod UIDs equal the backup.
7. If `spec.syncPolicy.automated.enabled` is `false` (UI maintenance mode), re-enable it once Synced.
8. Commit wiki/README touch-ups. The Mac may sleep during the ~10 min of waiting: `caffeinate -dims -t 7200 &` and kill it by pid afterwards.

Never delete `applications/set-tests.yaml` or the `tests` set while it owns apps; never remove a test dir while the `tests` set lacks `preserveResourcesOnDeletion`
(the Application finalizer would cascade-delete the StatefulSets/Services).
