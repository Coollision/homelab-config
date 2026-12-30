#!/bin/sh
# Turns the doorbell animations (AVIF, private repo cat-doorbell-animations) into small animated WebP files and
# stores them as ConfigMaps for the portal. They are deliberately not in git: this branch is public.
# Usage: scripts/cats.sh <path-to-cat-doorbell-animations>    Needs ffmpeg, img2webp, kubectl.
set -eu
src=${1:?path to the cat-doorbell-animations checkout}
ns=${NAMESPACE:-default}
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
for n in hello xmas newyear sinterklaas halloween easter; do
  mkdir "$tmp/$n"
  # stream 1 is the animation, stream 0 only a still
  ffmpeg -v error -i "$src/output/avif/cat_$n.avif" -map 0:1 -vf "fps=14,scale=320:320:flags=lanczos" "$tmp/$n/%03d.png"
  img2webp -loop 1 -d 71 -lossy -q 55 -m 6 "$tmp/$n"/*.png -o "$tmp/$n.webp" >/dev/null
  kubectl create configmap "guest-portal-cat-$n" -n "$ns" --from-file=cat.webp="$tmp/$n.webp" --dry-run=client -o yaml |
    { if kubectl get configmap "guest-portal-cat-$n" -n "$ns" >/dev/null 2>&1; then kubectl replace -f -; else kubectl create -f -; fi; }
done
