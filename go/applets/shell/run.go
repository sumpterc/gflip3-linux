package shell

import (
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"gf3t9/t9"
)

// Run: saved commands, output pane, T9 command line (ui-mockups/d-run.html).
type Run struct {
	sel, top int
	onLine   bool
	line     *LineEdit
	out      *RunResult
	running  string
	cancel   func()
	delArmed int
	msg      string
}

const runVisible = 6

func NewRun(a *App) *Run {
	r := &Run{delArmed: -1}
	r.line = NewLineEdit(a, a.set.T9Mode, func(code int) { r.lineKey(a, code) })
	if len(a.saved) == 0 {
		r.onLine = true
	}
	r.out = a.last
	return r
}

func (r *Run) Line() *LineEdit {
	if r.onLine {
		return r.line
	}
	return nil
}

func (r *Run) Draw(a *App, c *Canvas) {
	header(a, c, "Run")
	n := c.Cols()
	if r.sel < r.top {
		r.top = r.sel
	}
	if r.sel >= r.top+runVisible {
		r.top = r.sel - runVisible + 1
	}
	y := CellH + 2
	for i := r.top; i < len(a.saved) && i < r.top+runVisible; i++ {
		num := ""
		if i < 9 {
			num = itoa(i + 1)
		}
		val := ""
		if a.last != nil && a.last.Cmd == a.saved[i] {
			val = clock(a.last.At)
		}
		name := a.saved[i]
		if i == r.delArmed {
			name, val = "* again: delete", ""
		}
		drawItem(c, y, Item{Num: num, Name: name, Val: val}, !r.onLine && i == r.sel)
		y += itemH
	}
	if len(a.saved) == 0 {
		c.Text(0, y+3, " no saved commands yet", ColDim, -1)
	}
	oy := CellH + 2 + runVisible*itemH + 2
	// output pane
	switch {
	case r.running != "":
		c.Text(0, oy, rule("out · running…", n), ColDim, -1)
		c.Text(0, oy+CellH, fit(" "+r.running, n), ColFg, -1)
		c.Text(0, oy+2*CellH, " END cancels", ColDim, -1)
	case r.msg != "":
		c.Text(0, oy, rule("", n), ColDim, -1)
		c.Text(0, oy+CellH, fit(" "+r.msg, n), ColWarn, -1)
	case r.out != nil:
		x := c.Text(0, oy, "── out · exit ", ColDim, -1)
		ec := ColOK
		if r.out.Exit != 0 {
			ec = ColAlert
		}
		x = c.Text(x, oy, itoa(r.out.Exit), ec, -1)
		rest := " · " + strconv.FormatFloat(r.out.Dur.Seconds(), 'f', 2, 64) + " s "
		c.Text(x, oy, fitRule(rest, n-(x/CellW)), ColDim, -1)
		lines := wrap(r.out.Out, n)
		maxL := (17*CellH - (oy + CellH)) / CellH
		for i := 0; i < maxL && i < len(lines); i++ {
			c.Text(0, oy+CellH*(1+i), lines[i], ColFg, -1)
		}
		if len(lines) > maxL {
			c.Text((n-9)*CellW, 16*CellH, "RIGHT: all", ColDim, -1)
		}
	}
	// command line
	st := r.line.Status()
	c.At(0, 17, rule("new · "+st, n), ColDim)
	if r.onLine {
		r.line.Draw(c, CellW, 18*CellH, n-1, "› ")
	} else {
		c.At(1, 18, "› ", ColDim)
		c.At(3, 18, fit(r.line.Text(), n-3), ColDim)
	}
	soft := [3]string{"Back", "Run", "Save"}
	if !r.onLine {
		soft[2] = "Edit"
	}
	c.InvRow(c.Rows()-1, softBar(soft[0], soft[1], soft[2], n))
}

// fitRule pads text with ─ to n columns.
func fitRule(s string, n int) string {
	for len([]rune(s)) < n {
		s += "─"
	}
	return fit(s, n)
}

func (r *Run) Key(a *App, k Key) {
	if r.onLine {
		if k.Val == 1 && k.Code == kBackspace && r.running != "" {
			r.cancel()
			return
		}
		r.line.Feed(a, k)
		return
	}
	if !k.press() {
		return
	}
	n := len(a.saved)
	armed := r.delArmed
	r.delArmed = -1
	r.msg = ""
	switch {
	case k.Code == kUp && n > 0:
		if r.sel > 0 {
			r.sel--
		} else {
			r.toLine(a)
		}
	case k.Code == kDown:
		if r.sel < n-1 {
			r.sel++
		} else {
			r.toLine(a)
		}
	case k.Code == kOK && n > 0 && k.Val == 1:
		r.exec(a, a.saved[r.sel])
	case k.Code == kRight && r.out != nil:
		a.Push(NewPager(r.out.Cmd, r.out.Out))
	case k.Code == kSoftR && k.Val == 1:
		if n > 0 {
			r.line.Set(a.saved[r.sel]) // edit a copy on the command line
		}
		r.toLine(a)
	case k.Code == kStar && n > 0 && k.Val == 1:
		if armed == r.sel {
			a.saved = append(a.saved[:r.sel], a.saved[r.sel+1:]...)
			a.saveSaved()
			r.sel = max(0, min(r.sel, len(a.saved)-1))
			r.msg = "deleted"
		} else {
			r.delArmed = r.sel
		}
	case k.Code == kBackspace && r.running != "" && k.Val == 1:
		r.cancel()
	case isBack(k.Code) && k.Val == 1:
		a.Pop()
	case digitOf(k.Code) != 0 && k.Val == 1:
		d := int(digitOf(k.Code) - '0')
		if d >= 1 && d <= n {
			r.sel = d - 1
			r.exec(a, a.saved[d-1])
		}
	}
}

func (r *Run) toLine(a *App) {
	r.onLine = true
	r.line.eng.SetMode(a.set.T9Mode)
}

// lineKey handles non-text keys from the command line (after t9Code + the T9 role map: OK=ENTER, SEND=TAB,
// soft keys=F1/F2).
func (r *Run) lineKey(a *App, code int) {
	switch code {
	case t9.K["ENTER"]:
		if cmd := strings.TrimSpace(r.line.Text()); cmd != "" {
			r.exec(a, cmd)
		}
	case t9.K["TAB"]:
		r.line.Set(complete(r.line.Text()))
	case t9.K["F2"]:
		cmd := strings.TrimSpace(r.line.Text())
		if cmd == "" {
			return
		}
		for _, s := range a.saved {
			if s == cmd {
				r.msg = "already saved"
				return
			}
		}
		a.saved = append(a.saved, cmd)
		a.saveSaved()
		r.msg = "saved as " + itoa(len(a.saved))
		r.line.Set("")
	case t9.K["UP"]:
		if len(a.saved) > 0 {
			r.onLine = false
			r.sel = len(a.saved) - 1
		}
	case t9.K["RIGHT"]:
		if r.out != nil {
			a.Push(NewPager(r.out.Cmd, r.out.Out))
		}
	case t9.K["ESC"], t9.K["F1"]:
		if r.running != "" {
			r.cancel()
			return
		}
		a.Pop()
	case kBackspace: // BACK on an empty line
		if len(a.saved) > 0 {
			r.onLine = false
		} else {
			a.Pop()
		}
	}
}

func (r *Run) exec(a *App, cmd string) {
	if r.running != "" {
		return
	}
	r.running = cmd
	r.msg = ""
	r.cancel = a.RunSaved(cmd, func(res *RunResult) {
		r.running = ""
		r.out = res
		a.Refresh()
	})
}

// complete does prefix completion: the first word against $PATH executables, later words against files.
func complete(line string) string {
	i := strings.LastIndexByte(line, ' ')
	word := line[i+1:]
	var cands []string
	if i < 0 {
		seen := map[string]bool{}
		for _, d := range filepath.SplitList(os.Getenv("PATH")) {
			ents, _ := os.ReadDir(d)
			for _, e := range ents {
				if strings.HasPrefix(e.Name(), word) && !seen[e.Name()] {
					seen[e.Name()] = true
					cands = append(cands, e.Name()+" ")
				}
			}
		}
	} else {
		dir, base := filepath.Split(word)
		d := dir
		if d == "" {
			d = "."
			if wd, err := os.Getwd(); err == nil {
				d = wd
			}
		}
		ents, _ := os.ReadDir(d)
		for _, e := range ents {
			if strings.HasPrefix(e.Name(), base) {
				suffix := " "
				if e.IsDir() {
					suffix = "/"
				}
				cands = append(cands, dir+e.Name()+suffix)
			}
		}
	}
	if len(cands) == 0 {
		return line
	}
	sort.Strings(cands)
	p := cands[0]
	for _, c := range cands[1:] {
		for !strings.HasPrefix(c, p) {
			p = p[:len(p)-1]
		}
	}
	if len(cands) > 1 {
		p = strings.TrimRight(p, " ")
	}
	if len(p) < len(word) {
		return line
	}
	return line[:i+1] + p
}

// ---------- Files ----------

func NewFiles(dir string) *List {
	l := &List{Title: shortPath(dir), Soft: [3]string{"Back", "Open", "Up"}}
	l.Items = func(a *App) []Item { return fileItems(dir) }
	l.OnF2 = func(a *App, l *List) {
		if parent := filepath.Dir(dir); parent != dir {
			a.Pop()
			a.Push(NewFiles(parent))
		}
	}
	return l
}

func shortPath(p string) string {
	if len([]rune(p)) > 20 {
		return "…" + string([]rune(p)[len([]rune(p))-19:])
	}
	return p
}

func fileItems(dir string) []Item {
	ents, err := os.ReadDir(rp(dir))
	if err != nil {
		return []Item{{Name: err.Error()}}
	}
	sort.SliceStable(ents, func(i, j int) bool { return ents[i].IsDir() && !ents[j].IsDir() })
	var out []Item
	for _, e := range ents {
		p := filepath.Join(dir, e.Name())
		it := Item{Name: e.Name()}
		if e.IsDir() {
			it.Glyph, it.Val = "Files", "dir"
			it.Open = func(a *App) { a.Push(NewFiles(p)) }
		} else {
			it.Glyph = "Notes"
			if fi, err := e.Info(); err == nil {
				it.Val = humanSize(fi.Size())
			}
			it.Open = func(a *App) { a.Push(NewPager(e.Name(), readTextFile(p))) }
		}
		out = append(out, it)
	}
	if len(out) == 0 {
		out = []Item{{Name: "(empty)"}}
	}
	return out
}

func humanSize(n int64) string {
	switch {
	case n >= 1<<20:
		return strconv.FormatInt(n>>20, 10) + "M"
	case n >= 1<<10:
		return strconv.FormatInt(n>>10, 10) + "K"
	}
	return strconv.FormatInt(n, 10)
}

func readTextFile(p string) string {
	f, err := os.Open(rp(p))
	if err != nil {
		return err.Error()
	}
	defer f.Close()
	b := make([]byte, outCap)
	n, _ := f.Read(b)
	b = b[:n]
	for _, c := range b {
		if c == 0 {
			return "(binary file)"
		}
	}
	return ansi.ReplaceAllString(string(b), "")
}

// ---------- Notes: one note per line in /root/notes.txt, newest first ----------

const notesPath = "/root/notes.txt"

func loadNotes() []string {
	b, _ := os.ReadFile(rp(notesPath))
	var out []string
	for _, l := range strings.Split(string(b), "\n") {
		if strings.TrimSpace(l) != "" {
			out = append(out, l)
		}
	}
	return out
}

func saveNotes(n []string) {
	os.WriteFile(rp(notesPath), []byte(strings.Join(n, "\n")+"\n"), 0644)
}

type Notes struct {
	List
	adding bool
	line   *LineEdit
}

func NewNotes(a *App) *Notes {
	n := &Notes{}
	n.List = List{Title: "Notes", Soft: [3]string{"Back", "View", "New"}}
	n.Items = func(a *App) []Item {
		notes := loadNotes()
		var out []Item
		for i := len(notes) - 1; i >= 0; i-- {
			text := notes[i]
			out = append(out, Item{Glyph: "Notes", Name: text, Open: func(a *App) { a.Push(NewPager("Note", text)) }})
		}
		if len(out) == 0 {
			out = []Item{{Name: "no notes · F2 new"}}
		}
		return out
	}
	n.OnF2 = func(a *App, l *List) { n.startAdd(a) }
	return n
}

func (n *Notes) startAdd(a *App) {
	n.adding = true
	n.line = NewLineEdit(a, "Abc", func(code int) {
		switch code {
		case t9.K["ENTER"], t9.K["F2"]:
			if t := strings.TrimSpace(n.line.Text()); t != "" {
				saveNotes(append(loadNotes(), time.Now().Format("01-02 ")+t))
			}
			n.adding = false
		case t9.K["ESC"], t9.K["F1"], kBackspace:
			n.adding = false
		}
	})
}

func (n *Notes) Line() *LineEdit {
	if n.adding {
		return n.line
	}
	return nil
}

func (n *Notes) Draw(a *App, c *Canvas) {
	if !n.adding {
		n.List.Draw(a, c)
		return
	}
	header(a, c, "New note")
	c.At(0, 2, " "+n.line.Status(), ColWarn)
	n.line.Draw(c, CellW, 4*CellH, c.Cols()-1, "› ")
	c.At(0, 6, " # mode · OK saves", ColDim)
	c.InvRow(c.Rows()-1, softBar("Cancel", "Save", "Save", c.Cols()))
}

func (n *Notes) Key(a *App, k Key) {
	if n.adding {
		n.line.Feed(a, k)
		return
	}
	n.List.Key(a, k)
}
