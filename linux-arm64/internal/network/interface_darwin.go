//go:build darwin

package network

import (
	"net"
	"strings"
)

func isWireless(name string, flags net.Flags) bool {
	lower := strings.ToLower(name)
	if strings.HasPrefix(lower, "awdl") || strings.HasPrefix(lower, "llw") || strings.HasPrefix(lower, "ap") {
		return false
	}
	o := runCommand(name, "networksetup", "-getairportnetwork", name)
	if o.err == nil {
		return true
	}
	combined := o.stdout + "\n" + o.stderr
	l := strings.ToLower(combined)
	if strings.Contains(l, "wi-fi") || strings.Contains(l, "airport") || strings.Contains(l, "not associated") {
		return true
	}
	sum := runCommand(name, "ipconfig", "getsummary", name)
	if sum.err == nil && (strings.Contains(sum.stdout, "SSID") || strings.Contains(strings.ToLower(sum.stdout), "airport")) {
		return true
	}
	return false
}

func readOperState(name string, flags net.Flags) string {
	if flags&net.FlagUp == 0 {
		return "down"
	}
	return "up"
}
