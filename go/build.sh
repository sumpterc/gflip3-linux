#!/bin/sh
# Reproducible build of gf3-box (multi-call: gf3-t9 gf3-lid gf3-padsim qmi-nas-ssp gf3-gnssprobe gf3-shell gf3-lidprobe)
# + test binaries
# for the Go Flip 3 (ARMv7, static, no cgo).
# Run on the Pi: ./build.sh   -> out/
set -eu
cd "$(dirname "$0")"
export PATH="$HOME/.local/go/bin:$PATH" CGO_ENABLED=0 GOOS=linux GOARCH=arm GOARM=7
go version
mkdir -p out
GOOS= GOARCH= GOARM= go test -count=1 ./...                        # host run: T9 suite, shell, lidpanel
go build -trimpath -buildvcs=false -ldflags="-s -w" -o out/gf3-box .
go test -c -trimpath -buildvcs=false -o out/gf3-t9.test ./t9                      # same suites, ARMv7 binaries for on-device runs
go test -c -trimpath -buildvcs=false -o out/gf3-shell.test ./applets/shell
file out/* | sed "s|$(pwd)/||"
ls -l out/
