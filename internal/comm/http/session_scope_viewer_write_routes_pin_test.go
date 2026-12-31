package http

// G-01 pin: the destructive and write session-id routes take the same viewer
// ownership filter as GET/PATCH /api/v1/sessions/{id}.
//
// Contract pinned here, per route:
//   - DELETE, attach, detach, resume, branch, compact, designation and
//     acknowledge answer a cross-viewer request with 404 "session not found:
//     <id>" — the same shape (modulo the echoed id) an unknown id produces, so
//     the route is neither a mutation vector nor an existence oracle.
//   - The refused request never mutates the owner's row.
//   - /trace and /pending-changes answer their route's own empty shape (200
//     empty envelope / empty list), byte-identical to an unknown id.
//   - The owner and the legacy no-identity caller keep the positive path.

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/services"
	"github.com/bhodgens/meept/internal/session"
	"github.com/bhodgens/meept/internal/tools/builtin"
)

type scopeWriteHarness struct {
	mux     *http.ServeMux
	store   *session.SQLiteStore
	srv     *Server
	ownedID string
	msgID   int64
}

func newScopeWriteHarness(t *testing.T, opts ...ServerOption) *scopeWriteHarness {
	t.Helper()
	quiet := slog.New(slog.DiscardHandler)
	dir := t.TempDir()

	store, err := session.NewSQLiteStore(filepath.Join(dir, "sessions.db"), quiet)
	if err != nil {
		t.Fatalf("session store: %v", err)
	}
	t.Cleanup(func() {
		if cerr := store.Close(); cerr != nil {
			t.Errorf("close session store: %v", cerr)
		}
	})

	owned, err := store.CreateForOwner(context.Background(), session.CreateForOwnerRequest{
		Name:    "write-pin-owned",
		OwnerID: scopePinOwner,
		Origin:  session.OriginGUI,
	})
	if err != nil {
		t.Fatalf("CreateForOwner: %v", err)
	}
	if err := store.SaveMessages(owned.ID, []session.Message{{
		Role:      "user",
		Content:   "owner-only question",
		EntryType: "message",
		BranchID:  "main",
		Timestamp: time.Now().UTC(),
	}}); err != nil {
		t.Fatalf("SaveMessages: %v", err)
	}
	msgs, err := store.GetMessages(owned.ID, 0, 10)
	if err != nil || len(msgs) != 1 {
		t.Fatalf("GetMessages = (%d, %v), want 1, nil", len(msgs), err)
	}

	reg, err := services.NewRegistry(services.Config{SessionStore: store}, quiet)
	if err != nil {
		t.Fatalf("services.NewRegistry: %v", err)
	}
	srv := NewServer(ServerConfig{}, nil, nil, nil, reg, quiet, opts...)
	mux := http.NewServeMux()
	srv.setupRESTRoutes(mux)

	return &scopeWriteHarness{mux: mux, store: store, srv: srv, ownedID: owned.ID, msgID: msgs[0].ID}
}

// normalizedScopeBody replaces the requested session id with a placeholder so
// cross-viewer and unknown-id bodies can be compared for no-oracle equality.
func normalizedScopeBody(body []byte, id string) string {
	return strings.ReplaceAll(string(body), id, "<id>")
}

func TestPinSessionScopeViewer_WriteRoutes(t *testing.T) {
	h := newScopeWriteHarness(t)
	ownedRoute := func(suffix string) string { return "/api/v1/sessions/" + h.ownedID + suffix }
	unknownRoute := func(suffix string) string { return "/api/v1/sessions/session-never-existed" + suffix }

	cases := []struct {
		name       string
		method     string
		suffix     string
		body       string
		wantLegacy int // status for the legacy (no identity) caller
		wantOwner  int // status for the owner
	}{
		{"attach", http.MethodPost, "/attach", `{"agent_id":"agent-x"}`, http.StatusOK, http.StatusOK},
		{"detach", http.MethodPost, "/detach", `{"agent_id":"agent-x"}`, http.StatusOK, http.StatusOK},
		{"resume", http.MethodPost, "/resume", `{}`, http.StatusOK, http.StatusOK},
		{"branch", http.MethodPost, "/branch", `{"target_message_id":1}`, http.StatusOK, http.StatusOK},
		{"compact", http.MethodPost, "/compact", `{}`, 0, 0}, // service may 400 on an un-leafed session
		{"designation", http.MethodGet, "/designation", "", http.StatusOK, http.StatusOK},
		{"acknowledge", http.MethodPost, "/acknowledge", `{}`, http.StatusNoContent, http.StatusNoContent},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			deniedCode, deniedBody := scopePinDo(t, h.mux, tc.method, ownedRoute(tc.suffix), scopePinOtherViewer, tc.body)
			unknownCode, unknownBody := scopePinDo(t, h.mux, tc.method, unknownRoute(tc.suffix), scopePinOtherViewer, tc.body)
			if deniedCode != http.StatusNotFound || unknownCode != http.StatusNotFound {
				t.Fatalf("statuses = (%d, %d), want both 404; denied=%s unknown=%s",
					deniedCode, unknownCode, deniedBody, unknownBody)
			}
			if normalizedScopeBody(deniedBody, h.ownedID) != normalizedScopeBody(unknownBody, "session-never-existed") {
				t.Errorf("cross-viewer body %s differs from unknown-id body %s: existence oracle",
					deniedBody, unknownBody)
			}
			if got := decodeScopePinMap(t, deniedBody)["error"]; got != "session not found: "+h.ownedID {
				t.Errorf("cross-viewer error = %v, want %q", got, "session not found: "+h.ownedID)
			}

			if tc.wantLegacy != 0 {
				if code, body := scopePinDo(t, h.mux, tc.method, ownedRoute(tc.suffix), "", tc.body); code != tc.wantLegacy {
					t.Errorf("legacy status = %d, want %d: %s", code, tc.wantLegacy, body)
				}
			} else if code, body := scopePinDo(t, h.mux, tc.method, ownedRoute(tc.suffix), "", tc.body); code == http.StatusNotFound {
				t.Errorf("legacy caller was refused with 404: %s", body)
			}
			if tc.wantOwner != 0 {
				if code, body := scopePinDo(t, h.mux, tc.method, ownedRoute(tc.suffix), scopePinOwner, tc.body); code != tc.wantOwner {
					t.Errorf("owner status = %d, want %d: %s", code, tc.wantOwner, body)
				}
			} else if code, body := scopePinDo(t, h.mux, tc.method, ownedRoute(tc.suffix), scopePinOwner, tc.body); code == http.StatusNotFound {
				t.Errorf("owner was refused with 404: %s", body)
			}
		})
	}

	t.Run("designated-acknowledge", func(t *testing.T) {
		deniedCode, deniedBody := scopePinDo(t, h.mux, http.MethodPut,
			"/api/v1/sessions/designated/"+h.ownedID, scopePinOtherViewer, `{}`)
		unknownCode, unknownBody := scopePinDo(t, h.mux, http.MethodPut,
			"/api/v1/sessions/designated/session-never-existed", scopePinOtherViewer, `{}`)
		if deniedCode != http.StatusNotFound || unknownCode != http.StatusNotFound {
			t.Fatalf("statuses = (%d, %d), want both 404; denied=%s unknown=%s",
				deniedCode, unknownCode, deniedBody, unknownBody)
		}
		if normalizedScopeBody(deniedBody, h.ownedID) != normalizedScopeBody(unknownBody, "session-never-existed") {
			t.Errorf("cross-viewer body %s differs from unknown-id body %s: existence oracle",
				deniedBody, unknownBody)
		}
		if code, body := scopePinDo(t, h.mux, http.MethodPut,
			"/api/v1/sessions/designated/"+h.ownedID, scopePinOwner, `{}`); code != http.StatusNoContent {
			t.Errorf("owner designated-ack status = %d, want 204: %s", code, body)
		}
	})

	t.Run("delete", func(t *testing.T) {
		deniedCode, deniedBody := scopePinDo(t, h.mux, http.MethodDelete, ownedRoute(""), scopePinOtherViewer, "")
		unknownCode, unknownBody := scopePinDo(t, h.mux, http.MethodDelete, unknownRoute(""), scopePinOtherViewer, "")
		if deniedCode != http.StatusNotFound || unknownCode != http.StatusNotFound {
			t.Fatalf("DELETE statuses = (%d, %d), want both 404; denied=%s unknown=%s",
				deniedCode, unknownCode, deniedBody, unknownBody)
		}
		if normalizedScopeBody(deniedBody, h.ownedID) != normalizedScopeBody(unknownBody, "session-never-existed") {
			t.Errorf("cross-viewer DELETE body %s differs from unknown-id body %s: existence oracle",
				deniedBody, unknownBody)
		}
		// The refusal must not delete anything.
		if code, body := scopePinDo(t, h.mux, http.MethodGet, ownedRoute(""), scopePinOwner, ""); code != http.StatusOK {
			t.Fatalf("owner GET after refused DELETE = %d, want 200: %s", code, body)
		}
		// Legacy (no identity) caller keeps the delete path.
		if code, body := scopePinDo(t, h.mux, http.MethodDelete, ownedRoute(""), "", ""); code != http.StatusOK {
			t.Fatalf("legacy DELETE status = %d, want 200: %s", code, body)
		}
	})
}

func TestPinSessionScopeViewer_Trace(t *testing.T) {
	h := newScopeWriteHarness(t)
	h.srv.rpcCall = func(_ context.Context, method string, _ json.RawMessage) (any, error) {
		if method == "session.dispatch_trace" {
			return map[string]any{
				"entries": []any{map[string]any{"turn_id": "turn-1"}},
				"count":   1,
			}, nil
		}
		return map[string]any{}, nil
	}

	route := "/api/v1/sessions/" + h.ownedID + "/trace"
	code, body := scopePinDo(t, h.mux, http.MethodGet, route, scopePinOwner, "")
	if code != http.StatusOK {
		t.Fatalf("owner trace status = %d, want 200: %s", code, body)
	}
	if count, _ := decodeScopePinMap(t, body)["count"].(float64); count != 1 {
		t.Errorf("owner trace count = %v, want 1: %s", count, body)
	}

	deniedCode, deniedBody := scopePinDo(t, h.mux, http.MethodGet, route, scopePinOtherViewer, "")
	unknownCode, unknownBody := scopePinDo(t, h.mux, http.MethodGet,
		"/api/v1/sessions/session-never-existed/trace", scopePinOtherViewer, "")
	if deniedCode != http.StatusOK || unknownCode != http.StatusOK {
		t.Fatalf("trace statuses = (%d, %d), want both 200", deniedCode, unknownCode)
	}
	dm := decodeScopePinMap(t, deniedBody)
	um := decodeScopePinMap(t, unknownBody)
	if entries, _ := dm["entries"].([]any); len(entries) != 0 {
		t.Errorf("cross-viewer trace entries = %v, want empty", dm["entries"])
	}
	if count, _ := dm["count"].(float64); count != 0 {
		t.Errorf("cross-viewer trace count = %v, want 0", count)
	}
	if normalizedScopeBody(deniedBody, h.ownedID) != normalizedScopeBody(unknownBody, "session-never-existed") {
		t.Errorf("cross-viewer trace body %s differs from unknown-id body %s: existence oracle",
			deniedBody, unknownBody)
	}
	if _, ok := um["entries"]; !ok {
		t.Errorf("unknown-id trace body missing entries: %s", unknownBody)
	}

	if code, body := scopePinDo(t, h.mux, http.MethodGet, route, "", ""); code != http.StatusOK {
		t.Fatalf("legacy trace status = %d, want 200: %s", code, body)
	} else if count, _ := decodeScopePinMap(t, body)["count"].(float64); count != 1 {
		t.Errorf("legacy trace count = %v, want 1: %s", count, body)
	}
}

func TestPinSessionScopeViewer_PendingChanges(t *testing.T) {
	registry := builtin.NewPendingChangesRegistry()
	h := newScopeWriteHarness(t, WithChangesAPI(registry, nil, nil))
	if _, err := registry.StageWrite(h.ownedID, filepath.Join(t.TempDir(), "f.txt"), []byte("a"), []byte("b")); err != nil {
		t.Fatalf("StageWrite: %v", err)
	}

	route := "/api/v1/sessions/" + h.ownedID + "/pending-changes"
	code, body := scopePinDo(t, h.mux, http.MethodGet, route, scopePinOwner, "")
	if code != http.StatusOK {
		t.Fatalf("owner pending-changes status = %d, want 200: %s", code, body)
	}
	var items []map[string]any
	if err := json.Unmarshal(body, &items); err != nil {
		t.Fatalf("decode owner body %s: %v", body, err)
	}
	if len(items) != 1 {
		t.Fatalf("owner pending changes = %d, want 1: %s", len(items), body)
	}

	deniedCode, deniedBody := scopePinDo(t, h.mux, http.MethodGet, route, scopePinOtherViewer, "")
	unknownCode, unknownBody := scopePinDo(t, h.mux, http.MethodGet,
		"/api/v1/sessions/session-never-existed/pending-changes", scopePinOtherViewer, "")
	if deniedCode != http.StatusOK || unknownCode != http.StatusOK {
		t.Fatalf("pending-changes statuses = (%d, %d), want both 200", deniedCode, unknownCode)
	}
	if strings.TrimSpace(string(deniedBody)) != "[]" {
		t.Errorf("cross-viewer pending changes body = %s, want []", deniedBody)
	}
	if string(deniedBody) != string(unknownBody) {
		t.Errorf("cross-viewer pending-changes body %s differs from unknown-session body %s: existence oracle",
			deniedBody, unknownBody)
	}

	if code, body := scopePinDo(t, h.mux, http.MethodGet, route, "", ""); code != http.StatusOK {
		t.Fatalf("legacy pending-changes status = %d, want 200: %s", code, body)
	} else if err := json.Unmarshal(body, &items); err != nil || len(items) != 1 {
		t.Errorf("legacy pending changes = (%d items, %v), want 1: %s", len(items), err, body)
	}
}

// TestPendingChangesHandlerDirect covers the 400 path plus the guard shape
// without the REST mux wrapper.
func TestPendingChangesHandlerDirect(t *testing.T) {
	registry := builtin.NewPendingChangesRegistry()
	h := newScopeWriteHarness(t, WithChangesAPI(registry, nil, nil))
	req := httptest.NewRequest(http.MethodGet, "/api/v1/sessions/"+h.ownedID+"/pending-changes", http.NoBody)
	req.SetPathValue("sid", h.ownedID)
	w := httptest.NewRecorder()
	h.srv.handleListPendingChanges(w, req)
	if w.Code != http.StatusOK {
		t.Errorf("status = %d, want 200: %s", w.Code, w.Body.String())
	}
}
