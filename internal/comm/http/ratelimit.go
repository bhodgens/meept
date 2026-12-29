// ratelimit.go implements the HTTP API's request budget: a per-identity token
// bucket (rateLimitMiddleware) plus a per-IP failed-auth throttle
// (authThrottleMiddleware) that keeps brute force blocked now that the bucket
// itself is generous.
//
// Middleware ORDER is unchanged (rate limit → auth, see identity.go). The
// failed-auth throttle therefore lives INSIDE the rate limiter and OUTSIDE the
// auth middleware: it observes the auth link's status code without re-ordering
// the chain, and it never touches the credential itself.
package http

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"log/slog"
	"math"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/time/rate"
)

// Default HTTP request budget.
//
// 1200 req/min with a burst of 200 is the owner-approved default. The GUI's
// own polling (dashboard tiles, session list, activity feed, WebSocket
// reconnects) alone exceeds the old 120 req/min budget with burst 30, so
// ordinary clicking returned 429 with no user action. Brute force is held off
// by the failed-auth throttle below instead of by starving real clients.
const (
	// DefaultRateLimitPerMinute is the per-identity budget applied when the
	// config leaves rate_limit_rpm at 0.
	DefaultRateLimitPerMinute = 1200
	// DefaultRateLimitBurst is the per-identity burst applied when the config
	// leaves rate_limit_burst at 0.
	DefaultRateLimitBurst = 200
)

// Failed-auth throttle bounds: more than failedAuthMaxFailures auth rejections
// from one IP inside failedAuthWindow earns a 429 (with Retry-After) for the
// rest of the window.
const (
	failedAuthWindow      = 60 * time.Second
	failedAuthMaxFailures = 10
)

// isHealthPath reports whether path is exempt from rate limiting and auth.
// These two routes are the daemon's liveness surface; throttling them would
// make a busy daemon look dead to its supervisor.
func isHealthPath(path string) bool {
	return path == "/health" || path == "/api/v1/health"
}

// resolveRateLimit applies the configured budget to the defaults.
//
//	0 (or unset) → DefaultRateLimitPerMinute / DefaultRateLimitBurst
//	negative     → a negative RPM DISABLES the limiter (returned as-is; the
//	               middleware turns that into a pass-through)
func resolveRateLimit(rpm, burst int) (int, int) {
	if rpm == 0 {
		rpm = DefaultRateLimitPerMinute
	}
	if burst <= 0 {
		burst = DefaultRateLimitBurst
	}
	return rpm, burst
}

// bucketKey returns the limiter bucket for a request, its kind ("token" or
// "ip") and a log-safe prefix of the key.
//
// A request carrying a bearer credential is keyed on a stable hash of that
// credential, so two GUI windows, two CLI processes, or two clients behind one
// NAT do not share a bucket. The credential is NEVER validated here — that is
// the auth middleware's job — and it is never stored or logged: only the
// truncated sha256 hex is. Requests without a credential fall back to the
// client IP exactly as before, so an unauthenticated flood still lands in one
// bucket per source address.
func bucketKey(r *http.Request, trustXFF bool) (kind, prefix string) {
	if tok := ExtractKeyFromRequest(r); tok != "" {
		sum := sha256.Sum256([]byte(tok))
		return "token", hex.EncodeToString(sum[:])[:16]
	}
	return "ip", extractClientIP(r, trustXFF)
}

// warnThrottle rate-limits its own WARN logging to one line per bucket key per
// second: a throttled GUI keeps polling hard, and one log line per rejected
// request would drown the log exactly when it is needed.
type warnThrottle struct {
	mu     sync.Mutex
	last   map[string]time.Time
	logger *slog.Logger
}

func newWarnThrottle(logger *slog.Logger) *warnThrottle {
	if logger == nil {
		logger = slog.Default()
	}
	return &warnThrottle{last: make(map[string]time.Time), logger: logger}
}

// warn emits at most one WARN per key per second. The key prefix is the
// truncated hash for credential-keyed buckets — never the raw token.
func (w *warnThrottle) warn(kind, prefix, key, path string, wait time.Duration) {
	now := time.Now()
	w.mu.Lock()
	if last, ok := w.last[key]; ok && now.Sub(last) < time.Second {
		w.mu.Unlock()
		return
	}
	w.last[key] = now
	if len(w.last) > 4096 {
		for k, last := range w.last {
			if now.Sub(last) > time.Minute {
				delete(w.last, k)
			}
		}
	}
	w.mu.Unlock()

	w.logger.Warn("http rate limit exceeded",
		"key_kind", kind,
		"key_prefix", prefix,
		"path", path,
		"retry_after_ms", waitMillis(wait))
}

// rateLimiter implements token-bucket rate limiting keyed by identity.
// Limiters are pruned after 10 minutes of inactivity to prevent unbounded growth.
type rateLimiter struct {
	mu         sync.RWMutex
	limiters   map[string]*rate.Limiter
	lastAccess map[string]time.Time
	r          rate.Limit // tokens per second
	burst      int
	pruneAfter time.Duration // Time after which inactive limiters are pruned

	warn *warnThrottle
}

// pruneInterval is the interval between limiter pruning operations.
const pruneInterval = 5 * time.Minute

// newRateLimiter creates a token-bucket rate limiter.
// r = tokens per second, burst = max burst size.
func newRateLimiter(r float64, burst int, logger *slog.Logger) *rateLimiter {
	rl := &rateLimiter{
		limiters:   make(map[string]*rate.Limiter),
		lastAccess: make(map[string]time.Time),
		r:          rate.Limit(r),
		burst:      burst,
		pruneAfter: 10 * time.Minute,
		warn:       newWarnThrottle(logger),
	}
	// Start background pruner
	go rl.pruneLoop()
	return rl
}

// pruneLoop periodically removes inactive limiters to prevent unbounded growth.
func (rl *rateLimiter) pruneLoop() {
	ticker := time.NewTicker(pruneInterval)
	defer ticker.Stop()
	for range ticker.C {
		rl.pruneInactive()
	}
}

// pruneInactive removes limiters that haven't been accessed within pruneAfter.
func (rl *rateLimiter) pruneInactive() {
	rl.mu.Lock()
	defer rl.mu.Unlock()
	now := time.Now()
	cutoff := now.Add(-rl.pruneAfter)
	for key, last := range rl.lastAccess {
		if last.Before(cutoff) {
			delete(rl.limiters, key)
			delete(rl.lastAccess, key)
		}
	}
}

// getLimiter returns (or creates) the token bucket for key.
// Tracks last access time for pruning inactive buckets.
func (rl *rateLimiter) getLimiter(key string) *rate.Limiter {
	// Fast path: read lock check (skip time tracking for performance)
	rl.mu.RLock()
	limiter, exists := rl.limiters[key]
	rl.mu.RUnlock()

	if exists {
		// Update last access time lazily (only if old)
		rl.mu.Lock()
		rl.lastAccess[key] = time.Now()
		rl.mu.Unlock()
		return limiter
	}

	// Slow path: create new limiter
	rl.mu.Lock()
	defer rl.mu.Unlock()

	// Double-check after acquiring write lock
	if limiter, exists = rl.limiters[key]; exists {
		rl.lastAccess[key] = time.Now()
		return limiter
	}

	limiter = rate.NewLimiter(rl.r, rl.burst)
	rl.limiters[key] = limiter
	rl.lastAccess[key] = time.Now()
	return limiter
}

// allow consumes one token from the bucket for key.
//
// When the bucket is exhausted it returns the REAL wait reported by
// rate.Reserve (the reservation is cancelled so the rejected request does not
// keep a token debt), which the middleware turns into Retry-After and
// retry_after_ms. A guessed constant here would drift from the configured
// budget; Reserve cannot.
func (rl *rateLimiter) allow(key string) (allowed bool, wait time.Duration) {
	res := rl.getLimiter(key).Reserve()
	if !res.OK() {
		// burst < 1: nothing can ever be spent. Report one second rather
		// than a zero wait so Retry-After stays a positive integer.
		return false, time.Second
	}
	if d := res.Delay(); d > 0 {
		res.Cancel()
		return false, d
	}
	return true, 0
}

// RateLimitMiddleware creates middleware that rate limits requests per
// identity: the bearer credential when one is presented (hashed, never
// validated or logged), else the client IP.
//
// limitPerMinute = max requests per minute, burst = max burst size; 0 for
// either means "use the package default" (1200/min, burst 200) and a NEGATIVE
// limitPerMinute disables the limiter entirely. Example: 1200 req/min with
// burst 200 allows 200 rapid requests, then 1200/min sustained.
//
// Loopback callers (RemoteAddr host is 127.0.0.0/8 or ::1, including
// IPv4-mapped forms) are exempt: a process on the same host already owns the
// socket, and auth still applies to it. Health endpoints are exempt too.
//
// trustXFF gates whether the X-Forwarded-For / X-Real-IP headers are used to
// key the per-IP limiter. When false (the default) the limiter keys on
// r.RemoteAddr only, so a remote client cannot rotate limiter buckets by
// sending a random X-Forwarded-For on each request. Set true only when the
// listener sits behind a trusted proxy that rewrites those headers.
func RateLimitMiddleware(limitPerMinute int, burst int, trustXFF bool) func(http.Handler) http.Handler {
	return rateLimitMiddleware(limitPerMinute, burst, trustXFF, nil)
}

// rateLimitMiddleware is RateLimitMiddleware with an explicit logger (the
// server passes its own so 429s land in the daemon log).
func rateLimitMiddleware(limitPerMinute, burst int, trustXFF bool, logger *slog.Logger) func(http.Handler) http.Handler {
	if limitPerMinute < 0 {
		// Explicit opt-out: the operator asked for no limiter.
		return func(next http.Handler) http.Handler { return next }
	}
	limitPerMinute, burst = resolveRateLimit(limitPerMinute, burst)
	rl := newRateLimiter(float64(limitPerMinute)/60.0, burst, logger)

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// Skip rate limiting for health checks.
			if isHealthPath(r.URL.Path) {
				next.ServeHTTP(w, r)
				return
			}

			// Loopback is exempt: same-host processes already own the socket
			// (a separate limiter budget for them only produced self-inflicted
			// 429s). Auth still runs.
			if isLoopbackRequest(r) {
				next.ServeHTTP(w, r)
				return
			}

			kind, prefix := bucketKey(r, trustXFF)
			key := kind + ":" + prefix
			if allowed, wait := rl.allow(key); !allowed {
				rl.warn.warn(kind, prefix, key, r.URL.Path, wait)
				writeRateLimited(w, wait)
				return
			}

			next.ServeHTTP(w, r)
		})
	}
}

// writeRateLimited answers 429 Too Many Requests. The body keeps the shape
// clients already parse (error + message) and gains retry_after_ms; the
// Retry-After header is derived from the SAME wait, so the two cannot
// disagree.
func writeRateLimited(w http.ResponseWriter, wait time.Duration) {
	ms := waitMillis(wait)
	secs := (ms + 999) / 1000
	if secs < 1 {
		secs = 1
	}
	w.Header().Set("Retry-After", strconv.FormatInt(secs, 10))
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusTooManyRequests)
	if encErr := json.NewEncoder(w).Encode(map[string]any{
		"error":          "rate limit exceeded",
		"message":        "too many requests, please slow down",
		"retry_after_ms": ms,
	}); encErr != nil {
		// The client is gone or hostile; the status line is already sent, so
		// there is nothing to recover — but never fail silently.
		slog.Debug("rate limit body encode failed", "error", encErr)
	}
}

// waitMillis converts a wait to whole milliseconds, rounded up, minimum 1.
func waitMillis(wait time.Duration) int64 {
	ms := int64(math.Ceil(float64(wait) / float64(time.Millisecond)))
	if ms < 1 {
		ms = 1
	}
	return ms
}

// failedAuthThrottle counts auth rejections per client IP in a 60 s window.
// Once an IP exceeds failedAuthMaxFailures rejections, further rejections from
// that IP are answered 429 (with Retry-After) instead of 401/418 for the
// remainder of the window, and a successful auth resets the counter.
//
// This is what keeps brute force blocked now that the token bucket is
// generous: an attacker who rotates bearer tokens gets a fresh token bucket per
// token, but every rejection is counted against the source address, and the
// escalation never tells them whether a guess was right.
type failedAuthThrottle struct {
	mu      sync.Mutex
	entries map[string]*authFailureEntry
	now     func() time.Time // injectable clock for tests

	warn *warnThrottle
}

type authFailureEntry struct {
	first time.Time
	count int
}

func newFailedAuthThrottle(logger *slog.Logger) *failedAuthThrottle {
	return &failedAuthThrottle{
		entries: make(map[string]*authFailureEntry),
		now:     time.Now,
		warn:    newWarnThrottle(logger),
	}
}

// escalate records one auth rejection for ip and reports whether it must be
// answered as 429, together with the remaining window.
//
// The check is "more than failedAuthMaxFailures": the first 10 rejections keep
// their ordinary 401/418 bodies, the 11th onward is throttled.
func (t *failedAuthThrottle) escalate(ip, path string) (bool, time.Duration) {
	now := t.now()
	t.mu.Lock()
	e := t.entries[ip]
	if e == nil || now.Sub(e.first) >= failedAuthWindow {
		e = &authFailureEntry{first: now}
		t.entries[ip] = e
	}
	e.count++
	count := e.count
	remaining := failedAuthWindow - now.Sub(e.first)
	t.mu.Unlock()

	if count <= failedAuthMaxFailures {
		return false, 0
	}
	t.warn.warn("ip", ip, "auth:"+ip, path, remaining)
	return true, remaining
}

// reset forgets ip's failures (a successful auth from that source).
func (t *failedAuthThrottle) reset(ip string) {
	t.mu.Lock()
	delete(t.entries, ip)
	t.mu.Unlock()
}

// ctxAuthThrottleKey carries the per-request failed-auth throttle state
// installed by withAuthThrottle.
type ctxAuthThrottleKey struct{}

type authThrottleState struct {
	throttle *failedAuthThrottle
	ip       string
}

// withAuthThrottle installs the failed-auth throttle state for the auth link.
//
// It sits INSIDE the rate limiter and OUTSIDE the auth middleware, so the
// documented order (rate limit → auth) is unchanged; the auth middleware
// reaches the throttle through the request context, so it never needs to know
// the trustXFF policy or the throttle's configuration. Enforcement happens at
// the rejection site (writeAuthRejection) — which is why a caller that presents
// a VALID credential while its IP is over budget still succeeds and resets the
// counter, instead of being locked out by a neighbour's failures.
func withAuthThrottle(auth func(http.Handler) http.Handler, t *failedAuthThrottle, trustXFF bool) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		authed := auth(next)
		if t == nil {
			return authed
		}
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			state := authThrottleState{throttle: t, ip: extractClientIP(r, trustXFF)}
			authed.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), ctxAuthThrottleKey{}, state)))
		})
	}
}

// authFailed records an auth rejection for the request's source IP. It reports
// whether the rejection must be escalated to 429, plus the remaining window.
func authFailed(r *http.Request) (bool, time.Duration) {
	state, ok := r.Context().Value(ctxAuthThrottleKey{}).(authThrottleState)
	if !ok || state.throttle == nil {
		return false, 0
	}
	return state.throttle.escalate(state.ip, r.URL.Path)
}

// authSucceeded clears the request source IP's failure counter.
func authSucceeded(r *http.Request) {
	state, ok := r.Context().Value(ctxAuthThrottleKey{}).(authThrottleState)
	if !ok || state.throttle == nil {
		return
	}
	state.throttle.reset(state.ip)
}

// writeAuthRejection answers an auth rejection: the ordinary 401/418 body, or —
// once the source IP is over its failed-auth budget — a 429 in the rate-limit
// shape with Retry-After. Both auth middlewares funnel their rejections here.
func writeAuthRejection(w http.ResponseWriter, r *http.Request, status int, errKind, msg string) {
	if escalated, wait := authFailed(r); escalated {
		writeRateLimited(w, wait)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if encErr := json.NewEncoder(w).Encode(map[string]string{"error": errKind, "message": msg}); encErr != nil {
		slog.Debug("auth error body encode failed", "error", encErr)
	}
}

// extractClientIP extracts the client IP from the request. When trustXFF is
// true (behind a trusted proxy that rewrites the headers) it checks
// X-Forwarded-For and X-Real-IP first; otherwise it falls back to RemoteAddr
// only, so a remote client cannot spoof or rotate the IP.
func extractClientIP(r *http.Request, trustXFF bool) string {
	// Forwarded headers are attacker-controllable unless a trusted proxy is
	// rewriting them; only consult them when explicitly opted in.
	if trustXFF {
		// Check X-Forwarded-For header (can contain multiple IPs, first is the client)
		if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
			ips := strings.Split(xff, ",")
			if len(ips) > 0 {
				return strings.TrimSpace(ips[0])
			}
		}

		// Check X-Real-IP header
		if realIP := r.Header.Get("X-Real-IP"); realIP != "" {
			return realIP
		}
	}

	// Fall back to RemoteAddr
	host, err := splitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// splitHostPort wraps net.SplitHostPort for cleaner error handling.
func splitHostPort(addr string) (string, error) {
	host, _, err := net.SplitHostPort(addr)
	return host, err
}
