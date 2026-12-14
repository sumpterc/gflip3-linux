package dev

import "unsafe"

const (
	kdSetMode  = 0x4B3A
	kdGetMode  = 0x4B3B
	kdGKbMode  = 0x4B44
	kdSKbMode  = 0x4B45
	KDText     = 0
	KDGraphics = 1
	KOff       = 4
	kUnicode   = 3
)

// VT holds a console tty in graphics mode with its keyboard switched off, and restores it.
type VT struct {
	fd             int
	oldMode, oldKb int32
}

// TakeVT puts fd's console into KD_GRAPHICS (fbcon stops drawing, so the framebuffer is ours) and K_OFF
// (keys typed on other keyboards, e.g. the pwrkey's BACKSPACE, are not echoed into the tty).
func TakeVT(fd int) (*VT, error) {
	v := &VT{fd: fd}
	Ioctl(fd, kdGetMode, uintptr(unsafe.Pointer(&v.oldMode)))
	Ioctl(fd, kdGKbMode, uintptr(unsafe.Pointer(&v.oldKb)))
	if err := Ioctl(fd, kdSetMode, KDGraphics); err != nil {
		return nil, err
	}
	Ioctl(fd, kdSKbMode, KOff)
	return v, nil
}

// Restore goes back to the saved modes; a VT left in graphics/K_OFF by a crashed run goes back to text/unicode.
func (v *VT) Restore() {
	kb, mode := v.oldKb, v.oldMode
	if kb == KOff {
		kb = kUnicode
	}
	if mode == KDGraphics {
		mode = KDText
	}
	Ioctl(v.fd, kdSKbMode, uintptr(kb))
	Ioctl(v.fd, kdSetMode, uintptr(mode))
}
