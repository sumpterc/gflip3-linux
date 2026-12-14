#!/bin/bash
# Apply rootfs/ overlay + rootfs/UNITS to the phone.  Idempotent: only files whose content or mode differ
# are copied; prints what changed; `--dry-run` shows the diff without writing.
set -euo pipefail
R=$(cd "$(dirname "$0")/.." && pwd); H=${GF3_HOST:-gf3}; DRY=${1:-}
# stage = rootfs/ overlay + Go binaries from go/out (run `make go` first)
STAGE=$(mktemp -d); trap 'rm -rf "$STAGE"' EXIT
cp -a "$R/rootfs/." "$STAGE/"; rm -f "$STAGE/UNITS" "$STAGE/PACKAGES"
mkdir -p "$STAGE/usr/local/sbin" "$STAGE/usr/local/bin"
install -m755 "$R/go/out/gf3-box" "$STAGE/usr/local/sbin/gf3-box"   # multi-call; applets are symlinks
for b in gf3-t9 gf3-padsim gf3-lid gf3-gnssprobe gf3-shell gf3-lidprobe gf3-vibrate; do ln -s gf3-box "$STAGE/usr/local/sbin/$b"; done
ln -s ../sbin/gf3-box "$STAGE/usr/local/bin/qmi-nas-ssp"
# packages (rootfs/PACKAGES) before files, so overlay conffiles win; --force-confold keeps them on later upgrades
want=$(grep -vE '^\s*(#|$)' "$R/rootfs/PACKAGES" | tr '\n' ' ')
missing=$(ssh -o BatchMode=yes "$H" "for p in $want; do dpkg-query -W -f='\${Status}' \$p 2>/dev/null | grep -q 'ok installed' || echo \$p; done")
if [ -z "$missing" ]; then echo "packages: up to date"; else
  echo "packages missing:" $missing
  [ "$DRY" = --dry-run ] || ssh -o BatchMode=yes "$H" "export DEBIAN_FRONTEND=noninteractive; apt-get update -qq && apt-get install -y -qq --no-install-recommends -o Dpkg::Options::=--force-confold $(echo $missing)" | tail -3
fi
cd "$STAGE"
# managed = regular files + symlinks (symlinks compare as "link:<target> l")
mapfile -t files < <(find . \( -type f -o -type l \) | sed 's|^\./||' | sort)
local_sums=$(for f in "${files[@]}"; do if [ -L "$f" ]; then printf 'link:%s l %s\n' "$(readlink "$f")" "$f"
  else printf '%s %s %s\n' "$(md5sum < "$f" | cut -c1-32)" "$(stat -c %a "$f")" "$f"; fi; done)
remote_sums=$(printf '%s\n' "${files[@]}" | ssh -o BatchMode=yes "$H" 'while read f; do if [ -L "/$f" ]; then printf "link:%s l %s\n" "$(readlink "/$f")" "$f"; elif [ -f "/$f" ]; then printf "%s %s %s\n" "$(md5sum < "/$f" | cut -c1-32)" "$(stat -c %a "/$f")" "$f"; else echo "- - $f"; fi; done')
changed=$(diff <(echo "$remote_sums") <(echo "$local_sums") | sed -n 's/^> [^ ]* [^ ]* //p' || true)
if [ -z "$changed" ]; then echo "files: up to date (${#files[@]} managed)"; else
  echo "files changed:"; echo "$changed" | sed 's/^/  /'
  if [ "$DRY" = --dry-run ]; then for f in $changed; do ssh -o BatchMode=yes "$H" "cat /$f 2>/dev/null" | diff -u --label "phone:/$f" - --label "repo:$f" "$f" || true; done
  else echo "$changed" | tar -cf - --owner=0 --group=0 -T - | ssh -o BatchMode=yes "$H" 'tar -xf - -C / --no-same-owner --no-overwrite-dir'; fi
fi
[ "$DRY" = --dry-run ] && exit 0
# unit states
ssh -o BatchMode=yes "$H" 'systemctl daemon-reload; while read a u; do case "$a" in \#*|"") continue;; esac
  case "$a" in
    enable)  systemctl is-enabled -q "$u" 2>/dev/null || { systemctl enable -q "$u" && echo "  enabled $u"; } ;;
    disable) [ "$(systemctl is-enabled "$u" 2>/dev/null)" = disabled ] || { systemctl disable -q "$u" && echo "  disabled $u"; } ;;
    mask)    [ "$(systemctl is-enabled "$u" 2>/dev/null)" = masked ] || { systemctl mask -q "$u" && echo "  masked $u"; } ;;
    unmask)  [ "$(systemctl is-enabled "$u" 2>/dev/null)" != masked ] || { systemctl unmask -q "$u" && echo "  unmasked $u"; } ;;
  esac; done' < "$R/rootfs/UNITS"
echo "$changed" | grep -q '^lib/modules/' && ssh -o BatchMode=yes "$H" 'depmod -a && echo "  depmod -a"' || true
[ -n "$changed" ] && echo "note: restart affected services or reboot to activate changes" || true
