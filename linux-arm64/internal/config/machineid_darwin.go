//go:build darwin

package config

import (
	"bytes"
	"context"
	"os/exec"
	"strings"
	"time"
)

func defaultMachineIDPath() string { return "" }

func readMachineIDFallback() ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "ioreg", "-rd1", "-c", "IOPlatformExpertDevice")
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	if err := cmd.Run(); err != nil {
		return nil, ErrCredKeyUnavailable
	}
	for _, line := range strings.Split(stdout.String(), "\n") {
		if !strings.Contains(line, "IOPlatformUUID") {
			continue
		}
		parts := strings.SplitN(line, "=", 2)
		if len(parts) != 2 {
			continue
		}
		v := strings.TrimSpace(parts[1])
		v = strings.Trim(v, `"`)
		if v != "" {
			return []byte(v), nil
		}
	}
	return nil, ErrCredKeyUnavailable
}
