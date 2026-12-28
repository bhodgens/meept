package transport

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestHTTPTransport_StartStop(t *testing.T) {
	transport := NewHTTPTransport("http://localhost:8080", nil, DefaultConfig())

	ctx := context.Background()

	if err := transport.Start(ctx); err != nil {
		t.Fatalf("Start failed: %v", err)
	}

	if !transport.IsRunning() {
		t.Error("transport should be running after Start")
	}

	if err := transport.Close(); err != nil {
		t.Fatalf("Close failed: %v", err)
	}

	if transport.IsRunning() {
		t.Error("transport should not be running after Close")
	}
}

func TestHTTPTransport_Send(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Verify request
		if r.Method != http.MethodPost {
			t.Errorf("expected POST, got %s", r.Method)
		}
		if r.Header.Get("Content-Type") != "application/json" {
			t.Error("expected Content-Type: application/json")
		}

		// Parse request
		var req map[string]any
		_ = json.NewDecoder(r.Body).Decode(&req)

		// Send response
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"jsonrpc": "2.0",
			"id":      req["id"],
			"result":  map[string]any{"status": "ok"},
		})
	}))
	defer server.Close()

	transport := NewHTTPTransport(server.URL, nil, DefaultConfig())
	transport.SetAllowPrivateRanges(true)

	ctx := context.Background()
	_ = transport.Start(ctx)
	defer transport.Close()

	request := map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "test",
	}
	reqData, _ := json.Marshal(request)

	response, err := transport.Send(ctx, reqData)
	if err != nil {
		t.Fatalf("Send failed: %v", err)
	}

	var resp map[string]any
	if err := json.Unmarshal(response, &resp); err != nil {
		t.Fatalf("failed to parse response: %v", err)
	}

	if resp["id"] != float64(1) {
		t.Errorf("expected id 1, got %v", resp["id"])
	}
	result, ok := resp["result"].(map[string]any)
	if !ok {
		t.Fatalf("expected result map, got %T", resp["result"])
	}
	if result["status"] != "ok" {
		t.Errorf("expected status 'ok', got %v", result["status"])
	}
}

func TestHTTPTransport_SendWithHeaders(t *testing.T) {
	var receivedHeaders http.Header

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		receivedHeaders = r.Header

		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{}}`))
	}))
	defer server.Close()

	transport := NewHTTPTransport(server.URL, map[string]string{
		"Authorization": "Bearer test-token",
		"X-Custom":      "custom-value",
	}, DefaultConfig())
	transport.SetAllowPrivateRanges(true)

	ctx := context.Background()
	_ = transport.Start(ctx)
	defer transport.Close()

	_, err := transport.Send(ctx, []byte(`{"jsonrpc":"2.0","id":1,"method":"test"}`))
	if err != nil {
		t.Fatalf("Send failed: %v", err)
	}

	if receivedHeaders.Get("Authorization") != "Bearer test-token" {
		t.Error("Authorization header not sent")
	}
	if receivedHeaders.Get("X-Custom") != "custom-value" {
		t.Error("X-Custom header not sent")
	}
}

func TestHTTPTransport_SessionID(t *testing.T) {
	callCount := 0

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		callCount++

		// First call: send session ID
		if callCount == 1 {
			w.Header().Set("Mcp-Session-Id", "test-session-123")
		} else if r.Header.Get("Mcp-Session-Id") != "test-session-123" {
			// Second call: verify session ID was sent
			t.Error("Session ID not sent in subsequent request")
		}

		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{}}`))
	}))
	defer server.Close()

	transport := NewHTTPTransport(server.URL, nil, DefaultConfig())
	transport.SetAllowPrivateRanges(true)

	ctx := context.Background()
	_ = transport.Start(ctx)
	defer transport.Close()

	// First request
	_, _ = transport.Send(ctx, []byte(`{"jsonrpc":"2.0","id":1,"method":"test"}`))

	if transport.GetSessionID() != "test-session-123" {
		t.Error("Session ID not stored")
	}

	// Second request
	_, _ = transport.Send(ctx, []byte(`{"jsonrpc":"2.0","id":2,"method":"test"}`))

	if callCount != 2 {
		t.Errorf("expected 2 calls, got %d", callCount)
	}
}

func TestHTTPTransport_SSEResponse(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)

		// Write SSE format response
		_, _ = w.Write([]byte("event: message\n"))
		_, _ = w.Write([]byte(`data: {"jsonrpc":"2.0","id":1,"result":{"status":"from_sse"}}` + "\n"))
		_, _ = w.Write([]byte("\n"))
	}))
	defer server.Close()

	transport := NewHTTPTransport(server.URL, nil, DefaultConfig())
	transport.SetAllowPrivateRanges(true)

	ctx := context.Background()
	_ = transport.Start(ctx)
	defer transport.Close()

	response, err := transport.Send(ctx, []byte(`{"jsonrpc":"2.0","id":1,"method":"test"}`))
	if err != nil {
		t.Fatalf("Send failed: %v", err)
	}

	var resp map[string]any
	if err := json.Unmarshal(response, &resp); err != nil {
		t.Fatalf("failed to parse response: %v", err)
	}

	result, ok := resp["result"].(map[string]any)
	if !ok {
		t.Fatalf("expected result map, got %T", resp["result"])
	}
	if result["status"] != "from_sse" {
		t.Errorf("expected status 'from_sse', got %v", result["status"])
	}
}

func TestHTTPTransport_HTTPError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
	}))
	defer server.Close()

	transport := NewHTTPTransport(server.URL, nil, DefaultConfig())
	transport.SetAllowPrivateRanges(true)

	ctx := context.Background()
	_ = transport.Start(ctx)
	defer transport.Close()

	_, err := transport.Send(ctx, []byte(`{"jsonrpc":"2.0","id":1,"method":"test"}`))
	if err == nil {
		t.Error("expected error for HTTP 500")
	}
	if !strings.Contains(err.Error(), "500") {
		t.Errorf("expected 500 in error, got: %v", err)
	}
}

func TestHTTPTransport_SendNotRunning(t *testing.T) {
	transport := NewHTTPTransport("http://localhost:8080", nil, DefaultConfig())

	ctx := context.Background()

	// Send without Start should fail
	_, err := transport.Send(ctx, []byte(`{}`))
	if err == nil {
		t.Error("expected error when not running")
	}
}

func TestHTTPTransport_SetSessionID(t *testing.T) {
	transport := NewHTTPTransport("http://localhost:8080", nil, DefaultConfig())

	transport.SetSessionID("manual-session")

	if transport.GetSessionID() != "manual-session" {
		t.Error("SetSessionID did not work")
	}
}

// --- allow_private knob (issue #328) ---

func TestHTTPTransport_IsBlockedAddress_AllowPrivate(t *testing.T) {
	cases := []struct {
		addr         string
		allowPrivate bool
		blocked      bool
		why          string
	}{
		{"127.0.0.1", false, true, "loopback blocked by default"},
		{"127.0.0.1", true, false, "loopback allowed with knob"},
		{"10.0.5.9", false, true, "rfc1918 blocked by default"},
		{"192.168.1.50", true, false, "rfc1918 allowed with knob"},
		{"::1", true, false, "ipv6 loopback allowed with knob"},
		{"fd00::5", true, false, "ipv6 ula allowed with knob"},
		{"169.254.169.254", false, true, "metadata blocked by default"},
		{"169.254.169.254", true, true, "metadata blocked even with knob"},
		{"fe80::1", true, true, "ipv6 link-local blocked even with knob"},
		{"224.0.0.1", true, true, "multicast blocked even with knob"},
		{"ff02::1", true, true, "ipv6 multicast blocked even with knob"},
		{"0.0.0.0", true, true, "unspecified blocked even with knob"},
		{"100.100.100.200", true, true, "alibaba metadata blocked even with knob (B-L2)"},
		{"100.100.100.200", false, true, "alibaba metadata blocked by default (B-L2)"},
		{"192.0.0.192", true, true, "oracle metadata (192.0.0.0/24) blocked even with knob (B-L2)"},
		{"192.0.0.8", true, true, "ietf protocol assignment blocked even with knob (B-L2)"},
		{"100.64.0.1", false, true, "cgnat blocked by default (B-L2)"},
		{"100.64.0.1", true, false, "cgnat allowed with knob (tailnet range)"},
		{"100.127.255.254", false, true, "cgnat upper half blocked by default (B-L2)"},
		{"93.184.216.34", false, false, "public never blocked"},
		{"example.com", true, false, "non-IP host not blocked at this layer"},
	}
	for _, tc := range cases {
		t.Run(tc.addr+"/"+fmt.Sprint(tc.allowPrivate), func(t *testing.T) {
			if got := isBlockedAddress(tc.addr, tc.allowPrivate); got != tc.blocked {
				t.Errorf("isBlockedAddress(%q, allow=%v) = %v, want %v (%s)",
					tc.addr, tc.allowPrivate, got, tc.blocked, tc.why)
			}
		})
	}
}

// TestHTTPTransport_AllowPrivateDialsLoopback drives the production dial
// path: NewHTTPTransport with Config.AllowPrivate=true (no test-only
// setter) must reach an httptest 127.0.0.1 server.
func TestHTTPTransport_AllowPrivateDialsLoopback(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"status":"ok"}}`))
	}))
	defer server.Close()

	cfg := DefaultConfig()
	cfg.AllowPrivate = true
	tr := NewHTTPTransport(server.URL, nil, cfg)
	ctx := context.Background()
	if err := tr.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer tr.Close()

	resp, err := tr.Send(ctx, []byte(`{"jsonrpc":"2.0","id":1,"method":"test"}`))
	if err != nil {
		t.Fatalf("allow_private transport must dial 127.0.0.1, got: %v", err)
	}
	if !strings.Contains(string(resp), `"status":"ok"`) {
		t.Errorf("unexpected response: %s", resp)
	}
}

// TestHTTPTransport_DefaultRefusesLoopback pins fail-closed default: a
// transport built without the knob still refuses the 127.0.0.1 httptest
// target (this is what a regression to allow-by-default would flip red).
func TestHTTPTransport_DefaultRefusesLoopback(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{}`))
	}))
	defer server.Close()

	tr := NewHTTPTransport(server.URL, nil, DefaultConfig())
	ctx := context.Background()
	_ = tr.Start(ctx)
	defer tr.Close()

	_, err := tr.Send(ctx, []byte(`{"jsonrpc":"2.0","id":1,"method":"test"}`))
	if err == nil {
		t.Fatal("default transport must refuse loopback target")
	}
	if !strings.Contains(err.Error(), "blocked") {
		t.Errorf("expected SSRF block error, got: %v", err)
	}
}

// TestHTTPTransport_AllowPrivateStillBlocksMetadata pins that the knob is
// a range relaxation, not a guard bypass: link-local/metadata, multicast,
// and unspecified targets stay refused with allow_private on.
func TestHTTPTransport_AllowPrivateStillBlocksMetadata(t *testing.T) {
	ctx := context.Background()
	targets := []string{
		"http://169.254.169.254/latest/meta-data/",
		"http://0.0.0.0:9/",
		"http://[fe80::1]:9/",
	}
	for _, target := range targets {
		t.Run(target, func(t *testing.T) {
			cfg := DefaultConfig()
			cfg.AllowPrivate = true
			tr := NewHTTPTransport(target, nil, cfg)
			_ = tr.Start(ctx)
			defer tr.Close()
			_, err := tr.Send(ctx, []byte(`{"jsonrpc":"2.0","id":1,"method":"test"}`))
			if err == nil {
				t.Fatalf("%s must stay blocked even with allow_private", target)
			}
			if !strings.Contains(err.Error(), "blocked") {
				t.Errorf("expected SSRF block error for %s, got: %v", target, err)
			}
		})
	}
}

// TestSSRPDialContext_AllowPrivateRecheckKeepsRunning verifies the
// dial-time DNS-rebinding re-check is NOT skipped when allowPrivate is
// true — it still rejects always-blocked literals while permitting
// loopback.
func TestSSRPDialContext_AllowPrivateRecheckKeepsRunning(t *testing.T) {
	dial := ssrfDialContext(true)
	ctx := context.Background()

	// Loopback passes the re-check (this is what makes httptest dialable).
	conn, err := dial(ctx, "tcp", "127.0.0.1:9")
	if err == nil {
		conn.Close()
	} else if strings.Contains(err.Error(), "blocked") {
		t.Errorf("dial re-check must permit loopback with knob, got: %v", err)
	}

	// Always-blocked literals are rejected by the re-check itself, not
	// by a connection failure.
	if _, err := dial(ctx, "tcp", "169.254.169.254:80"); err == nil ||
		!strings.Contains(err.Error(), "blocked") {
		t.Errorf("dial re-check must block 169.254.169.254 even with knob, got: %v", err)
	}
	if _, err := dial(ctx, "tcp", "0.0.0.0:80"); err == nil ||
		!strings.Contains(err.Error(), "blocked") {
		t.Errorf("dial re-check must block unspecified even with knob, got: %v", err)
	}
}
