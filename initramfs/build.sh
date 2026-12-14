#!/bin/sh
# Build the initramfs cpio.gz from tree/ + MANIFEST ("type mode mtime path"); git keeps neither empty dirs,
# modes nor mtimes, so MANIFEST restores them.  cpio --reproducible renumbers inodes -> output is a pure
# function of the repo.  Usage: build.sh OUT.img
set -eu
here=$(cd "$(dirname "$0")" && pwd); out=$(realpath -m "$1")
stage=$(mktemp -d); trap 'rm -rf "$stage"' EXIT
cp -a "$here/tree/." "$stage/"
cd "$stage"
find . -mindepth 1 | sort > "$stage.have"
awk '{print $4}' "$here/MANIFEST" | sort > "$stage.want"
extra=$(comm -23 "$stage.have" "$stage.want"); rm -f "$stage.have" "$stage.want"
[ -z "$extra" ] || { echo "not in MANIFEST (run initramfs/manifest.sh): $extra" >&2; exit 1; }
while read -r t mode mtime p; do
  [ "$t" = d ] && mkdir -p "$p"
  [ -e "$p" ] || { echo "MANIFEST lists missing $p" >&2; exit 1; }
  chmod "$mode" "$p"
done < "$here/MANIFEST"
tac "$here/MANIFEST" | while read -r t mode mtime p; do touch -h -d "@$mtime" "$p"; done   # children before parents
touch -d @0 .
find . | sort | cpio --quiet --reproducible -o -H newc -R 0:0 | gzip -9n > "$out"
