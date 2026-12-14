// Package dev: small stdlib-only wrappers for the Linux device interfaces the gf3-box applets use
// (evdev, uinput helpers, framebuffer, VT, GPIO chardev, spidev, i2c-dev).  32-bit ARM layouts.
package dev

import (
	"encoding/binary"
	"os"
	"sort"
	"strings"
	"syscall"
	"unsafe"
)

const (
	EvSyn, EvKey, EvMsc, EvSw = 0, 1, 4, 5
	SynReport, MscScan        = 0, 4
	SwLid                     = 0
	EventSize                 = 16 // struct input_event on 32-bit ARM: timeval(2x int32) + u16 + u16 + s32
	EVIOCGRAB                 = 0x40044590
	eviocgswBase              = 0x8000451b // EVIOCGSW(len) = _IOC(READ,'E',0x1b,len)
)

func EVIOCGNAME(n uintptr) uintptr { return 0x80004506 | (n << 16) }

// Ioctl is a raw ioctl returning only the errno.
func Ioctl(fd int, req, arg uintptr) error {
	if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, uintptr(fd), req, arg); e != 0 {
		return e
	}
	return nil
}

// Event is a decoded input_event.
type Event struct {
	Type, Code uint16
	Value      int32
}

func DecodeEvents(b []byte) []Event {
	n := len(b) / EventSize
	out := make([]Event, 0, n)
	for i := 0; i < n; i++ {
		o := i * EventSize
		out = append(out, Event{binary.LittleEndian.Uint16(b[o+8:]), binary.LittleEndian.Uint16(b[o+10:]),
			int32(binary.LittleEndian.Uint32(b[o+12:]))})
	}
	return out
}

func EncodeEvent(typ, code uint16, val int32) []byte {
	b := make([]byte, EventSize)
	binary.LittleEndian.PutUint16(b[8:], typ)
	binary.LittleEndian.PutUint16(b[10:], code)
	binary.LittleEndian.PutUint32(b[12:], uint32(val))
	return b
}

// OpenInput opens an evdev node read-only, optionally with EVIOCGRAB.
func OpenInput(path string, grab bool) (int, error) {
	fd, err := syscall.Open(path, syscall.O_RDONLY|syscall.O_CLOEXEC, 0)
	if err != nil {
		return -1, err
	}
	if grab {
		if err := Ioctl(fd, EVIOCGRAB, 1); err != nil {
			syscall.Close(fd)
			return -1, err
		}
	}
	return fd, nil
}

// ReadEvents turns blocking reads on fd into a channel of batches; the channel closes on error.
func ReadEvents(fd int) <-chan []Event {
	ch := make(chan []Event, 8)
	go func() {
		buf := make([]byte, EventSize*64)
		for {
			n, err := syscall.Read(fd, buf)
			if err != nil || n <= 0 {
				close(ch)
				return
			}
			ch <- DecodeEvents(buf[:n])
		}
	}()
	return ch
}

// SwitchState reads EVIOCGSW and reports whether switch bit sw is set.
func SwitchState(fd int, sw uint) (bool, error) {
	var bits [8]byte
	if err := Ioctl(fd, eviocgswBase|uintptr(len(bits))<<16, uintptr(unsafe.Pointer(&bits[0]))); err != nil {
		return false, err
	}
	return bits[sw/8]&(1<<(sw%8)) != 0, nil
}

// FindByName returns /dev/input/eventN whose EVIOCGNAME equals name (entries scanned in sorted order).
func FindByName(name string) string {
	ents, err := os.ReadDir("/dev/input")
	if err != nil {
		return ""
	}
	var names []string
	for _, e := range ents {
		if strings.HasPrefix(e.Name(), "event") {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	for _, n := range names {
		p := "/dev/input/" + n
		fd, err := syscall.Open(p, syscall.O_RDONLY, 0)
		if err != nil {
			continue
		}
		buf := make([]byte, 256)
		err = Ioctl(fd, EVIOCGNAME(256), uintptr(unsafe.Pointer(&buf[0])))
		syscall.Close(fd)
		if err == nil {
			if i := strings.IndexByte(string(buf), 0); i >= 0 && string(buf[:i]) == name {
				return p
			}
		}
	}
	return ""
}
