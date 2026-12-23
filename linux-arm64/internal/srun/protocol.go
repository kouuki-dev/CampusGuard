package srun

import (
	"bytes"
	"crypto/hmac"
	"crypto/md5"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"runtime"
	"strconv"
	"strings"
	"time"
)

const (
	OperatorSuffix = "@cucc"

	PortalPathChallenge = "/cgi-bin/get_challenge"
	PortalPathPortal    = "/cgi-bin/srun_portal"
	PortalPathUserInfo  = "/cgi-bin/rad_user_info"

	acIDDefault = "1"
	nValue      = "200"
	typeValue   = "1"
)

func loginOS() string {
	if runtime.GOOS == "darwin" {
		return "Mac OS"
	}
	return "Linux"
}

// FullUsername appends the @cucc operator suffix unless already present.
func FullUsername(username string) string {
	u := strings.TrimSpace(username)
	if u == "" || strings.Contains(u, "@") {
		return u
	}
	return u + OperatorSuffix
}

// MakeCallback creates a jQuery-style JSONP callback name.
func MakeCallback(now time.Time) string {
	return "jQuery" + strconv.FormatInt(now.UnixNano()/int64(time.Millisecond), 10)
}

// ComputeHMACMD5 computes hex(HMAC-MD5(key=challenge, msg=password)).
func ComputeHMACMD5(challenge, password string) string {
	mac := hmac.New(md5.New, []byte(challenge))
	mac.Write([]byte(password))
	return hex.EncodeToString(mac.Sum(nil))
}

type loginInfoPayload struct {
	Username string `json:"username"`
	Password string `json:"password"`
	IP       string `json:"ip"`
	Acid     string `json:"acid"`
	EncVer   string `json:"enc_ver"`
}

func compactJSON(v any) string {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
	return strings.TrimSuffix(buf.String(), "\n")
}

// BuildLoginInfoJSON returns the compact JSON payload before xEncode.
func BuildLoginInfoJSON(username, password, ip, acID string) string {
	if acID == "" {
		acID = acIDDefault
	}
	return compactJSON(loginInfoPayload{
		Username: username,
		Password: password,
		IP:       ip,
		Acid:     acID,
		EncVer:   "srun_bx1",
	})
}

// BuildInfoValue returns "{SRBX1}" + customBase64(xEncode(json, challenge)).
func BuildInfoValue(username, password, ip, acID, challenge string) string {
	jsonStr := BuildLoginInfoJSON(username, password, ip, acID)
	return "{SRBX1}" + Base64Encode(XEncode(jsonStr, challenge))
}

// ComputeChksum computes the SRun4000 checksum:
// SHA1(token+username + token+hmd5 + token+ac_id + token+ip + token+n + token+type + token+info)
// with n=200, type=1 and the full "{SRBX1}..." info value.
func ComputeChksum(challenge, username, hmacMD5, ip, acID, info string) string {
	s := challenge + username +
		challenge + hmacMD5 +
		challenge + acID +
		challenge + ip +
		challenge + nValue +
		challenge + typeValue +
		challenge + info
	sum := sha1.Sum([]byte(s))
	return hex.EncodeToString(sum[:])
}

func buildOrderedQuery(pairs [][2]string) string {
	var b strings.Builder
	for i, p := range pairs {
		if i > 0 {
			b.WriteByte('&')
		}
		b.WriteString(p[0])
		b.WriteByte('=')
		b.WriteString(url.QueryEscape(p[1]))
	}
	return b.String()
}

// BuildChallengeQuery builds the get_challenge query string in fixed order.
func BuildChallengeQuery(callback, username, ip string, tsMS int64) string {
	return buildOrderedQuery([][2]string{
		{"callback", callback},
		{"username", FullUsername(username)},
		{"ip", ip},
		{"double_stack", "0"},
		{"_", strconv.FormatInt(tsMS, 10)},
	})
}

// LoginParams holds the derived login parameters.
type LoginParams struct {
	Username string
	HMACMD5  string
	Info     string
	Chksum   string
	Query    string
}

// BuildLoginParams derives HMAC, info, chksum and the full ordered query for
// srun_portal. username is the raw username (operator suffix applied).
func BuildLoginParams(callback, username, password, ip, acID, challenge string, tsMS int64) LoginParams {
	if acID == "" {
		acID = acIDDefault
	}
	fullUser := FullUsername(username)
	hm := ComputeHMACMD5(challenge, password)
	info := BuildInfoValue(fullUser, password, ip, acID, challenge)
	chksum := ComputeChksum(challenge, fullUser, hm, ip, acID, info)
	hostname, _ := hostName()
	if len(hostname) > 64 {
		hostname = hostname[:64]
	}
	query := buildOrderedQuery([][2]string{
		{"callback", callback},
		{"action", "login"},
		{"username", fullUser},
		{"password", "{MD5}" + hm},
		{"ac_id", acID},
		{"ip", ip},
		{"chksum", chksum},
		{"info", info},
		{"n", nValue},
		{"type", typeValue},
		{"os", loginOS()},
		{"name", hostname},
		{"double_stack", "0"},
		{"_", strconv.FormatInt(tsMS, 10)},
	})
	return LoginParams{
		Username: fullUser,
		HMACMD5:  hm,
		Info:     info,
		Chksum:   chksum,
		Query:    query,
	}
}

// ParseJSONP extracts and decodes the JSON object from a JSONP/plain response.
func ParseJSONP(body string) (map[string]any, error) {
	s := strings.TrimSpace(strings.TrimPrefix(body, "\ufeff"))
	start := strings.Index(s, "{")
	end := strings.LastIndex(s, "}")
	if start < 0 || end < start {
		return nil, fmt.Errorf("响应不是有效的 JSON/JSONP")
	}
	raw := s[start : end+1]
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.UseNumber()
	var m map[string]any
	if err := dec.Decode(&m); err != nil {
		return nil, fmt.Errorf("解析门户响应失败: %w", err)
	}
	return m, nil
}

// AsString converts a decoded JSON value to a string.
func AsString(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case json.Number:
		return x.String()
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(x)
	case nil:
		return ""
	default:
		return fmt.Sprint(x)
	}
}
