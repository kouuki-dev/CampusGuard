//go:build darwin

package network

import (
	"strings"
)

func ssidRedacted(v string) bool {
	l := strings.ToLower(strings.TrimSpace(v))
	return l == "" || l == "<redacted>" || l == "redacted" || strings.Contains(l, "redacted")
}

func parseNetworksetupSSID(stdout string) (string, bool, bool) {
	// Returns ssid, notConnected, redacted.
	for _, line := range strings.Split(stdout, "\n") {
		line = strings.TrimSpace(strings.TrimRight(line, "\r"))
		lower := strings.ToLower(line)
		if strings.Contains(lower, "not associated") || strings.Contains(lower, "not connected") {
			return "", true, false
		}
		const prefix = "Current Wi-Fi Network:"
		if strings.HasPrefix(line, prefix) {
			v := strings.TrimSpace(strings.TrimPrefix(line, prefix))
			if ssidRedacted(v) {
				return "", false, true
			}
			if v != "" {
				return v, false, false
			}
		}
	}
	return "", false, false
}

func parseIPConfigSummarySSID(stdout string) (string, bool) {
	for _, line := range strings.Split(stdout, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "SSID :") || strings.HasPrefix(trimmed, "SSID:") {
			v := strings.TrimSpace(trimmed[strings.Index(trimmed, ":")+1:])
			if ssidRedacted(v) {
				return "", true
			}
			if v != "" {
				return v, false
			}
		}
	}
	return "", false
}

func (r *OSReader) SSID(iface string) (string, error) {
	var hadPermission, hadTimeout, hadNotConnected, hadNotFound, hadAnyTool, hadRedacted bool
	var lastErr error

	recordFailure := func(o cmdOutcome) {
		if !o.notFound {
			hadAnyTool = true
		}
		if o.notFound {
			hadNotFound = true
			if lastErr == nil {
				lastErr = o.err
			}
			return
		}
		if o.timedOut {
			hadTimeout = true
		}
		if o.err != nil {
			lastErr = o.err
		}
		if looksLikePermissionDenied(o.stderr) || looksLikePermissionDenied(o.stdout) {
			hadPermission = true
		}
	}

	if o := runCommand(iface, "networksetup", "-getairportnetwork", iface); o.err == nil {
		hadAnyTool = true
		ssid, notConnected, redacted := parseNetworksetupSSID(o.stdout)
		if ssid != "" {
			return ssid, nil
		}
		if notConnected {
			hadNotConnected = true
		}
		if redacted {
			hadRedacted = true
			hadPermission = true
		}
	} else {
		recordFailure(o)
		_, notConnected, redacted := parseNetworksetupSSID(o.stdout + "\n" + o.stderr)
		if notConnected {
			hadNotConnected = true
		}
		if redacted {
			hadRedacted = true
			hadPermission = true
		}
	}

	if o := runCommand(iface, "ipconfig", "getsummary", iface); o.err == nil {
		hadAnyTool = true
		ssid, redacted := parseIPConfigSummarySSID(o.stdout)
		if ssid != "" {
			return ssid, nil
		}
		if redacted {
			hadRedacted = true
			hadPermission = true
		}
	} else {
		recordFailure(o)
	}

	reason := "unknown"
	switch {
	case hadRedacted || hadPermission:
		reason = "permission_denied"
	case hadTimeout:
		reason = "timeout"
	case hadNotConnected:
		reason = "not_connected"
	case !hadAnyTool && hadNotFound:
		reason = "tool_unavailable"
	}
	return "", &SSIDError{Reason: reason, Err: lastErr}
}
