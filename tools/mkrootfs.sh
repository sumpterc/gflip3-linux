#!/bin/bash
# Build the Debian rootfs image the initramfs boots (/data/linux/rootfs.ext4 on the phone's userdata partition).
# Usage: sudo tools/mkrootfs.sh [OUT.ext4]            (default build/rootfs.ext4)
# Needs: debootstrap, e2fsprogs, git, zstd, and the ability to run armhf binaries (native on arm64/armhf hosts;
# on x86 install qemu-user-static + binfmt-support first).  Inputs:
#   go/out/gf3-box                       (make go)
#   build/gflip3-linux-modules.tar.zst   (make kernel, or the release download; override with GF3_MODULES=)
# Optional, from YOUR OWN phone (never redistributed, see docs/INSTALL.md):
#   GF3_FIRMWARE=DIR   copied to /lib/firmware       (modem + Wi-Fi/BT firmware)
#   GF3_RMTFS=DIR      copied to /var/lib/rmtfs      (modem_fs1 modem_fs2 modem_fsc modem_fsg xfile)
# The image contains: Debian 12 (armhf) + rootfs/PACKAGES + the rootfs/ overlay + unit states from rootfs/UNITS +
# kernel modules + gf3-box + rmtfs built with patches/rmtfs-xfile.patch.  Root password: gflip3 (change it).
set -euo pipefail
[ "$(id -u)" = 0 ] || { echo "run as root: sudo $0" >&2; exit 1; }
R=$(cd "$(dirname "$0")/.." && pwd)
OUT=$(realpath -m "${1:-$R/build/rootfs.ext4}"); SIZE_MB=${GF3_ROOTFS_MB:-1536}
SUITE=bookworm; MIRROR=${GF3_MIRROR:-http://deb.debian.org/debian}
MODS=${GF3_MODULES:-$R/build/gflip3-linux-modules.tar.zst}; BOX=$R/go/out/gf3-box
RMTFS_URL=https://github.com/linux-msm/rmtfs; RMTFS_COMMIT=b30a3eb38f9af283f18dbd3c7755653efc52c094
[ -f "$MODS" ] || { echo "missing $MODS (make kernel, or download the release modules and set GF3_MODULES=)" >&2; exit 1; }
[ -f "$BOX" ]  || { echo "missing $BOX (make go)" >&2; exit 1; }

T=$(mktemp -d); D=$T/root
cleanup() { for m in dev/pts dev sys proc; do umount -q "$D/$m" 2>/dev/null || true; done; rm -rf "$T"; }
trap cleanup EXIT
in_root() { chroot "$D" /usr/bin/env -i PATH=/usr/sbin:/usr/bin:/sbin:/bin DEBIAN_FRONTEND=noninteractive LC_ALL=C "$@"; }

# --- base system ---
debootstrap --arch=armhf --variant=minbase --include=systemd-sysv,udev,dbus,ca-certificates "$SUITE" "$D" "$MIRROR"
cat > "$D/etc/apt/sources.list" <<S
deb $MIRROR $SUITE main
deb $MIRROR $SUITE-updates main
deb http://deb.debian.org/debian-security/ $SUITE-security main
S
printf '#!/bin/sh\nexit 101\n' > "$D/usr/sbin/policy-rc.d"; chmod 755 "$D/usr/sbin/policy-rc.d"   # no daemons in the chroot
mount -t proc proc "$D/proc"; mount -t sysfs sys "$D/sys"; mount --bind /dev "$D/dev"; mount --bind /dev/pts "$D/dev/pts"
BASE="kmod iproute2 iputils-ping netbase procps psmisc e2fsprogs curl vim-tiny dropbear-bin openssh-client
  wpasupplicant iw systemd-resolved systemd-timesyncd libpam-systemd
  rmtfs tqftpserv qrtr-tools libqmi-utils i2c-tools evtest libasound2-plugin-bluez"
EXTRA=$(grep -vE '^\s*(#|$)' "$R/rootfs/PACKAGES" | tr '\n' ' ')
BUILD="gcc make libc6-dev pkgconf libqrtr-dev libudev-dev"
in_root apt-get update -qq
in_root apt-get install -y -qq --no-install-recommends $BASE $EXTRA $BUILD

# --- rmtfs with the xfile -> simlock mapping this modem asks for (installed as /usr/local/bin/rmtfs) ---
git clone -q "$RMTFS_URL" "$T/rmtfs"; git -C "$T/rmtfs" checkout -q "$RMTFS_COMMIT"
git -C "$T/rmtfs" apply "$R/patches/rmtfs-xfile.patch"
mkdir -p "$D/usr/local/src"; cp -a --no-preserve=ownership "$T/rmtfs" "$D/usr/local/src/rmtfs"; rm -rf "$D/usr/local/src/rmtfs/.git"
in_root make -s -C /usr/local/src/rmtfs rmtfs
install -m755 "$D/usr/local/src/rmtfs/rmtfs" "$D/usr/local/bin/rmtfs"; in_root make -s -C /usr/local/src/rmtfs clean
in_root apt-get purge -y -qq --autoremove $BUILD
in_root apt-get clean; rm -rf "$D"/var/lib/apt/lists/* "$D/usr/sbin/policy-rc.d"
for m in dev/pts dev sys proc; do umount "$D/$m"; done

# --- overlay, binaries, modules (same result as tools/provision.sh on a running phone) ---
tar -C "$R/rootfs" --exclude=./UNITS --exclude=./PACKAGES --exclude=./data -cf - . \
  | tar -C "$D" --keep-directory-symlink --no-same-owner -xf -
install -m755 "$BOX" "$D/usr/local/sbin/gf3-box"
for b in gf3-t9 gf3-padsim gf3-lid gf3-gnssprobe gf3-shell gf3-lidprobe gf3-vibrate; do ln -sf gf3-box "$D/usr/local/sbin/$b"; done
ln -sf ../sbin/gf3-box "$D/usr/local/bin/qmi-nas-ssp"
zstd -dc "$MODS" | tar -C "$D" --keep-directory-symlink --no-same-owner -xf -
for k in "$D"/lib/modules/*/; do depmod -b "$D" "$(basename "$k")"; done
mkdir -p "$D/data" "$D/var/lib/rmtfs" "$D/lib/firmware"
[ -z "${GF3_FIRMWARE:-}" ] || cp -a --no-preserve=ownership "$GF3_FIRMWARE/." "$D/lib/firmware/"
[ -z "${GF3_RMTFS:-}" ]    || cp -a --no-preserve=ownership "$GF3_RMTFS/." "$D/var/lib/rmtfs/"

# --- configuration ---
printf '# / is a loop-mounted ext4 image (/data/linux/rootfs.ext4) set up by the initramfs\n# /data is the userdata partition, moved here by the initramfs\ntmpfs /tmp tmpfs defaults,nosuid,nodev 0 0\n' > "$D/etc/fstab"
echo 'root:gflip3' | in_root chpasswd
W=$D/etc/wpa_supplicant/wpa_supplicant-wlan0.conf   # empty config; join networks from Settings > Wi-Fi on the phone
[ -e "$W" ] || { mkdir -p "$(dirname "$W")"; printf 'ctrl_interface=/run/wpa_supplicant\nupdate_config=1\n' > "$W"; chmod 600 "$W"; }
while read -r a u; do case "$a" in \#*|"") continue;; esac
  systemctl --root="$D" -q "$a" "$u" 2>/dev/null || echo "  note: could not $a $u" >&2
done < "$R/rootfs/UNITS"
rm -f "$D"/etc/dropbear/*host_key* "$D/etc/machine-id"; : > "$D/etc/machine-id"   # per-device secrets/ids are made on first boot

# --- image ---
mkdir -p "$(dirname "$OUT")"; rm -f "$OUT"; truncate -s "${SIZE_MB}M" "$OUT"
mke2fs -q -F -t ext4 -L gf3-rootfs -d "$D" "$OUT"
[ -z "${SUDO_UID:-}" ] || chown "$SUDO_UID:${SUDO_GID:-$SUDO_UID}" "$OUT"
echo "wrote $OUT ($(du -h "$OUT" | cut -f1) used of ${SIZE_MB}M)"
