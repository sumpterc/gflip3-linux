package shell

// Pixel canvas + 8x16 cell text, matching the D · Console+ mockups (styles.css `.t-console.t-d`).
// Everything is drawn into an RGB565 buffer; the inner panel flushes it to /dev/fb0, the lid pushes it over SPI.

const (
	CellW, CellH = 8, 16
)

// Colors (RGB565) from styles.css.
var (
	ColBg    = rgb(0x0a, 0x0a, 0x0a)
	ColFg    = rgb(0xd6, 0xd6, 0xd6)
	ColDim   = rgb(0x8c, 0x8c, 0x8c)
	ColOK    = rgb(0x7f, 0xd9, 0x62)
	ColWarn  = rgb(0xf2, 0xb6, 0x3c) // amber: selection, numbers, warnings
	ColHL    = rgb(0xff, 0xff, 0xff)
	ColAlert = rgb(0xff, 0x6b, 0x5e)
)

func rgb(r, g, b uint8) uint16 { return uint16(r>>3)<<11 | uint16(g>>2)<<5 | uint16(b>>3) }

// Canvas is a W×H RGB565 image.
type Canvas struct {
	W, H int
	Pix  []uint16
}

func NewCanvas(w, h int) *Canvas { return &Canvas{W: w, H: h, Pix: make([]uint16, w*h)} }

func (c *Canvas) Cols() int { return c.W / CellW }
func (c *Canvas) Rows() int { return c.H / CellH }

func (c *Canvas) Fill(x, y, w, h int, col uint16) {
	if x < 0 {
		w += x
		x = 0
	}
	if y < 0 {
		h += y
		y = 0
	}
	if x+w > c.W {
		w = c.W - x
	}
	if y+h > c.H {
		h = c.H - y
	}
	for yy := y; yy < y+h; yy++ {
		row := c.Pix[yy*c.W:]
		for xx := x; xx < x+w; xx++ {
			row[xx] = col
		}
	}
}

func (c *Canvas) Clear(col uint16) { c.Fill(0, 0, c.W, c.H, col) }

// Bitmap draws an h-row bitmap of width w (bit w-1 = leftmost) in fg; zero bits are left untouched.
func (c *Canvas) Bitmap(x, y, w int, rows []uint16, fg uint16) {
	for r, bits := range rows {
		py := y + r
		if py < 0 || py >= c.H {
			continue
		}
		for i := 0; i < w; i++ {
			if bits&(1<<uint(w-1-i)) != 0 {
				if px := x + i; px >= 0 && px < c.W {
					c.Pix[py*c.W+px] = fg
				}
			}
		}
	}
}

// Glyph draws a 10×10 mockup glyph.
func (c *Canvas) Glyph(x, y int, name string, fg uint16) {
	if g, ok := mockGlyphs[name]; ok {
		c.Bitmap(x, y, 10, g[:], fg)
	}
}

// Char draws one rune at pixel (x,y) with background bg (bg<0 → transparent).
func (c *Canvas) Char(x, y int, r rune, fg uint16, bg int) {
	if bg >= 0 {
		c.Fill(x, y, CellW, CellH, uint16(bg))
	}
	if r == ' ' {
		return
	}
	if blockGlyph(c, x, y, r, fg) {
		return
	}
	idx, ok := cp437[r]
	if !ok {
		if r < 0x80 {
			idx = byte(r)
		} else {
			idx = '?'
		}
	}
	var rows [CellH]uint16
	for i := range rows {
		rows[i] = uint16(vgaFont[int(idx)*CellH+i])
	}
	if cg, ok := customGlyphs[r]; ok {
		for i := range rows {
			rows[i] = uint16(cg[i])
		}
	}
	c.Bitmap(x, y, CellW, rows[:], fg)
}

// Text draws s at pixel (x,y); returns the x after the last cell.
func (c *Canvas) Text(x, y int, s string, fg uint16, bg int) int {
	for _, r := range s {
		c.Char(x, y, r, fg, bg)
		x += CellW
	}
	return x
}

// At draws s at text cell (col,row).
func (c *Canvas) At(col, row int, s string, fg uint16) int {
	return c.Text(col*CellW, row*CellH, s, fg, -1)
}

// InvRow fills a whole text row with fg and draws s on it in bg color (the mockups' `.row.inv`).
func (c *Canvas) InvRow(row int, s string) {
	c.Fill(0, row*CellH, c.W, CellH, ColFg)
	c.Text(0, row*CellH, s, ColBg, -1)
}

// blockGlyph renders U+2580..U+2588 block elements as exact rectangles (crisp at any cell size).
func blockGlyph(c *Canvas, x, y int, r rune, fg uint16) bool {
	switch {
	case r == '▀':
		c.Fill(x, y, CellW, CellH/2, fg)
	case r >= '▁' && r <= '█': // lower n/8 blocks
		n := int(r-'▁') + 1
		h := CellH * n / 8
		c.Fill(x, y+CellH-h, CellW, h, fg)
	default:
		return false
	}
	return true
}

// cp437 maps the non-ASCII runes the UI uses onto the VGA font's code points.
var cp437 = map[rune]byte{
	'─': 0xC4, '│': 0xB3, '┌': 0xDA, '┐': 0xBF, '└': 0xC0, '┘': 0xD9, '├': 0xC3, '┤': 0xB4,
	'░': 0xB0, '▒': 0xB1, '▓': 0xB2, '■': 0xFE, '·': 0xFA, '°': 0xF8, '↑': 0x18, '↓': 0x19,
	'→': 0x1A, '←': 0x1B, '▲': 0x1E, '▼': 0x1F, '►': 0x10, '◄': 0x11, '±': 0xF1,
	'—': 0xC4, '–': '-', 'é': 0x82, 'ü': 0x81, 'ö': 0x94, 'ä': 0x84, '×': 'x', '•': 0x07, '≤': 0xF3, '≥': 0xF2,
}

// customGlyphs fill gaps in CP437 (8 px wide rows, bit 7 = left).
var customGlyphs = map[rune][CellH]byte{
	'●': {0, 0, 0, 0, 0x3c, 0x7e, 0xff, 0xff, 0xff, 0xff, 0x7e, 0x3c, 0, 0, 0, 0},
	'›': {0, 0, 0, 0, 0, 0x60, 0x30, 0x18, 0x0c, 0x18, 0x30, 0x60, 0, 0, 0, 0},
	'‹': {0, 0, 0, 0, 0, 0x06, 0x0c, 0x18, 0x30, 0x18, 0x0c, 0x06, 0, 0, 0, 0},
	'…': {0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0xdb, 0xdb, 0, 0, 0},
}

// Big block-character digits (3 rows × 3 cols) as on the mockup home/lid clock.
var bigDigits = map[rune][3]string{
	'0': {"█▀█", "█ █", "▀▀▀"}, '1': {"▄█ ", " █ ", "▀▀▀"}, '2': {"▀▀█", "█▀▀", "▀▀▀"},
	'3': {"▀▀█", "▀▀█", "▀▀▀"}, '4': {"█ █", "▀▀█", "  ▀"}, '5': {"█▀▀", "▀▀█", "▀▀▀"},
	'6': {"█▀▀", "█▀█", "▀▀▀"}, '7': {"▀▀█", "  █", "  ▀"}, '8': {"█▀█", "█▀█", "▀▀▀"},
	'9': {"█▀█", "▀▀█", "▀▀▀"}, ':': {"▄", "▄", " "},
}

// BigText renders s ("14:32") as block digits, cells cw×CellH px, one blank cell between symbols.
// Returns the width in cells.
func BigWidth(s string) int {
	n := 0
	for i, r := range s {
		if i > 0 {
			n++
		}
		n += len([]rune(bigDigits[r][0]))
	}
	return n
}

// BigText draws block digits with cells cw×ch px.
func (c *Canvas) BigText(x, y, cw, ch int, s string, fg uint16) {
	for i, r := range []rune(s) {
		if i > 0 {
			x += cw
		}
		d, ok := bigDigits[r]
		if !ok {
			continue
		}
		w := len([]rune(d[0]))
		for row := 0; row < 3; row++ {
			for col, b := range []rune(d[row]) {
				px, py := x+col*cw, y+row*ch
				switch b {
				case '█':
					c.Fill(px, py, cw, ch, fg)
				case '▀':
					c.Fill(px, py, cw, ch/2, fg)
				case '▄':
					c.Fill(px, py+ch/2, cw, ch/2, fg)
				}
			}
		}
		x += w * cw
	}
}

// Pad/trim s to exactly n runes.
func fit(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		return string(r[:n])
	}
	for len(r) < n {
		r = append(r, ' ')
	}
	return string(r)
}

// lr lays out left and right text in exactly n columns (right wins when they collide).
func lr(left, right string, n int) string {
	rl, rr := []rune(left), []rune(right)
	if len(rr) >= n {
		return string(rr[len(rr)-n:])
	}
	if len(rl) > n-len(rr) {
		rl = rl[:n-len(rr)]
	}
	gap := n - len(rl) - len(rr)
	out := append([]rune{}, rl...)
	for i := 0; i < gap; i++ {
		out = append(out, ' ')
	}
	return string(append(out, rr...))
}

// rule draws "── title ────…" across n columns.
func rule(title string, n int) string {
	s := "──"
	if title != "" {
		s += " " + title + " "
	}
	for len([]rune(s)) < n {
		s += "─"
	}
	return fit(s, n)
}

// softBar centers three labels in n columns like the mockups' bottom row.
func softBar(l, c, r string, n int) string {
	row := []rune(fit(" "+l, n))
	cr := []rune(c)
	start := (n - len(cr)) / 2
	for i, ch := range cr {
		if start+i < n {
			row[start+i] = ch
		}
	}
	rr := []rune(r + " ")
	for i, ch := range rr {
		if p := n - len(rr) + i; p >= 0 {
			row[p] = ch
		}
	}
	return string(row)
}
