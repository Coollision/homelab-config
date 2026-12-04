#!/usr/bin/env bash
# Render-diff regression harness for the Helm libraries (lib/shared-lib, arr-lib, longhorn-storage-lib).
#
# Renders every chart that depends on a lib (directly or via another lib) at <base-ref> and in the
# working tree (tracked + untracked files), then diffs the two outputs. Empty diff = no app's
# rendered output changed.
#
# Usage:
#   scripts/render-diff.sh [base-ref]       # default base-ref: HEAD
#   EXPECT_DIFF=1 scripts/render-diff.sh    # a diff is intended: print it, exit 0
#   JOBS=8 scripts/render-diff.sh           # parallelism (default 4)
#   TESTS_REF=tests scripts/render-diff.sh  # branch whose tests/ apps are overlaid (default: tests)
#   STRICT=1 scripts/render-diff.sh         # a skipped chart (DEPFAIL identical in both trees) fails instead of being ignored (CI)
#
# Notes:
#   - Release name = chart dir basename, namespace = parent dir name (as the ApplicationSets do).
#   - charts/ and Chart.lock are deleted before rendering so a stale vendored lib is never used.
#   - <secret:...> placeholders stay literal, so the diff never holds secrets.
#   - Remote chart dependencies need their helm repos added once; --skip-refresh keeps it offline.
# Exit: 0 = no diff (or EXPECT_DIFF=1), 1 = diff or render failure, 2 = bad usage.
set -euo pipefail

case "${1:-}" in
  -h|--help) sed -n '2,/^set -euo/p' "$0" | sed '$d' | sed 's/^# \{0,1\}//'; exit 0 ;;
esac

export PATH="/opt/homebrew/bin:$PATH"
cd "$(git rev-parse --show-toplevel)"

base_ref=${1:-HEAD}
tests_ref=${TESTS_REF:-tests}
jobs=${JOBS:-4}
git rev-parse --verify --quiet "$base_ref^{commit}" >/dev/null || { echo "render-diff: unknown ref $base_ref" >&2; exit 2; }

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
mkdir -p "$tmp/base" "$tmp/cand" "$tmp/out-base" "$tmp/out-cand"

# Base tree from git, candidate tree = working tree (tracked + untracked, minus deleted files).
git archive "$base_ref" | tar -x -C "$tmp/base"
git ls-files -z --cached --others --exclude-standard | while IFS= read -r -d '' f; do
  [ -e "$f" ] && printf '%s\0' "$f"
done | tar --null -T - -cf - | tar -x -C "$tmp/cand"

# Overlay the tests-branch apps onto both trees so they render against both libs.
if git rev-parse --verify --quiet "refs/heads/$tests_ref" >/dev/null; then
  for t in base cand; do git archive "refs/heads/$tests_ref" tests | tar -x -C "$tmp/$t"; done
fi

# One render job: $1 = tree root, $2 = chart dir (relative), $3 = output dir.
cat > "$tmp/render-one.sh" <<'INNER'
#!/usr/bin/env bash
set -uo pipefail
root=$1; d=$2; out=$3
key=${d//\//__}
rm -rf "$root/$d/charts" "$root/$d/Chart.lock"
if ! log=$(cd "$root/$d" && helm dependency update --skip-refresh 2>&1); then
  printf 'DEPFAIL %s\n%s\n' "$d" "$log" > "$out/$key.fail"; exit 0
fi
ns=$(basename "$(dirname "$d")")
if ! log=$(helm template "$(basename "$d")" "$root/$d" --namespace "$ns" 2>&1); then
  printf 'RENDERFAIL %s\n%s\n' "$d" "$log" > "$out/$key.fail"; exit 0
fi
printf '%s\n' "$log" > "$out/$key.yaml"
INNER
chmod +x "$tmp/render-one.sh"

# Charts depending on a lib (directly or transitively); skips disabled-*, vendored charts/ and lib/ itself.
list_charts() {
  (cd "$1" && find . -name Chart.yaml -not -path '*/charts/*' -not -path '*/disabled-*' -not -path './lib/*' \
    | sed 's|^\./||' | sort \
    | xargs grep -lE 'repository:[[:space:]]*file://.*(shared-lib|arr-lib|longhorn-storage-lib)' \
    | xargs -n1 dirname) || true
}

for t in base cand; do
  list_charts "$tmp/$t" > "$tmp/list-$t"
  xargs -P "$jobs" -I{} "$tmp/render-one.sh" "$tmp/$t" {} "$tmp/out-$t" < "$tmp/list-$t"
done

rendered=$(find "$tmp/out-cand" -name '*.yaml' | wc -l | tr -d ' ')
# A failure that is identical in both trees (e.g. a remote dependency whose helm repo is not added
# locally) is reported as skipped; a failure that differs between the trees is a real failure.
fails=0; skipped=0
for f in "$tmp"/out-cand/*.fail "$tmp"/out-base/*.fail; do
  [ -e "$f" ] || continue
  n=$(basename "$f")
  case "$f" in "$tmp"/out-base/*) [ -e "$tmp/out-cand/$n" ] && continue ;; esac
  if [ -e "$tmp/out-base/$n" ] && [ -e "$tmp/out-cand/$n" ] && cmp -s "$tmp/out-base/$n" "$tmp/out-cand/$n"; then
    if [ -n "${STRICT:-}" ]; then fails=$((fails + 1)); else skipped=$((skipped + 1)); fi
    head -2 "$f" >&2
  else
    fails=$((fails + 1)); head -5 "$f" >&2
  fi
done
diff -ru "$tmp/out-base" "$tmp/out-cand" | sed "s|$tmp/||g" > "$tmp/render.diff" || true
difffiles=$(grep -c '^diff ' "$tmp/render.diff" || true)

cat "$tmp/render.diff"
echo "render-diff: base=$base_ref charts=$(wc -l < "$tmp/list-cand" | tr -d ' ') rendered=$rendered with-diff=$difffiles failures=$fails skipped=$skipped" >&2
[ "$fails" -gt 0 ] && exit 1
if [ -s "$tmp/render.diff" ]; then
  [ -n "${EXPECT_DIFF:-}" ] && exit 0
  exit 1
fi
exit 0
