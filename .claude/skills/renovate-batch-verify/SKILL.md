---
name: renovate-batch-verify
description: Check all open Renovate/Dependabot bump branches for breaking changes and successful render, then batch the safe ones onto one local branch for a single combined commit. Use for "check the renovate branches", "batch the dependency updates", "review the bump PRs", "put all updates on one branch".
argument-hint: [branch-filter]
disable-model-invocation: true
---

# Renovate batch verification $ARGUMENTS

Goal: per bump branch, a verdict (breaking changes that hit **our** config, plus what we gain) and a
proven render; then one local branch with the safe ones. Never push unless asked.

Context: `renovate.json` automerges most patch/minor bumps (system/argocd) overnight, so the open
`renovate/*` branches are the ones needing eyes (majors, workload minors, grouped weekly PRs such as
`renovate/master-platform-charts`). Branches come in three kinds: image tag, Helm chart `version:`
(file://, https:// or oci:// dependency), GitHub Action ref.

## 1. Discover

```bash
git fetch --all --prune
git branch -r | grep -E 'renovate/|dependabot/'
git log --oneline origin/master..origin/<branch>
git diff origin/master...origin/<branch>
```

- A branch with **no merge base** (e.g. `orphan/*` lineage) errors on `...`: exclude it, report it separately, ask before touching.
- Build a table: dependency · type · old→new. Flag **majors** as highest risk.

## 2. Check CI before rendering

`helm-validate.yml` already ran `helm dependency update` + `lint` + `template` on exactly the changed charts of every pushed branch. A green run **is** the render verification (CI is also more authoritative than local Helm, whose version differs).

```bash
gh pr checks <pr-or-branch>        # or: gh run list --branch <branch> --limit 3
```

Record `RENDER: PASS (CI <run-url>)` and skip the local render, **unless**:

- CI is red, missing, skipped or didn't cover the chart → `scripts/validate-charts.sh <chart-dir>` with that branch's files applied (`git checkout origin/<branch> -- <files>`).
- The release notes show a breaking change that plausibly touches our values/templates, or it is a **major chart bump** → render to prove our config still works and diff old vs new (`helm template` both, `diff`) for RBAC/CRD/default/image changes. A passing render only proves it *renders*, not that a renamed values key isn't now silently ignored.
- `oci://` pulls failing in a sandbox are an environment limit: report `BLOCKED-network`, never fake success.
- Local Helm 4 renders subchart null-overrides and `grafana-dashboards`/`grafana-alerts` differently from ArgoCD/CI (empty locally); don't chase that diff.

## 3. Dispatch Sonnet workers, 2 at a time

One `general-purpose`, `model: sonnet`, `isolation: worktree` agent per branch that needs research. **Max 2 concurrent**: run waves of 2. Patch image bumps with green CI can be judged inline from the diff + release notes.

Each prompt must carry: file, old→new, branch name, and demand:

- **Breaking-change research**: fetch upstream release notes *between* the two versions, read *this repo's* values for that app, judge whether our config is actually hit. Cite URLs; don't paste changelogs.
- **What we gain**: security fixes (name the CVE/GHSA), bugs we've hit, features worth enabling. Skip UI/i18n churn.
- **Render** per step 2 (only when required).
- GitHub Action bumps: no render; check the workflow YAML still parses and that removed inputs, runner/Node requirements or trigger changes don't affect it.
- Structured, concise output: `VERDICT: SAFE | NEEDS-ATTENTION | BLOCKED` + one line, breaking changes (do they hit us?), gains, render result, pre-merge action.

Scale effort to risk: light for patch bumps, old-vs-new render diff and values audit for majors.

## 4. Build the combined branch (SAFE only)

```bash
git checkout -b chore/renovate-batch-<YYYY-MM-DD> master
git checkout origin/<branch> -- <files that branch changes>   # per branch; NOT git merge
git status --short && git diff --cached --stat
```

- File-by-file checkout gives one clean staged set without merge commits and never stages pre-existing untracked work-in-progress; still confirm with `git status --short`.
- Grep the new version strings in the staged files.
- Run `scripts/validate-charts.sh` once on the staged set (includes `lib/` fan-out).
- If a bump changes a version documented in `wiki/`, update that page.
- **One commit**, message `chore(deps): batch renovate updates <date>`, body per update: verdict, whether a breaking change hits us, gains (security first, with ids), pre-merge actions. Add the attribution trailer. Commit only if the user asked for it.

## 5. Clean up worktrees

Agent worktrees survive when they applied files. After collecting reports:

```bash
git worktree list                                          # only .claude/worktrees/agent-* entries
git worktree remove --force .claude/worktrees/agent-<id>
git branch -D worktree-agent-<id>
git worktree prune
```

Never touch non-`agent-*` worktrees (e.g. a long-lived `orphan/*` checkout).

## 6. Report

1. **Verdict table**: dependency · bump · render (local or "CI green") · verdict + note.
2. **What you're getting**: per update, useful fixes/features, security first with CVE/GHSA. Mandatory; a risk-only report reads as pure danger.
3. New branch name + commit.
4. **Excluded**: no-merge-base branches, BLOCKED renders.
5. **Pre-merge / post-rollout actions** collected in one place.

End by asking for approval to land the batch (step 7). Never land without it.

## 7. Land it (only after the user explicitly approves)

Preconditions: validation OK, report given, user said go. Approval for the batch is not approval for anything outside it.

```bash
git checkout master && git pull --ff-only
git merge --ff-only chore/renovate-batch-<date>     # must fast-forward; if not, rebase the batch branch, re-validate, ask again
git push                                            # plain push, never force
```

Then clean up the bump branches **whose change is now in master** (they are not git-merged because we used file checkout, so verify by content: `git diff master origin/<branch> -- <file>` shows no remaining bump difference):

```bash
git push origin --delete renovate/<branch>          # only the ones landed; keep excluded/NEEDS-ATTENTION branches
git branch -d chore/renovate-batch-<date>           # local batch branch
git fetch --prune
```

Then continue with step 8 (follow the rollout).

- Leave excluded branches (NEEDS-ATTENTION, BLOCKED, orphan/no-merge-base) untouched and say which remain.
- Renovate may recreate a branch if a bump is still pending; that is fine.
- If the identifier pre-push hook blocks, fix the commits; no `SKIP_IDENTIFIER_SCAN` unless the user says so.

## 8. Follow the rollout (after the push)

Landing is not done until the apps are healthy. Read-only checks from the laptop; GitOps rules still apply (no live patch/scale). Delegate noisy log reading to `cluster-sweep` / `log-fetcher` (Haiku); conclude yourself or via `cluster-investigator`.

1. **Sync + health** per touched app (ArgoCD app name = dir basename):
   `argocd app get <app>` or `kubectl -n argocd get app <app> -o jsonpath='{.status.sync.status} {.status.health.status} {.status.sync.revision}'`. Revision must equal the pushed commit; if the change isn't live see skill `gitops-debug` (stale render).
2. **Rollout**: `kubectl -n <ns> rollout status <kind>/<name> --timeout=180s`, then `kubectl -n <ns> get pods` (Ready, restarts 0, new image: `-o jsonpath='{..image}'`).
3. **Logs**: `kubectl -n <ns> logs <pod> --tail=100` (or `/loki-logs`); look for errors, panics, migration failures, OOMKilled (`kubectl describe pod`), config-parse errors. A pod that is already gone: Loki.
4. **Smoke test** the service itself, from the laptop, read-only: an HTTP call to its internal URL for a 200/expected status (`curl -sS -o /dev/null -w '%{http_code}\n' https://<host>`; host from the app's values, never write it to tracked files), or the app-specific check from the verdict's pre-merge/post-rollout actions (certificates Ready, MCP tool list, Home Assistant devices, tunnel reconnect, Loki receiving logs).
5. **Verdict per app**: HEALTHY | DEGRADED (what + log line) | ROLLED-OUT-BUT-UNVERIFIED (needs a manual check, say which). Wait up to ~5 min per app before calling it stuck; re-check once.

Rules:
- Things needing a human (UI login, audio playback, Sonos/AirPlay) go in a short checklist for the user, not guessed.
- On a failure: report, propose the fix as a git change (revert commit or values tweak); never `kubectl patch`, and no revert/force-push without asking. Longhorn/DB actions need explicit OK.
- Finish with one table: app · sync · pods · logs · smoke test · verdict.

## Gotchas

- **Stale local Helm repo index**: `helm dependency update` failing with "can't get a valid version" on a fresh version means run `helm repo update` first; not a real failure.

- **GitOps self-heal**: ArgoCD reverts live `kubectl patch` in seconds; verification means render (or CI), not live edits.
- **DB-bearing apps** (n8n, Postgres operators, etc.): a minor bump can carry an irreversible migration; flag a pre-rollout DB snapshot even when render is clean.
- **Major chart bumps**: breaking changes are often in values keys we don't use (check our values), but confirm the rendered output is structurally identical apart from the intended version.
- **kube-prometheus-stack**: Thanos is not used here (verify: `kubectl get thanosrulers -A` empty, Prometheus `.spec.thanos` empty), so ignore Thanos notes. CRD changes across operator minors are normally additive optional fields (check `storedVersions` with `kubectl get crd <kind>.monitoring.coreos.com -o custom-columns=...`); report as low-risk housekeeping (`crds.upgradeJob.enabled` or one-time server-side apply), not a blocker.
- **Dir renames** recreate the ArgoCD app; a bump branch that moves directories needs extra care.
