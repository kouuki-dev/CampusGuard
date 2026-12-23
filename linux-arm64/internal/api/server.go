package api

import (
	"context"
	"io/fs"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"campusguard/web"
)

// Deps are the dependencies required by the HTTP API server.
type Deps struct {
	Daemon     Daemon
	Version    string
	ListenAddr string
	WebFS      fs.FS
	RequestLog func(method, path string, status int, duration time.Duration)
}

// Server serves both the TCP API/panel and the Unix-socket control API.
type Server struct {
	deps Deps
	web  fs.FS
}

type ctxKey int

const (
	udsKey ctxKey = iota
	csrfKey
)

// New builds an API server. The returned *Server itself is the TCP handler.
func New(deps Deps) *Server {
	webFS := deps.WebFS
	if webFS == nil {
		webFS = web.Files
	}
	if deps.ListenAddr == "" {
		deps.ListenAddr = "127.0.0.1:17219"
	}
	return &Server{deps: deps, web: webFS}
}

// TCPHandler returns the handler enforcing auth/CSRF/Host checks.
func (s *Server) TCPHandler() http.Handler { return s }

// UDSHandler returns a handler that marks requests as coming from the local
// Unix control socket (skipping CSRF and bearer checks).
func (s *Server) UDSHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := context.WithValue(r.Context(), udsKey, true)
		s.ServeHTTP(w, r.WithContext(ctx))
	})
}

func isUDS(r *http.Request) bool {
	v, _ := r.Context().Value(udsKey).(bool)
	return v
}

func csrfTokenFrom(r *http.Request) string {
	v, _ := r.Context().Value(csrfKey).(string)
	return v
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	rec := &statusRecorder{ResponseWriter: w, status: 200}
	defer func() {
		if rv := recover(); rv != nil {
			if !rec.wroteHeader {
				writeAPIError(rec, NewError(500, "INTERNAL_ERROR", "服务器内部错误", nil))
			}
		}
		if s.deps.RequestLog != nil {
			s.deps.RequestLog(r.Method, r.URL.Path, rec.status, time.Since(start))
		}
	}()

	setSecurityHeaders(rec)
	w = rec

	// Request body limit (64 KiB).
	r.Body = http.MaxBytesReader(w, r.Body, 64*1024)

	// Bearer auth for non-loopback TCP listeners.
	if !isUDS(r) && s.requireAuth() {
		if !s.checkBearer(r) {
			writeAPIError(w, NewError(401, "AUTH_REQUIRED", "缺少或错误的访问令牌", nil))
			return
		}
	}

	// CSRF cookie lifecycle + token capture.
	token := ""
	if !isUDS(r) {
		if r.Method == http.MethodGet {
			token = s.ensureCSRFCookie(w, r)
		} else if c, err := r.Cookie("cg_csrf"); err == nil {
			token = c.Value
		}
	}
	r = r.WithContext(context.WithValue(r.Context(), csrfKey, token))

	// Write requests must be JSON and (on TCP) pass CSRF/Origin/Host checks.
	if isWriteMethod(r.Method) {
		if !isJSONContentType(r.Header.Get("Content-Type")) {
			writeAPIError(w, NewError(415, "UNSUPPORTED_MEDIA_TYPE", "写请求必须使用 application/json", nil))
			return
		}
		if !isUDS(r) {
			if aerr := s.checkCSRF(r); aerr != nil {
				writeAPIError(w, aerr)
				return
			}
		}
	}

	path := r.URL.Path
	if path == "/api" || strings.HasPrefix(path, "/api/") {
		s.routeAPI(w, r)
		return
	}
	s.routeStatic(w, r)
}

func (s *Server) routeAPI(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Path
	type endpoint struct {
		methods []string
		handler func(http.ResponseWriter, *http.Request)
	}
	routes := map[string]endpoint{
		"/api/v1/status":     {[]string{http.MethodGet}, s.handleStatus},
		"/api/v1/config":     {[]string{http.MethodGet, http.MethodPut, http.MethodDelete}, s.handleConfig},
		"/api/v1/check":      {[]string{http.MethodPost}, s.handleCheck},
		"/api/v1/pause":      {[]string{http.MethodPost}, s.handlePause},
		"/api/v1/resume":     {[]string{http.MethodPost}, s.handleResume},
		"/api/v1/logs":       {[]string{http.MethodGet}, s.handleLogs},
		"/api/v1/interfaces": {[]string{http.MethodGet}, s.handleInterfaces},
	}
	ep, ok := routes[path]
	if !ok {
		writeAPIError(w, NewError(404, "NOT_FOUND", "接口路径不存在", nil))
		return
	}
	for _, m := range ep.methods {
		if r.Method == m {
			ep.handler(w, r)
			return
		}
	}
	w.Header().Set("Allow", strings.Join(ep.methods, ", "))
	writeAPIError(w, NewError(405, "METHOD_NOT_ALLOWED", "不支持的请求方法", nil))
}

func (s *Server) routeStatic(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Path
	var name, ctype string
	switch path {
	case "/", "/index.html":
		name, ctype = "index.html", "text/html; charset=utf-8"
	case "/style.css":
		name, ctype = "style.css", "text/css; charset=utf-8"
	case "/app.js":
		name, ctype = "app.js", "text/javascript; charset=utf-8"
	default:
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte("404 page not found\n"))
		return
	}
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusMethodNotAllowed)
		_, _ = w.Write([]byte("405 method not allowed\n"))
		return
	}
	data, err := fs.ReadFile(s.web, name)
	if err != nil {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte("404 page not found\n"))
		return
	}
	w.Header().Set("Content-Type", ctype)
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

// HTTPServer configures timeouts and the connection cap for a listener.
func (s *Server) HTTPServer(h http.Handler) *http.Server {
	limiter := &connLimiter{max: 64}
	return &http.Server{
		Handler:           h,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      45 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    16 * 1024,
		ConnState:         limiter.onState,
	}
}

type connLimiter struct {
	mu     sync.Mutex
	active int
	max    int
}

func (c *connLimiter) onState(conn net.Conn, state http.ConnState) {
	switch state {
	case http.StateNew:
		c.mu.Lock()
		c.active++
		over := c.active > c.max
		c.mu.Unlock()
		if over {
			_ = conn.Close()
		}
	case http.StateHijacked, http.StateClosed:
		c.mu.Lock()
		if c.active > 0 {
			c.active--
		}
		c.mu.Unlock()
	}
}

type statusRecorder struct {
	http.ResponseWriter
	status      int
	wroteHeader bool
}

func (s *statusRecorder) WriteHeader(code int) {
	if s.wroteHeader {
		return
	}
	s.wroteHeader = true
	s.status = code
	s.ResponseWriter.WriteHeader(code)
}

func (s *statusRecorder) Write(p []byte) (int, error) {
	if !s.wroteHeader {
		s.WriteHeader(http.StatusOK)
	}
	return s.ResponseWriter.Write(p)
}
