package network

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	// DefaultPortalBase is the fixed SZTU north-campus CUCC Srun portal.
	DefaultPortalBase = "http://172.19.0.5"
	// MaxResponseBody limits portal/extranet response bodies (256 KiB).
	MaxResponseBody = 256 * 1024
)

// PortalURL is injectable for tests only; production code must not read it
// from config.json or the API.
var PortalURL = DefaultPortalBase

// Extranet probe URLs (injectable for tests).
var (
	MicrosoftProbeURL = "http://www.msftconnecttest.com/connecttest.txt"
	MozillaProbeURL   = "http://detectportal.firefox.com/success.txt"
)

const (
	MicrosoftProbeExpected = "Microsoft Connect Test"
	MozillaProbeExpected   = "success"
)

// ProbeError carries a stable portal probe failure reason.
type ProbeError struct {
	Reason string // unreachable, signature, redirect, bind
	Err    error
}

func (e *ProbeError) Error() string {
	if e.Err != nil {
		return fmt.Sprintf("portal probe failed (%s): %v", e.Reason, e.Err)
	}
	return fmt.Sprintf("portal probe failed (%s)", e.Reason)
}

func (e *ProbeError) Unwrap() error { return e.Err }

// PortalProbe is the result of a successful portal page probe.
type PortalProbe struct {
	ACID     string
	ClientIP string
}

var (
	reACID1     = regexp.MustCompile(`(?i)name\s*=\s*["']ac_id["'][^>]*?value\s*=\s*["']([^"']+)["']`)
	reACID2     = regexp.MustCompile(`(?i)value\s*=\s*["']([^"']+)["'][^>]*?name\s*=\s*["']ac_id["']`)
	reACID3     = regexp.MustCompile(`(?i)\bac_id\s*[:=]\s*["']?([A-Za-z0-9_-]+)`)
	reIndexHTML = regexp.MustCompile(`index_(\d+)\.html`)
	reIP1       = regexp.MustCompile(`(?i)name\s*=\s*["'](?:ip|user_ip|online_ip|client_ip)["'][^>]*?value\s*=\s*["'](\d{1,3}(?:\.\d{1,3}){3})["']`)
	reIP2       = regexp.MustCompile(`(?i)value\s*=\s*["'](\d{1,3}(?:\.\d{1,3}){3})["'][^>]*?name\s*=\s*["'](?:ip|user_ip|online_ip|client_ip)["']`)
	reIP3       = regexp.MustCompile(`(?i)["']?(?:online_ip|user_ip|client_ip|ip)["']?\s*[:=]\s*["'](\d{1,3}(?:\.\d{1,3}){3})["']`)
)

// ValidSRunFlag checks the SRunFlag header value for Srun portal traits.
func ValidSRunFlag(v string) bool {
	l := strings.ToLower(strings.TrimSpace(v))
	if l == "" {
		return false
	}
	return strings.HasPrefix(l, "srun") || l == "1" || l == "true" || l == "ok"
}

// ValidSrunServer checks the Srun-Server header value for Srun portal traits.
func ValidSrunServer(v string) bool {
	l := strings.ToLower(strings.TrimSpace(v))
	if l == "" {
		return false
	}
	return strings.Contains(l, "srun") || strings.Contains(l, "drcom") || strings.Contains(l, "3k")
}

func extractACID(body string) string {
	for _, re := range []*regexp.Regexp{reACID1, reACID2, reACID3} {
		if m := re.FindStringSubmatch(body); len(m) > 1 && strings.TrimSpace(m[1]) != "" {
			return strings.TrimSpace(m[1])
		}
	}
	return ""
}

func extractACIDFromPath(path string) string {
	if m := reIndexHTML.FindStringSubmatch(path); len(m) > 1 {
		return m[1]
	}
	return ""
}

func resolveACID(body, path string) string {
	if acid := extractACID(body); acid != "" {
		return acid
	}
	if acid := extractACIDFromPath(path); acid != "" {
		return acid
	}
	return "1"
}

// portalHasSrunSignature reports whether any response in the redirect chain
// carries a valid SRunFlag or Srun-Server header. Real SZTU portals may send
// only SRunFlag on the initial same-host 302.
func portalHasSrunSignature(resp *http.Response) bool {
	for cur := resp; cur != nil; {
		if ValidSRunFlag(cur.Header.Get("SRunFlag")) || ValidSrunServer(cur.Header.Get("Srun-Server")) {
			return true
		}
		if cur.Request == nil {
			break
		}
		cur = cur.Request.Response
	}
	return false
}

func extractPortalClientIP(body string) string {
	for _, re := range []*regexp.Regexp{reIP1, reIP2, reIP3} {
		if m := re.FindStringSubmatch(body); len(m) > 1 {
			return m[1]
		}
	}
	return ""
}

// ProbePortal performs the portal homepage request, validates SRunFlag or
// Srun-Server response headers across the redirect chain, and extracts
// ac_id/client IP.
func ProbePortal(ctx context.Context, client *http.Client, baseURL string) (*PortalProbe, error) {
	if client == nil {
		client = &http.Client{Timeout: defaultRequestTimeout}
	}
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if base == "" {
		base = PortalURL
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/", nil)
	if err != nil {
		return nil, &ProbeError{Reason: "unreachable", Err: err}
	}
	req.Header.Set("User-Agent", "CampusGuard/1.0")
	resp, err := client.Do(req)
	if err != nil {
		switch {
		case errors.Is(err, ErrCrossHostRedirect):
			return nil, &ProbeError{Reason: "redirect", Err: err}
		case errors.Is(err, ErrBind):
			return nil, &ProbeError{Reason: "bind", Err: err}
		default:
			return nil, &ProbeError{Reason: "unreachable", Err: err}
		}
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, &ProbeError{Reason: "unreachable", Err: fmt.Errorf("status %d", resp.StatusCode)}
	}
	if !portalHasSrunSignature(resp) {
		return nil, &ProbeError{Reason: "signature"}
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, MaxResponseBody+1))
	if err != nil {
		return nil, &ProbeError{Reason: "unreachable", Err: err}
	}
	if len(body) > MaxResponseBody {
		body = body[:MaxResponseBody]
	}
	html := string(body)
	path := ""
	if resp.Request != nil && resp.Request.URL != nil {
		path = resp.Request.URL.Path
	}
	return &PortalProbe{
		ACID:     resolveACID(html, path),
		ClientIP: extractPortalClientIP(html),
	}, nil
}

// Prober is the injectable extranet connectivity boundary.
type Prober interface {
	Check(ctx context.Context) (reachable bool, detail string)
}

// HTTPProber probes a URL and checks HTTP 200 + expected body content.
type HTTPProber struct {
	Name     string
	URL      string
	Expected string
	Client   *http.Client
	Timeout  time.Duration
}

// Check implements Prober.
func (p *HTTPProber) Check(ctx context.Context) (bool, string) {
	name := p.Name
	if name == "" {
		name = "probe"
	}
	if p.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, p.Timeout)
		defer cancel()
	}
	client := p.Client
	if client == nil {
		client = &http.Client{Timeout: probeRequestTimeout}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.URL, nil)
	if err != nil {
		return false, name + ":invalid_url"
	}
	req.Header.Set("User-Agent", "CampusGuard/1.0")
	resp, err := client.Do(req)
	if err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return false, name + ":timeout"
		}
		return false, name + ":error"
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if err != nil {
		return false, name + ":read_error"
	}
	if resp.StatusCode != http.StatusOK {
		return false, name + ":status_" + strconv.Itoa(resp.StatusCode)
	}
	if p.Expected != "" && !strings.Contains(string(body), p.Expected) {
		return false, name + ":content_mismatch"
	}
	return true, name + ":ok"
}

// DefaultExtranetProbers returns the Microsoft and Mozilla probers using the
// given (bound) HTTP client.
func DefaultExtranetProbers(client *http.Client) []Prober {
	return []Prober{
		&HTTPProber{Name: "microsoft", URL: MicrosoftProbeURL, Expected: MicrosoftProbeExpected, Client: client, Timeout: probeRequestTimeout},
		&HTTPProber{Name: "mozilla", URL: MozillaProbeURL, Expected: MozillaProbeExpected, Client: client, Timeout: probeRequestTimeout},
	}
}
