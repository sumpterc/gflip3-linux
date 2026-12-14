#!/bin/sh
# Regenerate MANIFEST after editing tree/ (new files get mode from the working copy, mtime = now).
set -eu; cd "$(dirname "$0")/tree"
find . -mindepth 1 | sort | while read p; do printf '%s %s %s %s\n' "$(stat -c %F "$p" | cut -c1)" "$(stat -c %a "$p")" "$(stat -c %Y "$p")" "$p"; done > ../MANIFEST
