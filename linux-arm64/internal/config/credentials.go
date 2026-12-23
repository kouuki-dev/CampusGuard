package config

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// MachineIDPath is the machine-id source used to derive the credential key.
// Tests may override it with a temporary file. Platform defaults are applied
// when this is left empty or at the Linux default.
var MachineIDPath = defaultMachineIDPath()

var (
	// ErrCredNotFound means no credentials file exists.
	ErrCredNotFound = errors.New("凭据不存在")
	// ErrCredCorrupt means the credentials envelope is invalid/tampered or
	// cannot be authenticated (including username mismatch).
	ErrCredCorrupt = errors.New("凭据损坏或无法解密")
	// ErrCredPermission means file/directory permissions could not be tightened.
	ErrCredPermission = errors.New("凭据文件权限不安全且无法收敛")
	// ErrCredKeyUnavailable means machine-id could not be read to derive the key.
	ErrCredKeyUnavailable = errors.New("无法读取 machine-id 派生凭据密钥")
)

const (
	credAlg       = "AES-256-GCM"
	credAADPrefix = "campusguard-credential-v1:"
	hkdfSalt      = "campusguard-cred-v1"
	hkdfInfo      = "credential-key"
)

// CredentialsEnvelope is the on-disk encrypted credential format.
type CredentialsEnvelope struct {
	Version    int    `json:"version"`
	Alg        string `json:"alg"`
	Nonce      string `json:"nonce"`
	Ciphertext string `json:"ciphertext"`
}

// CredentialsPlain is the plaintext payload inside the envelope.
type CredentialsPlain struct {
	Username string `json:"username"`
	Password string `json:"password"`
	SavedAt  string `json:"saved_at"`
}

// CredentialsExist reports whether credentials.enc is present.
func CredentialsExist() bool {
	_, err := os.Stat(CredentialsPath())
	return err == nil
}

func readMachineID() ([]byte, error) {
	try := func(path string) ([]byte, bool) {
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, false
		}
		trimmed := strings.TrimSpace(string(data))
		if trimmed == "" {
			return nil, false
		}
		return []byte(trimmed), true
	}
	if MachineIDPath != "" {
		if id, ok := try(MachineIDPath); ok {
			return id, nil
		}
	}
	if id, err := readMachineIDFallback(); err == nil {
		return id, nil
	}
	return nil, ErrCredKeyUnavailable
}

func hkdfSHA256(ikm, salt, info []byte, length int) []byte {
	extract := hmac.New(sha256.New, salt)
	extract.Write(ikm)
	prk := extract.Sum(nil)

	out := make([]byte, 0, length)
	var prev []byte
	for counter := byte(1); len(out) < length; counter++ {
		expand := hmac.New(sha256.New, prk)
		expand.Write(prev)
		expand.Write(info)
		expand.Write([]byte{counter})
		prev = expand.Sum(nil)
		out = append(out, prev...)
	}
	return out[:length]
}

// DeriveCredentialKey derives the 32-byte AES key from machine-id.
func DeriveCredentialKey() ([]byte, error) {
	id, err := readMachineID()
	if err != nil {
		return nil, err
	}
	return hkdfSHA256(id, []byte(hkdfSalt), []byte(hkdfInfo), 32), nil
}

func tightenConfigDir() error {
	dir := ConfigDir()
	fi, err := os.Stat(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	if fi.IsDir() && fi.Mode().Perm()&0o077 != 0 {
		if err := os.Chmod(dir, 0o700); err != nil {
			return ErrCredPermission
		}
	}
	return nil
}

// SaveCredentials encrypts and atomically writes credentials.enc (0600).
func SaveCredentials(username, password string) error {
	if err := tightenConfigDir(); err != nil {
		return err
	}
	if err := EnsureDir(ConfigDir(), 0o700); err != nil {
		return err
	}
	key, err := DeriveCredentialKey()
	if err != nil {
		return err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return err
	}
	plain := CredentialsPlain{
		Username: username,
		Password: password,
		SavedAt:  time.Now().Format(time.RFC3339),
	}
	plainJSON, err := json.Marshal(plain)
	if err != nil {
		return err
	}
	aad := []byte(credAADPrefix + username)
	ct := gcm.Seal(nil, nonce, plainJSON, aad)
	env := CredentialsEnvelope{
		Version:    1,
		Alg:        credAlg,
		Nonce:      base64.StdEncoding.EncodeToString(nonce),
		Ciphertext: base64.StdEncoding.EncodeToString(ct),
	}
	data, err := json.MarshalIndent(env, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return WriteFileAtomic(CredentialsPath(), data, 0o600)
}

// LoadCredentials decrypts and returns the saved password for username.
//
// Error semantics:
//   - missing file: ErrCredNotFound
//   - loose permissions that cannot be fixed: ErrCredPermission
//   - unreadable machine-id: ErrCredKeyUnavailable
//   - tampered/invalid envelope or username mismatch: ErrCredCorrupt
func LoadCredentials(username string) (string, error) {
	rec, err := LoadCredentialRecord(username)
	if err != nil {
		return "", err
	}
	return rec.Password, nil
}

// LoadCredentialRecord loads and verifies the full credential record.
func LoadCredentialRecord(username string) (*CredentialsPlain, error) {
	if err := tightenConfigDir(); err != nil {
		return nil, err
	}
	path := CredentialsPath()
	fi, err := os.Stat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, ErrCredNotFound
		}
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, ErrCredCorrupt
	}
	if fi.Mode().Perm()&0o077 != 0 {
		if err := os.Chmod(path, 0o600); err != nil {
			return nil, ErrCredPermission
		}
	}
	key, err := DeriveCredentialKey()
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var env CredentialsEnvelope
	if err := json.Unmarshal(data, &env); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrCredCorrupt, err)
	}
	if env.Version != 1 || env.Alg != credAlg {
		return nil, ErrCredCorrupt
	}
	nonce, err := base64.StdEncoding.DecodeString(env.Nonce)
	if err != nil {
		return nil, ErrCredCorrupt
	}
	ct, err := base64.StdEncoding.DecodeString(env.Ciphertext)
	if err != nil {
		return nil, ErrCredCorrupt
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	if len(nonce) != gcm.NonceSize() {
		return nil, ErrCredCorrupt
	}
	aad := []byte(credAADPrefix + username)
	plainJSON, err := gcm.Open(nil, nonce, ct, aad)
	if err != nil {
		return nil, ErrCredCorrupt
	}
	var rec CredentialsPlain
	if err := json.Unmarshal(plainJSON, &rec); err != nil {
		return nil, ErrCredCorrupt
	}
	if (username != "" && rec.Username != username) || rec.Username == "" {
		return nil, ErrCredCorrupt
	}
	return &rec, nil
}

// DeleteCredentials removes credentials.enc. A missing file is not an error.
func DeleteCredentials() error {
	err := os.Remove(CredentialsPath())
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// CredentialsDir returns the containing directory of the credentials file.
func CredentialsDir() string { return filepath.Dir(CredentialsPath()) }
