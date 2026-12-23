package logstore

import (
	"regexp"
	"strings"
)

var (
	// Sensitive key names followed by "=" or ":" (optionally quoted key).
	// Longer names are listed first so they win at the same start offset.
	reSensitiveKey = regexp.MustCompile(`(?i)\b(access_token|refresh_token|auth_token|id_token|password|passwd|pwd|challenge|hmac_md5|chksum|token|secret|info)["']?\s*[:=]\s*`)
	// Authorization / Cookie header-like fragments.
	reSensitiveHeader = regexp.MustCompile(`(?i)\b(proxy-authorization|authorization|set-cookie|cookie)\s*:\s*[^\r\n]*`)
)

// Redact removes sensitive fragments from a log line.
//
// It supports quoted values (single/double quotes with spaces and escapes),
// unquoted values containing spaces, and multiple sensitive key/value pairs in
// the same line. Redaction is applied before logs are written to disk/mirror.
func Redact(line string) string {
	line = reSensitiveHeader.ReplaceAllString(line, "${1}: ***")
	var b strings.Builder
	pos := 0
	for pos < len(line) {
		loc := reSensitiveKey.FindStringSubmatchIndex(line[pos:])
		if loc == nil {
			b.WriteString(line[pos:])
			break
		}
		keyStart := pos + loc[0]
		keyEnd := pos + loc[1]
		key := line[pos+loc[2] : pos+loc[3]]
		b.WriteString(line[pos:keyStart])
		b.WriteString(key)
		b.WriteString("=***")

		valueStart := keyEnd
		valueEnd := scanRedactedValue(line, valueStart)
		pos = valueEnd
	}
	return b.String()
}

// scanRedactedValue returns the index just past the sensitive value starting at
// start, handling quoted values (with spaces/escapes) and unquoted values (with
// spaces) that terminate before the next key=value / key: value pair or a
// structural delimiter.
func scanRedactedValue(s string, start int) int {
	if start >= len(s) {
		return start
	}
	if s[start] == '"' || s[start] == '\'' {
		quote := s[start]
		i := start + 1
		for i < len(s) {
			if s[i] == '\\' && i+1 < len(s) {
				i += 2
				continue
			}
			if s[i] == quote {
				return i + 1
			}
			if s[i] == '\r' || s[i] == '\n' {
				return i
			}
			i++
		}
		return i
	}
	i := start
	for i < len(s) {
		c := s[i]
		if c == '\r' || c == '\n' || c == '&' || c == ',' || c == ';' || c == '}' || c == ']' || c == ')' || c == '"' || c == '\'' {
			return i
		}
		if c == ' ' || c == '\t' {
			// Stop before whitespace that begins the next key=value pair.
			j := i
			for j < len(s) && (s[j] == ' ' || s[j] == '\t') {
				j++
			}
			if j < len(s) && looksLikeKeyStart(s, j) {
				return i
			}
			i = j
			continue
		}
		i++
	}
	return i
}

// looksLikeKeyStart reports whether s[i:] begins an identifier followed by an
// optional closing quote and a "=" or ":" separator.
func looksLikeKeyStart(s string, i int) bool {
	j := i
	if j >= len(s) {
		return false
	}
	c := s[j]
	if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '_') {
		return false
	}
	j++
	for j < len(s) {
		c = s[j]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '-' || c == '.' {
			j++
			continue
		}
		break
	}
	if j < len(s) && (s[j] == '"' || s[j] == '\'') {
		j++
	}
	for j < len(s) && (s[j] == ' ' || s[j] == '\t') {
		j++
	}
	return j < len(s) && (s[j] == '=' || s[j] == ':')
}

// TruncateLine limits a line to maxBytes bytes, appending an ellipsis when cut.
func TruncateLine(line string, maxBytes int) string {
	if maxBytes <= 0 {
		maxBytes = 1024
	}
	if len(line) <= maxBytes {
		return line
	}
	// Avoid cutting in the middle of a UTF-8 sequence.
	cut := maxBytes
	for cut > 0 && (line[cut]&0xC0) == 0x80 {
		cut--
	}
	if cut <= 0 {
		cut = maxBytes
	}
	return strings.TrimRight(line[:cut], "\r\n") + "…"
}
