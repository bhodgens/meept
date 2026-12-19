package transport

import (
	"context"
	"encoding/json"
	"net"
	"net/url"
	"time"
)

// CtxClient is the context-aware surface of a transport client
// (review-hardening leaf 16, finding O1). The Client interface is frozen —
// changing its method signatures would break every in-repo consumer
// (cmd/meept, cmd/meept-lite, cmd/meept-kanban, internal/mcp,
// internal/sharedclient/menus, and the internal/kanbansvc.RPCCaller seam) —
// so ctx propagation lands here as an additive widening. Consumers that need
// cancellation type-assert:
//
//	if cc, ok := client.(transport.CtxClient); ok {
//	    return cc.CallContext(ctx, method, params)
//	}
//
// Every shipped implementation (httpClient, rpcAdapter) satisfies CtxClient;
// the assertions below pin that. Third-party fakes embedding Client stay
// valid — they just don't advertise the widening.
//
// Semantics per transport:
//   - HTTP: ctx rides http.NewRequestWithContext, so cancellation aborts
//     the dial, the TLS handshake, and a blocked response-body read.
//   - RPC (unix socket): the ctx roots the transport-side wait. The
//     underlying tui.RPCClient socket call remains bounded by the
//     connection deadline (SetDeadline from the client timeout); on ctx
//     cancellation the caller returns promptly with ctx.Err() while the
//     serialized socket call finishes in the background up to that
//     deadline. This is the documented exception: full socket-level ctx
//     requires a tui.RPCClient ctx API (owned outside this leaf).
type CtxClient interface {
	Client

	// CallContext is the cancellable form of Call.
	CallContext(ctx context.Context, method string, params any) (json.RawMessage, error)
	// ConnectContext is the cancellable form of Connect.
	ConnectContext(ctx context.Context) error
	// IsConnectedContext is the cancellable form of IsConnected; the
	// probe stays bounded by the legacy 2 s ceiling even under a
	// deadline-free ctx.
	IsConnectedContext(ctx context.Context) bool
}

var (
	_ CtxClient = (*httpClient)(nil)
	_ CtxClient = (*rpcAdapter)(nil)
)

// AsCtxClient reports whether client supports the context-aware widening.
func AsCtxClient(client Client) (CtxClient, bool) {
	cc, ok := client.(CtxClient)
	return cc, ok
}

// mergedProbeCtx derives the request context for a widening call whose
// ceiling is the client timeout: an existing ctx deadline always wins
// (cancel-only wrap so the parent stays the source of truth); a
// deadline-free ctx gets ceiling — when ceiling <= 0 there is no ceiling and
// the call is bounded only by cancellation, matching http.Client.Timeout=0.
func mergedProbeCtx(ctx context.Context, ceiling time.Duration) (context.Context, context.CancelFunc) {
	if _, hasDeadline := ctx.Deadline(); hasDeadline {
		return context.WithCancel(ctx)
	}
	if ceiling <= 0 {
		return context.WithCancel(ctx)
	}
	return context.WithTimeout(ctx, ceiling)
}

// IsLoopbackBaseURLContext reports whether the host portion of baseURL
// resolves to loopback, honouring ctx for the DNS lookup leg. Cancellation
// or expiry yields false (same conservative answer as a lookup error).
func IsLoopbackBaseURLContext(ctx context.Context, baseURL string) bool {
	host := baseURL
	if u, err := url.Parse(baseURL); err == nil && u.Host != "" {
		host = u.Hostname()
	}
	if host == "" {
		return false
	}
	if ip := net.ParseIP(host); ip != nil {
		return ip.IsLoopback()
	}
	resolver := net.Resolver{}
	ips, err := resolver.LookupIP(ctx, "ip", host)
	if err != nil {
		return false
	}
	for _, ip := range ips {
		if ip.IsLoopback() {
			return true
		}
	}
	return false
}
