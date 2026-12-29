package http

// Delta-C C-03 follow-up pin: the PRE-EXISTING session-id read routes take
// the same viewer ownership filter as GET /api/v1/sessions/{id} and the
// session-fidelity reads pinned in session_scope_viewer_pin_test.go.
//
// Contract pinned here, per route:
//   - /api/v1/sessions/{id}/messages, /tree and /branches answer a
//     cross-viewer request with the route's OWN missing-session body — a 200
//     carrying the empty envelope — byte-identical to what an unknown id
//     returns, so the route is neither a data leak nor an existence oracle.
//   - PATCH /api/v1/sessions/{id} (archive / rename) answers a cross-viewer
//     request with the wrapped-ErrNotFound 404, byte-identical to the
//     missing-session body, and never mutates the row.
//   - The owner and the legacy no-identity caller keep their 200 + real data
//     (one message / one tree node / one branch / the archived flag).
//
// Every refusal assertion is paired with the owner's positive control: a
// filter that silently became a blanket deny would fail these tests.

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/bhodgens/meept/internal/auth"
)

// scopePinDo issues one request carrying userID as the authenticated identity
// ("" = legacy unauthenticated caller) and returns status + raw body.
func scopePinDo(t *testing.T, mux *http.ServeMux, method, path, userID, body string) (int, []byte) {
	t.Helper()
	var reader *strings.Reader
	if body == "" {
		reader = strings.NewReader("")
	} else {
		reader = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, reader)
	if userID != "" {
		id := &auth.Identity{UserID: userID}
		req = req.WithContext(context.WithValue(req.Context(), ctxIdentityKey{}, id)) //nolint:staticcheck // keyed by unexported type per project convention
	}
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	return w.Code, w.Body.Bytes()
}

func decodeScopePinMap(t *testing.T, body []byte) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(body, &m); err != nil {
		t.Fatalf("decode body %s: %v", body, err)
	}
	return m
}

// TestPinSessionScopeViewer_Messages pins the /messages ownership filter.
func TestPinSessionScopeViewer_Messages(t *testing.T) {
	mux, ownedID, _ := scopePinHarness(t)
	route := "/api/v1/sessions/" + ownedID + "/messages"

	code, body := scopePinDo(t, mux, http.MethodGet, route, scopePinOwner, "")
	if code != http.StatusOK {
		t.Fatalf("owner messages status = %d, want 200: %s", code, body)
	}
	m := decodeScopePinMap(t, body)
	if rows, _ := m["messages"].([]any); len(rows) != 1 {
		t.Fatalf("owner messages = %v, want the seeded row: %s", m["messages"], body)
	}
	if total, _ := m["total"].(float64); total != 1 {
		t.Errorf("owner messages total = %v, want 1", m["total"])
	}

	deniedCode, deniedBody := scopePinDo(t, mux, http.MethodGet, route, scopePinOtherViewer, "")
	unknownCode, unknownBody := scopePinDo(t, mux, http.MethodGet,
		"/api/v1/sessions/session-never-existed/messages", scopePinOtherViewer, "")
	if deniedCode != http.StatusOK || unknownCode != http.StatusOK {
		t.Fatalf("messages statuses = (%d, %d), want both 200", deniedCode, unknownCode)
	}
	if string(deniedBody) != string(unknownBody) {
		t.Errorf("cross-viewer messages body %s differs from unknown-session body %s: existence oracle",
			deniedBody, unknownBody)
	}
	if strings.Contains(string(deniedBody), "owner-only question") {
		t.Errorf("cross-viewer messages body leaks the row: %s", deniedBody)
	}
	if rows, _ := decodeScopePinMap(t, deniedBody)["messages"].([]any); len(rows) != 0 {
		t.Errorf("cross-viewer messages rows = %d, want 0", len(rows))
	}

	legacyCode, legacyBody := scopePinDo(t, mux, http.MethodGet, route, "", "")
	if legacyCode != http.StatusOK {
		t.Fatalf("legacy messages status = %d, want 200: %s", legacyCode, legacyBody)
	}
	if rows, _ := decodeScopePinMap(t, legacyBody)["messages"].([]any); len(rows) != 1 {
		t.Fatalf("legacy messages rows = %d, want 1 (unfiltered by design)", len(rows))
	}
}

// TestPinSessionScopeViewer_Tree pins the /tree ownership filter.
func TestPinSessionScopeViewer_Tree(t *testing.T) {
	mux, ownedID, _ := scopePinHarness(t)
	route := "/api/v1/sessions/" + ownedID + "/tree"

	code, body := scopePinDo(t, mux, http.MethodGet, route, scopePinOwner, "")
	if code != http.StatusOK {
		t.Fatalf("owner tree status = %d, want 200: %s", code, body)
	}
	if nodes, _ := decodeScopePinMap(t, body)["nodes"].([]any); len(nodes) != 1 {
		t.Fatalf("owner tree nodes = %v, want the seeded node: %s", decodeScopePinMap(t, body)["nodes"], body)
	}

	deniedCode, deniedBody := scopePinDo(t, mux, http.MethodGet, route, scopePinOtherViewer, "")
	unknownCode, unknownBody := scopePinDo(t, mux, http.MethodGet,
		"/api/v1/sessions/session-never-existed/tree", scopePinOtherViewer, "")
	if deniedCode != http.StatusOK || unknownCode != http.StatusOK {
		t.Fatalf("tree statuses = (%d, %d), want both 200", deniedCode, unknownCode)
	}
	if string(deniedBody) != string(unknownBody) {
		t.Errorf("cross-viewer tree body %s differs from unknown-session body %s: existence oracle",
			deniedBody, unknownBody)
	}
	if strings.Contains(string(deniedBody), "owner-only question") {
		t.Errorf("cross-viewer tree body leaks the row: %s", deniedBody)
	}

	if code, body := scopePinDo(t, mux, http.MethodGet, route, "", ""); code != http.StatusOK ||
		len(decodeScopePinMap(t, body)["nodes"].([]any)) != 1 {
		t.Fatalf("legacy tree status = %d, want 200 with the node: %s", code, body)
	}
}

// TestPinSessionScopeViewer_Branches pins the /branches ownership filter.
func TestPinSessionScopeViewer_Branches(t *testing.T) {
	mux, ownedID, _ := scopePinHarness(t)
	route := "/api/v1/sessions/" + ownedID + "/branches"

	code, body := scopePinDo(t, mux, http.MethodGet, route, scopePinOwner, "")
	if code != http.StatusOK {
		t.Fatalf("owner branches status = %d, want 200: %s", code, body)
	}
	if branches, _ := decodeScopePinMap(t, body)["branches"].([]any); len(branches) != 1 {
		t.Fatalf("owner branches = %v, want the seeded \"main\" branch: %s",
			decodeScopePinMap(t, body)["branches"], body)
	}

	deniedCode, deniedBody := scopePinDo(t, mux, http.MethodGet, route, scopePinOtherViewer, "")
	unknownCode, unknownBody := scopePinDo(t, mux, http.MethodGet,
		"/api/v1/sessions/session-never-existed/branches", scopePinOtherViewer, "")
	if deniedCode != http.StatusOK || unknownCode != http.StatusOK {
		t.Fatalf("branches statuses = (%d, %d), want both 200", deniedCode, unknownCode)
	}
	if string(deniedBody) != string(unknownBody) {
		t.Errorf("cross-viewer branches body %s differs from unknown-session body %s: existence oracle",
			deniedBody, unknownBody)
	}

	if code, body := scopePinDo(t, mux, http.MethodGet, route, "", ""); code != http.StatusOK ||
		len(decodeScopePinMap(t, body)["branches"].([]any)) != 1 {
		t.Fatalf("legacy branches status = %d, want 200 with the branch: %s", code, body)
	}
}

// TestPinSessionScopeViewer_Archive pins the PATCH /sessions/{id} ownership
// filter: cross-viewer and missing-session answers are ONE body, and the
// refused request never mutates the owner's row.
func TestPinSessionScopeViewer_Archive(t *testing.T) {
	mux, ownedID, _ := scopePinHarness(t)
	route := "/api/v1/sessions/" + ownedID
	body := `{"archived":true}`

	// Positive control: the owner's rename lane still works (a description
	// change answers 200 with the updated row).
	code, respBody := scopePinDo(t, mux, http.MethodPatch, route, scopePinOwner, `{"description":"owner rename"}`)
	if code != http.StatusOK {
		t.Fatalf("owner PATCH status = %d, want 200: %s", code, respBody)
	}
	if !strings.Contains(string(respBody), "owner rename") {
		t.Fatalf("owner PATCH body = %s, want the updated session", respBody)
	}

	deniedCode, deniedBody := scopePinDo(t, mux, http.MethodPatch, route, scopePinOtherViewer, body)
	unknownCode, unknownBody := scopePinDo(t, mux, http.MethodPatch,
		"/api/v1/sessions/session-never-existed", scopePinOtherViewer, body)
	if deniedCode != http.StatusNotFound || unknownCode != http.StatusNotFound {
		t.Fatalf("PATCH statuses = (%d, %d), want both 404", deniedCode, unknownCode)
	}
	if string(deniedBody) != string(unknownBody) {
		t.Errorf("cross-viewer PATCH body %s differs from missing-session body %s: existence oracle",
			deniedBody, unknownBody)
	}

	// The refusal must not have archived anything: the owner still reads the
	// session with its rename intact.
	getCode, getBody := scopePinDo(t, mux, http.MethodGet, route, scopePinOwner, "")
	if getCode != http.StatusOK {
		t.Fatalf("owner GET after refused PATCH = %d, want 200: %s", getCode, getBody)
	}
	if !strings.Contains(string(getBody), "owner rename") {
		t.Errorf("owner GET after refused PATCH lost the rename: %s", getBody)
	}
	if strings.Contains(string(getBody), `"archived":true`) {
		t.Errorf("refused cross-viewer PATCH archived the owner's session: %s", getBody)
	}

	if code, body := scopePinDo(t, mux, http.MethodPatch, route, "", `{"archived":true}`); code != http.StatusNoContent {
		t.Fatalf("legacy PATCH status = %d, want 204 (unfiltered by design): %s", code, body)
	}
}
