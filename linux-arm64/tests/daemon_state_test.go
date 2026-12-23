package tests

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"campusguard/internal/api"
	"campusguard/internal/config"
)

func checkDaemon(t *testing.T, d interface {
	Check(context.Context) (api.CheckResponse, error)
}) (api.CheckResponse, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return d.Check(ctx)
}

func TestDaemonGatewayMismatchSkipsLogin(t *testing.T) {
	reader := newFakeReader()
	portal := newMockPortal(t)
	d := newConfiguredDaemon(t, reader, daemonOpts{portal: portal, extranetFactory: extranetFactory(false, false)})

	reader.setGateway("eth0", "10.10.10.1", false, nil)
	resp, err := checkDaemon(t, d)
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if resp.Result.Outcome != "skip" || resp.Result.ReasonCode != "SKIP_GATEWAY_MISMATCH" {
		t.Fatalf("result = %+v, want skip SKIP_GATEWAY_MISMATCH", resp.Result)
	}
	if len(portal.Requests()) != 0 {
		t.Errorf("gateway mismatch must not make portal/extranet/login requests, got %v", portal.Paths())
	}
	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("config.Load: %v", err)
	}
	if cfg.BoundGateway != "172.19.0.1" {
		t.Errorf("bound gateway auto-updated to %q, want unchanged 172.19.0.1", cfg.BoundGateway)
	}

	// Ambiguous gateway must also be treated as mismatch (skip, no login).
	reader.setGateway("eth0", "", true, nil)
	resp, err = checkDaemon(t, d)
	if err != nil {
		t.Fatalf("Check ambiguous: %v", err)
	}
	if resp.Result.Outcome != "skip" || resp.Result.ReasonCode != "SKIP_GATEWAY_AMBIGUOUS" {
		t.Errorf("ambiguous gateway result = %+v, want skip SKIP_GATEWAY_AMBIGUOUS", resp.Result)
	}
	if len(portal.Requests()) != 0 {
		t.Errorf("ambiguous gateway must not make portal requests, got %v", portal.Paths())
	}
}

func TestDaemonPortalSignatureFailureSkipsBeforeLogin(t *testing.T) {
	reader := newFakeReader()
	portal := newMockPortal(t)
	portal.set(func(p *MockPortal) { p.PageHeaders = http.Header{} }) // missing SRunFlag/Srun-Server
	d := newConfiguredDaemon(t, reader, daemonOpts{portal: portal, extranetFactory: extranetFactory(false, false)})

	resp, err := checkDaemon(t, d)
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if resp.Result.Outcome != "skip" || resp.Result.ReasonCode != "SKIP_PORTAL_SIGNATURE" {
		t.Fatalf("result = %+v, want skip SKIP_PORTAL_SIGNATURE", resp.Result)
	}
	if portal.CountPath("/cgi-bin/rad_user_info") != 0 ||
		portal.CountPath("/cgi-bin/get_challenge") != 0 ||
		portal.CountPath("/cgi-bin/srun_portal") != 0 {
		t.Errorf("signature failure must not continue to rad/challenge/login, paths=%v", portal.Paths())
	}

	// Cross-host redirect also skips without login.
	portal2 := newMockPortal(t)
	portal2.set(func(p *MockPortal) { p.RedirectTo = "http://198.51.100.1/evil" })
	d2 := newConfiguredDaemon(t, reader, daemonOpts{portal: portal2, extranetFactory: extranetFactory(false, false)})
	resp, err = checkDaemon(t, d2)
	if err != nil {
		t.Fatalf("Check redirect: %v", err)
	}
	if resp.Result.Outcome != "skip" || resp.Result.ReasonCode != "SKIP_PORTAL_REDIRECT" {
		t.Errorf("redirect result = %+v, want skip SKIP_PORTAL_REDIRECT", resp.Result)
	}
	if portal2.CountPath("/cgi-bin/get_challenge") != 0 || portal2.CountPath("/cgi-bin/srun_portal") != 0 {
		t.Errorf("redirect must not submit credentials, paths=%v", portal2.Paths())
	}
}

func TestDaemonClientIPMismatchSkipsBeforeLogin(t *testing.T) {
	t.Run("portal_index_page_ip_mismatch", func(t *testing.T) {
		reader := newFakeReader()
		portal := newMockPortal(t)
		portal.set(func(p *MockPortal) {
			p.PageIP = "10.9.9.9" // /index_1.html login page reports a foreign IP
			p.RadIP = ""          // offline response without IP falls back to page IP
		})
		d := newConfiguredDaemon(t, reader, daemonOpts{portal: portal, extranetFactory: extranetFactory(false, false)})

		resp, err := checkDaemon(t, d)
		if err != nil {
			t.Fatalf("Check: %v", err)
		}
		if resp.Result.Outcome != "skip" || resp.Result.ReasonCode != "SKIP_CLIENT_IP_MISMATCH" {
			t.Fatalf("result = %+v, want skip SKIP_CLIENT_IP_MISMATCH", resp.Result)
		}
		if portal.CountPath("/cgi-bin/get_challenge") != 0 || portal.CountPath("/cgi-bin/srun_portal") != 0 {
			t.Errorf("IP mismatch must not send challenge/login, paths=%v", portal.Paths())
		}
	})

	t.Run("challenge_response_ip_mismatch", func(t *testing.T) {
		reader := newFakeReader()
		portal := newMockPortal(t)
		portal.set(func(p *MockPortal) { p.ChallengeIP = "10.9.9.9" })
		d := newConfiguredDaemon(t, reader, daemonOpts{portal: portal, extranetFactory: extranetFactory(false, false)})

		resp, err := checkDaemon(t, d)
		if err != nil {
			t.Fatalf("Check: %v", err)
		}
		if resp.Result.Outcome != "skip" || resp.Result.ReasonCode != "SKIP_CLIENT_IP_MISMATCH" {
			t.Fatalf("result = %+v, want skip SKIP_CLIENT_IP_MISMATCH", resp.Result)
		}
		if portal.CountPath("/cgi-bin/srun_portal") != 0 {
			t.Errorf("challenge IP mismatch must abort before srun_portal, paths=%v", portal.Paths())
		}
	})
}

func TestDaemonExtranetProbeGatesLogin(t *testing.T) {
	t.Run("microsoft_reachable_skips", func(t *testing.T) {
		reader := newFakeReader()
		portal := newMockPortal(t)
		d := newConfiguredDaemon(t, reader, daemonOpts{portal: portal, extranetFactory: extranetFactory(true, false)})
		resp, err := checkDaemon(t, d)
		if err != nil {
			t.Fatalf("Check: %v", err)
		}
		if resp.Result.Outcome != "skip" || resp.Result.ReasonCode != "SKIP_EXTRANET_REACHABLE" {
			t.Fatalf("result = %+v, want skip SKIP_EXTRANET_REACHABLE", resp.Result)
		}
		if portal.CountPath("/cgi-bin/get_challenge") != 0 || portal.CountPath("/cgi-bin/srun_portal") != 0 {
			t.Errorf("reachable extranet must skip login, paths=%v", portal.Paths())
		}
	})

	t.Run("mozilla_reachable_skips", func(t *testing.T) {
		reader := newFakeReader()
		portal := newMockPortal(t)
		d := newConfiguredDaemon(t, reader, daemonOpts{portal: portal, extranetFactory: extranetFactory(false, true)})
		resp, err := checkDaemon(t, d)
		if err != nil {
			t.Fatalf("Check: %v", err)
		}
		if resp.Result.Outcome != "skip" || resp.Result.ReasonCode != "SKIP_EXTRANET_REACHABLE" {
			t.Fatalf("result = %+v, want skip SKIP_EXTRANET_REACHABLE", resp.Result)
		}
		if portal.CountPath("/cgi-bin/srun_portal") != 0 {
			t.Errorf("reachable extranet must skip login, paths=%v", portal.Paths())
		}
	})

	t.Run("both_unreachable_performs_login", func(t *testing.T) {
		reader := newFakeReader()
		portal := newMockPortal(t)
		d := newConfiguredDaemon(t, reader, daemonOpts{portal: portal, extranetFactory: extranetFactory(false, false)})
		resp, err := checkDaemon(t, d)
		if err != nil {
			t.Fatalf("Check: %v", err)
		}
		if resp.Result.Outcome != "login_success" || resp.Result.ReasonCode != "OK_LOGIN_SUCCESS" {
			t.Fatalf("result = %+v, want login_success OK_LOGIN_SUCCESS", resp.Result)
		}
		if resp.Paused || resp.ConsecutiveFailures != 0 || resp.Online == nil || !*resp.Online {
			t.Errorf("unexpected post-login state: %+v", resp)
		}
		paths := portal.Paths()
		gi, si := -1, -1
		for i, p := range paths {
			if p == "/cgi-bin/get_challenge" && gi < 0 {
				gi = i
			}
			if p == "/cgi-bin/srun_portal" && si < 0 {
				si = i
			}
		}
		if gi < 0 || si < 0 || gi >= si {
			t.Errorf("expected get_challenge before srun_portal, paths=%v", paths)
		}
		if portal.CountPath("/cgi-bin/rad_user_info") != 1 || portal.CountPath("/cgi-bin/srun_portal") != 1 {
			t.Errorf("unexpected request counts: %v", paths)
		}
	})
}

func TestDaemonOnlineDoesNotLogin(t *testing.T) {
	reader := newFakeReader()
	portal := newMockPortal(t)
	portal.set(func(p *MockPortal) { p.RadStatus = "online" })
	d := newConfiguredDaemon(t, reader, daemonOpts{portal: portal, extranetFactory: extranetFactory(false, false)})

	resp, err := checkDaemon(t, d)
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if resp.Result.Outcome != "online" || resp.Result.ReasonCode != "OK_ONLINE" {
		t.Fatalf("result = %+v, want online OK_ONLINE", resp.Result)
	}
	if resp.Online == nil || !*resp.Online || resp.ConsecutiveFailures != 0 {
		t.Errorf("unexpected state: %+v", resp)
	}
	if portal.CountPath("/cgi-bin/get_challenge") != 0 || portal.CountPath("/cgi-bin/srun_portal") != 0 {
		t.Errorf("online must not login, paths=%v", portal.Paths())
	}
}

func TestDaemonSpeedLimitFallsBackToLoginWhenExtranetDown(t *testing.T) {
	reader := newFakeReader()
	portal := newMockPortal(t)
	portal.set(func(p *MockPortal) { p.RadStatus = "speed_limit" })
	d := newConfiguredDaemon(t, reader, daemonOpts{portal: portal, extranetFactory: extranetFactory(false, false)})

	resp, err := checkDaemon(t, d)
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if resp.Result.Outcome != "login_success" || resp.Result.ReasonCode != "OK_LOGIN_SUCCESS" {
		t.Fatalf("result = %+v, want login_success after speed_limit_error fallback", resp.Result)
	}
	if portal.CountPath("/cgi-bin/srun_portal") != 1 {
		t.Errorf("speed_limit_error with internet down must still login, paths=%v", portal.Paths())
	}
}

func TestDaemonSpeedLimitDoesNotLoginWhenExtranetUp(t *testing.T) {
	reader := newFakeReader()
	portal := newMockPortal(t)
	portal.set(func(p *MockPortal) { p.RadStatus = "speed_limit" })
	d := newConfiguredDaemon(t, reader, daemonOpts{portal: portal, extranetFactory: extranetFactory(true, false)})

	resp, err := checkDaemon(t, d)
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if resp.Result.Outcome != "skip" || resp.Result.ReasonCode != "SKIP_EXTRANET_REACHABLE" {
		t.Fatalf("result = %+v, want skip SKIP_EXTRANET_REACHABLE", resp.Result)
	}
	if portal.CountPath("/cgi-bin/rad_user_info") != 0 || portal.CountPath("/cgi-bin/srun_portal") != 0 {
		t.Errorf("internet reachable must skip before rad_user_info/login, paths=%v", portal.Paths())
	}
}

func TestDaemonRadUserInfoInvalidIsFailure(t *testing.T) {
	reader := newFakeReader()
	portal := newMockPortal(t)
	portal.set(func(p *MockPortal) { p.RadStatus = "invalid" })
	d := newConfiguredDaemon(t, reader, daemonOpts{portal: portal, extranetFactory: extranetFactory(false, false)})

	resp, err := checkDaemon(t, d)
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if resp.Result.Outcome != "failure" || resp.Result.ReasonCode != "FAIL_RAD_USER_INFO_INVALID" {
		t.Fatalf("result = %+v, want failure FAIL_RAD_USER_INFO_INVALID", resp.Result)
	}
	if resp.ConsecutiveFailures != 1 {
		t.Errorf("consecutive failures = %d, want 1", resp.ConsecutiveFailures)
	}
	if portal.CountPath("/cgi-bin/get_challenge") != 0 || portal.CountPath("/cgi-bin/srun_portal") != 0 {
		t.Errorf("invalid rad response must not login, paths=%v", portal.Paths())
	}
}

func TestDaemonUserMustModifyPasswordImmediatelyPauses(t *testing.T) {
	reader := newFakeReader()
	portal := newMockPortal(t)
	portal.set(func(p *MockPortal) {
		p.LoginError = "user_must_modify_password"
		p.LoginErrorMsg = "you must modify password"
	})
	d := newConfiguredDaemon(t, reader, daemonOpts{portal: portal, extranetFactory: extranetFactory(false, false)})

	resp, err := checkDaemon(t, d)
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if resp.Result.Outcome != "failure" || resp.Result.ReasonCode != "FAIL_LOGIN_REJECTED" {
		t.Fatalf("result = %+v, want failure FAIL_LOGIN_REJECTED", resp.Result)
	}
	if !strings.Contains(resp.Result.Message, "修改密码") {
		t.Errorf("message does not explain password change: %q", resp.Result.Message)
	}
	if !resp.Paused || resp.State != "PAUSED" {
		t.Errorf("expected immediate PAUSED state, got paused=%v state=%s", resp.Paused, resp.State)
	}
	if resp.Pause.Kind == nil || *resp.Pause.Kind != "credential" {
		t.Errorf("pause.kind = %v, want credential", resp.Pause.Kind)
	}
	if resp.Pause.ReasonCode == nil || *resp.Pause.ReasonCode != "USER_MUST_MODIFY_PASSWORD" {
		t.Errorf("pause.reason_code = %v, want USER_MUST_MODIFY_PASSWORD", resp.Pause.ReasonCode)
	}
	if portal.CountPath("/cgi-bin/srun_portal") != 1 {
		t.Errorf("srun_portal count = %d, want 1 (no retry)", portal.CountPath("/cgi-bin/srun_portal"))
	}

	// Subsequent check must be rejected as PAUSED without any network request.
	_, err = checkDaemon(t, d)
	ae, ok := err.(*api.APIError)
	if !ok || ae.Code != "PAUSED" || ae.HTTPStatus != 409 {
		t.Fatalf("Check while paused err = %#v, want 409 PAUSED", err)
	}
	if portal.CountPath("/cgi-bin/srun_portal") != 1 || portal.CountPath("/") != 1 {
		t.Errorf("paused check made network requests: paths=%v", portal.Paths())
	}
	st := d.Status()
	if st.State != "PAUSED" || !st.Paused || st.Pause.ReasonCode == nil ||
		*st.Pause.ReasonCode != "USER_MUST_MODIFY_PASSWORD" {
		t.Errorf("status pause info = %+v", st)
	}
}

func TestDaemonThreeFailuresAutoPauseAndResumeResets(t *testing.T) {
	reader := newFakeReader()
	portal := newMockPortal(t)
	portal.set(func(p *MockPortal) { p.PageStatus = http.StatusInternalServerError })
	d := newConfiguredDaemon(t, reader, daemonOpts{portal: portal, extranetFactory: extranetFactory(false, false)})

	for i := 1; i <= 3; i++ {
		resp, err := checkDaemon(t, d)
		if err != nil {
			t.Fatalf("Check #%d: %v", i, err)
		}
		if resp.Result.Outcome != "failure" || resp.Result.ReasonCode != "FAIL_PORTAL_UNREACHABLE" {
			t.Fatalf("Check #%d result = %+v, want failure FAIL_PORTAL_UNREACHABLE", i, resp.Result)
		}
		if resp.ConsecutiveFailures != i {
			t.Errorf("Check #%d consecutive_failures = %d, want %d", i, resp.ConsecutiveFailures, i)
		}
		if i < 3 && resp.Paused {
			t.Errorf("Check #%d paused too early", i)
		}
		if i == 3 {
			if !resp.Paused || resp.State != "PAUSED" {
				t.Errorf("Check #3 expected auto pause, got paused=%v state=%s", resp.Paused, resp.State)
			}
			if resp.Pause.Kind == nil || *resp.Pause.Kind != "auto_failures" ||
				resp.Pause.ReasonCode == nil || *resp.Pause.ReasonCode != "CONSECUTIVE_FAILURES" {
				t.Errorf("auto pause info = %+v", resp.Pause)
			}
		}
	}
	if portal.CountPath("/") != 3 {
		t.Errorf("portal homepage count = %d, want 3", portal.CountPath("/"))
	}

	// Auto-paused state must reject manual checks without any request.
	_, err := checkDaemon(t, d)
	ae, ok := err.(*api.APIError)
	if !ok || ae.Code != "PAUSED" {
		t.Fatalf("Check when auto-paused err = %#v, want PAUSED", err)
	}
	if portal.CountPath("/") != 3 {
		t.Errorf("paused check contacted portal, count=%d", portal.CountPath("/"))
	}

	// Recover the portal, then Resume must clear pause + failure count and run a round.
	portal.set(func(p *MockPortal) { p.PageStatus = 0 })
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	st, err := d.Resume(ctx)
	if err != nil {
		t.Fatalf("Resume: %v", err)
	}
	if st.State != "RUNNING" || st.Paused || st.ConsecutiveFailures != 0 {
		t.Errorf("status after Resume = %+v, want RUNNING/paused=false/failures=0", st)
	}
	if st.LastResult == nil || st.LastResult.Outcome != "login_success" {
		t.Errorf("Resume did not trigger a fresh detection round: last=%+v", st.LastResult)
	}
	if portal.CountPath("/cgi-bin/srun_portal") != 1 {
		t.Errorf("srun_portal after resume = %d, want 1", portal.CountPath("/cgi-bin/srun_portal"))
	}
}

func TestDaemonSkipDoesNotChangeFailureCounter(t *testing.T) {
	reader := newFakeReader()
	portal := newMockPortal(t)
	portal.set(func(p *MockPortal) { p.PageStatus = http.StatusInternalServerError })
	d := newConfiguredDaemon(t, reader, daemonOpts{portal: portal, extranetFactory: extranetFactory(false, false)})

	resp, err := checkDaemon(t, d)
	if err != nil {
		t.Fatalf("Check #1: %v", err)
	}
	if resp.ConsecutiveFailures != 1 {
		t.Fatalf("failures after first failure = %d, want 1", resp.ConsecutiveFailures)
	}

	// A skip must neither increment nor reset the failure counter.
	portal.set(func(p *MockPortal) { p.PageStatus = 0 })
	reader.setGateway("eth0", "10.0.0.1", false, nil)
	resp, err = checkDaemon(t, d)
	if err != nil {
		t.Fatalf("Check skip: %v", err)
	}
	if resp.Result.Outcome != "skip" {
		t.Fatalf("expected skip, got %+v", resp.Result)
	}
	if resp.ConsecutiveFailures != 1 {
		t.Errorf("failures after skip = %d, want 1 (unchanged)", resp.ConsecutiveFailures)
	}

	// Confirmed online resets failures.
	reader.setGateway("eth0", "172.19.0.1", false, nil)
	portal.set(func(p *MockPortal) { p.RadStatus = "online" })
	resp, err = checkDaemon(t, d)
	if err != nil {
		t.Fatalf("Check online: %v", err)
	}
	if resp.Result.Outcome != "online" || resp.ConsecutiveFailures != 0 {
		t.Errorf("online check result=%+v failures=%d, want reset 0", resp.Result, resp.ConsecutiveFailures)
	}
}

func TestDaemonWirelessSSIDExactMatch(t *testing.T) {
	setupEnv(t)
	cfg := config.Config{
		Version:         1,
		NetworkMode:     config.ModeSZTU,
		Interface:       "wlan0",
		InterfaceMAC:    "11:22:33:44:55:66",
		BoundGateway:    "172.19.0.1",
		Username:        "20230001",
		ListenAddr:      config.DefaultListen,
		IntervalSeconds: 30,
	}
	if err := config.Save(cfg); err != nil {
		t.Fatalf("save wireless config: %v", err)
	}
	if err := config.SaveCredentials("20230001", "test-password-123"); err != nil {
		t.Fatalf("save creds: %v", err)
	}
	reader := newFakeReader()
	portal := newMockPortal(t)
	portal.set(func(p *MockPortal) { p.RadStatus = "online" })
	d := buildDaemon(t, reader, daemonOpts{portal: portal, extranetFactory: extranetFactory(false, false)})

	for _, ssid := range []string{"SZTU-student", "sztu", "SZTU-5G"} {
		reader.setSSID("wlan0", ssid)
		resp, err := checkDaemon(t, d)
		if err != nil {
			t.Fatalf("Check ssid=%q: %v", ssid, err)
		}
		if resp.Result.Outcome != "skip" || resp.Result.ReasonCode != "SKIP_SSID_MISMATCH" {
			t.Errorf("ssid=%q result=%+v, want skip SKIP_SSID_MISMATCH", ssid, resp.Result)
		}
	}
	if len(portal.Requests()) != 0 {
		t.Errorf("SSID mismatch must not contact portal, paths=%v", portal.Paths())
	}

	// Exact match enters detection and finds the network online.
	reader.setSSID("wlan0", "SZTU")
	resp, err := checkDaemon(t, d)
	if err != nil {
		t.Fatalf("Check exact SSID: %v", err)
	}
	if resp.Result.Outcome != "online" || resp.Result.ReasonCode != "OK_ONLINE" {
		t.Errorf("exact SSID result=%+v, want online OK_ONLINE", resp.Result)
	}
}

func TestDaemonManualPauseBlocksCheckWithoutNetwork(t *testing.T) {
	reader := newFakeReader()
	portal := newMockPortal(t)
	d := newConfiguredDaemon(t, reader, daemonOpts{portal: portal, extranetFactory: extranetFactory(false, false)})

	if _, err := d.Pause("maintenance"); err != nil {
		t.Fatalf("Pause: %v", err)
	}
	_, err := checkDaemon(t, d)
	ae, ok := err.(*api.APIError)
	if !ok || ae.Code != "PAUSED" || ae.HTTPStatus != 409 {
		t.Fatalf("Check while manually paused err = %#v, want 409 PAUSED", err)
	}
	if len(portal.Requests()) != 0 {
		t.Errorf("paused check made network requests: %v", portal.Paths())
	}
	st := d.Status()
	if st.Pause.Kind == nil || *st.Pause.Kind != "manual" ||
		st.Pause.ReasonCode == nil || *st.Pause.ReasonCode != "USER_PAUSED" ||
		st.Pause.Reason == nil || *st.Pause.Reason != "maintenance" {
		t.Errorf("manual pause info = %+v", st.Pause)
	}
}
