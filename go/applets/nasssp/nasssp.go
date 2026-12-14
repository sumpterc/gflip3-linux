// qmi-nas-ssp: raw QMI over QRTR: NAS Set System Selection Preference (0x0033) with the TLVs libqmi's CLI lacks.
// Go port of the round-14 Python tool (same flags, same output line).
//   qmi-nas-ssp [--usage voice|data] [--voice-domain cs-only|ps-only|cs-pref|ps-pref]
//               [--lte-bands 2,4,12] [--lte-bands-all] [--permanent]
// TLV ids from libqmi qmi-service-nas.json: 0x15 LTE band pref (u64), 0x17 change duration (u8, 0=power cycle),
// 0x21 usage pref (u32), 0x23 voice domain pref (u32).
package nasssp

import (
	"encoding/binary"
	"flag"
	"fmt"
	"math/rand"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"unsafe"
)

const afQIPCRTR = 42

func nasPort() uint32 {
	out, err := exec.Command("qrtr-lookup").Output()
	if err != nil {
		fail("qrtr-lookup: %v", err)
	}
	for _, l := range strings.Split(string(out), "\n") {
		f := strings.Fields(l)
		if len(f) >= 5 && f[0] == "3" && f[3] == "0" {
			p, _ := strconv.Atoi(f[4])
			return uint32(p)
		}
	}
	fail("NAS service not found (modem running?)")
	return 0
}

func fail(f string, a ...interface{}) { fmt.Fprintf(os.Stderr, f+"\n", a...); os.Exit(1) }

func tlv(t byte, v []byte) []byte {
	b := []byte{t, 0, 0}
	binary.LittleEndian.PutUint16(b[1:], uint16(len(v)))
	return append(b, v...)
}
func u8(v uint8) []byte   { return []byte{v} }
func u32(v uint32) []byte { b := make([]byte, 4); binary.LittleEndian.PutUint32(b, v); return b }
func u64(v uint64) []byte { b := make([]byte, 8); binary.LittleEndian.PutUint64(b, v); return b }

func Main() {
	usage := flag.String("usage", "", "voice|data")
	vd := flag.String("voice-domain", "", "cs-only|ps-only|cs-pref|ps-pref")
	bands := flag.String("lte-bands", "", "comma list of LTE bands 1-64")
	all := flag.Bool("lte-bands-all", false, "all legacy LTE bands 1..64")
	perm := flag.Bool("permanent", false, "persist (default: until power cycle)")
	flag.Parse()

	var tl []byte
	if *all {
		tl = append(tl, tlv(0x15, u64(^uint64(0)))...)
	} else if *bands != "" {
		var m uint64
		for _, s := range strings.Split(*bands, ",") {
			b, err := strconv.Atoi(strings.TrimSpace(s))
			if err != nil || b < 1 || b > 64 {
				fail("TLV 0x15 covers bands 1-64 (got %q)", s)
			}
			m |= 1 << uint(b-1)
		}
		tl = append(tl, tlv(0x15, u64(m))...)
	}
	dur := uint8(0)
	if *perm {
		dur = 1
	}
	tl = append(tl, tlv(0x17, u8(dur))...)
	if *usage != "" {
		v := map[string]uint32{"voice": 1, "data": 2}[*usage]
		if v == 0 {
			fail("--usage voice|data")
		}
		tl = append(tl, tlv(0x21, u32(v))...)
	}
	if *vd != "" {
		v, ok := map[string]uint32{"cs-only": 0, "ps-only": 1, "cs-pref": 2, "ps-pref": 3}[*vd]
		if !ok {
			fail("--voice-domain cs-only|ps-only|cs-pref|ps-pref")
		}
		tl = append(tl, tlv(0x23, u32(v))...)
	}

	txn := uint16(rand.Intn(0xFFFE) + 1)
	msg := make([]byte, 7, 7+len(tl))
	msg[0] = 0x00 // request
	binary.LittleEndian.PutUint16(msg[1:], txn)
	binary.LittleEndian.PutUint16(msg[3:], 0x0033)
	binary.LittleEndian.PutUint16(msg[5:], uint16(len(tl)))
	msg = append(msg, tl...)

	fd, err := syscall.Socket(afQIPCRTR, syscall.SOCK_DGRAM, 0)
	if err != nil {
		fail("socket(AF_QIPCRTR): %v", err)
	}
	defer syscall.Close(fd)
	syscall.SetsockoptTimeval(fd, syscall.SOL_SOCKET, syscall.SO_RCVTIMEO, &syscall.Timeval{Sec: 10})
	sa := make([]byte, 12) // struct sockaddr_qrtr { u16 family; u32 node; u32 port; } (pad after family)
	binary.LittleEndian.PutUint16(sa[0:], afQIPCRTR)
	binary.LittleEndian.PutUint32(sa[4:], 0)
	binary.LittleEndian.PutUint32(sa[8:], nasPort())
	if _, _, e := syscall.Syscall6(syscall.SYS_SENDTO, uintptr(fd), uintptr(unsafe.Pointer(&msg[0])), uintptr(len(msg)),
		0, uintptr(unsafe.Pointer(&sa[0])), uintptr(len(sa))); e != 0 {
		fail("sendto: %v", e)
	}
	resp := make([]byte, 4096)
	// raw recvfrom with NULL address: syscall.Recvfrom would fail with EAFNOSUPPORT converting the
	// AF_QIPCRTR sender address into a Go Sockaddr (no such type in package syscall).
	r1, _, e := syscall.Syscall6(syscall.SYS_RECVFROM, uintptr(fd), uintptr(unsafe.Pointer(&resp[0])), uintptr(len(resp)), 0, 0, 0)
	n := int(r1)
	if e != 0 || n < 7 {
		fail("recv: %v (n=%d)", e, n)
	}
	rtxn := binary.LittleEndian.Uint16(resp[1:])
	mid := binary.LittleEndian.Uint16(resp[3:])
	ln := int(binary.LittleEndian.Uint16(resp[5:]))
	res, errc, have := uint16(1), "?", false
	for off := 7; off+3 <= 7+ln && off+3 <= n; {
		t := resp[off]
		l := int(binary.LittleEndian.Uint16(resp[off+1:]))
		if t == 0x02 && off+7 <= n {
			res = binary.LittleEndian.Uint16(resp[off+3:])
			errc = strconv.Itoa(int(binary.LittleEndian.Uint16(resp[off+5:])))
			have = true
		}
		off += 3 + l
	}
	r := "FAILURE"
	if have && res == 0 {
		r = "SUCCESS"
	}
	fmt.Printf("NAS 0x0033 txn=%d msg=0x%04x result=%s error=%s\n", rtxn, mid, r, errc)
}
