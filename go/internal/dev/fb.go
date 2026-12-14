package dev

import (
	"encoding/binary"
	"fmt"
	"os"
	"syscall"
	"unsafe"
)

const (
	fbiogetVscreeninfo = 0x4600
	fbiogetFscreeninfo = 0x4602
	fbioBlank          = 0x4611
	FBBlankUnblank     = 0
	FBBlankPowerdown   = 4
)

// FB is a /dev/fbN opened for pwrite.  Writes (not mmap) go through fb_write, which the DRM fbdev
// emulation turns into damage + a panel flush, so no deferred-io page tracking is involved.
type FB struct {
	f                *os.File
	W, H, BPP        int
	Stride           int
	rOff, gOff, bOff int
}

func OpenFB(path string) (*FB, error) {
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return nil, err
	}
	var v [160]byte // struct fb_var_screeninfo
	if err := Ioctl(int(f.Fd()), fbiogetVscreeninfo, uintptr(unsafe.Pointer(&v[0]))); err != nil {
		f.Close()
		return nil, fmt.Errorf("FBIOGET_VSCREENINFO: %w", err)
	}
	var fx [80]byte // struct fb_fix_screeninfo (68 bytes on 32-bit, 80 on 64-bit)
	if err := Ioctl(int(f.Fd()), fbiogetFscreeninfo, uintptr(unsafe.Pointer(&fx[0]))); err != nil {
		f.Close()
		return nil, fmt.Errorf("FBIOGET_FSCREENINFO: %w", err)
	}
	le := binary.LittleEndian
	fb := &FB{f: f, W: int(le.Uint32(v[0:])), H: int(le.Uint32(v[4:])), BPP: int(le.Uint32(v[24:]))}
	fb.rOff, fb.gOff, fb.bOff = int(le.Uint32(v[32:])), int(le.Uint32(v[44:])), int(le.Uint32(v[56:]))
	// line_length follows id[16], smem_start (unsigned long), smem_len, type, type_aux, visual (u32),
	// xpanstep, ypanstep, ywrapstep (u16) + 2 bytes padding.
	off := 16 + int(unsafe.Sizeof(uintptr(0))) + 4*4 + 2*3 + 2
	fb.Stride = int(le.Uint32(fx[off:]))
	if fb.BPP != 16 && fb.BPP != 32 {
		f.Close()
		return nil, fmt.Errorf("%s: unsupported %d bpp", path, fb.BPP)
	}
	return fb, nil
}

// WriteRows copies rows [y0,y1) of an RGB565 image (w px wide) to the framebuffer.
func (fb *FB) WriteRows(pix []uint16, w, y0, y1 int) error {
	if y1 > fb.H {
		y1 = fb.H
	}
	if y0 >= y1 {
		return nil
	}
	cw := w
	if cw > fb.W {
		cw = fb.W
	}
	bpp := fb.BPP / 8
	buf := make([]byte, (y1-y0)*fb.Stride)
	for y := y0; y < y1; y++ {
		row := buf[(y-y0)*fb.Stride:]
		src := pix[y*w : y*w+cw]
		if bpp == 2 {
			for x, p := range src {
				binary.LittleEndian.PutUint16(row[2*x:], p)
			}
		} else {
			for x, p := range src {
				r, g, b := uint32(p>>11&0x1f)<<3, uint32(p>>5&0x3f)<<2, uint32(p&0x1f)<<3
				binary.LittleEndian.PutUint32(row[4*x:], r<<fb.rOff|g<<fb.gOff|b<<fb.bOff)
			}
		}
	}
	_, err := syscall.Pwrite(int(fb.f.Fd()), buf, int64(y0*fb.Stride))
	return err
}

// Blank powers the panel down (FB_BLANK_POWERDOWN → DRM disables the pipe and the backlight) or back up.
func (fb *FB) Blank(on bool) error {
	arg := uintptr(FBBlankUnblank)
	if on {
		arg = FBBlankPowerdown
	}
	return Ioctl(int(fb.f.Fd()), fbioBlank, arg)
}

func (fb *FB) Close() error { return fb.f.Close() }
