package shell

import (
	"log"
	"strings"
	"time"
)

// Home: block clock, status lines, last run (ui-mockups/d-home.html).
type Home struct {
	running bool
	cancel  func()
}

func bars(s Snapshot) string {
	switch wifiBars(s.WifiDBm, s.WifiSSID) {
	case 3:
		return "▂▄▆"
	case 2:
		return "▂▄ "
	case 1:
		return "▂  "
	}
	return " - "
}

func battStr(s Snapshot) string {
	if s.BattPct < 0 {
		return "--%"
	}
	return itoa(s.BattPct) + "%"
}

func (h *Home) Draw(a *App, c *Canvas) {
	s := a.snap
	n := c.Cols()
	now := a.now()
	bt := ""
	if s.Bt.Powered {
		bt = "bt "
	}
	c.InvRow(0, lr(" gflip3", bt+"wifi"+bars(s)+"  "+battStr(s)+"  "+now.Format("15:04"), n))
	t := now.Format("15:04")
	bw := BigWidth(t)
	c.BigText((n-bw)/2*CellW, 2*CellH, CellW, CellH, t, ColHL)
	date := now.Format("Mon 2 Jan 2006")
	c.At((n-len(date))/2, 5, date, ColDim)

	c.At(0, 7, rule("status", n), ColDim)
	row := 8
	kv := func(k string, parts ...any) {
		x := c.Text(0, row*CellH, " "+fit(k, 6), ColFg, -1)
		for i := 0; i+1 < len(parts); i += 2 {
			x = c.Text(x, row*CellH, parts[i].(string), parts[i+1].(uint16), -1)
		}
		row++
	}
	if s.WifiSSID != "" {
		dbm := ""
		if s.WifiDBm != 0 {
			dbm = itoa(s.WifiDBm) + "dBm"
		}
		name := fit(s.WifiSSID, max(1, n-7-len(dbm)-1))
		kv("wifi", name, ColOK, " "+dbm, ColDim)
	} else {
		kv("wifi", "not connected", ColDim)
	}
	ip := s.WifiIP
	if ip == "" {
		ip = "—"
	}
	kv("ip", ip, ColFg)
	if s.ShareOn {
		kv("usb", "share on", ColOK)
	} else {
		kv("usb", "share off", ColDim)
	}
	switch b := s.Bt; {
	case !b.Powered:
		kv("bt", "off", ColDim)
	case b.connected() == 1:
		for _, d := range b.Devs {
			if d.Connected {
				kv("bt", fit(d.label(), n-8), ColOK)
				break
			}
		}
	case b.connected() > 1:
		kv("bt", itoa(b.connected())+" connected", ColOK)
	default:
		kv("bt", "on · nothing connected", ColFg)
	}
	// No modem remoteproc until gf3-modem start loads qcom_q6v5_mss: that is "off", not "absent".
	if s.ModemState == "running" {
		kv("modem", "on", ColOK)
	} else {
		kv("modem", "off · opt-in", ColDim)
	}
	switch len(s.SSHSessions) {
	case 0:
		kv("ssh", "no sessions", ColDim)
	case 1:
		kv("ssh", "1 session", ColOK)
	default:
		kv("ssh", itoa(len(s.SSHSessions))+" sessions", ColOK)
	}
	kv("mem", itoa(s.MemUsedMB), ColHL, "/"+itoa(s.MemTotalMB)+"M  load "+s.Load1, ColFg)

	c.At(0, 15, rule("last run", n), ColDim)
	switch {
	case h.running:
		c.At(1, 16, "●", ColWarn)
		c.At(3, 16, fit(a.lastCmdLabel(), n-4), ColFg)
		c.At(3, 17, "running… END cancels", ColDim)
	case a.last != nil:
		dot := ColOK
		if a.last.Exit != 0 {
			dot = ColAlert
		}
		c.At(1, 16, "●", dot)
		c.At(3, 16, fit(a.last.Cmd, n-10), ColFg)
		c.At(n-6, 16, clock(a.last.At), ColDim)
		c.At(3, 17, fit(firstLine(a.last.Out), n-4), ColDim)
	default:
		c.At(1, 16, "nothing yet · F2 opens Run", ColDim)
	}
	if a.note != nil {
		c.At(1, 18, "●", a.note.Col)
		c.At(3, 18, fit(clock(a.note.At)+" "+a.note.Text, n-4), ColFg)
	}
	c.InvRow(c.Rows()-1, softBar("Apps", "OK", "Run", n))
}

func (a *App) lastCmdLabel() string {
	if a.last != nil {
		return a.last.Cmd
	}
	return ""
}

func (h *Home) Key(a *App, k Key) {
	if k.Val != 1 {
		return
	}
	switch {
	case k.Code == kSoftL:
		a.Push(NewApps(a))
	case k.Code == kSoftR:
		a.Push(NewRun(a))
	case k.Code == kOK && a.last != nil && !h.running:
		h.running = true
		h.cancel = a.RunSaved(a.last.Cmd, func(*RunResult) { h.running = false; a.Refresh() })
	case k.Code == kBackspace && h.running:
		h.cancel()
	case digitOf(k.Code) != 0:
		d := string(digitOf(k.Code))
		for _, it := range appItems(a) {
			if it.Num == d && it.Open != nil {
				it.Open(a)
				return
			}
		}
	}
}

// ---------- lid (128×128, 16 cols × 8 rows) ----------

// Lid marquee: lines wider than the panel scroll one character per marqueeStep after a pause, looping
// with a gap.  Character steps (not pixels) keep it to ~3 small row pushes per second.
const (
	marqueeStep  = 330 * time.Millisecond
	marqueePause = 1500 * time.Millisecond
	marqueeGap   = "   "
)

// marquee returns the n-column window of s at elapsed time el (s itself when it fits).
func marquee(s string, n int, el time.Duration) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	loop := len(r) + len([]rune(marqueeGap))
	period := marqueePause + marqueeStep*time.Duration(loop)
	t := el % period
	k := 0
	if t > marqueePause {
		k = int((t - marqueePause) / marqueeStep)
	}
	rr := append(append(append([]rune{}, r...), []rune(marqueeGap)...), r...)
	return string(rr[k : k+n])
}

// DrawLid renders the outer display: status bar, block clock, date, up to three notice lines.
// el is the time since the lid lit (drives the marquee); it reports whether any line is scrolling.
func DrawLid(a *App, c *Canvas, el time.Duration) (scrolling bool) {
	s := a.snap
	n := c.Cols()
	c.Clear(ColBg)
	right := ""
	if len(s.SSHSessions) > 0 {
		right = "ssh "
	}
	c.InvRow(0, lr(" "+battStr(s)+"  "+strings.TrimSpace(bars(s)), right, n))
	now := a.now()
	t := now.Format("15:04")
	// 128 px: bar 16 + gap 4 + clock 3×14 + gap 2 + date 16 + three 16 px lines
	cw, ch := 7, 14 // 17 cells × 7 px = 119 px wide
	c.BigText((c.W-BigWidth(t)*cw)/2, CellH+4, cw, ch, t, ColHL)
	date := now.Format("Mon 2 Jan")
	c.Text((n-len(date))/2*CellW, CellH+4+3*ch+2, date, ColDim, -1)
	y := CellH + 4 + 3*ch + 2 + CellH
	line := func(dot uint16, text string, col uint16) {
		if y+CellH > c.H {
			return
		}
		if dot != 0 {
			c.Text(0, y, "●", dot, -1)
		}
		if len([]rune(text)) > n-2 {
			scrolling = true
		}
		c.Text(2*CellW, y, fit(marquee(text, n-2, el), n-2), col, -1)
		y += CellH
	}
	if a.note != nil && now.Sub(a.note.At) < 30*time.Minute {
		line(a.note.Col, a.note.Text, ColFg)
	}
	for _, p := range s.SSHSessions {
		line(ColOK, "ssh "+p, ColFg)
		break
	}
	if s.BattPct >= 0 {
		arrow, dot := "↓", ColWarn
		if s.Charging {
			arrow, dot = "↑", ColOK
		}
		if s.BattPct <= 15 && !s.Charging {
			dot = ColAlert
		}
		line(dot, "batt "+battStr(s)+" "+arrow, ColFg)
	}
	if s.WifiSSID != "" {
		line(0, "wifi "+s.WifiSSID, ColDim)
	}
	if s.ShareOn {
		line(ColOK, "usb share on", ColFg)
	}
	return scrolling
}

// Lid wraps the outer panel: lit for a while after the phone closes or a side key, then off.
type Lid struct {
	// Power is called with true before the panel is initialised and false after it is put to sleep.
	// The lid panel shares L17/L6 with the inner panel, and DRM drops them when fb0 is blanked.
	Power     func(on bool)
	panel     lidPanel
	canvas    *Canvas
	litUntil  time.Time
	litSince  time.Time
	lit       bool
	prev      []uint16  // last frame pushed (only changed rows are sent)
	nextFrame time.Time // next marquee step or minute change
}

// lidPanel is the subset of lidpanel.Panel the shell needs (fake in tests).
type lidPanel interface {
	Init() error
	Push(pix []uint16) error
	PushRows(pix []uint16, y0, y1 int) error
	DisplayOn() error
	DisplayOff() error
	Backlight(on bool) error
}

func logErr(what string, err error) {
	if err != nil {
		log.Printf("%s: %v", what, err)
	}
}

func NewLid(p lidPanel) *Lid { return &Lid{panel: p, canvas: NewCanvas(128, 128)} }

// Wake lights the lid for d.  The panel is fully re-initialised (reset + init sequence) on every wake: a
// SLPOUT/DISPON resume after SLPIN left this panel white, while reset+init+frame (the gf3-lidprobe path) works.
func (l *Lid) Wake(a *App, d time.Duration) {
	l.litUntil = a.now().Add(d)
	a.Refresh()
	if !l.lit {
		if l.Power != nil {
			l.Power(true)
		}
		logErr("lid init", l.panel.Init())
		l.prev = nil // fresh panel RAM: push the whole frame
		l.litSince = a.now()
	}
	l.draw(a)
	if !l.lit {
		logErr("lid backlight on", l.panel.Backlight(true))
		l.lit = true
	}
}

func (l *Lid) draw(a *App) {
	now := a.now()
	scrolling := DrawLid(a, l.canvas, now.Sub(l.litSince))
	c := l.canvas
	if l.prev == nil {
		logErr("lid push", l.panel.Push(c.Pix))
		l.prev = append([]uint16(nil), c.Pix...)
	} else {
		y0, y1 := changedRows(l.prev, c.Pix, c.W)
		if y0 < y1 {
			logErr("lid push rows", l.panel.PushRows(c.Pix, y0, y1))
			copy(l.prev, c.Pix)
		}
	}
	l.nextFrame = now.Truncate(time.Minute).Add(time.Minute)
	if scrolling { // redraw every step; unchanged frames (the pause) push nothing
		if t := now.Add(marqueeStep); t.Before(l.nextFrame) {
			l.nextFrame = t
		}
	}
}

// changedRows returns the [y0,y1) span of rows that differ between two w-wide frames.
func changedRows(a, b []uint16, w int) (int, int) {
	y0, y1 := -1, -1
	for y := 0; y*w < len(b); y++ {
		ra, rb := a[y*w:(y+1)*w], b[y*w:(y+1)*w]
		for x := range rb {
			if ra[x] != rb[x] {
				if y0 < 0 {
					y0 = y
				}
				y1 = y + 1
				break
			}
		}
	}
	if y0 < 0 {
		return 0, 0
	}
	return y0, y1
}

func (l *Lid) Sleep() {
	if l.lit {
		logErr("lid backlight off", l.panel.Backlight(false))
		logErr("lid display off", l.panel.DisplayOff())
		l.lit = false
		if l.Power != nil {
			l.Power(false)
		}
	}
}

// NextFrame is when the lid needs its next redraw (marquee step / minute), ok=false when dark.
func (l *Lid) NextFrame() (time.Time, bool) { return l.nextFrame, l.lit }

// Tick redraws (only changed rows are pushed) and turns the panel off when its time is up.
func (l *Lid) Tick(a *App) {
	if !l.lit {
		return
	}
	if !a.now().Before(l.litUntil) {
		l.Sleep()
		return
	}
	l.draw(a)
}

func (l *Lid) Deadline() (time.Time, bool) { return l.litUntil, l.lit }
