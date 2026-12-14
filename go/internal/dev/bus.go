package dev

import (
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"unsafe"
)

func closeFd(fd int) { syscall.Close(fd) }

// ---------- spidev ----------

const (
	spiIocWrMode     = 0x40016B01
	spiIocWrBits     = 0x40016B03
	spiIocWrMaxSpeed = 0x40046B04
	spiIocMessage1   = 0x40206B00 // SPI_IOC_MESSAGE(1): one 32-byte struct spi_ioc_transfer
	spiChunk         = 4096       // spidev's default bufsiz
)

type SPI struct {
	fd    int
	speed uint32
}

// FindSPIDev returns /dev/spidevB.C whose controller sysfs path contains ctrl (e.g. "78b8000").
func FindSPIDev(ctrl string) (string, error) {
	devs, _ := filepath.Glob("/sys/class/spidev/spidev*")
	for _, d := range devs {
		if p, err := filepath.EvalSymlinks(d + "/device"); err == nil && strings.Contains(p, ctrl) {
			return "/dev/" + filepath.Base(d), nil
		}
	}
	return "", fmt.Errorf("no spidev under controller %s (is spidev bound? see 71-gf3-sublcd.rules)", ctrl)
}

func OpenSPI(path string, mode uint8, speed uint32) (*SPI, error) {
	fd, err := syscall.Open(path, syscall.O_RDWR|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	bits := uint8(8)
	if err := Ioctl(fd, spiIocWrMode, uintptr(unsafe.Pointer(&mode))); err != nil {
		syscall.Close(fd)
		return nil, fmt.Errorf("SPI_IOC_WR_MODE: %w", err)
	}
	Ioctl(fd, spiIocWrBits, uintptr(unsafe.Pointer(&bits)))
	if err := Ioctl(fd, spiIocWrMaxSpeed, uintptr(unsafe.Pointer(&speed))); err != nil {
		syscall.Close(fd)
		return nil, fmt.Errorf("SPI_IOC_WR_MAX_SPEED_HZ: %w", err)
	}
	return &SPI{fd: fd, speed: speed}, nil
}

// Write sends b in ≤4 KiB transfers (CS toggles between chunks, which DBI panels tolerate in RAMWR).
func (s *SPI) Write(b []byte) error {
	for len(b) > 0 {
		n := len(b)
		if n > spiChunk {
			n = spiChunk
		}
		var tr [32]byte
		le := binary.LittleEndian
		le.PutUint64(tr[0:], uint64(uintptr(unsafe.Pointer(&b[0]))))
		le.PutUint32(tr[16:], uint32(n))
		le.PutUint32(tr[20:], s.speed)
		tr[26] = 8 // bits_per_word
		if err := Ioctl(s.fd, spiIocMessage1, uintptr(unsafe.Pointer(&tr[0]))); err != nil {
			return fmt.Errorf("SPI_IOC_MESSAGE: %w", err)
		}
		runtime.KeepAlive(b)
		b = b[n:]
	}
	return nil
}

func (s *SPI) Close() { syscall.Close(s.fd) }

// ---------- i2c-dev ----------

const i2cSlave = 0x0703

type I2C struct{ f *os.File }

// FindI2CBus returns /dev/i2c-N whose adapter sysfs path contains ctrl (e.g. "78b5000").
func FindI2CBus(ctrl string) (string, error) {
	devs, _ := filepath.Glob("/sys/class/i2c-dev/i2c-*")
	for _, d := range devs {
		if p, err := filepath.EvalSymlinks(d + "/device"); err == nil && strings.Contains(p, ctrl) {
			return "/dev/" + filepath.Base(d), nil
		}
	}
	return "", fmt.Errorf("no i2c adapter under %s (is &blsp_i2c1 enabled in the DTS?)", ctrl)
}

func OpenI2C(path string, addr int) (*I2C, error) {
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return nil, err
	}
	if err := Ioctl(int(f.Fd()), i2cSlave, uintptr(addr)); err != nil {
		f.Close()
		return nil, fmt.Errorf("I2C_SLAVE 0x%02x: %w", addr, err)
	}
	return &I2C{f: f}, nil
}

func (c *I2C) WriteReg(reg, val byte) error {
	_, err := c.f.Write([]byte{reg, val})
	return err
}

func (c *I2C) ReadReg(reg byte) (byte, error) {
	if _, err := c.f.Write([]byte{reg}); err != nil {
		return 0, err
	}
	b := []byte{0}
	_, err := c.f.Read(b)
	return b[0], err
}

func (c *I2C) Close() { c.f.Close() }
