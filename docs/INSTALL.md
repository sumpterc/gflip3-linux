# Installing Linux on an Alcatel Go Flip 3 (4052W)

> **Read this first.**
> - This **replaces KaiOS**. The phone stops being a KaiOS phone; phone calls, SMS and the camera are not
>   implemented here.
> - You can **brick the phone**. A boot image the bootloader does not accept drops the phone into Qualcomm
>   emergency download mode (USB id `05c6:9008`), and getting out again needs tools this project does not provide.
> - There is **no warranty** (see LICENSE). You do this to your own phone, at your own risk.
> - Developed on one T-Mobile 4052W. Other Go Flip 3 variants are untested.

## What has and has not been verified

- The reference phone was brought up by hand over many iterations. The configuration in this repository is
  what runs on it.
- `tools/mkrootfs.sh` and this guide reconstruct that setup as a repeatable procedure. The script has been
  run to completion on a build host, but an image produced by it has **not yet been booted on a phone**.
- The release boot image is a rebuild from this repository's sources; see `RELEASE` for exactly what has
  been tested on hardware and what has not.

Treat your first install as bring-up: keep your backups and a way to restore them at hand.

## 0. What you need

- A Linux host (Debian/Ubuntu/Raspberry Pi OS) and a USB cable.
- A way to **read and write partitions on the stock phone**: either a root shell on KaiOS, or an EDL
  (emergency download) tool together with a programmer ("firehose") binary that matches your device.
  Neither is provided or linked here: the programmer is a proprietary vendor file, and how you obtain access
  to your own phone is up to you.
- Roughly 1.7 GB free on the phone's `userdata` partition (2.6 GB total).

## 1. Back up every partition

Before changing anything, copy **all** partitions off the phone and verify the copies (checksums, twice).
The ones that cannot be recreated are `modemst1`, `modemst2`, `fsg`, `fsc`, `simlock`, `persist`, `sec`,
`devinfo` and `misc`: they hold this phone's radio calibration and identity. Also keep `boot`, `recovery`,
`system`, `cache`, `modem` and `aboot`: together they are your only way back to KaiOS.

Keep these backups private. They contain your IMEI and other identifiers, and proprietary software you may
not redistribute.

**Never write** `modemst1`, `modemst2`, `fsg`, `fsc`, `simlock`, `persist`, `sec`, `devinfo`, `misc`, `modem`,
`sbl1`, `aboot`, `rpm`, `tz` or their backups. This project only ever writes the `boot` partition and files
inside `userdata`.

## 2. Collect firmware from your own phone

The radios need firmware that only your phone can legally supply. Make two directories on the host.

**`firmware/`** (becomes `/lib/firmware`)

| Files | Where they come from |
|---|---|
| `mba.mbn`, `modem.mdt`, `modem.b00` … `modem.b22`, `modem_pr/` | the `image/` folder of the `modem` partition (a FAT filesystem; mount your backup read-only) |
| `wcnss.mdt`, `wcnss.b00` … `wcnss.b12` | same place |
| `wlan/prima/WCNSS_qcom_cfg.ini`, `wlan/prima/WCNSS_qcom_wlan_nv.bin` | the stock software, not the `modem` partition. Search your `system` and `persist` backups for these two file names. |

**`rmtfs/`** (becomes `/var/lib/rmtfs`): plain copies of five partitions under new names. The modem reads
and writes these *copies*, so the real partitions are never touched.

| File | Copy of partition | Size |
|---|---|---|
| `modem_fs1` | `modemst1` | 1.5 MiB |
| `modem_fs2` | `modemst2` | 1.5 MiB |
| `modem_fsc` | `fsc` | 1 KiB |
| `modem_fsg` | `fsg` | 1.5 MiB |
| `xfile` | `simlock` | 5 MiB |

Wi-Fi and Bluetooth need the `wcnss` and `wlan/prima` files. The modem is optional and off by default; it
needs the `modem*`/`mba` files and the `rmtfs/` directory.

## 3. Get the boot image and kernel modules

Either download both files from the project's release page and check them against `RELEASE`
(`make verify-release IMG=… MODULES=…`), or build them:

```sh
sudo apt install build-essential bc bison flex libssl-dev libelf-dev dwarves kmod zstd cpio \
     gcc-arm-linux-gnueabihf golang default-jre-headless python3 curl unzip git
make kernel CROSS_COMPILE=arm-linux-gnueabihf-   # fetch instructions are printed if build/linux is missing
tools/fetch-signer.sh                            # AOSP boot_signer + public verity test keys
make boot                                        # -> build/boot.img (signed)
```

Why signing matters: the stock bootloader verifies the boot image and accepts images signed with the public
AOSP verity *test* key. An unsigned or badly signed image sends the phone to emergency download mode.

## 4. Build the root filesystem image

```sh
sudo apt install debootstrap e2fsprogs          # on x86 also: qemu-user-static binfmt-support
make go                                          # -> go/out/gf3-box
sudo GF3_FIRMWARE=/path/to/firmware GF3_RMTFS=/path/to/rmtfs tools/mkrootfs.sh
```

This writes `build/rootfs.ext4` (1.5 GiB): Debian 12 for armhf, the packages in `rootfs/PACKAGES`, the
`rootfs/` overlay, the kernel modules, `gf3-box`, and `rmtfs` built with `patches/rmtfs-xfile.patch`.
It contains your firmware, so do not share it.

## 5. Put the files on the phone

On the `userdata` partition (ext4; it is `/data` under KaiOS):

```
linux/rootfs.ext4      <- build/rootfs.ext4
mainline/              <- empty directory; copy rootfs/data/mainline/README into it
```

The initramfs mounts `userdata`, loop-mounts `linux/rootfs.ext4` as `/`, and keeps boot counters and logs in
`mainline/`. The rest of `userdata` is left alone.

## 6. Flash the boot image

Write the **signed** boot image to the `boot` partition (20 MiB; the image is about 6.7 MB) and reboot.
Do not write it anywhere else, and do not write an unsigned image.

## 7. First boot

- The inner display shows the phone UI (`gf3-shell`) well under a minute after power-on.
- Over USB the phone appears as a serial console plus a network card. The host gets an address by DHCP and
  the phone is `172.16.42.1`:

  ```sh
  ssh root@172.16.42.1          # password: gflip3
  passwd                         # change it now
  ```

  Serial alternative: `picocom -b 115200 /dev/ttyACM0` (root is logged in automatically).
- Join Wi-Fi on the phone: Settings › Wi-Fi › Networks….
- For the helper `tools/gf3` and for `make provision`, add an ssh host alias on the host:

  ```
  Host gf3
      HostName 172.16.42.1
      User root
  ```

Later changes to `rootfs/` or the Go code are applied to the running phone with `make provision`; new boot
images with `tools/gf3 flash-boot build/boot.img` (refuses unsigned images, saves the old one, reads back).

## Defaults you should change

| Default | Why it matters | Change |
|---|---|---|
| root password `gflip3`, password SSH on port 22 | anyone on the same network can log in | `passwd`; consider key-only login |
| root auto-login on the USB serial console and on tty1 (fallback console) | anyone with the cable or the phone has a root shell | remove the `autologin.conf` drop-ins |
| Wi-Fi MAC `02:67:66:33:01:01`, Bluetooth `02:67:66:33:01:02` | every install shares them; two phones on one network collide | edit `10-gf3-wlan0.link`, `gf3-bt` and `bt.go` |

## If it does not boot

- **Rescue shell.** Three boots in a row that do not reach a running system end in a shell on the USB serial
  console, from the initramfs. Creating a file named `stay` in `mainline/` forces that shell on the next boot.
  Logs of every boot are in `mainline/boots/N/`.
- **Nothing on USB at all, device shows as `05c6:9008`.** The bootloader rejected the boot image. Restore
  your `boot` backup with your EDL tool.

## Going back to KaiOS

Write your backups of `boot`, `system`, `cache` and `recovery` back (if you discarded them on the phone) and
reboot. Nothing else was modified.
