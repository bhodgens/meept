package http

import (
	"context"
	"encoding/json"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/bus"
	"github.com/bhodgens/meept/internal/session"
	"github.com/bhodgens/meept/pkg/models"
	"golang.org/x/net/websocket"
)

// Pins for WebSocket SUBSCRIBE authorization (owner decision (a),
// 2026-12-08): an identified connection subscribing to a FOREIGN-OWNED
// session is rejected with the fixed error frame and gains NO grant;
// own-session, legacy-key and unowned-row subscribes are unchanged, and the
// unknown-id vs foreign-owned-id observable is collapsed (byte-identical
// frames).
//
// Every pin drives the REAL path: store-backed TLS upgrade through
// middleware() (bearer.<key> subprotocol), then a subscribe frame through
// the hub's read loop. The NO-GRANT assertion goes through the actual relay
// path (handleWSEvent) rather than poking the filter map directly, so a
// regression in either half fails the test.
//
// RED-PROOF (run before committing): with server.go's reject block reverted
// to the log-only behavior (delete the sendJSON+return inside the violation
// branch), TestWSSubscribe_ForeignOwned_Rejected_NoGrant FAILS — the
// subscribe is acked, the foreign session's event is delivered, and the
// error frame never arrives.

// startWSOwnershipTestServer wires a real server with auth ON and a live
// session store (via WithMCP) so the ownership decision resolves against
// real rows. Creates one owned session per user plus one unowned legacy
// row. Returns raw keys, session ids, base URL, the relay bus, and teardown.
func startWSOwnershipTestServer(t *testing.T) (
	baseURL string, msgBus *bus.MessageBus,
	aliceValid, bobValid string,
	aliceSess, bobSess, unowned *session.Session,
	teardown func(),
) {
	t.Helper()
	store, aliceKey, _, bobKey := setupStoreAuth(t)
	aliceID := storeUserIDFor(t, store, aliceKey)
	bobID := storeUserIDFor(t, store, bobKey)

	sessStore := session.NewMemoryStore(nil)
	ctx := context.Background()
	var err error
	aliceSess, err = sessStore.CreateForOwner(ctx, session.CreateForOwnerRequest{Name: "alice session", OwnerID: aliceID})
	if err != nil {
		t.Fatalf("CreateForOwner(alice): %v", err)
	}
	bobSess, err = sessStore.CreateForOwner(ctx, session.CreateForOwnerRequest{Name: "bob session", OwnerID: bobID})
	if err != nil {
		t.Fatalf("CreateForOwner(bob): %v", err)
	}
	unowned, err = sessStore.CreateForOwner(ctx, session.CreateForOwnerRequest{Name: "legacy row"})
	if err != nil {
		t.Fatalf("CreateForOwner(unowned): %v", err)
	}

	baseURL, srv, teardown := startWSAuthTestServer(t, store, sessStore)
	return baseURL, srv.wsBus, aliceKey, bobKey, aliceSess, bobSess, unowned, teardown
}

// wsPublishChatMessage publishes a chat_message bus event for the session
// through the REAL relay bus so handleWSEvent filters it per grant.
func wsPublishChatMessage(t *testing.T, msgBus *bus.MessageBus, sessID, content string) {
	t.Helper()
	payload, _ := json.Marshal(map[string]any{
		"session_id": sessID,
		"content":    content,
	})
	if got := msgBus.Publish("chat_message", &models.BusMessage{
		ID:        "evt-" + sessID,
		Type:      models.MessageTypeEvent,
		Source:    "test",
		Topic:     "chat_message",
		Timestamp: time.Now().UTC(),
		Payload:   payload,
	}); got < 1 {
		t.Fatalf("Publish(chat_message) delivered to %d subscribers, want >= 1 (WS bridge not subscribed)", got)
	}
}

// wsSubscribeSync sends a subscribe frame and reads ONE reply with a short
// deadline. Returns the raw reply frame bytes (nil on timeout).
func wsSubscribeSync(t *testing.T, conn *websocket.Conn, sessionID string) []byte {
	t.Helper()
	data, _ := json.Marshal(map[string]string{
		"channel":    "chat",
		"session_id": sessionID,
	})
	if err := websocket.JSON.Send(conn, WSMessage{Type: "subscribe", Data: data}); err != nil {
		t.Fatalf("ws subscribe send: %v", err)
	}
	_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	var raw []byte
	if err := websocket.Message.Receive(conn, &raw); err != nil {
		return nil
	}
	return raw
}

// wantSubscribed asserts the reply frame is exactly the server's normal
// "subscribed" ack for the chat channel (raw-byte comparison: the reject
// path must never emit this shape).
func wantSubscribed(t *testing.T, reply []byte, what string) {
	t.Helper()
	if reply == nil {
		t.Fatalf("%s subscribe got NO reply", what)
	}
	var msg map[string]any
	if err := json.Unmarshal(reply, &msg); err != nil {
		t.Fatalf("%s subscribe reply not JSON: %v (%q)", what, err, reply)
	}
	if msg["type"] != "subscribed" {
		t.Fatalf("%s subscribe reply type = %v, want subscribed (got %q)", what, msg["type"], reply)
	}
}

// wantForbiddenFrame asserts the reply is EXACTLY the fixed reject frame —
// byte-for-byte, so any future divergence in the deny shape fails here.
func wantForbiddenFrame(t *testing.T, reply []byte, what string) {
	t.Helper()
	if reply == nil {
		t.Fatalf("%s subscribe got NO reply — expected the fixed error frame", what)
	}
	const want = `{"type":"error","data":{"message":"forbidden: session not owned by you"}}`
	if string(reply) != want {
		t.Fatalf("%s subscribe error frame = %q, want exactly %q", what, reply, want)
	}
}

// TestWSSubscribe_ForeignOwned_Rejected_NoGrant pins pin (a): bob's
// identified connection subscribing to ALICE's session receives the fixed
// error frame (no "subscribed" ack) and gains NO grant — a later event for
// alice's session is NOT delivered to bob's connection.
func TestWSSubscribe_ForeignOwned_Rejected_NoGrant(t *testing.T) {
	baseURL, msgBus, _, bobKey, aliceSess, _, _, teardown := startWSOwnershipTestServer(t)
	defer teardown()

	conn, code, err := dialWSWithBearer(t, baseURL, bobKey)
	if err != nil {
		t.Fatalf("bob WS upgrade failed (status %d): %v", code, err)
	}
	defer conn.Close()
	wsDrain(conn, 2*time.Second) // welcome

	reply := wsSubscribeSync(t, conn, aliceSess.ID)
	wantForbiddenFrame(t, reply, "foreign-owned")

	// NO GRANT: publish an event for alice's session through the REAL relay
	// path; bob's connection must not receive it. The connection's only
	// grant would come from SubscribeSession, which the reject path skips.
	wsPublishChatMessage(t, msgBus, aliceSess.ID, "alice private content")
	if frame, ok := wsReadOne(conn, 500*time.Millisecond); ok {
		t.Fatalf("rejected connection RECEIVED event for foreign session: %v — the reject path must not arm a grant", frame)
	}
}

// TestWSSubscribe_OwnSession_Works pins pin (b): bob subscribing to HIS OWN
// session gets the normal "subscribed" ack and DOES receive a later event
// for that session — the reject path must not over-deny the owner.
func TestWSSubscribe_OwnSession_Works(t *testing.T) {
	baseURL, msgBus, _, bobKey, _, bobSess, _, teardown := startWSOwnershipTestServer(t)
	defer teardown()

	conn, code, err := dialWSWithBearer(t, baseURL, bobKey)
	if err != nil {
		t.Fatalf("bob WS upgrade failed (status %d): %v", code, err)
	}
	defer conn.Close()
	wsDrain(conn, 2*time.Second) // welcome

	reply := wsSubscribeSync(t, conn, bobSess.ID)
	wantSubscribed(t, reply, "own-session")

	// Grant is live: publish bob's session event, bob's connection gets it.
	wsPublishChatMessage(t, msgBus, bobSess.ID, "bob private content")
	frame, ok := wsReadOne(conn, 2*time.Second)
	if !ok {
		t.Fatal("own-session subscribe did not arm the grant — event never delivered")
	}
	if frame["type"] != "chat_message" {
		t.Fatalf("delivered frame type = %v, want chat_message", frame["type"])
	}
}

// TestWSSubscribe_LegacyKeyless_Unaffected pins pin (c): a connection
// WITHOUT an identity (legacy key path — APIKeyAuth stashes only the raw
// key string, no *auth.Identity) subscribing to a foreign-owned session is
// unaffected: normal ack, normal delivery. The reject must never apply to
// legacy clients. (The target session is foreign-OWNED and even exists in
// the OTHER server's store — here the store isn't wired at all, matching
// the legacy single-key deployment.)
func TestWSSubscribe_LegacyKeyless_Unaffected(t *testing.T) {
	msgBus := busNewForWSTest()
	tlsDir := t.TempDir() // ONE dir: cert and key must coexist
	cfg := DefaultServerConfig()
	cfg.Addr = "127.0.0.1:0"
	cfg.TLSCertFile = tlsDir + "/cert.pem"
	cfg.TLSKeyFile = tlsDir + "/key.pem"
	cfg.RequireAuth = true
	cfg.APIKeys = []string{"legacy-flat-key-1"} // legacy path: APIKeyAuth mounts, no identity stashed
	cfg.AuthStore = nil

	srv := NewServer(cfg, nil, nil, nil, nil, nil, WithWebSocket(msgBus, "/ws"))
	if srv == nil {
		t.Fatal("failed to create server")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = srv.Start(ctx) }()

	deadline := time.Now().Add(5 * time.Second)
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
	baseURL := "https://" + host + ":" + port

	// Any session id — none exist in this server (no store wired): the
	// legacy connection must get a plain subscribe with no ownership check.
	conn, err := dialLegacyWS(t, baseURL, "legacy-flat-key-1")
	if err != nil {
		t.Fatalf("legacy-key WS upgrade failed: %v", err)
	}
	defer conn.Close()
	wsDrain(conn, 2*time.Second) // welcome

	reply := wsSubscribeSync(t, conn, "any-session-at-all")
	wantSubscribed(t, reply, "legacy-keyless")

	wsPublishChatMessage(t, msgBus, "any-session-at-all", "legacy delivery")
	if frame, ok := wsReadOne(conn, 2*time.Second); !ok {
		t.Fatal("legacy connection grant not armed — event never delivered")
	} else if frame["type"] != "chat_message" {
		t.Fatalf("legacy delivered frame type = %v, want chat_message", frame["type"])
	}
}

// TestWSSubscribe_UnownedRow_IdentifiedConnection_OK pins pin (d): an
// IDENTIFIED connection (store key) subscribing to an UNOWNED legacy row
// (owner_id == "") is accepted — normal ack, normal delivery.
func TestWSSubscribe_UnownedRow_IdentifiedConnection_OK(t *testing.T) {
	baseURL, msgBus, _, bobKey, _, _, unowned, teardown := startWSOwnershipTestServer(t)
	defer teardown()

	conn, code, err := dialWSWithBearer(t, baseURL, bobKey)
	if err != nil {
		t.Fatalf("bob WS upgrade failed (status %d): %v", code, err)
	}
	defer conn.Close()
	wsDrain(conn, 2*time.Second) // welcome

	reply := wsSubscribeSync(t, conn, unowned.ID)
	wantSubscribed(t, reply, "unowned-row")

	wsPublishChatMessage(t, msgBus, unowned.ID, "unowned row delivery")
	if frame, ok := wsReadOne(conn, 2*time.Second); !ok {
		t.Fatal("unowned-row grant not armed — event never delivered")
	} else if frame["type"] != "chat_message" {
		t.Fatalf("unowned-row delivered frame type = %v, want chat_message", frame["type"])
	}
}

// TestWSSubscribe_UnknownVsForeign_ByteIdenticalError pins pin (e) — the
// indistinguishability contract: the error frame for a foreign-owned id is
// BYTE-IDENTICAL to the frame for an unknown id, so the reject cannot
// reveal whether a probed session id exists.
func TestWSSubscribe_UnknownVsForeign_ByteIdenticalError(t *testing.T) {
	baseURL, _, _, bobKey, aliceSess, _, _, teardown := startWSOwnershipTestServer(t)
	defer teardown()

	dialBob := func() *websocket.Conn {
		conn, code, err := dialWSWithBearer(t, baseURL, bobKey)
		if err != nil {
			t.Fatalf("bob WS upgrade failed (status %d): %v", code, err)
		}
		wsDrain(conn, 2*time.Second) // welcome
		return conn
	}

	foreign := dialBob()
	defer foreign.Close()
	foreignReply := wsSubscribeSync(t, foreign, aliceSess.ID)

	unknown := dialBob()
	defer unknown.Close()
	unknownReply := wsSubscribeSync(t, unknown, "session-id-that-does-not-exist")

	if foreignReply == nil || unknownReply == nil {
		t.Fatalf("expected error frames on both probes (foreign=%q unknown=%q)", foreignReply, unknownReply)
	}
	if string(foreignReply) != string(unknownReply) {
		t.Fatalf("observability leak: foreign-owned frame %q != unknown-id frame %q — the reject must be indistinguishable from a nonexistent id", foreignReply, unknownReply)
	}
	wantForbiddenFrame(t, foreignReply, "unknown-vs-foreign")
}

// dialLegacyWS dials the WS endpoint carrying the raw legacy key the way
// the legacy middleware accepts it (bearer.<key> subprotocol) — the upgrade
// succeeds but stashes NO *auth.Identity, so the connection is unidentified.
func dialLegacyWS(t *testing.T, baseURL, rawKey string) (*websocket.Conn, error) {
	t.Helper()
	wsURL := "wss://" + strings.TrimPrefix(baseURL, "https://") + "/ws"
	wsCfg, err := websocket.NewConfig(wsURL, baseURL)
	if err != nil {
		t.Fatalf("ws config: %v", err)
	}
	wsCfg.TlsConfig = insecureTLSForWSTest()
	wsCfg.Protocol = []string{"bearer." + rawKey}
	return websocket.DialConfig(wsCfg)
}
