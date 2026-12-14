package shell

import (
	"strings"
	"time"
	"unicode/utf8"

	"gf3t9/t9"
)

// Raw SN7326 pad codes (kernel/qcom-msm8909-alcatel-gflip3.dts keymap) + the pwrkey (KEY_BACKSPACE).
const (
	kBackspace = 14
	kSoftL     = 139 // left soft key: the pad sends KEY_MENU (verified with Key test)
	kSoftR     = 158 // right soft key: the pad sends KEY_BACK
	kKeyA      = 30  // pad 0x1e / 0x30: KaiOS codes the gf3-t9 config calls soft keys; physical key unknown
	kKeyB      = 48
	kUp        = 103
	kLeft      = 105
	kRight     = 106
	kDown      = 108
	kCamera    = 212
	kSend      = 231
	kOK        = 352
	kStar      = 0x20A
	kPound     = 0x20B
)

// digitOf returns '0'..'9' for KEY_1..KEY_0, else 0.
func digitOf(code int) byte {
	if d, ok := t9.DigitCodes[code]; ok {
		return d[0]
	}
	return 0
}

// Key is one key event: Val 1 down, 2 autorepeat, 0 up.
type Key struct {
	Code int
	Val  int32
}

func (k Key) press() bool { return k.Val == 1 || k.Val == 2 }

// isBack: keys that leave a screen (left soft key = "Back" on every screen, END).
func isBack(code int) bool {
	return code == kSoftL || code == kBackspace
}

// t9Code maps physical keys onto the codes the T9 engine's role table expects (written for gf3-t9):
// soft keys → 30/48 (roles F1/F2), END → KEY_BACK (backspace, repeats while held).
func t9Code(code int) int {
	if code == kSoftL {
		return kKeyA // F1 = Back on gf3-shell text lines (gf3-t9 keeps MENU = ESC)
	}
	return t9.FromPad(code)
}

// Screen is one page of the UI stack.
type Screen interface {
	Draw(a *App, c *Canvas)
	Key(a *App, k Key)
}

// Opener screens get Open when pushed (and when returned to with Resume).
type Opener interface{ Open(a *App) }
type Resumer interface{ Resume(a *App) }

// Closer screens get Close when they leave the stack (stop background work).
type Closer interface{ Close(a *App) }

// Editor screens expose the active T9 line so the main loop can run its commit timer.
type Editor interface{ Line() *LineEdit }

// header draws the inverse title bar " Title ...  HH:MM ".
func header(a *App, c *Canvas, title string) {
	c.InvRow(0, lr(" "+title, a.now().Format("15:04"), c.Cols()))
}

// ---------- LineEdit: one line of T9 text entry ----------

type LineEdit struct {
	buf   []rune
	cur   int
	eng   *t9.Engine
	onKey func(code int) // non-text keys after the T9 role map (ENTER, TAB, ESC, F1, F2, UP, DOWN, ...)
}

func NewLineEdit(a *App, mode string, onKey func(code int)) *LineEdit {
	l := &LineEdit{onKey: onKey}
	cfg := *a.t9cfg
	if mode != "" {
		cfg.StartMode = mode
	}
	// gf3-shell's own soft-key meaning on text lines, whatever the console roles say (48 is CTRL-C there).
	cfg.Roles = map[string]string{}
	for k, v := range a.t9cfg.Roles {
		cfg.Roles[k] = v
	}
	cfg.Roles["30"], cfg.Roles["48"] = "F1", "F2"
	l.eng = t9.NewEngine(&cfg, l.sink)
	return l
}

func (l *LineEdit) sink(act t9.Action) {
	switch act.Kind {
	case "char":
		l.buf = append(l.buf[:l.cur], append([]rune{act.Char}, l.buf[l.cur:]...)...)
		l.cur++
	case "bksp":
		if l.cur > 0 {
			l.buf = append(l.buf[:l.cur-1], l.buf[l.cur:]...)
			l.cur--
		} else if len(l.buf) == 0 && l.onKey != nil {
			l.onKey(kBackspace) // BACK on an empty line
		}
	case "key":
		switch {
		case act.Code == t9.K["LEFT"] && l.cur > 0:
			l.cur--
		case act.Code == t9.K["RIGHT"] && l.cur < len(l.buf):
			l.cur++
		default:
			if l.onKey != nil {
				l.onKey(act.Code)
			}
		}
	}
}

func (l *LineEdit) Feed(a *App, k Key) {
	t := a.ms()
	k.Code = t9Code(k.Code)
	switch k.Val {
	case 1:
		l.eng.KeyDown(k.Code, t)
	case 2:
		l.eng.KeyRepeat(k.Code, t)
	case 0:
		l.eng.KeyUp(k.Code, t)
	}
}

func (l *LineEdit) Text() string { return string(l.buf) }
func (l *LineEdit) Set(s string) {
	l.buf = []rune(s)
	l.cur = len(l.buf)
	l.eng.Reset()
}
func (l *LineEdit) Status() string { return l.eng.Status() }
func (l *LineEdit) Pending() bool  { return l.eng.Pending != nil }

// Deadline in App ms for the pending-char commit.
func (l *LineEdit) Deadline() (float64, bool) { return l.eng.Deadline() }
func (l *LineEdit) Tick(a *App)               { l.eng.Tick(a.ms()) }

// Draw renders "› text_" into n columns at (col,row), scrolling so the cursor stays visible; the pending
// multi-tap letter is shown amber + underlined like the mockup's `.cur`.
func (l *LineEdit) Draw(c *Canvas, x0, y, n int, prompt string) {
	x := c.Text(x0, y, prompt, ColWarn, -1)
	room := n - utf8.RuneCountInString(prompt) - 1
	start := 0
	if l.cur > room {
		start = l.cur - room
	}
	for i := start; i <= len(l.buf) && x < x0+n*CellW; i++ {
		if i == len(l.buf) {
			c.Text(x, y, "_", ColHL, -1)
			break
		}
		fg, bg := ColFg, -1
		if l.Pending() && i == l.cur-1 {
			fg, bg = ColBg, int(ColWarn)
		}
		c.Char(x, y, l.buf[i], fg, bg)
		if bg >= 0 {
			c.Fill(x, y+CellH-2, CellW, 1, ColBg)
		}
		x += CellW
	}
}

// ---------- List: numbered rows with glyphs (Apps, Settings, Run, Files, Notes) ----------

type Item struct {
	Num    string // "1".."9","0" or ""
	Name   string
	Glyph  string // key into mockGlyphs; "" = no glyph column
	Val    string
	ValCol uint16
	Desc   string // dim line under the list when selected
	Open   func(a *App)
}

const itemH = 23 // .d-item height 1.44rem at 16 px/rem

type List struct {
	Title    string
	Items    func(a *App) []Item
	Soft     [3]string
	Hint     string // dim row under the list ("" = selected item's Desc)
	Findable bool
	OnF2     func(a *App, l *List) // F2 when not findable
	OnKey    func(a *App, l *List, k Key) bool
	Sel, Top int
	find     *LineEdit
	finding  bool
	cached   []Item
}

func (l *List) items(a *App) []Item {
	all := l.Items(a)
	if !l.finding || l.find == nil || l.find.Text() == "" {
		return all
	}
	q := strings.ToLower(l.find.Text())
	var out []Item
	for _, it := range all {
		if strings.Contains(strings.ToLower(it.Name), q) {
			out = append(out, it)
		}
	}
	return out
}

func (l *List) Line() *LineEdit {
	if l.finding {
		return l.find
	}
	return nil
}

// visible rows between the header and the hint/soft rows.
func (l *List) capacity(c *Canvas) int {
	avail := c.H - CellH /*header*/ - 2 - CellH /*hint*/ - 5 - CellH /*soft*/
	return avail / itemH
}

func (l *List) Draw(a *App, c *Canvas) {
	header(a, c, l.Title)
	its := l.items(a)
	l.cached = its
	if l.Sel >= len(its) {
		l.Sel = max(0, len(its)-1)
	}
	capn := l.capacity(c)
	if l.Sel < l.Top {
		l.Top = l.Sel
	}
	if l.Sel >= l.Top+capn {
		l.Top = l.Sel - capn + 1
	}
	y := CellH + 2
	for i := l.Top; i < len(its) && i < l.Top+capn; i++ {
		drawItem(c, y, its[i], i == l.Sel)
		y += itemH
	}
	hy := y + 5
	switch {
	case l.finding:
		st := l.find.Status()
		c.Text(0, hy, " find", ColDim, -1)
		l.find.Draw(c, 6*CellW, hy, c.Cols()-7-len([]rune(st)), "")
		c.Text(c.W-len([]rune(st))*CellW-CellW, hy, st, ColWarn, -1)
	case l.Hint != "":
		c.Text(0, hy, fit(l.Hint, c.Cols()), ColDim, -1)
	case len(its) > 0 && its[l.Sel].Desc != "":
		c.Text(0, hy, fit(" "+its[l.Sel].Desc, c.Cols()), ColDim, -1)
	}
	soft := l.Soft
	if l.finding {
		soft = [3]string{"Done", "Open", ""}
	}
	c.InvRow(c.Rows()-1, softBar(soft[0], soft[1], soft[2], c.Cols()))
}

func drawItem(c *Canvas, y int, it Item, sel bool) {
	fg, numCol, valCol := ColFg, ColWarn, it.ValCol
	if valCol == 0 {
		valCol = ColDim
	}
	if sel {
		c.Fill(0, y, c.W, itemH, ColWarn)
		fg, numCol, valCol = ColBg, ColBg, ColBg
	}
	ty := y + (itemH-CellH)/2
	x := 6
	if it.Num != "" {
		c.Text(x, ty, it.Num, numCol, -1)
	}
	x += CellW + 8
	if it.Glyph != "" {
		c.Glyph(x, y+(itemH-10)/2, it.Glyph, fg)
		x += 10 + 8
	}
	valW := utf8.RuneCountInString(it.Val) * CellW
	nameRoom := (c.W - 6 - valW - CellW - x) / CellW
	c.Text(x, ty, fit(it.Name, max(0, nameRoom)), fg, -1)
	if it.Val != "" {
		c.Text(c.W-6-valW, ty, it.Val, valCol, -1)
	}
}

func (l *List) Key(a *App, k Key) {
	if l.finding {
		l.find.Feed(a, k)
		return
	}
	if !k.press() {
		return
	}
	if l.OnKey != nil && l.OnKey(a, l, k) {
		return
	}
	its := l.cached
	n := len(its)
	switch {
	case k.Code == kUp && n > 0:
		l.Sel = (l.Sel - 1 + n) % n
	case k.Code == kDown && n > 0:
		l.Sel = (l.Sel + 1) % n
	case k.Code == kOK && n > 0 && k.Val == 1:
		l.open(a, l.Sel)
	case k.Code == kPound && l.Findable, k.Code == kSoftR && l.Findable:
		l.startFind(a)
	case k.Code == kSoftR && l.OnF2 != nil && k.Val == 1:
		l.OnF2(a, l)
	case isBack(k.Code) && k.Val == 1:
		a.Pop()
	case digitOf(k.Code) != 0 && k.Val == 1:
		d := string(digitOf(k.Code))
		for i, it := range its {
			if it.Num == d {
				l.Sel = i
				l.open(a, i)
				return
			}
		}
	}
}

func (l *List) open(a *App, i int) {
	if i < len(l.cached) && l.cached[i].Open != nil {
		l.cached[i].Open(a)
	}
}

func (l *List) startFind(a *App) {
	l.finding = true
	l.find = NewLineEdit(a, "abc", func(code int) {
		switch code {
		case t9.K["ESC"], t9.K["F1"], kBackspace:
			l.finding = false
		case t9.K["ENTER"]:
			l.finding = false
			l.open(a, l.Sel)
		case t9.K["UP"]:
			if n := len(l.cached); n > 0 {
				l.Sel = (l.Sel - 1 + n) % n
			}
		case t9.K["DOWN"]:
			if n := len(l.cached); n > 0 {
				l.Sel = (l.Sel + 1) % n
			}
		}
	})
	l.Sel, l.Top = 0, 0
}

// ---------- Page: subsystem readout + quick actions (Settings › USB share and friends) ----------

type KV struct {
	K, V string
	C    uint16 // value color (0 = fg)
}

type Act struct {
	Label   string
	Note    []string     // consequence lines shown under the selected action (amber)
	Cmd     string       // shell command; shown as "runs: ..."
	Pager   bool         // show the output full-screen
	Confirm bool         // needs OK twice
	Fn      func(a *App) // instead of Cmd
}

type Page struct {
	Name    string
	State   func(a *App) string // " · off" suffix in the title
	Read    func(a *App) []KV   // runs off the UI goroutine
	Actions func(a *App) []Act
	kv      []KV
	loading bool
	sel     int
	confirm int
	result  string
	resCol  uint16
	busy    bool
}

func (p *Page) Open(a *App) {
	p.confirm = -1
	p.refresh(a)
}

func (p *Page) Resume(a *App) { p.refresh(a) }

func (p *Page) refresh(a *App) {
	if p.Read == nil {
		return
	}
	p.loading = true
	a.Async(func() func() {
		kv := p.Read(a)
		return func() { p.kv, p.loading = kv, false }
	})
}

func (p *Page) Draw(a *App, c *Canvas) {
	title := p.Name
	if p.State != nil {
		if s := p.State(a); s != "" {
			title += " · " + s
		}
	}
	header(a, c, title)
	n := c.Cols()
	row := 2
	acts := p.Actions(a)
	// rows needed below the readout: rule + actions + notes of the selected one + blank + runs + soft
	need := 1 + len(acts) + 3
	if p.sel < len(acts) {
		need += len(acts[p.sel].Note)
	}
	maxKV := c.Rows() - 2 - need - 1
	if p.loading && len(p.kv) == 0 {
		c.At(0, row, " reading…", ColDim)
		row++
	}
	for i, kv := range p.kv {
		if i >= maxKV {
			break
		}
		x := c.Text(0, row*CellH, " "+fit(kv.K, 8)+" ", ColDim, -1)
		col := kv.C
		if col == 0 {
			col = ColFg
		}
		c.Text(x, row*CellH, fit(kv.V, n-10), col, -1)
		row++
	}
	row++
	if len(acts) > 0 {
		c.At(0, row, rule("actions", n-1), ColDim)
		row++
	}
	for i, ac := range acts {
		label := ac.Label
		if i == p.confirm {
			label = "OK again: " + ac.Label
		}
		if i == p.sel {
			c.Fill(0, row*CellH, c.W, CellH, ColWarn)
			c.Text(0, row*CellH, fit(" "+itoa(i+1)+"  "+label, n), ColBg, -1)
			row++
			for _, note := range ac.Note {
				c.At(0, row, fit("    "+note, n), ColWarn)
				row++
			}
		} else {
			c.At(1, row, itoa(i+1), ColWarn)
			c.At(4, row, fit(label, n-4), ColFg)
			row++
		}
	}
	row++
	switch {
	case p.busy:
		c.At(0, row, " running…", ColWarn)
	case p.result != "":
		c.At(0, row, fit(" "+p.result, n), p.resCol)
	case p.sel < len(acts) && acts[p.sel].Cmd != "":
		c.At(0, row, fit(" runs: "+acts[p.sel].Cmd, n), ColDim)
	}
	c.InvRow(c.Rows()-1, softBar("Back", "Do", "", n))
}

func (p *Page) Key(a *App, k Key) {
	if !k.press() {
		return
	}
	acts := p.Actions(a)
	prevConfirm := p.confirm
	p.confirm = -1
	switch {
	case k.Code == kUp && len(acts) > 0:
		p.sel = (p.sel - 1 + len(acts)) % len(acts)
		p.result = ""
	case k.Code == kDown && len(acts) > 0:
		p.sel = (p.sel + 1) % len(acts)
		p.result = ""
	case k.Code == kOK && k.Val == 1 && p.sel < len(acts):
		p.do(a, acts, p.sel, prevConfirm)
	case isBack(k.Code) && k.Val == 1:
		a.Pop()
	case digitOf(k.Code) >= '1' && k.Val == 1:
		i := int(digitOf(k.Code) - '1')
		if i < len(acts) {
			p.sel = i
			p.do(a, acts, i, prevConfirm)
		}
	}
}

func (p *Page) do(a *App, acts []Act, i, prevConfirm int) {
	ac := acts[i]
	if p.busy {
		return
	}
	if ac.Confirm && prevConfirm != i {
		p.confirm = i
		return
	}
	if ac.Fn != nil {
		ac.Fn(a)
		p.refresh(a)
		return
	}
	p.busy, p.result = true, ""
	a.Exec(ac.Cmd, func(r *RunResult) {
		p.busy = false
		if ac.Pager {
			a.Push(NewPager(ac.Label, r.Out))
		}
		p.result = "exit " + itoa(r.Exit) + " · " + firstLine(r.Out)
		p.resCol = ColOK
		if r.Exit != 0 {
			p.resCol = ColAlert
		}
		p.refresh(a)
	})
}

// ---------- Pager: full-screen text (long output, logs, files) ----------

type Pager struct {
	Title string
	lines []string
	top   int
}

func NewPager(title, text string) *Pager {
	return &Pager{Title: title, lines: wrap(text, 30)}
}

func wrap(text string, n int) []string {
	var out []string
	for _, l := range strings.Split(strings.TrimRight(text, "\n"), "\n") {
		l = strings.ReplaceAll(l, "\t", "    ")
		r := []rune(l)
		for len(r) > n {
			out = append(out, string(r[:n]))
			r = r[n:]
		}
		out = append(out, string(r))
	}
	return out
}

func (p *Pager) Draw(a *App, c *Canvas) {
	header(a, c, p.Title)
	h := c.Rows() - 2
	for i := 0; i < h && p.top+i < len(p.lines); i++ {
		c.At(0, 1+i, p.lines[p.top+i], ColFg)
	}
	pos := ""
	if len(p.lines) > h {
		pos = itoa(min(p.top+h, len(p.lines))) + "/" + itoa(len(p.lines))
	}
	c.InvRow(c.Rows()-1, softBar("Back", pos, "", c.Cols()))
}

func (p *Pager) Key(a *App, k Key) {
	if !k.press() {
		return
	}
	h := 18
	maxTop := max(0, len(p.lines)-h)
	switch k.Code {
	case kUp:
		p.top--
	case kDown:
		p.top++
	case kLeft, kStar:
		p.top -= h
	case kRight, kPound, kSend:
		p.top += h
	default:
		if k.Val == 1 && (isBack(k.Code) || k.Code == kOK) {
			a.Pop()
		}
	}
	p.top = max(0, min(p.top, maxTop))
}

func itoa(i int) string {
	if i < 0 {
		return "-" + itoa(-i)
	}
	if i < 10 {
		return string(rune('0' + i))
	}
	return itoa(i/10) + string(rune('0'+i%10))
}

// ago formats a past time like the mockups ("14:05").
func clock(t time.Time) string { return t.Format("15:04") }
