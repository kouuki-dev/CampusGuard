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
	return darwinIsWireless(name, func(cmd string, args ...string) cmdOutcome {
		return runCommand(name, cmd, args...)
	})
}

func readOperState(name string, flags net.Flags) string {
	if flags&net.FlagUp == 0 {
		return "down"
	}
	return "up"
}
