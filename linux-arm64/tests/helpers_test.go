package tests

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"campusguard/internal/config"
	"campusguard/internal/daemon"
	"campusguard/internal/network"
	"campusguard/internal/srun"
)

// ---------------------------------------------------------------------------
// Environment / config helpers
// ---------------------------------------------------------------------------

// setupEnv relocates all fixed paths into a temporary root and provides a
// temporary machine-id for credential key derivation.
func setupEnv(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	t.Setenv("CAMPUSGUARD_CONFIG_DIR", filepath.Join(root, "etc"))
	t.Setenv("CAMPUSGUARD_DATA_DIR", filepath.Join(root, "lib"))
	t.Setenv("CAMPUSGUARD_LOG_DIR", filepath.Join(root, "log"))
	t.Setenv("CAMPUSGUARD_SOCKET", filepath.Join(root, "run", "control.sock"))

	mid := filepath.Join(root, "machine-id")
	if err := os.WriteFile(mid, []byte("campusguard-test-machine-id\n"), 0o600); err != nil {
		t.Fatalf("write machine-id: %v", err)
	}
	old := config.MachineIDPath
	config.MachineIDPath = mid
	t.Cleanup(func() { config.MachineIDPath = old })
	if err := os.MkdirAll(config.ConfigDir(), 0o700); err != nil {
		t.Fatalf("mkdir config dir: %v", err)
	}
	return root
}

// ---------------------------------------------------------------------------
// Fake network.SystemReader
// ---------------------------------------------------------------------------

type gwState struct {
	gateway   string
	ambiguous bool
	err       error
}

// FakeReader is an in-memory SystemReader for deterministic daemon tests.
type FakeReader struct {
	mu       sync.Mutex
	ifaces   map[string]*network.Interface
	gateways map[string]gwState
	ssids    map[string]string
	ssidErrs map[string]error
}

func newFakeReader() *FakeReader {
	eth0GW := "172.19.0.1"
	eth0 := &network.Interface{
		Name:      "eth0",
		Type:      "wired",
		OperState: "up",
		MAC:       "aa:bb:cc:dd:ee:ff",
		IPv4:      []string{"172.19.3.21"},
		Gateway:   &eth0GW,
	}
	wlanGW := "192.168.43.1"
	wlan0 := &network.Interface{
		Name:      "wlan0",
		Type:      "wireless",
		OperState: "up",
		MAC:       "11:22:33:44:55:66",
		IPv4:      []string{"172.19.3.22"},
		Gateway:   &wlanGW,
	}
	return &FakeReader{
		ifaces: map[string]*network.Interface{"eth0": eth0, "wlan0": wlan0},
		gateways: map[string]gwState{
			"eth0":  {gateway: "172.19.0.1"},
			"wlan0": {gateway: "172.19.0.1"},
		},
		ssids:    map[string]string{"wlan0": "SZTU"},
		ssidErrs: map[string]error{},
	}
}

func cloneInterface(in *network.Interface) *network.Interface {
	out := *in
	out.IPv4 = append([]string(nil), in.IPv4...)
	if in.Gateway != nil {
		g := *in.Gateway
		out.Gateway = &g
	}
	if in.SSID != nil {
		s := *in.SSID
		out.SSID = &s
	}
	if in.SSIDError != nil {
		e := *in.SSIDError
		out.SSIDError = &e
	}
	return &out
}

func (r *FakeReader) Interfaces() ([]network.Interface, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]network.Interface, 0, len(r.ifaces))
	for _, n := range []string{"eth0", "wlan0"} {
		if in, ok := r.ifaces[n]; ok {
			out = append(out, *cloneInterface(in))
		}
	}
	return out, nil
}

func (r *FakeReader) Interface(name string) (*network.Interface, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	in, ok := r.ifaces[name]
	if !ok {
		return nil, network.ErrInterfaceNotFound
	}
	return cloneInterface(in), nil
}

func (r *FakeReader) DefaultGateway(iface string) (string, bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	g, ok := r.gateways[iface]
	if !ok {
		return "", false, network.ErrNoGateway
	}
	return g.gateway, g.ambiguous, g.err
}

func (r *FakeReader) SSID(iface string) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := r.ssidErrs[iface]; err != nil {
		return "", err
	}
	s, ok := r.ssids[iface]
	if !ok {
		return "", &network.SSIDError{Reason: "not_connected"}
	}
	return s, nil
}

func (r *FakeReader) IPv4(iface string) ([]string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	in, ok := r.ifaces[iface]
	if !ok {
		return nil, network.ErrInterfaceNotFound
	}
	return append([]string(nil), in.IPv4...), nil
}

func (r *FakeReader) MAC(iface string) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	in, ok := r.ifaces[iface]
	if !ok {
		return "", network.ErrInterfaceNotFound
	}
	return strings.ToLower(in.MAC), nil
}

func (r *FakeReader) setGateway(iface, gw string, ambiguous bool, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.gateways[iface] = gwState{gateway: gw, ambiguous: ambiguous, err: err}
}

func (r *FakeReader) setSSID(iface string, ssid string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.ssids[iface] = ssid
	delete(r.ssidErrs, iface)
}

func (r *FakeReader) setSSIDError(iface string, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.ssidErrs[iface] = err
}

// ---------------------------------------------------------------------------
// Mock Srun portal
// ---------------------------------------------------------------------------

type portalRequest struct {
	Method string
	Path   string
	Query  string
}

// MockPortal is a controllable httptest Srun3K portal.
type MockPortal struct {
	Server *httptest.Server

	mu       sync.Mutex
	requests []portalRequest

	// Page behavior.
	PageStatus  int
	PageHeaders http.Header
	PageBody    string
	PageIP      string
	RedirectTo  string

	// rad_user_info behavior: "offline" (default), "online", "invalid", "status500", "speed_limit".
	RadStatus string
	RadIP     string

	// get_challenge behavior.
	Challenge   string
	ChallengeIP string
	ChallengeNo string

	// srun_portal behavior.
	LoginError    string
	LoginErrorMsg string
	LoginIP       string
	LoginStatus   int
}

func newMockPortal(t *testing.T) *MockPortal {
	t.Helper()
	p := &MockPortal{
		PageIP:      "172.19.3.21",
		RadStatus:   "offline",
		RadIP:       "172.19.3.21",
		Challenge:   "mock-challenge-123",
		ChallengeIP: "172.19.3.21",
		LoginIP:     "172.19.3.21",
	}
	p.Server = httptest.NewServer(http.HandlerFunc(p.handle))
	t.Cleanup(p.Server.Close)
	return p
}

func (p *MockPortal) URL() string { return p.Server.URL }

func (p *MockPortal) host() string {
	return strings.TrimPrefix(strings.TrimPrefix(p.Server.URL, "http://"), "https://")
}

// Client returns an HTTP client with cross-host redirect protection matching
// the production client contract.
func (p *MockPortal) Client() *http.Client {
	host := p.host()
	return &http.Client{
		Timeout: 5 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return fmt.Errorf("too many redirects")
			}
			if !strings.EqualFold(req.URL.Host, host) {
				return network.ErrCrossHostRedirect
			}
			return nil
		},
	}
}

func (p *MockPortal) Factory() func(string, net.IP) *srun.Client {
	return func(iface string, ip net.IP) *srun.Client {
		return &srun.Client{BaseURL: p.URL(), HTTPClient: p.Client()}
	}
}

func (p *MockPortal) handle(w http.ResponseWriter, r *http.Request) {
	p.mu.Lock()
	p.requests = append(p.requests, portalRequest{Method: r.Method, Path: r.URL.Path, Query: r.URL.RawQuery})
	pageStatus := p.PageStatus
	headers := p.PageHeaders
	pageBody := p.PageBody
	pageIP := p.PageIP
	redirectTo := p.RedirectTo
	radStatus := p.RadStatus
	radIP := p.RadIP
	challenge := p.Challenge
	challengeIP := p.ChallengeIP
	challengeNo := p.ChallengeNo
	loginError := p.LoginError
	loginErrorMsg := p.LoginErrorMsg
	loginIP := p.LoginIP
	loginStatus := p.LoginStatus
	p.mu.Unlock()

	cb := r.URL.Query().Get("callback")
	jsonp := func(obj any) string {
		b, _ := json.Marshal(obj)
		if cb == "" {
			return string(b)
		}
		return cb + "(" + string(b) + ")"
	}

	switch r.URL.Path {
	case "/", "/index_1.html":
		if redirectTo != "" {
			http.Redirect(w, r, redirectTo, http.StatusFound)
			return
		}
		if pageStatus != 0 {
			w.WriteHeader(pageStatus)
			_, _ = io.WriteString(w, "error")
			return
		}
		if headers == nil {
			w.Header().Set("SRunFlag", "srun_bx1")
			w.Header().Set("Srun-Server", "srun3k/2.0")
		} else {
			for k, vs := range headers {
				for _, v := range vs {
					w.Header().Add(k, v)
				}
			}
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		body := pageBody
		if body == "" {
			body = fmt.Sprintf(`<html><body><form><input name="ac_id" value="1"><input name="ip" value="%s"></form></body></html>`, pageIP)
		}
		_, _ = io.WriteString(w, body)

	case "/cgi-bin/rad_user_info":
		switch radStatus {
		case "status500":
			w.WriteHeader(http.StatusInternalServerError)
			return
		case "invalid":
			_, _ = io.WriteString(w, "this is not json")
		case "online":
			obj := map[string]any{"error": "ok", "res": "ok"}
			if radIP != "" {
				obj["online_ip"] = radIP
			}
			_, _ = io.WriteString(w, jsonp(obj))
		case "speed_limit":
			obj := map[string]any{"error": "speed_limit_error", "ecode": "0"}
			if radIP != "" {
				obj["online_ip"] = radIP
			}
			_, _ = io.WriteString(w, jsonp(obj))
		default: // offline
			obj := map[string]any{"error": "not_online", "ecode": "0"}
			if radIP != "" {
				obj["online_ip"] = radIP
			}
			_, _ = io.WriteString(w, jsonp(obj))
		}

	case "/cgi-bin/get_challenge":
		if challengeNo != "" {
			_, _ = io.WriteString(w, challengeNo)
			return
		}
		obj := map[string]any{"challenge": challenge, "error": "ok"}
		if challengeIP != "" {
			obj["client_ip"] = challengeIP
		}
		_, _ = io.WriteString(w, jsonp(obj))

	case "/cgi-bin/srun_portal":
		if loginStatus != 0 {
			w.WriteHeader(loginStatus)
			return
		}
		if loginError != "" {
			msg := loginErrorMsg
			if msg == "" {
				msg = "rejected: " + loginError
			}
			_, _ = io.WriteString(w, jsonp(map[string]any{"error": loginError, "error_msg": msg}))
			return
		}
		obj := map[string]any{"error": "ok", "res": "ok", "suc_msg": "login ok"}
		if loginIP != "" {
			obj["online_ip"] = loginIP
		}
		_, _ = io.WriteString(w, jsonp(obj))

	default:
		http.NotFound(w, r)
	}
}

func (p *MockPortal) set(fn func(p *MockPortal)) {
	p.mu.Lock()
	defer p.mu.Unlock()
	fn(p)
}

func (p *MockPortal) Requests() []portalRequest {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]portalRequest(nil), p.requests...)
}

func (p *MockPortal) Paths() []string {
	reqs := p.Requests()
	out := make([]string, 0, len(reqs))
	for _, r := range reqs {
		out = append(out, r.Path)
	}
	return out
}

func (p *MockPortal) CountPath(path string) int {
	n := 0
	for _, r := range p.Requests() {
		if r.Path == path {
			n++
		}
	}
	return n
}

func (p *MockPortal) LastQuery(path string) string {
	reqs := p.Requests()
	for i := len(reqs) - 1; i >= 0; i-- {
		if reqs[i].Path == path {
			return reqs[i].Query
		}
	}
	return ""
}

func (p *MockPortal) ResetRequests() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.requests = nil
}

// ---------------------------------------------------------------------------
// Fake extranet prober
// ---------------------------------------------------------------------------

type fakeProber struct {
	name      string
	reachable bool
	detail    string
}

func (f fakeProber) Check(ctx context.Context) (bool, string) {
	if f.reachable {
		return true, f.name + ":ok"
	}
	return false, f.name + ":error"
}

func extranetFactory(ms, moz bool) func(string, net.IP) []network.Prober {
	return func(iface string, ip net.IP) []network.Prober {
		return []network.Prober{
			fakeProber{name: "microsoft", reachable: ms},
			fakeProber{name: "mozilla", reachable: moz},
		}
	}
}

// ---------------------------------------------------------------------------
// Daemon construction helpers
// ---------------------------------------------------------------------------

func fixedClock(t time.Time) daemon.Clock {
	return fixed{now: t}
}

type fixed struct{ now time.Time }

func (f fixed) Now() time.Time                         { return f.now }
func (f fixed) After(d time.Duration) <-chan time.Time { return make(chan time.Time) }

type daemonOpts struct {
	portal          *MockPortal
	msReachable     bool
	mozReachable    bool
	extranetFactory func(string, net.IP) []network.Prober
	clock           daemon.Clock
}

func newConfiguredDaemon(t *testing.T, reader *FakeReader, opts daemonOpts) *daemon.Daemon {
	t.Helper()
	setupEnv(t)
	cfg := config.Config{
		Version:         1,
		NetworkMode:     config.ModeWired,
		Interface:       "eth0",
		InterfaceMAC:    "aa:bb:cc:dd:ee:ff",
		BoundGateway:    "172.19.0.1",
		Username:        "20230001",
		ListenAddr:      config.DefaultListen,
		IntervalSeconds: 30,
	}
	if err := config.Save(cfg); err != nil {
		t.Fatalf("save config: %v", err)
	}
	if err := config.SaveCredentials("20230001", "test-password-123"); err != nil {
		t.Fatalf("save credentials: %v", err)
	}
	return buildDaemon(t, reader, opts)
}

func newUnconfiguredDaemon(t *testing.T, reader *FakeReader, opts daemonOpts) *daemon.Daemon {
	t.Helper()
	setupEnv(t)
	if err := config.Save(config.Default()); err != nil {
		t.Fatalf("save default config: %v", err)
	}
	return buildDaemon(t, reader, opts)
}

func buildDaemon(t *testing.T, reader *FakeReader, opts daemonOpts) *daemon.Daemon {
	t.Helper()
	o := daemon.Options{
		Version: "test",
		Reader:  reader,
	}
	if opts.portal != nil {
		o.PortalClientFactory = opts.portal.Factory()
	}
	if opts.extranetFactory != nil {
		o.ExtranetFactory = opts.extranetFactory
	} else if opts.portal != nil {
		o.ExtranetFactory = extranetFactory(opts.msReachable, opts.mozReachable)
	}
	if opts.clock != nil {
		o.Clock = opts.clock
	}
	d, err := daemon.New(o)
	if err != nil {
		t.Fatalf("daemon.New: %v", err)
	}
	t.Cleanup(func() { _ = d.Stop() })
	return d
}

func strPtr(s string) *string { return &s }
func boolPtr(b bool) *bool    { return &b }
func intPtr(i int) *int       { return &i }
