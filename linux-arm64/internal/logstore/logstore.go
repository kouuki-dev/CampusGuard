// Package logstore implements a small, size-rotated local log store with
// recent-line reading and redaction.
package logstore

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	// MaxBytes is the rotation threshold for the active log file (128 KiB).
	MaxBytes int64 = 128 * 1024
	// MaxBackups is the number of rotated historical files kept.
	MaxBackups = 1
	// MaxLineBytes is the maximum length of a single returned log line.
	MaxLineBytes = 1024
)

// Field is a structured key/value pair appended to a log line.
type Field struct {
	Key   string
	Value any
}

// F builds a Field.
func F(key string, value any) Field { return Field{Key: key, Value: value} }

// Store is a rotating, mutex-protected log writer.
type Store struct {
	mu         sync.Mutex
	path       string
	maxBytes   int64
	f          *os.File
	size       int64
	Mirror     io.Writer
	Now        func() time.Time
	rotateFail error
}

// ReadResult is the payload returned by Read.
type ReadResult struct {
	Lines      []string
	Count      int
	Limit      int
	HasMore    bool
	TotalBytes int64
}

// New opens (creating if needed) the default log file in dir.
func New(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return nil, err
	}
	_ = os.Chmod(dir, 0o750)
	return NewWithPath(filepath.Join(dir, "campusguard.log"))
}

// NewWithPath opens the log file at path.
func NewWithPath(path string) (*Store, error) {
	s := &Store{
		path:     path,
		maxBytes: MaxBytes,
		Now:      time.Now,
	}
	if err := s.open(); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *Store) open() error {
	if err := os.MkdirAll(filepath.Dir(s.path), 0o750); err != nil {
		return err
	}
	f, err := os.OpenFile(s.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o640)
	if err != nil {
		return err
	}
	_ = f.Chmod(0o640)
	fi, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return err
	}
	s.f = f
	s.size = fi.Size()
	return nil
}

func (s *Store) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func quoteValue(v any) string {
	switch x := v.(type) {
	case string:
		if x == "" {
			return `""`
		}
		if strings.ContainsAny(x, " \t\r\n\"='") {
			return strconv.Quote(x)
		}
		return x
	case int:
		return strconv.Itoa(x)
	case int64:
		return strconv.FormatInt(x, 10)
	case uint64:
		return strconv.FormatUint(x, 10)
	case bool:
		return strconv.FormatBool(x)
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case nil:
		return "null"
	default:
		return quoteValue(fmt.Sprint(x))
	}
}

// FormatLine renders a structured single-line log entry.
func FormatLine(ts time.Time, level, event, code, detail string, fields ...Field) string {
	var b strings.Builder
	b.WriteString(ts.Format(time.RFC3339))
	b.WriteByte(' ')
	b.WriteString(level)
	b.WriteString(" event=")
	b.WriteString(event)
	b.WriteString(" code=")
	b.WriteString(code)
	if detail != "" {
		b.WriteString(" detail=")
		b.WriteString(strconv.Quote(detail))
	}
	for _, f := range fields {
		b.WriteByte(' ')
		b.WriteString(f.Key)
		b.WriteByte('=')
		b.WriteString(quoteValue(f.Value))
	}
	return b.String()
}

// Log writes a structured log line, rotating if needed.
func (s *Store) Log(level, event, code, detail string, fields ...Field) {
	line := Redact(FormatLine(s.now(), level, event, code, detail, fields...)) + "\n"
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.f == nil {
		if err := s.open(); err != nil {
			return
		}
	}
	if s.size > 0 && s.size+int64(len(line)) > s.maxBytes {
		s.rotateLocked()
	}
	s.writeLocked([]byte(line))
}

func (s *Store) Info(event, code, detail string, fields ...Field) {
	s.Log("INFO", event, code, detail, fields...)
}

func (s *Store) Warn(event, code, detail string, fields ...Field) {
	s.Log("WARN", event, code, detail, fields...)
}

func (s *Store) Error(event, code, detail string, fields ...Field) {
	s.Log("ERROR", event, code, detail, fields...)
}

func (s *Store) writeLocked(p []byte) {
	if s.f == nil {
		return
	}
	// Defense in depth: ensure every byte written to disk or mirror is redacted
	// (covers rotation notices and any future callers that bypass Log).
	p = []byte(Redact(string(p)))
	n, err := s.f.Write(p)
	if err == nil {
		s.size += int64(n)
	}
	if s.Mirror != nil {
		_, _ = s.Mirror.Write(p)
	}
}

// rotateLocked closes the active file, moves it to .1 and opens a fresh file.
func (s *Store) rotateLocked() {
	if s.f != nil {
		_ = s.f.Sync()
		_ = s.f.Close()
		s.f = nil
	}
	if err := os.Rename(s.path, s.path+".1"); err != nil && !errors.Is(err, os.ErrNotExist) {
		// Keep trying with the current file rather than losing logs.
		s.rotateFail = err
		fmt.Fprintf(os.Stderr, "campusguard log rotate failed: %v\n", err)
	}
	if err := s.open(); err != nil {
		s.rotateFail = err
		fmt.Fprintf(os.Stderr, "campusguard log reopen failed: %v\n", err)
		return
	}
	if s.rotateFail == nil {
		notice := FormatLine(s.now(), "INFO", "rotate", "LOG_ROTATED", "日志已轮转") + "\n"
		s.writeLocked([]byte(notice))
	}
}

// Clear removes the active and rotated log files and reopens a fresh file.
func (s *Store) Clear() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.f != nil {
		_ = s.f.Sync()
		_ = s.f.Close()
		s.f = nil
	}
	var firstErr error
	for _, p := range []string{s.path, s.path + ".1"} {
		if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
			// Truncate as fallback.
			if terr := os.Truncate(p, 0); terr != nil && firstErr == nil {
				firstErr = err
			}
		}
	}
	if err := s.open(); err != nil {
		if firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// Close closes the active file.
func (s *Store) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.f == nil {
		return nil
	}
	_ = s.f.Sync()
	err := s.f.Close()
	s.f = nil
	return err
}

// Path returns the active log file path.
func (s *Store) Path() string { return s.path }

// Read returns up to limit most recent redacted lines (oldest first), including
// the single rotated history file.
func (s *Store) Read(limit int) ReadResult {
	if limit <= 0 {
		limit = 200
	}
	if limit > 1000 {
		limit = 1000
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	var all []string
	var total int64
	for _, p := range []string{s.path + ".1", s.path} {
		data, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		total += int64(len(data))
		for _, ln := range strings.Split(string(data), "\n") {
			ln = strings.TrimRight(ln, "\r")
			if ln == "" {
				continue
			}
			all = append(all, ln)
		}
	}
	res := ReadResult{Limit: limit, TotalBytes: total}
	if len(all) > limit {
		res.HasMore = true
		all = all[len(all)-limit:]
	}
	res.Lines = make([]string, 0, len(all))
	for _, ln := range all {
		red := Redact(ln)
		red = TruncateLine(red, MaxLineBytes)
		res.Lines = append(res.Lines, red)
	}
	res.Count = len(res.Lines)
	return res
}
