package qmi

import (
	"bytes"
	"testing"
)

func TestCRCCheckValue(t *testing.T) {
	if c := crc16([]byte("123456789")); c != 0x906E {
		t.Fatalf("X-25 check: got %04x want 906e", c)
	}
}

func TestFrames(t *testing.T) {
	for op, want := range map[byte][]byte{
		0x00: {0x00, 0x78, 0xf0, 0x7e},
		0x7C: {0x7c, 0x93, 0x49, 0x7e},
		0x1C: {0x1c, 0x95, 0x2a, 0x7e},
	} {
		if got := encodeFrame([]byte{op}); !bytes.Equal(got, want) {
			t.Errorf("op %02x: got % x want % x", op, got, want)
		}
	}
}

func TestEscapeRoundTrip(t *testing.T) {
	p := []byte{0x4b, 0x7e, 0x7d, 0x00, 0x5d, 0x5e}
	fr := encodeFrame(p)
	if bytes.IndexByte(fr[:len(fr)-1], hdlcFlag) >= 0 {
		t.Fatalf("unescaped 7e inside frame: % x", fr)
	}
	u, err := decodeFrame(fr[:len(fr)-1])
	if err != nil || !bytes.Equal(u[:len(u)-2], p) {
		t.Fatalf("round trip: % x err=%v", u, err)
	}
}
