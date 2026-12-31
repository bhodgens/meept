package http

// G-05 pin: per-id collection routes enforce the same owner scoping that
// list/create enforce. Cross-owner GET/PATCH/DELETE/members answer 404
// "collection not found" — byte-identical to an unknown id — and never read
// or mutate the owner's collection. Legacy (no identity) callers stay
// unfiltered; an authenticated principal with an empty UserID cannot fall
// back to "all owners".

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bhodgens/meept/internal/auth"
	"github.com/bhodgens/meept/internal/services"
	"github.com/bhodgens/meept/internal/session"
)

func newCollectionsHTTPHarness(t *testing.T) (*http.ServeMux, *session.SQLiteStore, string) {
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

	col, err := store.CreateCollection(context.Background(), session.CollectionCreateParams{
		OwnerID:   scopePinOwner,
		Name:      "owner-collection",
		MemberIDs: []string{"sess-1"},
	})
	if err != nil {
		t.Fatalf("CreateCollection: %v", err)
	}

	reg, err := services.NewRegistry(services.Config{SessionStore: store}, quiet)
	if err != nil {
		t.Fatalf("services.NewRegistry: %v", err)
	}
	srv := NewServer(ServerConfig{}, nil, nil, nil, reg, quiet)
	mux := http.NewServeMux()
	srv.setupRESTRoutes(mux)
	return mux, store, col.ID
}

func TestCollectionsPerIDOwnerEnforcement(t *testing.T) {
	mux, store, collID := newCollectionsHTTPHarness(t)

	// GET /{id}: cross-owner 404 identical to unknown id; owner + legacy 200.
	route := "/api/v1/session-collections/" + collID
	deniedCode, deniedBody := scopePinDo(t, mux, http.MethodGet, route, scopePinOtherViewer, "")
	unknownCode, unknownBody := scopePinDo(t, mux, http.MethodGet,
		"/api/v1/session-collections/coll-never-existed", scopePinOtherViewer, "")
	if deniedCode != http.StatusNotFound || unknownCode != http.StatusNotFound {
		t.Fatalf("GET statuses = (%d, %d), want both 404; denied=%s unknown=%s",
			deniedCode, unknownCode, deniedBody, unknownBody)
	}
	if string(deniedBody) != string(unknownBody) {
		t.Errorf("cross-owner GET body %s differs from unknown-id body %s: existence oracle",
			deniedBody, unknownBody)
	}
	if got := decodeScopePinMap(t, deniedBody)["error"]; got != session.ErrCollectionNotFound.Error() {
		t.Errorf("cross-owner GET error = %v, want %q", got, session.ErrCollectionNotFound.Error())
	}
	if code, body := scopePinDo(t, mux, http.MethodGet, route, scopePinOwner, ""); code != http.StatusOK {
		t.Errorf("owner GET status = %d, want 200: %s", code, body)
	}
	if code, body := scopePinDo(t, mux, http.MethodGet, route, "", ""); code != http.StatusOK {
		t.Errorf("legacy GET status = %d, want 200: %s", code, body)
	}

	// PATCH: cross-owner refused and rename does not land.
	deniedCode, deniedBody = scopePinDo(t, mux, http.MethodPatch, route, scopePinOtherViewer, `{"name":"hijacked"}`)
	if deniedCode != http.StatusNotFound {
		t.Fatalf("cross-owner PATCH status = %d, want 404: %s", deniedCode, deniedBody)
	}
	code, body := scopePinDo(t, mux, http.MethodGet, route, scopePinOwner, "")
	if code != http.StatusOK || !strings.Contains(string(body), "owner-collection") {
		t.Errorf("owner collection changed by refused PATCH: %s", body)
	}
	if code, body := scopePinDo(t, mux, http.MethodPatch, route, scopePinOwner, `{"name":"renamed"}`); code != http.StatusOK {
		t.Errorf("owner PATCH status = %d, want 200: %s", code, body)
	}

	// Members add/remove: cross-owner refused, owner succeeds.
	deniedCode, deniedBody = scopePinDo(t, mux, http.MethodPost, route+"/members", scopePinOtherViewer,
		`{"session_id":"sess-evil"}`)
	if deniedCode != http.StatusNotFound {
		t.Fatalf("cross-owner add-member status = %d, want 404: %s", deniedCode, deniedBody)
	}
	deniedCode, deniedBody = scopePinDo(t, mux, http.MethodDelete, route+"/members/sess-1", scopePinOtherViewer, "")
	if deniedCode != http.StatusNotFound {
		t.Fatalf("cross-owner remove-member status = %d, want 404: %s", deniedCode, deniedBody)
	}
	col, err := store.GetCollection(context.Background(), collID)
	if err != nil {
		t.Fatalf("GetCollection: %v", err)
	}
	if len(col.MemberIDs) != 1 || col.MemberIDs[0] != "sess-1" {
		t.Errorf("refused member ops mutated collection: %v", col.MemberIDs)
	}
	if code, body := scopePinDo(t, mux, http.MethodPost, route+"/members", scopePinOwner,
		`{"session_id":"sess-2"}`); code != http.StatusOK {
		t.Errorf("owner add-member status = %d, want 200: %s", code, body)
	}
	if code, body := scopePinDo(t, mux, http.MethodDelete, route+"/members/sess-2", scopePinOwner, ""); code != http.StatusOK {
		t.Errorf("owner remove-member status = %d, want 200: %s", code, body)
	}

	// DELETE: cross-owner refused, collection still exists.
	deniedCode, deniedBody = scopePinDo(t, mux, http.MethodDelete, route, scopePinOtherViewer, "")
	if deniedCode != http.StatusNotFound {
		t.Fatalf("cross-owner DELETE status = %d, want 404: %s", deniedCode, deniedBody)
	}
	if _, err := store.GetCollection(context.Background(), collID); err != nil {
		t.Errorf("refused cross-owner DELETE removed the collection: %v", err)
	}
	if code, body := scopePinDo(t, mux, http.MethodDelete, route, scopePinOwner, ""); code != http.StatusOK {
		t.Errorf("owner DELETE status = %d, want 200: %s", code, body)
	}
}

func TestCollectionsListEmptyUserIDIdentityDoesNotWiden(t *testing.T) {
	mux, _, _ := newCollectionsHTTPHarness(t)

	// Authenticated principal with an empty UserID must not see every owner's
	// collections (ListCollections("") means all owners).
	req := httptest.NewRequest(http.MethodGet, "/api/v1/session-collections", http.NoBody)
	req = req.WithContext(context.WithValue(req.Context(), ctxIdentityKey{}, &auth.Identity{UserID: ""})) //nolint:staticcheck // keyed by unexported type per project convention
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", w.Code, w.Body.String())
	}
	var body struct {
		Collections []map[string]any `json:"collections"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v; body: %s", err, w.Body.String())
	}
	if len(body.Collections) != 0 {
		t.Errorf("empty-user identity listed %d collections, want 0 (must not widen to all owners)",
			len(body.Collections))
	}
}

// TestCollectionsEmptyUserIDIdentityFailsClosed pins R3-04: an authenticated
// principal with an empty UserID cannot create a collection (it would mint an
// owner_id "" row its own list hides while every other authenticated caller
// could read it) and cannot read existing unowned collections either. The
// legacy no-identity caller keeps its unfiltered behavior.
func TestCollectionsEmptyUserIDIdentityFailsClosed(t *testing.T) {
	mux, store, collID := newCollectionsHTTPHarness(t)
	emptyUser := func(method, path, body string) (int, string) {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req = req.WithContext(context.WithValue(req.Context(), ctxIdentityKey{}, &auth.Identity{UserID: ""})) //nolint:staticcheck // keyed by unexported type per project convention
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		return w.Code, w.Body.String()
	}

	before, err := store.ListCollections(context.Background(), "")
	if err != nil {
		t.Fatalf("ListCollections: %v", err)
	}
	code, body := emptyUser(http.MethodPost, "/api/v1/session-collections", `{"name":"ghost","owner_id":"user-a"}`)
	if code != http.StatusForbidden {
		t.Fatalf("empty-user create status = %d, want 403: %s", code, body)
	}
	after, err := store.ListCollections(context.Background(), "")
	if err != nil {
		t.Fatalf("ListCollections after refused create: %v", err)
	}
	if len(after) != len(before) {
		t.Errorf("empty-user create persisted a collection (%d -> %d)", len(before), len(after))
	}

	// An unowned (owner_id "") legacy collection is still readable by an
	// authenticated principal WITH a user id, but not by an empty-user one.
	unowned, err := store.CreateCollection(context.Background(), session.CollectionCreateParams{Name: "legacy-unowned"})
	if err != nil {
		t.Fatalf("CreateCollection(unowned): %v", err)
	}
	route := "/api/v1/session-collections/" + unowned.ID
	if code, body := emptyUser(http.MethodGet, route, ""); code != http.StatusNotFound {
		t.Errorf("empty-user GET unowned collection status = %d, want 404: %s", code, body)
	}
	if code, body := scopePinDo(t, mux, http.MethodGet, route, scopePinOtherViewer, ""); code != http.StatusOK {
		t.Errorf("authenticated non-empty user GET unowned collection status = %d, want 200: %s", code, body)
	}
	if code, body := scopePinDo(t, mux, http.MethodGet, route, "", ""); code != http.StatusOK {
		t.Errorf("legacy GET unowned collection status = %d, want 200: %s", code, body)
	}
	_ = collID
}
