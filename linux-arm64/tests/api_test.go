package tests

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"campusguard/internal/api"
	"campusguard/internal/config"
	"campusguard/internal/daemon"
)

type apiHarness struct {
	t      *testing.T
	srv    *httptest.Server
	d      *daemon.Daemon
	portal *MockPortal
	reader *FakeReader
	token  string
}

type apiResp struct {
	Status  int
	Header  http.Header
	Body    []byte
	Cookies []*http.Cookie
}

func newAPIHarness(t *testing.T, configured bool) *apiHarness {
	t.Helper()
	reader := newFakeReader()
	portal := newMockPortal(t)
	opts := daemonOpts{portal: portal, extranetFactory: extranetFactory(false, false)}
	var d *daemon.Daemon
	if configured {
		d = newConfiguredDaemon(t, reader, opts)
	} else {
		d = newUnconfiguredDaemon(t, reader, opts)
	}
	apiSrv := api.New(api.Deps{Daemon: d, Version: "1.0.0", ListenAddr: "127.0.0.1:17219"})
	ts := httptest.NewServer(apiSrv.TCPHandler())
	t.Cleanup(ts.Close)
	return &apiHarness{t: t, srv: ts, d: d, portal: portal, reader: reader}
}

func (h *apiHarness) do(method, path, body string, mutate func(*http.Request)) apiResp {
	h.t.Helper()
	var rdr io.Reader
	if body != "" {
		rdr = strings.NewReader(body)
	}
	req, err := http.NewRequest(method, h.srv.URL+path, rdr)
	if err != nil {
		h.t.Fatalf("NewRequest: %v", err)
	}
	if method != http.MethodGet && body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if method != http.MethodGet && h.token != "" {
		req.Header.Set("Cookie", "cg_csrf="+h.token)
		req.Header.Set("X-CSRF-Token", h.token)
	}
	if method == http.MethodGet && h.token != "" {
		req.Header.Set("Cookie", "cg_csrf="+h.token)
	}
	if mutate != nil {
		mutate(req)
	}
	resp, err := h.srv.Client().Do(req)
	if err != nil {
		h.t.Fatalf("%s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		h.t.Fatalf("read response body: %v", err)
	}
	return apiResp{Status: resp.StatusCode, Header: resp.Header.Clone(), Body: data, Cookies: resp.Cookies()}
}

func (h *apiHarness) initToken() {
	h.t.Helper()
	r := h.do(http.MethodGet, "/api/v1/status", "", nil)
	if r.Status != http.StatusOK {
		h.t.Fatalf("GET /api/v1/status = %d, body=%s", r.Status, r.Body)
	}
	var st api.Status
	if err := json.Unmarshal(r.Body, &st); err != nil {
		h.t.Fatalf("decode status: %v", err)
	}
	if st.CSRFToken == "" {
		h.t.Fatal("status.csrf_token is empty")
	}
	h.token = st.CSRFToken
	found := false
	for _, c := range r.Cookies {
		if c.Name == "cg_csrf" {
			found = true
			if c.Value != st.CSRFToken {
				h.t.Errorf("cookie cg_csrf=%q != status.csrf_token=%q", c.Value, st.CSRFToken)
			}
			if c.SameSite != http.SameSiteStrictMode {
				h.t.Errorf("cg_csrf SameSite = %v, want Strict", c.SameSite)
			}
			if c.HttpOnly {
				h.t.Error("cg_csrf must not be HttpOnly so the panel JS can read it")
			}
		}
	}
	if !found {
		h.t.Error("GET /api/v1/status did not set cg_csrf cookie")
	}
}

func decodeAPIError(t *testing.T, body []byte) api.ErrorResponse {
	t.Helper()
	var er api.ErrorResponse
	if err := json.Unmarshal(body, &er); err != nil {
		t.Fatalf("decode error response %q: %v", body, err)
	}
	if er.Error.Code == "" {
		t.Fatalf("error response missing error.code: %s", body)
	}
	return er
}

func TestAPIStatusConfigCheckPauseResumeLogsInterfacesLifecycle(t *testing.T) {
	h := newAPIHarness(t, false)
	h.initToken()

	// --- GET /api/v1/status (unconfigured) ---
	stResp := h.do(http.MethodGet, "/api/v1/status", "", nil)
	if stResp.Status != http.StatusOK {
		t.Fatalf("status = %d", stResp.Status)
	}
	if ct := stResp.Header.Get("Content-Type"); !strings.Contains(ct, "application/json") {
		t.Errorf("status Content-Type = %q", ct)
	}
	if stResp.Header.Get("X-Content-Type-Options") != "nosniff" ||
		stResp.Header.Get("Cache-Control") != "no-store" {
		t.Errorf("missing security headers: %v", stResp.Header)
	}
	var st api.Status
	if err := json.Unmarshal(stResp.Body, &st); err != nil {
		t.Fatalf("decode status: %v", err)
	}
	if st.State != "UNCONFIGURED" || st.Configured || st.Online != nil ||
		st.Username != "" || st.PasswordSaved || st.IntervalSeconds != 30 ||
		st.FailureThreshold != 3 || st.Paused || st.LastResult != nil ||
		st.LastCheckAt != nil || st.NextCheckAt != nil || st.CSRFToken != h.token {
		t.Errorf("unexpected unconfigured status: %+v", st)
	}
	var rawStatus map[string]any
	_ = json.Unmarshal(stResp.Body, &rawStatus)
	if _, ok := rawStatus["password"]; ok {
		t.Error("status response contains a forbidden 'password' field")
	}

	// --- GET /api/v1/config (unconfigured) ---
	r := h.do(http.MethodGet, "/api/v1/config", "", nil)
	if r.Status != http.StatusOK {
		t.Fatalf("GET config = %d body=%s", r.Status, r.Body)
	}
	var cfgView api.ConfigView
	if err := json.Unmarshal(r.Body, &cfgView); err != nil {
		t.Fatalf("decode config: %v", err)
	}
	if cfgView.Configured || cfgView.NetworkMode != "wired" || cfgView.Interface != "" ||
		cfgView.BoundGateway != "" || cfgView.Username != "" || cfgView.PasswordSaved ||
		cfgView.ListenAddr != "127.0.0.1:17219" || cfgView.IntervalSeconds != 30 || cfgView.AuthEnabled {
		t.Errorf("unexpected unconfigured config view: %+v", cfgView)
	}

	// --- PUT /api/v1/config (first bind) ---
	r = h.do(http.MethodPut, "/api/v1/config", `{
		"network_mode":"wired","interface":"eth0","username":"20230001",
		"password":"api-secret-pass","interval_seconds":60
	}`, nil)
	if r.Status != http.StatusOK {
		t.Fatalf("PUT config = %d body=%s", r.Status, r.Body)
	}
	if strings.Contains(string(r.Body), "api-secret-pass") {
		t.Error("PUT config response leaked plaintext password")
	}
	var saveResp api.SaveConfigResponse
	if err := json.Unmarshal(r.Body, &saveResp); err != nil {
		t.Fatalf("decode save response: %v", err)
	}
	if !saveResp.Config.Configured || !saveResp.Config.PasswordSaved ||
		saveResp.Config.Interface != "eth0" || saveResp.Config.InterfaceMAC != "aa:bb:cc:dd:ee:ff" ||
		saveResp.Config.BoundGateway != "172.19.0.1" || saveResp.Config.Username != "20230001" ||
		saveResp.Config.IntervalSeconds != 60 {
		t.Errorf("saved config view = %+v", saveResp.Config)
	}
	if !saveResp.Status.Configured || saveResp.Status.State != "RUNNING" {
		t.Errorf("status after save = %+v", saveResp.Status)
	}
	if saveResp.Login != nil {
		t.Errorf("login result should be nil when save_and_login=false: %+v", saveResp.Login)
	}
	if saveResp.RestartRequired {
		t.Error("restart_required should be false when listen_addr unchanged")
	}
	if got, err := config.LoadCredentials("20230001"); err != nil || got != "api-secret-pass" {
		t.Fatalf("stored credentials = %q err=%v", got, err)
	}

	// GET config now reflects save and never returns password.
	r = h.do(http.MethodGet, "/api/v1/config", "", nil)
	if strings.Contains(string(r.Body), "api-secret-pass") {
		t.Error("GET config leaked plaintext password")
	}
	cfgView = api.ConfigView{}
	if err := json.Unmarshal(r.Body, &cfgView); err != nil {
		t.Fatalf("decode config: %v", err)
	}
	if !cfgView.Configured || !cfgView.PasswordSaved || cfgView.Username != "20230001" ||
		cfgView.BoundGateway != "172.19.0.1" {
		t.Errorf("config after save = %+v", cfgView)
	}

	// --- PUT config: blank password reuses old password ---
	r = h.do(http.MethodPut, "/api/v1/config", `{"username":"20230001","password":""}`, nil)
	if r.Status != http.StatusOK {
		t.Fatalf("PUT config blank password = %d body=%s", r.Status, r.Body)
	}
	if got, err := config.LoadCredentials("20230001"); err != nil || got != "api-secret-pass" {
		t.Errorf("blank password did not reuse old secret: %q err=%v", got, err)
	}

	// --- PUT config: username changed with blank password rejected ---
	r = h.do(http.MethodPut, "/api/v1/config", `{"username":"20230002","password":""}`, nil)
	if r.Status != http.StatusUnprocessableEntity {
		t.Fatalf("change username blank password = %d body=%s", r.Status, r.Body)
	}
	if er := decodeAPIError(t, r.Body); er.Error.Code != "PASSWORD_REQUIRED_FOR_NEW_USERNAME" {
		t.Errorf("error code = %q", er.Error.Code)
	}

	// --- PUT config: non-loopback listen without auth rejected ---
	r = h.do(http.MethodPut, "/api/v1/config", `{"listen_addr":"0.0.0.0:8080"}`, nil)
	if r.Status != http.StatusUnprocessableEntity {
		t.Fatalf("non-loopback listen = %d body=%s", r.Status, r.Body)
	}
	if er := decodeAPIError(t, r.Body); er.Error.Code != "LISTEN_AUTH_REQUIRED" {
		t.Errorf("error code = %q, want LISTEN_AUTH_REQUIRED", er.Error.Code)
	}
	if cfg, _ := config.Load(); cfg.ListenAddr != "127.0.0.1:17219" {
		t.Errorf("listen_addr was persisted despite rejection: %q", cfg.ListenAddr)
	}

	// --- PUT config: change loopback listen requires restart ---
	r = h.do(http.MethodPut, "/api/v1/config", `{"listen_addr":"127.0.0.1:18080"}`, nil)
	if r.Status != http.StatusOK {
		t.Fatalf("PUT loopback listen = %d body=%s", r.Status, r.Body)
	}
	var listenResp api.SaveConfigResponse
	_ = json.Unmarshal(r.Body, &listenResp)
	if !listenResp.RestartRequired {
		t.Error("restart_required = false after listen_addr change")
	}

	// --- POST /api/v1/check (runs full mock login) ---
	checkResp := h.do(http.MethodPost, "/api/v1/check", `{}`, nil)
	if checkResp.Status != http.StatusOK {
		t.Fatalf("POST check = %d body=%s", checkResp.Status, checkResp.Body)
	}
	var cr api.CheckResponse
	if err := json.Unmarshal(checkResp.Body, &cr); err != nil {
		t.Fatalf("decode check response: %v", err)
	}
	if cr.Result.Outcome != "login_success" || cr.Result.ReasonCode != "OK_LOGIN_SUCCESS" ||
		cr.State != "RUNNING" || cr.Online == nil || !*cr.Online || cr.Paused ||
		cr.ConsecutiveFailures != 0 {
		t.Errorf("check response = %+v", cr)
	}
	if h.portal.CountPath("/cgi-bin/get_challenge") != 1 || h.portal.CountPath("/cgi-bin/srun_portal") != 1 {
		t.Errorf("check did not perform full login flow: paths=%v", h.portal.Paths())
	}

	// --- GET /api/v1/logs ---
	logsResp := h.do(http.MethodGet, "/api/v1/logs", "", nil)
	if logsResp.Status != http.StatusOK {
		t.Fatalf("GET logs = %d body=%s", logsResp.Status, logsResp.Body)
	}
	var lr api.LogsResponse
	if err := json.Unmarshal(logsResp.Body, &lr); err != nil {
		t.Fatalf("decode logs: %v", err)
	}
	if lr.Count != len(lr.Lines) || lr.Count == 0 || lr.Limit != 200 || lr.TotalBytes == 0 {
		t.Errorf("logs response = %+v", lr)
	}
	for _, line := range lr.Lines {
		if strings.Contains(line, "api-secret-pass") || strings.Contains(line, "mock-challenge-123") {
			t.Errorf("log line leaked secret/challenge: %q", line)
		}
	}

	// --- POST /api/v1/pause ---
	pauseResp := h.do(http.MethodPost, "/api/v1/pause", `{"reason":"maintenance"}`, nil)
	if pauseResp.Status != http.StatusOK {
		t.Fatalf("POST pause = %d body=%s", pauseResp.Status, pauseResp.Body)
	}
	var pausedSt api.Status
	if err := json.Unmarshal(pauseResp.Body, &pausedSt); err != nil {
		t.Fatalf("decode paused status: %v", err)
	}
	if pausedSt.State != "PAUSED" || !pausedSt.Paused || pausedSt.NextCheckAt != nil ||
		pausedSt.Pause.Kind == nil || *pausedSt.Pause.Kind != "manual" ||
		pausedSt.Pause.ReasonCode == nil || *pausedSt.Pause.ReasonCode != "USER_PAUSED" ||
		pausedSt.Pause.Reason == nil || *pausedSt.Pause.Reason != "maintenance" {
		t.Errorf("pause status = %+v", pausedSt)
	}

	// --- POST /api/v1/check while paused must be rejected without network ---
	before := len(h.portal.Requests())
	r = h.do(http.MethodPost, "/api/v1/check", `{}`, nil)
	if r.Status != http.StatusConflict {
		t.Fatalf("check while paused = %d body=%s", r.Status, r.Body)
	}
	if er := decodeAPIError(t, r.Body); er.Error.Code != "PAUSED" {
		t.Errorf("paused error code = %q", er.Error.Code)
	}
	if len(h.portal.Requests()) != before {
		t.Errorf("check while paused made network requests: %v", h.portal.Paths())
	}

	// --- POST /api/v1/resume triggers a round and resets failures ---
	resumeResp := h.do(http.MethodPost, "/api/v1/resume", `{}`, nil)
	if resumeResp.Status != http.StatusOK {
		t.Fatalf("POST resume = %d body=%s", resumeResp.Status, resumeResp.Body)
	}
	var resumedSt api.Status
	if err := json.Unmarshal(resumeResp.Body, &resumedSt); err != nil {
		t.Fatalf("decode resumed status: %v", err)
	}
	if resumedSt.State != "RUNNING" || resumedSt.Paused || resumedSt.ConsecutiveFailures != 0 ||
		resumedSt.LastResult == nil || resumedSt.LastResult.Outcome != "login_success" {
		t.Errorf("resume status = %+v", resumedSt)
	}

	// --- GET /api/v1/interfaces ---
	ifResp := h.do(http.MethodGet, "/api/v1/interfaces", "", nil)
	if ifResp.Status != http.StatusOK {
		t.Fatalf("GET interfaces = %d body=%s", ifResp.Status, ifResp.Body)
	}
	var ir api.InterfacesResponse
	if err := json.Unmarshal(ifResp.Body, &ir); err != nil {
		t.Fatalf("decode interfaces: %v", err)
	}
	if len(ir.Interfaces) != 2 || ir.ServerTime == "" {
		t.Fatalf("interfaces response = %+v", ir)
	}
	var ethFound, wlanFound bool
	for _, in := range ir.Interfaces {
		switch in.Name {
		case "eth0":
			ethFound = true
			if in.Type != "wired" || !in.Selected || len(in.IPv4) == 0 || in.IPv4[0] != "172.19.3.21" {
				t.Errorf("eth0 interface = %+v", in)
			}
		case "wlan0":
			wlanFound = true
			if in.Type != "wireless" || in.Selected {
				t.Errorf("wlan0 interface = %+v", in)
			}
		}
	}
	if !ethFound || !wlanFound {
		t.Errorf("interfaces missing eth0/wlan0, got %+v", ir.Interfaces)
	}

	// --- DELETE /api/v1/config clears credentials/logs and returns UNCONFIGURED ---
	delResp := h.do(http.MethodDelete, "/api/v1/config", `{}`, nil)
	if delResp.Status != http.StatusOK {
		t.Fatalf("DELETE config = %d body=%s", delResp.Status, delResp.Body)
	}
	var crClear api.ClearResponse
	if err := json.Unmarshal(delResp.Body, &crClear); err != nil {
		t.Fatalf("decode clear response: %v", err)
	}
	if !crClear.Cleared.Credentials || !crClear.Cleared.Logs ||
		crClear.Status.State != "UNCONFIGURED" || crClear.Status.Configured ||
		crClear.Status.PasswordSaved || crClear.Status.Username != "" ||
		crClear.Status.Paused || crClear.Status.ConsecutiveFailures != 0 {
		t.Errorf("clear response = %+v", crClear)
	}
	if config.CredentialsExist() {
		t.Error("credentials file still exists after DELETE config")
	}
	cfg, _ := config.Load()
	if cfg.Username != "" || cfg.BoundGateway != "172.19.0.1" || cfg.Interface != "eth0" {
		t.Errorf("config after DELETE = %+v, want binding preserved and username cleared", cfg)
	}
	// Idempotent second clear.
	delResp2 := h.do(http.MethodDelete, "/api/v1/config", `{}`, nil)
	if delResp2.Status != http.StatusOK {
		t.Errorf("second DELETE config = %d body=%s", delResp2.Status, delResp2.Body)
	}
}

func TestAPICSRFContentTypeAndErrorContract(t *testing.T) {
	h := newAPIHarness(t, false)
	h.initToken()

	validBody := `{"network_mode":"wired","interface":"eth0","username":"20230001","password":"csrf-secret"}`

	// Missing X-CSRF-Token header (cookie still present).
	r := h.do(http.MethodPut, "/api/v1/config", validBody, func(req *http.Request) {
		req.Header.Del("X-CSRF-Token")
	})
	if r.Status != http.StatusForbidden {
		t.Fatalf("missing token status = %d body=%s", r.Status, r.Body)
	}
	if er := decodeAPIError(t, r.Body); er.Error.Code != "CSRF_FAILED" || er.Error.Details["reason"] != "missing_token" {
		t.Errorf("missing token error = %+v", er.Error)
	}

	// Wrong token.
	r = h.do(http.MethodPut, "/api/v1/config", validBody, func(req *http.Request) {
		req.Header.Set("X-CSRF-Token", "deadbeef")
	})
	if r.Status != http.StatusForbidden {
		t.Fatalf("wrong token status = %d body=%s", r.Status, r.Body)
	}
	if er := decodeAPIError(t, r.Body); er.Error.Code != "CSRF_FAILED" || er.Error.Details["reason"] != "token_mismatch" {
		t.Errorf("wrong token error = %+v", er.Error)
	}

	// Cross-origin Origin header.
	r = h.do(http.MethodPut, "/api/v1/config", validBody, func(req *http.Request) {
		req.Header.Set("Origin", "http://evil.example")
	})
	if r.Status != http.StatusForbidden {
		t.Fatalf("evil origin status = %d body=%s", r.Status, r.Body)
	}
	if er := decodeAPIError(t, r.Body); er.Error.Code != "CSRF_FAILED" || er.Error.Details["reason"] != "origin_mismatch" {
		t.Errorf("origin mismatch error = %+v", er.Error)
	}

	// Host mismatch (DNS rebinding protection).
	r = h.do(http.MethodPut, "/api/v1/config", validBody, func(req *http.Request) {
		req.Host = "evil.example"
	})
	if r.Status != http.StatusForbidden {
		t.Fatalf("bad host status = %d body=%s", r.Status, r.Body)
	}
	if er := decodeAPIError(t, r.Body); er.Error.Code != "CSRF_FAILED" || er.Error.Details["reason"] != "host_mismatch" {
		t.Errorf("host mismatch error = %+v", er.Error)
	}

	// All CSRF failures must leave state untouched.
	if config.CredentialsExist() {
		t.Error("CSRF-rejected requests created credentials")
	}
	if cfg, _ := config.Load(); cfg.Username != "" || cfg.NetworkMode != "wired" || cfg.Interface != "" {
		t.Errorf("CSRF-rejected request modified config: %+v", cfg)
	}
	if st := h.d.Status(); st.State != "UNCONFIGURED" || st.Paused {
		t.Errorf("CSRF-rejected request modified status: %+v", st)
	}

	// Write without JSON Content-Type -> 415.
	r = h.do(http.MethodPut, "/api/v1/config", validBody, func(req *http.Request) {
		req.Header.Del("Content-Type")
	})
	if r.Status != http.StatusUnsupportedMediaType {
		t.Fatalf("non-json content type = %d body=%s", r.Status, r.Body)
	}
	if er := decodeAPIError(t, r.Body); er.Error.Code != "UNSUPPORTED_MEDIA_TYPE" {
		t.Errorf("415 error code = %q", er.Error.Code)
	}

	// Malformed JSON -> 400 VALIDATION_ERROR.
	r = h.do(http.MethodPut, "/api/v1/config", `{`, nil)
	if r.Status != http.StatusBadRequest {
		t.Fatalf("malformed json status = %d body=%s", r.Status, r.Body)
	}
	if er := decodeAPIError(t, r.Body); er.Error.Code != "VALIDATION_ERROR" {
		t.Errorf("malformed json code = %q", er.Error.Code)
	}

	// Body > 64 KiB -> 413 BODY_TOO_LARGE.
	huge := `{"reason":"` + strings.Repeat("a", 70*1024) + `"}`
	r = h.do(http.MethodPost, "/api/v1/pause", huge, nil)
	if r.Status != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized body status = %d body=%s", r.Status, r.Body)
	}
	if er := decodeAPIError(t, r.Body); er.Error.Code != "BODY_TOO_LARGE" {
		t.Errorf("oversized body code = %q", er.Error.Code)
	}

	// Pause with missing CSRF must not modify pause state.
	r = h.do(http.MethodPost, "/api/v1/pause", `{}`, func(req *http.Request) {
		req.Header.Del("X-CSRF-Token")
	})
	if r.Status != http.StatusForbidden {
		t.Errorf("pause missing CSRF status = %d", r.Status)
	}
	if st := h.d.Status(); st.Paused || st.State != "UNCONFIGURED" {
		t.Errorf("pause missing CSRF changed state: %+v", st)
	}

	// Method not allowed includes Allow header and uniform error body.
	r = h.do(http.MethodGet, "/api/v1/check", "", nil)
	if r.Status != http.StatusMethodNotAllowed {
		t.Fatalf("GET check status = %d body=%s", r.Status, r.Body)
	}
	if allow := r.Header.Get("Allow"); !strings.Contains(allow, "POST") {
		t.Errorf("405 Allow header = %q, want POST", allow)
	}
	if er := decodeAPIError(t, r.Body); er.Error.Code != "METHOD_NOT_ALLOWED" {
		t.Errorf("405 error code = %q", er.Error.Code)
	}

	// Unknown API path -> 404 NOT_FOUND.
	r = h.do(http.MethodGet, "/api/v1/does-not-exist", "", nil)
	if r.Status != http.StatusNotFound {
		t.Fatalf("unknown api status = %d", r.Status)
	}
	if er := decodeAPIError(t, r.Body); er.Error.Code != "NOT_FOUND" {
		t.Errorf("404 error code = %q", er.Error.Code)
	}

	// Unconfigured check -> 409 NOT_CONFIGURED, no portal requests.
	before := len(h.portal.Requests())
	r = h.do(http.MethodPost, "/api/v1/check", `{}`, nil)
	if r.Status != http.StatusConflict {
		t.Fatalf("unconfigured check status = %d body=%s", r.Status, r.Body)
	}
	if er := decodeAPIError(t, r.Body); er.Error.Code != "NOT_CONFIGURED" {
		t.Errorf("unconfigured check code = %q", er.Error.Code)
	}
	if len(h.portal.Requests()) != before {
		t.Error("unconfigured check made portal requests")
	}

	// Logs limit validation and clamp.
	r = h.do(http.MethodGet, "/api/v1/logs?limit=abc", "", nil)
	if r.Status != http.StatusBadRequest {
		t.Errorf("logs limit=abc status = %d", r.Status)
	}
	if er := decodeAPIError(t, r.Body); er.Error.Code != "VALIDATION_ERROR" || er.Error.Details["field"] != "limit" {
		t.Errorf("logs limit invalid error = %+v", er.Error)
	}
	if r = h.do(http.MethodGet, "/api/v1/logs?limit=0", "", nil); r.Status != http.StatusBadRequest {
		t.Errorf("logs limit=0 status = %d, want 400", r.Status)
	}
	r = h.do(http.MethodGet, "/api/v1/logs?limit=5000", "", nil)
	if r.Status != http.StatusOK {
		t.Fatalf("logs limit=5000 status = %d body=%s", r.Status, r.Body)
	}
	var lr api.LogsResponse
	_ = json.Unmarshal(r.Body, &lr)
	if lr.Limit != 1000 {
		t.Errorf("logs limit=5000 effective limit = %d, want 1000", lr.Limit)
	}
}

func TestAPIStaticEmbeddedPanelAndEmbedGoBlocked(t *testing.T) {
	h := newAPIHarness(t, false)

	index := h.do(http.MethodGet, "/", "", nil)
	if index.Status != http.StatusOK {
		t.Fatalf("GET / = %d body=%s", index.Status, index.Body)
	}
	if ct := index.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		t.Errorf("GET / Content-Type = %q", ct)
	}
	body := string(index.Body)
	if !strings.Contains(body, "<!DOCTYPE html>") || !strings.Contains(body, "CampusGuard") {
		t.Errorf("GET / did not return embedded index.html (len=%d)", len(body))
	}
	if strings.Contains(body, `src="http`) || strings.Contains(body, `href="http`) {
		t.Error("index.html contains external http(s) resources")
	}
	if csp := index.Header.Get("Content-Security-Policy"); !strings.Contains(csp, "default-src 'self'") {
		t.Errorf("CSP header = %q", csp)
	}
	if index.Header.Get("X-Frame-Options") != "DENY" ||
		index.Header.Get("X-Content-Type-Options") != "nosniff" ||
		index.Header.Get("Referrer-Policy") != "no-referrer" {
		t.Errorf("missing static security headers: %v", index.Header)
	}

	index2 := h.do(http.MethodGet, "/index.html", "", nil)
	if index2.Status != http.StatusOK || string(index2.Body) != body {
		t.Errorf("GET /index.html status=%d or body differs from /", index2.Status)
	}

	css := h.do(http.MethodGet, "/style.css", "", nil)
	if css.Status != http.StatusOK || !strings.HasPrefix(css.Header.Get("Content-Type"), "text/css") || len(css.Body) == 0 {
		t.Errorf("GET /style.css status=%d ct=%q len=%d", css.Status, css.Header.Get("Content-Type"), len(css.Body))
	}
	js := h.do(http.MethodGet, "/app.js", "", nil)
	if js.Status != http.StatusOK || !strings.HasPrefix(js.Header.Get("Content-Type"), "text/javascript") || len(js.Body) == 0 {
		t.Errorf("GET /app.js status=%d ct=%q len=%d", js.Status, js.Header.Get("Content-Type"), len(js.Body))
	}

	// Source files and arbitrary paths must never be served.
	for _, p := range []string{"/embed.go", "/go.mod", "/web/embed.go", "/../web/embed.go", "/secret.txt"} {
		r := h.do(http.MethodGet, p, "", nil)
		if r.Status != http.StatusNotFound {
			t.Errorf("GET %s status = %d, want 404", p, r.Status)
		}
		if strings.Contains(string(r.Body), "go:embed") || strings.Contains(string(r.Body), "package web") {
			t.Errorf("GET %s leaked source code: %s", p, r.Body)
		}
	}

	// Non-GET on static resources -> 405 (with valid CSRF for write method).
	h.initToken()
	r := h.do(http.MethodPost, "/", `{}`, nil)
	if r.Status != http.StatusMethodNotAllowed {
		t.Errorf("POST / status = %d, want 405", r.Status)
	}
	if allow := r.Header.Get("Allow"); !strings.Contains(allow, "GET") {
		t.Errorf("POST / Allow = %q, want GET", allow)
	}
}
