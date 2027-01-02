package rpc

import (
	"context"
	"encoding/json"
	"log/slog"
	"path/filepath"
	"reflect"
	"sort"
	"testing"
	"time"
)

// pinKeys marshals v and returns the sorted top-level JSON object keys.
// Typed-seam pin tests assert WIRE keys, never Go types.
func pinKeys(t *testing.T, v any) []string {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal response: %v", err)
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil {
		t.Fatalf("response is not a JSON object: %v (%s)", err, raw)
	}
	return sortedMapKeys(obj)
}

// sortedMapKeys returns the keys of m in sorted order.
func sortedMapKeys(m map[string]json.RawMessage) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// TestTypedPin_Epistemic pins the wire key set of every memory.* epistemic RPC
// response against the rpc.epistemic strict-seam conversion (leaf 01/02). A
// response struct that drops, renames, or adds a key fails here.
func TestTypedPin_Epistemic(t *testing.T) {
	h := newPurgeTestHandler(t)
	srv := New(&Config{SocketPath: filepath.Join(t.TempDir(), "pin.sock")}, nil, slog.Default())
	h.RegisterEpistemicHandlers(srv)
	ctx := context.Background()

	call := func(t *testing.T, method string, params json.RawMessage) any {
		t.Helper()
		res, err := srv.CallMethod(ctx, method, params)
		if err != nil {
			t.Fatalf("%s: %v", method, err)
		}
		return res
	}
	idOf := func(t *testing.T, res any) string {
		t.Helper()
		raw, err := json.Marshal(res)
		if err != nil {
			t.Fatalf("marshal response: %v", err)
		}
		var out struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(raw, &out); err != nil || out.ID == "" {
			t.Fatalf("response has no id: %s (err=%v)", raw, err)
		}
		return out.ID
	}

	claim1 := idOf(t, call(t, "memory.retainClaim", mustMarshal(t, map[string]any{"text": "claim one"})))
	claim2 := idOf(t, call(t, "memory.retainClaim", mustMarshal(t, map[string]any{"text": "claim two"})))
	auto1 := storeAutoClaim(t, h, "auto one")
	auto2 := storeAutoClaim(t, h, "auto two")
	_ = storeAutoClaim(t, h, "auto three")
	horizon := time.Now().UTC().Add(24 * time.Hour).Format(time.RFC3339)
	decisionID := idOf(t, call(t, "memory.retainDecision", mustMarshal(t, map[string]any{
		"call": "seed decision", "expected_outcome": "works",
	})))
	predictionID := idOf(t, call(t, "memory.retainPrediction", mustMarshal(t, map[string]any{
		"forecast": "seed forecast", "horizon": horizon,
	})))

	cases := []struct {
		name   string
		method string
		params json.RawMessage
		want   []string
	}{
		{"retainClaim", "memory.retainClaim", mustMarshal(t, map[string]any{"text": "pinned claim"}), []string{"id"}},
		{"retainDecision", "memory.retainDecision", mustMarshal(t, map[string]any{"call": "use sqlite", "expected_outcome": "works"}), []string{"id"}},
		{"retainPrediction", "memory.retainPrediction", mustMarshal(t, map[string]any{"forecast": "ships", "horizon": horizon}), []string{"id"}},
		// findCanonical must run while claim1 is still in force (before supersede).
		{"findCanonical", "memory.findCanonical", mustMarshal(t, map[string]any{"topic": "claim one"}), []string{"found", "memory"}},
		{"markSuperseded", "memory.markSuperseded", mustMarshal(t, map[string]any{"old_id": claim1, "new_id": claim2}), []string{"audit_id", "redirected_edges"}},
		{"markResolved", "memory.markResolved", mustMarshal(t, map[string]any{"prediction_id": predictionID, "outcome": "hit"}), []string{"id"}},
		{"recordReview", "memory.recordReview", mustMarshal(t, map[string]any{"decision_id": decisionID, "actual_outcome": "works"}), []string{"audit_id", "overlap_score"}},
		{"promoteClaim", "memory.promoteClaim", mustMarshal(t, map[string]any{"id": auto1}), []string{"status"}},
		{"rejectClaim", "memory.rejectClaim", mustMarshal(t, map[string]any{"id": auto2, "reason": "duplicate"}), []string{"status"}},
		{"listAutoClaims", "memory.listAutoClaims", json.RawMessage(`{}`), []string{"claims"}},
		{"listExpired", "memory.listExpired", nil, []string{"memories"}},
		{"purgeAutoClaimsPreview", "memory.purgeAutoClaims", mustMarshal(t, map[string]any{"older_than_days": 30, "limit": 10}), []string{"action", "claim_count", "older_than_days", "requires_confirmation"}},
		{"purgeAutoClaimsExecute", "memory.purgeAutoClaims", mustMarshal(t, map[string]any{"older_than_days": 30, "limit": 10, "confirmed": true}), []string{"attempted", "deleted", "success"}},
		{"listPendingReviews", "memory.listPendingReviews", nil, []string{"decisions", "predictions"}},
		{"reviewQueue", "memory.reviewQueue", nil, []string{"auto_claims", "pending_decisions", "pending_predictions", "total"}},
		{"listConflicts", "memory.listConflicts", nil, []string{"memories"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := call(t, tc.method, tc.params)
			if got := pinKeys(t, res); !reflect.DeepEqual(got, tc.want) {
				t.Errorf("%s keys = %v, want %v", tc.method, got, tc.want)
			}
		})
	}

	// Branch shapes not reachable through the live manager on a healthy store.
	t.Run("findCanonicalNotFoundShape", func(t *testing.T) {
		if got := pinKeys(t, findCanonicalResult{Found: false}); !reflect.DeepEqual(got, []string{"found"}) {
			t.Errorf("findCanonicalResult{Found:false} keys = %v, want [found]", got)
		}
	})
}
