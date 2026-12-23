//go:build linux

package config

import (
	"os"
	"strings"
)

func defaultMachineIDPath() string { return "/etc/machine-id" }

func readMachineIDFallback() ([]byte, error) {
	try := func(path string) ([]byte, bool) {
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, false
		}
		trimmed := strings.TrimSpace(string(data))
		if trimmed == "" {
			return nil, false
		}
		return []byte(trimmed), true
	}
	if MachineIDPath == "" || MachineIDPath == "/etc/machine-id" {
		if id, ok := try("/etc/machine-id"); ok {
			return id, nil
		}
		if id, ok := try("/var/lib/dbus/machine-id"); ok {
			return id, nil
		}
	}
	return nil, ErrCredKeyUnavailable
}
