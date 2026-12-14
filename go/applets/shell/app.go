package shell

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"

	"gf3t9/t9"
)

const (
	stateDir    = "/var/lib/gf3-shell"
	defaultRun  = "/etc/gf3-shell/run"
	outCap      = 64 << 10
	refreshEvry = 5 * time.Second
)

// Settings persist in /var/lib/gf3-shell/settings.json (not in /etc: provision.sh would overwrite it).
type Settings struct {
	BlankS  int    `json:"blank_s"`  // inner idle blank, 0 = never
	LidOnS  int    `json:"lid_on_s"` // lid panel stays lit this long after close / a side key
	T9Mode  string `json:"t9_mode"`  // start mode of the command line
	LidLit  bool   `json:"lid_enabled"`
	Vibrate bool   `json:"notify_vibrate"` // notifications: vibration pattern
	Sounds  bool   `json:"notify_sound"`   // notifications: beep (only while onboard audio is on)
}

func defaultSettings() Settings {
	return Settings{BlankS: 30, LidOnS: 10, T9Mode: "abc", LidLit: true, Vibrate: true, Sounds: true}
}

// RunResult is one finished (or running) shell command.
type RunResult struct {
	Cmd  string
	Out  string
	Exit int
	Dur  time.Duration
	At   time.Time
}

// App is the whole UI state; all fields are touched only on the UI goroutine (post funcs run there too).
type App struct {
	inner   *Canvas
	stack   []Screen
	snap    Snapshot
	t9cfg   *t9.Config
	set     Settings
	last    *RunResult
	saved   []string
	post    chan func()
	t0      time.Time
	clock   func() time.Time
	dirty   bool
	running map[*exec.Cmd]bool

	// display power
	lastKey   time.Time
	swallow   int // key code whose events are eaten after it woke the screen
	blanked   bool
	lidClosed bool
	lid       *Lid // nil when the outer panel is not available
	onBlank   func(bool)

	note       *Note // last notification (home + lid)
	toast      string
	toastUntil time.Time
}

func newApp(cfg *t9.Config) *App {
	a := &App{
		inner: NewCanvas(240, 320), t9cfg: cfg, set: defaultSettings(), post: make(chan func(), 64),
		t0: time.Now(), clock: time.Now, running: map[*exec.Cmd]bool{},
	}
	a.loadSettings()
	a.loadSaved()
	a.loadLast()
	a.lastKey = a.now()
	return a
}

func (a *App) now() time.Time { return a.clock() }
func (a *App) ms() float64    { return float64(a.clock().Sub(a.t0).Nanoseconds()) / 1e6 }

func (a *App) Top() Screen { return a.stack[len(a.stack)-1] }

func (a *App) Push(s Screen) {
	a.stack = append(a.stack, s)
	if o, ok := s.(Opener); ok {
		o.Open(a)
	}
	a.dirty = true
}

func (a *App) Pop() {
	if len(a.stack) > 1 {
		if c, ok := a.Top().(Closer); ok {
			c.Close(a)
		}
		a.stack = a.stack[:len(a.stack)-1]
		if r, ok := a.Top().(Resumer); ok {
			r.Resume(a)
		}
	}
	a.dirty = true
}

// Home pops back to the root screen.
func (a *App) Home() {
	for i := len(a.stack) - 1; i > 0; i-- {
		if c, ok := a.stack[i].(Closer); ok {
			c.Close(a)
		}
	}
	a.stack = a.stack[:1]
	a.dirty = true
}

// Async runs work off the UI goroutine; the func it returns is applied on the UI goroutine.
func (a *App) Async(work func() func()) {
	go func() {
		if f := work(); f != nil {
			a.post <- f
		}
	}()
}

func (a *App) Refresh() {
	a.Async(func() func() {
		s := Gather()
		return func() {
			old := a.snap
			a.snap = s
			a.onSnapshot(old, s)
		}
	})
}

var ansi = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]|\x1b[()][0-9A-Za-z]|\x1b[=>]|\r`)

// Exec runs `sh -c cmd` in its own process group (no tty, ANSI stripped, last 64 KB kept).
// done runs on the UI goroutine. The returned func cancels (SIGTERM to the group).
func (a *App) Exec(cmd string, done func(r *RunResult)) (cancel func()) {
	if done == nil {
		done = func(*RunResult) {}
	}
	c := exec.Command("/bin/sh", "-c", cmd)
	c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	c.Env = append(os.Environ(), "TERM=dumb", "COLUMNS=30", "LINES=18", "SYSTEMD_PAGER=", "PAGER=cat")
	c.Dir = "/root"
	if syscall.Access(c.Dir, 1) != nil { // X_OK: not root (e.g. --render or tests on the Pi)
		if c.Dir, _ = os.UserHomeDir(); c.Dir == "" {
			c.Dir = "/"
		}
	}
	var buf capBuf
	c.Stdout, c.Stderr = &buf, &buf
	start := time.Now()
	r := &RunResult{Cmd: cmd, At: a.now()}
	if err := c.Start(); err != nil {
		r.Out, r.Exit = err.Error(), 127
		a.post <- func() { done(r) }
		return func() {}
	}
	a.running[c] = true
	go func() {
		err := c.Wait()
		r.Dur = time.Since(start)
		r.Out = ansi.ReplaceAllString(buf.String(), "")
		if ee, ok := err.(*exec.ExitError); ok {
			r.Exit = ee.ExitCode()
			if r.Exit < 0 {
				r.Exit = 128 + int(ee.Sys().(syscall.WaitStatus).Signal())
			}
		} else if err != nil {
			r.Exit = 127
		}
		a.post <- func() {
			delete(a.running, c)
			done(r)
		}
	}()
	return func() {
		if c.Process != nil {
			syscall.Kill(-c.Process.Pid, syscall.SIGTERM)
		}
	}
}

// capBuf keeps only the last outCap bytes.
type capBuf struct{ b []byte }

func (w *capBuf) Write(p []byte) (int, error) {
	w.b = append(w.b, p...)
	if len(w.b) > outCap {
		w.b = append([]byte(nil), w.b[len(w.b)-outCap:]...)
	}
	return len(p), nil
}
func (w *capBuf) String() string { return string(bytes.ToValidUTF8(w.b, []byte("?"))) }

// RunSaved runs a command as the "last run" (Home shows it; OK on Home repeats it).
func (a *App) RunSaved(cmd string, done func(r *RunResult)) func() {
	return a.Exec(cmd, func(r *RunResult) {
		a.last = r
		a.saveLast()
		if _, watching := a.Top().(*Run); a.blanked || !watching {
			kind := noteGood
			if r.Exit != 0 {
				kind = noteWarn
			}
			a.Notify("run: "+fit(r.Cmd, 14)+" exit "+itoa(r.Exit), kind)
		}
		if done != nil {
			done(r)
		}
	})
}

// ---------- persistence ----------

func (a *App) loadSettings() {
	if b, err := os.ReadFile(rp(stateDir + "/settings.json")); err == nil {
		json.Unmarshal(b, &a.set)
	}
}

func (a *App) saveSettings() {
	b, _ := json.MarshalIndent(a.set, "", "  ")
	writeState("settings.json", b)
}

func (a *App) loadSaved() {
	b, err := os.ReadFile(rp(stateDir + "/run"))
	if err != nil {
		b, _ = os.ReadFile(rp(defaultRun))
	}
	a.saved = nil
	for _, l := range strings.Split(string(b), "\n") {
		if l = strings.TrimSpace(l); l != "" && !strings.HasPrefix(l, "#") {
			a.saved = append(a.saved, l)
		}
	}
}

func (a *App) saveSaved() { writeState("run", []byte(strings.Join(a.saved, "\n")+"\n")) }

type lastJSON struct {
	Cmd  string    `json:"cmd"`
	Out  string    `json:"out"`
	Exit int       `json:"exit"`
	At   time.Time `json:"at"`
	DurS float64   `json:"dur_s"`
}

func (a *App) loadLast() {
	var l lastJSON
	if b, err := os.ReadFile(rp(stateDir + "/last.json")); err == nil && json.Unmarshal(b, &l) == nil && l.Cmd != "" {
		a.last = &RunResult{Cmd: l.Cmd, Out: l.Out, Exit: l.Exit, At: l.At, Dur: time.Duration(l.DurS * float64(time.Second))}
	}
}

func (a *App) saveLast() {
	r := a.last
	out := r.Out
	if len(out) > 512 {
		out = out[:512]
	}
	b, _ := json.Marshal(lastJSON{r.Cmd, out, r.Exit, r.At, r.Dur.Seconds()})
	writeState("last.json", b)
}

func writeState(name string, b []byte) {
	dir := rp(stateDir)
	os.MkdirAll(dir, 0755)
	tmp := filepath.Join(dir, "."+name+".tmp")
	if os.WriteFile(tmp, b, 0644) == nil {
		os.Rename(tmp, filepath.Join(dir, name))
	}
}

// ---------- key dispatch + display power ----------

// HandleKey applies idle-wake rules then sends the key to the top screen.
func (a *App) HandleKey(k Key) {
	a.lastKey = a.now()
	if a.lidClosed {
		return // keypad is inside the clamshell; ignore stray presses
	}
	if a.blanked {
		if k.Val == 1 {
			a.setBlank(false)
			a.swallow = k.Code
		}
		return
	}
	if k.Code == a.swallow {
		if k.Val == 0 {
			a.swallow = 0
		}
		return
	}
	a.Top().Key(a, k)
	a.dirty = true
}

func (a *App) setBlank(b bool) {
	if a.blanked == b {
		return
	}
	a.blanked = b
	if a.onBlank != nil {
		a.onBlank(b)
	}
	if !b {
		a.dirty = true
		a.Refresh()
	}
}

// idleCheck blanks the inner panel after Settings.BlankS without keys (never while a command runs).
func (a *App) idleCheck() {
	if a.blanked || a.set.BlankS <= 0 || len(a.running) > 0 {
		return
	}
	if a.now().Sub(a.lastKey) >= time.Duration(a.set.BlankS)*time.Second {
		a.setBlank(true)
	}
}

// SetLid handles SW_LID: closed blanks the inner panel and lights the lid panel for LidOnS.
func (a *App) SetLid(closed bool) {
	a.lidClosed = closed
	if closed {
		a.setBlank(true)
		if a.lid != nil && a.set.LidLit {
			a.lid.Wake(a, time.Duration(a.set.LidOnS)*time.Second)
		}
	} else {
		if a.lid != nil {
			a.lid.Sleep()
		}
		a.lastKey = a.now()
		a.setBlank(false)
	}
}

// SideKey: volume/camera keys (gpio-keys) re-light the lid panel while the phone is closed.
func (a *App) SideKey() {
	if a.lidClosed && a.lid != nil && a.set.LidLit {
		a.lid.Wake(a, time.Duration(a.set.LidOnS)*time.Second)
	}
}
