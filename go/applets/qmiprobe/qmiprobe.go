// qmi-probe: raw QMI service scanner over QRTR (AF_QIPCRTR) — enumerates QMI services exposed by the modem.
//
//	qmi-probe list                      full qrtr-lookup dump (all nodes)
//	qmi-probe getver <service>          QMI GET_VERSION_INFO (MID 0x0000)
//	qmi-probe scan <service> [maxmid]   even MIDs 2..maxmid (default 128): empty request, classify
//	qmi-probe raw <service> <mid> [tlvhex]  arbitrary request (mid/tlvhex base 16); result + TLVs
//
// Error names: 0x0004 = ME_NOT_SUPPORTED (MID unknown), 0x000A = INVALID_PARAMETER (MID known,
// args required). Unknown MIDs during a scan are expected; the interesting ones are ok/invalid-param.
package qmiprobe

import (
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"time"

	"gf3t9/internal/qmi"
)

func errName(e uint16) string {
	switch e {
	case 0x0000:
		return "SUCCESS"
	case 0x0001:
		return "GENERIC"
	case 0x0002:
		return "INVALID_VID"
	case 0x0004:
		return "ME_NOT_SUPPORTED"
	case 0x000A:
		return "INVALID_PARAMETER"
	case 0x0010:
		return "INVALID_ARGS"
	}
	return ""
}

func getver(service int) {
	resp, err := qmi.Request(service, 0x0000, nil)
	if err != nil {
		fmt.Printf("svc %3d: %v\n", service, err)
		return
	}
	res, errc, _ := qmi.Result(resp)
	var ver uint32
	var verStr string
	qmi.EachTLV(resp, func(id byte, v []byte) {
		switch id {
		case 0x01: // u32 version
			if len(v) >= 4 {
				ver = uint32(v[0]) | uint32(v[1])<<8 | uint32(v[2])<<16 | uint32(v[3])<<24
			}
		case 0x04: // version string
			verStr = string(v)
		}
	})
	fmt.Printf("svc %3d: result=%d err=%d ver=0x%08x \"%s\"\n", service, res, errc, ver, verStr)
}

func scan(service int, maxmid int, tl []byte) {
	qmi.Timeout = 1 * time.Second // scan is fast-fail; keep the default 5 s for single probes
	start := time.Now()
	for mid := uint16(2); mid <= uint16(maxmid); mid += 2 {
		resp, err := qmi.Request(service, mid, tl)
		switch {
		case err != nil:
			fmt.Printf("0x%04x  no-resp  (%v)\n", mid, err)
		default:
			res, errc, _ := qmi.Result(resp)
			n := ""
			if res == 0 {
				n = "  ok    tlvs: " + qmi.TLVHex(resp)
			}
			name := errName(errc)
			if name != "" {
				name = " " + name
			}
			fmt.Printf("0x%04x  result=%d err=0x%04x%s%s\n", mid, res, errc, name, n)
		}
	}
	fmt.Fprintf(os.Stderr, "svc %d scan 2..%d: %s\n", service, maxmid, time.Since(start).Round(time.Millisecond))
}

func raw(service int, midStr, tlvStr string) {
	mid, err := strconv.ParseUint(midStr, 0, 16)
	if err != nil {
		fmt.Fprintln(os.Stderr, "bad mid:", err)
		os.Exit(2)
	}
	var tl []byte
	if tlvStr != "" {
		tl, err = hexDecode(tlvStr)
		if err != nil {
			fmt.Fprintln(os.Stderr, "bad tlvhex:", err)
			os.Exit(2)
		}
	}
	resp, err := qmi.Request(service, uint16(mid), tl)
	if err != nil {
		fmt.Printf("svc %3d mid 0x%04x: %v\n", service, mid, err)
		return
	}
	res, errc, _ := qmi.Result(resp)
	name := errName(errc)
	if name != "" {
		name = " " + name
	}
	fmt.Printf("svc %3d mid 0x%04x: result=%d err=0x%04x%s\n", service, mid, res, errc, name)
	fmt.Printf("  tlvs: %s\n", qmi.TLVHex(resp))
}

func hexDecode(s string) ([]byte, error) {
	if len(s)%2 != 0 {
		return nil, fmt.Errorf("odd length")
	}
	b := make([]byte, len(s)/2)
	for i := range b {
		v, err := strconv.ParseUint(s[2*i:2*i+2], 16, 8)
		if err != nil {
			return nil, err
		}
		b[i] = byte(v)
	}
	return b, nil
}

func Main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: qmi-probe list | getver SVC | scan SVC [MAXMID] [TLVHEX] | raw SVC MID [TLVHEX]")
		os.Exit(2)
	}
	cmd := os.Args[1]
	switch cmd {
	case "list":
		out, err := exec.Command("qrtr-lookup").Output()
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Print(string(out))
	case "getver":
		svc, err := strconv.Atoi(os.Args[2])
		if err != nil || len(os.Args) < 3 {
			fmt.Fprintln(os.Stderr, "usage: qmi-probe getver SVC"); os.Exit(2)
		}
		getver(svc)
	case "scan":
		svc, err := strconv.Atoi(os.Args[2])
		if err != nil || len(os.Args) < 3 {
			fmt.Fprintln(os.Stderr, "usage: qmi-probe scan SVC [MAXMID] [TLVHEX]"); os.Exit(2)
		}
		max := 128
		if len(os.Args) > 3 {
			max, _ = strconv.Atoi(os.Args[3])
		}
		var tl []byte
		if len(os.Args) > 4 {
			tl, err = hexDecode(os.Args[4])
			if err != nil {
				fmt.Fprintln(os.Stderr, "bad tlvhex:", err)
				os.Exit(2)
			}
		}
		scan(svc, max, tl)
	case "raw":
		if len(os.Args) < 4 {
			fmt.Fprintln(os.Stderr, "usage: qmi-probe raw SVC MID [TLVHEX]"); os.Exit(2)
		}
		svc, err := strconv.Atoi(os.Args[2])
		if err != nil {
			fmt.Fprintln(os.Stderr, "bad service:", err); os.Exit(2)
		}
		tlv := ""
		if len(os.Args) > 4 {
			tlv = os.Args[4]
		}
		raw(svc, os.Args[3], tlv)
	default:
		fmt.Fprintln(os.Stderr, "unknown command:", cmd)
		os.Exit(2)
	}
}
