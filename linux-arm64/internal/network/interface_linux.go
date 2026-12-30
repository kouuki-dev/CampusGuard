//go:build linux

package network

import (
	"net"
	"os"
	"strings"
)

func isWireless(name string, flags net.Flags) bool {
	if _, err := os.Stat("/sys/class/net/" + name + "/wireless"); err == nil {
		return true
	}
	if _, err := os.Stat("/sys/class/net/" + name + "/phy80211"); err == nil {
		return true
	}
	if data, err := os.ReadFile("/proc/net/wireless"); err == nil {
		for _, line := range strings.Split(string(data), "\n") {
			line = strings.TrimSpace(line)
			if strings.HasPrefix(line, name+":") {
				return true
			}
		}
	}
	lower := strings.ToLower(name)
	return strings.HasPrefix(lower, "wlan") || strings.HasPrefix(lower, "wlp") || strings.HasPrefix(lower, "wl")
}

func readOperState(name string, flags net.Flags) string {
	if flags&net.FlagUp == 0 {
		return "down"
	}
	data, err := os.ReadFile("/sys/class/net/" + name + "/operstate")
	if err == nil {
		v := strings.TrimSpace(string(data))
		if v == "down" || v == "lowerlayerdown" {
			return "down"
		}
	}
	return "up"
}
