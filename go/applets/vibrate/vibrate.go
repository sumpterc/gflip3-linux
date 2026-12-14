// gf3-vibrate: run the PM8909 vibration motor.  Args are alternating on/off times in ms
// (default 200): `gf3-vibrate 80 120 80` = two short pulses.
package vibrate

import (
	"fmt"
	"os"
	"strconv"
	"time"

	"gf3t9/internal/dev"
)

func Main() {
	args := os.Args[1:]
	if len(args) == 0 {
		args = []string{"200"}
	}
	for i, a := range args {
		ms, err := strconv.Atoi(a)
		if err != nil || ms < 0 || ms > 5000 {
			fmt.Fprintln(os.Stderr, "usage: gf3-vibrate [on_ms [off_ms on_ms ...]]  (0-5000 each)")
			os.Exit(2)
		}
		d := time.Duration(ms) * time.Millisecond
		if i%2 == 1 {
			time.Sleep(d)
			continue
		}
		if err := dev.Vibrate(d); err != nil {
			fmt.Fprintln(os.Stderr, "gf3-vibrate:", err)
			os.Exit(1)
		}
	}
}
