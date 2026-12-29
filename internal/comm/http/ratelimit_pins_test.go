package http

// Pins for the reworked daemon HTTP rate limiter (owner-approved design):
// generous default budget (1200/min, burst 200), loopback exemption,
// identity-keyed buckets, per-IP failed-auth throttle, Retry-After +
// retry_after_ms on 429, and one WARN per key per second.
//
// Each test is written so it FAILS without its behavior; the red-proof for
// every pin is recorded in the change report.

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

const rateLimitTestKey = "test-key-aaaaaaaaaaaaaaaaaaaaaaaa"

// syncBuffer is a goroutine-safe log sink.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// newRateLimitHarness builds the production middleware chain (rate limit →
// auth) around a handler that always answers 200.
func newRateLimitHarness(t *testing.T, cfg ServerConfig, logBuf *syncBuffer) http.Handler {
	t.Helper()
	var logger *slog.Logger
	if logBuf != nil {
		logger = slog.New(slog.NewTextHandler(logBuf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	}
	s := NewServer(cfg, nil, nil, nil, nil, logger)
	return s.middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
}

// doRequest fires one request through handler and returns the recorder.
func doRequest(handler http.Handler, method, path, remoteAddr, bearer string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, http.NoBody)
	req.RemoteAddr = remoteAddr
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

func tooManyBody(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("429 body is not JSON: %v (body=%q)", err, rec.Body.String())
	}
	return body
}

// --- Pin 1 + 2: default budget is 1200/min with burst 200 ---------------------

// TestRateLimit_DefaultBudgetIs1200Burst200 pins the raised default. Before the
// change resolveRateLimit(0,0) resolved to 120/30.
func TestRateLimit_DefaultBudgetIs1200Burst200(t *testing.T) {
	rpm, burst := resolveRateLimit(0, 0)
	if rpm != 1200 {
		t.Errorf("default rate_limit_rpm = %d, want 1200 (GUI polling exceeded the old 120)", rpm)
	}
	if burst != 200 {
		t.Errorf("default rate_limit_burst = %d, want 200 (was 30)", burst)
	}
	// A negative RPM stays negative so the middleware can disable itself.
	if got, _ := resolveRateLimit(-1, 0); got != -1 {
		t.Errorf("resolveRateLimit(-1, 0) rpm = %d, want -1 (negative = disabled, not default)", got)
	}
}

// TestRateLimit_Burst200Admits200FastRequests proves the burst is REAL, not
// just a constant: 200 back-to-back requests from one non-loopback identity all
// pass, and the 201st is throttled. With the old burst of 30 the 31st failed.
func TestRateLimit_Burst200Admits200FastRequests(t *testing.T) {
	handler := newRateLimitHarness(t, ServerConfig{}, nil)
	const remote = "203.0.113.9:5555"

	for i := range 200 {
		if rec := doRequest(handler, http.MethodGet, "/api/v1/sessions", remote, ""); rec.Code == http.StatusTooManyRequests {
			t.Fatalf("request %d of the first 200 was throttled: burst 200 must admit 200 rapid requests", i+1)
		} else if rec.Code != http.StatusOK {
			t.Fatalf("request %d: status = %d, want 200", i+1, rec.Code)
		}
	}
	rec := doRequest(handler, http.MethodGet, "/api/v1/sessions", remote, "")
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("request 201: status = %d, want 429 (burst exhausted)", rec.Code)
	}
}

// --- Pin 3: loopback is exempt ------------------------------------------------

// TestRateLimit_LoopbackExempt pins that same-host callers never hit the
// limiter, including IPv4-mapped forms, while a non-loopback peer still does.
func TestRateLimit_LoopbackExempt(t *testing.T) {
	loopback := []string{
		"127.0.0.1:5555",
		"[::1]:5555",
		"127.0.0.5:5555",          // loopback /8
		"[::ffff:127.0.0.1]:5555", // IPv4-mapped
	}
	for _, remote := range loopback {
		handler := newRateLimitHarness(t, ServerConfig{RateLimitPerMinute: 1, RateLimitBurst: 1}, nil)
		for i := range 50 {
			rec := doRequest(handler, http.MethodGet, "/api/v1/sessions", remote, "")
			if rec.Code == http.StatusTooManyRequests {
				t.Fatalf("%s request %d: 429, want loopback to be exempt from the limiter", remote, i+1)
			}
		}
	}

	// Negative control: the same flood from a routable address IS throttled, so
	// this test cannot pass by the limiter being dead.
	handler := newRateLimitHarness(t, ServerConfig{RateLimitPerMinute: 1, RateLimitBurst: 1}, nil)
	if rec := doRequest(handler, http.MethodGet, "/api/v1/sessions", "203.0.113.9:5555", ""); rec.Code == http.StatusTooManyRequests {
		t.Fatalf("first request from a remote peer was throttled: %d", rec.Code)
	}
	if rec := doRequest(handler, http.MethodGet, "/api/v1/sessions", "203.0.113.9:5555", ""); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("second request from a remote peer: status = %d, want 429 (limiter must still apply to non-loopback)", rec.Code)
	}
}

// --- Pin 4: identity-keyed buckets + no-token fallback -----------------------

// TestRateLimit_TokenBucketsAreIndependent pins that two bearer credentials on
// the SAME address get their own buckets (two GUI windows / one NAT must not
// share), and that the bucket key is a hash — never the raw token.
func TestRateLimit_TokenBucketsAreIndependent(t *testing.T) {
	var logs syncBuffer
	handler := newRateLimitHarness(t, ServerConfig{RateLimitPerMinute: 1, RateLimitBurst: 1}, &logs)
	const remote = "203.0.113.9:5555"
	const tokA = "token-alpha-0123456789"
	const tokB = "token-beta-9876543210"

	if rec := doRequest(handler, http.MethodGet, "/api/v1/sessions", remote, tokA); rec.Code != http.StatusOK {
		t.Fatalf("token A first request: status = %d, want 200", rec.Code)
	}
	if rec := doRequest(handler, http.MethodGet, "/api/v1/sessions", remote, tokA); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("token A second request: status = %d, want 429 (bucket exhausted)", rec.Code)
	}
	// Different credential, same IP: a fresh bucket.
	if rec := doRequest(handler, http.MethodGet, "/api/v1/sessions", remote, tokB); rec.Code != http.StatusOK {
		t.Fatalf("token B first request: status = %d, want 200 (per-token buckets must not be shared)", rec.Code)
	}
	if rec := doRequest(handler, http.MethodGet, "/api/v1/sessions", remote, tokB); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("token B second request: status = %d, want 429", rec.Code)
	}

	// The WARN must name the bucket KIND and a hashed prefix, and must never
	// contain the credential.
	logText := logs.String()
	if !strings.Contains(logText, "key_kind=token") {
		t.Fatalf("429 WARN did not name the key kind: %q", logText)
	}
	for _, tok := range []string{tokA, tokB} {
		if strings.Contains(logText, tok) {
			t.Fatalf("log leaked the raw bearer token %q: %q", tok, logText)
		}
	}
}

// TestRateLimit_NoTokenKeyedByIP pins the fallback: without a bearer credential
// the bucket is still the client IP, exactly as before.
func TestRateLimit_NoTokenKeyedByIP(t *testing.T) {
	handler := newRateLimitHarness(t, ServerConfig{RateLimitPerMinute: 1, RateLimitBurst: 1}, nil)

	if rec := doRequest(handler, http.MethodGet, "/api/v1/sessions", "203.0.113.9:5555", ""); rec.Code != http.StatusOK {
		t.Fatalf("first unauthenticated request: status = %d, want 200", rec.Code)
	}
	if rec := doRequest(handler, http.MethodGet, "/api/v1/sessions", "203.0.113.9:5555", ""); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("second unauthenticated request from the same IP: status = %d, want 429 (bucket must key on IP)", rec.Code)
	}
	// A different IP keeps its own bucket.
	if rec := doRequest(handler, http.MethodGet, "/api/v1/sessions", "203.0.113.10:5555", ""); rec.Code != http.StatusOK {
		t.Fatalf("request from a different IP: status = %d, want 200 (IP buckets are per-address)", rec.Code)
	}
	if !strings.HasPrefix(bucketKeyString("/api/v1/sessions", "203.0.113.9:5555", ""), "ip:203.0.113.9") {
		t.Fatal("bucketKey did not use the ip: namespace for a credential-less request")
	}
}

// bucketKeyString is a tiny helper over bucketKey for the namespace assertion.
func bucketKeyString(path, remoteAddr, bearer string) (out string) {
	req := httptest.NewRequest(http.MethodGet, path, http.NoBody)
	req.RemoteAddr = remoteAddr
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	kind, prefix := bucketKey(req, false)
	return kind + ":" + prefix
}

// --- Pin 5: Retry-After + retry_after_ms -------------------------------------

// TestRateLimit_RetryAfterHeaderMatchesBody pins that a 429 carries a real
// Retry-After (not a guess) that agrees with retry_after_ms, for both the
// token-bucket limiter and the failed-auth throttle.
func TestRateLimit_RetryAfterHeaderMatchesBody(t *testing.T) {
	assertConsistent := func(t *testing.T, rec *httptest.ResponseRecorder, label string) {
		t.Helper()
		if rec.Code != http.StatusTooManyRequests {
			t.Fatalf("%s: status = %d, want 429", label, rec.Code)
		}
		hdr := rec.Header().Get("Retry-After")
		if hdr == "" {
			t.Fatalf("%s: missing Retry-After header on 429", label)
		}
		secs, err := strconv.ParseInt(hdr, 10, 64)
		if err != nil {
			t.Fatalf("%s: Retry-After %q is not an integer number of seconds: %v", label, hdr, err)
		}
		if secs < 1 {
			t.Fatalf("%s: Retry-After = %d, want >= 1", label, secs)
		}
		body := tooManyBody(t, rec)
		raw, ok := body["retry_after_ms"]
		if !ok {
			t.Fatalf("%s: body missing retry_after_ms: %v", label, body)
		}
		ms, ok := raw.(float64)
		if !ok || ms < 1 {
			t.Fatalf("%s: retry_after_ms = %v, want a positive number", label, raw)
		}
		// Same wait in both places: Retry-After is the ceil of retry_after_ms.
		wantSecs := int64((int64(ms) + 999) / 1000)
		if secs != wantSecs {
			t.Fatalf("%s: Retry-After = %d s but retry_after_ms = %d (inconsistent)", label, secs, int64(ms))
		}
		if got, want := body["error"], "rate limit exceeded"; got != want {
			t.Fatalf("%s: 429 body error = %v, want %v (body shape preserved)", label, got, want)
		}
		if _, ok := body["message"]; !ok {
			t.Fatalf("%s: 429 body lost its message field: %v", label, body)
		}
	}

	t.Run("token bucket", func(t *testing.T) {
		handler := newRateLimitHarness(t, ServerConfig{RateLimitPerMinute: 1, RateLimitBurst: 1}, nil)
		doRequest(handler, http.MethodGet, "/api/v1/sessions", "203.0.113.9:5555", "")
		assertConsistent(t, doRequest(handler, http.MethodGet, "/api/v1/sessions", "203.0.113.9:5555", ""), "burst")
	})

	t.Run("failed auth", func(t *testing.T) {
		handler := newRateLimitHarness(t, ServerConfig{
			RequireAuth: true,
			APIKeys:     []string{rateLimitTestKey},
		}, nil)
		for range failedAuthMaxFailures {
			doRequest(handler, http.MethodGet, "/api/v1/sessions", "203.0.113.9:5555", "wrong-key")
		}
		assertConsistent(t, doRequest(handler, http.MethodGet, "/api/v1/sessions", "203.0.113.9:5555", "wrong-key"), "auth throttle")
	})
}

// --- Pin 6: one WARN per key per second --------------------------------------

// TestRateLimit_LogsOneWarnPerKeyPerSecond pins the logging contract: a burst of
// throttled requests produces ONE warn line (not one per request), naming key
// kind, key prefix, path and retry_after_ms.
func TestRateLimit_LogsOneWarnPerKeyPerSecond(t *testing.T) {
	var logs syncBuffer
	handler := newRateLimitHarness(t, ServerConfig{RateLimitPerMinute: 1, RateLimitBurst: 1}, &logs)
	const remote = "203.0.113.9:5555"

	doRequest(handler, http.MethodGet, "/api/v1/sessions", remote, "")
	for range 10 {
		if rec := doRequest(handler, http.MethodGet, "/api/v1/sessions", remote, ""); rec.Code != http.StatusTooManyRequests {
			t.Fatalf("expected 429 after burst, got %d", rec.Code)
		}
	}

	text := logs.String()
	if got := strings.Count(text, "http rate limit exceeded"); got != 1 {
		t.Fatalf("warn lines for one bucket inside one second = %d, want 1:\n%s", got, text)
	}
	for _, want := range []string{"key_kind=ip", "key_prefix=203.0.113.9", "path=/api/v1/sessions", "retry_after_ms="} {
		if !strings.Contains(text, want) {
			t.Fatalf("429 WARN missing %q:\n%s", want, text)
		}
	}
}

// --- Pin 7: negative rpm disables the limiter --------------------------------

// TestRateLimit_NegativeRPMDisables pins rate_limit_rpm: -1 as an explicit
// opt-out: an unlimited flood from a remote peer is never 429.
func TestRateLimit_NegativeRPMDisables(t *testing.T) {
	handler := newRateLimitHarness(t, ServerConfig{RateLimitPerMinute: -1, RateLimitBurst: 1}, nil)
	for i := range 300 {
		rec := doRequest(handler, http.MethodGet, "/api/v1/sessions", "203.0.113.9:5555", "")
		if rec.Code == http.StatusTooManyRequests {
			t.Fatalf("request %d: 429 with rate_limit_rpm = -1 (limiter must be disabled)", i+1)
		}
	}
}

// --- Pin 8: failed-auth throttle ---------------------------------------------

// TestFailedAuthThrottle_TripsAfter10NotBefore pins the brute-force backstop:
// ten auth rejections pass through unchanged, the eleventh answers 429 with a
// Retry-After, a successful auth clears the IP, and the window expires.
func TestFailedAuthThrottle_TripsAfter10NotBefore(t *testing.T) {
	t.Run("invalid key (418)", func(t *testing.T) {
		handler := newRateLimitHarness(t, ServerConfig{RequireAuth: true, APIKeys: []string{rateLimitTestKey}}, nil)
		const remote = "203.0.113.9:5555"
		for i := 1; i <= failedAuthMaxFailures; i++ {
			rec := doRequest(handler, http.MethodGet, "/api/v1/sessions", remote, "wrong-key")
			if rec.Code != http.StatusTeapot {
				t.Fatalf("failure %d: status = %d, want 418 (throttle must not trip before %d failures)", i, rec.Code, failedAuthMaxFailures+1)
			}
		}
		rec := doRequest(handler, http.MethodGet, "/api/v1/sessions", remote, "wrong-key")
		if rec.Code != http.StatusTooManyRequests {
			t.Fatalf("failure %d: status = %d, want 429 (failed-auth throttle)", failedAuthMaxFailures+1, rec.Code)
		}
		if rec.Header().Get("Retry-After") == "" {
			t.Fatal("throttle 429 has no Retry-After header")
		}
		// The 429 keeps the rate-limit body shape clients already parse.
		body := tooManyBody(t, rec)
		if body["error"] != "rate limit exceeded" {
			t.Fatalf("throttle body = %v, want the rate-limit shape", body)
		}
	})

	t.Run("missing credential (401)", func(t *testing.T) {
		handler := newRateLimitHarness(t, ServerConfig{RequireAuth: true, APIKeys: []string{rateLimitTestKey}}, nil)
		const remote = "203.0.113.11:5555"
		for i := 1; i <= failedAuthMaxFailures; i++ {
			rec := doRequest(handler, http.MethodGet, "/api/v1/sessions", remote, "")
			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("failure %d: status = %d, want 401", i, rec.Code)
			}
		}
		if rec := doRequest(handler, http.MethodGet, "/api/v1/sessions", remote, ""); rec.Code != http.StatusTooManyRequests {
			t.Fatalf("failure %d: status = %d, want 429", failedAuthMaxFailures+1, rec.Code)
		}
	})

	t.Run("success resets", func(t *testing.T) {
		handler := newRateLimitHarness(t, ServerConfig{RequireAuth: true, APIKeys: []string{rateLimitTestKey}}, nil)
		const remote = "203.0.113.12:5555"
		for range failedAuthMaxFailures {
			doRequest(handler, http.MethodGet, "/api/v1/sessions", remote, "wrong-key")
		}
		// A good credential from the same address clears the counter...
		if rec := doRequest(handler, http.MethodGet, "/api/v1/sessions", remote, rateLimitTestKey); rec.Code != http.StatusOK {
			t.Fatalf("valid request during throttle window: status = %d, want 200", rec.Code)
		}
		// ...so the next failure is a plain 418 again, not a 429.
		if rec := doRequest(handler, http.MethodGet, "/api/v1/sessions", remote, "wrong-key"); rec.Code != http.StatusTeapot {
			t.Fatalf("failure after success: status = %d, want 418 (success must reset the counter)", rec.Code)
		}
	})

	t.Run("window expires and IPs are independent", func(t *testing.T) {
		th := newFailedAuthThrottle(nil)
		now := time.Unix(1_800_000_000, 0)
		th.now = func() time.Time { return now }
		for range failedAuthMaxFailures {
			if escalated, _ := th.escalate("203.0.113.13", "/x"); escalated {
				t.Fatalf("escalated before %d failures", failedAuthMaxFailures+1)
			}
		}
		// A second IP is unaffected: its very first failure is not escalated.
		if escalated, _ := th.escalate("203.0.113.14", "/x"); escalated {
			t.Fatal("throttle leaked across IPs (a second IP must be unaffected)")
		}
		// The 11th failure from the first IP is escalated, with the remaining
		// window as its Retry-After source.
		if escalated, wait := th.escalate("203.0.113.13", "/x"); !escalated || wait <= 0 {
			t.Fatalf("11th failure: escalated = %v, wait = %v, want an escalation with a positive wait", escalated, wait)
		}
		// After the 60 s window drains, the same IP starts a fresh budget: its
		// next failure is an ordinary 401/418 again, not a 429.
		now = now.Add(failedAuthWindow + time.Second)
		if escalated, _ := th.escalate("203.0.113.13", "/x"); escalated {
			t.Fatal("throttle escalated the first failure of a fresh window (60 s window must expire)")
		}
	})
}
