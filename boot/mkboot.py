#!/usr/bin/env python3
"""Pack an Android boot image (header v0) exactly as the GF3 stock LK expects.
Layout matches boot-linux13/14: page 2048, kernel = zImage+appended DTB, no second stage, no QCDT, id = zeros."""
import argparse, struct
ap = argparse.ArgumentParser()
ap.add_argument('--kernel', required=True)      # zImage
ap.add_argument('--dtb', required=True)         # appended after zImage
ap.add_argument('--ramdisk', required=True)
ap.add_argument('--cmdline', required=True)     # file containing the cmdline
ap.add_argument('--name', required=True)
ap.add_argument('-o', '--out', required=True)
a = ap.parse_args()
PAGE = 2048
k = open(a.kernel, 'rb').read() + open(a.dtb, 'rb').read()
r = open(a.ramdisk, 'rb').read()
cmd = open(a.cmdline, 'rb').read().strip()
assert len(cmd) < 512 and len(a.name) < 16
hdr = struct.pack('<8s10I16s512s32s1024s', b'ANDROID!',
                  len(k), 0x80008000, len(r), 0x82000000, 0, 0x80f00000, 0x81e00000, PAGE, 0, 0,
                  a.name.encode(), cmd, b'\0' * 32, b'')
pad = lambda b: b + b'\0' * (-len(b) % PAGE)
open(a.out, 'wb').write(pad(hdr) + pad(k) + pad(r))
