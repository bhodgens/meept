package tools

import (
	"context"
	"time"
)

// LeaseShellTimeoutMargin is the safety margin subtracted from the C-G2 turn
// lease TTL when deriving the shell tool's per-call timeout cap. A single
// shell call must never outlive the lease holder: without this cap a
// caller-supplied `timeout` argument can exceed the lease TTL, the lease
// expires mid-call, the next renewal fails, and a second acquirer reclaims the
// session and starts a concurrent turn. The margin stays well above the
// heartbeat interval (TTL/3) so the lease is renewed several times while a
// capped call runs, and above the shell tool's 30s default so ordinary calls
// are untouched.
const LeaseShellTimeoutMargin = 1 * time.Minute

// LeaseShellTimeoutCap derives the per-call shell timeout ceiling for a turn
// holding a lease of ttl. A ttl that does not exceed the safety margin yields
// no cap (0), which the shell tool treats as "no ceiling" (legacy behavior).
func LeaseShellTimeoutCap(ttl time.Duration) time.Duration {
	if ttl <= LeaseShellTimeoutMargin {
		return 0
	}
	return ttl - LeaseShellTimeoutMargin
}

// leaseTimeoutCapCtxKey carries the per-turn shell-timeout cap derived from a
// held turn lease. Present ONLY when the turn holds a lease; absent (the
// default, and every non-chat lane) keeps the shell tool's uncapped timeout
// behavior byte-identically.
type leaseTimeoutCapCtxKey struct{}

// ContextWithLeaseTimeoutCap stamps ctx with the per-turn shell-timeout cap.
// A non-positive cap stores nothing, so turns carrying no lease keep today's
// uncapped behavior byte-identically.
func ContextWithLeaseTimeoutCap(ctx context.Context, cap time.Duration) context.Context {
	if ctx == nil || cap <= 0 {
		return ctx
	}
	return context.WithValue(ctx, leaseTimeoutCapCtxKey{}, cap)
}

// LeaseTimeoutCapFromContext returns the shell-timeout cap stamped for this
// tool call, or 0 when no lease is held (no cap).
func LeaseTimeoutCapFromContext(ctx context.Context) time.Duration {
	if ctx == nil {
		return 0
	}
	cap, _ := ctx.Value(leaseTimeoutCapCtxKey{}).(time.Duration)
	return cap
}
