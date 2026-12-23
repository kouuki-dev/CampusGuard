package tests

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"campusguard/internal/network"
	"campusguard/internal/srun"
)

func TestPortalSignatureHeaderValidation(t *testing.T) {
	type tc struct {
		name    string
		flag    *string
		server  *string
		wantErr string
	}
	sp := func(s string) *string { return &s }
	validFlag := sp("srun_bx1")
	validServer := sp("srun3k/2.0")
	cases := []tc{
		{"valid", validFlag, validServer, ""},
		{"valid_uppercase_values", sp("SRUN_BX1"), sp("SRUN3K"), ""},
		{"valid_flag_1", sp("1"), validServer, ""},
		{"valid_flag_only", validFlag, nil, ""},
		{"valid_server_only", nil, validServer, ""},
		{"missing_both", nil, nil, "signature"},
		{"forged_flag_valid_server", sp("fake-flag"), validServer, ""},
		{"valid_flag_forged_server", validFlag, sp("nginx/1.0"), ""},
		{"forged_both", sp("fake-flag"), sp("nginx/1.0"), "signature"},
		{"empty_flag_valid_server", sp(""), validServer, ""},
		{"valid_flag_empty_server", validFlag, sp(""), ""},
		{"empty_both", sp(""), sp(""), "signature"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if c.flag != nil {
					w.Header().Set("SRunFlag", *c.flag)
				}
				if c.server != nil {
					w.Header().Set("Srun-Server", *c.server)
				}
				w.Header().Set("Content-Type", "text/html")
				_, _ = w.Write([]byte(`<html><input name="ac_id" value="7"><input name="ip" value="172.19.3.21"></html>`))
			}))
			defer ts.Close()

			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			probe, err := network.ProbePortal(ctx, ts.Client(), ts.URL)
			if c.wantErr == "" {
				if err != nil {
					t.Fatalf("ProbePortal expected success, got %v", err)
				}
				if probe.ACID != "7" {
					t.Errorf("ACID = %q, want 7", probe.ACID)
				}
				if probe.ClientIP != "172.19.3.21" {
					t.Errorf("ClientIP = %q, want 172.19.3.21", probe.ClientIP)
				}
				return
			}
			if err == nil {
				t.Fatalf("ProbePortal expected error reason %q, got nil", c.wantErr)
			}
			var pe *network.ProbeError
			if !errors.As(err, &pe) || pe.Reason != c.wantErr {
				t.Fatalf("ProbePortal err = %v, want ProbeError reason %q", err, c.wantErr)
			}
		})
	}

	// Header value predicates.
	flagOK := []string{"srun", "SRUN_BX1", "1", "true", "ok"}
	for _, v := range flagOK {
		if !network.ValidSRunFlag(v) {
			t.Errorf("ValidSRunFlag(%q) = false, want true", v)
		}
	}
	for _, v := range []string{"", "fake", "0", "apache"} {
		if network.ValidSRunFlag(v) {
			t.Errorf("ValidSRunFlag(%q) = true, want false", v)
		}
	}
	serverOK := []string{"srun3k/2.0", "SRUN", "drcom", "portal-3k"}
	for _, v := range serverOK {
		if !network.ValidSrunServer(v) {
			t.Errorf("ValidSrunServer(%q) = false, want true", v)
		}
	}
	for _, v := range []string{"", "nginx", "apache"} {
		if network.ValidSrunServer(v) {
			t.Errorf("ValidSrunServer(%q) = true, want false", v)
		}
	}
}

func TestPortalProbeSZTURedirectSignature(t *testing.T) {
	const (
		srunFlag = "SRun portal server golang version"
		pageHTML = `<html><body>sztu portal</body></html>`
	)

	run := func(t *testing.T, flagOnFinal bool) {
		t.Helper()
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/":
				w.Header().Set("Server", "nginx")
				w.Header().Set("SRunFlag", srunFlag)
				w.Header().Set("Location", "/index_1.html")
				w.WriteHeader(http.StatusFound)
			case "/index_1.html":
				w.Header().Set("Server", "nginx")
				if flagOnFinal {
					w.Header().Set("SRunFlag", srunFlag)
				}
				w.Header().Set("Content-Type", "text/html")
				_, _ = w.Write([]byte(pageHTML))
			default:
				http.NotFound(w, r)
			}
		}))
		defer ts.Close()

		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		probe, err := network.ProbePortal(ctx, ts.Client(), ts.URL)
		if err != nil {
			t.Fatalf("ProbePortal expected success for SZTU 302 portal, got %v", err)
		}
		if probe.ACID != "1" {
			t.Errorf("ACID = %q, want 1 from index_1.html path fallback", probe.ACID)
		}
	}

	t.Run("srunflag_on_302_and_200", func(t *testing.T) {
		run(t, true)
	})
	t.Run("srunflag_on_302_only", func(t *testing.T) {
		run(t, false)
	})
}

func TestPortalProbeRejectsCrossHostRedirect(t *testing.T) {
	portal := newMockPortal(t)
	portal.set(func(p *MockPortal) { p.RedirectTo = "http://198.51.100.1/evil" })

	client := portal.Factory()("eth0", net.ParseIP("172.19.3.21"))
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_, err := client.ProbePortal(ctx)
	if err == nil {
		t.Fatal("expected redirect error")
	}
	if !srun.IsRedirectError(err) && !errors.Is(err, network.ErrCrossHostRedirect) {
		t.Fatalf("redirect error not classified: %v", err)
	}
	var pe *network.ProbeError
	if !errors.As(err, &pe) || pe.Reason != "redirect" {
		t.Fatalf("ProbePortal redirect reason = %v, want redirect", err)
	}
}

func TestClientGetUserInfoClassification(t *testing.T) {
	cases := []struct {
		name       string
		body       string
		status     int
		wantStatus srun.RadStatus
		wantIP     string
		wantErr    bool
	}{
		{"offline_error", `cb({"error":"not_online","online_ip":"172.19.3.21"})`, 200, srun.RadOffline, "172.19.3.21", false},
		{"offline_res", `cb({"res":"not_online"})`, 200, srun.RadOffline, "", false},
		{"offline_error_code", `{"error":"not_online_error"}`, 200, srun.RadOffline, "", false},
		{"online_error", `cb({"error":"ok","online_ip":"172.19.3.21"})`, 200, srun.RadOnline, "172.19.3.21", false},
		{"online_res", `{"res":"ok"}`, 200, srun.RadOnline, "", false},
		{"speed_limit_error", `cb({"error":"speed_limit_error","online_ip":"172.19.3.21"})`, 200, srun.RadSpeedLimited, "172.19.3.21", false},
		{"ambiguous", `{"error":"","res":"","foo":"bar"}`, 200, srun.RadInvalid, "", false},
		{"unknown_error_code", `{"error":"some_error","ecode":"9"}`, 200, srun.RadInvalid, "", false},
		{"malformed_json", `not-json-at-all`, 200, srun.RadInvalid, "", true},
		{"http_500", `oops`, 500, srun.RadInvalid, "", true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if c.status != 0 {
					w.WriteHeader(c.status)
				}
				_, _ = w.Write([]byte(c.body))
			}))
			defer ts.Close()
			client := &srun.Client{BaseURL: ts.URL, HTTPClient: ts.Client()}
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			info, err := client.GetUserInfo(ctx)
			if (err != nil) != c.wantErr {
				t.Errorf("GetUserInfo err=%v wantErr=%v", err, c.wantErr)
			}
			if info.Status != c.wantStatus {
				t.Errorf("status = %s, want %s", info.Status, c.wantStatus)
			}
			if info.ClientIP != c.wantIP {
				t.Errorf("ClientIP = %q, want %q", info.ClientIP, c.wantIP)
			}
		})
	}
}

func TestMockPortalFullLoginFlowAndRequestOrder(t *testing.T) {
	portal := newMockPortal(t)
	client := portal.Factory()("eth0", net.ParseIP("172.19.3.21"))
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	probe, err := client.ProbePortal(ctx)
	if err != nil {
		t.Fatalf("ProbePortal: %v", err)
	}
	if probe.ACID != "1" || probe.ClientIP != "172.19.3.21" {
		t.Fatalf("probe = %+v", probe)
	}

	ui, err := client.GetUserInfo(ctx)
	if err != nil {
		t.Fatalf("GetUserInfo: %v", err)
	}
	if ui.Status != srun.RadOffline || ui.ClientIP != "172.19.3.21" {
		t.Fatalf("rad_user_info = %+v", ui)
	}

	ch, err := client.GetChallenge(ctx, "20230001", "172.19.3.21")
	if err != nil {
		t.Fatalf("GetChallenge: %v", err)
	}
	if ch.Challenge != "mock-challenge-123" {
		t.Fatalf("challenge = %q", ch.Challenge)
	}
	if ch.ClientIP != "172.19.3.21" {
		t.Fatalf("challenge client ip = %q", ch.ClientIP)
	}

	const password = "very-secret-password"
	resp, err := client.Login(ctx, "20230001", password, "172.19.3.21", "1", ch.Challenge)
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	if !resp.Success {
		t.Fatalf("Login resp not success: %+v", resp)
	}

	paths := portal.Paths()
	wantOrder := []string{"/", "/cgi-bin/rad_user_info", "/cgi-bin/get_challenge", "/cgi-bin/srun_portal"}
	if len(paths) != len(wantOrder) {
		t.Fatalf("request paths = %v, want %v", paths, wantOrder)
	}
	for i := range wantOrder {
		if paths[i] != wantOrder[i] {
			t.Errorf("request[%d] = %q, want %q", i, paths[i], wantOrder[i])
		}
	}

	chQuery := portal.LastQuery("/cgi-bin/get_challenge")
	chVals, err := url.ParseQuery(chQuery)
	if err != nil {
		t.Fatalf("challenge query parse: %v", err)
	}
	if chVals.Get("username") != "20230001@cucc" {
		t.Errorf("challenge username = %q, want 20230001@cucc", chVals.Get("username"))
	}

	loginQuery := portal.LastQuery("/cgi-bin/srun_portal")
	if strings.Contains(loginQuery, password) {
		t.Error("srun_portal query leaked plaintext password")
	}
	vals, err := url.ParseQuery(loginQuery)
	if err != nil {
		t.Fatalf("login query parse: %v", err)
	}
	hm := srun.ComputeHMACMD5(ch.Challenge, password)
	if vals.Get("username") != "20230001@cucc" {
		t.Errorf("login username = %q", vals.Get("username"))
	}
	if vals.Get("action") != "login" {
		t.Errorf("login action = %q", vals.Get("action"))
	}
	if vals.Get("password") != "{MD5}"+hm {
		t.Errorf("login password param = %q, want {MD5}%s", vals.Get("password"), hm)
	}
	if vals.Get("ac_id") != "1" || vals.Get("ip") != "172.19.3.21" {
		t.Errorf("login ac_id/ip = %q/%q", vals.Get("ac_id"), vals.Get("ip"))
	}
	if vals.Get("n") != "200" || vals.Get("type") != "1" || vals.Get("os") != "Linux" || vals.Get("double_stack") != "0" {
		t.Errorf("login fixed params mismatch: %s", loginQuery)
	}
	info := vals.Get("info")
	if !strings.HasPrefix(info, "{SRBX1}") {
		t.Errorf("login info missing {SRBX1}: %q", info)
	}
	wantChksum := srun.ComputeChksum(ch.Challenge, "20230001@cucc", hm, "172.19.3.21", "1", info)
	if vals.Get("chksum") != wantChksum {
		t.Errorf("login chksum = %q, want %q", vals.Get("chksum"), wantChksum)
	}
	if vals.Get("_") == "" || vals.Get("callback") == "" || vals.Get("name") == "" {
		t.Errorf("login query missing callback/_/name: %s", loginQuery)
	}
}

func TestClientLoginRejectionParsing(t *testing.T) {
	run := func(t *testing.T, body string, status int) (srun.PortalResponse, error) {
		t.Helper()
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if status != 0 {
				w.WriteHeader(status)
			}
			_, _ = w.Write([]byte(body))
		}))
		defer ts.Close()
		client := &srun.Client{BaseURL: ts.URL, HTTPClient: ts.Client()}
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		return client.Login(ctx, "20230001", "pw", "172.19.3.21", "1", "chal")
	}

	t.Run("user_must_modify_password", func(t *testing.T) {
		resp, err := run(t, `cb({"error":"user_must_modify_password","error_msg":"please modify"})`, 200)
		if err != nil {
			t.Fatalf("Login: %v", err)
		}
		if resp.Success {
			t.Fatal("expected rejection, got success")
		}
		if resp.ErrorCode != "user_must_modify_password" {
			t.Errorf("ErrorCode = %q", resp.ErrorCode)
		}
		rej := srun.ClassifyLoginError(resp.ErrorCode, resp.ErrorMessage)
		if !rej.PauseCredential || rej.PauseReasonCode != "USER_MUST_MODIFY_PASSWORD" {
			t.Errorf("rejection classification = %+v", rej)
		}
	})

	t.Run("unknown_code_http_200", func(t *testing.T) {
		resp, err := run(t, `cb({"error":"mystery_code","error_msg":"who knows"})`, 200)
		if err != nil {
			t.Fatalf("Login: %v", err)
		}
		if resp.Success {
			t.Fatal("HTTP 200 with unknown error must not be treated as success")
		}
		if resp.ErrorCode != "mystery_code" {
			t.Errorf("ErrorCode = %q, want mystery_code", resp.ErrorCode)
		}
		rej := srun.ClassifyLoginError(resp.ErrorCode, resp.ErrorMessage)
		if rej.ReasonCode != "FAIL_LOGIN_UNKNOWN" || !strings.Contains(rej.Message, "mystery_code") {
			t.Errorf("classification = %+v", rej)
		}
	})

	t.Run("empty_object_is_not_success", func(t *testing.T) {
		resp, err := run(t, `cb({})`, 200)
		if err != nil {
			t.Fatalf("Login: %v", err)
		}
		if resp.Success {
			t.Fatal("empty JSON object must not be treated as login success")
		}
	})

	t.Run("nonzero_ecode_is_not_success", func(t *testing.T) {
		resp, err := run(t, `cb({"ecode":"1","error":"ok","res":"ok"})`, 200)
		if err != nil {
			t.Fatalf("Login: %v", err)
		}
		if resp.Success {
			t.Fatal("non-zero ecode must not be treated as login success")
		}
	})

	t.Run("ok_success", func(t *testing.T) {
		resp, err := run(t, `cb({"error":"ok","res":"ok","online_ip":"172.19.3.21"})`, 200)
		if err != nil {
			t.Fatalf("Login: %v", err)
		}
		if !resp.Success || resp.ClientIP != "172.19.3.21" {
			t.Errorf("resp = %+v, want success with client IP", resp)
		}
	})
}
