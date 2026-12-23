// Package config implements fixed path resolution, config.json persistence and
// encrypted credential storage for CampusGuard.
package config

import (
	"os"
	"path/filepath"
)

const (
	DefaultConfigDir = "/etc/campusguard"
	DefaultDataDir   = "/var/lib/campusguard"
	DefaultLogDir    = "/var/log/campusguard"
	DefaultSocket    = "/run/campusguard/control.sock"
	DefaultListen    = "127.0.0.1:17219"
)

// RootDir is an optional override used by tests to relocate all fixed paths.
// When empty, the per-category environment variables and defaults are used.
var RootDir = ""

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

// ConfigDir returns the configuration directory (0700).
func ConfigDir() string {
	if v := os.Getenv("CAMPUSGUARD_CONFIG_DIR"); v != "" {
		return v
	}
	if RootDir != "" {
		return filepath.Join(RootDir, "etc")
	}
	return DefaultConfigDir
}

// DataDir returns the runtime state directory (0700).
func DataDir() string {
	if v := os.Getenv("CAMPUSGUARD_DATA_DIR"); v != "" {
		return v
	}
	if RootDir != "" {
		return filepath.Join(RootDir, "lib")
	}
	return DefaultDataDir
}

// LogDir returns the log directory (0750).
func LogDir() string {
	if v := os.Getenv("CAMPUSGUARD_LOG_DIR"); v != "" {
		return v
	}
	if RootDir != "" {
		return filepath.Join(RootDir, "log")
	}
	return DefaultLogDir
}

// SocketPath returns the Unix control socket path.
func SocketPath() string {
	if v := os.Getenv("CAMPUSGUARD_SOCKET"); v != "" {
		return v
	}
	if RootDir != "" {
		return filepath.Join(RootDir, "run", "control.sock")
	}
	return DefaultSocket
}

// ConfigPath returns the path of config.json.
func ConfigPath() string { return filepath.Join(ConfigDir(), "config.json") }

// CredentialsPath returns the path of credentials.enc.
func CredentialsPath() string { return filepath.Join(ConfigDir(), "credentials.enc") }

// StatePath returns the path of state.json.
func StatePath() string { return filepath.Join(DataDir(), "state.json") }

// LogPath returns the path of the active log file.
func LogPath() string { return filepath.Join(LogDir(), "campusguard.log") }

// ListenEnvOverride returns a process-local listen override from the environment.
func ListenEnvOverride() string { return os.Getenv("CAMPUSGUARD_LISTEN") }
