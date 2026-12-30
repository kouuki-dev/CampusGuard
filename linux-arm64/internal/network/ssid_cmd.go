package network

import (
	"bytes"
	"context"
	"errors"
	"os/exec"
	"strings"
	"time"
)

const ssidCommandTimeout = 3 * time.Second

type cmdOutcome struct {
	stdout   string
	stderr   string
	err      error
	timedOut bool
	notFound bool
}

func runCommand(iface string, name string, args ...string) cmdOutcome {
	ctx, cancel := context.WithTimeout(context.Background(), ssidCommandTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	out := cmdOutcome{stdout: stdout.String(), stderr: stderr.String(), err: err}
	if err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			out.timedOut = true
		}
		if errors.Is(err, exec.ErrNotFound) {
			out.notFound = true
		}
		var ee *exec.Error
		if errors.As(err, &ee) && errors.Is(ee.Err, exec.ErrNotFound) {
			out.notFound = true
		}
	}
	return out
}

func looksLikePermissionDenied(s string) bool {
	l := strings.ToLower(s)
	return strings.Contains(l, "operation not permitted") ||
		strings.Contains(l, "permission denied") ||
		strings.Contains(l, "not permitted") ||
		strings.Contains(l, "requires root") ||
		strings.Contains(l, "authorization") ||
		strings.Contains(l, "not authorized")
}
