package main

import (
	"encoding/binary"
	"fmt"
	"syscall"
	"time"
	"unsafe"

	"gf3t9/internal/dev"
	"gf3t9/t9"
)

const (
	uiSetEvbit   = 0x40045564
	uiSetKeybit  = 0x40045565
	uiDevCreate  = 0x5501
	uiDevDestroy = 0x5502
	uiDevSetup   = 0x405C5503 // _IOW('U', 3, struct uinput_setup) (92 bytes)
	leftCtrl     = 29
)

// US layout: rune -> keycode, shift (same table as the Python version).
type keyShift struct {
	code  int
	shift bool
}

var US = func() map[rune]keyShift {
	m := map[rune]keyShift{}
	rows := []struct {
		plain, shifted string
		start          int
	}{{"1234567890-=", "!@#$%^&*()_+", 2}, {"qwertyuiop[]", "QWERTYUIOP{}", 16},
		{"asdfghjkl;'`", "ASDFGHJKL:\"~", 30}, {"\\zxcvbnm,./", "|ZXCVBNM<>?", 43}}
	for _, r := range rows {
		p, s := []rune(r.plain), []rune(r.shifted)
		for i := range p {
			m[p[i]] = keyShift{r.start + i, false}
			m[s[i]] = keyShift{r.start + i, true}
		}
	}
	m[' '] = keyShift{t9.K["SPACE"], false}
	return m
}()

// Keyboard is the uinput virtual keyboard.
type Keyboard struct{ fd int }

func NewKeyboard(name string) (*Keyboard, error) {
	fd, err := syscall.Open("/dev/uinput", syscall.O_WRONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, fmt.Errorf("open /dev/uinput: %w", err)
	}
	for _, ev := range []uintptr{dev.EvKey, dev.EvSyn} {
		if err := dev.Ioctl(fd, uiSetEvbit, ev); err != nil {
			return nil, err
		}
	}
	codes := map[int]bool{}
	for _, ks := range US {
		codes[ks.code] = true
	}
	for _, c := range t9.K {
		codes[c] = true
	}
	for c := 1; c < 128; c++ {
		codes[c] = true
	}
	for c := range codes {
		if err := dev.Ioctl(fd, uiSetKeybit, uintptr(c)); err != nil {
			return nil, err
		}
	}
	setup := make([]byte, 92) // bustype, vendor, product, version (u16 each), name[80], ff_effects_max (u32)
	binary.LittleEndian.PutUint16(setup[0:], 0x06)
	binary.LittleEndian.PutUint16(setup[2:], 0x1d6b)
	binary.LittleEndian.PutUint16(setup[4:], 0x0109)
	binary.LittleEndian.PutUint16(setup[6:], 1)
	copy(setup[8:87], name)
	if err := dev.Ioctl(fd, uiDevSetup, uintptr(unsafe.Pointer(&setup[0]))); err != nil {
		return nil, fmt.Errorf("UI_DEV_SETUP: %w", err)
	}
	if err := dev.Ioctl(fd, uiDevCreate, 0); err != nil {
		return nil, fmt.Errorf("UI_DEV_CREATE: %w", err)
	}
	time.Sleep(200 * time.Millisecond)
	return &Keyboard{fd: fd}, nil
}

func (k *Keyboard) ev(typ, code uint16, val int32) {
	syscall.Write(k.fd, dev.EncodeEvent(typ, code, val))
}

func (k *Keyboard) Tap(code int, shift bool) {
	if shift {
		k.ev(dev.EvKey, uint16(t9.K["LEFTSHIFT"]), 1)
	}
	k.ev(dev.EvKey, uint16(code), 1)
	k.ev(dev.EvSyn, dev.SynReport, 0)
	k.ev(dev.EvKey, uint16(code), 0)
	if shift {
		k.ev(dev.EvKey, uint16(t9.K["LEFTSHIFT"]), 0)
	}
	k.ev(dev.EvSyn, dev.SynReport, 0)
}

// Sink executes engine actions on the keyboard.
func (k *Keyboard) Sink(a t9.Action) {
	switch a.Kind {
	case "char":
		if ks, ok := US[a.Char]; ok {
			k.Tap(ks.code, ks.shift)
		}
	case "bksp":
		k.Tap(t9.K["BACKSPACE"], false)
	case "key":
		k.Tap(a.Code, false)
	case "ctrl":
		if ks, ok := US[a.Char]; ok {
			k.ev(dev.EvKey, leftCtrl, 1)
			k.Tap(ks.code, false)
			k.ev(dev.EvKey, leftCtrl, 0)
			k.ev(dev.EvSyn, dev.SynReport, 0)
		}
	}
}

func (k *Keyboard) Close() {
	dev.Ioctl(k.fd, uiDevDestroy, 0)
	syscall.Close(k.fd)
}
