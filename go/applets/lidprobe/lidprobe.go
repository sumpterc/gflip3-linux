// gf3-lidprobe: bring-up tool for the Go Flip 3 outer (lid) display, driven from userspace.
//
//	gf3-lidprobe id                      read the panel-vendor ID straps (GPIO 0, 3; works before any DTS change)
//	gf3-lidprobe find                    show which spidev / i2c-dev / gpiochip the config resolves to
//	gf3-lidprobe init                    reset + init sequence + display on
//	gf3-lidprobe fill RRGGBB             init, then fill the panel with one color
//	gf3-lidprobe bars                    init, then 8 vertical color bars + a 1 px white frame (checks offset/BGR)
//	gf3-lidprobe cmd HEX [HEX...]        send one raw DBI command (after init unless --no-init)
//	gf3-lidprobe bl on|off               run the bl-on / bl-off register writes
//	gf3-lidprobe blreg REG [VAL]         read (or write) one AW2027 register
//	gf3-lidprobe off                     display off + backlight off
//
// Drawing commands keep the GPIO lines for --hold (default 30 s): released lines drop reset low.
//
// Everything comes from --conf (default /etc/gf3-shell/lid.conf); --offset X,Y and --madctl HEX override it.
package lidprobe

import (
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"gf3t9/internal/lidpanel"
)

var vendors = map[string]string{
	// Stock 3.10 kernel strings (fbtft "sub lcd" detection); mapping of strap values to vendor is unconfirmed.
	"note": "stock KaiOS knows TD_TNSQ1402_3T (TDT), TXDT144SF_65 (TXD), GC9104P (COE) — all 128x128",
}

func die(f string, a ...any) {
	fmt.Fprintf(os.Stderr, "gf3-lidprobe: "+f+"\n", a...)
	os.Exit(1)
}

func Main() {
	conf := flag.String("conf", "/etc/gf3-shell/lid.conf", "panel config")
	offset := flag.String("offset", "", "override RAM offset X,Y")
	madctl := flag.String("madctl", "", "override MADCTL (hex), sent after init")
	noInit := flag.Bool("no-init", false, "cmd: do not run the init sequence first")
	hold := flag.Duration("hold", 30*time.Second, "keep the GPIO lines after drawing (releasing them drops reset low and blanks the panel)")
	flag.Usage = func() {
		fmt.Fprintln(os.Stderr, "usage: gf3-lidprobe [--conf F] [--offset X,Y] [--madctl HEX] id|find|init|fill RRGGBB|bars|cmd HEX..|bl on|off|blreg REG [VAL]|off")
		flag.PrintDefaults()
	}
	flag.Parse()
	args := flag.Args()
	if len(args) == 0 {
		flag.Usage()
		os.Exit(2)
	}
	cfg, err := lidpanel.Load(*conf)
	if err != nil && !os.IsNotExist(err) {
		die("%s: %v", *conf, err)
	}
	if *offset != "" {
		if _, err := fmt.Sscanf(*offset, "%d,%d", &cfg.OffX, &cfg.OffY); err != nil {
			die("--offset: want X,Y")
		}
	}

	if args[0] == "id" {
		v, err := lidpanel.ReadID(cfg)
		if err != nil {
			die("%v", err)
		}
		fmt.Printf("id straps GPIO%v = %v\n%s\n", cfg.IDPins, v, vendors["note"])
		return
	}

	p, err := lidpanel.Open(cfg)
	if err != nil {
		die("%v", err)
	}
	defer p.Close()
	init := func() {
		if err := p.Init(); err != nil {
			die("init: %v", err)
		}
		if *madctl != "" {
			v, _ := strconv.ParseUint(*madctl, 16, 8)
			p.Cmd(0x36, byte(v))
		}
	}
	frame := func(f func(x, y int) uint16) {
		pix := make([]uint16, cfg.W*cfg.H)
		for y := 0; y < cfg.H; y++ {
			for x := 0; x < cfg.W; x++ {
				pix[y*cfg.W+x] = f(x, y)
			}
		}
		if err := p.Push(pix); err != nil {
			die("push: %v", err)
		}
	}
	switch args[0] {
	case "find":
		fmt.Printf("ok: spidev under %s, gpio dc=%d reset=%d, backlight bus: %v, %dx%d offset %d,%d\n",
			cfg.SPICtrl, cfg.DC, cfg.Reset, p.HasBacklight(), cfg.W, cfg.H, cfg.OffX, cfg.OffY)
	case "init":
		init()
		fmt.Println("init done")
	case "fill":
		if len(args) < 2 {
			die("fill RRGGBB")
		}
		v, err := strconv.ParseUint(strings.TrimPrefix(args[1], "#"), 16, 32)
		if err != nil {
			die("fill: bad color")
		}
		col := rgb565(uint8(v>>16), uint8(v>>8), uint8(v))
		init()
		frame(func(x, y int) uint16 { return col })
		fmt.Printf("filled 0x%04x\n", col)
	case "bars":
		init()
		cols := []uint16{rgb565(255, 255, 255), rgb565(255, 255, 0), rgb565(0, 255, 255), rgb565(0, 255, 0),
			rgb565(255, 0, 255), rgb565(255, 0, 0), rgb565(0, 0, 255), 0}
		frame(func(x, y int) uint16 {
			if x == 0 || y == 0 || x == cfg.W-1 || y == cfg.H-1 {
				return 0xffff
			}
			return cols[x*len(cols)/cfg.W]
		})
		fmt.Println("bars: white yellow cyan green magenta red blue black, white 1px frame on every edge")
		fmt.Println("  frame edge missing/garbage → wrong --offset; red↔blue swapped → flip MADCTL BGR (0x08)")
	case "cmd":
		if len(args) < 2 {
			die("cmd HEX [HEX...]")
		}
		var b []byte
		for _, h := range args[1:] {
			v, err := strconv.ParseUint(strings.TrimPrefix(h, "0x"), 16, 8)
			if err != nil {
				die("bad hex %q", h)
			}
			b = append(b, byte(v))
		}
		if !*noInit {
			init()
		}
		if err := p.Cmd(b[0], b[1:]...); err != nil {
			die("%v", err)
		}
	case "bl":
		if len(args) < 2 {
			die("bl on|off")
		}
		if err := p.Backlight(args[1] == "on"); err != nil {
			die("%v", err)
		}
	case "blreg":
		if len(args) < 2 {
			die("blreg REG [VAL]")
		}
		reg, _ := strconv.ParseUint(strings.TrimPrefix(args[1], "0x"), 16, 8)
		if len(args) >= 3 {
			val, _ := strconv.ParseUint(strings.TrimPrefix(args[2], "0x"), 16, 8)
			if err := p.WriteBLReg(byte(reg), byte(val)); err != nil {
				die("%v", err)
			}
		}
		v, err := p.BacklightReg(byte(reg))
		if err != nil {
			die("%v", err)
		}
		fmt.Printf("aw2027[0x%02x] = 0x%02x\n", reg, v)
	case "off":
		p.Backlight(false)
		p.DisplayOff()
	default:
		flag.Usage()
		os.Exit(2)
	}
	switch args[0] {
	case "init", "fill", "bars", "cmd":
		if *hold > 0 {
			fmt.Printf("holding the panel for %v (Ctrl-C to release)\n", *hold)
			sig := make(chan os.Signal, 1)
			signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
			select {
			case <-sig:
			case <-time.After(*hold):
			}
		}
	}
}

func rgb565(r, g, b uint8) uint16 { return uint16(r>>3)<<11 | uint16(g>>2)<<5 | uint16(b>>3) }
