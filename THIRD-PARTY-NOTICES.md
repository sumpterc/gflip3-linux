# Third-party components and provenance

This repository is for installing mainline Linux on the Alcatel Go Flip 3 (4052W).
Most of it is original work, but it ships or derives from a few third-party pieces.
Provenance is recorded here so downstream users and redistributors can meet the
relevant obligations.

## GPL / copyleft (derived from the Linux kernel)

- `kernel/qcom-msm8909-alcatel-gflip3.dts`, `kernel/sn7326/` (out-of-tree keypad
  driver), `kernel/config-6.12.1-gf3`, and everything in `patches/` are written
  against, or derived from, the mainline Linux kernel and are licensed **GPL-2.0**.
- `rootfs/lib/modules/.../updates/*.ko.zst` are our own builds of GPL-2.0 kernel
  modules (`q6afe-digcdc-clk`, `snd-soc-apq8016-sbc`). Source is the kernel tree at
  `kernel/BASE_COMMIT` plus the patches in `patches/`.
- `go/applets/shell/assets_gen.go` embeds the kernel's VGA 8x16 console font
  (`lib/fonts/font_8x16.c`, GPL-2.0).

## Hardware description derived from the stock (KaiOS) kernel

The phone ships with a vendor Linux 3.10 kernel, which is itself GPL-2.0 software.
The hardware description in this repository was worked out from that kernel, its
device tree as found in the stock boot image, and the running device:

- `kernel/qcom-msm8909-alcatel-gflip3.dts` is derived from the downstream device tree
  the stock bootloader selects (pin assignments, regulators, keymap, battery and
  charger data, audio routing), rewritten for mainline bindings.
- `rootfs/etc/gf3-shell/lid.conf` (outer 128x128 panel): the wiring comes from the
  stock device tree; the init sequence and RAM window are those of the stock
  kernel's ST7735S driver, recovered by analysing that kernel's binary.
- `initramfs/tree/lib/firmware/alcatel,gflip3-st7789h2.bin` (inner panel) is a
  102-byte Sitronix ST7789H2 init sequence in the standard Linux `panel-mipi-dbi`
  firmware format. How this particular table was first obtained was not recorded
  during bring-up. Its commands are standard ST7789H2 registers and its values are
  tuning constants for this physical panel; treat it as having the same origin as
  the rest of the hardware description above (the stock GPL-2.0 kernel).

All of the above is released under GPL-2.0 like the rest of the repository (see
LICENSE).

## Prebuilt binary — busybox (GPL-2.0)

- `initramfs/tree/bin/busybox` is the unmodified official upstream prebuilt binary
  **BusyBox v1.31.0**, static, musl, ARMv7:
  <https://busybox.net/downloads/binaries/1.31.0-defconfig-multiarch-musl/busybox-armv7l>
  SHA-256 `cd04052b8b6885f75f50b2a280bfcbf849d8710c8e61d369c533acf307eda064`.
- Corresponding source: <https://busybox.net/downloads/busybox-1.31.0.tar.bz2>,
  built with its default configuration (`make defconfig`).

## Release downloads (boot image and modules archive)

The files on the release page are built from this repository and contain only free software:

- the boot image = Linux kernel (GPL-2.0) built from
  <https://github.com/msm8916-mainline/linux> at the commit in `kernel/BASE_COMMIT`, with
  `kernel/config-6.12.1-gf3`, the patches in `patches/0*.patch` and the device tree in `kernel/`;
  plus the initramfs from `initramfs/` (our init script, the panel init table, and the busybox
  binary described above). It is signed with the public AOSP verity test key.
- the modules archive = the kernel modules of that same build, plus `kernel/sn7326`.

This repository at the release tag, together with the two upstream sources named above, is the
complete corresponding source for those binaries.

## Fetched at build time, not included

- `tools/mkrootfs.sh` downloads Debian 12 packages from the Debian archive, and builds
  [rmtfs](https://github.com/linux-msm/rmtfs) (BSD-3-Clause) with `patches/rmtfs-xfile.patch`.
  A root filesystem image built this way is yours to use; if you redistribute one, the licenses
  of every package inside it apply to you, and it must not contain your phone's firmware.
- `tools/fetch-signer.sh` downloads AOSP `boot_signer` and the AOSP verity test keys
  (Apache-2.0) as packaged by
  [Android_boot_image_editor](https://github.com/cfig/Android_boot_image_editor) v15_r1.

## Go dependency

- `github.com/godbus/dbus/v5` (BSD-2-Clause), fetched by the Go toolchain at build
  time; not vendored here.

## Referenced but NOT included

- `boot/sign.sh` signs boot images with the **public AOSP verity *test* keys**
  (Apache-2.0), which the GF3 stock bootloader accepts. The keys themselves are not
  in this repo; `tools/fetch-signer.sh` downloads them into `build/`.

## Not present (kept out of this repo by design)

- No stock kernel, boot image, or decompiled device tree; only the mainline-format
  files described above.
- No radio firmware (`modem.*`, `mba.mbn`, `wcnss.*`, WCNSS NV/config files) and no EDL
  programmer; users copy firmware from their own phone (docs/INSTALL.md).
- No proprietary Qualcomm/Alcatel baseband (`modem.bin`) image, disassembly, hashes,
  or patches.
- No device identifiers (IMEI / serial / NV dumps).
- No Wi-Fi credentials, SSH host keys, or `/etc/shadow`.
