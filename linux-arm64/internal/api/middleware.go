package api

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"mime"
	"net"
	"net/http"
	"strings"

	"campusguard/internal/config"
)

const csrfCookieName = "cg_csrf"

const cspHeader = "default-src 'self'; img-src 'self' data:; style-src 'self'; script-src 'self'; connect-src 'self'; base-uri 'none'; form-action 'self'"

func setSecurityHeaders(w http.ResponseWriter) {
	h := w.Header()
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("X-Frame-Options", "DENY")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Content-Security-Policy", cspHeader)
	h.Set("Cache-Control", "no-store")
}

func isWriteMethod(m string) bool {
	return m == http.MethodPost || m == http.MethodPut || m == http.MethodDelete || m == http.MethodPatch
}

func isJSONContentType(v string) bool {
	if strings.TrimSpace(v) == "" {
		return false
	}
	mt, _, err := mime.ParseMediaType(v)
	if err != nil {
		return false
	}
	return strings.EqualFold(mt, "application/json")
}

func (s *Server) requireAuth() bool {
	return !config.IsLoopbackListen(s.deps.ListenAddr)
}

func (s *Server) checkBearer(r *http.Request) bool {
	auth := r.Header.Get("Authorization")
	const prefix = "Bearer "
	if len(auth) <= len(prefix) || !strings.EqualFold(auth[:len(prefix)], prefix) {
		return false
	}
	token := strings.TrimSpace(auth[len(prefix):])
	if token == "" {
		return false
	}
	hash := s.deps.Daemon.AuthTokenHash()
	if hash == "" {
		return false
	}
	sum := sha256.Sum256([]byte(token))
	got := hex.EncodeToString(sum[:])
	return subtle.ConstantTimeCompare([]byte(got), []byte(strings.ToLower(strings.TrimSpace(hash)))) == 1
}

func (s *Server) ensureCSRFCookie(w http.ResponseWriter, r *http.Request) string {
	if c, err := r.Cookie(csrfCookieName); err == nil && c.Value != "" {
		return c.Value
	}
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return ""
	}
	tok := hex.EncodeToString(buf)
	http.SetCookie(w, &http.Cookie{
		Name:     csrfCookieName,
		Value:    tok,
		Path:     "/",
		SameSite: http.SameSiteStrictMode,
		HttpOnly: false,
		Secure:   false,
	})
	return tok
}

func (s *Server) checkCSRF(r *http.Request) *APIError {
	cookie, err := r.Cookie(csrfCookieName)
	if err != nil || cookie.Value == "" {
		return NewError(403, "CSRF_FAILED", "CSRF 校验失败：缺少令牌 Cookie", map[string]any{"reason": "missing_token"})
	}
	header := r.Header.Get("X-CSRF-Token")
	if header == "" {
		return NewError(403, "CSRF_FAILED", "CSRF 校验失败：缺少 X-CSRF-Token 请求头", map[string]any{"reason": "missing_token"})
	}
	if subtle.ConstantTimeCompare([]byte(header), []byte(cookie.Value)) != 1 {
		return NewError(403, "CSRF_FAILED", "CSRF 校验失败：令牌不匹配", map[string]any{"reason": "token_mismatch"})
	}
	if origin := r.Header.Get("Origin"); origin != "" {
		if origin != "http://"+r.Host {
			return NewError(403, "CSRF_FAILED", "CSRF 校验失败：跨源请求被拒绝", map[string]any{"reason": "origin_mismatch"})
		}
	}
	if !s.allowedHost(r.Host) {
		return NewError(403, "CSRF_FAILED", "CSRF 校验失败：Host 不被允许", map[string]any{"reason": "host_mismatch"})
	}
	return nil
}

func (s *Server) allowedHost(hostport string) bool {
	if hostport == "" {
		return false
	}
	host := hostport
	if h, _, err := net.SplitHostPort(hostport); err == nil {
		host = h
	} else {
		host = strings.Trim(hostport, "[]")
	}
	host = strings.TrimSuffix(host, ".")
	l := strings.ToLower(host)
	if l == "127.0.0.1" || l == "localhost" || l == "::1" {
		return true
	}
	if !config.IsLoopbackListen(s.deps.ListenAddr) {
		if h, _, err := net.SplitHostPort(s.deps.ListenAddr); err == nil {
			if strings.EqualFold(strings.TrimSuffix(h, "."), host) {
				return true
			}
		}
	}
	return false
}
