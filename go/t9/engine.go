// Package t9: gf3-t9 multi-tap engine (pure; injectable clock). Port of the round-15 Python T9Engine.
package t9

import (
	"strconv"
	"strings"
	"unicode"
)

// Linux keycodes used by the engine (same names as the Python K table).
var K = map[string]int{"ESC": 1, "BACKSPACE": 14, "TAB": 15, "ENTER": 28, "LEFTSHIFT": 42, "SPACE": 57,
	"UP": 103, "LEFT": 105, "RIGHT": 106, "DOWN": 108, "F1": 59, "F2": 60, "MENU": 139, "BACK": 158,
	"SEND": 231, "OK": 352, "CAMERA": 212, "NUMERIC_STAR": 0x20A, "NUMERIC_POUND": 0x20B}

// kNames keeps the Python dict insertion order for code->name lookups.
var kNames = []string{"ESC", "BACKSPACE", "TAB", "ENTER", "LEFTSHIFT", "SPACE", "UP", "LEFT", "RIGHT", "DOWN",
	"F1", "F2", "MENU", "BACK", "SEND", "OK", "CAMERA", "NUMERIC_STAR", "NUMERIC_POUND"}

// FromPad maps physical Go Flip 3 key codes onto the codes the engine's tables expect.
// The pad's right soft key sends KEY_BACK, which the engine would treat as backspace; it becomes 48
// (role CTRL-C in gf3-t9, F2 on gf3-shell text lines).
// END (pwrkey, KEY_BACKSPACE) becomes KEY_BACK, i.e. backspace (repeats while held) — the stock behaviour.
// The left soft key (KEY_MENU) is left alone (role ESC in gf3-t9; gf3-shell maps it itself).
func FromPad(code int) int {
	switch code {
	case 158: // right soft key (KEY_BACK)
		return 48
	case 14: // END / power key (KEY_BACKSPACE)
		return 158
	}
	return code
}

// DigitCodes: KEY_1..KEY_0 -> digit string.
var DigitCodes = map[int]string{2: "1", 3: "2", 4: "3", 5: "4", 6: "5", 7: "6", 8: "7", 9: "8", 10: "9", 11: "0"}

func KeyName(code int) string {
	for _, n := range kNames {
		if K[n] == code {
			return n
		}
	}
	return ""
}

// Action is one output event: Kind "char" (Char), "bksp", "key" (Code), or "ctrl" (Ctrl+Char, from a
// "CTRL-x" role).
type Action struct {
	Kind string
	Char rune
	Code int
}

type pending struct {
	code    int
	idx     int
	chars   []rune
	t       float64
	letters bool
}

// Engine is the multi-tap state machine.
type Engine struct {
	cfg     *Config
	sink    func(Action)
	Mode    string
	Pending *pending
	downT   map[int]float64
}

func NewEngine(cfg *Config, sink func(Action)) *Engine {
	return &Engine{cfg: cfg, sink: sink, Mode: cfg.StartMode, downT: map[int]float64{}}
}

func (e *Engine) typeChar(c rune) { e.sink(Action{Kind: "char", Char: c}) }
func (e *Engine) bksp()           { e.sink(Action{Kind: "bksp"}) }

func (e *Engine) applyCase(c rune) rune {
	if !unicode.IsLetter(c) {
		return c
	}
	if e.Mode == "Abc" || e.Mode == "ABC" {
		return unicode.ToUpper(c)
	}
	return unicode.ToLower(c)
}

func (e *Engine) commit() {
	if e.Pending == nil {
		return
	}
	wasLetter := e.Pending.letters
	e.Pending = nil
	if wasLetter && e.Mode == "Abc" {
		e.Mode = "abc"
	}
}

// group returns kind ("digit"|"letters"|"cycle") and chars, ok=false if the key is not a text key.
func (e *Engine) group(code int) (string, []rune, bool) {
	if d, isDigit := DigitCodes[code]; isDigit {
		if e.Mode == "123" {
			return "digit", []rune(d), true
		}
		if s, ok := e.cfg.Letters[d]; ok {
			return "letters", []rune(s), true
		}
		if d == "1" {
			return "cycle", []rune(e.cfg.One), true
		}
		if d == "0" {
			return "cycle", []rune(e.cfg.Zero), true
		}
	}
	if code == K["NUMERIC_STAR"] {
		if e.Mode == "123" {
			return "digit", []rune("*"), true
		}
		return "cycle", []rune(e.cfg.Star), true
	}
	return "", nil, false
}

func (e *Engine) KeyDown(code int, t float64) {
	e.downT[code] = t
	e.Tick(t)
	if code == K["NUMERIC_POUND"] {
		e.commit()
		m := e.cfg.Modes
		i := indexOf(m, e.Mode)
		e.Mode = m[(i+1)%len(m)]
		return
	}
	if code == K["BACK"] {
		if e.Pending != nil {
			e.bksp()
			e.Pending = nil
		} else {
			e.bksp()
		}
		return
	}
	kind, chars, ok := e.group(code)
	if !ok {
		e.commit()
		role := ""
		if n := KeyName(code); n != "" {
			role = e.cfg.Roles[n]
		}
		if role == "" {
			role = e.cfg.Roles[strconv.Itoa(code)]
		}
		if c, ok := strings.CutPrefix(role, "CTRL-"); ok && len(c) == 1 { // e.g. "CTRL-C": a Ctrl chord
			e.sink(Action{Kind: "ctrl", Char: unicode.ToLower(rune(c[0]))})
			return
		}
		out := code
		if role != "" {
			if v, ok := K[role]; ok {
				out = v
			}
		}
		e.sink(Action{Kind: "key", Code: out})
		return
	}
	if kind == "digit" {
		e.commit()
		e.typeChar(chars[0])
		return
	}
	p := e.Pending
	if p != nil && p.code == code && t-p.t < float64(e.cfg.TimeoutMS) {
		p.idx = (p.idx + 1) % len(chars)
		p.t = t
		e.bksp()
		e.typeChar(e.applyCase(chars[p.idx]))
		return
	}
	e.commit()
	e.Pending = &pending{code: code, idx: 0, chars: chars, t: t, letters: kind == "letters"}
	e.typeChar(e.applyCase(chars[0]))
}

func (e *Engine) KeyRepeat(code int, t float64) {
	if code == K["BACK"] && e.Pending == nil {
		e.bksp()
	}
}

func (e *Engine) KeyUp(code int, t float64) {
	t0, ok := e.downT[code]
	if !ok {
		t0 = t
	}
	delete(e.downT, code)
	if d, isDigit := DigitCodes[code]; isDigit && e.Mode != "123" && t-t0 >= float64(e.cfg.HoldMS) {
		if e.Pending != nil && e.Pending.code == code {
			e.bksp()
			e.Pending = nil
		}
		e.typeChar([]rune(d)[0])
	}
}

// Deadline returns the clock time at which the pending character commits (ok=false when nothing is pending).
func (e *Engine) Deadline() (float64, bool) {
	if e.Pending == nil {
		return 0, false
	}
	return e.Pending.t + float64(e.cfg.TimeoutMS), true
}

// SetMode switches the text mode (committing any pending character); unknown modes are ignored.
func (e *Engine) SetMode(m string) {
	for _, x := range e.cfg.Modes {
		if x == m {
			e.commit()
			e.Mode = m
			return
		}
	}
}

// Reset drops any pending character and held-key state without emitting anything.
func (e *Engine) Reset() {
	e.Pending = nil
	e.downT = map[int]float64{}
}

func (e *Engine) Tick(t float64) {
	if e.Pending != nil && t-e.Pending.t >= float64(e.cfg.TimeoutMS) {
		e.commit()
	}
}

// Status renders e.g. "[abc] [p] q r s" (identical to the Python status()).
func (e *Engine) Status() string {
	sel := ""
	if p := e.Pending; p != nil {
		parts := make([]string, len(p.chars))
		for i, c := range p.chars {
			s := strings.ReplaceAll(string(e.applyCase(c)), " ", "_")
			if i == p.idx {
				s = "[" + s + "]"
			}
			parts[i] = s
		}
		sel = strings.Join(parts, " ")
	}
	return "[" + e.Mode + "] " + sel
}

func indexOf(s []string, v string) int {
	for i, x := range s {
		if x == v {
			return i
		}
	}
	return 0
}
