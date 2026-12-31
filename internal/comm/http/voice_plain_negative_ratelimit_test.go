package http

// G-07 pin: a negative rate_limit_rpm disables the plain voice listener's
// limiter (documented "negative = disabled"), matching the main listener's
// RateLimitMiddleware. Before the fix the plain listener dropped the
// negative value through a `> 0` guard and silently enforced the default.

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestVoicePlainHandlerNegativeRateLimitDisabled(t *testing.T) {
	v, _, _, signWebhook, _ := enabledRoutes(t)
	opts := &PlainListenerOptions{RateLimitPerMinute: -1, RateLimitBurst: 1}
	handler := plainVoiceHandler(v, opts)

	body := callEventBody(t, "call.initiated", "cc-rl-off")
	var statuses []int
	for range 8 {
		req := httptest.NewRequest(http.MethodPost, v.WebhookPath(), bytes.NewReader(body))
		req.RemoteAddr = "203.0.113.9:5555" // remote peer: would be limited if enabled
		for k, vs := range signWebhook(body) {
			for _, val := range vs {
				req.Header.Add(k, val)
			}
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		statuses = append(statuses, rec.Code)
	}
	for i, s := range statuses {
		if s == http.StatusTooManyRequests {
			t.Fatalf("request %d was rate limited with rate_limit_rpm = -1: statuses = %v", i, statuses)
		}
		if s != http.StatusOK {
			t.Fatalf("request %d status = %d, want 200 with limiter disabled: statuses = %v", i, s, statuses)
		}
	}
}
