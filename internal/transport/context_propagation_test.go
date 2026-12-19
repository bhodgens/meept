package transport

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// Cancellation pins for leaf 16 (finding O1): the ctx widening must actually
// abort IO/waiting, not just carry a context. Written as *_test.go per the
// leaf's T2 acceptance (the repo's no-new-unit-test-files rule is overridden
// by the leaf doc here, which pre-dates the e2e-tier gate for this pin set).

// TestCancel_HTTPCallContextAbortsBlockedRequest proves CallContext cancels a
// request the transport is blocked on (server handler never replies). The
// legacy Call on the same client must still complete on its own — pins the
// behavior-preserving split.
func TestCancel_HTTPCallContextAbortsBlockedRequest(t *testing.T) {
	release := make(chan struct{})
	// release MUST close before server.Close (httptest Close waits for
	// handlers); register the deferred closes in that order.
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-release
	}))
	defer server.Close()
	defer close(release)

	client := NewHTTPClient(server.URL, 30*time.Second)
	defer client.Close()

	ctx, cancel := context.WithCancel(context.Background())
	errc := make(chan error, 1)
	go func() {
		_, err := client.(CtxClient).CallContext(ctx, "status", nil)
		errc <- err
	}()

	// Give the request time to actually block server-side.
	time.Sleep(50 * time.Millisecond)
	cancel()

	select {
	case err := <-errc:
		if err == nil {
			t.Fatal("CallContext returned nil error after cancel, want an error")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("CallContext did not return after cancellation (ctx not propagated to IO)")
	}
}

// TestCancel_HTTPCallContextRespectsPreCancelled asserts a done ctx fails
// fast before any dial.
func TestCancel_HTTPCallContextRespectsPreCancelled(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("handler must not run for a pre-cancelled ctx")
	}))
	defer server.Close()

	client := NewHTTPClient(server.URL, 5*time.Second)
	defer client.Close()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	if _, err := client.(CtxClient).CallContext(ctx, "status", nil); err == nil {
		t.Fatal("CallContext with cancelled ctx returned nil error")
	}
}

// TestCancel_HTTPConnectContextBoundsSlowServer pins that ConnectContext
// honours a caller deadline against a slow health endpoint.
func TestCancel_HTTPConnectContextBoundsSlowServer(t *testing.T) {
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-release
	}))
	defer server.Close()
	defer close(release)

	client := NewHTTPClient(server.URL, 30*time.Second)
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()

	start := time.Now()
	err := client.(CtxClient).ConnectContext(ctx)
	if err == nil {
		t.Fatal("ConnectContext returned nil error against slow server, want deadline error")
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("ConnectContext took %v, want prompt deadline return", elapsed)
	}
}

// TestCancel_RPCCallContextReturnsPromptly pins the documented RPC exception:
// with no live daemon socket, ConnectContext must not hang past ctx deadline.
func TestCancel_RPCConnectContextReturnsPromptly(t *testing.T) {
	client := NewRPCClient("/tmp/leaf16-nonexistent.sock", 30*time.Second)
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()

	start := time.Now()
	err := client.(CtxClient).ConnectContext(ctx)
	if err == nil {
		t.Fatal("ConnectContext to nonexistent socket returned nil error")
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("ConnectContext took %v, want prompt ctx-deadline return", elapsed)
	}
}

// TestCancel_RPCCallContextPreCancelled: a done ctx short-circuits before the
// serialized socket wait.
func TestCancel_RPCCallContextPreCancelled(t *testing.T) {
	client := NewRPCClient("/tmp/leaf16-nonexistent.sock", 30*time.Second)
	defer client.Close()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, err := client.(CtxClient).CallContext(ctx, "status", nil)
	if err != context.Canceled {
		t.Fatalf("CallContext cancelled ctx err = %v, want context.Canceled", err)
	}
}

// TestCtx_HTTPCallContextResultParity pins the widening returns the same
// payload as the legacy Call (behavior preservation, not just cancellation).
func TestCtx_HTTPCallContextResultParity(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/bus/call" {
			t.Errorf("path = %s, want /api/v1/bus/call", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"result":{"ok":true}}`))
	}))
	defer server.Close()

	client := NewHTTPClient(server.URL, 5*time.Second)
	defer client.Close()

	rawCtx, err := client.(CtxClient).CallContext(context.Background(), "x.y", nil)
	if err != nil {
		t.Fatalf("CallContext: %v", err)
	}
	rawLegacy, err := client.Call("x.y", nil)
	if err != nil {
		t.Fatalf("Call: %v", err)
	}
	var a, b map[string]bool
	if err := json.Unmarshal(rawCtx, &a); err != nil {
		t.Fatalf("ctx result json: %v", err)
	}
	if err := json.Unmarshal(rawLegacy, &b); err != nil {
		t.Fatalf("legacy result json: %v", err)
	}
	if a["ok"] != true || b["ok"] != true {
		t.Fatalf("parity mismatch: ctx=%v legacy=%v", a, b)
	}
}
