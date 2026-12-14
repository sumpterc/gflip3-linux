package shell

// Sound (Apps › Sound, Settings › Sound): onboard audio on/off, output route, volume, mic, test tone,
// notification vibrate/sound.  Recorder (Apps › Recorder): WAV memos in /root/rec, played back with aplay.
// Everything goes through gf3-audio; onboard audio needs the modem (QDSP6), so "on" costs battery.

import (
	"os"
	"sort"
	"strings"
	"syscall"
	"time"

	"gf3t9/internal/dev"
)

const recDir = "/root/rec"

const swHeadphoneInsert = 2

// jackIn reads SW_HEADPHONE_INSERT from the card's jack input device.
func jackIn() bool {
	p := dev.FindByName("gflip3 Headset Jack")
	if p == "" {
		return false
	}
	fd, err := syscall.Open(p, syscall.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return false
	}
	defer syscall.Close(fd)
	in, _ := dev.SwitchState(fd, swHeadphoneInsert)
	return in
}

// audioStatus parses `gf3-audio status` (key=value lines).
func audioStatus() map[string]string {
	m := map[string]string{}
	if root != "" {
		return map[string]string{"state": "on", "active": "speaker", "jack": "out", "route": "auto",
			"mic": "handset", "volume": "80", "modem": "running"}
	}
	for _, l := range strings.Split(runOut(5*time.Second, "gf3-audio", "status"), "\n") {
		if k, v, ok := strings.Cut(l, "="); ok {
			m[k] = v
		}
	}
	return m
}

var routes = []string{"auto", "speaker", "headphones", "earpiece"}

func nextOf(list []string, cur string) string {
	for i, v := range list {
		if v == cur {
			return list[(i+1)%len(list)]
		}
	}
	return list[0]
}

func soundPage() *Page {
	var st map[string]string
	return &Page{
		Name:  "Sound",
		State: func(a *App) string { return onOff(a.snap.AudioOn) },
		Read: func(a *App) []KV {
			st = audioStatus()
			on := st["state"] == "on"
			kv := []KV{}
			if on {
				out := st["active"]
				if st["route"] == "auto" {
					out += " (auto)"
				}
				kv = append(kv, KV{K: "audio", V: "on · modem DSP", C: ColOK}, KV{K: "output", V: out})
				jack := "unplugged"
				if st["jack"] == "in" {
					jack = "headphones in"
				}
				kv = append(kv, KV{K: "jack", V: jack})
			} else {
				kv = append(kv, KV{K: "audio", V: "off", C: ColDim}, KV{K: "output", V: st["route"] + " when on"})
			}
			kv = append(kv, KV{K: "volume", V: st["volume"] + "%  (side keys)"}, KV{K: "mic", V: st["mic"]})
			if b := a.snap.Bt; b.connected() > 0 {
				for _, d := range b.Devs {
					if d.Connected && (d.kind() == "headset" || d.kind() == "speaker") {
						kv = append(kv, KV{K: "bt audio", V: d.label(), C: ColOK})
						break
					}
				}
			}
			return kv
		},
		Actions: func(a *App) []Act {
			if st == nil {
				st = map[string]string{}
			}
			power := Act{Label: "Turn on", Cmd: "gf3-audio on", Note: []string{"Starts the modem DSP (~10 s);", "uses battery while on"}}
			if a.snap.AudioOn {
				power = Act{Label: "Turn off", Cmd: "gf3-audio off", Note: []string{"Stops the modem if Sound started it"}}
			}
			route := orStr(st["route"], "auto")
			mic := orStr(st["mic"], "handset")
			vib, snd := onOff(a.set.Vibrate), onOff(a.set.Sounds)
			acts := []Act{power,
				{Label: "Output ‹" + route + "›", Cmd: "gf3-audio route " + nextOf(routes, route)},
				{Label: "Mic ‹" + mic + "›", Cmd: "gf3-audio mic " + nextOf([]string{"handset", "headset"}, mic)},
				{Label: "Test tone", Cmd: "gf3-audio tone"},
				{Label: "Notify vibrate ‹" + vib + "›", Fn: func(a *App) { a.set.Vibrate = !a.set.Vibrate; a.saveSettings() }},
				{Label: "Notify sound ‹" + snd + "›", Fn: func(a *App) { a.set.Sounds = !a.set.Sounds; a.saveSettings() },
					Note: []string{"Beeps only while audio is on"}},
			}
			if a.snap.Bt.connected() > 0 {
				acts = append(acts, Act{Label: "Test tone on Bluetooth", Cmd: "aplay -q -D bluealsa /usr/local/share/gf3/tone.wav"})
			}
			return acts
		},
	}
}

func orStr(s, d string) string {
	if s == "" {
		return d
	}
	return s
}

// ---------- Recorder ----------

type Recorder struct {
	*List
	recording bool
	started   time.Time
	cancel    func()
	status    string
}

func NewRecorder(a *App) *Recorder {
	r := &Recorder{}
	r.List = &List{Title: "Recorder", Soft: [3]string{"Back", "Open", "Record"}, Items: r.items,
		OnF2: func(a *App, l *List) { r.toggle(a) }}
	return r
}

type recFile struct {
	name string
	size int64
	mod  time.Time
}

func recordings() []recFile {
	ents, _ := os.ReadDir(rp(recDir))
	var out []recFile
	for _, e := range ents {
		if !strings.HasSuffix(e.Name(), ".wav") {
			continue
		}
		if fi, err := e.Info(); err == nil {
			out = append(out, recFile{e.Name(), fi.Size(), fi.ModTime()})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].mod.After(out[j].mod) })
	return out
}

func (r *Recorder) items(a *App) []Item {
	its := []Item{{Num: "1", Name: "● New recording", Desc: " OK or F2 starts / stops",
		Open: func(a *App) { r.toggle(a) }}}
	for _, f := range recordings() {
		f := f
		secs := int(f.size / (48000 * 2)) // mono S16 48 kHz
		its = append(its, Item{Name: strings.TrimSuffix(f.name, ".wav"), Val: itoa(secs) + " s",
			Desc: " " + f.mod.Format("Jan 2 15:04") + " · OK: play / delete",
			Open: func(a *App) { a.Push(recPage(f.name)) }})
	}
	return its
}

func (r *Recorder) toggle(a *App) {
	if r.recording {
		if r.cancel != nil {
			r.cancel() // SIGTERM: arecord finishes the WAV header
		}
		return
	}
	if !a.snap.AudioOn {
		r.status = "audio is off · Apps › Sound › Turn on"
		return
	}
	os.MkdirAll(recDir, 0755)
	name := time.Now().Format("2006-01-02_150405") + ".wav"
	r.recording, r.started, r.status = true, a.now(), ""
	r.cancel = a.Exec("arecord -q -D default -f S16_LE -r 48000 -c 1 -d 600 "+recDir+"/"+name, func(res *RunResult) {
		r.recording = false
		if fi, err := os.Stat(rp(recDir + "/" + name)); err == nil && fi.Size() > 44 {
			r.status = "saved " + name
		} else {
			r.status = "arecord: " + firstLine(res.Out)
		}
	})
}

func (r *Recorder) Close(a *App) {
	if r.recording && r.cancel != nil {
		r.cancel()
	}
}

func (r *Recorder) Draw(a *App, c *Canvas) {
	r.List.Hint = ""
	if r.status != "" {
		r.List.Hint = " " + r.status
	}
	if r.recording {
		el := a.now().Sub(r.started)
		r.List.Hint = " ● REC " + dur(el) + " · OK/F2 stops"
	}
	r.List.Draw(a, c)
}

func recPage(name string) *Page {
	path := recDir + "/" + name
	return &Page{
		Name: "Recording",
		Read: func(a *App) []KV {
			kv := []KV{{K: "file", V: name}}
			if fi, err := os.Stat(rp(path)); err == nil {
				kv = append(kv, KV{K: "length", V: itoa(int(fi.Size()/(48000*2))) + " s"},
					KV{K: "size", V: humanSize(fi.Size())})
			}
			return kv
		},
		Actions: func(a *App) []Act {
			acts := []Act{{Label: "Play", Cmd: "aplay -q -D default " + path}}
			if a.snap.Bt.connected() > 0 {
				acts = append(acts, Act{Label: "Play on Bluetooth", Cmd: "aplay -q -D bluealsa " + path})
			}
			return append(acts, Act{Label: "Delete", Confirm: true, Fn: func(a *App) {
				os.Remove(rp(path))
				a.Pop()
			}})
		},
	}
}
