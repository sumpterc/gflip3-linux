package lidpanel

import (
	"os"
	"strings"
	"testing"
	"time"
)

func TestParse(t *testing.T) {
	c, err := Parse(strings.NewReader(`
# comment
size 128 128
offset 2 3
dc 20
init 01
delay 150
init 3a 05   # COLMOD
on 29
off 28
i2c 78b5000 64
bl-on 01 01
delay 5
bl-off 30 00
`))
	if err != nil {
		t.Fatal(err)
	}
	if c.OffX != 2 || c.OffY != 3 || c.DC != 20 || c.I2CAddr != 0x64 {
		t.Fatalf("%+v", c)
	}
	if len(c.Init) != 2 || c.Init[0].Cmd != 0x01 || c.Init[0].Delay != 150*time.Millisecond ||
		c.Init[1].Cmd != 0x3a || len(c.Init[1].Data) != 1 || c.Init[1].Data[0] != 0x05 {
		t.Fatalf("init %+v", c.Init)
	}
	if len(c.BLOn) != 1 || c.BLOn[0].Delay != 5*time.Millisecond || len(c.BLOff) != 1 {
		t.Fatalf("bl %+v %+v", c.BLOn, c.BLOff)
	}
}

func TestParseErrors(t *testing.T) {
	for _, s := range []string{"delay 5", "init zz", "bogus 1", "size 1"} {
		if _, err := Parse(strings.NewReader(s)); err == nil {
			t.Fatalf("%q should fail", s)
		}
	}
}

// The shipped config must parse.
func TestShippedConfig(t *testing.T) {
	f, err := os.Open("../../../rootfs/etc/gf3-shell/lid.conf")
	if err != nil {
		t.Skip(err)
	}
	defer f.Close()
	if _, err := Parse(f); err != nil {
		t.Fatal(err)
	}
}
