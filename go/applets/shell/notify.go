package shell

// Notifications: one line on the home screen + lid, a vibration pattern, and a beep when onboard audio
// is on.  Raised from snapshot changes (charger, low battery, Bluetooth links, headphone jack) and from
// Run commands that finish while you are not watching.  Toasts: short overlays (volume keys).

import (
	"log"
	"os/exec"
	"strings"
	"time"

	"gf3t9/internal/dev"
)

type Note struct {
	Text string
	At   time.Time
	Col  uint16
}

const (
	noteInfo = iota
	noteGood
	noteWarn
)

var noteVibrate = dev.Vibrate // tests replace it

// Notify shows text on home + lid, vibrates (Settings.Vibrate) and beeps (Settings.Sounds, audio on).
func (a *App) Notify(text string, kind int) {
	col := ColFg
	pattern := []time.Duration{90 * time.Millisecond}
	switch kind {
	case noteGood:
		col = ColOK
	case noteWarn:
		col, pattern = ColAlert, []time.Duration{120 * time.Millisecond, 120 * time.Millisecond, 120 * time.Millisecond}
	}
	a.note = &Note{Text: text, At: a.now(), Col: col}
	log.Printf("notify: %s", text)
	if a.set.Vibrate && root == "" {
		go func() {
			for i, d := range pattern {
				if i%2 == 1 {
					time.Sleep(d)
				} else if err := noteVibrate(d); err != nil {
					return
				}
			}
		}()
	}
	if a.set.Sounds && a.snap.AudioOn && root == "" {
		go exec.Command("gf3-audio", "beep").Run()
	}
	if a.lidClosed && a.lid != nil && a.set.LidLit {
		a.lid.Wake(a, time.Duration(a.set.LidOnS)*time.Second)
	}
	a.dirty = true
}

// onSnapshot compares consecutive snapshots and raises notifications for the interesting edges.
func (a *App) onSnapshot(old, s Snapshot) {
	if old.At.IsZero() {
		return
	}
	if old.BattPct >= 0 && s.BattPct >= 0 && old.Charging != s.Charging {
		if s.Charging {
			a.Notify("charging "+battStr(s), noteGood)
		} else {
			a.Notify("charger removed "+battStr(s), noteInfo)
		}
	}
	if !s.Charging && s.BattPct >= 0 && old.BattPct > 15 && s.BattPct <= 15 {
		a.Notify("battery low "+battStr(s), noteWarn)
	}
	was := map[string]string{}
	for _, d := range old.Bt.Devs {
		if d.Connected {
			was[d.Addr] = d.label()
		}
	}
	for _, d := range s.Bt.Devs {
		if d.Connected {
			if _, ok := was[d.Addr]; !ok {
				a.Notify("bt: "+d.label()+" connected", noteGood)
			}
			delete(was, d.Addr)
		}
	}
	for _, name := range was {
		a.Notify("bt: "+name+" disconnected", noteInfo)
	}
	if old.AudioOn && s.AudioOn && old.Jack != s.Jack {
		word := "headphones out"
		if s.Jack {
			word = "headphones in"
		}
		a.Exec("gf3-audio reroute", func(r *RunResult) { a.Refresh() })
		a.Notify(word, noteInfo)
	}
}

// ---------- toasts + volume keys ----------

const (
	keyVolDown = 114
	keyVolUp   = 115
)

func (a *App) Toast(text string) {
	a.toast, a.toastUntil = text, a.now().Add(1500*time.Millisecond)
	a.dirty = true
}

func (a *App) drawToast(c *Canvas) {
	if a.toast == "" || !a.now().Before(a.toastUntil) {
		a.toast = ""
		return
	}
	c.InvRow(c.Rows()-2, fit(" "+a.toast, c.Cols()))
}

// SideKeyCode: volume keys change the onboard volume while the phone is open and audio is on;
// with the lid closed any side key re-lights the lid panel (SideKey).
func (a *App) SideKeyCode(code int) {
	if a.lidClosed || (code != keyVolUp && code != keyVolDown) {
		a.SideKey()
		return
	}
	a.lastKey = a.now()
	if a.blanked {
		a.setBlank(false)
		return
	}
	if !a.snap.AudioOn {
		a.Toast("audio off · Apps › Sound")
		return
	}
	v := a.snap.Volume + 10
	if code == keyVolDown {
		v = a.snap.Volume - 10
	}
	v = max(0, min(100, v))
	a.snap.Volume = v
	a.Toast("volume " + itoa(v) + "%  " + strings.Repeat("■", v/10) + strings.Repeat("·", 10-v/10))
	a.Exec("gf3-audio volume "+itoa(v), nil)
}
