// gf3-gnssprobe: start a standalone GNSS session on the modem via raw QMI LOC over QRTR (one socket, so the
// QRTR client lives for the whole session - qmicli can't do start+follow in one process), print NMEA and
// position indications for -t, then stop.  Message ids from libqmi qmi-service-loc.json:
// 0x0021 Register Events (TLV1 u64 mask), 0x0022 Start (TLV1 session u8, 0x10 recurrence u32, 0x11 accuracy u32,
// 0x13 min interval ms u32), 0x0023 Stop (TLV1 session u8); ind 0x0024 Position Report, 0x0025 SV info, 0x0026 NMEA.
package gnssprobe

import (
	"encoding/binary"
	"flag"
	"fmt"
	"math"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

const afQIPCRTR = 42

func fail(f string, a ...interface{}) { fmt.Fprintf(os.Stderr, f+"\n", a...); os.Exit(1) }

func svcPort(svc string) uint32 {
	out, err := exec.Command("qrtr-lookup").Output()
	if err != nil {
		fail("qrtr-lookup: %v", err)
	}
	for _, l := range strings.Split(string(out), "\n") {
		f := strings.Fields(l)
		if len(f) >= 5 && f[0] == svc && f[3] == "0" {
			p, _ := strconv.Atoi(f[4])
			return uint32(p)
		}
	}
	fail("service %s not found (modem running?)", svc)
	return 0
}

func tlv(t byte, v []byte) []byte {
	b := []byte{t, 0, 0}
	binary.LittleEndian.PutUint16(b[1:], uint16(len(v)))
	return append(b, v...)
}
func u8(v uint8) []byte   { return []byte{v} }
func u32(v uint32) []byte { b := make([]byte, 4); binary.LittleEndian.PutUint32(b, v); return b }
func u64(v uint64) []byte { b := make([]byte, 8); binary.LittleEndian.PutUint64(b, v); return b }

type conn struct {
	fd  int
	sa  []byte
	txn uint16
}

func (c *conn) send(msgID uint16, tl []byte) {
	c.txn++
	m := make([]byte, 7, 7+len(tl))
	binary.LittleEndian.PutUint16(m[1:], c.txn)
	binary.LittleEndian.PutUint16(m[3:], msgID)
	binary.LittleEndian.PutUint16(m[5:], uint16(len(tl)))
	m = append(m, tl...)
	if _, _, e := syscall.Syscall6(syscall.SYS_SENDTO, uintptr(c.fd), uintptr(unsafe.Pointer(&m[0])), uintptr(len(m)),
		0, uintptr(unsafe.Pointer(&c.sa[0])), uintptr(len(c.sa))); e != 0 {
		fail("sendto: %v", e)
	}
}

// recv returns (flags, msgID, tlvs) or ok=false on timeout.
func (c *conn) recv() (byte, uint16, map[byte][]byte, bool) {
	b := make([]byte, 8192)
	r1, _, e := syscall.Syscall6(syscall.SYS_RECVFROM, uintptr(c.fd), uintptr(unsafe.Pointer(&b[0])), uintptr(len(b)), 0, 0, 0)
	n := int(r1)
	if e != 0 || n < 7 {
		return 0, 0, nil, false
	}
	t := map[byte][]byte{}
	ln := int(binary.LittleEndian.Uint16(b[5:]))
	for off := 7; off+3 <= 7+ln && off+3 <= n; {
		l := int(binary.LittleEndian.Uint16(b[off+1:]))
		if off+3+l > n {
			break
		}
		t[b[off]] = b[off+3 : off+3+l]
		off += 3 + l
	}
	return b[0], binary.LittleEndian.Uint16(b[3:]), t, true
}

func result(t map[byte][]byte) string {
	if r, ok := t[0x02]; ok && len(r) >= 4 {
		if binary.LittleEndian.Uint16(r) == 0 {
			return "SUCCESS"
		}
		return fmt.Sprintf("FAILURE error=%d", binary.LittleEndian.Uint16(r[2:]))
	}
	return "?"
}

func f64(b []byte) float64 { return math.Float64frombits(binary.LittleEndian.Uint64(b)) }
func f32(b []byte) float32 { return math.Float32frombits(binary.LittleEndian.Uint32(b)) }

func Main() {
	dur := flag.Duration("t", 120*time.Second, "how long to listen")
	nmea := flag.Bool("nmea", true, "print NMEA sentences")
	flag.Parse()

	fd, err := syscall.Socket(afQIPCRTR, syscall.SOCK_DGRAM, 0)
	if err != nil {
		fail("socket: %v", err)
	}
	defer syscall.Close(fd)
	syscall.SetsockoptTimeval(fd, syscall.SOL_SOCKET, syscall.SO_RCVTIMEO, &syscall.Timeval{Sec: 2})
	sa := make([]byte, 12)
	binary.LittleEndian.PutUint16(sa[0:], afQIPCRTR)
	binary.LittleEndian.PutUint32(sa[8:], svcPort("16"))
	c := &conn{fd: fd, sa: sa}

	call := func(id uint16, tl []byte, name string) {
		c.send(id, tl)
		for i := 0; i < 5; i++ {
			fl, mid, t, ok := c.recv()
			if ok && fl == 2 && mid == id {
				fmt.Printf("%s: %s\n", name, result(t))
				return
			}
		}
		fmt.Printf("%s: no response\n", name)
	}
	call(0x0021, tlv(0x01, u64(1<<0|1<<1|1<<2)), "register events (position, sv, nmea)")
	call(0x0022, append(append(append(tlv(0x01, u8(1)), tlv(0x10, u32(1))...), tlv(0x11, u32(3))...), tlv(0x13, u32(1000))...), "start session 1 (periodic 1 s, high accuracy)")
	defer call(0x0023, tlv(0x01, u8(1)), "stop session 1")

	t0 := time.Now()
	counts := map[uint16]int{}
	for time.Since(t0) < *dur {
		fl, mid, t, ok := c.recv()
		if !ok || fl != 4 {
			continue
		}
		counts[mid]++
		el := time.Since(t0).Seconds()
		switch mid {
		case 0x0026:
			if *nmea {
				fmt.Printf("%6.1f NMEA %s\n", el, strings.TrimSpace(strings.TrimRight(string(t[0x01]), "\x00")))
			}
		case 0x0024:
			st := uint32(99)
			if v := t[0x01]; len(v) >= 4 {
				st = binary.LittleEndian.Uint32(v)
			}
			s := fmt.Sprintf("%6.1f POS status=%d", el, st)
			if v := t[0x10]; len(v) == 8 {
				s += fmt.Sprintf(" lat=%.6f", f64(v))
			}
			if v := t[0x11]; len(v) == 8 {
				s += fmt.Sprintf(" lon=%.6f", f64(v))
			}
			if v := t[0x12]; len(v) == 4 {
				s += fmt.Sprintf(" hunc=%.0fm", f32(v))
			}
			fmt.Println(s)
		}
	}
	fmt.Printf("indications seen: %v\n", counts)
}
