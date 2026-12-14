package shell

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// ---------- Apps (ui-mockups/d-apps.html) ----------

func appItems(a *App) []Item {
	s := a.snap
	wifiVal, wifiCol := "off", uint16(0)
	if s.WifiSSID != "" {
		wifiVal, wifiCol = s.WifiSSID, ColOK
	}
	return []Item{
		{Num: "1", Name: "Run", Glyph: "Run", Val: itoa(len(a.saved)) + " saved", Open: func(a *App) { a.Push(NewRun(a)) }},
		{Num: "2", Name: "Notes", Glyph: "Notes", Val: itoa(len(loadNotes())), Open: func(a *App) { a.Push(NewNotes(a)) }},
		{Num: "3", Name: "Files", Glyph: "Files", Val: "/root", Open: func(a *App) { a.Push(NewFiles("/root")) }},
		{Num: "4", Name: "Wi-Fi", Glyph: "Wi-Fi", Val: wifiVal, ValCol: wifiCol, Open: func(a *App) { a.Push(wifiPage()) }},
		{Num: "5", Name: "USB share", Glyph: "USB share", Val: onOff(s.ShareOn), ValCol: okIf(s.ShareOn), Open: func(a *App) { a.Push(usbPage()) }},
		{Num: "6", Name: "Modem", Glyph: "Modem", Val: onOff(s.ModemState == "running"), ValCol: okIf(s.ModemState == "running"), Open: func(a *App) { a.Push(modemPage()) }},
		{Num: "7", Name: "System", Glyph: "System", Val: itoa(s.MemUsedMB) + "M", Open: func(a *App) { a.Push(systemPage()) }},
		{Num: "8", Name: "Bluetooth", Glyph: "Bluetooth", Val: btStateWord(s.Bt), ValCol: okIf(s.Bt.Powered), Open: func(a *App) { a.Push(NewBluetooth(a)) }},
		{Num: "9", Name: "Settings", Glyph: "Settings", Open: func(a *App) { a.Push(NewSettings(a)) }},
		{Num: "0", Name: "Power", Glyph: "Power", Val: battStr(s), Open: func(a *App) { a.Push(powerPage()) }},
		{Name: "Sound", Glyph: "Sound", Val: onOff(s.AudioOn), ValCol: okIf(s.AudioOn), Open: func(a *App) { a.Push(soundPage()) }},
		{Name: "Recorder", Glyph: "Recorder", Val: itoa(len(recordings())), Open: func(a *App) { a.Push(NewRecorder(a)) }},
	}
}

func NewApps(a *App) *List {
	return &List{Title: "Apps", Items: appItems, Soft: [3]string{"Back", "Open", "Find"}, Hint: " # find · type letters", Findable: true}
}

func onOff(b bool) string {
	if b {
		return "on"
	}
	return "off"
}

func okIf(b bool) uint16 {
	if b {
		return ColOK
	}
	return 0
}

// ---------- Settings (ui-mockups/d-settings.html) ----------

func settingsItems(a *App) []Item {
	s := a.snap
	wifiVal, wifiCol := "off", uint16(0)
	if s.WifiSSID != "" {
		wifiVal, wifiCol = s.WifiSSID, ColOK
	}
	blank := "never"
	if a.set.BlankS > 0 {
		blank = itoa(a.set.BlankS) + " s"
	}
	kver := s.Kernel
	if i := strings.IndexAny(kver, "-+"); i > 0 {
		kver = kver[:i]
	}
	return []Item{
		{Num: "1", Name: "Wi-Fi", Glyph: "Wi-Fi", Val: wifiVal, ValCol: wifiCol, Desc: "Wireless uplink (wlan0)", Open: func(a *App) { a.Push(wifiPage()) }},
		{Num: "2", Name: "Bluetooth", Glyph: "Bluetooth", Val: btStateWord(s.Bt), ValCol: okIf(s.Bt.Powered), Desc: "Headsets, speakers, keyboards", Open: func(a *App) { a.Push(NewBluetooth(a)) }},
		{Num: "3", Name: "USB share", Glyph: "USB share", Val: onOff(s.ShareOn), ValCol: okIf(s.ShareOn), Desc: "Share Wi-Fi to the USB host", Open: func(a *App) { a.Push(usbPage()) }},
		{Num: "4", Name: "Modem", Glyph: "Modem", Val: onOff(s.ModemState == "running"), ValCol: okIf(s.ModemState == "running"), Desc: "Cellular modem (opt-in)", Open: func(a *App) { a.Push(modemPage()) }},
		{Num: "5", Name: "SSH", Glyph: "SSH", Val: onOff(s.DropbearUp), ValCol: okIf(s.DropbearUp), Desc: "dropbear on USB + Wi-Fi", Open: func(a *App) { a.Push(sshPage()) }},
		{Num: "6", Name: "Display", Glyph: "Display", Val: blank, Desc: "Blank timer, lid screen", Open: func(a *App) { a.Push(displayPage()) }},
		{Num: "7", Name: "Keypad & T9", Glyph: "Keypad & T9", Val: displayMode(a.set.T9Mode), Desc: "Text entry mode, key test", Open: func(a *App) { a.Push(t9Page()) }},
		{Num: "8", Name: "Time", Glyph: "Time", Val: "NTP", Desc: "Clock, time zone, sync", Open: func(a *App) { a.Push(timePage()) }},
		{Num: "9", Name: "Storage", Glyph: "Storage", Val: itoa(s.DiskPct) + "%", Desc: "Disk use, cleanup", Open: func(a *App) { a.Push(storagePage()) }},
		{Num: "0", Name: "About", Glyph: "About", Val: kver, Desc: "Kernel, build, uptime", Open: func(a *App) { a.Push(aboutPage()) }},
		{Name: "Sound", Glyph: "Sound", Val: onOff(s.AudioOn), ValCol: okIf(s.AudioOn), Desc: "Speaker, headphones, mic, notifications", Open: func(a *App) { a.Push(soundPage()) }},
	}
}

func displayMode(m string) string {
	if m == "" {
		return "abc"
	}
	return m
}

func NewSettings(a *App) *List {
	return &List{Title: "Settings", Items: settingsItems, Soft: [3]string{"Back", "Open", ""}}
}

// ---------- subsystem pages (Settings › USB share layout) ----------

// sh runs a shell snippet for a readout (3 s timeout).
func sh(cmd string) string { return runOut(3*time.Second, "/bin/sh", "-c", cmd) }

func kvLines(text string) []KV {
	var out []KV
	for _, l := range strings.Split(text, "\n") {
		l = strings.TrimSpace(l)
		if l == "" {
			continue
		}
		k, v, ok := strings.Cut(l, ":")
		if !ok {
			k, v = "", l
		}
		out = append(out, KV{K: strings.TrimSpace(k), V: strings.TrimSpace(v)})
	}
	return out
}

func usbPage() *Page {
	return &Page{
		Name:  "USB share",
		State: func(a *App) string { return onOff(a.snap.ShareOn) },
		Read: func(a *App) []KV {
			fn := "usb0"
			if m, _ := filepath.Glob(rp("/sys/kernel/config/usb_gadget/g1/functions/ncm.*")); len(m) > 0 {
				fn = "usb0 (NCM)"
			}
			addr := ifaceCIDR("usb0")
			if addr == "" {
				addr = "—"
			}
			uplink := defaultRouteIface()
			uplinkCol := uint16(0)
			if uplink == "wlan0" {
				if ssid, _ := wifiLink(); ssid != "" {
					uplink += " " + ssid
					uplinkCol = ColOK
				}
			}
			if uplink == "" {
				uplink = "none"
			}
			var clients []string
			for _, p := range sshPeers() {
				if strings.HasPrefix(p, "172.16.42.") || !strings.Contains(p, ".") {
					clients = append(clients, p)
				}
			}
			cl, clCol := "—", uint16(0)
			if len(clients) > 0 {
				cl, clCol = strings.Join(clients, ",")+", ssh", ColOK
			}
			leases := strings.Count(sh("networkctl status usb0 2>/dev/null | sed -n '/Offered DHCP leases/,$p'"), "(to ")
			nat := "off"
			if exists("/run/systemd/network/10-usb-gadget.network.d/share.conf") && readTrim("/proc/sys/net/ipv4/ip_forward") == "1" {
				nat = "on (masquerade)"
			}
			carrier := "no cable"
			if readTrim("/sys/class/net/usb0/carrier") == "1" {
				carrier = "host connected"
			}
			return []KV{{K: "iface", V: fn}, {K: "address", V: addr}, {K: "uplink", V: uplink, C: uplinkCol},
				{K: "client", V: cl, C: clCol}, {K: "dhcp", V: itoa(leases) + " lease(s), 10 min"}, {K: "nat", V: nat},
				{K: "link", V: carrier}}
		},
		Actions: func(a *App) []Act {
			drop := "the USB ssh will drop."
			for _, p := range a.snap.SSHSessions {
				if strings.HasPrefix(p, "172.16.42.") || !strings.Contains(p, ".") {
					drop = p + "'s ssh will drop."
					break
				}
			}
			toggle := Act{Label: "Turn sharing on", Cmd: "gf3-share on", Note: []string{"USB replugs in ~2 s;", drop}}
			if a.snap.ShareOn {
				toggle = Act{Label: "Turn sharing off", Cmd: "gf3-share off", Note: []string{"USB replugs in ~2 s;", drop}}
			}
			return []Act{toggle,
				{Label: "Replug USB now", Cmd: "gf3-share replug", Note: []string{"Host re-runs DHCP;", drop}},
				{Label: "Last 20 log lines", Cmd: "journalctl -n 20 -o cat -t gf3-share -u systemd-networkd", Pager: true}}
		},
	}
}

func defaultRouteIface() string {
	for _, l := range strings.Split(readTrim("/proc/net/route"), "\n")[1:] {
		f := strings.Fields(l)
		if len(f) > 2 && f[1] == "00000000" {
			return f[0]
		}
	}
	return ""
}

func wifiPage() *Page {
	return &Page{
		Name: "Wi-Fi",
		State: func(a *App) string {
			if a.snap.WifiSSID == "" {
				return "off"
			}
			return "on"
		},
		Read: func(a *App) []KV {
			ssid, dbm := wifiLink()
			sCol := uint16(ColOK)
			if ssid == "" {
				ssid, sCol = "not connected", ColDim
			}
			sig := "—"
			if dbm != 0 {
				sig = itoa(dbm) + " dBm"
			}
			ip := ifaceCIDR("wlan0")
			if ip == "" {
				ip = "—"
			}
			ps := strings.TrimPrefix(sh("iw dev wlan0 get power_save"), "Power save: ")
			if exists("/etc/gf3-wifi-ps-off") {
				ps += " (forced off)"
			} else {
				ps += " (auto)"
			}
			return []KV{{K: "ssid", V: ssid, C: sCol}, {K: "signal", V: sig}, {K: "address", V: ip},
				{K: "pwrsave", V: ps}, {K: "service", V: sh("systemctl is-active gf3-wifi")}}
		},
		Actions: func(a *App) []Act {
			ps := Act{Label: "Power save: force off", Cmd: "touch /etc/gf3-wifi-ps-off; gf3-wifi-ps",
				Note: []string{"Snappier ssh, more battery"}}
			if exists("/etc/gf3-wifi-ps-off") {
				ps = Act{Label: "Power save: auto", Cmd: "rm -f /etc/gf3-wifi-ps-off; gf3-wifi-ps",
					Note: []string{"On battery: saves power,", "ssh over Wi-Fi gets laggy"}}
			}
			return []Act{
				{Label: "Networks…", Fn: func(a *App) { a.Push(NewWifiNets(a)) }, Note: []string{"Scan, join, forget"}},
				{Label: "Reconnect", Cmd: "systemctl restart gf3-wifi", Note: []string{"Wi-Fi drops a few s;", "Wi-Fi ssh will drop."}},
				ps,
				{Label: "Last 20 log lines", Cmd: "journalctl -n 20 -o cat -u gf3-wifi -t gf3-wifi-ps", Pager: true},
			}
		},
	}
}

func modemPage() *Page {
	return &Page{
		Name: "Modem",
		State: func(a *App) string {
			if a.snap.ModemState == "running" {
				return "on"
			}
			return "off"
		},
		Read: func(a *App) []KV {
			kv := kvLines(runOut(20*time.Second, "gf3-modem", "status"))
			if len(kv) == 0 {
				kv = []KV{{K: "status", V: "gf3-modem not found", C: ColDim}}
			}
			return kv
		},
		Actions: func(a *App) []Act {
			start := Act{Label: "Start (~6 s)", Cmd: "gf3-modem start", Note: []string{"Boots the MSS; uses battery"}}
			if a.snap.ModemState == "running" {
				start = Act{Label: "Stop", Cmd: "gf3-modem stop"}
			}
			return []Act{start, {Label: "Last 20 log lines", Cmd: "journalctl -n 20 -o cat -u rmtfs -u tqftpserv", Pager: true}}
		},
	}
}

func sshPage() *Page {
	return &Page{
		Name:  "SSH",
		State: func(a *App) string { return onOff(a.snap.DropbearUp) },
		Read: func(a *App) []KV {
			peers := sshPeers()
			v := "none"
			if len(peers) > 0 {
				v = strings.Join(peers, ", ")
			}
			return []KV{{K: "server", V: "dropbear :22"}, {K: "state", V: sh("systemctl is-active dropbear")},
				{K: "usb", V: "root@172.16.42.1"}, {K: "wifi", V: "root@" + orDash(ifaceIPv4("wlan0"))},
				{K: "sessions", V: v, C: okIf(len(peers) > 0)}}
		},
		Actions: func(a *App) []Act {
			return []Act{
				{Label: "Kick all sessions", Confirm: true, Note: []string{"Ends every ssh session."},
					Cmd: "pkill -P \"$(systemctl show -p MainPID --value dropbear)\" dropbear; true"},
				{Label: "Restart dropbear", Confirm: true, Note: []string{"Sessions survive; new", "logins wait ~1 s."},
					Cmd: "systemctl restart dropbear"},
				{Label: "Last 20 log lines", Cmd: "journalctl -n 20 -o cat -u dropbear", Pager: true},
			}
		},
	}
}

func orDash(s string) string {
	if s == "" {
		return "—"
	}
	return s
}

const blPath = "/sys/class/backlight/backlight"

func displayPage() *Page {
	blanks := []int{15, 30, 60, 120, 300, 0}
	return &Page{
		Name: "Display",
		Read: func(a *App) []KV {
			bl := readTrim(blPath+"/brightness") + "/" + readTrim(blPath+"/max_brightness")
			lid := "not available"
			if a.lid != nil {
				lid = "found · " + onOff(a.set.LidLit)
			}
			return []KV{{K: "panel", V: "240×320 ST7789 (fb0)"}, {K: "bright", V: bl},
				{K: "lid", V: "closed blanks inner"}, {K: "outer", V: lid}}
		},
		Actions: func(a *App) []Act {
			b := "never"
			if a.set.BlankS > 0 {
				b = itoa(a.set.BlankS) + " s"
			}
			return []Act{
				{Label: "Screen off after ‹" + b + "›", Fn: func(a *App) {
					a.set.BlankS = blanks[(indexInt(blanks, a.set.BlankS)+1)%len(blanks)]
					a.saveSettings()
				}},
				{Label: "Brightness ‹" + readTrim(blPath+"/brightness") + "›", Fn: cycleBrightness},
				{Label: "Lid screen ‹" + onOff(a.set.LidLit) + "›", Fn: func(a *App) {
					a.set.LidLit = !a.set.LidLit
					a.saveSettings()
				}},
				{Label: "Screen off now", Fn: func(a *App) { a.setBlank(true) }},
			}
		},
	}
}

func indexInt(xs []int, v int) int {
	for i, x := range xs {
		if x == v {
			return i
		}
	}
	return 0
}

// cycleBrightness steps the inner backlight through 25/50/75/100 % of max.
func cycleBrightness(a *App) {
	mx, _ := strconv.Atoi(readTrim(blPath + "/max_brightness"))
	cur, _ := strconv.Atoi(readTrim(blPath + "/brightness"))
	if mx <= 0 {
		return
	}
	next := mx / 4
	for _, f := range []int{1, 2, 3, 4} {
		if v := mx * f / 4; v > cur {
			next = v
			break
		}
	}
	if cur >= mx {
		next = max(1, mx/4)
	}
	os.WriteFile(rp(blPath+"/brightness"), []byte(itoa(next)), 0644)
}

func t9Page() *Page {
	return &Page{
		Name: "Keypad & T9",
		Read: func(a *App) []KV {
			return []KV{{K: "mode", V: displayMode(a.set.T9Mode) + " (# cycles)"},
				{K: "timeout", V: itoa(a.t9cfg.TimeoutMS) + " ms"}, {K: "hold", V: itoa(a.t9cfg.HoldMS) + " ms → digit"},
				{K: "config", V: "/etc/gf3-t9.json"}}
		},
		Actions: func(a *App) []Act {
			return []Act{
				{Label: "Start mode ‹" + displayMode(a.set.T9Mode) + "›", Fn: func(a *App) {
					m := a.t9cfg.Modes
					i := 0
					for j, x := range m {
						if x == a.set.T9Mode {
							i = j
						}
					}
					a.set.T9Mode = m[(i+1)%len(m)]
					a.saveSettings()
				}},
				{Label: "Key test", Fn: func(a *App) { a.Push(&KeyTest{}) }},
			}
		},
	}
}

func timePage() *Page {
	return &Page{
		Name: "Time",
		Read: func(a *App) []KV {
			props := map[string]string{}
			for _, l := range strings.Split(sh("timedatectl show"), "\n") {
				if k, v, ok := strings.Cut(l, "="); ok {
					props[k] = v
				}
			}
			sync := props["NTPSynchronized"]
			col := uint16(ColOK)
			if sync != "yes" {
				col = ColWarn
			}
			return []KV{{K: "now", V: a.now().Format("Mon 2 Jan 15:04:05")}, {K: "zone", V: orDash(props["Timezone"])},
				{K: "ntp", V: orDash(props["NTP"])}, {K: "synced", V: orDash(sync), C: col}}
		},
		Actions: func(a *App) []Act {
			return []Act{
				{Label: "Sync now", Cmd: "systemctl restart systemd-timesyncd && sleep 2 && timedatectl show -p NTPSynchronized"},
				{Label: "Sync status", Cmd: "timedatectl timesync-status", Pager: true},
			}
		},
	}
}

func storagePage() *Page {
	return &Page{
		Name: "Storage",
		Read: func(a *App) []KV {
			var kv []KV
			for _, l := range strings.Split(sh("df -h / /data 2>/dev/null | tail -n +2"), "\n") {
				f := strings.Fields(l)
				if len(f) >= 6 {
					kv = append(kv, KV{K: f[5], V: f[2] + "/" + f[1] + " " + f[4]})
				}
			}
			kv = append(kv, KV{K: "journal", V: strings.TrimPrefix(firstLine(sh("journalctl --disk-usage 2>/dev/null | grep -o 'take up [^ ]*'")), "take up ")})
			return kv
		},
		Actions: func(a *App) []Act {
			return []Act{
				{Label: "Shrink journal to 4M", Cmd: "journalctl --vacuum-size=4M 2>&1 | tail -1"},
				{Label: "Clean apt cache", Cmd: "apt-get clean && echo done"},
				{Label: "Biggest dirs in /", Cmd: "du -xhd1 / 2>/dev/null | sort -h | tail -15", Pager: true},
			}
		},
	}
}

func aboutPage() *Page {
	return &Page{
		Name: "About",
		Read: func(a *App) []KV {
			return []KV{{K: "device", V: "Alcatel Go Flip 3"}, {K: "soc", V: "MSM8909"}, {K: "kernel", V: a.snap.Kernel},
				{K: "debian", V: orDash(readTrim("/etc/debian_version"))}, {K: "host", V: orDash(readTrim("/etc/hostname"))},
				{K: "uptime", V: uptimeStr()}}
		},
		Actions: func(a *App) []Act {
			return []Act{
				{Label: "Reboot", Confirm: true, Cmd: "systemctl reboot", Note: []string{"ssh drops; back in ~40 s"}},
			}
		},
	}
}

func systemPage() *Page {
	return &Page{
		Name: "System",
		Read: func(a *App) []KV {
			s := Gather()
			failed := 0
			for _, l := range strings.Split(sh("systemctl --failed --plain --no-legend"), "\n") {
				if strings.TrimSpace(l) != "" {
					failed++
				}
			}
			fcol := uint16(ColOK)
			if failed > 0 {
				fcol = ColAlert
			}
			return []KV{{K: "uptime", V: uptimeStr()}, {K: "load", V: readTrim("/proc/loadavg")},
				{K: "mem", V: itoa(s.MemUsedMB) + "/" + itoa(s.MemTotalMB) + " MB used"}, {K: "temp", V: maxTemp()},
				{K: "failed", V: itoa(failed) + " unit(s)", C: fcol}}
		},
		Actions: func(a *App) []Act {
			return []Act{
				{Label: "Failed units", Cmd: "systemctl --failed --plain --no-legend", Pager: true},
				{Label: "Top memory", Cmd: "ps -eo rss=,comm= --sort=-rss | head -16 | awk '{printf \"%6d %s\\n\", $1, $2}'", Pager: true},
				{Label: "Last 30 log lines", Cmd: "journalctl -n 30 -o short-monotonic --no-hostname", Pager: true},
			}
		},
	}
}

func maxTemp() string {
	zs, _ := filepath.Glob(rp("/sys/class/thermal/thermal_zone*/temp"))
	best := -1 << 30
	for _, z := range zs {
		if v, err := strconv.Atoi(strings.TrimSpace(readAbs(z))); err == nil && v > best {
			best = v
		}
	}
	if best == -1<<30 {
		return "—"
	}
	return itoa(best/1000) + " °C"
}

func powerPage() *Page {
	return &Page{
		Name:  "Power",
		State: func(a *App) string { return battStr(a.snap) },
		Read: func(a *App) []KV {
			var kv []KV
			ps, _ := filepath.Glob(rp("/sys/class/power_supply/*"))
			for _, p := range ps {
				name := filepath.Base(p)
				switch strings.TrimSpace(readAbs(p + "/type")) {
				case "Battery":
					kv = append(kv, KV{K: "battery", V: strings.TrimSpace(readAbs(p+"/capacity")) + "% " + strings.TrimSpace(readAbs(p+"/status"))})
					if uv, err := strconv.Atoi(strings.TrimSpace(readAbs(p + "/voltage_now"))); err == nil {
						kv = append(kv, KV{K: "voltage", V: strconv.FormatFloat(float64(uv)/1e6, 'f', 2, 64) + " V"})
					}
				default:
					if on := strings.TrimSpace(readAbs(p + "/online")); on != "" {
						kv = append(kv, KV{K: "charger", V: name + " " + map[string]string{"1": "online", "0": "offline"}[on], C: okIf(on == "1")})
					}
				}
			}
			return kv
		},
		Actions: func(a *App) []Act {
			return []Act{
				{Label: "Screen off", Fn: func(a *App) { a.setBlank(true) }},
				{Label: "Reboot", Confirm: true, Cmd: "systemctl reboot", Note: []string{"ssh drops; back in ~40 s"}},
				{Label: "Power off", Confirm: true, Cmd: "systemctl poweroff", Note: []string{"Hold END to power on."}},
			}
		},
	}
}

// ---------- Key test ----------

// KeyTest shows raw key events; the left soft key twice within a second leaves.
type KeyTest struct {
	log      []string
	lastMenu time.Time
}

func keyLabel(code int) string {
	if d := digitOf(code); d != 0 {
		return string(d)
	}
	switch code {
	case kSoftL:
		return "SOFT-L"
	case kSoftR:
		return "SOFT-R"
	case kKeyA:
		return "KEY_A"
	case kKeyB:
		return "KEY_B"
	case kStar:
		return "*"
	case kPound:
		return "#"
	case kBackspace:
		return "END"
	case kUp:
		return "UP"
	case kDown:
		return "DOWN"
	case kLeft:
		return "LEFT"
	case kRight:
		return "RIGHT"
	case kOK:
		return "OK"
	case kSend:
		return "SEND"
	case kCamera:
		return "CAMERA"
	}
	return "?"
}

func (t *KeyTest) Draw(a *App, c *Canvas) {
	header(a, c, "Key test")
	c.At(0, 1, " Left soft key twice: leave", ColDim)
	for i, l := range t.log {
		col := ColFg
		if i == len(t.log)-1 {
			col = ColWarn
		}
		c.At(0, 3+i, l, col)
	}
	c.InvRow(c.Rows()-1, softBar("", "", "", c.Cols()))
}

func (t *KeyTest) Key(a *App, k Key) {
	ev := map[int32]string{0: "up", 1: "down", 2: "rep"}[k.Val]
	t.log = append(t.log, fit(" "+fit(keyLabel(k.Code), 7)+" "+fit(ev, 5)+" code "+itoa(k.Code), 30))
	if len(t.log) > 15 {
		t.log = t.log[len(t.log)-15:]
	}
	if k.Code == kSoftL && k.Val == 1 {
		if a.now().Sub(t.lastMenu) < time.Second {
			a.Pop()
			return
		}
		t.lastMenu = a.now()
	}
}
