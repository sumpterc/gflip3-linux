// qmi-diag: DIAG over an rpmsg char device (/dev/rpmsgN, from rpmsg_chrdev-bound SMD channels).
//
//	qmi-diag listen DEV [seconds]          dump traffic for N s (default 3)
//	qmi-diag send DEV HEX [HEX ...]        write each HEX arg verbatim (no framing added),
//	                                       then dump responses for 2 s
//	qmi-diag sendf DEV OPCODE [BODYHEX]    build an HDLC frame (opcode+body, CRC-16/X-25
//	                                       little-endian, 7D-escape, 0x7E), write it, dump 2 s
//
// The read path is frame-aware: the received byte stream is split on 0x7E, each chunk is
// unescaped and its trailing CRC checked. Output:
//
//	tx   4: 00 78 f0 7e
//	frame 00 00 crc-ok  00 78 f0 ...        (opcode hex, body length decimal, unescaped bytes incl. CRC)
//	raw  12: ...  (crc mismatch: got xxxx want yyyy)   anything that is not a valid frame
//
// Hex dumps are truncated to 32 bytes plus a "... +N" count.
package qmi

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

const (
	hdlcFlag = 0x7E // frame terminator
	hdlcEsc  = 0x7D // escape: next byte is XORed with hdlcXor
	hdlcXor  = 0x20

	maxPending = 64 << 10 // unterminated bytes held before being flushed as raw
)

// sendf allowlist: read-only requests approved in the sign-off. State-changing commands are held.
var approvedOps = map[byte]string{
	0x00: "DIAG_VERNO_F",
	0x7C: "DIAG_EXT_BUILD_ID_F",
	0x1C: "DIAG_DIAG_VER_F",
}

// crc16 is CRC-16/X-25: poly 0x1021 reflected (0x8408), init 0xFFFF, refin/refout,
// xorout 0xFFFF; check("123456789") = 0x906E. Same function as QCSuper's
// crcmod.mkCrcFun(0x11021, initCrc=0, xorOut=0xFFFF) (crcmod's initCrc is pre-XORed with
// xorOut, rev defaults True) and the kernel diag_hdlc.c crc_ccitt_byte-from-0xFFFF-then-~.
func crc16(p []byte) uint16 {
	crc := uint16(0xFFFF)
	for _, b := range p {
		crc ^= uint16(b)
		for i := 0; i < 8; i++ {
			if crc&1 != 0 {
				crc = crc>>1 ^ 0x8408
			} else {
				crc >>= 1
			}
		}
	}
	return ^crc
}

// encodeFrame: payload, CRC appended little-endian, 0x7D/0x7E escaped, 0x7E terminator.
func encodeFrame(payload []byte) []byte {
	c := crc16(payload)
	raw := append(append([]byte(nil), payload...), byte(c), byte(c>>8))
	out := make([]byte, 0, len(raw)+4)
	for _, b := range raw {
		if b == hdlcFlag || b == hdlcEsc {
			out = append(out, hdlcEsc, b^hdlcXor)
		} else {
			out = append(out, b)
		}
	}
	return append(out, hdlcFlag)
}

// decodeFrame unescapes one chunk (terminator already stripped) and verifies the trailing CRC.
// It returns the unescaped bytes (payload + 2 CRC bytes) or why the chunk is not a valid frame.
func decodeFrame(chunk []byte) ([]byte, error) {
	u := make([]byte, 0, len(chunk))
	for i := 0; i < len(chunk); i++ {
		b := chunk[i]
		if b == hdlcEsc {
			i++
			if i == len(chunk) {
				return nil, errors.New("dangling escape")
			}
			b = chunk[i] ^ hdlcXor
		}
		u = append(u, b)
	}
	if len(u) < 3 {
		return nil, fmt.Errorf("short: %d bytes unescaped", len(u))
	}
	n := len(u) - 2
	got := uint16(u[n]) | uint16(u[n+1])<<8
	if want := crc16(u[:n]); got != want {
		return nil, fmt.Errorf("crc mismatch: got %04x want %04x", got, want)
	}
	return u, nil
}

func hexs(p []byte) string {
	if len(p) <= 32 {
		return fmt.Sprintf("% x", p)
	}
	return fmt.Sprintf("% x ... +%d", p[:32], len(p)-32)
}

func dump(tag string, p []byte) {
	fmt.Printf("%s %2d: %s\n", tag, len(p), hexs(p))
}

func dumpRaw(p []byte, why string) {
	fmt.Printf("raw %2d: %s  (%s)\n", len(p), hexs(p), why)
}

// deframer accumulates the byte stream across reads and emits one line per 0x7E-terminated chunk.
type deframer struct{ pend []byte }

func (d *deframer) feed(p []byte) {
	for _, b := range p {
		if b != hdlcFlag {
			d.pend = append(d.pend, b)
			if len(d.pend) >= maxPending {
				dumpRaw(d.pend, fmt.Sprintf("no terminator in %d bytes", len(d.pend)))
				d.pend = d.pend[:0]
			}
			continue
		}
		if len(d.pend) > 0 { // empty chunks (leading/doubled 0x7E) are ignored
			report(d.pend)
		}
		d.pend = d.pend[:0]
	}
}

func (d *deframer) flush() {
	if len(d.pend) > 0 {
		dumpRaw(d.pend, "unterminated at end of window")
		d.pend = d.pend[:0]
	}
}

func report(chunk []byte) {
	u, err := decodeFrame(chunk)
	if err != nil {
		dumpRaw(chunk, err.Error())
		return
	}
	fmt.Printf("frame %02x %02d crc-ok  %s\n", u[0], len(u)-3, hexs(u))
}

// readFrames reads for the full window d, deframing as bytes arrive.
func readFrames(f *os.File, d time.Duration) {
	if err := f.SetReadDeadline(time.Now().Add(d)); err != nil {
		// non-pollable fd: a read would block indefinitely, so don't start one
		fmt.Fprintln(os.Stderr, "set read deadline:", err)
		return
	}
	var df deframer
	// rpmsg_char returns one message per read() and drops what does not fit: read big.
	buf := make([]byte, 64<<10)
	for {
		n, err := f.Read(buf)
		if n > 0 {
			df.feed(buf[:n])
		}
		if err != nil {
			if !errors.Is(err, os.ErrDeadlineExceeded) {
				fmt.Fprintln(os.Stderr, "read:", err)
			}
			break
		}
	}
	df.flush()
}

func hexArg(s string) []byte {
	if len(s)%2 != 0 {
		fmt.Fprintln(os.Stderr, "odd-length hex")
		os.Exit(2)
	}
	b := make([]byte, len(s)/2)
	for i := range b {
		v, err := strconv.ParseUint(s[2*i:2*i+2], 16, 8)
		if err != nil {
			fmt.Fprintln(os.Stderr, "bad hex:", err)
			os.Exit(2)
		}
		b[i] = byte(v)
	}
	return b
}

func opArg(s string) byte {
	v, err := strconv.ParseUint(strings.TrimPrefix(strings.ToLower(s), "0x"), 16, 8)
	if err != nil {
		fmt.Fprintln(os.Stderr, "bad opcode (hex byte):", err)
		os.Exit(2)
	}
	return byte(v)
}

func usage() {
	fmt.Fprintln(os.Stderr, "usage: qmi-diag listen DEV [s] | send DEV HEX [HEX ...] | sendf DEV OPCODE [BODYHEX]")
	os.Exit(2)
}

func write(f *os.File, p []byte) {
	if _, err := f.Write(p); err != nil {
		fmt.Fprintln(os.Stderr, "write:", err)
		os.Exit(1)
	}
	dump("tx", p)
}

func Main() {
	if len(os.Args) < 3 {
		usage()
	}
	cmd, dev := os.Args[1], os.Args[2]

	// validate arguments before touching the device
	var frame []byte
	switch cmd {
	case "listen", "send":
	case "sendf":
		if len(os.Args) < 4 || len(os.Args) > 5 {
			usage()
		}
		op := opArg(os.Args[3])
		if _, ok := approvedOps[op]; !ok {
			fmt.Fprintf(os.Stderr, "opcode %02x not in approved set (00, 7c, 1c); use raw send only with sign-off\n", op)
			os.Exit(2)
		}
		payload := []byte{op}
		if len(os.Args) == 5 {
			payload = append(payload, hexArg(os.Args[4])...)
		}
		frame = encodeFrame(payload)
	default:
		fmt.Fprintln(os.Stderr, "unknown command:", cmd)
		os.Exit(2)
	}

	f, err := os.OpenFile(dev, os.O_RDWR, 0)
	if err != nil {
		fmt.Fprintln(os.Stderr, "open", dev, ":", err)
		os.Exit(1)
	}
	defer f.Close()

	switch cmd {
	case "listen":
		d := 3 * time.Second
		if len(os.Args) > 3 {
			if s, _ := strconv.Atoi(os.Args[3]); s > 0 {
				d = time.Duration(s) * time.Second
			}
		}
		readFrames(f, d)
	case "send":
		for _, h := range os.Args[3:] {
			write(f, hexArg(h))
		}
		readFrames(f, 2*time.Second)
	case "sendf":
		write(f, frame)
		readFrames(f, 2*time.Second)
	}
}
