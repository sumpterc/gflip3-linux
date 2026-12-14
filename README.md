# Go Flip 3 (Alcatel 4052W) — Debian on mainline Linux

Mainline Linux 6.12 and Debian 12 on the Alcatel Go Flip 3 flip phone (Qualcomm MSM8909, 512 MB RAM), with a
keypad-driven console UI for both displays.

> **This replaces KaiOS and can brick the phone.** Phone calls, SMS and the camera are not implemented.
> There is no warranty. Read [docs/INSTALL.md](docs/INSTALL.md) completely, and back up every partition,
> before you flash anything.

**Works:** inner display (240×320) and lid display (128×128), keypad with T9 text entry, Wi-Fi, Bluetooth
(pairing, A2DP/HFP audio through bluez-alsa), onboard audio (speaker, earpiece, headphones, microphones),
vibrator, battery and charger, USB serial console + USB network (with tethering), SSH, microSD.
**Experimental, off by default:** the modem (QMI diagnostics only; no calls or SMS).

## What is in this repository

| Path | What |
|---|---|
| `kernel/` | GF3 DTS, full `.config`, out-of-tree `sn7326` keypad driver, `build.sh` (msm8916-mainline @ `BASE_COMMIT`) |
| `patches/` | kernel patches applied by `kernel/build.sh` (`0*.patch`): DTS Makefile, MSM8909 audio (`0002` q6afe digital-codec clock, `0003` QDSP6 sound card), `0004` rpmsg fix; `rmtfs-xfile.patch` is for rmtfs, applied by `tools/mkrootfs.sh` |
| `initramfs/` | init tree + `MANIFEST` (modes/mtimes); `build.sh` is deterministic |
| `boot/` | `mkboot.py` (header v0 packer matching the stock bootloader), `sign.sh` (AOSP verity test key), `cmdline` |
| `go/` | `gf3-box`: one static ARMv7 multi-call binary; `gf3-shell`, `gf3-lidprobe`, `gf3-t9`, `gf3-lid`, `gf3-padsim`, `qmi-nas-ssp`, `gf3-gnssprobe`, `gf3-vibrate` are symlinks to it (`applets/`, `t9/`, `internal/`) |
| `ui-mockups/` | D · Console+ mockups that `gf3-shell` implements |
| `rootfs/` | overlay for the Debian root filesystem; `UNITS` = unit states, `PACKAGES` = extra Debian packages |
| `tools/` | `mkrootfs.sh` (build the root filesystem image), `fetch-signer.sh`, `provision.sh` (apply `rootfs/` + Go binaries to a running phone), `gf3` (host helper: `sh status push pull log snapshot flash-boot share`) |
| `docs/INSTALL.md` | installation guide |
| `RELEASE` | checksums and test status of the published boot image and modules |

What is **not** here, and cannot be: the radio firmware and calibration data (you copy them from your own
phone), and any means of getting write access to a stock phone. See [docs/INSTALL.md](docs/INSTALL.md).

## Building

Host: Debian, Ubuntu or Raspberry Pi OS.

```sh
sudo apt install build-essential bc bison flex libssl-dev libelf-dev dwarves kmod zstd cpio \
     gcc-arm-linux-gnueabihf golang default-jre-headless python3 curl unzip git debootstrap e2fsprogs
```

| Step | Command | Result |
|---|---|---|
| Kernel, DTB, modules | `make kernel CROSS_COMPILE=arm-linux-gnueabihf-` | `build/zImage`, `build/gflip3.dtb`, `build/gflip3-linux-modules.tar.zst` |
| Signing tool | `tools/fetch-signer.sh` | `build/boot_editor_v15_r1/aosp/` |
| Boot image | `make boot` | `build/boot.img` (signed) |
| Userspace | `make go` | `go/out/gf3-box` |
| Root filesystem | `sudo tools/mkrootfs.sh` | `build/rootfs.ext4` |

- **Kernel source.** `kernel/build.sh` expects the [msm8916-mainline](https://github.com/msm8916-mainline/linux)
  tree at the commit in `kernel/BASE_COMMIT` under `build/linux` (or `KSRC=`); run without it, the script prints
  the fetch command. The build takes about an hour on a Pi 5 and several hours on a Pi 4. It sets a fixed build
  user, host and timestamp, so the kernel does not record who built it.
- **Signing.** The stock bootloader only boots images signed with the public AOSP verity test key.
  `boot/sign.sh` uses AOSP `boot_signer` (needs Java 11+); `tools/fetch-signer.sh` downloads it and the test keys
  from the [Android_boot_image_editor](https://github.com/cfig/Android_boot_image_editor) v15_r1 release.
  Set `GF3_AOSP=` to use a copy elsewhere.
- **Prebuilt downloads.** The release page carries a signed boot image and the matching modules archive;
  `make verify-release IMG=… MODULES=…` checks them against `RELEASE` and verifies the signature.

Safety rules the tools enforce or assume: only signed images go to the `boot` partition (`gf3 flash-boot`
refuses unsigned ones, saves the current image and reads back what it wrote); nothing ever writes the
firmware, NV or `misc` partitions. Secrets stay out of git: `wpa_supplicant-wlan0.conf`, dropbear host keys,
`/etc/shadow`.

## Security defaults

A fresh install has root password `gflip3`, password SSH on port 22, root auto-login on the USB serial
console, and the same fixed Wi-Fi/Bluetooth addresses on every phone. That is convenient for bring-up and
wrong for daily use: see "Defaults you should change" in [docs/INSTALL.md](docs/INSTALL.md).

## gf3-shell (phone UI)

`gf3-shell.service` owns tty1 (KD_GRAPHICS, draws into fb0), grabs the keypad and runs T9 in-process, blanks the
inner panel on lid close / idle, and drives the 128×128 outer panel from userspace (spidev + GPIO 20/23, AW2027
backlight over i2c-dev; config `/etc/gf3-shell/lid.conf`, bring-up tool `gf3-lidprobe`). Saved Run commands and
settings live in `/var/lib/gf3-shell/`. Screens can be rendered on the host: `gf3-box gf3-shell --render DIR`.
`kill -USR1` the service to dump `/run/gf3-shell/{inner,lid}.png`.

Rollback to the plain console: `systemctl disable --now gf3-shell && systemctl enable --now getty@tty1 gf3-t9 gf3-lid`
(the unit's `OnFailure=` does the same automatically if it keeps crashing).

## Bluetooth

`gf3-bt on|off|status|devices|scan|pair|connect|disconnect|forget`. wcn36xx BT comes up *unconfigured* (no public
address), so `gf3-bt-addr.service` (started by udev for `hci0`) sets `02:67:66:33:01:02` and restores the saved
on/off (`/var/lib/gf3-bt/on`; bluez `AutoEnable=false`). gf3-shell is bluez's **default pairing agent**: codes show on
the phone (OK = pair, Back = no), also for pairings started over ssh. bluez-alsa offers A2DP + HFP/HSP gateway:
`aplay -D bluealsa file.wav`, `arecord -D bluealsa:PROFILE=sco ...`. UI: Apps › Bluetooth / Settings › Bluetooth.

## Audio

MSM8909's LPASS and codec clocks belong to the **modem's QDSP6**, so onboard audio exists only while the modem runs.
`gf3-audio on` starts it if needed, then loads the (boot-blacklisted) codec + card modules; `gf3-audio off` undoes it.
`gf3-audio route speaker|headphones|earpiece|auto`, `mic handset|headset`, `volume 0-100` (also the side keys),
`tone`, `beep`, `record FILE [s]`, `status`. Default ALSA device = the onboard card (`/etc/asound.conf`).
UI: Apps › Sound, Apps › Recorder (WAVs in `/root/rec`).

How it works (DT in `kernel/qcom-msm8909-alcatel-gflip3.dts`, modules in `rootfs/lib/modules/*/updates/`):
- APR on the modem SMD edge → q6core/afe/asm/adm; sound card `qcom,msm8916-qdsp6-sndcard`, PM8909 analog codec
  (pm8916-compatible), SoC digital codec at 0x771c000.
- Digital-codec MCLK: `q6afe-digcdc-clk` (patch 0002) — this firmware rejects the old `INT_DIGITAL_CDC_CLK_CONFIG`
  and accepts AFE `CLOCK_SET` id `INTERNAL_DIGITAL_CODEC_CORE`, 9.6 MHz, root 0.
- MI2S bit clocks via `CLOCK_SET` IBIT ids (`bitclk_v2=1`; the old LPAIF call is accepted but no data moves), and
  primary + tertiary ports are **clock slaves** to the codec (`slave_mask=5`): the codec clocks I2S from its own
  MCLK (1.6 MHz), so with LPASS as master the data slipped 25:24. Options live in `/etc/modprobe.d/gf3-audio.conf`.
- Speaker driver supply = TLMM gpio4 (`gf3-spkdrv.service`, only while the speaker route is active).
- The two audio modules are also kept prebuilt in `rootfs/lib/modules/*/updates/` so that `make provision` can add
  them to a phone whose kernel predates patches 0002/0003; a kernel built from this repository already includes them.

## Wi-Fi picker, notifications, vibrator

Settings › Wi-Fi › Networks…: scan, join (T9 passphrase), connect/forget saved networks through `wpa_cli`; the
config is saved only after a connection succeeds (`update_config` is switched on at runtime). Notifications (charger,
low battery, Bluetooth connect/disconnect, headphones, Run commands finishing unwatched) show on home + lid, vibrate
(`gf3-vibrate on_ms [off_ms on_ms ...]`, PM8909 motor) and beep while audio is on; toggles in Apps › Sound.


## License

GPL-2.0. See [LICENSE](LICENSE). This project includes and derives from GPL-2.0
Linux kernel code; the whole repository is released under GPL-2.0 for consistency.
See [THIRD-PARTY-NOTICES.md](THIRD-PARTY-NOTICES.md) for the provenance of bundled
components (busybox binary, hardware description derived from the stock kernel, AOSP test-key reference).
