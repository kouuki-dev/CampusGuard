package network

import "strings"

// This file parses macOS tool output but carries no build tag, so the
// classification can be unit-tested on any host.

type commandRunner func(name string, args ...string) cmdOutcome

// parseHardwarePorts maps device names to hardware port names from
// `networksetup -listallhardwareports` output.
func parseHardwarePorts(out string) map[string]string {
	ports := make(map[string]string)
	port := ""
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if v, ok := strings.CutPrefix(line, "Hardware Port:"); ok {
			port = strings.TrimSpace(v)
		} else if v, ok := strings.CutPrefix(line, "Device:"); ok {
			if dev := strings.TrimSpace(v); dev != "" && port != "" {
				ports[dev] = port
			}
			port = ""
		}
	}
	return ports
}

func isWiFiPortName(port string) bool {
	l := strings.ToLower(port)
	return strings.Contains(l, "wi-fi") || strings.Contains(l, "wifi") ||
		strings.Contains(l, "airport") || strings.Contains(l, "wlan")
}

// airportNetworkVerdict interprets `networksetup -getairportnetwork` output.
// The exit status is not used: for wired devices the tool prints
// "enX is not a Wi-Fi interface.", which may come with either status.
func airportNetworkVerdict(out string) (wireless, known bool) {
	l := strings.ToLower(out)
	switch {
	case strings.Contains(l, "not a wi-fi interface"), strings.Contains(l, "not an airport interface"):
		return false, true
	case strings.Contains(l, "current wi-fi network:"), strings.Contains(l, "current airport network:"),
		strings.Contains(l, "not associated with an airport network"),
		strings.Contains(l, "not associated with a wi-fi network"):
		return true, true
	}
	return false, false
}

func ipconfigSummaryIsWiFi(out string) bool {
	for _, line := range strings.Split(out, "\n") {
		key, value, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		switch strings.TrimSpace(key) {
		case "InterfaceType":
			return isWiFiPortName(value)
		case "SSID":
			return true
		}
	}
	return false
}

// darwinIsWireless classifies a macOS interface. The hardware port list is
// authoritative; the per-interface queries are used only if it is unavailable.
func darwinIsWireless(name string, run commandRunner) bool {
	if o := run("networksetup", "-listallhardwareports"); o.err == nil {
		if ports := parseHardwarePorts(o.stdout); len(ports) > 0 {
			return isWiFiPortName(ports[name])
		}
	}
	o := run("networksetup", "-getairportnetwork", name)
	if wireless, known := airportNetworkVerdict(o.stdout + "\n" + o.stderr); known {
		return wireless
	}
	o = run("ipconfig", "getsummary", name)
	return o.err == nil && ipconfigSummaryIsWiFi(o.stdout)
}
