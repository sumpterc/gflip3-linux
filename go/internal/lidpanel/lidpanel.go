// Package lidpanel drives the Go Flip 3 outer (lid) display from userspace: a 128×128 MIPI-DBI panel
// (ST7735S-class; stock KaiOS also knows a GC9104P) on BLSP1 QUP4 via spidev, D/C + reset as TLMM GPIOs,
// and its backlight on channel 2 of the AW2027 LED driver (i2c 0x64 on BLSP1 I2C1).
// Wiring from the stock MTP device tree (decompiled from the DTB in the stock boot image).
//
// Everything that may differ between the three panel vendors (init sequence, RAM offset, MADCTL,
// backlight registers) lives in a text config (/etc/gf3-shell/lid.conf) so bring-up needs no rebuild.
package lidpanel

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"gf3t9/internal/dev"
)

// Step is one panel command (Cmd + Data) or i2c register write (Cmd=reg, Data[0]=val), then Delay.
type Step struct {
	Cmd   byte
	Data  []byte
	Delay time.Duration
}

type Config struct {
	SPICtrl   string // sysfs substring of the SPI controller ("78b8000")
	Speed     uint32
	Mode      uint8
	GPIOChip  string // label substring ("1000000.pinctrl"); "" = chip with most lines
	DC, Reset int
	W, H      int
	OffX      int
	OffY      int
	Init      []Step // after the reset pulse
	On, Off   []Step // display on/off (sleep out / in)
	I2CCtrl   string
	I2CAddr   int
	BLOn      []Step
	BLOff     []Step
	IDPins    []int // vendor ID straps (GPIO 0, 3)
}

func Default() Config {
	return Config{SPICtrl: "78b8000", Speed: 15000000, GPIOChip: "1000000.pinctrl", DC: 20, Reset: 23,
		W: 128, H: 128, I2CCtrl: "78b5000", I2CAddr: 0x64, IDPins: []int{0, 3}}
}

// Parse reads the lid.conf format:
//
//	spi 78b8000 | speed HZ | mode N | gpiochip LABEL | dc N | reset N | size W H | offset X Y | id N N
//	i2c CTRL ADDRHEX
//	init|on|off CMD [DATA...]   (hex bytes; "delay MS" after a step applies to the previous step)
//	bl-on|bl-off REG VAL        (hex)
func Parse(r io.Reader) (Config, error) {
	c := Default()
	var last *[]Step
	sc := bufio.NewScanner(r)
	ln := 0
	for sc.Scan() {
		ln++
		line := sc.Text()
		if i := strings.IndexByte(line, '#'); i >= 0 {
			line = line[:i]
		}
		f := strings.Fields(line)
		if len(f) == 0 {
			continue
		}
		num := func(i int) int {
			v, _ := strconv.ParseInt(f[i], 0, 64)
			return int(v)
		}
		hexes := func(from int) ([]byte, error) {
			var b []byte
			for _, h := range f[from:] {
				v, err := strconv.ParseUint(strings.TrimPrefix(h, "0x"), 16, 8)
				if err != nil {
					return nil, fmt.Errorf("line %d: bad hex %q", ln, h)
				}
				b = append(b, byte(v))
			}
			return b, nil
		}
		need := func(n int) error {
			if len(f) < n {
				return fmt.Errorf("line %d: %q needs %d args", ln, f[0], n-1)
			}
			return nil
		}
		switch f[0] {
		case "spi":
			c.SPICtrl = f[1]
		case "speed":
			c.Speed = uint32(num(1))
		case "mode":
			c.Mode = uint8(num(1))
		case "gpiochip":
			c.GPIOChip = f[1]
		case "dc":
			c.DC = num(1)
		case "reset":
			c.Reset = num(1)
		case "size":
			if err := need(3); err != nil {
				return c, err
			}
			c.W, c.H = num(1), num(2)
		case "offset":
			if err := need(3); err != nil {
				return c, err
			}
			c.OffX, c.OffY = num(1), num(2)
		case "id":
			c.IDPins = nil
			for i := 1; i < len(f); i++ {
				c.IDPins = append(c.IDPins, num(i))
			}
		case "i2c":
			if err := need(3); err != nil {
				return c, err
			}
			c.I2CCtrl = f[1]
			v, _ := strconv.ParseUint(strings.TrimPrefix(f[2], "0x"), 16, 8)
			c.I2CAddr = int(v)
		case "init", "on", "off", "bl-on", "bl-off":
			if err := need(2); err != nil {
				return c, err
			}
			b, err := hexes(1)
			if err != nil {
				return c, err
			}
			dst := map[string]*[]Step{"init": &c.Init, "on": &c.On, "off": &c.Off, "bl-on": &c.BLOn, "bl-off": &c.BLOff}[f[0]]
			*dst = append(*dst, Step{Cmd: b[0], Data: b[1:]})
			last = dst
		case "delay":
			if last == nil || len(*last) == 0 {
				return c, fmt.Errorf("line %d: delay before any step", ln)
			}
			(*last)[len(*last)-1].Delay += time.Duration(num(1)) * time.Millisecond
		default:
			return c, fmt.Errorf("line %d: unknown keyword %q", ln, f[0])
		}
	}
	return c, sc.Err()
}

func Load(path string) (Config, error) {
	f, err := os.Open(path)
	if err != nil {
		return Default(), err
	}
	defer f.Close()
	return Parse(f)
}

// Panel is an opened lid display.
type Panel struct {
	Cfg   Config
	spi   *dev.SPI
	gpio  *dev.Lines // [dc, reset]
	bl    *dev.I2C   // nil when the backlight bus is unavailable
	frame []byte
}

func Open(cfg Config) (*Panel, error) {
	sp, err := dev.FindSPIDev(cfg.SPICtrl)
	if err != nil {
		return nil, err
	}
	s, err := dev.OpenSPI(sp, cfg.Mode, cfg.Speed)
	if err != nil {
		return nil, err
	}
	chip, err := dev.FindGPIOChip(cfg.GPIOChip)
	if err != nil {
		s.Close()
		return nil, err
	}
	g, err := dev.RequestLines(chip, "gf3-lid-panel", dev.GPIOOutput, cfg.DC, cfg.Reset)
	if err != nil {
		s.Close()
		return nil, err
	}
	p := &Panel{Cfg: cfg, spi: s, gpio: g}
	if cfg.I2CCtrl != "" && len(cfg.BLOn) > 0 {
		if bus, err := dev.FindI2CBus(cfg.I2CCtrl); err == nil {
			p.bl, _ = dev.OpenI2C(bus, cfg.I2CAddr)
		}
	}
	return p, nil
}

func (p *Panel) Close() {
	p.spi.Close()
	p.gpio.Close()
	if p.bl != nil {
		p.bl.Close()
	}
}

func (p *Panel) dc(data bool) { p.gpio.Set(0, data) }

// Cmd sends one DBI command byte (D/C low) followed by its data bytes (D/C high).
func (p *Panel) Cmd(cmd byte, data ...byte) error {
	p.dc(false)
	if err := p.spi.Write([]byte{cmd}); err != nil {
		return err
	}
	if len(data) > 0 {
		p.dc(true)
		return p.spi.Write(data)
	}
	return nil
}

func (p *Panel) run(steps []Step) error {
	for _, s := range steps {
		if err := p.Cmd(s.Cmd, s.Data...); err != nil {
			return err
		}
		time.Sleep(s.Delay)
	}
	return nil
}

// Reset pulses the reset line (low 20 ms, then 120 ms for the controller to come up).
func (p *Panel) Reset() {
	p.gpio.Set(1, true)
	time.Sleep(5 * time.Millisecond)
	p.gpio.Set(1, false)
	time.Sleep(20 * time.Millisecond)
	p.gpio.Set(1, true)
	time.Sleep(120 * time.Millisecond)
}

// Init = reset + the init sequence (+ the "on" steps).
func (p *Panel) Init() error {
	p.Reset()
	if err := p.run(p.Cfg.Init); err != nil {
		return err
	}
	return p.run(p.Cfg.On)
}

func (p *Panel) DisplayOn() error  { return p.run(p.Cfg.On) }
func (p *Panel) DisplayOff() error { return p.run(p.Cfg.Off) }

// Backlight runs the bl-on / bl-off register writes.
func (p *Panel) Backlight(on bool) error {
	if p.bl == nil {
		return fmt.Errorf("no backlight bus")
	}
	steps := p.Cfg.BLOff
	if on {
		steps = p.Cfg.BLOn
	}
	for _, s := range steps {
		if len(s.Data) == 0 {
			continue
		}
		if err := p.bl.WriteReg(s.Cmd, s.Data[0]); err != nil {
			return fmt.Errorf("aw2027 reg 0x%02x: %w", s.Cmd, err)
		}
		time.Sleep(s.Delay)
	}
	return nil
}

func (p *Panel) BacklightReg(reg byte) (byte, error) {
	if p.bl == nil {
		return 0, fmt.Errorf("no backlight bus")
	}
	return p.bl.ReadReg(reg)
}

func (p *Panel) WriteBLReg(reg, val byte) error {
	if p.bl == nil {
		return fmt.Errorf("no backlight bus")
	}
	return p.bl.WriteReg(reg, val)
}

func (p *Panel) HasBacklight() bool { return p.bl != nil }

// Push writes a full W×H RGB565 frame (CASET/RASET with the RAM offset, then RAMWR, big-endian pixels).
func (p *Panel) Push(pix []uint16) error {
	c := p.Cfg
	x0, y0 := c.OffX, c.OffY
	x1, y1 := x0+c.W-1, y0+c.H-1
	if err := p.Cmd(0x2A, byte(x0>>8), byte(x0), byte(x1>>8), byte(x1)); err != nil {
		return err
	}
	if err := p.Cmd(0x2B, byte(y0>>8), byte(y0), byte(y1>>8), byte(y1)); err != nil {
		return err
	}
	if len(p.frame) != 2*c.W*c.H {
		p.frame = make([]byte, 2*c.W*c.H)
	}
	for i := 0; i < c.W*c.H && i < len(pix); i++ {
		p.frame[2*i], p.frame[2*i+1] = byte(pix[i]>>8), byte(pix[i])
	}
	return p.Cmd(0x2C, p.frame...)
}

// PushRows writes rows [y0,y1) of a full W×H RGB565 frame (RASET narrowed to those rows).
func (p *Panel) PushRows(pix []uint16, y0, y1 int) error {
	c := p.Cfg
	if y0 < 0 {
		y0 = 0
	}
	if y1 > c.H {
		y1 = c.H
	}
	if y0 >= y1 {
		return nil
	}
	x0, x1 := c.OffX, c.OffX+c.W-1
	r0, r1 := c.OffY+y0, c.OffY+y1-1
	if err := p.Cmd(0x2A, byte(x0>>8), byte(x0), byte(x1>>8), byte(x1)); err != nil {
		return err
	}
	if err := p.Cmd(0x2B, byte(r0>>8), byte(r0), byte(r1>>8), byte(r1)); err != nil {
		return err
	}
	n := c.W * (y1 - y0)
	buf := make([]byte, 2*n)
	for i, px := range pix[y0*c.W : y0*c.W+n] {
		buf[2*i], buf[2*i+1] = byte(px>>8), byte(px)
	}
	return p.Cmd(0x2C, buf...)
}

// ReadID reads the vendor-ID straps (pull-up bias) and returns their levels in Cfg.IDPins order.
func ReadID(cfg Config) ([]int, error) {
	chip, err := dev.FindGPIOChip(cfg.GPIOChip)
	if err != nil {
		return nil, err
	}
	l, err := dev.RequestLines(chip, "gf3-lid-id", dev.GPIOInput|dev.GPIOBiasPullUp, cfg.IDPins...)
	if err != nil {
		return nil, err
	}
	defer l.Close()
	time.Sleep(2 * time.Millisecond)
	v, err := l.Get()
	if err != nil {
		return nil, err
	}
	out := make([]int, len(cfg.IDPins))
	for i := range out {
		out[i] = int(v >> uint(i) & 1)
	}
	return out, nil
}
