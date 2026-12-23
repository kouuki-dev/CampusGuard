//go:build linux

package network

import (
	"strings"
)

func (r *OSReader) SSID(iface string) (string, error) {
	var hadPermission, hadTimeout, hadNotConnected, hadNotFound, hadAnyTool bool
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

	// 1. iw dev <iface> link
	if o := runCommand(iface, "iw", "dev", iface, "link"); o.err == nil {
		hadAnyTool = true
		out := o.stdout
		if strings.Contains(out, "Not connected") {
			hadNotConnected = true
		} else {
			for _, line := range strings.Split(out, "\n") {
				trimmed := strings.TrimSpace(line)
				if strings.HasPrefix(trimmed, "SSID:") {
					v := strings.TrimPrefix(trimmed, "SSID:")
					v = strings.TrimPrefix(v, " ")
					v = strings.TrimRight(v, "\r")
					if v != "" {
						return v, nil
					}
				}
			}
		}
	} else {
		recordFailure(o)
	}

	// 2. iwgetid -r <iface>
	if o := runCommand(iface, "iwgetid", "-r", iface); o.err == nil {
		hadAnyTool = true
		v := strings.TrimRight(o.stdout, "\r\n")
		if v != "" {
			return v, nil
		}
	} else {
		recordFailure(o)
	}

	// 3. nmcli -t -f GENERAL.CONNECTION dev show <iface>
	if o := runCommand(iface, "nmcli", "-t", "-f", "GENERAL.CONNECTION", "dev", "show", iface); o.err == nil {
		hadAnyTool = true
		conn := ""
		for _, line := range strings.Split(o.stdout, "\n") {
			line = strings.TrimRight(line, "\r")
			if strings.HasPrefix(line, "GENERAL.CONNECTION:") {
				conn = strings.TrimPrefix(line, "GENERAL.CONNECTION:")
				break
			}
		}
		if conn != "" && conn != "--" {
			// Prefer the active SSID from the wifi list when available.
			if o2 := runCommand(iface, "nmcli", "-t", "-f", "ACTIVE,SSID", "dev", "wifi"); o2.err == nil {
				for _, line := range strings.Split(o2.stdout, "\n") {
					line = strings.TrimRight(line, "\r")
					if strings.HasPrefix(line, "yes:") {
						ssid := strings.TrimPrefix(line, "yes:")
						ssid = strings.ReplaceAll(ssid, `\:`, ":")
						if ssid != "" && ssid != "--" {
							return ssid, nil
						}
					}
				}
			}
			return conn, nil
		}
		if strings.Contains(strings.ToLower(o.stdout), "not connected") {
			hadNotConnected = true
		}
	} else {
		recordFailure(o)
	}

	reason := "unknown"
	switch {
	case hadPermission:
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
