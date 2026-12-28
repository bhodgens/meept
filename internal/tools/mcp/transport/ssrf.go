package transport

import (
	"context"
	"fmt"
	"net"
)

// ssrfDialContext returns a DialContext function that re-validates the
// resolved IP address at dial time. This closes the DNS rebinding window
// between checkRedirectURL (pre-request) and the actual TCP connection:
// even if the authoritative DNS changes between resolution in
// checkRedirectURL and the dial, the dial-time check will reject
// blocked IPs.
//
// This is a local copy of internal/tools/builtin/ssrfDialContext to avoid
// an import cycle (internal/tools/builtin cannot be imported from
// internal/tools/mcp/transport).
//
// The allowPrivate flag mirrors the transport's allow_private knob: when
// true, loopback/private/CGNAT ranges pass the re-check (DNS rebinding to
// those ranges is explicitly permitted by the entry), but
// link-local/metadata, multicast, and unspecified addresses stay blocked —
// the re-check itself is NEVER skipped, so an allow_private entry cannot be
// rebound to a cloud metadata endpoint. The always-blocked set covers
// 169.254.0.0/16 (AWS/GCP), 100.100.100.200/32 (Alibaba Cloud) and
// 192.0.0.0/24 (IETF protocol assignments; Oracle Cloud metadata is
// 192.0.0.192) — see isAlwaysBlockedAddress.
func ssrfDialContext(allowPrivate bool) func(ctx context.Context, network, addr string) (net.Conn, error) {
	dialer := &net.Dialer{}
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(addr)
		if err != nil {
			return nil, fmt.Errorf("ssrf dial: bad address %q: %w", addr, err)
		}
		// Resolve the host at dial time and re-check each IP.
		ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
		if err != nil {
			return nil, fmt.Errorf("ssrf dial: resolve %s: %w", host, err)
		}
		for _, ip := range ips {
			if isBlockedAddress(ip.IP.String(), allowPrivate) {
				return nil, fmt.Errorf("ssrf dial: %s resolves to blocked address %s", host, ip.IP)
			}
		}
		// Dial using the first validated IP.
		target := net.JoinHostPort(ips[0].IP.String(), port)
		return dialer.DialContext(ctx, network, target)
	}
}
