// gf3-lid: display power for the Go Flip 3 console.
//   - sets the tty idle blank/powerdown timeout (escape sequences ESC[9;N] / ESC[14;N]);
//   - lid closed (SW_LID=1) -> blank the console now (fbcon blank -> backlight bl_power=4, SPI panel refresh stops);
//   - lid opened -> unblank.  Any key typed on the console also unblanks (standard VT behaviour).
//
// Stdlib only; static ARMv7 build like gf3-t9.
package lid

import (
	"encoding/binary"
	"flag"
	"fmt"
	"log"
	"os"
	"syscall"
	"time"
	"unsafe"
)

const (
	evSw, swLid  = 5, 0
	eventSize    = 16         // 32-bit ARM input_event
	tioclinux    = 0x541C     // TIOCLINUX
	tioclUnblank = 4          // TIOCL_UNBLANKSCREEN
	tioclBlank   = 14         // TIOCL_BLANKSCREEN
	eviocgswBase = 0x8000451b // EVIOCGSW(len) = _IOC(READ,'E',0x1b,len)
)

func ioctl(fd, req, arg uintptr) error {
	if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, fd, req, arg); e != 0 {
		return e
	}
	return nil
}

var ttyPath string

// tiocl opens the console per call: getty's vhangup() on tty1 invalidates long-lived fds (EIO).
func tiocl(code byte) {
	tty, err := os.OpenFile(ttyPath, os.O_WRONLY|syscall.O_NOCTTY, 0)
	if err != nil {
		log.Printf("open %s: %v", ttyPath, err)
		return
	}
	defer tty.Close()
	if err := ioctl(tty.Fd(), tioclinux, uintptr(unsafe.Pointer(&code))); err != nil {
		log.Printf("TIOCLINUX %d: %v", code, err)
	}
}

// setBlank always unblanks first: early in boot (getty/login) the panel can be powered back on while the VT
// still believes it is blanked, which turns a plain TIOCL_BLANKSCREEN into a no-op.  Unblank+blank resyncs.
func setBlank(blank bool) {
	tiocl(tioclUnblank)
	if blank {
		tiocl(tioclBlank)
	}
}

func lidClosed(dev *os.File) (bool, error) {
	var sw [8]byte
	if err := ioctl(dev.Fd(), eviocgswBase|uintptr(len(sw))<<16, uintptr(unsafe.Pointer(&sw[0]))); err != nil {
		return false, err
	}
	return sw[0]&(1<<swLid) != 0, nil
}

func Main() {
	devPath := flag.String("dev", "/dev/input/by-path/platform-gpio-keys-event", "evdev with SW_LID")
	ttyFlag := flag.String("tty", "/dev/tty1", "console to blank")
	idleMin := flag.Int("blank-min", 1, "idle minutes before blanking (0 = never)")
	settle := flag.Duration("settle", 3*time.Second, "delay before applying the initial lid state")
	flag.Parse()
	log.SetFlags(0)

	ttyPath = *ttyFlag
	tty, err := os.OpenFile(ttyPath, os.O_WRONLY|syscall.O_NOCTTY, 0)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Fprintf(tty, "\033[9;%d]\033[14;%d]", *idleMin, *idleMin) // global blank + powerdown timeout
	tty.Close()
	dev, err := os.Open(*devPath)
	if err != nil {
		log.Fatal(err)
	}
	time.Sleep(*settle) // let getty/login finish touching the console before applying the initial state
	if c, err := lidClosed(dev); err == nil {
		log.Printf("gf3-lid: start, lid closed=%v, idle blank %d min", c, *idleMin)
		if c {
			setBlank(true)
		}
	}
	buf := make([]byte, eventSize*16)
	for {
		n, err := dev.Read(buf)
		if err != nil {
			log.Fatal(err)
		}
		for o := 0; o+eventSize <= n; o += eventSize {
			typ := binary.LittleEndian.Uint16(buf[o+8:])
			code := binary.LittleEndian.Uint16(buf[o+10:])
			val := int32(binary.LittleEndian.Uint32(buf[o+12:]))
			if typ == evSw && code == swLid {
				state := "open"
				if val == 1 {
					state = "closed"
				}
				log.Printf("gf3-lid: lid %s", state)
				setBlank(val == 1)
			}
		}
	}
}
