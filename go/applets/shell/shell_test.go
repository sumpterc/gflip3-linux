package shell

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gf3t9/t9"
)

// testApp builds an App over a fake root with a controllable clock and no devices.
func testApp(t *testing.T) (*App, *time.Time) {
	t.Helper()
	root = t.TempDir()
	t.Cleanup(func() { root = "" })
	os.MkdirAll(filepath.Join(root, "etc/gf3-shell"), 0755)
	os.WriteFile(filepath.Join(root, "etc/gf3-shell/run"), []byte("echo one\n# comment\necho two\n"), 0644)
	now := time.Date(2026, 11, 3, 14, 32, 0, 0, time.Local)
	a := newApp(t9.DefaultConfig())
	a.clock = func() time.Time { return now }
	a.t0 = now
	a.lastKey = now
	a.snap = Snapshot{WifiSSID: "Bluebird", WifiDBm: -58, WifiIP: "192.168.0.42", MemUsedMB: 118, MemTotalMB: 370,
		Load1: "0.08", BattPct: 78, SSHSessions: []string{"mbp"}, ModemState: "offline", Kernel: "6.12.1-msm8916+"}
	a.stack = []Screen{&Home{}}
	return a, &now
}

func press(a *App, now *time.Time, code int) {
	a.HandleKey(Key{code, 1})
	*now = now.Add(50 * time.Millisecond)
	a.HandleKey(Key{code, 0})
	*now = now.Add(100 * time.Millisecond)
	tickLine(a)
}

func wait(a *App, now *time.Time, d time.Duration) {
	*now = now.Add(d)
	tickLine(a)
}

func tickLine(a *App) {
	if e, ok := a.Top().(Editor); ok {
		if l := e.Line(); l != nil {
			l.Tick(a)
		}
	}
}

var digit = map[byte]int{'1': 2, '2': 3, '3': 4, '4': 5, '5': 6, '6': 7, '7': 8, '8': 9, '9': 10, '0': 11}

func draw(a *App) *Canvas {
	c := NewCanvas(240, 320)
	c.Clear(ColBg)
	a.Top().Draw(a, c)
	return c
}

func TestSavedCommandsSeededFromEtc(t *testing.T) {
	a, _ := testApp(t)
	if strings.Join(a.saved, "|") != "echo one|echo two" {
		t.Fatalf("saved = %q", a.saved)
	}
}

func TestHomeKeys(t *testing.T) {
	a, now := testApp(t)
	press(a, now, kSoftL)
	if l, ok := a.Top().(*List); !ok || l.Title != "Apps" {
		t.Fatalf("F1 should open Apps, top=%T", a.Top())
	}
	press(a, now, kSoftL)
	press(a, now, digit['9'])
	if l, ok := a.Top().(*List); !ok || l.Title != "Settings" {
		t.Fatalf("9 on Home should open Settings, top=%T", a.Top())
	}
	a.Home()
	press(a, now, kSoftR)
	if _, ok := a.Top().(*Run); !ok {
		t.Fatalf("F2 should open Run, top=%T", a.Top())
	}
}

func TestListNavigationWraps(t *testing.T) {
	a, now := testApp(t)
	press(a, now, kSoftL)
	l := a.Top().(*List)
	draw(a)
	press(a, now, kUp)
	if last := len(l.cached) - 1; l.Sel != last {
		t.Fatalf("UP from first should wrap to last, sel=%d", l.Sel)
	}
	press(a, now, kDown)
	if l.Sel != 0 {
		t.Fatalf("DOWN from last should wrap, sel=%d", l.Sel)
	}
}

func TestAppsFindT9(t *testing.T) {
	a, now := testApp(t)
	press(a, now, kSoftL)
	l := a.Top().(*List)
	draw(a)
	press(a, now, kPound)
	press(a, now, digit['6']) // m
	press(a, now, digit['6']) // n (pending)
	wait(a, now, time.Second)
	if l.find.Text() != "n" {
		t.Fatalf("find text %q", l.find.Text())
	}
	draw(a)
	for _, it := range l.cached {
		if !strings.Contains(strings.ToLower(it.Name), "n") {
			t.Fatalf("filtered list has %q", it.Name)
		}
	}
	press(a, now, kOK)
	if a.Top() == Screen(l) {
		t.Fatal("OK in find should open the first match")
	}
}

func TestRunDigitRunsSavedAndRecordsLast(t *testing.T) {
	a, now := testApp(t)
	press(a, now, kSoftR)
	r := a.Top().(*Run)
	press(a, now, digit['2'])
	if r.running != "echo two" {
		t.Fatalf("running %q", r.running)
	}
	select {
	case f := <-a.post:
		f()
	case <-time.After(5 * time.Second):
		t.Fatal("command did not finish")
	}
	if r.out == nil || strings.TrimSpace(r.out.Out) != "two" || r.out.Exit != 0 {
		t.Fatalf("out %+v", r.out)
	}
	if a.last == nil || a.last.Cmd != "echo two" {
		t.Fatalf("last %+v", a.last)
	}
	if _, err := os.Stat(filepath.Join(root, stateDir, "last.json")); err != nil {
		t.Fatalf("last.json not written: %v", err)
	}
	draw(a)
}

func TestRunCommandLineT9AndSave(t *testing.T) {
	a, now := testApp(t)
	a.set.T9Mode = "abc"
	press(a, now, kSoftR)
	r := a.Top().(*Run)
	press(a, now, kDown)
	press(a, now, kDown) // past the last saved command → command line
	if !r.onLine {
		t.Fatal("DOWN past the list should focus the command line")
	}
	for _, d := range "33" { // e
		press(a, now, digit[byte(d)])
	}
	wait(a, now, time.Second)
	for _, d := range "222" { // c
		press(a, now, digit[byte(d)])
	}
	wait(a, now, time.Second)
	for _, d := range "44" { // h
		press(a, now, digit[byte(d)])
	}
	wait(a, now, time.Second)
	for _, d := range "666" { // o
		press(a, now, digit[byte(d)])
	}
	wait(a, now, time.Second)
	if r.line.Text() != "echo" {
		t.Fatalf("typed %q", r.line.Text())
	}
	press(a, now, kSoftR) // F2 = save
	if a.saved[len(a.saved)-1] != "echo" || r.line.Text() != "" {
		t.Fatalf("save: saved=%q line=%q", a.saved, r.line.Text())
	}
	b, _ := os.ReadFile(filepath.Join(root, stateDir, "run"))
	if !strings.Contains(string(b), "echo\n") {
		t.Fatalf("run file %q", b)
	}
}

func TestPageConfirmAndBack(t *testing.T) {
	a, now := testApp(t)
	ran := 0
	p := &Page{Name: "T", Actions: func(a *App) []Act {
		return []Act{{Label: "Danger", Confirm: true, Fn: func(*App) { ran++ }}}
	}}
	a.Push(p)
	press(a, now, kOK)
	if ran != 0 || p.confirm != 0 {
		t.Fatalf("first OK should arm, ran=%d confirm=%d", ran, p.confirm)
	}
	press(a, now, kOK)
	if ran != 1 {
		t.Fatal("second OK should run")
	}
	press(a, now, kSoftL)
	if _, ok := a.Top().(*Home); !ok {
		t.Fatalf("MENU should go back, top=%T", a.Top())
	}
}

func TestIdleBlankAndWakeSwallowsKey(t *testing.T) {
	a, now := testApp(t)
	var blanks []bool
	a.onBlank = func(b bool) { blanks = append(blanks, b) }
	a.set.BlankS = 30
	*now = now.Add(31 * time.Second)
	a.idleCheck()
	if !a.blanked {
		t.Fatal("should blank after 30 s idle")
	}
	press(a, now, kSoftL) // wakes, must not open Apps
	if a.blanked {
		t.Fatal("key should wake")
	}
	if _, ok := a.Top().(*Home); !ok {
		t.Fatalf("waking key leaked to the screen, top=%T", a.Top())
	}
	if len(blanks) != 2 || !blanks[0] || blanks[1] {
		t.Fatalf("blank calls %v", blanks)
	}
}

type fakeLid struct {
	on, bl    bool
	pushes    int
	rowPushes [][2]int
}

func (f *fakeLid) Init() error           { f.on = true; return nil }
func (f *fakeLid) Push(p []uint16) error { f.pushes++; return nil }
func (f *fakeLid) PushRows(p []uint16, y0, y1 int) error {
	f.rowPushes = append(f.rowPushes, [2]int{y0, y1})
	return nil
}
func (f *fakeLid) DisplayOn() error        { f.on = true; return nil }
func (f *fakeLid) DisplayOff() error       { f.on = false; return nil }
func (f *fakeLid) Backlight(on bool) error { f.bl = on; return nil }

func TestLidCloseLightsOuterThenSleeps(t *testing.T) {
	a, now := testApp(t)
	fl := &fakeLid{}
	a.lid = NewLid(fl)
	a.SetLid(true)
	if !a.blanked || !fl.on || !fl.bl || fl.pushes == 0 {
		t.Fatalf("close: blanked=%v lid=%+v", a.blanked, fl)
	}
	press(a, now, kSoftL) // keypad is inside: ignored
	if _, ok := a.Top().(*Home); !ok {
		t.Fatal("keys while closed must be ignored")
	}
	*now = now.Add(11 * time.Second)
	a.lid.Tick(a)
	if fl.on || fl.bl {
		t.Fatal("lid panel should turn off after LidOnS")
	}
	a.SideKey()
	if !fl.on {
		t.Fatal("side key should re-light the lid")
	}
	a.SetLid(false)
	if a.blanked || fl.on {
		t.Fatalf("open: blanked=%v lid on=%v", a.blanked, fl.on)
	}
}

func TestAllScreensDrawWithinBounds(t *testing.T) {
	a, _ := testApp(t)
	scr := []Screen{&Home{}, NewApps(a), NewSettings(a), NewRun(a), &KeyTest{}, NewPager("x", strings.Repeat("long line ", 40)),
		NewNotes(a), NewFiles("/")}
	for _, p := range []*Page{usbPage(), wifiPage(), displayPage(), t9Page(), aboutPage(), powerPage()} {
		p.confirm = -1
		p.kv = []KV{{K: "k", V: strings.Repeat("v", 50)}}
		scr = append(scr, p)
	}
	for _, s := range scr {
		a.stack = []Screen{s}
		draw(a) // panics on out-of-range writes
	}
	lc := NewCanvas(128, 128)
	DrawLid(a, lc, 0)
}

func TestMarquee(t *testing.T) {
	if marquee("short", 14, 5*time.Second) != "short" {
		t.Fatal("short text must not scroll")
	}
	s := "wifi Example Homestead" // 22 runes, 14 visible
	if got := marquee(s, 14, time.Second); got != "wifi Example H" {
		t.Fatalf("during pause: %q", got)
	}
	if got := marquee(s, 14, marqueePause+2*marqueeStep+time.Millisecond); got != "fi Example Hom" {
		t.Fatalf("after 2 steps: %q", got)
	}
	period := marqueePause + marqueeStep*time.Duration(22+3)
	if got := marquee(s, 14, period+time.Millisecond); got != "wifi Example H" {
		t.Fatalf("loop restart: %q", got)
	}
}

func TestLidScrollPushesOnlyTheScrollingRow(t *testing.T) {
	a, now := testApp(t)
	a.snap.WifiSSID = "Example Homestead"
	fl := &fakeLid{}
	a.lid = NewLid(fl)
	a.lid.Wake(a, 30*time.Second)
	if fl.pushes != 1 {
		t.Fatalf("wake should push one full frame, got %d", fl.pushes)
	}
	nf, _ := a.lid.NextFrame()
	if d := nf.Sub(*now); d <= 0 || d > 2*time.Second {
		t.Fatalf("next frame in %v, want a marquee step", d)
	}
	*now = now.Add(marqueePause + marqueeStep + time.Millisecond)
	a.lid.Tick(a)
	if len(fl.rowPushes) != 1 || fl.rowPushes[0][1]-fl.rowPushes[0][0] > CellH {
		t.Fatalf("scroll should push one text row, got %v", fl.rowPushes)
	}
}

func TestHeaderAndSoftBarAre30Cols(t *testing.T) {
	for _, s := range []string{lr(" gflip3", "wifi▂▄▆  78%  14:32", 30), softBar("Apps", "OK", "Run", 30), rule("status", 30)} {
		if n := len([]rune(s)); n != 30 {
			t.Fatalf("%q is %d cols", s, n)
		}
	}
	if got := lr(" gflip3", "wifi▂▄▆  78%  14:32", 30); got != " gflip3    wifi▂▄▆  78%  14:32" {
		t.Fatalf("header %q", got)
	}
	if BigWidth("14:32") != 17 {
		t.Fatalf("BigWidth = %d", BigWidth("14:32"))
	}
}

func TestComplete(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "gf3-share"), nil, 0755)
	os.WriteFile(filepath.Join(dir, "gf3-modem"), nil, 0755)
	t.Setenv("PATH", dir)
	if got := complete("gf3-s"); got != "gf3-share " {
		t.Fatalf("complete = %q", got)
	}
	if got := complete("gf3"); got != "gf3-" {
		t.Fatalf("common prefix = %q", got)
	}
}

func TestHexIP(t *testing.T) {
	if got := hexIP("0F2A10AC"); got != "172.16.42.15" {
		t.Fatalf("hexIP = %s", got)
	}
}

func TestNotifyOnSnapshotEdges(t *testing.T) {
	a, now := testApp(t)
	base := a.snap
	base.At = *now
	base.Charging = false
	a.snap = base

	next := base
	next.Charging = true
	a.onSnapshot(base, next)
	if a.note == nil || !strings.Contains(a.note.Text, "charging") {
		t.Fatalf("charger edge: note=%+v", a.note)
	}

	low := base
	low.BattPct = 15
	base.BattPct = 16
	a.onSnapshot(base, low)
	if !strings.Contains(a.note.Text, "battery low") || a.note.Col != ColAlert {
		t.Fatalf("low battery: note=%+v", a.note)
	}

	hs := btDev{Addr: "41:42:5A:11:22:33", Name: "Q20", Paired: true}
	off, on := base, base
	off.Bt = btInfo{Powered: true, Devs: []btDev{hs}}
	hs.Connected = true
	on.Bt = btInfo{Powered: true, Devs: []btDev{hs}}
	a.onSnapshot(off, on)
	if a.note.Text != "bt: Q20 connected" {
		t.Fatalf("bt connect: %q", a.note.Text)
	}
	a.onSnapshot(on, off)
	if a.note.Text != "bt: Q20 disconnected" {
		t.Fatalf("bt disconnect: %q", a.note.Text)
	}

	// first snapshot after start (zero At) must not notify
	a.note = nil
	a.onSnapshot(Snapshot{}, next)
	if a.note != nil {
		t.Fatalf("startup snapshot notified: %+v", a.note)
	}
}

func TestVolumeKeysNeedAudio(t *testing.T) {
	a, _ := testApp(t)
	a.snap.AudioOn = false
	a.SideKeyCode(keyVolUp)
	if !strings.Contains(a.toast, "audio off") {
		t.Fatalf("toast=%q", a.toast)
	}
}
