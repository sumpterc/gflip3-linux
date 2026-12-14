package shell

// Wi-Fi network picker: scan, join (T9 passphrase), connect to / forget saved networks.  Talks to the running
// wpa_supplicant (gf3-wifi.service) through wpa_cli.  Changes are saved to wpa_supplicant-wlan0.conf only
// after they work (`set update_config 1` + `save_config` at runtime; the file itself stays out of git).

import (
	"sort"
	"strconv"
	"strings"
	"time"

	"gf3t9/t9"
)

type wifiNet struct {
	SSID    string
	Signal  int // dBm, 0 = not in the last scan
	Secure  bool
	SavedID string // wpa_supplicant network id, "" = not saved
	Current bool
	Enabled bool
}

// wifiFake: --render / tests.
var wifiFake []wifiNet

func wpa(args ...string) string {
	return runOut(8*time.Second, "wpa_cli", append([]string{"-i", "wlan0"}, args...)...)
}

// wifiNets merges saved networks and the last scan results (strongest BSS per SSID).
func wifiNets() []wifiNet {
	if root != "" || wifiFake != nil {
		return wifiFake
	}
	byName := map[string]*wifiNet{}
	var order []string
	get := func(ssid string) *wifiNet {
		if n, ok := byName[ssid]; ok {
			return n
		}
		byName[ssid] = &wifiNet{SSID: ssid}
		order = append(order, ssid)
		return byName[ssid]
	}
	for i, l := range strings.Split(wpa("list_networks"), "\n") {
		f := strings.Split(l, "\t")
		if i == 0 || len(f) < 2 || f[1] == "" {
			continue // header: network id / ssid / bssid / flags
		}
		n := get(f[1])
		n.SavedID = f[0]
		flags := ""
		if len(f) > 3 {
			flags = f[3]
		}
		n.Current = strings.Contains(flags, "[CURRENT]")
		n.Enabled = !strings.Contains(flags, "[DISABLED]")
	}
	for i, l := range strings.Split(wpa("scan_results"), "\n") {
		f := strings.Split(l, "\t") // bssid / frequency / signal level / flags / ssid
		if i == 0 || len(f) < 5 || f[4] == "" || strings.HasPrefix(f[4], `\x00`) {
			continue
		}
		dbm, _ := strconv.Atoi(f[2])
		n := get(f[4])
		if n.Signal == 0 || dbm > n.Signal {
			n.Signal = dbm
		}
		n.Secure = strings.Contains(f[3], "WPA") || strings.Contains(f[3], "WEP") || strings.Contains(f[3], "SAE")
	}
	out := make([]wifiNet, 0, len(order))
	for _, s := range order {
		out = append(out, *byName[s])
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Current != b.Current {
			return a.Current
		}
		if (a.SavedID != "") != (b.SavedID != "") {
			return a.SavedID != ""
		}
		if (a.Signal != 0) != (b.Signal != 0) {
			return a.Signal != 0
		}
		return a.Signal > b.Signal
	})
	return out
}

// wifiConnect selects network id, waits for COMPLETED on ssid, then re-enables the other saved networks
// (select_network disables them) and saves.  On failure a network added for this attempt is removed.
func wifiConnect(id, ssid string, added bool) string {
	if r := wpa("select_network", id); r != "OK" {
		return "select: " + r
	}
	ok := false
	state := ""
	for i := 0; i < 40 && !ok; i++ {
		time.Sleep(500 * time.Millisecond)
		st := wpa("status")
		state = kvGet(st, "wpa_state")
		ok = state == "COMPLETED" && kvGet(st, "ssid") == ssid
	}
	if !ok && added {
		wpa("remove_network", id)
	}
	wpa("enable_network", "all")
	if !ok {
		if state == "4WAY_HANDSHAKE" || state == "DISCONNECTED" || state == "SCANNING" {
			return "no connection (wrong password?)"
		}
		return "no connection (" + strings.ToLower(state) + ")"
	}
	wpa("set", "update_config", "1")
	if r := wpa("save_config"); r != "OK" {
		return "connected; save failed: " + r
	}
	runOut(10*time.Second, "networkctl", "reconfigure", "wlan0") // fresh DHCP on the new network
	return ""
}

func kvGet(text, key string) string {
	for _, l := range strings.Split(text, "\n") {
		if k, v, ok := strings.Cut(l, "="); ok && k == key {
			return v
		}
	}
	return ""
}

// wifiJoin adds a new network (psk "" = open) and connects.
func wifiJoin(ssid, psk string) string {
	id := wpa("add_network")
	if _, err := strconv.Atoi(id); err != nil {
		return "add_network: " + id
	}
	set := func(k, v string) bool { return wpa("set_network", id, k, v) == "OK" }
	ok := set("ssid", strconv.Quote(ssid))
	if psk == "" {
		ok = ok && set("key_mgmt", "NONE")
	} else {
		ok = ok && set("psk", `"`+psk+`"`)
	}
	if !ok {
		wpa("remove_network", id)
		return "could not set network (bad characters?)"
	}
	return wifiConnect(id, ssid, true)
}

func wifiForget(id string) string {
	if r := wpa("remove_network", id); r != "OK" {
		return "remove: " + r
	}
	wpa("set", "update_config", "1")
	if r := wpa("save_config"); r != "OK" {
		return "save: " + r
	}
	return ""
}

func sigWord(dbm int) string {
	if dbm == 0 {
		return ""
	}
	return itoa(dbm)
}

// ---------- WifiNets: the list ----------

type WifiNets struct {
	*List
	nets     []wifiNet
	status   string
	scanning bool
}

func NewWifiNets(a *App) *WifiNets {
	w := &WifiNets{}
	w.List = &List{Title: "Wi-Fi networks", Soft: [3]string{"Back", "Open", "Rescan"}, Items: w.items,
		OnF2: func(a *App, l *List) { w.scan(a) }}
	return w
}

func (w *WifiNets) items(a *App) []Item {
	var its []Item
	for _, n := range w.nets {
		n := n
		val, col := sigWord(n.Signal), uint16(0)
		desc := " "
		switch {
		case n.Current:
			val, col = "connected", ColOK
			desc += "connected · OK: details"
		case n.SavedID != "":
			val = strings.TrimSpace("saved " + sigWord(n.Signal))
			desc += "saved · OK: connect / forget"
		case n.Secure:
			desc += "secured · OK: enter password"
		default:
			desc += "open network · OK: join"
		}
		lock := ""
		if n.Secure {
			lock = "*"
		}
		its = append(its, Item{Glyph: "Wi-Fi", Name: n.SSID + lock, Val: val, ValCol: col, Desc: desc,
			Open: func(a *App) { w.open(a, n) }})
	}
	return its
}

func (w *WifiNets) Open(a *App) {
	w.nets = wifiNets()
	w.scan(a)
}

func (w *WifiNets) Resume(a *App) {
	a.Async(func() func() {
		n := wifiNets()
		return func() { w.nets = n }
	})
}

func (w *WifiNets) scan(a *App) {
	if w.scanning {
		return
	}
	w.scanning, w.status = true, "scanning…"
	a.Async(func() func() {
		wpa("scan")
		time.Sleep(4 * time.Second)
		n := wifiNets()
		return func() { w.nets, w.scanning, w.status = n, false, "" }
	})
}

func (w *WifiNets) open(a *App, n wifiNet) {
	switch {
	case n.SavedID != "":
		a.Push(wifiSavedPage(n))
	case n.Secure:
		a.Push(NewWifiJoin(a, n.SSID))
	default:
		j := NewWifiJoin(a, n.SSID)
		j.open = true
		a.Push(j)
	}
}

func (w *WifiNets) Draw(a *App, c *Canvas) {
	w.List.Hint = "" // selected network's hint (* = needs a password)
	if w.status != "" {
		w.List.Hint = " " + w.status
	}
	w.List.Draw(a, c)
	if len(w.List.cached) == 0 {
		c.At(1, 4, "no networks yet", ColDim)
	}
}

func wifiSavedPage(n wifiNet) *Page {
	return &Page{
		Name: "Wi-Fi network",
		Read: func(a *App) []KV {
			kv := []KV{{K: "ssid", V: n.SSID}, {K: "saved", V: "id " + n.SavedID}}
			if n.Current {
				kv = append(kv, KV{K: "link", V: "connected", C: ColOK})
			}
			if n.Signal != 0 {
				kv = append(kv, KV{K: "signal", V: itoa(n.Signal) + " dBm"})
			}
			return kv
		},
		Actions: func(a *App) []Act {
			var acts []Act
			if !n.Current {
				acts = append(acts, Act{Label: "Connect", Note: []string{"Wi-Fi ssh drops while it switches"},
					Fn: func(a *App) { wifiAsync(a, func() string { return wifiConnect(n.SavedID, n.SSID, false) }) }})
			}
			acts = append(acts, Act{Label: "Forget", Confirm: true, Note: []string{"Removes the saved password"},
				Fn: func(a *App) { wifiAsync(a, func() string { return wifiForget(n.SavedID) }) }})
			return acts
		},
	}
}

// wifiAsync runs a Wi-Fi change off the UI goroutine and shows the result in a pager-less toast on the page.
func wifiAsync(a *App, f func() string) {
	p, _ := a.Top().(*Page)
	if p != nil {
		p.busy = true
	}
	a.Async(func() func() {
		msg := f()
		return func() {
			if p != nil {
				p.busy = false
				p.result, p.resCol = "done", ColOK
				if msg != "" {
					p.result, p.resCol = msg, ColAlert
				}
			}
			a.Refresh()
		}
	})
}

// ---------- WifiJoin: password entry + connect ----------

type WifiJoin struct {
	ssid   string
	open   bool // no password
	line   *LineEdit
	status string
	col    uint16
	busy   bool
}

func NewWifiJoin(a *App, ssid string) *WifiJoin {
	j := &WifiJoin{ssid: ssid, col: ColDim}
	j.line = NewLineEdit(a, "abc", func(code int) {
		switch code {
		case t9.K["ENTER"], t9.K["F2"]:
			j.join(a)
		case t9.K["ESC"], t9.K["F1"], kBackspace:
			if !j.busy {
				a.Pop()
			}
		}
	})
	return j
}

func (j *WifiJoin) Line() *LineEdit {
	if j.open || j.busy {
		return nil
	}
	return j.line
}

func (j *WifiJoin) join(a *App) {
	if j.busy {
		return
	}
	psk := j.line.Text()
	if !j.open && (len(psk) < 8 || len(psk) > 63) {
		j.status, j.col = "password must be 8-63 characters", ColAlert
		return
	}
	if j.open {
		psk = ""
	}
	j.busy, j.status, j.col = true, "connecting… (up to 20 s)", ColWarn
	a.Async(func() func() {
		msg := wifiJoin(j.ssid, psk)
		return func() {
			j.busy = false
			a.Refresh()
			if msg == "" {
				a.Pop()
				return
			}
			j.status, j.col = msg, ColAlert
		}
	})
}

func (j *WifiJoin) Draw(a *App, c *Canvas) {
	n := c.Cols()
	header(a, c, "Join Wi-Fi")
	c.At(1, 2, fit(j.ssid, n-2), ColHL)
	if j.open {
		c.At(1, 4, "open network: no password", ColDim)
		c.At(1, 5, "OK joins", ColDim)
	} else {
		c.At(1, 4, "password", ColDim)
		st := j.line.Status()
		c.At(n-len([]rune(st))-1, 4, st, ColWarn)
		j.line.Draw(c, CellW, 5*CellH, n-1, "› ")
		c.At(1, 7, "# mode · * symbols · 0 space", ColDim)
		c.At(1, 8, "OK connects", ColDim)
	}
	c.At(0, 10, fit(" "+j.status, n), j.col)
	c.At(1, 12, "Wi-Fi ssh drops while it", ColDim)
	c.At(1, 13, "switches; USB ssh stays up", ColDim)
	c.InvRow(c.Rows()-1, softBar("Back", "Join", "Join", n))
}

func (j *WifiJoin) Key(a *App, k Key) {
	if j.busy {
		return
	}
	if j.open {
		if k.Val != 1 {
			return
		}
		switch {
		case k.Code == kOK || k.Code == kSoftR:
			j.join(a)
		case isBack(k.Code):
			a.Pop()
		}
		return
	}
	j.line.Feed(a, k)
}
