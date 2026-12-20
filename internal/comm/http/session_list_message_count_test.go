package http

// Issue #283 (GUI session list) pin: GET /api/v1/sessions must paint
// message_count for EVERY row from ONE store call, never one count request
// per row. The pre-fix GUI issued a per-session message-count request per
// row (20 sessions = 20 requests to paint a list).
//
// The assertion is store-call based, mirroring the reviews-endpoint count
// pins: the wrapper counts list projections and per-session count calls,
// so an N+1 regression (a GetMessageCount loop inside or beside the list
// path) fails here even though the response would still be correct.

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/services"
	"github.com/bhodgens/meept/internal/session"
)

// countingSessionListStore embeds a real session.Store and counts the two
// call shapes that matter for issue #283: list projections (which carry the
// single grouped aggregate) and per-session count calls (which must stay
// at zero for a listing).
type countingSessionListStore struct {
	session.Store

	listCalls  int
	countCalls int
}

func (c *countingSessionListStore) List() ([]*session.Session, error) {
	c.listCalls++
	return c.Store.List()
}

func (c *countingSessionListStore) ListFiltered(originAny []string) ([]*session.Session, error) {
	c.listCalls++
	return c.Store.ListFiltered(originAny)
}

func (c *countingSessionListStore) GetMessageCount(sessionID string) (int, error) {
	c.countCalls++
	return c.Store.GetMessageCount(sessionID)
}

// TestSessionListMessageCountOneQueryForN pins: N listed sessions are
// served with exactly ONE list projection and ZERO per-session count
// calls, and every row's message_count is correct.
func TestSessionListMessageCountOneQueryForN(t *testing.T) {
	const n = 8

	store := &countingSessionListStore{Store: session.NewMemoryStore(slog.New(slog.DiscardHandler))}
	svcReg := &services.ServiceRegistry{
		Session:      services.NewSessionService(store),
		SessionStore: store,
	}
	srv := NewServer(ServerConfig{}, nil, nil, nil, svcReg, nil)
	ctx := context.Background()

	want := make(map[string]int, n)
	for i := 0; i < n; i++ {
		name := fmt.Sprintf("list-row-%d", i)
		row, err := svcReg.Session.CreateSession(ctx, services.CreateSessionRequest{Name: name, Origin: session.OriginGUI})
		if err != nil {
			t.Fatalf("create %s: %v", name, err)
		}
		// i+1 messages, the last one an assistant reply so the memory
		// store listing shows the row (pre-existing List semantics).
		msgs := make([]session.Message, 0, i+1)
		for j := 0; j < i+1; j++ {
			role := "user"
			if j == i {
				role = "assistant"
			}
			msgs = append(msgs, session.Message{
				Role:      role,
				Content:   fmt.Sprintf("%s-%d", name, j),
				Timestamp: time.Now(),
			})
		}
		if err := store.SaveMessages(row.ID, msgs); err != nil {
			t.Fatalf("save messages %s: %v", name, err)
		}
		want[name] = len(msgs)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/v1/sessions", nil)
	rr := httptest.NewRecorder()
	srv.handleSessionList(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/sessions = %d: %s", rr.Code, rr.Body.String())
	}

	var resp struct {
		Sessions []map[string]any `json:"sessions"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode list response: %v", err)
	}
	if len(resp.Sessions) != n {
		t.Fatalf("list returned %d rows, want %d: %s", len(resp.Sessions), n, rr.Body.String())
	}
	for _, rowData := range resp.Sessions {
		name, _ := rowData["name"].(string)
		w, tracked := want[name]
		if !tracked {
			t.Fatalf("unexpected row %q in list", name)
		}
		raw, ok := rowData["message_count"]
		if !ok {
			t.Errorf("row %q has no message_count key (issue #283: every list row carries it): %v", name, rowData)
			continue
		}
		got, ok := raw.(float64)
		if !ok {
			t.Errorf("row %q message_count = %v (%T), want a number", name, raw, raw)
			continue
		}
		if int(got) != w {
			t.Errorf("row %q message_count = %d, want %d", name, int(got), w)
		}
	}

	// The N+1 pin itself: one projection for the whole page.
	if store.listCalls != 1 {
		t.Errorf("session list queried the store %d times for %d sessions, want exactly 1", store.listCalls, n)
	}
	if store.countCalls != 0 {
		t.Errorf("session list issued %d per-session count calls for %d sessions, want 0 (counts ride the list projection)", store.countCalls, n)
	}
}
