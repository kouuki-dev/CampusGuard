//go:build darwin

package network

import (
	"fmt"
	"net"
	"strings"
)

const darwinPortalRouteTarget = "172.19.0.5"

func parseDarwinRouteGet(output string) (gateway, iface string) {
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, "gateway:"):
			gateway = strings.TrimSpace(strings.TrimPrefix(line, "gateway:"))
		case strings.HasPrefix(line, "interface:"):
			iface = strings.TrimSpace(strings.TrimPrefix(line, "interface:"))
		}
	}
	return gateway, iface
}

func darwinRouteGet(target string) (string, error) {
	o := runCommand("", "route", "-n", "get", target)
	if o.err != nil {
		return "", fmt.Errorf("%w: %v", ErrRouteTable, o.err)
	}
	return o.stdout, nil
}

// DefaultGateway returns the unique default IPv4 gateway for iface using
// macOS `route -n get`.
func (r *OSReader) DefaultGateway(iface string) (string, bool, error) {
	out, err := darwinRouteGet(darwinPortalRouteTarget)
	if err != nil {
		out, err = darwinRouteGet("default")
		if err != nil {
			return "", false, err
		}
	}
	gw, gotIface := parseDarwinRouteGet(out)
	if gw == "" || net.ParseIP(gw) == nil {
		// Some routes report the interface as gateway for on-link nets.
		out, err = darwinRouteGet("default")
		if err != nil {
			return "", false, ErrNoGateway
		}
		gw, gotIface = parseDarwinRouteGet(out)
	}
	if gotIface != "" && iface != "" && gotIface != iface {
		return "", false, ErrNoGateway
	}
	if gw == "" || gw == "0.0.0.0" || net.ParseIP(gw) == nil {
		return "", false, ErrNoGateway
	}
	return gw, false, nil
}
