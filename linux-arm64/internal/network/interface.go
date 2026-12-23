// Package network implements Linux interface/gateway/SSID inspection, bound
// outbound HTTP dialing and portal/extranet probing.
package network

import (
	"errors"
	"fmt"
	"net"
	"os"
	"sort"
	"strings"
)

var (
	// ErrInterfaceNotFound indicates the selected interface does not exist.
	ErrInterfaceNotFound = errors.New("interface not found")
	// ErrInterfaceDown indicates the interface is not up.
	ErrInterfaceDown = errors.New("interface down")
	// ErrNoIPv4 indicates the interface has no IPv4 address.
	ErrNoIPv4 = errors.New("no ipv4 address")
	// ErrNoGateway indicates no default IPv4 route exists for the interface.
	ErrNoGateway = errors.New("no default gateway")
	// ErrAmbiguousGateway indicates multiple distinct default gateways exist.
	ErrAmbiguousGateway = errors.New("ambiguous default gateway")
	// ErrRouteTable indicates the route table could not be read/unmarshalled.
	ErrRouteTable = errors.New("route table unavailable")
	// ErrCrossHostRedirect indicates a redirect attempted to leave the portal host.
	ErrCrossHostRedirect = errors.New("redirect to unexpected host")
	// ErrBind indicates traffic could not be bound to the selected interface/source.
	ErrBind = errors.New("network bind failed")
)

// SSIDError carries a stable reason code for SSID read failures.
type SSIDError struct {
	Reason string
	Err    error
}

func (e *SSIDError) Error() string {
	if e.Err != nil {
		return fmt.Sprintf("read ssid failed (%s): %v", e.Reason, e.Err)
	}
	return fmt.Sprintf("read ssid failed (%s)", e.Reason)
}

func (e *SSIDError) Unwrap() error { return e.Err }

// SSIDReason extracts the stable reason code from an SSID error.
func SSIDReason(err error) string {
	var se *SSIDError
	if errors.As(err, &se) && se.Reason != "" {
		return se.Reason
	}
	return "unknown"
}

// Interface is the public description of a network interface.
type Interface struct {
	Name             string   `json:"name"`
	Type             string   `json:"type"`
	OperState        string   `json:"operstate"`
	MAC              string   `json:"mac"`
	IPv4             []string `json:"ipv4"`
	Gateway          *string  `json:"gateway"`
	GatewayAmbiguous bool     `json:"gateway_ambiguous"`
	SSID             *string  `json:"ssid"`
	SSIDError        *string  `json:"ssid_error"`
	Selected         bool     `json:"selected"`
}

// SystemReader is the injectable network state boundary.
type SystemReader interface {
	Interfaces() ([]Interface, error)
	Interface(name string) (*Interface, error)
	DefaultGateway(iface string) (gateway string, ambiguous bool, err error)
	SSID(iface string) (string, error)
	IPv4(iface string) ([]string, error)
	MAC(iface string) (string, error)
}

// LinuxReader is the production SystemReader backed by Linux syscalls/files.
type LinuxReader struct{}

// DefaultReader is the reader used by default.
var DefaultReader SystemReader = &LinuxReader{}

// InterfaceType classifies an interface as wired, wireless or other.
func InterfaceType(name string, flags net.Flags) string {
	if flags&net.FlagLoopback != 0 || name == "lo" {
		return "other"
	}
	if isWireless(name, flags) {
		return "wireless"
	}
	if flags&net.FlagBroadcast != 0 {
		return "wired"
	}
	return "other"
}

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

func ipv4FromInterface(ifc net.Interface) []string {
	addrs, err := ifc.Addrs()
	if err != nil {
		return []string{}
	}
	out := make([]string, 0, 2)
	for _, a := range addrs {
		var ip net.IP
		switch v := a.(type) {
		case *net.IPNet:
			ip = v.IP
		case *net.IPAddr:
			ip = v.IP
		}
		if ip == nil {
			continue
		}
		if v4 := ip.To4(); v4 != nil {
			out = append(out, v4.String())
		}
	}
	return out
}

func (r *LinuxReader) describe(ifc net.Interface, withSSID bool) *Interface {
	info := &Interface{
		Name:      ifc.Name,
		Type:      InterfaceType(ifc.Name, ifc.Flags),
		OperState: readOperState(ifc.Name, ifc.Flags),
		MAC:       strings.ToLower(ifc.HardwareAddr.String()),
		IPv4:      ipv4FromInterface(ifc),
	}
	if gw, ambiguous, err := r.DefaultGateway(ifc.Name); err == nil {
		info.Gateway = &gw
	} else if ambiguous {
		info.GatewayAmbiguous = true
	}
	if withSSID && info.Type == "wireless" {
		ssid, err := r.SSID(ifc.Name)
		if err != nil {
			reason := SSIDReason(err)
			info.SSIDError = &reason
		} else {
			info.SSID = &ssid
		}
	}
	return info
}

// Interfaces lists all interfaces sorted by type then name.
func (r *LinuxReader) Interfaces() ([]Interface, error) {
	ifcs, err := net.Interfaces()
	if err != nil {
		return nil, err
	}
	out := make([]Interface, 0, len(ifcs))
	for _, ifc := range ifcs {
		out = append(out, *r.describe(ifc, true))
	}
	rank := func(t string) int {
		switch t {
		case "wired":
			return 0
		case "wireless":
			return 1
		default:
			return 2
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		ri, rj := rank(out[i].Type), rank(out[j].Type)
		if ri != rj {
			return ri < rj
		}
		return out[i].Name < out[j].Name
	})
	return out, nil
}

// Interface returns the description of a single interface.
func (r *LinuxReader) Interface(name string) (*Interface, error) {
	ifc, err := net.InterfaceByName(name)
	if err != nil {
		return nil, ErrInterfaceNotFound
	}
	return r.describe(*ifc, true), nil
}

// IPv4 returns the IPv4 addresses of iface.
func (r *LinuxReader) IPv4(iface string) ([]string, error) {
	ifc, err := net.InterfaceByName(iface)
	if err != nil {
		return nil, ErrInterfaceNotFound
	}
	return ipv4FromInterface(*ifc), nil
}

// MAC returns the lower-case MAC of iface (empty string if none).
func (r *LinuxReader) MAC(iface string) (string, error) {
	ifc, err := net.InterfaceByName(iface)
	if err != nil {
		return "", ErrInterfaceNotFound
	}
	return strings.ToLower(ifc.HardwareAddr.String()), nil
}

// InterfaceCheck validates interface presence, link state and IPv4 availability.
func InterfaceCheck(reader SystemReader, iface string) (*Interface, error) {
	info, err := reader.Interface(iface)
	if err != nil {
		return nil, ErrInterfaceNotFound
	}
	if info.OperState == "down" {
		return info, ErrInterfaceDown
	}
	if len(info.IPv4) == 0 {
		return info, ErrNoIPv4
	}
	return info, nil
}
