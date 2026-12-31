package http

// G-02 pin: POST /api/v1/bus/call must propagate a promoted RPC error's
// message instead of replacing it with the generic 500 "internal server
// error". Parity with the TUI socket client (which receives the real text).

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/bhodgens/meept/internal/services"
)

func busCallTestServer(t *testing.T, rpcErr error) *Server {
	t.Helper()
	quiet := slog.New(slog.DiscardHandler)
	s := NewServer(ServerConfig{}, nil, nil, nil, nil, quiet)
	s.rpcCall = func(_ context.Context, _ string, _ json.RawMessage) (any, error) {
		return nil, rpcErr
	}
	return s
}

// R3-08 pin: a non-typed RPC failure answered by writeBusCallError must still
// be logged on the daemon side (pre-G-02 every bus/call error went through
// handleServiceError, whose default logged "service error"). Client-status
// failures log at Warn; server-status ones at Error.
func TestHandleBusCallLogsNonTypedRPCError(t *testing.T) {
	cases := []struct {
		name       string
		rpcErr     error
		wantLevel  slog.Level
		wantStatus int
	}{
		{"client status warn", errors.New("session not found: session-123"), slog.LevelWarn, http.StatusNotFound},
		{"server status error", errors.New("session.generate_description: model unavailable"), slog.LevelError, http.StatusBadGateway},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var buf strings.Builder
			logger := slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
			s := NewServer(ServerConfig{}, nil, nil, nil, nil, logger)
			s.rpcCall = func(_ context.Context, _ string, _ json.RawMessage) (any, error) {
				return nil, tc.rpcErr
			}
			req := httptest.NewRequest(http.MethodPost, "/api/v1/bus/call",
				strings.NewReader(`{"method":"session.get","params":{}}`))
			w := httptest.NewRecorder()
			s.handleBusCall(w, req)
			if w.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d; body: %s", w.Code, tc.wantStatus, w.Body.String())
			}
			logged := buf.String()
			if !strings.Contains(logged, "bus call rpc error") {
				t.Errorf("daemon log missing the bus call rpc error line: %q", logged)
			}
			if !strings.Contains(logged, tc.rpcErr.Error()) {
				t.Errorf("daemon log missing the RPC error text %q: %q", tc.rpcErr.Error(), logged)
			}
			if !strings.Contains(logged, "level="+strings.ToUpper(tc.wantLevel.String())) {
				t.Errorf("log level = %q, want %s", logged, tc.wantLevel.String())
			}
		})
	}
}

func TestHandleBusCallPropagatesRPCErrorMessage(t *testing.T) {
	cases := []struct {
		name       string
		rpcErr     error
		wantStatus int
		wantSubstr string
	}{
		{
			name:       "not found",
			rpcErr:     errors.New("session not found: session-123"),
			wantStatus: http.StatusNotFound,
			wantSubstr: "session not found: session-123",
		},
		{
			name:       "required param",
			rpcErr:     errors.New("from_message_id is required"),
			wantStatus: http.StatusBadRequest,
			wantSubstr: "from_message_id is required",
		},
		{
			name:       "generic rpc failure keeps text",
			rpcErr:     errors.New("session.generate_description: model unavailable"),
			wantStatus: http.StatusBadGateway,
			wantSubstr: "session.generate_description: model unavailable",
		},
		{
			name:       "typed sentinel keeps ladder",
			rpcErr:     services.ErrUnavailable,
			wantStatus: http.StatusServiceUnavailable,
			wantSubstr: services.ErrUnavailable.Error(),
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := busCallTestServer(t, tc.rpcErr)
			req := httptest.NewRequest(http.MethodPost, "/api/v1/bus/call",
				strings.NewReader(`{"method":"session.stop","params":{}}`))
			w := httptest.NewRecorder()
			s.handleBusCall(w, req)
			if w.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d; body: %s", w.Code, tc.wantStatus, w.Body.String())
			}
			var env map[string]string
			if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
				t.Fatalf("decode error envelope: %v; body: %s", err, w.Body.String())
			}
			if !strings.Contains(env["error"], tc.wantSubstr) {
				t.Errorf("error = %q, want it to contain %q", env["error"], tc.wantSubstr)
			}
		})
	}
}
