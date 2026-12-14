#!/bin/sh
# Python-free console test (round 16): a simulated keypad (gf3-padsim) drives a second gf3-t9 instance whose
# virtual keyboard is NOT grabbed, so the VT types into the foreground console (tty1 auto-login bash).
# Types: "touch /tmp/got9ok" + OK(Enter).  # = Abc->abc, **** = '/', H9 = hold 9 -> '9', 0 = space.
T=/tmp/got9ok; rm -f $T
/usr/local/sbin/gf3-padsim -wait 2s "#" 8 666 88 222 44 0 "****" 8 6 7 "****" 4 666 8 H9 666 55 OK &
SIM=$!
for i in $(seq 1 30); do grep -q 'N: Name="gf3-pad-sim"' /proc/bus/input/devices && break; sleep 0.1; done
/usr/local/sbin/gf3-t9 --input-name gf3-pad-sim --no-status --no-raw-log --kbd-name "gf3-t9 tty1-test" &
DAE=$!
wait $SIM; sleep 1.5; kill $DAE 2>/dev/null; wait $DAE 2>/dev/null
if [ -e $T ]; then echo "console test: PASS ($T created via pad -> gf3-t9 -> tty1)"; else echo "console test: FAIL"; exit 1; fi
