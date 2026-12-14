#!/bin/sh
# Fetch the boot image signer the stock bootloader's check needs: AOSP boot_signer + the public AOSP verity
# *test* key pair (Apache-2.0), as shipped in the Android_boot_image_editor v15_r1 release.
# Result: build/boot_editor_v15_r1/aosp/{boot_signer,security} (the default GF3_AOSP of boot/sign.sh, tools/gf3).
set -eu
R=$(cd "$(dirname "$0")/.." && pwd); D=$R/build/boot_editor_v15_r1
URL=https://github.com/cfig/Android_boot_image_editor/releases/download/v15_r1/boot_editor_v15_r1.zip
JAR_SHA256=a430ed30f2bf4affca423d7e7718cc56031d861c8d4eb68fa9c4ac265cee4ff2
mkdir -p "$D"; Z=$D/boot_editor_v15_r1.zip
[ -s "$Z" ] || curl -fL --retry 3 -o "$Z" "$URL"
unzip -q -o "$Z" '*/aosp/boot_signer/build/libs/boot_signer.jar' '*/aosp/security/verity.pk8' '*/aosp/security/verity.x509.pem' -d "$D/unpack"
J=$(find "$D/unpack" -name boot_signer.jar | head -n1); A=$(cd "$(dirname "$J")/../../.." && pwd)
echo "$JAR_SHA256  $J" | sha256sum -c --quiet
rm -rf "$D/aosp"; mv "$A" "$D/aosp"; rm -rf "$D/unpack" "$Z"
echo "signer ready: $D/aosp  (needs java 11+)"
