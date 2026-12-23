package tests

import (
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"

	"campusguard/internal/api"
	"campusguard/internal/config"
)

func TestCredentialEncryptionAtRestPermissionsAndRoundTrip(t *testing.T) {
	setupEnv(t)

	const username = "20230001"
	const password = "S3cret!Pass-2026"

	if err := config.SaveCredentials(username, password); err != nil {
		t.Fatalf("SaveCredentials: %v", err)
	}

	credPath := config.CredentialsPath()
	fi, err := os.Stat(credPath)
	if err != nil {
		t.Fatalf("stat credentials: %v", err)
	}
	if perm := fi.Mode().Perm(); perm != 0o600 {
		t.Errorf("credentials file perm = %04o, want 0600", perm)
	}
	dfi, err := os.Stat(config.ConfigDir())
	if err != nil {
		t.Fatalf("stat config dir: %v", err)
	}
	if perm := dfi.Mode().Perm(); perm != 0o700 {
		t.Errorf("config dir perm = %04o, want 0700", perm)
	}

	raw, err := os.ReadFile(credPath)
	if err != nil {
		t.Fatalf("read credentials: %v", err)
	}
	content := string(raw)
	if strings.Contains(content, password) {
		t.Error("credentials file contains plaintext password")
	}
	if strings.Contains(content, base64.StdEncoding.EncodeToString([]byte(password))) {
		t.Error("credentials file contains base64-encoded password")
	}
	if strings.Contains(content, hex.EncodeToString([]byte(password))) {
		t.Error("credentials file contains hex-encoded password")
	}
	if strings.Contains(content, base64.RawStdEncoding.EncodeToString([]byte(password))) {
		t.Error("credentials file contains raw-base64-encoded password")
	}

	var env config.CredentialsEnvelope
	if err := json.Unmarshal(raw, &env); err != nil {
		t.Fatalf("envelope is not valid JSON: %v", err)
	}
	if env.Version != 1 {
		t.Errorf("envelope version = %d, want 1", env.Version)
	}
	if env.Alg != "AES-256-GCM" {
		t.Errorf("envelope alg = %q, want AES-256-GCM", env.Alg)
	}
	nonce, err := base64.StdEncoding.DecodeString(env.Nonce)
	if err != nil || len(nonce) != 12 {
		t.Errorf("nonce decode len=%d err=%v, want 12 bytes", len(nonce), err)
	}
	if _, err := base64.StdEncoding.DecodeString(env.Ciphertext); err != nil {
		t.Errorf("ciphertext is not base64: %v", err)
	}

	got, err := config.LoadCredentials(username)
	if err != nil {
		t.Fatalf("LoadCredentials: %v", err)
	}
	if got != password {
		t.Errorf("decrypted password mismatch")
	}
	rec, err := config.LoadCredentialRecord(username)
	if err != nil {
		t.Fatalf("LoadCredentialRecord: %v", err)
	}
	if rec.Username != username || rec.Password != password {
		t.Errorf("record mismatch: %+v", rec)
	}

	// AAD binds the username: loading as another user must fail.
	if _, err := config.LoadCredentials("20239999"); !errors.Is(err, config.ErrCredCorrupt) {
		t.Errorf("LoadCredentials(other user) err = %v, want ErrCredCorrupt", err)
	}

	if !config.CredentialsExist() {
		t.Error("CredentialsExist() = false after save")
	}
	if err := config.DeleteCredentials(); err != nil {
		t.Fatalf("DeleteCredentials: %v", err)
	}
	if config.CredentialsExist() {
		t.Error("CredentialsExist() = true after delete")
	}
	if _, err := config.LoadCredentials(username); !errors.Is(err, config.ErrCredNotFound) {
		t.Errorf("LoadCredentials after delete err = %v, want ErrCredNotFound", err)
	}
	if err := config.DeleteCredentials(); err != nil {
		t.Errorf("DeleteCredentials should be idempotent: %v", err)
	}
}

func TestCredentialTamperDetected(t *testing.T) {
	setupEnv(t)
	const username = "20230001"
	const password = "tamper-secret"

	if err := config.SaveCredentials(username, password); err != nil {
		t.Fatalf("SaveCredentials: %v", err)
	}
	raw, err := os.ReadFile(config.CredentialsPath())
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	var env config.CredentialsEnvelope
	if err := json.Unmarshal(raw, &env); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	ct, err := base64.StdEncoding.DecodeString(env.Ciphertext)
	if err != nil {
		t.Fatalf("decode ciphertext: %v", err)
	}
	ct[0] ^= 0xff // tamper with the AEAD tag/ciphertext
	env.Ciphertext = base64.StdEncoding.EncodeToString(ct)
	tampered, _ := json.Marshal(env)
	if err := os.WriteFile(config.CredentialsPath(), tampered, 0o600); err != nil {
		t.Fatalf("write tampered: %v", err)
	}

	_, err = config.LoadCredentials(username)
	if !errors.Is(err, config.ErrCredCorrupt) {
		t.Fatalf("LoadCredentials(tampered) err = %v, want ErrCredCorrupt", err)
	}
	if err != nil && strings.Contains(err.Error(), password) {
		t.Error("error leaked plaintext password")
	}

	// Invalid JSON envelope must also be rejected.
	if err := os.WriteFile(config.CredentialsPath(), []byte("{not-json"), 0o600); err != nil {
		t.Fatalf("write invalid: %v", err)
	}
	if _, err := config.LoadCredentials(username); !errors.Is(err, config.ErrCredCorrupt) {
		t.Errorf("LoadCredentials(invalid json) err = %v, want ErrCredCorrupt", err)
	}
}

func TestCredentialPermissionsConverge(t *testing.T) {
	setupEnv(t)
	if err := config.SaveCredentials("20230001", "pw"); err != nil {
		t.Fatalf("SaveCredentials: %v", err)
	}
	if err := os.Chmod(config.CredentialsPath(), 0o644); err != nil {
		t.Fatalf("chmod cred: %v", err)
	}
	if err := os.Chmod(config.ConfigDir(), 0o755); err != nil {
		t.Fatalf("chmod dir: %v", err)
	}
	if _, err := config.LoadCredentials("20230001"); err != nil {
		t.Fatalf("LoadCredentials with loose perms: %v", err)
	}
	fi, err := os.Stat(config.CredentialsPath())
	if err != nil {
		t.Fatalf("stat cred: %v", err)
	}
	if perm := fi.Mode().Perm(); perm != 0o600 {
		t.Errorf("credential perm after load = %04o, want 0600", perm)
	}
	dfi, err := os.Stat(config.ConfigDir())
	if err != nil {
		t.Fatalf("stat dir: %v", err)
	}
	if perm := dfi.Mode().Perm(); perm != 0o700 {
		t.Errorf("config dir perm after load = %04o, want 0700", perm)
	}
}

func TestConfigSaveLoadPermissions(t *testing.T) {
	setupEnv(t)
	cfg := config.Default()
	cfg.NetworkMode = config.ModeSZTUStudent
	cfg.Interface = "wlan0"
	cfg.InterfaceMAC = "11:22:33:44:55:66"
	cfg.BoundGateway = "172.19.0.1"
	cfg.Username = "20230002"
	cfg.IntervalSeconds = 45
	if err := config.Save(cfg); err != nil {
		t.Fatalf("Save: %v", err)
	}
	fi, err := os.Stat(config.ConfigPath())
	if err != nil {
		t.Fatalf("stat config: %v", err)
	}
	if perm := fi.Mode().Perm(); perm != 0o600 {
		t.Errorf("config.json perm = %04o, want 0600", perm)
	}
	got, err := config.Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got.NetworkMode != config.ModeSZTUStudent || got.Interface != "wlan0" ||
		got.BoundGateway != "172.19.0.1" || got.Username != "20230002" ||
		got.IntervalSeconds != 45 {
		t.Errorf("loaded config mismatch: %+v", got)
	}
	// config.json must never contain credentials.
	raw, _ := os.ReadFile(config.ConfigPath())
	if strings.Contains(string(raw), "password") || strings.Contains(string(raw), "test-password") {
		t.Error("config.json unexpectedly contains password fields")
	}
}

func TestSaveConfigPasswordBlankReuseAndClear(t *testing.T) {
	reader := newFakeReader()
	portal := newMockPortal(t)
	d := newUnconfiguredDaemon(t, reader, daemonOpts{portal: portal, extranetFactory: extranetFactory(false, false)})

	resp, err := d.SaveConfig(api.SaveConfigRequest{
		NetworkMode: strPtr(config.ModeWired),
		Interface:   strPtr("eth0"),
		Username:    strPtr("20230001"),
		Password:    strPtr("first-pass"),
	})
	if err != nil {
		t.Fatalf("first SaveConfig: %v", err)
	}
	if !resp.Config.Configured || !resp.Config.PasswordSaved {
		t.Fatalf("after first save config=%+v", resp.Config)
	}
	if got, err := config.LoadCredentials("20230001"); err != nil || got != "first-pass" {
		t.Fatalf("stored creds = %q err=%v", got, err)
	}

	// Password left blank with same username must reuse stored password.
	resp, err = d.SaveConfig(api.SaveConfigRequest{
		Username:        strPtr("20230001"),
		Password:        strPtr(""),
		IntervalSeconds: intPtr(45),
	})
	if err != nil {
		t.Fatalf("SaveConfig blank password: %v", err)
	}
	if got, err := config.LoadCredentials("20230001"); err != nil || got != "first-pass" {
		t.Fatalf("reused password mismatch: %q err=%v", got, err)
	}
	if resp.Config.IntervalSeconds != 45 {
		t.Errorf("interval = %d, want 45", resp.Config.IntervalSeconds)
	}

	// Changing username with blank password must be rejected.
	_, err = d.SaveConfig(api.SaveConfigRequest{
		Username: strPtr("20230002"),
		Password: strPtr(""),
	})
	ae, ok := err.(*api.APIError)
	if !ok || ae.Code != "PASSWORD_REQUIRED_FOR_NEW_USERNAME" || ae.HTTPStatus != 422 {
		t.Fatalf("username change blank password err = %#v, want 422 PASSWORD_REQUIRED_FOR_NEW_USERNAME", err)
	}

	// Explicit new password overwrites the old one.
	if _, err := d.SaveConfig(api.SaveConfigRequest{
		Username: strPtr("20230001"),
		Password: strPtr("second-pass"),
	}); err != nil {
		t.Fatalf("SaveConfig new password: %v", err)
	}
	if got, err := config.LoadCredentials("20230001"); err != nil || got != "second-pass" {
		t.Fatalf("updated creds = %q err=%v", got, err)
	}

	// Clear removes credentials and resets state but preserves binding.
	clearResp, err := d.Clear()
	if err != nil {
		t.Fatalf("Clear: %v", err)
	}
	if !clearResp.Cleared.Credentials || !clearResp.Cleared.Logs {
		t.Errorf("cleared flags = %+v", clearResp.Cleared)
	}
	if clearResp.Status.State != "UNCONFIGURED" || clearResp.Status.Configured ||
		clearResp.Status.PasswordSaved || clearResp.Status.Username != "" {
		t.Errorf("status after clear = %+v", clearResp.Status)
	}
	if config.CredentialsExist() {
		t.Error("credentials file still exists after Clear")
	}
	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("config.Load after clear: %v", err)
	}
	if cfg.Username != "" || cfg.BoundGateway != "172.19.0.1" || cfg.Interface != "eth0" {
		t.Errorf("config after clear = %+v", cfg)
	}

	// Blank password with no stored credentials must fail.
	_, err = d.SaveConfig(api.SaveConfigRequest{
		Username: strPtr("20230001"),
		Password: strPtr(""),
	})
	ae, ok = err.(*api.APIError)
	if !ok || ae.Code != "PASSWORD_REQUIRED" || ae.HTTPStatus != 422 {
		t.Fatalf("blank password without credentials err = %#v, want 422 PASSWORD_REQUIRED", err)
	}
}
