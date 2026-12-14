package dev

import (
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unsafe"
)

// GPIO character device (uAPI v2).
const (
	gpioGetChipInfo  = 0x8044B401 // _IOR(0xB4, 0x01, struct gpiochip_info)          (68 bytes)
	gpioV2GetLine    = 0xC250B407 // _IOWR(0xB4, 0x07, struct gpio_v2_line_request)  (592 bytes)
	gpioV2GetValues  = 0xC010B40E // _IOWR(0xB4, 0x0E, struct gpio_v2_line_values)
	gpioV2SetValues  = 0xC010B40F // _IOWR(0xB4, 0x0F, struct gpio_v2_line_values)
	GPIOInput        = 1 << 2
	GPIOOutput       = 1 << 3
	GPIOBiasPullUp   = 1 << 8
	GPIOBiasPullDown = 1 << 9
	GPIOBiasDisabled = 1 << 10
)

// FindGPIOChip returns /dev/gpiochipN whose label contains label (e.g. the TLMM "1000000.pinctrl").
func FindGPIOChip(label string) (string, error) {
	paths, _ := filepath.Glob("/dev/gpiochip*")
	best, bestLines := "", 0
	for _, p := range paths {
		f, err := os.Open(p)
		if err != nil {
			continue
		}
		var info [68]byte
		err = Ioctl(int(f.Fd()), gpioGetChipInfo, uintptr(unsafe.Pointer(&info[0])))
		f.Close()
		if err != nil {
			continue
		}
		lab := strings.TrimRight(string(info[32:64]), "\x00")
		lines := int(binary.LittleEndian.Uint32(info[64:]))
		if label != "" && strings.Contains(lab, label) {
			return p, nil
		}
		if label == "" && lines > bestLines { // fallback: the chip with most lines is the SoC TLMM
			best, bestLines = p, lines
		}
	}
	if best == "" {
		return "", fmt.Errorf("no gpiochip matching %q", label)
	}
	return best, nil
}

// Lines is a requested set of GPIO lines (one request fd).
type Lines struct {
	fd int
	n  int
}

// RequestLines requests offsets on chip with flags (GPIOInput/GPIOOutput | bias); outputs start at 0.
func RequestLines(chip string, consumer string, flags uint64, offsets ...int) (*Lines, error) {
	f, err := os.Open(chip)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var req [592]byte
	le := binary.LittleEndian
	for i, o := range offsets {
		le.PutUint32(req[4*i:], uint32(o))
	}
	copy(req[256:256+31], consumer)
	le.PutUint64(req[288:], flags) // config.flags
	le.PutUint32(req[560:], uint32(len(offsets)))
	if err := Ioctl(int(f.Fd()), gpioV2GetLine, uintptr(unsafe.Pointer(&req[0]))); err != nil {
		return nil, fmt.Errorf("GPIO_V2_GET_LINE %v on %s: %w", offsets, chip, err)
	}
	return &Lines{fd: int(int32(le.Uint32(req[588:]))), n: len(offsets)}, nil
}

// Get returns the values as a bitmask (bit i = i-th requested line).
func (l *Lines) Get() (uint64, error) {
	var v [16]byte
	binary.LittleEndian.PutUint64(v[8:], 1<<uint(l.n)-1)
	if err := Ioctl(l.fd, gpioV2GetValues, uintptr(unsafe.Pointer(&v[0]))); err != nil {
		return 0, err
	}
	return binary.LittleEndian.Uint64(v[0:]), nil
}

// Set sets line i (index in the request) to val.
func (l *Lines) Set(i int, val bool) error {
	var v [16]byte
	if val {
		binary.LittleEndian.PutUint64(v[0:], 1<<uint(i))
	}
	binary.LittleEndian.PutUint64(v[8:], 1<<uint(i))
	return Ioctl(l.fd, gpioV2SetValues, uintptr(unsafe.Pointer(&v[0])))
}

func (l *Lines) Close() { closeFd(l.fd) }
