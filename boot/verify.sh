#!/bin/sh
# Check that a boot image carries a valid AOSP-verity signature (what the stock bootloader requires).
set -eu
B=${GF3_AOSP:-$(cd "$(dirname "$0")/.." && pwd)/build/boot_editor_v15_r1/aosp}
[ -f "$B/boot_signer/build/libs/boot_signer.jar" ] || { echo "no signer at $B (run tools/fetch-signer.sh or set GF3_AOSP)" >&2; exit 1; }
java -jar "$B/boot_signer/build/libs/boot_signer.jar" -verify "$1" 2>&1 | grep -q "Signature is VALID" || { echo "$1: signature NOT valid" >&2; exit 1; }
echo "$1: signature valid"
