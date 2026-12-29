package rpc

// Branch 06 test gate (00T-verify-tests.md): session.verify RPC surface
// (contract C-F2 / master GC8, feature F7b).
//
// RED intent: session.verify is not registered in RegisterProxyMethods and
// the session.Handler has no session.verify topic handler yet. Fails RED on
// registration/shape until leaf 02-verify-cli-rpc lands.
//
// RPC shape (C-F2):
//   session.verify {session_id?, include_warnings?} -> VerifyReport
//   VerifyReport JSON: {findings:[Finding], sessions, messages, errors, warnings}
//   Finding JSON: {code, severity, session_id, message_id?, detail}

import (
	"context"
	"encoding/json"
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/bhodgens/meept/internal/bus"
	"github.com/bhodgens/meept/internal/session"
)

func sfVerifyRPCFixture(t *testing.T) (*Server, *session.SQLiteStore) {
	t.Helper()
	quiet := slog.New(slog.DiscardHandler)
	store, err := session.NewSQLiteStore(filepath.Join(t.TempDir(), "sessions.db"), quiet)
	if err != nil {
		t.Fatalf("sfVerify: session store: %v", err)
	}
	t.Cleanup(func() {
		if cerr := store.Close(); cerr != nil {
			t.Errorf("sfVerify: close session store: %v", cerr)
		}
	})

	mb := bus.New(nil, quiet)
	t.Cleanup(mb.Close)

	h := session.NewHandler(store, mb, quiet)
	ctx, cancel := context.WithCancel(context.Background())
	if err := h.Start(ctx); err != nil {
		t.Fatalf("sfVerify: start session handler: %v", err)
	}
	t.Cleanup(func() {
		cancel()
		_ = h.Stop(context.Background())
	})

	srv := New(&Config{SocketPath: ""}, nil, nil)
	px := NewProxyHandler(mb)
	px.RegisterProxyMethods(srv)
	return srv, store
}

// sfVerifyRPCSeedSession creates a session with a clean 2-message chain and
// returns the session id and the leaf (tip) message id.
func sfVerifyRPCSeedSession(t *testing.T, store *session.SQLiteStore, name string) (string, int64) {
	t.Helper()
	sess, err := store.Create(name)
	if err != nil {
		t.Fatalf("sfVerify: Create(%s): %v", name, err)
	}
	db := store.DB()
	res, err := db.Exec(
		`INSERT INTO session_messages (session_id, role, content, timestamp, parent_id, entry_type, branch_id)
		 VALUES (?, 'user', 'hello', '2026-12-28T10:00:00Z', NULL, 'message', 'main')`, sess.ID)
	if err != nil {
		t.Fatalf("sfVerify: insert m1: %v", err)
	}
	m1, _ := res.LastInsertId()
	res, err = db.Exec(
		`INSERT INTO session_messages (session_id, role, content, timestamp, parent_id, entry_type, branch_id)
		 VALUES (?, 'assistant', 'hi', '2026-12-28T10:00:00Z', ?, 'message', 'main')`, sess.ID, m1)
	if err != nil {
		t.Fatalf("sfVerify: insert m2: %v", err)
	}
	m2, _ := res.LastInsertId()
	if _, err := db.Exec(`UPDATE sessions SET leaf_message_id = ? WHERE id = ?`, m2, sess.ID); err != nil {
		t.Fatalf("sfVerify: set leaf: %v", err)
	}
	return sess.ID, m2
}

func sfVerifyRPCCall(t *testing.T, srv *Server, params map[string]any) (map[string]any, error) {
	t.Helper()
	rawParams, err := json.Marshal(params)
	if err != nil {
		t.Fatalf("sfVerify: marshal params: %v", err)
	}
	res, callErr := srv.CallMethod(context.Background(), "session.verify", rawParams)
	if callErr != nil {
		return nil, callErr
	}
	var m map[string]any
	if asMap, ok := res.(map[string]any); ok {
		m = asMap
	} else {
		raw, merr := json.Marshal(res)
		if merr != nil {
			t.Fatalf("sfVerify: re-marshal result %T: %v", res, merr)
		}
		if uerr := json.Unmarshal(raw, &m); uerr != nil {
			t.Fatalf("sfVerify: decode result %s: %v", raw, uerr)
		}
	}
	if msg, ok := m["error"].(string); ok && msg != "" {
		return m, &sfVerifyRPCError{msg: msg}
	}
	return m, nil
}

type sfVerifyRPCError struct{ msg string }

func (e *sfVerifyRPCError) Error() string { return e.msg }

func sfVerifyRPCFindings(t *testing.T, rep map[string]any) []map[string]any {
	t.Helper()
	raw, ok := rep["findings"]
	if !ok {
		return nil
	}
	arr, ok := raw.([]any)
	if !ok {
		t.Fatalf("sfVerify: report.findings is %T, want array", raw)
	}
	out := make([]map[string]any, 0, len(arr))
	for _, item := range arr {
		f, ok := item.(map[string]any)
		if !ok {
			t.Fatalf("sfVerify: finding is %T, want object", item)
		}
		out = append(out, f)
	}
	return out
}

func sfVerifyRPCHasFinding(t *testing.T, rep map[string]any, code, sessionID string) map[string]any {
	t.Helper()
	for _, f := range sfVerifyRPCFindings(t, rep) {
		if got, _ := f["code"].(string); got != code {
			continue
		}
		if sessionID != "" {
			if got, _ := f["session_id"].(string); got != sessionID {
				continue
			}
		}
		return f
	}
	return nil
}

func sfVerifyRPCNum(t *testing.T, rep map[string]any, key string) float64 {
	t.Helper()
	raw, ok := rep[key]
	if !ok {
		t.Fatalf("sfVerify: report missing key %q: %v", key, rep)
	}
	n, ok := raw.(float64)
	if !ok {
		t.Fatalf("sfVerify: report[%q] is %T, want number", key, raw)
	}
	return n
}

// TestGateVerifyRPCRegistration pins the C-F2 registration: session.verify
// is a registered RPC method after RegisterProxyMethods.
func TestGateVerifyRPCRegistration(t *testing.T) {
	px := NewProxyHandler(nil)
	srv := New(&Config{SocketPath: ""}, nil, nil)
	px.RegisterProxyMethods(srv)
	if !srv.HasMethod("session.verify") {
		t.Fatalf("RED: session.verify not registered by RegisterProxyMethods (C-F2)")
	}
}

// TestGateVerifyRPCShape pins the C-F2 RPC response shape end-to-end against
// a real session store: clean store -> zero findings with counts; seeded
// faults -> exact codes/severity; include_warnings toggles warn findings.
func TestGateVerifyRPCShape(t *testing.T) {
	srv, store := sfVerifyRPCFixture(t)

	cleanID, _ := sfVerifyRPCSeedSession(t, store, "rpc-clean")
	cleanRep, err := sfVerifyRPCCall(t, srv, map[string]any{})
	if err != nil {
		t.Fatalf("session.verify(clean) failed: %v", err)
	}
	for _, key := range []string{"findings", "sessions", "messages", "errors", "warnings"} {
		if _, ok := cleanRep[key]; !ok {
			t.Fatalf("session.verify response missing %q: %v", key, cleanRep)
		}
	}
	if got := sfVerifyRPCFindings(t, cleanRep); len(got) != 0 {
		t.Errorf("clean store findings = %v, want empty", got)
	}
	if got := sfVerifyRPCNum(t, cleanRep, "sessions"); got != 1 {
		t.Errorf("clean report sessions = %v, want 1", got)
	}
	if got := sfVerifyRPCNum(t, cleanRep, "messages"); got != 2 {
		t.Errorf("clean report messages = %v, want 2", got)
	}
	if got := sfVerifyRPCNum(t, cleanRep, "errors"); got != 0 {
		t.Errorf("clean report errors = %v, want 0", got)
	}
	_ = cleanID

	// Faulted session: dangling leaf (error) + orphan projection (warn).
	faultID, _ := sfVerifyRPCSeedSession(t, store, "rpc-faulted")
	db := store.DB()
	if _, err := db.Exec(`UPDATE sessions SET leaf_message_id = 987654321 WHERE id = ?`, faultID); err != nil {
		t.Fatalf("seed LEAF_DANGLING: %v", err)
	}
	if _, err := db.Exec(
		`INSERT INTO session_projection_cache (session_id, key, ver, seq, val) VALUES ('session-ghost-rpc', 'k', 1, 0, '{}')`,
	); err != nil {
		t.Fatalf("seed ORPHAN_PROJECTION: %v", err)
	}

	rep, err := sfVerifyRPCCall(t, srv, map[string]any{"session_id": faultID, "include_warnings": true})
	if err != nil {
		t.Fatalf("session.verify(faulted) failed: %v", err)
	}
	leaf := sfVerifyRPCHasFinding(t, rep, "LEAF_DANGLING", faultID)
	if leaf == nil {
		t.Fatalf("session.verify missed LEAF_DANGLING for %s: %v", faultID, rep)
	}
	if sev, _ := leaf["severity"].(string); sev != "error" {
		t.Errorf("LEAF_DANGLING severity = %q, want error", sev)
	}
	if sfVerifyRPCHasFinding(t, rep, "ORPHAN_PROJECTION", "") == nil {
		t.Errorf("session.verify(include_warnings=true) missed ORPHAN_PROJECTION: %v", rep)
	}
	if got := sfVerifyRPCNum(t, rep, "errors"); got < 1 {
		t.Errorf("faulted report errors = %v, want >= 1", got)
	}

	// include_warnings=false drops warn findings, keeps errors.
	repNoWarn, err := sfVerifyRPCCall(t, srv, map[string]any{"session_id": faultID, "include_warnings": false})
	if err != nil {
		t.Fatalf("session.verify(faulted, warnings=false) failed: %v", err)
	}
	if sfVerifyRPCHasFinding(t, repNoWarn, "ORPHAN_PROJECTION", "") != nil {
		t.Errorf("include_warnings=false leaked ORPHAN_PROJECTION: %v", repNoWarn)
	}
	if sfVerifyRPCHasFinding(t, repNoWarn, "LEAF_DANGLING", faultID) == nil {
		t.Errorf("include_warnings=false suppressed LEAF_DANGLING: %v", repNoWarn)
	}
}
