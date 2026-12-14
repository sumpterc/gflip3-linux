// gf3-padsim: simulated GF3 keypad (uinput) for testing gf3-t9 without fingers.
// Usage: gf3-padsim [-name gf3-pad-sim] [-wait 1500ms] TOKEN...
//   digits/"*"/"#" strings press each char (hold 50 ms, gap 120 ms); "P" = 1 s pause (commit);
//   "H<d>" = hold digit d for 800 ms; "OK", "BACK", "UP", "SEND" = named keys.
// The device is created, waits -wait for a consumer to attach, plays the tokens, then is destroyed.
package padsim

import (
	"encoding/binary"
	"flag"
	"fmt"
	"os"
	"syscall"
	"time"
	"unsafe"
)

var codes = map[string]int{"1": 2, "2": 3, "3": 4, "4": 5, "5": 6, "6": 7, "7": 8, "8": 9, "9": 10, "0": 11,
	"*": 0x20A, "#": 0x20B, "BACK": 158, "OK": 352, "UP": 103, "SEND": 231, "SOFTL": 30, "SOFTR": 48}

func ioctl(fd int, req, arg uintptr) {
	if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, uintptr(fd), req, arg); e != 0 {
		fmt.Fprintf(os.Stderr, "ioctl 0x%x: %v\n", req, e)
		os.Exit(1)
	}
}

func ev(fd int, typ, code uint16, val int32) {
	b := make([]byte, 16)
	binary.LittleEndian.PutUint16(b[8:], typ)
	binary.LittleEndian.PutUint16(b[10:], code)
	binary.LittleEndian.PutUint32(b[12:], uint32(val))
	syscall.Write(fd, b)
}

func press(fd, code int, hold time.Duration) {
	ev(fd, 1, uint16(code), 1)
	ev(fd, 0, 0, 0)
	time.Sleep(hold)
	ev(fd, 1, uint16(code), 0)
	ev(fd, 0, 0, 0)
	time.Sleep(120 * time.Millisecond)
}

func Main() {
	name := flag.String("name", "gf3-pad-sim", "uinput device name")
	wait := flag.Duration("wait", 1500*time.Millisecond, "time for a consumer to attach before playing")
	flag.Parse()
	fd, err := syscall.Open("/dev/uinput", syscall.O_WRONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		fmt.Fprintln(os.Stderr, "open /dev/uinput:", err)
		os.Exit(1)
	}
	ioctl(fd, 0x40045564, 1) // UI_SET_EVBIT EV_KEY
	ioctl(fd, 0x40045564, 0) // UI_SET_EVBIT EV_SYN
	for _, c := range codes {
		ioctl(fd, 0x40045565, uintptr(c))
	}
	setup := make([]byte, 92)
	binary.LittleEndian.PutUint16(setup[0:], 0x06)
	binary.LittleEndian.PutUint16(setup[2:], 0x1d6b)
	binary.LittleEndian.PutUint16(setup[4:], 0x0199)
	binary.LittleEndian.PutUint16(setup[6:], 1)
	copy(setup[8:87], *name)
	ioctl(fd, 0x405C5503, uintptr(unsafe.Pointer(&setup[0])))
	ioctl(fd, 0x5501, 0)
	defer func() { ioctl(fd, 0x5502, 0); syscall.Close(fd) }()
	time.Sleep(*wait)
	for _, tok := range flag.Args() {
		switch {
		case tok == "P":
			time.Sleep(time.Second)
		case len(tok) == 2 && tok[0] == 'H':
			press(fd, codes[tok[1:]], 800*time.Millisecond)
		case codes[tok] != 0 && len(tok) > 1:
			press(fd, codes[tok], 50*time.Millisecond)
		default:
			for _, ch := range tok {
				c, ok := codes[string(ch)]
				if !ok {
					fmt.Fprintf(os.Stderr, "unknown key %q\n", ch)
					os.Exit(2)
				}
				press(fd, c, 50*time.Millisecond)
			}
		}
	}
	time.Sleep(1200 * time.Millisecond) // let the last pending char commit
}
