package http

// Delta-C C-03 pin: the session-scoped READ routes added by the
// session-fidelity wave apply the same viewer ownership filter as
// GET /api/v1/sessions/{id}.
//
// Contract pinned here:
//   - /api/v1/sessions/{id}/lineage and /api/v1/sessions/{id}/export answer a
//     cross-viewer request exactly like a missing session (404) and the
//     export handler refuses BEFORE the session.export RPC fires.
//   - /api/v1/usage/session/{id} answers a cross-viewer request with the
//     documented C-D4 zero-totals body, byte-for-byte the same shape an
//     unknown id produces (only the echoed session_id differs), so the route
//     is neither a cost-data leak nor an existence oracle.
//   - The owner and the legacy no-identity caller keep their 200 + real data.
//
// Every refusal assertion is paired with the owner's positive control: a
// filter that silently became a blanket deny would fail these tests.

import (
	"context"
	"encoding/json"
	"log/slog"
	"math"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/auth"
	"github.com/bhodgens/meept/internal/metrics"
	"github.com/bhodgens/meept/internal/services"
	"github.com/bhodgens/meept/internal/session"
	"github.com/bhodgens/meept/internal/task"
)

const (
	scopePinOwner       = "user-a"
	scopePinOtherViewer = "user-b"
	scopePinExportDoc   = `{"schema_version":1,"format":"meept-session-v1","messages":[{"role":"assistant","content":"owner-only"}]}`
)

// scopePinHarness builds a REAL session store + services registry + metrics
// store behind the REST mux, with one session owned by scopePinOwner carrying
// one priced LLM call.
func scopePinHarness(t *testing.T) (mux *http.ServeMux, ownedID string, exportCalls *int) {
	t.Helper()
	quiet := slog.New(slog.DiscardHandler)
	dir := t.TempDir()

	sessStore, err := session.NewSQLiteStore(filepath.Join(dir, "sessions.db"), quiet)
	if err != nil {
		t.Fatalf("session store: %v", err)
	}
	t.Cleanup(func() {
		if cerr := sessStore.Close(); cerr != nil {
			t.Errorf("close session store: %v", cerr)
		}
	})

	owned, err := sessStore.CreateForOwner(context.Background(), session.CreateForOwnerRequest{
		Name:    "scope-pin-owned",
		OwnerID: scopePinOwner,
		Origin:  session.OriginGUI,
	})
	if err != nil {
		t.Fatalf("CreateForOwner: %v", err)
	}

	// One message on the owned session gives the /messages, /tree and
	// /branches pins a real positive control (one message = one tree node =
	// one "main" branch) instead of an empty body that a blanket deny would
	// also produce.
	if err := sessStore.SaveMessages(owned.ID, []session.Message{{
		Role:      "user",
		Content:   "owner-only question",
		EntryType: "message",
		BranchID:  "main",
		Timestamp: time.Now().UTC(),
	}}); err != nil {
		t.Fatalf("SaveMessages: %v", err)
	}

	taskReg, err := task.NewRegistry(filepath.Join(dir, "tasks.db"), nil, quiet)
	if err != nil {
		t.Fatalf("task registry: %v", err)
	}
	t.Cleanup(func() {
		if cerr := taskReg.Close(); cerr != nil {
			t.Errorf("close task registry: %v", cerr)
		}
	})

	reg, err := services.NewRegistry(services.Config{
		TaskRegistry: taskReg,
		SessionStore: sessStore,
	}, quiet)
	if err != nil {
		t.Fatalf("services.NewRegistry: %v", err)
	}

	mStore, err := metrics.NewStore(&metrics.StoreConfig{
		DatabasePath:  filepath.Join(dir, "metrics.db"),
		BatchSize:     1,
		FlushInterval: time.Hour,
	})
	if err != nil {
		t.Fatalf("metrics store: %v", err)
	}
	t.Cleanup(func() {
		if cerr := mStore.Close(); cerr != nil {
			t.Errorf("close metrics store: %v", cerr)
		}
	})
	mStore.RecordLLMCall(metrics.LLMCallRecord{
		Timestamp: time.Now(), Provider: "prov-a", ModelID: "model-a",
		SessionID: owned.ID, TokensSent: 100, TokensRecv: 20,
		CostUSD: 0.5, CostStatus: "estimated", CostSource: "models_json5",
	})

	srv := NewServer(ServerConfig{}, nil, nil, mStore, reg, quiet)
	calls := 0
	exportCalls = &calls
	srv.rpcCall = func(_ context.Context, method string, _ json.RawMessage) (any, error) {
		if method == "session.export" {
			calls++
		}
		return map[string]any{"json": scopePinExportDoc}, nil
	}

	mux = http.NewServeMux()
	srv.setupRESTRoutes(mux)
	return mux, owned.ID, exportCalls
}

// scopePinGET issues a GET carrying userID as the authenticated identity
// ("" = legacy unauthenticated caller, which is unfiltered by design).
func scopePinGET(t *testing.T, mux *http.ServeMux, path, userID string) (int, []byte) {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, http.NoBody)
	if userID != "" {
		id := &auth.Identity{UserID: userID}
		req = req.WithContext(context.WithValue(req.Context(), ctxIdentityKey{}, id)) //nolint:staticcheck // keyed by unexported type per project convention
	}
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	return w.Code, w.Body.Bytes()
}

// TestPinSessionScopeViewer_Lineage pins the lineage ownership filter.
func TestPinSessionScopeViewer_Lineage(t *testing.T) {
	mux, ownedID, _ := scopePinHarness(t)

	if code, body := scopePinGET(t, mux, "/api/v1/sessions/"+ownedID+"/lineage", scopePinOwner); code != http.StatusOK {
		t.Fatalf("owner lineage status = %d, want 200: %s", code, body)
	}
	if code, body := scopePinGET(t, mux, "/api/v1/sessions/"+ownedID+"/lineage", ""); code != http.StatusOK {
		t.Fatalf("legacy (no identity) lineage status = %d, want 200: %s", code, body)
	}

	code, body := scopePinGET(t, mux, "/api/v1/sessions/"+ownedID+"/lineage", scopePinOtherViewer)
	if code != http.StatusNotFound {
		t.Fatalf("cross-viewer lineage status = %d, want 404: %s", code, body)
	}
	if string(body) != "" && containsSessionPayload(body) {
		t.Errorf("cross-viewer lineage body leaks session data: %s", body)
	}
}

// TestPinSessionScopeViewer_Export pins the export ownership filter AND that
// the refusal happens before the session.export RPC (no document produced).
func TestPinSessionScopeViewer_Export(t *testing.T) {
	mux, ownedID, exportCalls := scopePinHarness(t)

	code, body := scopePinGET(t, mux, "/api/v1/sessions/"+ownedID+"/export", scopePinOwner)
	if code != http.StatusOK {
		t.Fatalf("owner export status = %d, want 200: %s", code, body)
	}
	if string(body) != scopePinExportDoc {
		t.Fatalf("owner export body = %s, want the export document", body)
	}
	if *exportCalls != 1 {
		t.Fatalf("owner export RPC calls = %d, want 1", *exportCalls)
	}

	code, body = scopePinGET(t, mux, "/api/v1/sessions/"+ownedID+"/export", scopePinOtherViewer)
	if code != http.StatusNotFound {
		t.Fatalf("cross-viewer export status = %d, want 404: %s", code, body)
	}
	if *exportCalls != 1 {
		t.Errorf("cross-viewer export reached session.export (calls = %d, want 1)", *exportCalls)
	}
	if containsSessionPayload(body) {
		t.Errorf("cross-viewer export body leaks the document: %s", body)
	}

	if code, body := scopePinGET(t, mux, "/api/v1/sessions/"+ownedID+"/export", ""); code != http.StatusOK {
		t.Fatalf("legacy (no identity) export status = %d, want 200: %s", code, body)
	}
}

// TestPinSessionScopeViewer_Usage pins the usage ownership filter: the owner
// reads the priced rows, a cross-viewer reads the SAME body an unknown id
// produces (zero totals, empty by_model) apart from the echoed id.
func TestPinSessionScopeViewer_Usage(t *testing.T) {
	mux, ownedID, _ := scopePinHarness(t)

	code, body := scopePinGET(t, mux, "/api/v1/usage/session/"+ownedID+"?days=30", scopePinOwner)
	if code != http.StatusOK {
		t.Fatalf("owner usage status = %d, want 200: %s", code, body)
	}
	owner := decodeUsagePin(t, body)
	if owner.Totals.Calls != 1 || math.Abs(owner.Totals.CostUSD-0.5) > 1e-9 || len(owner.ByModel) != 1 {
		t.Errorf("owner usage = %+v, want calls=1 cost=0.5 and one by_model row", owner)
	}

	deniedCode, deniedBody := scopePinGET(t, mux, "/api/v1/usage/session/"+ownedID+"?days=30", scopePinOtherViewer)
	unknownCode, unknownBody := scopePinGET(t, mux, "/api/v1/usage/session/session-never-existed?days=30", scopePinOtherViewer)
	if deniedCode != http.StatusOK || unknownCode != http.StatusOK {
		t.Fatalf("usage statuses = (%d, %d), want both 200", deniedCode, unknownCode)
	}
	denied := decodeUsagePin(t, deniedBody)
	unknown := decodeUsagePin(t, unknownBody)
	if denied.Totals.Calls != 0 || denied.Totals.CostUSD != 0 ||
		denied.Totals.InputTokens != 0 || denied.Totals.OutputTokens != 0 {
		t.Errorf("cross-viewer usage totals = %+v, want all zero", denied.Totals)
	}
	if len(denied.ByModel) != 0 {
		t.Errorf("cross-viewer usage by_model = %+v, want empty", denied.ByModel)
	}
	if len(unknown.ByModel) != 0 {
		t.Errorf("unknown-session usage by_model = %+v, want empty", unknown.ByModel)
	}
	if denied.Totals != unknown.Totals {
		t.Errorf("cross-viewer totals %+v differ from unknown-session totals %+v: existence oracle",
			denied.Totals, unknown.Totals)
	}
	if denied.SessionID != ownedID || unknown.SessionID != "session-never-existed" {
		t.Errorf("usage session_id echo = (%q, %q), want the request id on each", denied.SessionID, unknown.SessionID)
	}

	if code, body := scopePinGET(t, mux, "/api/v1/usage/session/"+ownedID+"?days=30", ""); code != http.StatusOK ||
		decodeUsagePin(t, body).Totals.Calls != 1 {
		t.Fatalf("legacy (no identity) usage status = %d, want 200 with the owner's rows: %s", code, body)
	}
}

type usagePinResponse struct {
	SessionID string          `json:"session_id"`
	Totals    usagePinTotals  `json:"totals"`
	ByModel   []usagePinModel `json:"by_model"`
}

type usagePinTotals struct {
	Calls           int64   `json:"calls"`
	InputTokens     int64   `json:"input_tokens"`
	OutputTokens    int64   `json:"output_tokens"`
	CachedTokens    int64   `json:"cached_tokens"`
	ReasoningTokens int64   `json:"reasoning_tokens"`
	CostUSD         float64 `json:"cost_usd"`
	Estimated       float64 `json:"estimated"`
	ProviderReport  float64 `json:"provider_reported"`
	Unpriced        float64 `json:"unpriced"`
}

type usagePinModel struct {
	ModelID string  `json:"model_id"`
	Calls   int64   `json:"calls"`
	CostUSD float64 `json:"cost_usd"`
}

func decodeUsagePin(t *testing.T, body []byte) usagePinResponse {
	t.Helper()
	var resp usagePinResponse
	if err := json.Unmarshal(body, &resp); err != nil {
		t.Fatalf("decode usage body %s: %v", body, err)
	}
	return resp
}

// containsSessionPayload reports whether an error body carries anything but
// the plain not-found message (a refused request must not echo store data).
func containsSessionPayload(body []byte) bool {
	var m map[string]any
	if err := json.Unmarshal(body, &m); err != nil {
		return false
	}
	for k := range m {
		switch k {
		case "error", "message", "status":
			continue
		default:
			return true
		}
	}
	return false
}
