package network

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"strings"
	"time"
)

const (
	dialTimeout           = 4 * time.Second
	defaultRequestTimeout = 8 * time.Second
	probeRequestTimeout   = 6 * time.Second
	responseHeaderTimeout = 8 * time.Second
	tlsHandshakeTimeout   = 6 * time.Second
	maxRedirects          = 5
)

// NewBoundTransport returns an HTTP transport whose outbound connections are
// bound to iface using the platform mechanism, falling back to source-IP binding.
func NewBoundTransport(iface string, ip net.IP) *http.Transport {
	var v4 net.IP
	if ip != nil {
		v4 = ip.To4()
		if v4 == nil {
			v4 = ip
		}
	}
	dialer := &net.Dialer{
		Timeout:   dialTimeout,
		KeepAlive: -1,
	}
	if v4 != nil {
		dialer.LocalAddr = &net.TCPAddr{IP: v4}
	}
	if iface != "" {
		dialer.Control = bindDialControl(iface, v4)
	}
	return &http.Transport{
		Proxy:                 nil,
		DialContext:           dialer.DialContext,
		ForceAttemptHTTP2:     false,
		DisableKeepAlives:     true,
		MaxIdleConns:          1,
		IdleConnTimeout:       30 * time.Second,
		TLSHandshakeTimeout:   tlsHandshakeTimeout,
		ResponseHeaderTimeout: responseHeaderTimeout,
		ExpectContinueTimeout: time.Second,
	}
}

// NewBoundHTTPClient creates an HTTP client using a bound transport.
// When portalHost is non-empty, cross-host redirects are rejected.
func NewBoundHTTPClient(iface string, ip net.IP, timeout time.Duration, portalHost string) *http.Client {
	if timeout <= 0 {
		timeout = defaultRequestTimeout
	}
	tr := NewBoundTransport(iface, ip)
	client := &http.Client{
		Transport: tr,
		Timeout:   timeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= maxRedirects {
				return fmt.Errorf("too many redirects")
			}
			if portalHost != "" && !strings.EqualFold(req.URL.Host, portalHost) {
				return ErrCrossHostRedirect
			}
			return nil
		},
	}
	return client
}

// BoundDialContext can be used when only a dialer is required.
func BoundDialContext(iface string, ip net.IP) func(ctx context.Context, network, addr string) (net.Conn, error) {
	tr := NewBoundTransport(iface, ip)
	return tr.DialContext
}
