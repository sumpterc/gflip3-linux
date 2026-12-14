// qmi: raw QMI over QRTR (AF_QIPCRTR), shared by the QMI probe applets.
// Port discovery via qrtr-lookup (node 0); framing is the QMI common header (7 bytes, little-endian).
// Ported from applets/nasssp (proven on-device). One-shot request/response; no persistent socket.
package qmi

import (
	"encoding/binary"
	"fmt"
	"math/rand"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

const afQIPCRTR = 42

// Timeout for a single request/response; scan() drops it to 1 s (fast-fail).
var Timeout = 5 * time.Second

var ports map[int]uint32 // service id -> port, parsed once from qrtr-lookup

// Node to address (qrtr-lookup "Node" column); default 0 (local). QRTR_NODE env override for probes.
func node() string {
	if n := os.Getenv("QRTR_NODE"); n != "" {
		return n
	}
	return "0"
}

func portFor(service int) (uint32, error) {
	if ports == nil {
		out, err := exec.Command("qrtr-lookup").Output()
		if err != nil {
			return 0, fmt.Errorf("qrtr-lookup: %w", err)
		}
		ports = map[int]uint32{}
		for _, l := range strings.Split(string(out), "\n") {
			f := strings.Fields(l)
			if len(f) < 5 || f[3] != node() {
				continue
			}
			s, _ := strconv.Atoi(f[0])
			p, _ := strconv.Atoi(f[4])
			if _, ok := ports[s]; !ok {
				ports[s] = uint32(p)
			}
		}
	}
	p, ok := ports[service]
	if !ok {
		return 0, fmt.Errorf("service %d not found (modem running?)", service)
	}
	return p, nil
}

func nodeU32() uint32 {
	n, _ := strconv.ParseUint(node(), 10, 32)
	return uint32(n)
}

// Request sends one QMI request (even msgID) to the service and returns the raw response.
func Request(service int, msgID uint16, tlvs []byte) ([]byte, error) {
	port, err := portFor(service)
	if err != nil {
		return nil, err
	}
	fd, err := syscall.Socket(afQIPCRTR, syscall.SOCK_DGRAM, 0)
	if err != nil {
		return nil, fmt.Errorf("socket(AF_QIPCRTR): %w", err)
	}
	defer syscall.Close(fd)
	tv := time.Duration(Timeout)
	syscall.SetsockoptTimeval(fd, syscall.SOL_SOCKET, syscall.SO_RCVTIMEO, rcvTimeout(tv))
	msg := make([]byte, 7, 7+len(tlvs))
	msg[0] = 0x00 // request
	binary.LittleEndian.PutUint16(msg[1:], uint16(rand.Intn(0xFFFE)+1))
	binary.LittleEndian.PutUint16(msg[3:], msgID)
	binary.LittleEndian.PutUint16(msg[5:], uint16(len(tlvs)))
	msg = append(msg, tlvs...)
	sa := make([]byte, 12) // struct sockaddr_qrtr { u16 family; u32 node; u32 port; } (pad after family)
	binary.LittleEndian.PutUint16(sa[0:], afQIPCRTR)
	binary.LittleEndian.PutUint32(sa[4:], nodeU32())
	binary.LittleEndian.PutUint32(sa[8:], port)
	if _, _, e := syscall.Syscall6(syscall.SYS_SENDTO, uintptr(fd), uintptr(unsafe.Pointer(&msg[0])), uintptr(len(msg)), 0,
		uintptr(unsafe.Pointer(&sa[0])), uintptr(len(sa))); e != 0 {
		return nil, fmt.Errorf("sendto: %v", e)
	}
	resp := make([]byte, 8192)
	// raw recvfrom with NULL address: syscall.Recvfrom would fail with EAFNOSUPPORT converting the
	// AF_QIPCRTR sender address into a Go Sockaddr (no such type in package syscall).
	r1, _, e := syscall.Syscall6(syscall.SYS_RECVFROM, uintptr(fd), uintptr(unsafe.Pointer(&resp[0])), uintptr(len(resp)), 0, 0, 0)
	if e != 0 {
		return nil, fmt.Errorf("recv: %v", e)
	}
	if int(r1) < 7 {
		return nil, fmt.Errorf("short response (n=%d)", r1)
	}
	return resp[:int(r1)], nil
}

// TLV appends one TLV (id, value) to b.
func TLV(b []byte, id byte, v []byte) []byte {
	t := []byte{id, 0, 0}
	binary.LittleEndian.PutUint16(t[1:], uint16(len(v)))
	return append(append(b, t...), v...)
}

func U8(v uint8) []byte   { return []byte{v} }
func U32(v uint32) []byte { b := make([]byte, 4); binary.LittleEndian.PutUint32(b, v); return b }
func U64(v uint64) []byte { b := make([]byte, 8); binary.LittleEndian.PutUint64(b, v); return b }

// EachTLV walks the TLVs of a QMI response.
func EachTLV(resp []byte, fn func(id byte, v []byte)) {
	ln := int(binary.LittleEndian.Uint16(resp[5:]))
	off := 7
	for off+3 <= 7+ln && off+3 <= len(resp) {
		id := resp[off]
		l := int(binary.LittleEndian.Uint16(resp[off+1:]))
		if off+3+l > len(resp) {
			break
		}
		fn(id, resp[off+3:off+3+l])
		off += 3 + l
	}
}

// Result extracts the QMI result/error TLVs (0x02 result u16, 0x03 error u16).
func Result(resp []byte) (res, errc uint16, ok bool) {
	EachTLV(resp, func(id byte, v []byte) {
		if len(v) < 2 {
			return
		}
		if id == 0x02 {
			res, ok = binary.LittleEndian.Uint16(v), true
		}
		if id == 0x03 {
			errc = binary.LittleEndian.Uint16(v)
		}
	})
	return
}

// TLVHex dumps the response TLVs compactly: "01=04:00000000 04=18:68656c..."
func TLVHex(resp []byte) string {
	var parts []string
	EachTLV(resp, func(id byte, v []byte) {
		parts = append(parts, fmt.Sprintf("%02x=%02x:%x", id, len(v), v))
	})
	return strings.Join(parts, " ")
}

// HexDump renders b as "0000 00 01 ..." lines.
func HexDump(b []byte) string {
	var s strings.Builder
	for off := 0; off < len(b); off += 16 {
		end := off + 16
		if end > len(b) {
			end = len(b)
		}
		fmt.Fprintf(&s, "%04x % x\n", off, b[off:end])
	}
	return s.String()
}

// rcvTimeout converts d for SO_RCVTIMEO; NsecToTimeval picks the field widths of the build target
// (32-bit on the phone, 64-bit on a build host running the tests).
func rcvTimeout(d time.Duration) *syscall.Timeval {
	tv := syscall.NsecToTimeval(int64(d))
	return &tv
}
