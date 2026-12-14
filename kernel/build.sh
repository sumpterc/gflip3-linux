#!/bin/sh
# Build zImage + GF3 DTB + modules (+ out-of-tree sn7326) from the msm8916-mainline tree.
# KSRC: kernel tree at kernel/BASE_COMMIT (default build/linux; see README "Kernel"); KOUT: build dir
# (default build/kbuild).  The DTS here is the source of truth: it is copied into the tree before building.
# Outputs: build/zImage, build/gflip3.dtb, build/modules/ (staged tree) and
# build/gflip3-linux-modules.tar.zst (unpack over the rootfs: lib/modules/<release>/).
# Slow: about an hour on a Pi 5, several hours on a Pi 4.
set -eu
R=$(cd "$(dirname "$0")/.." && pwd)
KSRC=${KSRC:-$R/build/linux}; KOUT=${KOUT:-$R/build/kbuild}
want=$(cat "$R/kernel/BASE_COMMIT")
[ -d "$KSRC/.git" ] || { cat >&2 <<M
no kernel tree at $KSRC.  Fetch the pinned commit (about 250 MB):
  git init $KSRC && git -C $KSRC fetch --depth 1 https://github.com/msm8916-mainline/linux $want && git -C $KSRC checkout FETCH_HEAD
M
  exit 1; }
have=$(git -C "$KSRC" rev-parse HEAD)
[ "$want" = "$have" ] || echo "WARNING: $KSRC is at $have, repo pinned to $want" >&2
# Fixed, neutral build identity: the kernel banner (/proc/version) otherwise records the account and host
# name of whoever built it.  The timestamp is the pinned commit's date, so rebuilds do not differ by clock.
export KBUILD_BUILD_USER="${KBUILD_BUILD_USER:-gf3}" KBUILD_BUILD_HOST="${KBUILD_BUILD_HOST:-gflip3-linux}"
export KBUILD_BUILD_TIMESTAMP="${KBUILD_BUILD_TIMESTAMP:-$(TZ=UTC LC_ALL=C git -C "$KSRC" log -1 --date='format-local:%a %b %e %H:%M:%S UTC %Y' --format=%cd "$want" 2>/dev/null || echo 'Thu Jan  1 00:00:00 UTC 1970')}"
cp "$R/kernel/qcom-msm8909-alcatel-gflip3.dts" "$KSRC/arch/arm/boot/dts/qcom/"
for p in "$R"/patches/0*.patch; do   # already-applied patches fail --check and are skipped
  git -C "$KSRC" apply --check "$p" 2>/dev/null && git -C "$KSRC" apply "$p" && echo "applied $(basename "$p")" || true
done
mkdir -p "$KOUT" "$R/build"; cp "$R/kernel/config-6.12.1-gf3" "$KOUT/.config"
M="make -C $KSRC O=$KOUT ARCH=arm CROSS_COMPILE=${CROSS_COMPILE:-arm-linux-gnueabi-} -j$(nproc)"
$M olddefconfig
$M zImage modules qcom/qcom-msm8909-alcatel-gflip3.dtb
$M M="$R/kernel/sn7326" modules
cp "$KOUT/arch/arm/boot/zImage" "$R/build/zImage"
cp "$KOUT/arch/arm/boot/dts/qcom/qcom-msm8909-alcatel-gflip3.dtb" "$R/build/gflip3.dtb"
# modules: stripped, staged under build/modules, packed for the rootfs (the keypad driver lands in updates/)
rm -rf "$R/build/modules"
$M INSTALL_MOD_PATH="$R/build/modules" INSTALL_MOD_STRIP=1 modules_install
$M M="$R/kernel/sn7326" INSTALL_MOD_PATH="$R/build/modules" INSTALL_MOD_STRIP=1 INSTALL_MOD_DIR=updates modules_install
rm -f "$R"/build/modules/lib/modules/*/build "$R"/build/modules/lib/modules/*/source
tar -C "$R/build/modules" --sort=name --owner=0 --group=0 --numeric-owner --mtime=@0 -cf - lib | zstd -q -19 -T0 -f -o "$R/build/gflip3-linux-modules.tar.zst"
echo "kernel release: $(cat "$KOUT/include/config/kernel.release")"
