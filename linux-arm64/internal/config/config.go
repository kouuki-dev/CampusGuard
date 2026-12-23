package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
)

const (
	ModeWired       = "wired"
	ModeSZTU        = "SZTU"
	ModeSZTUStudent = "SZTU-student"

	MinInterval = 10
	MaxInterval = 300

	ConfigVersion = 1
)

// ValidNetworkMode reports whether mode is one of the three supported modes.
func ValidNetworkMode(mode string) bool {
	return mode == ModeWired || mode == ModeSZTU || mode == ModeSZTUStudent
}

// IsWirelessMode reports whether mode requires SSID matching.
func IsWirelessMode(mode string) bool {
	return mode == ModeSZTU || mode == ModeSZTUStudent
}

// Config is the non-sensitive configuration persisted in config.json.
// Passwords are never stored here.
type Config struct {
	Version         int    `json:"version"`
	NetworkMode     string `json:"network_mode"`
	Interface       string `json:"interface"`
	InterfaceMAC    string `json:"interface_mac"`
	BoundGateway    string `json:"bound_gateway"`
	Username        string `json:"username"`
	ListenAddr      string `json:"listen_addr"`
	IntervalSeconds int    `json:"interval_seconds"`
	AuthTokenHash   string `json:"auth_token_hash"`
}

// Default returns a config with safe defaults.
func Default() Config {
	return Config{
		Version:         ConfigVersion,
		NetworkMode:     ModeWired,
		ListenAddr:      DefaultListen,
		IntervalSeconds: 30,
	}
}

// Normalize fills defaults and clamps obviously invalid zero values.
func (c *Config) Normalize() {
	if c.Version == 0 {
		c.Version = ConfigVersion
	}
	if c.NetworkMode == "" {
		c.NetworkMode = ModeWired
	}
	if c.ListenAddr == "" {
		c.ListenAddr = DefaultListen
	}
	if c.IntervalSeconds == 0 {
		c.IntervalSeconds = 30
	}
}

// Load reads config.json. A missing file returns defaults.
func Load() (Config, error) {
	cfg := Default()
	data, err := os.ReadFile(ConfigPath())
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return cfg, nil
		}
		return cfg, err
	}
	if len(strings.TrimSpace(string(data))) == 0 {
		return cfg, nil
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		return Default(), fmt.Errorf("解析配置文件失败: %w", err)
	}
	cfg.Normalize()
	return cfg, nil
}

// Save atomically writes config.json with mode 0600.
func Save(cfg Config) error {
	cfg.Normalize()
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	if err := EnsureDir(ConfigDir(), 0o700); err != nil {
		return err
	}
	return WriteFileAtomic(ConfigPath(), data, 0o600)
}

// EnsureDir creates dir with perm if missing and enforces perm when it exists.
func EnsureDir(dir string, perm os.FileMode) error {
	if err := os.MkdirAll(dir, perm); err != nil {
		return err
	}
	if fi, err := os.Stat(dir); err == nil {
		if fi.Mode().Perm() != perm {
			if err := os.Chmod(dir, perm); err != nil {
				return err
			}
		}
	}
	return nil
}

// WriteFileAtomic writes data to path via temp file + fsync + rename, then
// fsyncs the containing directory. perm must be a regular permission mask.
func WriteFileAtomic(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".cg-tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
	}
	if err := tmp.Chmod(perm); err != nil {
		cleanup()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Sync(); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := os.Chmod(path, perm); err != nil {
		return err
	}
	if d, err := os.Open(dir); err == nil {
		_ = d.Sync()
		_ = d.Close()
	}
	return nil
}

// ValidateListenAddr checks host:port format.
func ValidateListenAddr(addr string) error {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("监听地址格式无效，应为 host:port")
	}
	if strings.TrimSpace(host) == "" {
		return fmt.Errorf("监听地址缺少主机部分")
	}
	if port == "" {
		return fmt.Errorf("监听地址缺少端口")
	}
	return nil
}

// IsLoopbackListen reports whether addr binds only to a loopback interface.
func IsLoopbackListen(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return false
	}
	host = strings.Trim(host, "[]")
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
