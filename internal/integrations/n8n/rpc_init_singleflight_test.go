package n8n

// rpc_init_singleflight_test.go — A10 (bughunt 2026-12-27): initialize is
// check-then-act, so two concurrent first calls both complete the C2
// handshake and the loser's Mcp-Session-Id overwrites the winner's. The
// fix holds a handshake mutex for the whole sequence; this pin drives 8
// concurrent first calls against a slow-initialize server and requires
// exactly ONE handshake (and one session id).

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// slowInitServer answers the C2 handshake with a deliberate delay so every
// concurrent caller has passed the initialized check before the winner
// finishes — the deterministic shape of the race.
type slowInitServer struct {
	ts *httptest.Server

	initCalls  atomic.Int64
	sessions   atomic.Int64 // distinct Mcp-Session-Id values handed out
	toolCalls  atomic.Int64
	initDelay  time.Duration
	mu         sync.Mutex
	seenSessID string
	errs       []string
}

func newSlowInitServer(t *testing.T, delay time.Duration) *slowInitServer {
	t.Helper()
	s := &slowInitServer{initDelay: delay}
	s.ts = httptest.NewServer(http.HandlerFunc(s.handle))
	t.Cleanup(s.ts.Close)
	t.Cleanup(func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		for _, e := range s.errs {
			t.Errorf("slowInitServer: %s", e)
		}
	})
	return s
}

func (s *slowInitServer) fail(format string, args ...any) {
	s.mu.Lock()
	s.errs = append(s.errs, fmt.Sprintf(format, args...))
	s.mu.Unlock()
}

func (s *slowInitServer) handle(w http.ResponseWriter, r *http.Request) {
	var env struct {
		JSONRPC string          `json:"jsonrpc"`
		ID      json.RawMessage `json:"id"`
		Method  string          `json:"method"`
	}
	if err := json.NewDecoder(r.Body).Decode(&env); err != nil {
		s.fail("decode body: %v", err)
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	switch env.Method {
	case "initialize":
		n := s.initCalls.Add(1)
		sid := fmt.Sprintf("sess-%d", n)
		s.mu.Lock()
		if s.seenSessID == "" {
			s.seenSessID = sid
			s.sessions.Store(1)
		} else if s.seenSessID != sid {
			s.sessions.Add(1)
		}
		s.mu.Unlock()
		time.Sleep(s.initDelay)
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Mcp-Session-Id", sid)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"jsonrpc": "2.0", "id": env.ID,
			"result": map[string]any{
				"protocolVersion": protocolVersion,
				"capabilities":    map[string]any{},
				"serverInfo":      map[string]any{"name": "slow-init", "version": "0"},
			},
		})
	case "notifications/initialized":
		w.WriteHeader(http.StatusAccepted)
	case "tools/call":
		s.toolCalls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"jsonrpc": "2.0", "id": env.ID,
			"result": map[string]any{
				"content": []any{map[string]any{"type": "text", "text": `{"data":[],"count":0}`}},
			},
		})
	default:
		s.fail("unexpected method %q", env.Method)
		w.WriteHeader(http.StatusBadRequest)
	}
}

// TestInitializeSingleFlight pins A10: N concurrent first calls perform
// exactly one handshake, hand out one session id, and all succeed.
func TestInitializeSingleFlight(t *testing.T) {
	srv := newSlowInitServer(t, 40*time.Millisecond)
	c := NewClient(Config{BaseURL: srv.ts.URL, APIToken: "tok_sf", Timeout: 5 * time.Second})
	defer c.Close()

	const callers = 8
	start := make(chan struct{})
	var wg sync.WaitGroup
	errCh := make(chan error, callers)
	for i := 0; i < callers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start // barrier: all callers race the check together
			if _, err := c.SearchWorkflows(context.Background(), SearchQuery{}); err != nil {
				errCh <- err
			}
		}()
	}
	close(start)
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("concurrent first call failed: %v", err)
	}

	if got := srv.initCalls.Load(); got != 1 {
		t.Fatalf("initialize handshakes = %d, want 1 (single-flight): %d concurrent first calls each handshook", got, callers)
	}
	if got := srv.sessions.Load(); got != 1 {
		t.Fatalf("distinct Mcp-Session-Id values = %d, want 1", got)
	}
	if got := srv.toolCalls.Load(); got != callers {
		t.Fatalf("tools/call count = %d, want %d (every caller proceeded on the one session)", got, callers)
	}
}
