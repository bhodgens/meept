package http

// R3-02 pin: the G-01 reader siblings GET /api/v1/sessions/{id}/plans,
// /state and /budget take the same viewer ownership filter as GET/PATCH/
// DELETE /api/v1/sessions/{id}.
//
// Contract pinned here, per route:
//   - A cross-viewer request answers the route's OWN missing-session shape,
//     byte-identical to an unknown id (empty {"plans":[]} for /plans, the
//     getter's 404 for /state and /budget) — no existence oracle.
//   - The refused request never invokes the state/budget getters and never
//     returns another owner's data.
//   - The owner and the legacy no-identity caller keep the positive path.

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bhodgens/meept/internal/agent"
	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/plan"
	"github.com/bhodgens/meept/internal/services"
	"github.com/bhodgens/meept/internal/session"
)

func TestPinSessionScopeViewer_ReaderSiblingsStateAndBudget(t *testing.T) {
	h := newScopeWriteHarness(t)
	stateCalls, budgetCalls := 0, 0
	h.srv.AgentStateGetter = func(sessionID string) (agent.AgentStateSnapshot, error) {
		stateCalls++
		if sessionID == h.ownedID {
			return agent.AgentStateSnapshot{ConversationID: h.ownedID}, nil
		}
		return agent.AgentStateSnapshot{}, fmt.Errorf("no agent loop for session %q", sessionID)
	}
	h.srv.HierarchicalBudgetGetter = func(sessionID string) (*agent.BudgetStatus, error) {
		budgetCalls++
		if sessionID == h.ownedID {
			return &agent.BudgetStatus{}, nil
		}
		return nil, fmt.Errorf("no agent loop for session %q", sessionID)
	}

	cases := []struct {
		name   string
		suffix string
		calls  func() int
	}{
		{"state", "/state", func() int { return stateCalls }},
		{"budget", "/budget", func() int { return budgetCalls }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			route := "/api/v1/sessions/" + h.ownedID + tc.suffix
			unknown := "/api/v1/sessions/session-never-existed" + tc.suffix

			if code, body := scopePinDo(t, h.mux, http.MethodGet, route, scopePinOwner, ""); code != http.StatusOK {
				t.Fatalf("owner %s status = %d, want 200: %s", tc.name, code, body)
			}
			if code, body := scopePinDo(t, h.mux, http.MethodGet, route, "", ""); code != http.StatusOK {
				t.Fatalf("legacy %s status = %d, want 200: %s", tc.name, code, body)
			}

			before := tc.calls()
			deniedCode, deniedBody := scopePinDo(t, h.mux, http.MethodGet, route, scopePinOtherViewer, "")
			after := tc.calls()
			if after != before {
				t.Errorf("cross-viewer %s invoked the getter (%d -> %d calls)", tc.name, before, after)
			}
			unknownCode, unknownBody := scopePinDo(t, h.mux, http.MethodGet, unknown, scopePinOtherViewer, "")
			if deniedCode != http.StatusNotFound || unknownCode != http.StatusNotFound {
				t.Fatalf("%s statuses = (%d, %d), want both 404; denied=%s unknown=%s",
					tc.name, deniedCode, unknownCode, deniedBody, unknownBody)
			}
			if normalizedScopeBody(deniedBody, h.ownedID) != normalizedScopeBody(unknownBody, "session-never-existed") {
				t.Errorf("cross-viewer %s body %s differs from unknown-id body %s: existence oracle",
					tc.name, deniedBody, unknownBody)
			}
			if string(deniedBody) == "" {
				t.Errorf("cross-viewer %s refusal body is empty, want the getter's missing-session shape", tc.name)
			}
		})
	}
}

func newScopeReaderPlansHarness(t *testing.T) (mux *http.ServeMux, ownedID, planID string) {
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
		Name:    "plans-pin-owned",
		OwnerID: scopePinOwner,
		Origin:  session.OriginGUI,
	})
	if err != nil {
		t.Fatalf("CreateForOwner: %v", err)
	}

	planStore, err := plan.NewSQLiteStore(filepath.Join(dir, "plans.db"), quiet)
	if err != nil {
		t.Fatalf("plan store: %v", err)
	}
	t.Cleanup(func() {
		if cerr := planStore.Close(); cerr != nil {
			t.Errorf("close plan store: %v", cerr)
		}
	})
	p := plan.NewPlan("owner plan", "visible only to its owner", "project-x", filepath.Join(dir, "plan.md"), owned.ID)
	if err := planStore.CreatePlan(context.Background(), p); err != nil {
		t.Fatalf("CreatePlan: %v", err)
	}
	if err := planStore.LinkSession(context.Background(), p.ID, owned.ID); err != nil {
		t.Fatalf("LinkSession: %v", err)
	}
	mgr := plan.NewPlanManager(planStore, nil, config.PlansConfig{}, nil, quiet)

	reg, err := services.NewRegistry(services.Config{
		SessionStore: sessStore,
		PlanStore:    planStore,
		PlanManager:  mgr,
	}, quiet)
	if err != nil {
		t.Fatalf("services.NewRegistry: %v", err)
	}
	srv := NewServer(ServerConfig{}, nil, nil, nil, reg, quiet)
	mux = http.NewServeMux()
	srv.setupRESTRoutes(mux)
	return mux, owned.ID, p.ID
}

func TestPinSessionScopeViewer_ReaderSiblingPlans(t *testing.T) {
	mux, ownedID, planID := newScopeReaderPlansHarness(t)
	route := "/api/v1/sessions/" + ownedID + "/plans"
	unknown := "/api/v1/sessions/session-never-existed/plans"

	code, body := scopePinDo(t, mux, http.MethodGet, route, scopePinOwner, "")
	if code != http.StatusOK {
		t.Fatalf("owner plans status = %d, want 200: %s", code, body)
	}
	if string(body) == "" || !strings.Contains(string(body), planID) {
		t.Errorf("owner plans body = %s, want plan %s", body, planID)
	}
	if code, body := scopePinDo(t, mux, http.MethodGet, route, "", ""); code != http.StatusOK || !strings.Contains(string(body), planID) {
		t.Errorf("legacy plans status = %d, want 200 with plan %s: %s", code, planID, body)
	}

	deniedCode, deniedBody := scopePinDo(t, mux, http.MethodGet, route, scopePinOtherViewer, "")
	unknownCode, unknownBody := scopePinDo(t, mux, http.MethodGet, unknown, scopePinOtherViewer, "")
	if deniedCode != http.StatusOK || unknownCode != http.StatusOK {
		t.Fatalf("plans statuses = (%d, %d), want both 200", deniedCode, unknownCode)
	}
	if string(deniedBody) != string(unknownBody) {
		t.Errorf("cross-viewer plans body %s differs from unknown-session body %s: existence oracle",
			deniedBody, unknownBody)
	}
	var envelope struct {
		Plans []json.RawMessage `json:"plans"`
	}
	if err := json.Unmarshal(deniedBody, &envelope); err != nil {
		t.Fatalf("decode cross-viewer plans body %s: %v", deniedBody, err)
	}
	if len(envelope.Plans) != 0 {
		t.Errorf("cross-viewer plans = %d, want 0 (leaked owner plan)", len(envelope.Plans))
	}
}
