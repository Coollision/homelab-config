#!/usr/bin/env bash
# Test databases on the shared scratch Postgres (namespace claude-scratch). Passwords go to 0600 files or a Secret,
# never to the screen.
#   scratch-db.sh up | list | down
#   scratch-db.sh create <purpose>    new database and role, connection settings in ~/.scratch-db/<name>.env
#   scratch-db.sh env <name>          new password for an existing database (to share it with another session)
#   scratch-db.sh secret <name>       the same settings as a Secret in claude-scratch, for a pod's envFrom
#   scratch-db.sh drop <name>
set -euo pipefail
NS=claude-scratch
dir="${SCRATCH_DB_DIR:-$HOME/.scratch-db}"
sid="${CLAUDE_CODE_REMOTE_SESSION_ID:-laptop}"
sid8="$(printf %s "$sid" | tr '[:upper:]' '[:lower:]' | tr -cd 'a-z0-9' | tail -c 8)"
k() { kubectl -n "$NS" "$@"; }
die() { echo "scratch-db: $*" >&2; exit 1; }
valid() { [[ "${1:-}" =~ ^scratch_[0-9]{8}_[a-z0-9_]+$ ]] && [ ${#1} -le 63 ] || die "not a scratch database name: ${1:-}"; }

up() {
  local pod=""
  k annotate cluster scratch-db cnpg.io/hibernation=off --overwrite >/dev/null
  for _ in $(seq 60); do
    pod="$(k get pods -l cnpg.io/cluster=scratch-db,cnpg.io/instanceRole=primary -o name)"
    [ -n "$pod" ] && k wait --for=condition=Ready "$pod" --timeout=5s >/dev/null 2>&1 && { echo "$pod"; return; }
    sleep 5
  done
  die "did not start; see kubectl -n $NS get cluster,pods"
}
# SQL goes over stdin so that no password ends up in a process list or an API request URL.
sql() { kubectl -n "$NS" exec -i "$pod" -c postgres -- psql -XAtq -v ON_ERROR_STOP=1; }

write_env() { # name: set a fresh password and store the connection settings
  local pw; pw="$(od -An -tx1 -N18 /dev/urandom | tr -d ' \n')"
  echo "alter role \"$1\" password '$pw'" | sql
  mkdir -p "$dir"; chmod 700 "$dir"
  (umask 077; printf 'PGHOST=scratch-db-rw.%s.svc.cluster.local\nPGPORT=5432\nPGDATABASE=%s\nPGUSER=%s\nPGPASSWORD=%s\n' \
    "$NS" "$1" "$1" "$pw" > "$dir/$1.env")
  echo "$1: settings in $dir/$1.env (do not print it)"
}

cmd="${1:-}"; [ $# -gt 0 ] && shift
case "$cmd" in
  up) up >/dev/null; echo "scratch-db is up" ;;
  create)
    purpose="$(printf %s "${1:-test}" | tr '[:upper:]' '[:lower:]' | tr -c 'a-z0-9' '_' | cut -c1-30 | sed 's/_*$//')"
    name="scratch_$(date -u +%Y%m%d)_${sid8}_${purpose:-test}"; pod="$(up)"
    printf 'create role "%s" login;\ncreate database "%s" owner "%s";\nrevoke all on database "%s" from public;\n' \
      "$name" "$name" "$name" "$name" | sql
    write_env "$name" ;;
  env) valid "${1:-}"; pod="$(up)"; write_env "$1" ;;
  secret)
    valid "${1:-}"; [ -f "$dir/$1.env" ] || die "no $dir/$1.env; run: scratch-db.sh env $1"
    s="$(printf %s "$1" | tr _ -)"
    k create secret generic "$s" --from-env-file="$dir/$1.env" >/dev/null
    k label secret "$s" "claude-scratch/session=$sid" >/dev/null
    echo "secret/$s in $NS" ;;
  list) pod="$(up)"; echo "select datname, pg_size_pretty(pg_database_size(datname)) from pg_database where datname like 'scratch\_%' order by 1" | sql ;;
  drop)
    valid "${1:-}"; pod="$(up)"
    printf 'drop database if exists "%s" with (force);\ndrop role if exists "%s";\n' "$1" "$1" | sql
    rm -f "$dir/$1.env"; echo "dropped $1" ;;
  down)
    pod="$(up)"
    busy="$(echo "select count(*) from pg_stat_activity where datname like 'scratch\_%' and backend_type = 'client backend'" | sql)"
    [ "$busy" = 0 ] || die "left awake: $busy connection(s)"
    k annotate cluster scratch-db cnpg.io/hibernation=on --overwrite >/dev/null; echo "scratch-db put to sleep" ;;
  *) sed -n '2,9p' "$0"; exit 2 ;;
esac
