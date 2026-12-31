---
name: scratch
description: Try something out in the cluster without a new session or a big one - debug pod, curl test, throwaway Postgres database, or running a build or test suite outside the session pod. Use for "spin up a pod", "test this against a database", "try it in the cluster", and to list or clean up leftovers.
argument-hint: <what to try>
---

Experiments go in namespace `claude-scratch` (quota 2 CPU / 4Gi requested, 15 pods), nowhere else. Its pods reach
each other and the public internet, not other namespaces; only session pods reach them. A job at 04:17 removes
anything older than 24 hours and logs it.

Every object you create there gets the label `claude-scratch/session=$CLAUDE_CODE_REMOTE_SESSION_ID`; pods also get
the priority class `claude-session` and a deadline. Delete what you made before you report done.

```sh
L="claude-scratch/session=${CLAUDE_CODE_REMOTE_SESSION_ID:-laptop}"
P='{"spec":{"priorityClassName":"claude-session","activeDeadlineSeconds":3600}}'
# one command, pod gone afterwards
kubectl -n claude-scratch run probe --rm -i --restart=Never --labels="$L" --overrides="$P" \
  --image=curlimages/curl -- -sS -I https://example.com
# a shell to keep around
kubectl -n claude-scratch run debug --restart=Never --labels="$L" --overrides="$P" --image=nicolaka/netshoot -- sleep 3600
kubectl -n claude-scratch exec -it debug -- bash
kubectl -n claude-scratch delete pod debug
```

For a build or test suite that does not fit the session's 2Gi, run a Job there with its own requests and limits
(same label, priority class and `activeDeadlineSeconds`), and copy the code in with `kubectl cp`.

## Postgres

`bash .claude/skills/scratch/scratch-db.sh`: `create <purpose>` (wakes the server, about 30 s), `list`, `drop <name>`,
`down`. Each test gets its own database, `scratch_<yyyymmdd>_<session>_<purpose>`; use schemas inside it if parts must
share it. Connection settings land in `~/.scratch-db/<name>.env`: load them with `set -a; . <file>; set +a`, or make a
Secret for a pod with `secret <name>`. Never print the file. Never use the `arr-stack` or `smarthome` clusters for
tests. A pod that has just started can be refused for a second or two, so retry the first connection.

## Leftovers

```sh
kubectl -n claude-scratch get pods,jobs,deploy,svc,cm,secret,pvc --show-labels
kubectl -n claude-scratch logs job/$(kubectl -n claude-scratch get jobs -o name | grep cleanup | tail -1 | cut -d/ -f2)
```

`claude-scratch/keep=true` exempts an object from the daily clean-up; use it only when the operator asks.
