//go:build linux

package network

import (
	"bufio"
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"
)

// RouteTablePath is the procfs route table path; tests may override it.
var RouteTablePath = "/proc/net/route"

type routeEntry struct {
	Iface       string
	Destination uint32
	Gateway     uint32
	Flags       uint32
	Mask        uint32
}

func parseHex32(s string) (uint32, error) {
	v, err := strconv.ParseUint(s, 16, 32)
	if err != nil {
		return 0, err
	}
	return uint32(v), nil
}

func parseRouteTable(path string) ([]routeEntry, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var entries []routeEntry
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 4096), 64*1024)
	first := true
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		if first {
			first = false
			if strings.HasPrefix(line, "Iface") {
				continue
			}
		}
		fields := strings.Fields(line)
		if len(fields) < 8 {
			continue
		}
		dest, err1 := parseHex32(fields[1])
		gw, err2 := parseHex32(fields[2])
		flags, err3 := parseHex32(fields[3])
		mask, err4 := parseHex32(fields[7])
		if err1 != nil || err2 != nil || err3 != nil || err4 != nil {
			continue
		}
		entries = append(entries, routeEntry{
			Iface:       fields[0],
			Destination: dest,
			Gateway:     gw,
			Flags:       flags,
			Mask:        mask,
		})
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	return entries, nil
}

func decodeGateway(v uint32) string {
	return net.IPv4(byte(v), byte(v>>8), byte(v>>16), byte(v>>24)).String()
}

// DefaultGateway returns the unique default IPv4 gateway for iface.
func (r *OSReader) DefaultGateway(iface string) (string, bool, error) {
	entries, err := parseRouteTable(RouteTablePath)
	if err != nil {
		return "", false, fmt.Errorf("%w: %v", ErrRouteTable, err)
	}
	seen := make(map[string]struct{})
	for _, e := range entries {
		if e.Iface != iface {
			continue
		}
		if e.Destination != 0 || e.Mask != 0 {
			continue
		}
		if e.Flags&0x1 == 0 { // RTF_UP
			continue
		}
		gw := decodeGateway(e.Gateway)
		if gw == "0.0.0.0" {
			continue
		}
		seen[gw] = struct{}{}
	}
	switch len(seen) {
	case 0:
		return "", false, ErrNoGateway
	case 1:
		for gw := range seen {
			return gw, false, nil
		}
	}
	return "", true, ErrAmbiguousGateway
}
