package dev

import (
	"encoding/binary"
	"fmt"
	"os"
	"syscall"
	"time"
	"unsafe"
)

// PM8909 vibration motor: pm8xxx-vibrator, a memless force-feedback input device.
const vibName = "pm8xxx_vib_ffmemless"

const (
	evFF      = 0x15
	ffRumble  = 0x50
	effSize   = 44                                       // struct ff_effect on ARM32 (14 B head, union @16, 28 B)
	eviocsff  = 0x40000000 | effSize<<16 | 'E'<<8 | 0x80 // _IOW('E', 0x80, struct ff_effect)
	vibStrong = 0xc000
)

// Vibrate runs the motor for d (blocking).  Closing the device stops and erases the effect,
// so the fd stays open for the whole pulse.
func Vibrate(d time.Duration) error {
	path := FindByName(vibName)
	if path == "" {
		return fmt.Errorf("no %s input device", vibName)
	}
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	ms := d.Milliseconds()
	if ms > 0xffff {
		ms = 0xffff
	}
	eff := make([]byte, effSize)
	le := binary.LittleEndian
	le.PutUint16(eff[0:], ffRumble)
	le.PutUint16(eff[2:], 0xffff) // id -1: new effect
	le.PutUint16(eff[10:], uint16(ms))
	le.PutUint16(eff[16:], vibStrong) // rumble.strong_magnitude
	if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, f.Fd(), eviocsff, uintptr(unsafe.Pointer(&eff[0]))); e != 0 {
		return fmt.Errorf("EVIOCSFF: %v", e)
	}
	id := int16(le.Uint16(eff[2:]))
	if _, err := f.Write(EncodeEvent(evFF, uint16(id), 1)); err != nil {
		return err
	}
	time.Sleep(d)
	return nil
}
