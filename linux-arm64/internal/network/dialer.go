package network

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"syscall"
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
// bound to iface via SO_BINDTODEVICE, falling back to source-IP binding when
// the process lacks CAP_NET_RAW/CAP_NET_ADMIN.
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
		dialer.Control = func(network, address string, c syscall.RawConn) error {
			var bindErr error
			if err := c.Control(func(fd uintptr) {
				if e := syscall.SetsockoptString(int(fd), syscall.SOL_SOCKET, syscall.SO_BINDTODEVICE, iface); e != nil {
					if errors.Is(e, syscall.EPERM) && v4 != nil {
						// Fallback to LocalAddr source binding.
						return
					}
					bindErr = fmt.Errorf("%w: SO_BINDTODEVICE %s: %v", ErrBind, iface, e)
				}
			}); err != nil {
				return fmt.Errorf("%w: %v", ErrBind, err)
			}
			return bindErr
		}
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
