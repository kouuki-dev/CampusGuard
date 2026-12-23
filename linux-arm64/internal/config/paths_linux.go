//go:build linux

package config

const (
	DefaultConfigDir = "/etc/campusguard"
	DefaultDataDir   = "/var/lib/campusguard"
	DefaultLogDir    = "/var/log/campusguard"
	DefaultSocket    = "/run/campusguard/control.sock"
)

func defaultConfigDir() string { return DefaultConfigDir }
func defaultDataDir() string   { return DefaultDataDir }
func defaultLogDir() string    { return DefaultLogDir }
func defaultSocket() string    { return DefaultSocket }
