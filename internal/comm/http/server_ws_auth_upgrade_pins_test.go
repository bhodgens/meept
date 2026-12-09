package http

import (
	"context"
	"crypto/tls"
	"net"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/auth"
	"github.com/bhodgens/meept/internal/bus"
	"github.com/bhodgens/meept/internal/services"
	"github.com/bhodgens/meept/internal/session"
	"golang.org/x/net/websocket"
)

// Pins for the WebSocket authentication gate exercised through the REAL
// upgrade path (handleWebSocket behind the composed middleware chain), and
// for the post-upgrade identity capture that feeds the subscription
// authorization seam.
//
// Background (eec3656b2): handleWebSocket gated the upgrade on EITHER the
// legacy apiKeyContextKey marker OR an *auth.Identity under ctxIdentityKey{}
// (server.go, "Multi-user note"). Before eec3656b2 the gate was LEGACY-ONLY,
// so every store-backed WS upgrade — user authenticated by StoreAuth with a
// valid key, identity correctly stashed — was rejected 401. These pins drive
// actual TLS WebSocket dials through middleware() so the middleware stash
// (identity.go:95) and the gate are tested together; unit-poking the gate
// condition alone cannot catch a regression in either half.
//
// RED-PROOF (run before committing): with server.go's gate temporarily
// reverted to the legacy-only check
//
//	if s.config.RequireAuth {
//		_, hasLegacyKey := r.Context().Value(apiKeyContextKey).(string)
//		if !hasLegacyKey {
//			s.writeError(w, http.StatusUnauthorized, "unauthorized: missing API token")
//			return
//		}
//	}
//
// TestWSUpgrade_StoreAuthValidKey_Succeeds FAILS with "ws dial: bad status"
// (the 401 response) — proving the pin exercises the real gate and would
// have caught the eec3656b2 bug. The two deny-direction pins still pass
// under the reverted gate, which is expected: the legacy-only gate denies
// MORE, not less.

// startWSAuthTestServer is startWSTestServer with auth ON: RequireAuth is
// set, AuthStore is the given store (nil = no auth middleware mounts at
// all, because APIKeys is also empty), and (optionally) a session store is
// wired via WithMCP so the subscribe ownership seam has a live resolver.
// Returns the https base URL, the *Server, and a teardown func.
func startWSAuthTestServer(t *testing.T, authStore AuthStore, sessionStore session.Store) (string, *Server, func()) {
	t.Helper()
	msgBus := busNewForWSTest()

	tlsDir := t.TempDir() // ONE dir: cert and key must coexist or ensureTLSCert misfires
	cfg := DefaultServerConfig()
	cfg.Addr = "127.0.0.1:0"
	cfg.TLSCertFile = filepath.Join(tlsDir, "cert.pem")
	cfg.TLSKeyFile = filepath.Join(tlsDir, "key.pem")
	cfg.RequireAuth = true
	cfg.APIKeys = nil // force the store path; no legacy key exists
	cfg.AuthStore = authStore

	opts := []ServerOption{WithWebSocket(msgBus, "/ws")}
	if sessionStore != nil {
		reg, err := services.NewRegistry(services.Config{SessionStore: sessionStore}, nil)
		if err != nil {
			t.Fatalf("NewRegistry: %v", err)
		}
		opts = append(opts, WithMCP(reg, "/mcp"))
	}

	srv := NewServer(cfg, nil, nil, nil, nil, nil, opts...)
	if srv == nil {
		t.Fatal("failed to create server")
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		_ = srv.Start(ctx)
		close(done)
	}()

	deadline := time.Now().Add(5 * time.Second)
	// listenerAddr() falls back to config.Addr ("127.0.0.1:0") until the
	// listener is bound — wait for a REAL bound port, not just non-empty.
	for (srv.listenerAddr() == "" || strings.HasSuffix(srv.listenerAddr(), ":0")) && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	addr := srv.listenerAddr()
	if addr == "" || strings.HasSuffix(addr, ":0") {
		cancel()
		t.Fatal("server did not start listening")
	}

	teardown := func() {
		cancel()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
		}
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		teardown()
		t.Fatalf("failed to parse server address %q: %v", addr, err)
	}
	if host == "" {
		host = "127.0.0.1"
	}
	return "https://" + host + ":" + port, srv, teardown
}

// dialWSWithBearer performs the REAL upgrade handshake carrying the key the
// way production WS clients do: Sec-WebSocket-Protocol "bearer.<key>".
// Returns the conn on success, or (nil, status, err) when the handshake is
// rejected. The x/net dialer hides non-101 statuses behind ErrBadStatus, so
// the exact code is recovered with rawTLSUpgradeStatus.
func dialWSWithBearer(t *testing.T, baseURL, rawKey string) (*websocket.Conn, int, error) {
	t.Helper()
	wsURL := "wss://" + strings.TrimPrefix(baseURL, "https://") + "/ws"
	wsCfg, err := websocket.NewConfig(wsURL, baseURL)
	if err != nil {
		t.Fatalf("ws config: %v", err)
	}
	wsCfg.TlsConfig = insecureTLSForWSTest()
	if rawKey != "" {
		wsCfg.Protocol = []string{"bearer." + rawKey}
	}
	conn, err := websocket.DialConfig(wsCfg)
	if err == nil {
		return conn, 101, nil
	}
	hostPort := strings.TrimPrefix(baseURL, "https://")
	code := rawTLSUpgradeStatus(t, hostPort, rawKey)
	return nil, code, err
}

// TestWSUpgrade_StoreAuthValidKey_Succeeds pins pin (a): a store-backed
// multi-user WS upgrade with a VALID store key — StoreAuth mounted via
// s.middleware, identity stashed under ctxIdentityKey{} — completes the
// 101 upgrade and reaches the WS handler (welcome frame arrives).
// RED-PROOF: fails under the legacy-only gate (see file header).
func TestWSUpgrade_StoreAuthValidKey_Succeeds(t *testing.T) {
	store, aliceValid, _, _ := setupStoreAuth(t)
	baseURL, _, teardown := startWSAuthTestServer(t, store, nil)
	defer teardown()

	conn, code, err := dialWSWithBearer(t, baseURL, aliceValid)
	if err != nil {
		t.Fatalf("store-authed WS upgrade with valid key failed (status %d): %v — the auth gate must accept an *auth.Identity stashed by StoreAuth, not only the legacy key marker", code, err)
	}
	defer conn.Close()

	// The upgraded connection must actually be LIVE in the WS handler:
	// the first frame is the welcome message.
	if msg, ok := wsReadOne(conn, 3*time.Second); !ok {
		t.Fatal("upgrade returned 101 but no welcome frame arrived — connection not live in the WS handler")
	} else if msg["type"] != "status" {
		t.Fatalf("first frame type = %v, want status (welcome)", msg["type"])
	}
}

// TestWSUpgrade_NoMiddlewareMarkers_401 pins pin (b): with RequireAuth set
// and NO middleware able to stash either marker (no AuthStore, no legacy
// keys → authMiddleware is nil, so NO auth middleware runs at all), the
// unauthenticated upgrade is rejected 401 by the gate itself.
func TestWSUpgrade_NoMiddlewareMarkers_401(t *testing.T) {
	baseURL, _, teardown := startWSAuthTestServer(t, nil, nil)
	defer teardown()

	conn, code, err := dialWSWithBearer(t, baseURL, "")
	if err == nil {
		conn.Close()
		t.Fatal("unauthenticated WS upgrade succeeded with RequireAuth set and no middleware-stashed credential — the gate must 401 when neither marker is present")
	}
	if code != 401 {
		t.Fatalf("unauthenticated upgrade status = %d, want 401", code)
	}
}

// TestWSUpgrade_LegacyMiddleware_UnauthedKey_401 pins pin (c): under the
// LEGACY middleware path (APIKeyAuth mounted with a flat key list), an
// upgrade with NO key at all is rejected 401 by handleWebSocket's gate,
// and an upgrade with a WRONG key is rejected by the legacy middleware
// itself with its distinctive 418. Together they prove the legacy path
// still denies unauthenticated upgrades.
func TestWSUpgrade_LegacyMiddleware_UnauthedKey_401(t *testing.T) {
	msgBus := busNewForWSTest()
	tlsDir := t.TempDir() // ONE dir: cert and key must coexist
	cfg := DefaultServerConfig()
	cfg.Addr = "127.0.0.1:0"
	cfg.TLSCertFile = filepath.Join(tlsDir, "cert.pem")
	cfg.TLSKeyFile = filepath.Join(tlsDir, "key.pem")
	cfg.RequireAuth = true
	cfg.APIKeys = []string{"legacy-flat-key-1"} // legacy path: APIKeyAuth mounts
	cfg.AuthStore = nil

	srv := NewServer(cfg, nil, nil, nil, nil, nil, WithWebSocket(msgBus, "/ws"))
	if srv == nil {
		t.Fatal("failed to create server")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = srv.Start(ctx) }()

	deadline := time.Now().Add(5 * time.Second)
	// Wait for a REAL bound port (listenerAddr() falls back to config.Addr
	// ":0" until the listener binds).
	for (srv.listenerAddr() == "" || strings.HasSuffix(srv.listenerAddr(), ":0")) && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	addr := srv.listenerAddr()
	if addr == "" || strings.HasSuffix(addr, ":0") {
		t.Fatal("server did not start listening")
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		t.Fatalf("split addr: %v", err)
	}
	if host == "" {
		host = "127.0.0.1"
	}
	hostPort := host + ":" + port
	baseURL := "https://" + hostPort

	// No key at all → middleware stashes nothing → the gate 401s.
	conn, code, err := dialWSWithBearer(t, baseURL, "")
	if err == nil {
		conn.Close()
		t.Fatal("keyless WS upgrade succeeded under legacy middleware — gate must 401")
	}
	if code != 401 {
		t.Fatalf("keyless upgrade status = %d, want 401", code)
	}

	// Wrong key → the legacy middleware itself rejects with 418.
	if code := rawTLSUpgradeStatus(t, hostPort, "wrong-key"); code != 418 {
		t.Fatalf("wrong-key upgrade status = %d, want 418 (legacy middleware deny)", code)
	}
}

// TestWSConn_IdentityCapturedAtUpgrade pins the post-upgrade identity
// capture (Task 2 seam) through the real upgrade path: a store-authed
// upgrade records the principal on the wsConn the handler registered.
// Non-vacuous: removing the wc.identity capture makes wsIdentityUserID()
// return "" and FAILS this pin. Also pins the ownership decision function
// end-to-end against a live session store with owned sessions.
func TestWSConn_IdentityCapturedAtUpgrade(t *testing.T) {
	store, aliceValid, _, bobValid := setupStoreAuth(t)
	aliceID := storeUserIDFor(t, store, aliceValid)
	bobID := storeUserIDFor(t, store, bobValid)

	// Real session store with one owned session per user, created under the
	// SAME store user ids the keys validate to — the ownership
	// correspondence subscription authorization will rely on.
	sessStore := session.NewMemoryStore(nil)
	ctx := context.Background()
	aliceSess, err := sessStore.CreateForOwner(ctx, session.CreateForOwnerRequest{Name: "alice session", OwnerID: aliceID})
	if err != nil {
		t.Fatalf("CreateForOwner(alice): %v", err)
	}
	bobSess, err := sessStore.CreateForOwner(ctx, session.CreateForOwnerRequest{Name: "bob session", OwnerID: bobID})
	if err != nil {
		t.Fatalf("CreateForOwner(bob): %v", err)
	}
	unowned, err := sessStore.CreateForOwner(ctx, session.CreateForOwnerRequest{Name: "legacy row"})
	if err != nil {
		t.Fatalf("CreateForOwner(unowned): %v", err)
	}

	baseURL, srv, teardown := startWSAuthTestServer(t, store, sessStore)
	defer teardown()

	conn, code, err := dialWSWithBearer(t, baseURL, bobValid)
	if err != nil {
		t.Fatalf("bob's WS upgrade failed (status %d): %v", code, err)
	}
	defer conn.Close()
	wsDrain(conn, 2*time.Second) // welcome

	// The registered wsConn must carry BOB's identity (not alice's, not
	// nil) — captured from the upgrade request context by the handler.
	got := wsHubIdentityUserID(srv)
	if got != bobID {
		t.Fatalf("wsConn identity user = %q, want bob's store id %q — identity capture at upgrade is broken or absent", got, bobID)
	}

	// The violation decision function must flag exactly the cross-owner
	// pair against the live store.
	if srv.wsSubscribeOwnershipViolation(bobSess.ID, bobID) {
		t.Fatalf("bob subscribing to his own session %s flagged as violation", bobSess.ID)
	}
	if !srv.wsSubscribeOwnershipViolation(aliceSess.ID, bobID) {
		t.Fatalf("bob subscribing to alice's session %s NOT flagged — ownership decision function is vacuous", aliceSess.ID)
	}
	// Unowned sessions stay unrestricted (legacy rows); unknown ids are
	// DENIED with the same decision as foreign-owned (indistinguishability
	// pair — owner decision (a), 2026-12-08).
	if srv.wsSubscribeOwnershipViolation(unowned.ID, bobID) {
		t.Fatal("unowned (legacy) session flagged as violation — must stay unrestricted")
	}
	if !srv.wsSubscribeOwnershipViolation("session-does-not-exist", bobID) {
		t.Fatal("unknown session id NOT flagged — must deny identically to foreign-owned so the response cannot reveal existence")
	}
	if aliceID == "" || bobID == "" || aliceID == bobID {
		t.Fatalf("store user ids not distinct: alice=%q bob=%q", aliceID, bobID)
	}
}

// --- helpers -------------------------------------------------------------

// busNewForWSTest builds the message bus the WS hub relays from.
func busNewForWSTest() *bus.MessageBus {
	return bus.New(nil, nil)
}

// insecureTLSForWSTest returns the test TLS config for ws dials.
func insecureTLSForWSTest() *tls.Config {
	return &tls.Config{InsecureSkipVerify: true} //nolint:gosec // test-only
}

// rawTLSUpgradeStatus opens a raw TLS connection, sends the WS upgrade
// request (optionally carrying the bearer subprotocol), and returns the
// status code the server answered with.
func rawTLSUpgradeStatus(t *testing.T, hostPort, rawKey string) int {
	t.Helper()
	d := tls.Dialer{Config: insecureTLSForWSTest()}
	tconn, err := d.DialContext(context.Background(), "tcp", hostPort)
	if err != nil {
		t.Fatalf("tls dial %s: %v", hostPort, err)
	}
	defer tconn.Close()
	_ = tconn.SetDeadline(time.Now().Add(3 * time.Second))

	proto := ""
	if rawKey != "" {
		proto = "Sec-WebSocket-Protocol: bearer." + rawKey + "\r\n"
	}
	req := "GET /ws HTTP/1.1\r\n" +
		"Host: " + hostPort + "\r\n" +
		"Upgrade: websocket\r\n" +
		"Connection: Upgrade\r\n" +
		"Sec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==\r\n" +
		"Sec-WebSocket-Version: 13\r\n" +
		"Origin: https://localhost\r\n" +
		proto +
		"\r\n"
	if _, err := tconn.Write([]byte(req)); err != nil {
		t.Fatalf("upgrade write: %v", err)
	}
	buf := make([]byte, 1024)
	n, err := tconn.Read(buf)
	if err != nil && n == 0 {
		t.Fatalf("upgrade read: %v", err)
	}
	resp := string(buf[:n])
	if len(resp) >= 12 && strings.HasPrefix(resp, "HTTP/1.1 ") {
		code, perr := strconv.Atoi(strings.TrimSpace(resp[9:12]))
		if perr == nil {
			return code
		}
	}
	t.Fatalf("unparseable upgrade response: %q", resp)
	return 0
}

// storeUserIDFor validates rawKey against the store and returns the
// Identity.UserID it maps to.
func storeUserIDFor(t *testing.T, store *auth.Store, rawKey string) string {
	t.Helper()
	id, err := store.Validate(rawKey, time.Now())
	if err != nil {
		t.Fatalf("store.Validate: %v", err)
	}
	return id.UserID
}

// wsHubIdentityUserID returns the identity user id recorded on the single
// currently-registered wsConn of the hub ("" when none or unidentified).
func wsHubIdentityUserID(srv *Server) string {
	if srv == nil || srv.wsHub == nil {
		return ""
	}
	srv.wsHub.mu.RLock()
	defer srv.wsHub.mu.RUnlock()
	for wc := range srv.wsHub.clients {
		return wc.wsIdentityUserID()
	}
	return ""
}
