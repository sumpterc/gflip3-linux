// gf3-box: one static binary for all Go Flip 3 tools, busybox-style (shares one Go runtime on disk and in
// the page cache).  The applet is picked by argv[0] (install symlinks: gf3-t9 -> gf3-box, ...) or by the
// first argument: `gf3-box gf3-lid --blank-min 1`.
package main

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"

	"gf3t9/applets/gnssprobe"
	"gf3t9/applets/lid"
	"gf3t9/applets/lidprobe"
	"gf3t9/applets/nasssp"
	"gf3t9/applets/padsim"
	"gf3t9/applets/qmi"
	"gf3t9/applets/qmiprobe"
	"gf3t9/applets/shell"
	"gf3t9/applets/vibrate"
)

var applets = map[string]func(){
	"gf3-t9":        t9Main,
	"gf3-lid":       lid.Main,
	"gf3-padsim":    padsim.Main,
	"qmi-nas-ssp":   nasssp.Main,
	"qmi-probe":     qmiprobe.Main,
	"qmi-diag":      qmi.Main,
	"gf3-gnssprobe": gnssprobe.Main,
	"gf3-shell":     shell.Main,
	"gf3-lidprobe":  lidprobe.Main,
	"gf3-vibrate":   vibrate.Main,
}

func main() {
	if f, ok := applets[filepath.Base(os.Args[0])]; ok {
		f()
		return
	}
	if len(os.Args) > 1 {
		if f, ok := applets[os.Args[1]]; ok {
			os.Args = os.Args[1:] // flag package and usage text see the applet name as argv[0]
			f()
			return
		}
	}
	names := make([]string, 0, len(applets))
	for n := range applets {
		names = append(names, n)
	}
	sort.Strings(names)
	fmt.Fprintf(os.Stderr, "usage: gf3-box APPLET [args]  (or symlink APPLET -> gf3-box)\napplets: %v\n", names)
	os.Exit(2)
}
