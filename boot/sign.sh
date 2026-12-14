#!/bin/sh
# Sign a boot image with the AOSP verity test key (the only thing the GF3 stock LK accepts) and verify it.
set -eu
B=${GF3_AOSP:-$(cd "$(dirname "$0")/.." && pwd)/build/boot_editor_v15_r1/aosp}
[ -f "$B/boot_signer/build/libs/boot_signer.jar" ] || { echo "no signer at $B (run tools/fetch-signer.sh or set GF3_AOSP)" >&2; exit 1; }
java -jar "$B/boot_signer/build/libs/boot_signer.jar" /boot "$1" "$B/security/verity.pk8" "$B/security/verity.x509.pem" "$2" >/dev/null 2>&1
java -jar "$B/boot_signer/build/libs/boot_signer.jar" -verify "$2" 2>&1 | grep -q 'Signature is VALID' || { echo "signature verify FAILED" >&2; exit 1; }
