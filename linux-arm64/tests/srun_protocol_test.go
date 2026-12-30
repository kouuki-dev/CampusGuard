package tests

import (
	"crypto/hmac"
	"crypto/md5"
	"crypto/sha1"
	"encoding/base64"
	"encoding/hex"
	"net/url"
	"strings"
	"testing"
	"time"

	"campusguard/internal/srun"
)

const stdAlphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/"
const srunAlphabetRef = "LVoJPiCN2R8G90yg+hmFHuacZ1OWMnrsSTXkYpUq/3dlbfKwv6xztjI7DeBE45QA"

func refSrunBase64(data []byte) string {
	// Independent reference: standard Base64 then re-map the alphabet.
	std := base64.StdEncoding.EncodeToString(data)
	var b strings.Builder
	for i := 0; i < len(std); i++ {
		c := std[i]
		if c == '=' {
			b.WriteByte('=')
			continue
		}
		idx := strings.IndexByte(stdAlphabet, c)
		b.WriteByte(srunAlphabetRef[idx])
	}
	return b.String()
}

func refHMACMD5(challenge, password string) string {
	m := hmac.New(md5.New, []byte(challenge))
	m.Write([]byte(password))
	return hex.EncodeToString(m.Sum(nil))
}

func refChksum(challenge, username, hmacMD5, ip, acID, info string) string {
	s := challenge + username +
		challenge + hmacMD5 +
		challenge + acID +
		challenge + ip +
		challenge + "200" +
		challenge + "1" +
		challenge + info
	sum := sha1.Sum([]byte(s))
	return hex.EncodeToString(sum[:])
}

func TestSrunCryptoAndSignaturePrimitives(t *testing.T) {
	if got, want := srun.ComputeHMACMD5("chal-1", "pw-1"), refHMACMD5("chal-1", "pw-1"); got != want {
		t.Errorf("ComputeHMACMD5 = %s, want %s", got, want)
	}
	if got, want := srun.FullUsername("20230001"), "20230001@cucc"; got != want {
		t.Errorf("FullUsername = %q, want %q", got, want)
	}
	if got := srun.FullUsername("20230001@cucc"); got != "20230001@cucc" {
		t.Errorf("FullUsername(already suffixed) = %q", got)
	}
	if got := srun.FullUsername(" 20230001 "); got != "20230001@cucc" {
		t.Errorf("FullUsername(trim) = %q", got)
	}
	if got := srun.FullUsername(""); got != "" {
		t.Errorf("FullUsername(empty) = %q", got)
	}

	ch := "challenge-xyz"
	hm := refHMACMD5(ch, "secret-password")
	info := srun.BuildInfoValue("20230001@cucc", "secret-password", "172.19.3.21", "1", ch)
	if !strings.HasPrefix(info, "{SRBX1}") {
		t.Errorf("info missing {SRBX1} prefix: %q", info)
	}
	if other := srun.BuildInfoValue("20230001@cucc", "secret-password", "172.19.3.21", "1", "other-challenge"); other == info {
		t.Error("info did not change with challenge")
	}
	chk := srun.ComputeChksum(ch, "20230001@cucc", hm, "172.19.3.21", "1", info)
	wantChk := refChksum(ch, "20230001@cucc", hm, "172.19.3.21", "1", info)
	if chk != wantChk {
		t.Errorf("ComputeChksum = %s, want %s", chk, wantChk)
	}

	params := srun.BuildLoginParams("cb1", "20230001", "secret-password", "172.19.3.21", "1", ch, 1700000000000)
	if params.Username != "20230001@cucc" || params.HMACMD5 != hm || params.Info != info || params.Chksum != chk {
		t.Errorf("BuildLoginParams mismatch: %+v", params)
	}
	q, err := url.ParseQuery(params.Query)
	if err != nil {
		t.Fatalf("ParseQuery: %v", err)
	}
	checks := map[string]string{
		"callback":     "cb1",
		"action":       "login",
		"username":     "20230001@cucc",
		"password":     "{MD5}" + hm,
		"ac_id":        "1",
		"ip":           "172.19.3.21",
		"chksum":       chk,
		"info":         info,
		"n":            "200",
		"type":         "1",
		"os":           "Linux",
		"double_stack": "0",
		"_":            "1700000000000",
	}
	for k, want := range checks {
		if got := q.Get(k); got != want {
			t.Errorf("login query %s = %q, want %q", k, got, want)
		}
	}
	if q.Get("name") == "" {
		t.Error("login query missing hostname 'name'")
	}
	if strings.Contains(params.Query, "secret-password") {
		t.Error("login query leaked plaintext password")
	}

	cq := srun.BuildChallengeQuery("cb2", "20230001", "172.19.3.21", 1700000000123)
	cqv, err := url.ParseQuery(cq)
	if err != nil {
		t.Fatalf("challenge ParseQuery: %v", err)
	}
	if cqv.Get("callback") != "cb2" || cqv.Get("username") != "20230001@cucc" ||
		cqv.Get("ip") != "172.19.3.21" || cqv.Get("double_stack") != "0" ||
		cqv.Get("_") != "1700000000123" {
		t.Errorf("challenge query mismatch: %s", cq)
	}

	if got := srun.MakeCallback(time.Unix(0, 1700000000123*int64(time.Millisecond))); !strings.HasPrefix(got, "jQuery") {
		t.Errorf("MakeCallback = %q", got)
	}
}

func TestSrunBase64AlphabetAndXEncode(t *testing.T) {
	cases := [][]byte{
		[]byte("a"),
		[]byte("ab"),
		[]byte("abc"),
		[]byte("1234"),
		[]byte("hello"),
		[]byte("hello world!"),
	}
	for _, in := range cases {
		got := srun.Base64Encode(in)
		want := refSrunBase64(in)
		if got != want {
			t.Errorf("Base64Encode(%q) = %q, want %q", in, got, want)
		}
	}
	if got := srun.Base64Encode(nil); got != "" {
		t.Errorf("Base64Encode(nil) = %q, want empty", got)
	}

	// xEncode output length must be whole little-endian words including key word.
	for _, n := range []int{1, 4, 5, 8, 9, 12, 16} {
		msg := strings.Repeat("a", n)
		out := srun.XEncode(msg, "key")
		words := (n+3)/4 + 1
		if len(out) != words*4 {
			t.Errorf("XEncode(len=%d) output len = %d, want %d", n, len(out), words*4)
		}
		if again := srun.XEncode(msg, "key"); string(again) != string(out) {
			t.Errorf("XEncode is not deterministic for len=%d", n)
		}
		if other := srun.XEncode(msg, "other-key"); string(other) == string(out) {
			t.Errorf("XEncode output independent of key for len=%d", n)
		}
	}
	if out := srun.XEncode("", "key"); out != nil {
		t.Errorf("XEncode(empty) = %v, want nil", out)
	}
}

func TestParseJSONPAndAsString(t *testing.T) {
	m, err := srun.ParseJSONP(`jQuery123({"challenge":"abc","ecode":0,"ok":true})`)
	if err != nil {
		t.Fatalf("ParseJSONP jsonp: %v", err)
	}
	if srun.AsString(m["challenge"]) != "abc" || srun.AsString(m["ecode"]) != "0" || srun.AsString(m["ok"]) != "true" {
		t.Errorf("parsed values mismatch: %#v", m)
	}
	if _, err := srun.ParseJSONP("plain not json"); err == nil {
		t.Error("ParseJSONP(invalid) expected error")
	}
	if _, err := srun.ParseJSONP(""); err == nil {
		t.Error("ParseJSONP(empty) expected error")
	}
	if got := srun.AsString(nil); got != "" {
		t.Errorf("AsString(nil) = %q", got)
	}
}

func TestClassifyLoginError(t *testing.T) {
	rej := srun.ClassifyLoginError("user_must_modify_password", "please modify password")
	if !rej.PauseCredential || rej.PauseReasonCode != "USER_MUST_MODIFY_PASSWORD" || rej.Retryable {
		t.Errorf("user_must_modify_password rejection = %+v", rej)
	}
	if rej.ReasonCode != "FAIL_LOGIN_REJECTED" || !strings.Contains(rej.Message, "修改密码") {
		t.Errorf("user_must_modify_password message/reason = %q/%q", rej.ReasonCode, rej.Message)
	}

	cases := []struct {
		code, msg       string
		wantPause       bool
		wantCode        string
		wantPauseReason string
		retryable       bool
	}{
		{"need_captcha", "please input 验证码", true, "FAIL_LOGIN_REJECTED", "LOGIN_AUTH_UNSUPPORTED", false},
		{"password_error", "", false, "FAIL_LOGIN_REJECTED", "", true},
		{"user_not_found", "", false, "FAIL_LOGIN_REJECTED", "", true},
		{"user_disabled", "", false, "FAIL_LOGIN_REJECTED", "", true},
		{"user_online_count_exceeded", "", false, "FAIL_LOGIN_REJECTED", "", true},
		{"e42", "mystery", false, "FAIL_LOGIN_UNKNOWN", "", true},
		{"", "", false, "FAIL_LOGIN_UNKNOWN", "", true},
	}
	for _, tc := range cases {
		got := srun.ClassifyLoginError(tc.code, tc.msg)
		if got.PauseCredential != tc.wantPause {
			t.Errorf("Classify(%q,%q) PauseCredential=%v want %v", tc.code, tc.msg, got.PauseCredential, tc.wantPause)
		}
		if got.ReasonCode != tc.wantCode {
			t.Errorf("Classify(%q,%q) ReasonCode=%q want %q", tc.code, tc.msg, got.ReasonCode, tc.wantCode)
		}
		if got.Retryable != tc.retryable {
			t.Errorf("Classify(%q,%q) Retryable=%v want %v", tc.code, tc.msg, got.Retryable, tc.retryable)
		}
		if got.PauseReasonCode != tc.wantPauseReason {
			t.Errorf("Classify(%q,%q) PauseReasonCode=%q want %q", tc.code, tc.msg, got.PauseReasonCode, tc.wantPauseReason)
		}
	}
	unknown := srun.ClassifyLoginError("e42", "mystery")
	if unknown.Code != "e42" || !strings.Contains(unknown.Message, "e42") {
		t.Errorf("unknown rejection lost raw code: %+v", unknown)
	}
}
