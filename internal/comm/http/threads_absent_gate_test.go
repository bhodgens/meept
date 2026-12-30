package http

// Test gate 03-threads-backend-removal/00T (C6: thread subsystem removal).
//
// RED intent: the real REST mux registered by setupRESTRoutes still wires the
// /api/v1/sessions/{id}/threads endpoints, so every thread route answers with
// a real handler status (200/201/204). After removal no route matches and the
// mux replies 404.
//
// Uses the real mux (NewServer + setupRESTRoutes) so the 404 is produced by
// route removal, never by a nil-service 503 or a domain 404.

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bhodgens/meept/internal/services"
	"github.com/bhodgens/meept/internal/session"
)

func sfThreadsHTTPMux(t *testing.T) (*session.SQLiteStore, *http.ServeMux) {
	t.Helper()
	quiet := slog.New(slog.DiscardHandler)
	dir := t.TempDir()

	sessStore, err := session.NewSQLiteStore(filepath.Join(dir, "sessions.db"), quiet)
	if err != nil {
		t.Fatalf("sfThreads: session store: %v", err)
	}
	t.Cleanup(func() {
		if cerr := sessStore.Close(); cerr != nil {
			t.Errorf("sfThreads: close session store: %v", cerr)
		}
	})

	reg, err := services.NewRegistry(services.Config{
		SessionStore: sessStore,
	}, quiet)
	if err != nil {
		t.Fatalf("sfThreads: services.NewRegistry: %v", err)
	}
	srv := NewServer(ServerConfig{}, nil, nil, nil, reg, quiet)
	mux := http.NewServeMux()
	srv.setupRESTRoutes(mux)
	return sessStore, mux
}

// TestThreadRoutes404 asserts the thread REST endpoints are gone: the real
// mux must answer 404 for every removed route.
func TestThreadRoutes404(t *testing.T) {
	store, mux := sfThreadsHTTPMux(t)
	sess, err := store.Create("threads-http-gate")
	if err != nil {
		t.Fatalf("create seed session: %v", err)
	}

	do := func(method, path, body string) *httptest.ResponseRecorder {
		var reader *strings.Reader
		if body == "" {
			body = "{}"
		}
		reader = strings.NewReader(body)
		req := httptest.NewRequest(method, path, reader)
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		return w
	}

	// Seed a thread through the (to-be-removed) POST route so the GET/PUT/
	// DELETE routes carrying a real thread id answer 200/204 pre-removal
	// instead of a domain 404.
	threadID := "thread-gate"
	seedW := do(http.MethodPost, "/api/v1/sessions/"+sess.ID+"/threads", `{"topic_label":"gate"}`)
	if seedW.Code == http.StatusCreated {
		var created struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(seedW.Body.Bytes(), &created); err == nil && created.ID != "" {
			threadID = created.ID
		}
	}
	if setW := do(http.MethodPut, "/api/v1/sessions/"+sess.ID+"/threads/active",
		`{"thread_id":"`+threadID+`"}`); setW.Code != http.StatusOK && setW.Code != http.StatusNotFound {
		t.Logf("seed PUT /threads/active: status = %d (body %q)", setW.Code, setW.Body.String())
	}

	cases := []struct {
		method string
		path   string
		body   string
	}{
		{http.MethodGet, "/api/v1/sessions/" + sess.ID + "/threads", ""},
		{http.MethodPost, "/api/v1/sessions/" + sess.ID + "/threads", `{"topic_label":"gate2"}`},
		{http.MethodGet, "/api/v1/sessions/" + sess.ID + "/threads/active", ""},
		{http.MethodPut, "/api/v1/sessions/" + sess.ID + "/threads/active", `{"thread_id":"` + threadID + `"}`},
		{http.MethodGet, "/api/v1/sessions/" + sess.ID + "/threads/" + threadID, ""},
		{http.MethodDelete, "/api/v1/sessions/" + sess.ID + "/threads/" + threadID, ""},
	}

	for _, tc := range cases {
		w := do(tc.method, tc.path, tc.body)
		if w.Code != http.StatusNotFound {
			t.Errorf("%s %s: status = %d (body %q), want 404 after thread route removal",
				tc.method, tc.path, w.Code, w.Body.String())
		}
	}
}
