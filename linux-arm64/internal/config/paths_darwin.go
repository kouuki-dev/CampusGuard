//go:build darwin

package config

import (
	"os"
	"path/filepath"
)

const (
	DefaultConfigDir = "Library/Application Support/CampusGuard"
	DefaultDataDir   = "Library/Application Support/CampusGuard"
	DefaultLogDir    = "Library/Application Support/CampusGuard/logs"
	DefaultSocket    = "Library/Application Support/CampusGuard/control.sock"
)

func darwinSupportDir() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		home = os.Getenv("HOME")
	}
	if home == "" {
		home = "."
	}
	return filepath.Join(home, "Library", "Application Support", "CampusGuard")
}

func defaultConfigDir() string { return darwinSupportDir() }
func defaultDataDir() string   { return darwinSupportDir() }
func defaultLogDir() string    { return filepath.Join(darwinSupportDir(), "logs") }
func defaultSocket() string    { return filepath.Join(darwinSupportDir(), "control.sock") }
