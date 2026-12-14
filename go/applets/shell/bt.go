package shell

// Bluetooth: bluez over the system D-Bus (godbus).  gf3-shell is bluez's default pairing agent, so
// numeric-comparison codes appear on the phone ("Pair? 123456"), whoever started the pairing (the
// Scan screen, `gf3-bt pair` over ssh, or a remote device).  Radio power goes through `gf3-bt on|off`
// so the persisted choice (/var/lib/gf3-bt/on) has one owner.

import (
	"fmt"
	"log"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"
)

const (
	bluez     = "org.bluez"
	hciPath   = dbus.ObjectPath("/org/bluez/hci0")
	agentPath = dbus.ObjectPath("/gf3/btagent")
	btAddr    = "02:67:66:33:01:02" // gf3-bt: locally administered, next to the Wi-Fi MAC
)

type btDev struct {
	Path                       dbus.ObjectPath
	Addr, Name, Icon           string
	Paired, Connected, Trusted bool
	RSSI                       int16 // 0 = not seen in the current scan
	Battery                    int   // -1 = unknown
}

type btInfo struct {
	Present, Powered, Discovering bool
	Devs                          []btDev
}

func (b btInfo) connected() int {
	n := 0
	for _, d := range b.Devs {
		if d.Connected {
			n++
		}
	}
	return n
}

func (b btInfo) paired() []btDev {
	var out []btDev
	for _, d := range b.Devs {
		if d.Paired {
			out = append(out, d)
		}
	}
	return out
}

func (b btInfo) find(addr string) (btDev, bool) {
	for _, d := range b.Devs {
		if d.Addr == addr {
			return d, true
		}
	}
	return btDev{}, false
}

var (
	btMu   sync.Mutex
	btConn *dbus.Conn
	btFake *btInfo // --render / tests: shown instead of asking bluez
)

func btBus() (*dbus.Conn, error) {
	btMu.Lock()
	defer btMu.Unlock()
	if btConn != nil && btConn.Connected() {
		return btConn, nil
	}
	c, err := dbus.ConnectSystemBus()
	if err != nil {
		return nil, err
	}
	btConn = c
	return c, nil
}

func vBool(m map[string]dbus.Variant, k string) bool { b, _ := m[k].Value().(bool); return b }
func vStr(m map[string]dbus.Variant, k string) string {
	s, _ := m[k].Value().(string)
	return s
}

// btRead asks bluez for the adapter and every device it knows (GetManagedObjects, one round trip).
func btRead() btInfo {
	if root != "" || btFake != nil {
		if btFake != nil {
			return *btFake
		}
		return btInfo{}
	}
	var info btInfo
	c, err := btBus()
	if err != nil {
		return info
	}
	var objs map[dbus.ObjectPath]map[string]map[string]dbus.Variant
	call := c.Object(bluez, "/").Call("org.freedesktop.DBus.ObjectManager.GetManagedObjects", 0)
	if call.Err != nil || call.Store(&objs) != nil {
		return info
	}
	for p, ifs := range objs {
		if ad, ok := ifs["org.bluez.Adapter1"]; ok && p == hciPath {
			info.Present, info.Powered, info.Discovering = true, vBool(ad, "Powered"), vBool(ad, "Discovering")
		}
		d, ok := ifs["org.bluez.Device1"]
		if !ok || !strings.HasPrefix(string(p), string(hciPath)+"/") {
			continue
		}
		dv := btDev{Path: p, Addr: vStr(d, "Address"), Name: vStr(d, "Name"), Icon: vStr(d, "Icon"),
			Paired: vBool(d, "Paired"), Connected: vBool(d, "Connected"), Trusted: vBool(d, "Trusted"), Battery: -1}
		if r, ok := d["RSSI"].Value().(int16); ok {
			dv.RSSI = r
		}
		if b, ok := ifs["org.bluez.Battery1"]; ok {
			if pct, ok := b["Percentage"].Value().(byte); ok {
				dv.Battery = int(pct)
			}
		}
		info.Devs = append(info.Devs, dv)
	}
	sort.Slice(info.Devs, func(i, j int) bool {
		a, b := info.Devs[i], info.Devs[j]
		if a.Connected != b.Connected {
			return a.Connected
		}
		if a.Paired != b.Paired {
			return a.Paired
		}
		if (a.Name != "") != (b.Name != "") {
			return a.Name != ""
		}
		if a.RSSI != b.RSSI {
			return a.RSSI > b.RSSI
		}
		return a.Addr < b.Addr
	})
	return info
}

func (d btDev) label() string {
	if d.Name != "" {
		return d.Name
	}
	return d.Addr
}

// kind turns bluez's freedesktop icon name into a short word.
func (d btDev) kind() string {
	switch {
	case strings.HasPrefix(d.Icon, "audio-head"):
		return "headset"
	case d.Icon == "audio-card":
		return "speaker"
	case d.Icon == "input-keyboard":
		return "keyboard"
	case d.Icon == "input-mouse":
		return "mouse"
	case d.Icon == "input-gaming":
		return "gamepad"
	case d.Icon == "phone":
		return "phone"
	case d.Icon == "computer":
		return "computer"
	case d.Icon == "":
		return "device"
	}
	return d.Icon
}

// ---------- pairing agent (org.bluez.Agent1, capability DisplayYesNo) ----------

var errRejected = dbus.NewError("org.bluez.Error.Rejected", nil)

type btAgent struct {
	a      *App
	mu     sync.Mutex
	cancel chan struct{} // closed by Cancel() to dismiss the current prompt
}

func (g *btAgent) devName(p dbus.ObjectPath) string {
	if c, err := btBus(); err == nil {
		if v, err := c.Object(bluez, p).GetProperty("org.bluez.Device1.Alias"); err == nil {
			if s, ok := v.Value().(string); ok && s != "" {
				return s
			}
		}
	}
	s := string(p)
	return strings.ReplaceAll(s[strings.LastIndex(s, "dev_")+4:], "_", ":")
}

// prompt shows a BtPrompt and waits for the answer (yes/no screens) or just shows it (info screens).
func (g *btAgent) prompt(dev dbus.ObjectPath, title, code, hint string, ask bool) bool {
	cancel := make(chan struct{})
	g.mu.Lock()
	g.cancel = cancel
	g.mu.Unlock()
	reply := make(chan bool, 1)
	p := &BtPrompt{Title: title, Dev: g.devName(dev), Code: code, Hint: hint, Ask: ask, reply: reply}
	log.Printf("bt agent: %q %s %s", title, p.Dev, code)
	g.a.post <- func() {
		if !g.a.lidClosed {
			g.a.lastKey = g.a.now()
			g.a.setBlank(false)
		}
		g.a.Push(p)
	}
	if !ask {
		return true
	}
	ok := false
	select {
	case ok = <-reply:
	case <-cancel:
	case <-time.After(30 * time.Second):
		log.Printf("bt agent: no answer in 30 s")
	}
	log.Printf("bt agent: %q %s -> %v", title, p.Dev, ok)
	g.a.post <- func() { g.a.dropScreen(p) }
	return ok
}

func (g *btAgent) Release() *dbus.Error { return nil }

func (g *btAgent) RequestPinCode(dev dbus.ObjectPath) (string, *dbus.Error) {
	g.prompt(dev, "Pairing PIN", "0000", "legacy device: PIN 0000", false)
	return "0000", nil
}

func (g *btAgent) DisplayPinCode(dev dbus.ObjectPath, pin string) *dbus.Error {
	g.prompt(dev, "Type this PIN", pin, "on the device, then Enter", false)
	return nil
}

func (g *btAgent) RequestPasskey(dev dbus.ObjectPath) (uint32, *dbus.Error) {
	return 0, errRejected // DisplayYesNo never needs to type one
}

func (g *btAgent) DisplayPasskey(dev dbus.ObjectPath, pk uint32, entered uint16) *dbus.Error {
	if entered == 0 {
		g.prompt(dev, "Type this code", fmt.Sprintf("%06d", pk), "on the keyboard, then Enter", false)
	}
	return nil
}

func (g *btAgent) RequestConfirmation(dev dbus.ObjectPath, pk uint32) *dbus.Error {
	if g.prompt(dev, "Pair?", fmt.Sprintf("%06d", pk), "same code on both screens?", true) {
		return nil
	}
	return errRejected
}

// RequestAuthorization: a device without a screen wants to pair (incoming Just Works).
func (g *btAgent) RequestAuthorization(dev dbus.ObjectPath) *dbus.Error {
	if g.prompt(dev, "Allow pairing?", "", "device has no screen", true) {
		return nil
	}
	return errRejected
}

// AuthorizeService: paired devices may use any profile; anything else is refused.
func (g *btAgent) AuthorizeService(dev dbus.ObjectPath, uuid string) *dbus.Error {
	if c, err := btBus(); err == nil {
		if v, err := c.Object(bluez, dev).GetProperty("org.bluez.Device1.Paired"); err == nil && v.Value() == true {
			return nil
		}
	}
	return errRejected
}

func (g *btAgent) Cancel() *dbus.Error {
	g.mu.Lock()
	if g.cancel != nil {
		close(g.cancel)
		g.cancel = nil
	}
	g.mu.Unlock()
	return nil
}

// btStartAgent exports the agent and keeps it registered across bluetoothd restarts.
func btStartAgent(a *App) {
	c, err := btBus()
	if err != nil {
		log.Printf("bt: no system bus: %v", err)
		return
	}
	if err := c.Export(&btAgent{a: a}, agentPath, "org.bluez.Agent1"); err != nil {
		log.Printf("bt: export agent: %v", err)
		return
	}
	register := func() {
		am := c.Object(bluez, "/org/bluez")
		if err := am.Call("org.bluez.AgentManager1.RegisterAgent", 0, agentPath, "DisplayYesNo").Err; err != nil &&
			!strings.Contains(err.Error(), "AlreadyExists") {
			log.Printf("bt: register agent: %v", err)
			return
		}
		if err := am.Call("org.bluez.AgentManager1.RequestDefaultAgent", 0, agentPath).Err; err != nil {
			log.Printf("bt: default agent: %v", err)
			return
		}
		log.Printf("bt: pairing agent registered")
	}
	c.AddMatchSignal(dbus.WithMatchInterface("org.freedesktop.DBus"), dbus.WithMatchMember("NameOwnerChanged"),
		dbus.WithMatchArg(0, bluez))
	sig := make(chan *dbus.Signal, 8)
	c.Signal(sig)
	go func() {
		register()
		for s := range sig {
			if s.Name == "org.freedesktop.DBus.NameOwnerChanged" && len(s.Body) == 3 && s.Body[2] != "" {
				time.Sleep(500 * time.Millisecond) // bluetoothd claims the name before exporting AgentManager1
				register()
			}
		}
	}()
}

// btCall runs a bluez method (off the UI goroutine) and returns a short result line.
func btCall(p dbus.ObjectPath, method string, timeout time.Duration, args ...any) error {
	c, err := btBus()
	if err != nil {
		return err
	}
	ch := c.Object(bluez, p).Go(method, 0, make(chan *dbus.Call, 1), args...)
	select {
	case r := <-ch.Done:
		return r.Err
	case <-time.After(timeout):
		return fmt.Errorf("timed out")
	}
}

func btErr(err error) string {
	if err == nil {
		return "ok"
	}
	s := err.Error()
	if e, ok := err.(dbus.Error); ok {
		s = strings.TrimPrefix(e.Name, "org.bluez.Error.")
		if len(e.Body) > 0 {
			if m, ok := e.Body[0].(string); ok && m != "" {
				s += ": " + m
			}
		}
	}
	return s
}

// ---------- screens ----------

// BtPrompt: pairing code / question from the agent.  OK = yes, Back/END = no.
type BtPrompt struct {
	Title, Dev, Code, Hint string
	Ask                    bool
	reply                  chan bool
	done                   bool
}

func (p *BtPrompt) Draw(a *App, c *Canvas) {
	n := c.Cols()
	header(a, c, "Bluetooth")
	c.At((n-len(p.Title))/2, 3, p.Title, ColHL)
	dev := strings.TrimRight(fit(p.Dev, n-2), " ")
	c.At((n-len([]rune(dev)))/2, 5, dev, ColFg)
	if p.Code != "" {
		bw := BigWidth(p.Code)
		c.BigText((n-bw)/2*CellW, 8*CellH, CellW, CellH, p.Code, ColOK)
	}
	c.At(max(0, (n-len(p.Hint))/2), 12, fit(p.Hint, n), ColDim)
	if p.Ask {
		c.InvRow(c.Rows()-1, softBar("No", "Pair", "", n))
	} else {
		c.InvRow(c.Rows()-1, softBar("Close", "OK", "", n))
	}
}

func (p *BtPrompt) Key(a *App, k Key) {
	if k.Val != 1 {
		return
	}
	switch {
	case k.Code == kOK:
		p.answer(a, true)
	case isBack(k.Code):
		p.answer(a, false)
	}
}

func (p *BtPrompt) answer(a *App, yes bool) {
	if !p.done {
		p.done = true
		if p.reply != nil {
			p.reply <- yes
		}
	}
	a.dropScreen(p)
}

// dropScreen removes s wherever it is in the stack (prompts can be answered from bluez's side too).
func (a *App) dropScreen(s Screen) {
	for i := len(a.stack) - 1; i > 0; i-- {
		if a.stack[i] == s {
			if i == len(a.stack)-1 {
				a.Pop()
			} else {
				a.stack = append(a.stack[:i], a.stack[i+1:]...)
			}
			a.dirty = true
			return
		}
	}
}

// btBusy: a power toggle is running (UI goroutine only).
var btBusy bool

func btToggle(a *App) {
	if btBusy {
		return
	}
	btBusy = true
	cmd := "gf3-bt on"
	if a.snap.Bt.Powered {
		cmd = "gf3-bt off"
	}
	a.Exec(cmd, func(r *RunResult) {
		btBusy = false
		a.Refresh()
	})
}

func btStateWord(b btInfo) string {
	switch {
	case btBusy:
		return "…"
	case !b.Present:
		return "absent"
	case !b.Powered:
		return "off"
	case b.connected() > 0:
		return itoa(b.connected()) + " conn"
	}
	return "on"
}

// NewBluetooth: power toggle, scan, and the paired devices (Settings › Bluetooth, Apps › Bluetooth).
func NewBluetooth(a *App) *List {
	return &List{Title: "Bluetooth", Soft: [3]string{"Back", "Open", ""}, Items: func(a *App) []Item {
		b := a.snap.Bt
		pw := Item{Num: "1", Name: "Bluetooth", Glyph: "Bluetooth", Val: btStateWord(b), ValCol: okIf(b.Powered),
			Desc: " OK turns it " + map[bool]string{true: "off", false: "on"}[b.Powered] + " · " + btAddr[9:],
			Open: btToggle}
		its := []Item{pw}
		if !b.Powered {
			return its
		}
		its = append(its, Item{Num: "2", Name: "Scan & pair", Desc: " find headsets, speakers, keyboards",
			Open: func(a *App) { a.Push(NewBtScan(a)) }})
		for i, d := range b.paired() {
			d := d
			num := ""
			if i < 7 {
				num = itoa(i + 3)
			}
			val, col := "paired", uint16(0)
			if d.Connected {
				val, col = "connected", ColOK
			}
			its = append(its, Item{Num: num, Name: d.label(), Val: val, ValCol: col, Desc: " " + d.kind() + " · " + d.Addr,
				Open: func(a *App) { a.Push(btDevPage(d.Addr)) }})
		}
		return its
	}}
}

func btDevPage(addr string) *Page {
	dev := func() btDev { d, _ := btRead().find(addr); return d }
	var cur btDev
	return &Page{
		Name: "BT device",
		State: func(a *App) string {
			if d, ok := a.snap.Bt.find(addr); ok && d.Connected {
				return "connected"
			}
			return ""
		},
		Read: func(a *App) []KV {
			d := dev()
			cur = d
			kv := []KV{{K: "name", V: d.label()}, {K: "type", V: d.kind()}, {K: "address", V: addr}}
			conn := KV{K: "link", V: "not connected", C: ColDim}
			if d.Connected {
				conn = KV{K: "link", V: "connected", C: ColOK}
			}
			kv = append(kv, conn, KV{K: "trusted", V: onOff(d.Trusted)})
			if d.Battery >= 0 {
				kv = append(kv, KV{K: "battery", V: itoa(d.Battery) + "%"})
			}
			return kv
		},
		Actions: func(a *App) []Act {
			conn := Act{Label: "Connect", Cmd: "gf3-bt connect " + addr}
			if cur.Connected {
				conn = Act{Label: "Disconnect", Cmd: "gf3-bt disconnect " + addr}
			}
			return []Act{conn,
				{Label: "Forget", Cmd: "gf3-bt forget " + addr, Confirm: true, Note: []string{"Unpairs; pair again to use it"}}}
		},
	}
}

// BtScan: discovery while the screen is open; OK pairs + trusts + connects the selected device.
type BtScan struct {
	*List
	info   btInfo
	status string
	busy   bool
	stop   chan struct{}
}

func NewBtScan(a *App) *BtScan {
	s := &BtScan{status: "scanning…"}
	s.List = &List{Title: "Scan & pair", Soft: [3]string{"Back", "Pair", ""}, Items: s.items}
	return s
}

func (s *BtScan) items(a *App) []Item {
	var its []Item
	for _, d := range s.info.Devs {
		if d.Paired || (d.Name == "" && d.RSSI == 0) {
			continue
		}
		d := d
		val := ""
		if d.RSSI != 0 {
			val = itoa(int(d.RSSI))
		}
		its = append(its, Item{Name: d.label(), Val: val, Desc: " " + d.kind() + " · " + d.Addr,
			Open: func(a *App) { s.pair(a, d) }})
	}
	return its
}

func (s *BtScan) Open(a *App) {
	s.stop = make(chan struct{})
	stop := s.stop
	go func() {
		if err := btCall(hciPath, "org.bluez.Adapter1.StartDiscovery", 5*time.Second); err != nil {
			a.post <- func() { s.status = "scan: " + btErr(err) }
		}
		t := time.NewTicker(1500 * time.Millisecond)
		defer t.Stop()
		for {
			info := btRead()
			a.post <- func() { s.info = info }
			select {
			case <-stop:
				btCall(hciPath, "org.bluez.Adapter1.StopDiscovery", 5*time.Second)
				return
			case <-t.C:
			}
		}
	}()
}

func (s *BtScan) Close(a *App) {
	if s.stop != nil {
		close(s.stop)
		s.stop = nil
	}
}

func (s *BtScan) pair(a *App, d btDev) {
	if s.busy {
		return
	}
	s.busy, s.status = true, "pairing "+d.label()+"…"
	a.Async(func() func() {
		btCall(hciPath, "org.bluez.Adapter1.StopDiscovery", 5*time.Second) // pairing is flaky while inquiring
		err := btCall(d.Path, "org.bluez.Device1.Pair", 60*time.Second)
		if err == nil || strings.Contains(btErr(err), "AlreadyExists") {
			if c, e := btBus(); e == nil {
				c.Object(bluez, d.Path).SetProperty("org.bluez.Device1.Trusted", dbus.MakeVariant(true))
			}
			err = btCall(d.Path, "org.bluez.Device1.Connect", 30*time.Second)
			if err != nil {
				return func() {
					s.busy, s.status = false, "paired; connect: "+btErr(err)
					a.Refresh()
				}
			}
			return func() {
				s.busy = false
				a.Refresh()
				a.Pop()
			}
		}
		btCall(hciPath, "org.bluez.Adapter1.StartDiscovery", 5*time.Second)
		return func() { s.busy, s.status = false, "pair: "+btErr(err) }
	})
}

func (s *BtScan) Draw(a *App, c *Canvas) {
	s.List.Hint = " " + s.status
	s.List.Draw(a, c)
	if len(s.List.cached) == 0 {
		c.At(1, 4, "nothing found yet: put the", ColDim)
		c.At(1, 5, "device in pairing mode", ColDim)
	}
}
