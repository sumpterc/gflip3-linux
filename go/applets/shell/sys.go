package shell

import (
	"bufio"
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// Snapshot is the cheap system state shown on Home, the lid and list values. Gathered off the UI goroutine.
type Snapshot struct {
	At          time.Time
	WifiSSID    string
	WifiDBm     int // 0 = unknown
	WifiIP      string
	ShareOn     bool
	UsbCarrier  bool
	ModemState  string // "offline", "running", "" = no remoteproc
	SSHSessions []string
	MemUsedMB   int
	MemTotalMB  int
	Load1       string
	BattPct     int // -1 unknown
	Charging    bool
	DiskPct     int
	Kernel      string
	DropbearUp  bool
	Bt          btInfo
	AudioOn     bool // onboard card present (gf3-audio on)
	Jack        bool // headphones plugged (only known while AudioOn)
	Volume      int  // gf3-audio volume %, persisted
}

// root lets tests and --render point the readers at a fake tree; "" = real system.
var root = ""

func rp(p string) string { return root + p }

func readTrim(p string) string {
	b, err := os.ReadFile(rp(p))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func exists(p string) bool { _, err := os.Stat(rp(p)); return err == nil }

// runOut runs a command with a timeout and returns trimmed stdout (errors → "").
func runOut(timeout time.Duration, name string, args ...string) string {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	out, _ := exec.CommandContext(ctx, name, args...).Output()
	return strings.TrimSpace(string(out))
}

func Gather() Snapshot {
	s := Snapshot{At: time.Now(), BattPct: -1}
	s.WifiSSID, s.WifiDBm = wifiLink()
	s.WifiIP = ifaceIPv4("wlan0")
	s.ShareOn = exists("/run/systemd/network/10-usb-gadget.network.d/share.conf")
	s.UsbCarrier = readTrim("/sys/class/net/usb0/carrier") == "1"
	s.ModemState = modemState()
	s.SSHSessions = sshPeers()
	s.MemUsedMB, s.MemTotalMB = memInfo()
	if f := strings.Fields(readTrim("/proc/loadavg")); len(f) > 0 {
		s.Load1 = f[0]
	}
	s.BattPct, s.Charging = battery()
	var st syscall.Statfs_t
	if syscall.Statfs(rp("/"), &st) == nil && st.Blocks > 0 {
		s.DiskPct = int(100 - st.Bavail*100/st.Blocks)
	}
	var u syscall.Utsname
	if syscall.Uname(&u) == nil {
		s.Kernel = cstr(u.Release[:])
	}
	s.DropbearUp = procRunning("dropbear")
	s.Bt = btRead()
	s.AudioOn = strings.Contains(readTrim("/proc/asound/cards"), "[gflip3")
	if s.AudioOn {
		s.Jack = jackIn()
	}
	s.Volume = 80
	if v, err := strconv.Atoi(readTrim("/var/lib/gf3-audio/volume")); err == nil {
		s.Volume = v
	}
	return s
}

func cstr[T int8 | uint8](b []T) string {
	out := make([]byte, 0, len(b))
	for _, c := range b {
		if c == 0 {
			break
		}
		out = append(out, byte(c))
	}
	return string(out)
}

// wifiLink: SSID from `iw dev wlan0 link`, level from /proc/net/wireless (fallback: iw's "signal:").
func wifiLink() (string, int) {
	ssid, dbm := "", 0
	for _, l := range strings.Split(runOut(2*time.Second, "iw", "dev", "wlan0", "link"), "\n") {
		l = strings.TrimSpace(l)
		if v, ok := strings.CutPrefix(l, "SSID: "); ok {
			ssid = v
		}
		if v, ok := strings.CutPrefix(l, "signal: "); ok {
			fmt.Sscanf(v, "%d", &dbm)
		}
	}
	if dbm == 0 {
		for _, l := range strings.Split(readTrim("/proc/net/wireless"), "\n") {
			f := strings.Fields(l)
			if len(f) >= 4 && strings.TrimSuffix(f[0], ":") == "wlan0" {
				v, _ := strconv.ParseFloat(strings.TrimSuffix(f[3], "."), 64)
				dbm = int(v)
			}
		}
	}
	return ssid, dbm
}

// wifiBars: 0..3 from dBm.
func wifiBars(dbm int, ssid string) int {
	switch {
	case ssid == "" && dbm == 0:
		return 0
	case dbm == 0 || dbm >= -60:
		return 3
	case dbm >= -72:
		return 2
	default:
		return 1
	}
}

func ifaceIPv4(name string) string {
	ifc, err := net.InterfaceByName(name)
	if err != nil {
		return ""
	}
	addrs, _ := ifc.Addrs()
	for _, a := range addrs {
		if ipn, ok := a.(*net.IPNet); ok && ipn.IP.To4() != nil {
			return ipn.IP.String()
		}
	}
	return ""
}

func ifaceCIDR(name string) string {
	ifc, err := net.InterfaceByName(name)
	if err != nil {
		return ""
	}
	addrs, _ := ifc.Addrs()
	for _, a := range addrs {
		if ipn, ok := a.(*net.IPNet); ok && ipn.IP.To4() != nil {
			return a.String()
		}
	}
	return ""
}

func modemState() string {
	ms, _ := filepath.Glob(rp("/sys/class/remoteproc/remoteproc*"))
	for _, m := range ms {
		if strings.TrimSpace(readAbs(m+"/name")) == "4080000.remoteproc" {
			return strings.TrimSpace(readAbs(m + "/state"))
		}
	}
	return ""
}

func readAbs(p string) string { b, _ := os.ReadFile(p); return string(b) }

// sshPeers lists remote addresses of established TCP connections to local port 22 (IPv4 + IPv6),
// shown as hostnames from /etc/hosts when known.
func sshPeers() []string {
	var out []string
	hosts := hostsByIP()
	for _, f := range []string{"/proc/net/tcp", "/proc/net/tcp6"} {
		fh, err := os.Open(rp(f))
		if err != nil {
			continue
		}
		sc := bufio.NewScanner(fh)
		sc.Scan()
		for sc.Scan() {
			x := strings.Fields(sc.Text())
			if len(x) < 4 || x[3] != "01" || !strings.HasSuffix(x[1], ":0016") {
				continue
			}
			ip := hexIP(strings.Split(x[2], ":")[0])
			if h, ok := hosts[ip]; ok {
				ip = h
			}
			out = append(out, ip)
		}
		fh.Close()
	}
	return out
}

func hexIP(h string) string {
	b := make([]byte, len(h)/2)
	for i := range b {
		v, _ := strconv.ParseUint(h[2*i:2*i+2], 16, 8)
		b[i] = byte(v)
	}
	// /proc/net/tcp stores each 32-bit word in host (little-endian) order.
	for i := 0; i+4 <= len(b); i += 4 {
		b[i], b[i+1], b[i+2], b[i+3] = b[i+3], b[i+2], b[i+1], b[i]
	}
	ip := net.IP(b)
	if v4 := ip.To4(); v4 != nil {
		return v4.String()
	}
	return ip.String()
}

func hostsByIP() map[string]string {
	m := map[string]string{}
	for _, l := range strings.Split(readTrim("/etc/hosts"), "\n") {
		f := strings.Fields(l)
		if len(f) >= 2 && !strings.HasPrefix(f[0], "#") {
			if _, ok := m[f[0]]; !ok {
				m[f[0]] = f[1]
			}
		}
	}
	return m
}

func memInfo() (used, total int) {
	var tot, avail int
	for _, l := range strings.Split(readTrim("/proc/meminfo"), "\n") {
		f := strings.Fields(l)
		if len(f) < 2 {
			continue
		}
		v, _ := strconv.Atoi(f[1])
		switch f[0] {
		case "MemTotal:":
			tot = v
		case "MemAvailable:":
			avail = v
		}
	}
	return (tot - avail) / 1024, tot / 1024
}

// battery: first power_supply of type Battery.
func battery() (int, bool) {
	ps, _ := filepath.Glob(rp("/sys/class/power_supply/*"))
	pct, chg := -1, false
	for _, p := range ps {
		switch strings.TrimSpace(readAbs(p + "/type")) {
		case "Battery":
			if v, err := strconv.Atoi(strings.TrimSpace(readAbs(p + "/capacity"))); err == nil && pct < 0 {
				pct = v
			}
			if st := strings.TrimSpace(readAbs(p + "/status")); st == "Charging" || st == "Full" {
				chg = true
			}
		case "USB", "Mains":
			if strings.TrimSpace(readAbs(p+"/online")) == "1" {
				chg = true
			}
		}
	}
	return pct, chg
}

func procRunning(comm string) bool {
	ds, _ := filepath.Glob(rp("/proc/[0-9]*/comm"))
	for _, d := range ds {
		if strings.TrimSpace(readAbs(d)) == comm {
			return true
		}
	}
	return false
}

func uptimeStr() string {
	f := strings.Fields(readTrim("/proc/uptime"))
	if len(f) == 0 {
		return "?"
	}
	v, _ := strconv.ParseFloat(f[0], 64)
	return dur(time.Duration(v) * time.Second)
}

func dur(d time.Duration) string {
	s := int(d.Seconds())
	switch {
	case s >= 86400:
		return fmt.Sprintf("%d d %d h", s/86400, s%86400/3600)
	case s >= 3600:
		return fmt.Sprintf("%d h %d min", s/3600, s%3600/60)
	case s >= 60:
		return fmt.Sprintf("%d min", s/60)
	default:
		return fmt.Sprintf("%d s", s)
	}
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}
