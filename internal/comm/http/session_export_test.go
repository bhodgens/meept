package http

// Focused tests for GET /api/v1/sessions/{id}/export (session-fidelity C-G5,
// leaf 07/05).

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
)

const expHTTPDoc = `{"schema_version":1,"format":"meept-session-v1","exported_at":"2026-12-28T00:00:00.000000000Z","session":{"id":"sess-1"},"messages":[],"lineage":{"parent_session_id":"","parent_kind":"","parent_message_id":0,"children_ids":[]}}`

func TestSessionExportHTTP_AttachmentBody(t *testing.T) {
	var gotMethod string
	var gotParams map[string]any
	s := &Server{
		logger: slog.New(slog.DiscardHandler),
		rpcCall: func(_ context.Context, method string, params json.RawMessage) (any, error) {
			gotMethod = method
			if err := json.Unmarshal(params, &gotParams); err != nil {
				t.Fatalf("decode params: %v", err)
			}
			return map[string]any{"json": expHTTPDoc}, nil
		},
	}

	req := httptest.NewRequest(http.MethodGet, "/api/v1/sessions/sess-1/export", http.NoBody)
	req.SetPathValue("id", "sess-1")
	w := httptest.NewRecorder()
	s.handleSessionExport(w, req)

	resp := w.Result()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", resp.StatusCode, w.Body.String())
	}
	if gotMethod != "session.export" {
		t.Errorf("rpc method = %q, want session.export", gotMethod)
	}
	if got, _ := gotParams["session_id"].(string); got != "sess-1" {
		t.Errorf("rpc session_id = %v, want sess-1", gotParams["session_id"])
	}
	if ct := resp.Header.Get("Content-Type"); ct != "application/json" {
		t.Errorf("Content-Type = %q, want application/json", ct)
	}
	wantCD := `attachment; filename="session-sess-1.json"`
	if cd := resp.Header.Get("Content-Disposition"); cd != wantCD {
		t.Errorf("Content-Disposition = %q, want %q", cd, wantCD)
	}
	if w.Body.String() != expHTTPDoc {
		t.Errorf("body != export document:\n got: %s\nwant: %s", w.Body.String(), expHTTPDoc)
	}
}

func TestSessionExportHTTP_MessageMapResult(t *testing.T) {
	s := &Server{
		logger: slog.New(slog.DiscardHandler),
		rpcCall: func(_ context.Context, _ string, _ json.RawMessage) (any, error) {
			// Socket-decoded generic map path.
			return map[string]any{"json": expHTTPDoc}, nil
		},
	}
	req := httptest.NewRequest(http.MethodGet, "/api/v1/sessions/sess-1/export", http.NoBody)
	req.SetPathValue("id", "sess-1")
	w := httptest.NewRecorder()
	s.handleSessionExport(w, req)
	if w.Result().StatusCode != http.StatusOK || w.Body.String() != expHTTPDoc {
		t.Fatalf("status=%d body=%s", w.Result().StatusCode, w.Body.String())
	}
}

func TestSessionExportHTTP_ErrorEnvelopeResult404(t *testing.T) {
	s := &Server{
		logger: slog.New(slog.DiscardHandler),
		rpcCall: func(_ context.Context, _ string, _ json.RawMessage) (any, error) {
			// Bus handler error envelope returned with a nil Go error.
			return map[string]any{"error": "session not found: session-nope"}, nil
		},
	}
	req := httptest.NewRequest(http.MethodGet, "/api/v1/sessions/session-nope/export", http.NoBody)
	req.SetPathValue("id", "session-nope")
	w := httptest.NewRecorder()
	s.handleSessionExport(w, req)
	if w.Result().StatusCode != http.StatusNotFound {
		t.Fatalf("error envelope status = %d, want 404: %s", w.Result().StatusCode, w.Body.String())
	}
}

func TestSessionExportHTTP_UnknownID404(t *testing.T) {
	s := &Server{
		logger: slog.New(slog.DiscardHandler),
		rpcCall: func(_ context.Context, _ string, _ json.RawMessage) (any, error) {
			return nil, errors.New("session not found: session-nope")
		},
	}
	req := httptest.NewRequest(http.MethodGet, "/api/v1/sessions/session-nope/export", http.NoBody)
	req.SetPathValue("id", "session-nope")
	w := httptest.NewRecorder()
	s.handleSessionExport(w, req)
	if w.Result().StatusCode != http.StatusNotFound {
		t.Fatalf("unknown id status = %d, want 404", w.Result().StatusCode)
	}
}

func TestSessionExportHTTP_RPCError500(t *testing.T) {
	s := &Server{
		logger: slog.New(slog.DiscardHandler),
		rpcCall: func(_ context.Context, _ string, _ json.RawMessage) (any, error) {
			return nil, errors.New("boom")
		},
	}
	req := httptest.NewRequest(http.MethodGet, "/api/v1/sessions/sess-1/export", http.NoBody)
	req.SetPathValue("id", "sess-1")
	w := httptest.NewRecorder()
	s.handleSessionExport(w, req)
	if w.Result().StatusCode != http.StatusInternalServerError {
		t.Fatalf("rpc error status = %d, want 500", w.Result().StatusCode)
	}
}

func TestSessionExportHTTP_MissingID400(t *testing.T) {
	s := &Server{
		logger: slog.New(slog.DiscardHandler),
		rpcCall: func(_ context.Context, _ string, _ json.RawMessage) (any, error) {
			t.Error("rpcCall must not fire without an id")
			return nil, nil
		},
	}
	req := httptest.NewRequest(http.MethodGet, "/api/v1/sessions//export", http.NoBody)
	w := httptest.NewRecorder()
	s.handleSessionExport(w, req)
	if w.Result().StatusCode != http.StatusBadRequest {
		t.Fatalf("missing id status = %d, want 400", w.Result().StatusCode)
	}
}

func TestSessionExportHTTP_NilRPC503(t *testing.T) {
	s := &Server{logger: slog.New(slog.DiscardHandler)}
	req := httptest.NewRequest(http.MethodGet, "/api/v1/sessions/sess-1/export", http.NoBody)
	req.SetPathValue("id", "sess-1")
	w := httptest.NewRecorder()
	s.handleSessionExport(w, req)
	if w.Result().StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("nil rpcCall status = %d, want 503", w.Result().StatusCode)
	}
}

func TestSessionExportHTTP_RouteRegistered(t *testing.T) {
	quiet := slog.New(slog.DiscardHandler)
	srv := NewServer(ServerConfig{RequireAuth: false}, nil, nil, nil, nil, quiet)
	mux := http.NewServeMux()
	srv.setupRESTRoutes(mux)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/sessions/sess-1/export", http.NoBody)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	// Route exists: without an rpcCall wired the handler answers 503 (not
	// 404/405, which would mean an unregistered route).
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("route status = %d, want 503 (route registered, rpcCall nil): %s", w.Code, w.Body.String())
	}
}
