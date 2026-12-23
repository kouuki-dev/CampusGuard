package tests

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"campusguard/internal/logstore"
)

func TestLogStoreWriteRotationAndLimitRead(t *testing.T) {
	dir := t.TempDir()
	store, err := logstore.New(dir)
	if err != nil {
		t.Fatalf("logstore.New: %v", err)
	}
	defer store.Close()

	base := time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC)
	step := 0
	store.Now = func() time.Time {
		step++
		return base.Add(time.Duration(step) * time.Second)
	}

	const total = 2600
	pad := strings.Repeat("y", 90)
	for i := 0; i < total; i++ {
		store.Info("tick", "TICK", "rotation test line", logstore.F("seq", i), logstore.F("pad", pad))
	}

	active := store.Path()
	rotated := active + ".1"
	afi, err := os.Stat(active)
	if err != nil {
		t.Fatalf("stat active log: %v", err)
	}
	if afi.Size() > logstore.MaxBytes {
		t.Errorf("active log size = %d, must be <= %d", afi.Size(), logstore.MaxBytes)
	}
	rfi, err := os.Stat(rotated)
	if err != nil {
		t.Fatalf("rotated log .1 missing: %v", err)
	}
	if rfi.Size() == 0 || rfi.Size() > logstore.MaxBytes {
		t.Errorf("rotated log size = %d, want (0, %d]", rfi.Size(), logstore.MaxBytes)
	}
	if _, err := os.Stat(rotated + ".1"); !os.IsNotExist(err) {
		t.Errorf("unexpected extra rotated file exists (err=%v)", err)
	}
	if _, err := os.Stat(active + ".2"); !os.IsNotExist(err) {
		t.Errorf("backup count exceeds MaxBackups=1 (err=%v)", err)
	}

	// Writes must continue normally after rotation.
	store.Info("after", "AFTER_ROTATE", "post rotation line", logstore.F("seq", total))
	res := store.Read(50)
	if res.Count != 50 || len(res.Lines) != 50 {
		t.Fatalf("Read(50) count=%d len=%d, want 50", res.Count, len(res.Lines))
	}
	if res.Limit != 50 {
		t.Errorf("Read(50).Limit = %d, want 50", res.Limit)
	}
	if !res.HasMore {
		t.Error("Read(50).HasMore = false, want true after many lines")
	}
	if !strings.Contains(res.Lines[len(res.Lines)-1], "seq="+itoa(total)) {
		t.Errorf("latest line missing post-rotation seq: %q", res.Lines[len(res.Lines)-1])
	}
	if res.Lines[0] > res.Lines[len(res.Lines)-1] {
		t.Errorf("lines are not ordered oldest->newest: first=%q last=%q", res.Lines[0], res.Lines[len(res.Lines)-1])
	}
	if res.TotalBytes < logstore.MaxBytes {
		t.Errorf("TotalBytes = %d, expected at least one rotation worth", res.TotalBytes)
	}
	if res.TotalBytes > 2*logstore.MaxBytes+2048 {
		t.Errorf("TotalBytes = %d, unbounded beyond 2*MaxBytes", res.TotalBytes)
	}

	// Limit normalization rules.
	if got := store.Read(0).Limit; got != 200 {
		t.Errorf("Read(0).Limit = %d, want 200", got)
	}
	if got := store.Read(2000).Limit; got != 1000 {
		t.Errorf("Read(2000).Limit = %d, want 1000", got)
	}
}

func TestLogStoreRedaction(t *testing.T) {
	store, err := logstore.New(t.TempDir())
	if err != nil {
		t.Fatalf("logstore.New: %v", err)
	}
	defer store.Close()

	store.Info("login", "TEST", "password=plainpass challenge=chal123 token=tok123")
	res := store.Read(10)
	if res.Count != 1 {
		t.Fatalf("Read count = %d, want 1", res.Count)
	}
	line := res.Lines[0]
	for _, secret := range []string{"plainpass", "chal123", "tok123"} {
		if strings.Contains(line, secret) {
			t.Errorf("log line leaked %q: %q", secret, line)
		}
	}
	if !strings.Contains(line, "password=***") || !strings.Contains(line, "challenge=***") {
		t.Errorf("sensitive fields not redacted: %q", line)
	}

	redAuth := logstore.Redact(`header Authorization: Bearer abcdef`)
	if strings.Contains(redAuth, "abcdef") || !strings.Contains(redAuth, "Authorization: ***") {
		t.Errorf("Authorization not redacted: %q", redAuth)
	}
	redCookie := logstore.Redact(`header Cookie: cg_csrf=xyz123`)
	if strings.Contains(redCookie, "xyz123") || !strings.Contains(redCookie, "Cookie: ***") {
		t.Errorf("Cookie not redacted: %q", redCookie)
	}
	redJSON := logstore.Redact(`{"password":"jsonpw","token":"jsontok"}`)
	for _, secret := range []string{"jsonpw", "jsontok"} {
		if strings.Contains(redJSON, secret) {
			t.Errorf("Redact leaked %q: %q", secret, redJSON)
		}
	}
	if !strings.Contains(redJSON, "password=***") || !strings.Contains(redJSON, "token=***") {
		t.Errorf("JSON fields not redacted: %q", redJSON)
	}

	long := strings.Repeat("z", 2000)
	trunc := logstore.TruncateLine(long, logstore.MaxLineBytes)
	if len(trunc) > logstore.MaxLineBytes+len("…") {
		t.Errorf("TruncateLine len=%d exceeds max", len(trunc))
	}
	if !strings.HasSuffix(trunc, "…") {
		t.Errorf("TruncateLine missing ellipsis suffix")
	}
}

func TestLogStoreClear(t *testing.T) {
	dir := t.TempDir()
	store, err := logstore.New(dir)
	if err != nil {
		t.Fatalf("logstore.New: %v", err)
	}
	defer store.Close()
	for i := 0; i < 30; i++ {
		store.Info("tick", "TICK", "line")
	}
	// Force a rotated history file to exist.
	path := store.Path()
	if err := os.WriteFile(path+".1", []byte("history\n"), 0o640); err != nil {
		t.Fatalf("write history: %v", err)
	}
	if err := store.Clear(); err != nil {
		t.Fatalf("Clear: %v", err)
	}
	if _, err := os.Stat(path + ".1"); !os.IsNotExist(err) {
		t.Errorf("rotated file still exists after Clear (err=%v)", err)
	}
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat active after clear: %v", err)
	}
	if fi.Size() != 0 {
		t.Errorf("active log size after clear = %d, want 0", fi.Size())
	}
	res := store.Read(10)
	if res.Count != 0 || len(res.Lines) != 0 {
		t.Errorf("Read after clear = %+v, want empty", res)
	}
	// Verify the store is still writable after Clear.
	store.Info("after", "AFTER_CLEAR", "ok")
	if got := store.Read(10); got.Count != 1 {
		t.Errorf("writes after Clear failed, count=%d", got.Count)
	}
}

func TestNewLogStoreCreatesDirectory(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "nested", "logs")
	store, err := logstore.New(dir)
	if err != nil {
		t.Fatalf("logstore.New nested: %v", err)
	}
	defer store.Close()
	fi, err := os.Stat(dir)
	if err != nil || !fi.IsDir() {
		t.Fatalf("log dir not created: %v", err)
	}
	if perm := fi.Mode().Perm(); perm != 0o750 {
		t.Errorf("log dir perm = %04o, want 0750", perm)
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		b[i] = '-'
	}
	return string(b[i:])
}
