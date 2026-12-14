// gf3-t9: multi-tap (T9-style) text entry for the Alcatel Go Flip 3 keypad (Go port of the round-15 daemon).
//
// Reads the SN7326 keypad (raw evdev, grabbed), runs the multi-tap engine and types on a uinput virtual
// keyboard. Behaviour, config (/etc/gf3-t9.json), status bar and raw log format are identical to round 15.
package main

import (
	"bufio"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"gf3t9/internal/dev"
	"gf3t9/t9"
)

// StatusBar draws "T9 [mode] pending" on the first line of a tty (save/restore cursor).
type StatusBar struct{ tty, last string }

func (b *StatusBar) Show(s string) {
	if b.tty == "" || s == b.last {
		return
	}
	b.last = s
	r := []rune("T9 " + s)
	if len(r) > 38 {
		r = r[:38]
	}
	f, err := os.OpenFile(b.tty, os.O_WRONLY, 0)
	if err != nil {
		return
	}
	fmt.Fprintf(f, "\0337\033[1;1H\033[7m %-38s\033[0m\0338", string(r))
	f.Close()
}

func pyBool(b bool) string {
	if b {
		return "True"
	}
	return "False"
}

func run(cfg *t9.Config, inputPath string, grab bool, kbdName, pwrName string) error {
	fd, err := dev.OpenInput(inputPath, grab)
	if err != nil {
		return fmt.Errorf("open %s (grab=%v): %w", inputPath, grab, err)
	}
	kb, err := NewKeyboard(kbdName)
	if err != nil {
		return err
	}
	defer kb.Close()
	eng := t9.NewEngine(cfg, kb.Sink)
	bar := &StatusBar{tty: cfg.StatusTTY}
	var raw *os.File
	if cfg.RawLog != "" {
		os.MkdirAll(filepath.Dir(cfg.RawLog), 0755)
		if raw, err = os.OpenFile(cfg.RawLog, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0644); err != nil {
			raw = nil
		}
	}
	bar.Show(eng.Status())
	fmt.Fprintf(os.Stderr, "gf3-t9: reading %s (grab=%s), mode %s\n", inputPath, pyBool(grab), eng.Mode)

	// One reader goroutine turns blocking evdev reads into a channel; everything else is this select loop.
	batches := dev.ReadEvents(fd)
	// END (pwrkey) goes through the engine too, so it deletes a pending multi-tap letter correctly.
	// Grabbed so the VT does not also see its KEY_BACKSPACE; long-press power-off is PMIC hardware.
	var pwr <-chan []dev.Event
	if pwrName != "" {
		if p := dev.FindByName(pwrName); p != "" {
			if pfd, err := dev.OpenInput(p, grab); err == nil {
				pwr = dev.ReadEvents(pfd)
				fmt.Fprintf(os.Stderr, "gf3-t9: END key from %s\n", p)
			}
		}
	}
	t0 := time.Now()
	now := func() float64 { return float64(time.Since(t0).Nanoseconds()) / 1e6 }
	timer := time.NewTimer(time.Hour)
	timer.Stop()
	arm := func() { // commit deadline timer: armed only while a character is pending (no idle wakeups)
		timer.Stop()
		if dl, ok := eng.Deadline(); ok {
			d := time.Duration((dl - now()) * float64(time.Millisecond))
			if d < 0 {
				d = 0
			}
			timer.Reset(d)
		}
	}
	scan := -1
	handle := func(evs []dev.Event) {
		t := now()
		for _, ev := range evs {
			if ev.Type == dev.EvMsc && ev.Code == dev.MscScan {
				scan = int(ev.Value)
				continue
			}
			if ev.Type != dev.EvKey {
				continue
			}
			if raw != nil {
				sc := "-"
				if scan >= 0 {
					sc = fmt.Sprintf("0x%02x", scan)
				}
				fmt.Fprintf(raw, "%.3f code=%d(%s) value=%d scan=%s text_mode=%s\n",
					float64(time.Now().UnixNano())/1e9, ev.Code, t9.KeyName(int(ev.Code)), ev.Value, sc, eng.Mode)
			}
			switch ev.Value {
			case 1:
				eng.KeyDown(t9.FromPad(int(ev.Code)), t)
			case 0:
				eng.KeyUp(t9.FromPad(int(ev.Code)), t)
			case 2:
				eng.KeyRepeat(t9.FromPad(int(ev.Code)), t)
			}
		}
		bar.Show(eng.Status())
		arm()
	}
	for {
		select {
		case evs, ok := <-pwr:
			if !ok {
				pwr = nil
				continue
			}
			handle(evs)
		case evs, ok := <-batches:
			if !ok {
				return fmt.Errorf("input device closed")
			}
			handle(evs)
		case <-timer.C:
			eng.Tick(now())
			bar.Show(eng.Status())
			arm()
		}
	}
}

// testMode: fake clock driven from stdin. Lines: "d CODE T" | "u CODE T" | "r CODE T" | "t T" | "s" | "m" | "p".
// Output: one line per action ("char <rune>", "bksp", "key <code>"), "status <..>", "mode <..>", "pending yes|no".
func testMode(cfg *t9.Config) {
	w := bufio.NewWriter(os.Stdout)
	defer w.Flush()
	eng := t9.NewEngine(cfg, func(a t9.Action) {
		switch a.Kind {
		case "char":
			fmt.Fprintf(w, "char %d\n", a.Char)
		case "bksp":
			fmt.Fprintln(w, "bksp")
		case "key":
			fmt.Fprintf(w, "key %d\n", a.Code)
		}
	})
	sc := bufio.NewScanner(os.Stdin)
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) == 0 {
			continue
		}
		num := func(i int) float64 { v, _ := strconv.ParseFloat(f[i], 64); return v }
		switch f[0] {
		case "d":
			eng.KeyDown(int(num(1)), num(2))
		case "u":
			eng.KeyUp(int(num(1)), num(2))
		case "r":
			eng.KeyRepeat(int(num(1)), num(2))
		case "t":
			eng.Tick(num(1))
		case "s":
			fmt.Fprintf(w, "status %s\n", eng.Status())
		case "m":
			fmt.Fprintf(w, "mode %s\n", eng.Mode)
		case "p":
			if eng.Pending != nil {
				fmt.Fprintln(w, "pending yes")
			} else {
				fmt.Fprintln(w, "pending no")
			}
		}
		w.Flush()
	}
}

func t9Main() {
	config := flag.String("config", "/etc/gf3-t9.json", "config file")
	input := flag.String("input", "", "evdev path (default from config)")
	inputName := flag.String("input-name", "", "pick the input device by name instead")
	noGrab := flag.Bool("no-grab", false, "do not EVIOCGRAB the input")
	noStatus := flag.Bool("no-status", false, "no status bar")
	noRaw := flag.Bool("no-raw-log", false, "no raw event mirror")
	kbdName := flag.String("kbd-name", "gf3-t9 virtual keyboard", "uinput device name")
	pwrName := flag.String("pwrkey", "pm8941_pwrkey", "power/END key input name (backspace), \"\" to skip")
	test := flag.Bool("test", false, "engine test mode (stdin script, fake clock)")
	flag.Parse()
	cfg, err := t9.LoadConfig(*config)
	if err != nil {
		fmt.Fprintln(os.Stderr, "gf3-t9:", err)
		os.Exit(1)
	}
	if *test {
		testMode(cfg)
		return
	}
	if *noStatus {
		cfg.StatusTTY = ""
	}
	if *noRaw {
		cfg.RawLog = ""
	}
	path := *input
	if *inputName != "" {
		path = dev.FindByName(*inputName)
	} else if path == "" {
		path = cfg.Input
	}
	if path == "" {
		fmt.Fprintln(os.Stderr, "gf3-t9: input device not found")
		os.Exit(1)
	}
	if err := run(cfg, path, !*noGrab, *kbdName, *pwrName); err != nil {
		fmt.Fprintln(os.Stderr, "gf3-t9:", err)
		os.Exit(1)
	}
}
