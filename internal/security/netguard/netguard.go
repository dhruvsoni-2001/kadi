// Package netguard makes HTTP clients that can't reach the internet unless the
// user allows it. All outbound HTTP in kadi must use it.
package netguard

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"syscall"
	"time"
)

// ErrBlocked means that the address is neither on this computer nor allowed.
var ErrBlocked = errors.New("outbound connection blocked")

// NewClient returns a client that connects only to this computer and to the
// addresses in allowed, each written as "host:port". Redirects follow the same
// rule. Proxy settings from the environment are ignored, because a proxy would
// hide the real destination.
func NewClient(timeout time.Duration, allowed ...string) (*http.Client, error) {
	allow := map[string]bool{}
	for _, address := range allowed {
		host, port, err := net.SplitHostPort(address)
		if err != nil || host == "" || port == "" {
			return nil, fmt.Errorf("allowed address %q is not host:port", address)
		}
		allow[normalize(address)] = true
	}
	open := &net.Dialer{Timeout: 10 * time.Second}
	// Control sees the final IP address, after the name is resolved. A name that
	// only claims to be local can't get past it.
	local := &net.Dialer{Timeout: 10 * time.Second, Control: func(_, address string, _ syscall.RawConn) error {
		ip, err := netip.ParseAddrPort(address)
		if err != nil || !ip.Addr().Unmap().IsLoopback() {
			return ErrBlocked
		}
		return nil
	}}
	return &http.Client{
		Timeout: timeout,
		Transport: &http.Transport{
			ForceAttemptHTTP2:   true,
			TLSHandshakeTimeout: 10 * time.Second,
			IdleConnTimeout:     time.Minute,
			DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
				if allow[normalize(address)] {
					return open.DialContext(ctx, network, address)
				}
				// Looking up an outside name would already reveal it, so only
				// resolve names that can be local.
				host, _, err := net.SplitHostPort(address)
				if err != nil {
					return nil, err
				}
				if _, err := netip.ParseAddr(host); err != nil && normalize(host) != "localhost" {
					return nil, fmt.Errorf("%w: %s", ErrBlocked, address)
				}
				conn, err := local.DialContext(ctx, network, address)
				if err != nil {
					return nil, fmt.Errorf("connect to %s: %w", address, err)
				}
				return conn, nil
			},
		},
	}, nil
}

func normalize(address string) string {
	return strings.ToLower(address)
}
