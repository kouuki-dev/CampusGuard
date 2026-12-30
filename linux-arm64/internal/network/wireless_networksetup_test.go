package network

import (
	"errors"
	"testing"
)

const hardwarePortsSample = `
Hardware Port: Ethernet Adapter (en4)
Device: en4
Ethernet Address: 11:22:33:44:55:66

Hardware Port: Thunderbolt Bridge
Device: bridge0
Ethernet Address: 11:22:33:44:55:67

Hardware Port: Wi-Fi
Device: en0
Ethernet Address: 11:22:33:44:55:68

VLAN Configurations
===================
`

func TestDarwinIsWireless(t *testing.T) {
	fail := cmdOutcome{err: errors.New("exit status 1")}
	const notWiFi = "en5 is not a Wi-Fi interface.\n** Error: Error obtaining wireless information.\n"

	cases := []struct {
		name    string
		iface   string
		ports   cmdOutcome
		airport cmdOutcome
		summary cmdOutcome
		want    bool
	}{
		{"ports_wifi", "en0", cmdOutcome{stdout: hardwarePortsSample}, fail, fail, true},
		{"ports_wired", "en4", cmdOutcome{stdout: hardwarePortsSample}, fail, fail, false},
		{"ports_unlisted", "utun3", cmdOutcome{stdout: hardwarePortsSample}, fail, fail, false},
		{"fallback_wired_exit_error", "en5", fail, cmdOutcome{stdout: notWiFi, err: fail.err}, fail, false},
		{"fallback_wired_exit_zero", "en5", fail, cmdOutcome{stdout: notWiFi}, fail, false},
		{"fallback_wired_stderr", "en5", fail, cmdOutcome{stderr: notWiFi, err: fail.err}, fail, false},
		{"fallback_wifi_connected", "en0", fail, cmdOutcome{stdout: "Current Wi-Fi Network: SZTU\n"}, fail, true},
		{"fallback_wifi_not_associated", "en0", fail, cmdOutcome{stdout: "You are not associated with an AirPort network.\n"}, fail, true},
		{"summary_wifi", "en0", fail, fail, cmdOutcome{stdout: "<dictionary> {\n  InterfaceType : WiFi\n  SSID : <redacted>\n}\n"}, true},
		{"summary_wired", "en5", fail, fail, cmdOutcome{stdout: "<dictionary> {\n  InterfaceType : Ethernet\n}\n"}, false},
		{"all_tools_fail", "en0", fail, fail, fail, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			run := func(name string, args ...string) cmdOutcome {
				switch {
				case name == "networksetup" && args[0] == "-listallhardwareports":
					return c.ports
				case name == "networksetup" && args[0] == "-getairportnetwork" && args[1] == c.iface:
					return c.airport
				case name == "ipconfig" && args[0] == "getsummary" && args[1] == c.iface:
					return c.summary
				}
				t.Fatalf("unexpected command %s %v", name, args)
				return cmdOutcome{}
			}
			if got := darwinIsWireless(c.iface, run); got != c.want {
				t.Errorf("darwinIsWireless(%q) = %v, want %v", c.iface, got, c.want)
			}
		})
	}
}
