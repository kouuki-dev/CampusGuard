package srun

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"campusguard/internal/network"
)

// PortalBaseURL is the default portal base URL. Tests may override it.
var PortalBaseURL = network.DefaultPortalBase

const requestTimeout = 8 * time.Second

// Client is a pure-HTTP Srun portal client.
type Client struct {
	// BaseURL overrides the portal base URL (used by tests/mocks).
	BaseURL string
	// PortalBaseURL is an alternate override field (used by tests/mocks).
	PortalBaseURL string
	// HTTPClient is injectable for tests; when nil a bound-less default
	// client with same-host redirect protection is used.
	HTTPClient *http.Client
	// CallbackFn optionally overrides JSONP callback generation.
	CallbackFn func() string
	// Now optionally overrides the clock.
	Now func() time.Time
}

func (c *Client) now() time.Time {
	if c != nil && c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

func (c *Client) callback() string {
	if c != nil && c.CallbackFn != nil {
		return c.CallbackFn()
	}
	return MakeCallback(c.now())
}

func (c *Client) base() string {
	if c != nil {
		if v := strings.TrimSpace(c.BaseURL); v != "" {
			return strings.TrimRight(v, "/")
		}
		if v := strings.TrimSpace(c.PortalBaseURL); v != "" {
			return strings.TrimRight(v, "/")
		}
	}
	if v := strings.TrimSpace(PortalBaseURL); v != "" && v != network.DefaultPortalBase {
		return strings.TrimRight(v, "/")
	}
	if v := strings.TrimSpace(network.PortalURL); v != "" {
		return strings.TrimRight(v, "/")
	}
	return network.DefaultPortalBase
}

func (c *Client) baseHost() string {
	u, err := url.Parse(c.base())
	if err != nil {
		return ""
	}
	return u.Host
}

func (c *Client) httpClient() *http.Client {
	if c != nil && c.HTTPClient != nil {
		return c.HTTPClient
	}
	host := c.baseHost()
	return &http.Client{
		Timeout: requestTimeout,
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

func hostName() (string, error) {
	h, err := os.Hostname()
	if err != nil || strings.TrimSpace(h) == "" {
		return "Linux", err
	}
	return h, nil
}

func (c *Client) doGET(ctx context.Context, path, query string) ([]byte, error) {
	u := c.base() + path
	if query != "" {
		u += "?" + query
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "CampusGuard/1.0")
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, network.MaxResponseBody+1))
	if err != nil {
		return nil, err
	}
	if len(body) > network.MaxResponseBody {
		return nil, fmt.Errorf("门户响应体超过上限")
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("门户返回 HTTP %d", resp.StatusCode)
	}
	return body, nil
}

// ProbePortal requests the portal homepage and validates its signature headers.
func (c *Client) ProbePortal(ctx context.Context) (*network.PortalProbe, error) {
	return network.ProbePortal(ctx, c.httpClient(), c.base())
}

// Challenge is the result of get_challenge.
type Challenge struct {
	Challenge string
	ClientIP  string
	Error     string
}

// GetChallenge calls /cgi-bin/get_challenge.
func (c *Client) GetChallenge(ctx context.Context, username, ip string) (Challenge, error) {
	cb := c.callback()
	q := BuildChallengeQuery(cb, username, ip, c.now().UnixNano()/int64(time.Millisecond))
	body, err := c.doGET(ctx, PortalPathChallenge, q)
	if err != nil {
		return Challenge{}, err
	}
	m, err := ParseJSONP(string(body))
	if err != nil {
		return Challenge{}, err
	}
	ch := Challenge{
		Challenge: AsString(m["challenge"]),
		ClientIP:  firstNonEmpty(AsString(m["client_ip"]), AsString(m["online_ip"]), AsString(m["ip"])),
		Error:     firstNonEmpty(AsString(m["error"]), AsString(m["res"])),
	}
	return ch, nil
}

// RadStatus describes /cgi-bin/rad_user_info status classification.
type RadStatus string

const (
	RadOnline       RadStatus = "online"
	RadOffline      RadStatus = "offline"
	RadInvalid      RadStatus = "invalid"
	RadSpeedLimited RadStatus = "speed_limited"
)

// UserInfo is the parsed /cgi-bin/rad_user_info result.
type UserInfo struct {
	Status   RadStatus
	ClientIP string
	Code     string
}

func isOfflineMarker(s string) bool {
	l := strings.ToLower(strings.TrimSpace(s))
	if l == "" {
		return false
	}
	return strings.Contains(l, "not_online") ||
		strings.Contains(l, "not_login") ||
		strings.Contains(l, "offline") ||
		l == "not_online_error"
}

// GetUserInfo calls /cgi-bin/rad_user_info and classifies online/offline.
func (c *Client) GetUserInfo(ctx context.Context) (UserInfo, error) {
	cb := c.callback()
	q := "callback=" + url.QueryEscape(cb) + "&_=" + fmt.Sprint(c.now().UnixNano()/int64(time.Millisecond))
	body, err := c.doGET(ctx, PortalPathUserInfo, q)
	if err != nil {
		return UserInfo{Status: RadInvalid}, err
	}
	m, err := ParseJSONP(string(body))
	if err != nil {
		return UserInfo{Status: RadInvalid}, err
	}
	errField := AsString(m["error"])
	resField := AsString(m["res"])
	ecode := AsString(m["ecode"])
	clientIP := firstNonEmpty(
		AsString(m["online_ip"]),
		AsString(m["user_ip"]),
		AsString(m["client_ip"]),
		AsString(m["ip"]),
	)
	le := strings.ToLower(strings.TrimSpace(errField))
	lr := strings.ToLower(strings.TrimSpace(resField))

	info := UserInfo{ClientIP: clientIP}
	switch {
	case isOfflineMarker(le) || isOfflineMarker(lr):
		info.Status = RadOffline
		info.Code = firstNonEmpty(errField, resField)
		return info, nil
	case strings.Contains(le, "speed_limit") || strings.Contains(lr, "speed_limit"):
		info.Status = RadSpeedLimited
		info.Code = firstNonEmpty(errField, resField)
		return info, nil
	case le == "ok" || lr == "ok":
		info.Status = RadOnline
		info.Code = firstNonEmpty(errField, resField)
		return info, nil
	default:
		info.Status = RadInvalid
		info.Code = firstNonEmpty(errField, resField, ecode)
		if info.Code == "" {
			info.Code = "unknown"
		}
		return info, nil
	}
}

// PortalResponse is the parsed srun_portal response.
type PortalResponse struct {
	Success        bool
	ErrorCode      string
	ErrorMessage   string
	SuccessMessage string
	ClientIP       string
}

// Login performs the srun_portal request using a previously obtained challenge.
func (c *Client) Login(ctx context.Context, username, password, ip, acID, challenge string) (PortalResponse, error) {
	cb := c.callback()
	ts := c.now().UnixNano() / int64(time.Millisecond)
	params := BuildLoginParams(cb, username, password, ip, acID, challenge, ts)
	body, err := c.doGET(ctx, PortalPathPortal, params.Query)
	if err != nil {
		return PortalResponse{}, err
	}
	m, err := ParseJSONP(string(body))
	if err != nil {
		return PortalResponse{}, err
	}
	errStr := AsString(m["error"])
	resStr := AsString(m["res"])
	ecode := AsString(m["ecode"])
	errMsg := firstNonEmpty(AsString(m["error_msg"]), AsString(m["msg"]))
	sucMsg := AsString(m["suc_msg"])

	le := strings.ToLower(strings.TrimSpace(errStr))
	lr := strings.ToLower(strings.TrimSpace(resStr))
	ecodeBad := ecode != "" && ecode != "0" && strings.ToLower(ecode) != "ok"
	success := !ecodeBad &&
		(le == "ok" || lr == "ok") &&
		(le == "" || le == "ok") &&
		(lr == "" || lr == "ok")

	out := PortalResponse{
		Success:        success,
		ErrorMessage:   errMsg,
		SuccessMessage: sucMsg,
		ClientIP: firstNonEmpty(
			AsString(m["online_ip"]),
			AsString(m["client_ip"]),
			AsString(m["user_ip"]),
			AsString(m["ip"]),
		),
	}
	if !success {
		switch {
		case errStr != "" && le != "ok":
			out.ErrorCode = errStr
		case resStr != "" && lr != "ok":
			out.ErrorCode = resStr
		case ecode != "":
			out.ErrorCode = ecode
		default:
			out.ErrorCode = "unknown"
		}
	}
	return out, nil
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

// IsRedirectError reports whether err is a cross-host redirect error.
func IsRedirectError(err error) bool {
	return errors.Is(err, network.ErrCrossHostRedirect)
}
