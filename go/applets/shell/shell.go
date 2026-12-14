// Package shell is gf3-shell: the Go Flip 3 phone UI (variant D · Console+, see ui-mockups/).
//
// It owns tty1: the VT is switched to KD_GRAPHICS/K_OFF and the UI draws RGB565 straight into /dev/fb0
// (8×16 VGA font, 30×20 cells). The raw SN7326 keypad is grabbed and the T9 engine runs in-process, so
// digits launch things on lists and multi-tap only applies on text lines. SW_LID (gpio-keys) blanks the
// inner panel and lights the 128×128 outer panel (spidev, see internal/lidpanel) when it is available.
package shell

import (
	"flag"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"gf3t9/internal/dev"
	"gf3t9/internal/lidpanel"
	"gf3t9/t9"
)

func Main() {
	t9conf := flag.String("t9-config", "/etc/gf3-t9.json", "T9 config (modes, letters, timeouts)")
	pad := flag.String("pad", "", "keypad evdev (default: t9 config input)")
	keys := flag.String("keys", "/dev/input/by-path/platform-gpio-keys-event", "gpio-keys evdev (SW_LID, side keys)")
	pwrkey := flag.String("pwrkey", "pm8941_pwrkey", "power key input name (END = back), \"\" to skip")
	fbPath := flag.String("fb", "/dev/fb0", "framebuffer")
	lidConf := flag.String("lid-conf", "/etc/gf3-shell/lid.conf", "outer panel config (\"\" = no lid panel)")
	noVT := flag.Bool("no-vt", false, "do not switch the tty to graphics mode (debug over ssh)")
	render := flag.String("render", "", "render every screen to PNGs in this dir and exit (no devices)")
	fakeRoot := flag.String("root", "", "read system state below this dir (with --render)")
	flag.Parse()
	log.SetFlags(0)
	log.SetPrefix("gf3-shell: ")

	cfg, err := t9.LoadConfig(*t9conf)
	if err != nil {
		log.Printf("%v (using defaults)", err)
		cfg = t9.DefaultConfig()
	}
	if *render != "" {
		root = *fakeRoot
		if err := RenderAll(cfg, *render); err != nil {
			log.Fatal(err)
		}
		return
	}
	if err := run(cfg, *pad, *keys, *pwrkey, *fbPath, *lidConf, !*noVT); err != nil {
		log.Fatal(err)
	}
}

type display struct {
	fb   *dev.FB
	prev []uint16
}

// flush writes only the rows that changed since the last frame.
func (d *display) flush(c *Canvas) {
	if d.prev == nil {
		d.prev = make([]uint16, len(c.Pix))
		for i := range d.prev {
			d.prev[i] = ^c.Pix[i]
		}
	}
	y0, y1 := -1, -1
	for y := 0; y < c.H; y++ {
		a, b := c.Pix[y*c.W:(y+1)*c.W], d.prev[y*c.W:(y+1)*c.W]
		for x := range a {
			if a[x] != b[x] {
				if y0 < 0 {
					y0 = y
				}
				y1 = y + 1
				break
			}
		}
	}
	if y0 < 0 {
		return
	}
	if err := d.fb.WriteRows(c.Pix, c.W, y0, y1); err != nil {
		log.Printf("fb write: %v", err)
	}
	copy(d.prev, c.Pix)
}

func run(cfg *t9.Config, padPath, keysPath, pwrName, fbPath, lidConf string, takeVT bool) error {
	if padPath == "" {
		padPath = cfg.Input
	}
	fb, err := dev.OpenFB(fbPath)
	if err != nil {
		return fmt.Errorf("framebuffer: %w", err)
	}
	disp := &display{fb: fb}
	a := newApp(cfg)
	a.inner = NewCanvas(fb.W, fb.H)

	if takeVT {
		vt, err := dev.TakeVT(int(os.Stdin.Fd()))
		if err != nil {
			return fmt.Errorf("stdin is not a VT (run from gf3-shell.service or use --no-vt): %w", err)
		}
		defer vt.Restore()
	}
	if err := fb.Blank(false); err != nil {
		log.Printf("unblank: %v", err)
	}

	// input: keypad (grabbed), gpio-keys (lid + side keys, shared), pwrkey (END = back; optional)
	padFd, err := dev.OpenInput(padPath, true)
	if err != nil {
		return fmt.Errorf("keypad %s: %w (is gf3-t9 still running?)", padPath, err)
	}
	padCh := dev.ReadEvents(padFd)
	var keysCh, pwrCh, resinCh <-chan []dev.Event
	if fd, err := dev.OpenInput(keysPath, false); err == nil {
		keysCh = dev.ReadEvents(fd)
		if closed, err := dev.SwitchState(fd, dev.SwLid); err == nil {
			a.lidClosed = closed
			log.Printf("lid at start: closed=%v", closed)
		} else {
			log.Printf("EVIOCGSW: %v", err)
		}
	} else {
		log.Printf("gpio-keys %s: %v (no lid handling)", keysPath, err)
	}
	if p := dev.FindByName("pm8941_resin"); p != "" { // volume down
		if fd, err := dev.OpenInput(p, false); err == nil {
			resinCh = dev.ReadEvents(fd)
		}
	}
	if pwrName != "" {
		if p := dev.FindByName(pwrName); p != "" {
			if fd, err := dev.OpenInput(p, false); err == nil {
				pwrCh = dev.ReadEvents(fd)
			}
		}
	}

	// outer panel
	if lidConf != "" {
		if lc, err := lidpanel.Load(lidConf); err != nil {
			log.Printf("lid: %v (outer panel off)", err)
		} else if p, err := lidpanel.Open(lc); err != nil {
			log.Printf("lid: %v (outer panel off)", err)
		} else if err := p.Init(); err != nil {
			log.Printf("lid init: %v (outer panel off)", err)
			p.Close()
		} else {
			p.DisplayOff()
			p.Backlight(false)
			a.lid = NewLid(p)
			defer func() { a.lid.Sleep(); p.Close() }()
			log.Printf("lid: %dx%d panel ready (backlight bus: %v)", lc.W, lc.H, p.HasBacklight())
		}
	}

	// Inner panel power.  fb0 blank = DRM disables the pipe AND releases L17/L6, which also feed the lid panel,
	// so while the lid screen is lit fb0 stays unblanked and only the inner backlight is switched off.
	lidPowered := false
	syncPower := func() {
		panelOn := !a.blanked || lidPowered
		if err := fb.Blank(!panelOn); err != nil {
			log.Printf("FBIOBLANK: %v", err)
		}
		bl := "4"
		if !a.blanked {
			bl = "0"
		}
		if err := os.WriteFile(blPath+"/bl_power", []byte(bl), 0644); err != nil {
			log.Printf("bl_power: %v", err)
		}
	}
	a.onBlank = func(b bool) {
		log.Printf("inner panel blank=%v", b)
		syncPower()
	}
	if a.lid != nil {
		a.lid.Power = func(on bool) {
			lidPowered = on
			syncPower()
			if on {
				time.Sleep(20 * time.Millisecond) // regulator ramp before the panel reset
			}
		}
	}
	a.stack = []Screen{&Home{}}
	a.snap = Gather()
	btStartAgent(a)
	if a.lidClosed {
		a.SetLid(true)
	}

	sigs := make(chan os.Signal, 2)
	signal.Notify(sigs, syscall.SIGTERM, syscall.SIGINT, syscall.SIGHUP)
	snapSig := make(chan os.Signal, 1)
	signal.Notify(snapSig, syscall.SIGUSR1)
	lidSig := make(chan os.Signal, 1) // SIGUSR2: light the lid screen for 30 s even with the phone open (testing)
	signal.Notify(lidSig, syscall.SIGUSR2)
	refresh := time.NewTicker(refreshEvry)
	defer refresh.Stop()
	timer := time.NewTimer(time.Hour)
	a.dirty = true
	lastMin := ""

	for {
		if a.dirty && !a.blanked {
			a.inner.Clear(ColBg)
			a.Top().Draw(a, a.inner)
			a.drawToast(a.inner)
			disp.flush(a.inner)
			a.dirty = false
		}
		timer.Reset(a.nextWake())
		select {
		case evs, ok := <-padCh:
			if !ok {
				return fmt.Errorf("keypad closed")
			}
			for _, ev := range evs {
				if ev.Type == dev.EvKey {
					a.HandleKey(Key{int(ev.Code), ev.Value})
				}
			}
		case evs, ok := <-keysCh:
			if !ok {
				keysCh = nil
				continue
			}
			for _, ev := range evs {
				switch {
				case ev.Type == dev.EvSw && ev.Code == dev.SwLid:
					log.Printf("lid closed=%v", ev.Value == 1)
					a.SetLid(ev.Value == 1)
				case ev.Type == dev.EvKey && ev.Value == 1:
					a.SideKeyCode(int(ev.Code))
				}
			}
		case evs, ok := <-resinCh:
			if !ok {
				resinCh = nil
				continue
			}
			for _, ev := range evs {
				if ev.Type == dev.EvKey && ev.Value == 1 {
					a.SideKeyCode(int(ev.Code))
				}
			}
		case evs, ok := <-pwrCh:
			if !ok {
				pwrCh = nil
				continue
			}
			for _, ev := range evs {
				if ev.Type == dev.EvKey {
					if a.lidClosed && ev.Value == 1 {
						a.SideKey()
					} else {
						a.HandleKey(Key{int(ev.Code), ev.Value})
					}
				}
			}
		case f := <-a.post:
			f()
			a.dirty = true
			if a.lid != nil {
				a.lid.Tick(a)
			}
		case <-refresh.C:
			if !a.blanked || (a.lid != nil && a.lid.lit) {
				a.Refresh()
			}
		case <-timer.C:
		case <-snapSig:
			os.MkdirAll("/run/gf3-shell", 0755)
			savePNG(a.inner, "/run/gf3-shell/inner.png")
			if a.lid != nil {
				savePNG(a.lid.canvas, "/run/gf3-shell/lid.png")
			}
		case <-lidSig:
			if a.lid != nil {
				log.Printf("SIGUSR2: lid screen on for 30 s")
				a.lid.Wake(a, 30*time.Second)
			}
		case s := <-sigs:
			log.Printf("%v: restoring console", s)
			return nil
		}
		// timers: T9 commit, clock minute, idle blank, lid timeout
		if e, ok := a.Top().(Editor); ok {
			if l := e.Line(); l != nil {
				l.Tick(a)
				a.dirty = true
			}
		}
		if m := a.now().Format("15:04"); m != lastMin {
			lastMin = m
			a.dirty = true
		}
		a.idleCheck()
		if a.lid != nil {
			if dl, lit := a.lid.Deadline(); lit && !a.now().Before(dl) {
				a.lid.Sleep()
			} else if nf, lit := a.lid.NextFrame(); lit && !a.now().Before(nf) {
				a.lid.Tick(a)
			}
		}
	}
}

// nextWake: the earliest of T9 commit, next minute, idle-blank and lid-off deadlines.
func (a *App) nextWake() time.Duration {
	now := a.now()
	next := now.Truncate(time.Minute).Add(time.Minute).Sub(now)
	if e, ok := a.Top().(Editor); ok {
		if l := e.Line(); l != nil {
			if dl, ok := l.Deadline(); ok {
				next = min(next, time.Duration((dl-a.ms())*float64(time.Millisecond)))
			}
		}
	}
	if a.toast != "" {
		next = min(next, a.toastUntil.Sub(now))
	}
	if !a.blanked && a.set.BlankS > 0 {
		next = min(next, a.lastKey.Add(time.Duration(a.set.BlankS)*time.Second).Sub(now))
	}
	if a.lid != nil {
		if dl, lit := a.lid.Deadline(); lit {
			next = min(next, dl.Sub(now))
		}
		if nf, lit := a.lid.NextFrame(); lit {
			next = min(next, nf.Sub(now))
		}
	}
	return max(next, 5*time.Millisecond)
}

func toImage(c *Canvas) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, c.W, c.H))
	for y := 0; y < c.H; y++ {
		for x := 0; x < c.W; x++ {
			p := c.Pix[y*c.W+x]
			r, g, b := uint8(p>>11&0x1f)<<3, uint8(p>>5&0x3f)<<2, uint8(p&0x1f)<<3
			img.Set(x, y, color.RGBA{r | r>>5, g | g>>6, b | b>>5, 255})
		}
	}
	return img
}

func savePNG(c *Canvas, path string) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return png.Encode(f, toImage(c))
}

// RenderAll draws each screen (with the current system state) into dir/*.png — the on-host check
// against the mockups.
func RenderAll(cfg *t9.Config, dir string) error {
	os.MkdirAll(dir, 0755)
	if btFake == nil { // sample radio for the Bluetooth screens
		btFake = &btInfo{Present: true, Powered: true, Devs: []btDev{
			{Addr: "41:42:5A:11:22:33", Name: "Soundcore Life Q20", Icon: "audio-headset", Paired: true, Connected: true, Trusted: true, Battery: 80},
			{Addr: "DC:2C:26:01:02:03", Name: "K380 Keyboard", Icon: "input-keyboard", Paired: true, Trusted: true, Battery: -1},
			{Addr: "F4:4E:FD:AA:BB:CC", Name: "JBL Flip 5", Icon: "audio-card", RSSI: -58, Battery: -1},
			{Addr: "D8:3A:DD:01:02:03", Name: "thinkpad", Icon: "computer", RSSI: -71, Battery: -1},
		}}
		defer func() { btFake = nil }()
	}
	a := newApp(cfg)
	a.snap = Gather()
	a.stack = []Screen{&Home{}}
	run := NewRun(a)
	run.onLine = true
	run.line.Set("uptim")
	run.line.Feed(a, Key{7, 1}) // "6" → pending 'm'
	screens := map[string]Screen{
		"home": &Home{}, "apps": NewApps(a), "settings": NewSettings(a), "run": run,
		"keytest":   &KeyTest{log: []string{" OK      down  code 352"}},
		"bluetooth": NewBluetooth(a),
		"bt-prompt": &BtPrompt{Title: "Pair?", Dev: "thinkpad", Code: "679020", Hint: "same code on both screens?", Ask: true},
	}
	wifiFake = []wifiNet{
		{SSID: "Example Homestead", Signal: -52, Secure: true, SavedID: "0", Current: true, Enabled: true},
		{SSID: "Bluebird", Signal: -67, Secure: true, SavedID: "1", Enabled: true},
		{SSID: "Library Guest", Signal: -71},
		{SSID: "NETGEAR42", Signal: -80, Secure: true},
	}
	defer func() { wifiFake = nil }()
	nets := NewWifiNets(a)
	nets.nets, nets.status = wifiFake, "4 networks · * = password"
	screens["wifi-nets"] = nets
	join := NewWifiJoin(a, "NETGEAR42")
	join.line.Set("hunter2")
	screens["wifi-join"] = join
	screens["recorder"] = NewRecorder(a)
	a.note = &Note{Text: "bt: Soundcore Life Q20 connected", At: a.now(), Col: ColOK}
	scan := NewBtScan(a)
	scan.info, scan.status = btRead(), "scanning…"
	screens["bt-scan"] = scan
	pages := map[string]*Page{"settings-usb": usbPage(), "settings-wifi": wifiPage(), "settings-display": displayPage(),
		"settings-ssh": sshPage(), "system": systemPage(), "power": powerPage(), "settings-about": aboutPage(),
		"bt-device": btDevPage("41:42:5A:11:22:33"), "sound": soundPage()}
	for name, p := range pages {
		p.confirm = -1
		p.kv = p.Read(a)
		screens[name] = p
	}
	for name, s := range screens {
		c := NewCanvas(240, 320)
		c.Clear(ColBg)
		s.Draw(a, c)
		if err := savePNG(c, filepath.Join(dir, name+".png")); err != nil {
			return err
		}
	}
	lc := NewCanvas(128, 128)
	DrawLid(a, lc, 0)
	return savePNG(lc, filepath.Join(dir, "lid.png"))
}
