package http

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/auth"
	"github.com/bhodgens/meept/internal/session"
	"github.com/bhodgens/meept/internal/task"
)

// SEC-1: the unfiltered SSE tool_complete forwarding must not carry the new
// sensitive ledger fields (args_summary, error, raw result text) while
// keeping every previously forwarded key.
func TestSanitizeToolCompletePayload(t *testing.T) {
	in := map[string]any{
		"tool_call_id":    "call-1",
		"tool_name":       "shell_exec",
		"agent_id":        "coder",
		"success":         false,
		"terminate":       false,
		"cached":          false,
		"result_size":     float64(0),
		"duration_ms":     float64(12),
		"timestamp":       "2026-12-27T00:00:00Z",
		"conversation_id": "conv-1",
		"args_summary":    `{"command":"echo secret"}`,
		"error":           "permission denied: secret",
		"result":          "raw tool result text",
		"result_text":     "raw tool result text",
	}
	out := sanitizeToolCompletePayload(in)

	for _, stripped := range []string{"args_summary", "error", "result", "result_text"} {
		if _, ok := out[stripped]; ok {
			t.Errorf("sanitized payload still carries %q", stripped)
		}
	}
	for _, kept := range []string{
		"tool_call_id", "tool_name", "agent_id", "success", "terminate",
		"cached", "result_size", "duration_ms", "timestamp", "conversation_id",
	} {
		if _, ok := out[kept]; !ok {
			t.Errorf("sanitized payload dropped %q", kept)
		}
	}
	if out["tool_call_id"] != "call-1" || out["tool_name"] != "shell_exec" {
		t.Errorf("sanitizer altered kept fields: %v", out)
	}
	// It mutates and returns the same map for the forwarding call site.
	raw, err := json.Marshal(out)
	if err != nil {
		t.Fatalf("marshal sanitized payload: %v", err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("unmarshal sanitized payload: %v", err)
	}
	for _, stripped := range []string{"args_summary", "error", "result", "result_text"} {
		if _, ok := decoded[stripped]; ok {
			t.Errorf("wire payload still carries %q: %s", stripped, raw)
		}
	}
}

func stepToolCallsRequest(t *testing.T, stepID, userID string) *http.Request {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/tasks/steps/"+stepID+"/tool-calls", nil)
	req.SetPathValue("step_id", stepID)
	if userID != "" {
		id := &auth.Identity{UserID: userID}
		req = req.WithContext(context.WithValue(req.Context(), ctxIdentityKey{}, id)) //nolint:staticcheck // keyed by unexported type per project convention
	}
	return req
}

// SEC-2: handleStepToolCalls enforces session-owner visibility for
// viewer-present requests. A task whose only linked session belongs to
// another user is invisible (404, no oracle); the owner and legacy nil
// viewer requests still get the ledger.
func TestStepToolCallsRoute_ViewerOwnership(t *testing.T) {
	t.Run("primary step path inherits task linked-session ownership", func(t *testing.T) {
		srv, taskReg, sessStore := newStepToolCallsHarness(t)
		ctx := context.Background()
		aliceSess, err := sessStore.CreateForOwner(ctx, session.CreateForOwnerRequest{Name: "alice session", OwnerID: "alice"})
		if err != nil {
			t.Fatalf("create alice session: %v", err)
		}
		tk, err := taskReg.Create(ctx, "owned task", "desc")
		if err != nil {
			t.Fatalf("create task: %v", err)
		}
		if serr := taskReg.LinkSession(ctx, tk.ID, aliceSess.ID); serr != nil {
			t.Fatalf("link session: %v", serr)
		}
		step := task.NewTaskStep(tk.ID, "owned step", 0)
		step.ToolCalls = []task.StepToolCall{
			{Tool: "file_read", ArgsSummary: `{"path":"/x"}`, ResultSize: 12, DurationMS: 5, Timestamp: "2026-12-27T00:00:00Z"},
		}
		if err := taskReg.StepStore().Create(step); err != nil {
			t.Fatalf("create step: %v", err)
		}

		// Bob (another user) gets 404 with no calls.
		w := httptest.NewRecorder()
		srv.handleStepToolCalls(w, stepToolCallsRequest(t, step.ID, "bob"))
		if w.Code != http.StatusNotFound {
			t.Errorf("bob status = %d, want 404 (body: %s)", w.Code, w.Body.String())
		}
		if _, calls := decodeStepToolCallsResponse(t, w.Body.Bytes()); len(calls) != 0 {
			t.Errorf("bob received %d calls, want 0", len(calls))
		}

		// Alice gets the ledger.
		w = httptest.NewRecorder()
		srv.handleStepToolCalls(w, stepToolCallsRequest(t, step.ID, "alice"))
		if w.Code != http.StatusOK {
			t.Fatalf("alice status = %d, want 200 (body: %s)", w.Code, w.Body.String())
		}
		if _, calls := decodeStepToolCallsResponse(t, w.Body.Bytes()); len(calls) != 1 || calls[0].Tool != "file_read" {
			t.Errorf("alice calls = %+v, want one file_read call", calls)
		}

		// Legacy nil viewer (single-key mode) still sees the ledger.
		w = httptest.NewRecorder()
		srv.handleStepToolCalls(w, stepToolCallsRequest(t, step.ID, ""))
		if w.Code != http.StatusOK {
			t.Fatalf("legacy viewer status = %d, want 200 (body: %s)", w.Code, w.Body.String())
		}
		if _, calls := decodeStepToolCallsResponse(t, w.Body.Bytes()); len(calls) != 1 {
			t.Errorf("legacy viewer calls = %+v, want one call", calls)
		}
	})

	t.Run("session fallback is viewer-scoped", func(t *testing.T) {
		srv, taskReg, sessStore := newStepToolCallsHarness(t)
		ctx := context.Background()
		aliceSess, err := sessStore.CreateForOwner(ctx, session.CreateForOwnerRequest{Name: "alice session", OwnerID: "alice"})
		if err != nil {
			t.Fatalf("create alice session: %v", err)
		}
		msgTime := time.Date(2026, 12, 27, 11, 0, 0, 0, time.UTC)
		if err := sessStore.SaveMessagesWithToolCalls(aliceSess.ID, []session.Message{
			{SessionID: aliceSess.ID, Role: "assistant", Content: "calling", Timestamp: msgTime, EntryType: "message", BranchID: "main"},
		}, map[int][]session.ToolCall{
			0: {{ToolName: "shell_exec", ToolCallID: "tc-fallback-1", Arguments: `{"cmd":"ls"}`, Seq: 0}},
		}); err != nil {
			t.Fatalf("save messages with tool calls: %v", err)
		}
		// Task with NO linked sessions, so the primary ownership check passes
		// and the session fallback is the surface under test.
		tk, err := taskReg.Create(ctx, "unlinked task", "desc")
		if err != nil {
			t.Fatalf("create task: %v", err)
		}
		step := task.NewTaskStep(tk.ID, "fallback step", 0)
		step.ConversationID = aliceSess.ConversationID
		if err := taskReg.StepStore().Create(step); err != nil {
			t.Fatalf("create step: %v", err)
		}

		// Bob sees an empty calls array (the session is treated as absent).
		w := httptest.NewRecorder()
		srv.handleStepToolCalls(w, stepToolCallsRequest(t, step.ID, "bob"))
		if w.Code != http.StatusOK {
			t.Fatalf("bob status = %d, want 200 (body: %s)", w.Code, w.Body.String())
		}
		if _, calls := decodeStepToolCallsResponse(t, w.Body.Bytes()); len(calls) != 0 {
			t.Errorf("bob received %d fallback calls, want 0", len(calls))
		}

		// Alice reads her session's tool calls.
		w = httptest.NewRecorder()
		srv.handleStepToolCalls(w, stepToolCallsRequest(t, step.ID, "alice"))
		if w.Code != http.StatusOK {
			t.Fatalf("alice status = %d, want 200 (body: %s)", w.Code, w.Body.String())
		}
		if _, calls := decodeStepToolCallsResponse(t, w.Body.Bytes()); len(calls) != 1 || calls[0].Tool != "shell_exec" {
			t.Errorf("alice fallback calls = %+v, want one shell_exec call", calls)
		}
	})

	t.Run("linked sessions that resolve to no rows keep legacy visibility", func(t *testing.T) {
		srv, taskReg, _ := newStepToolCallsHarness(t)
		ctx := context.Background()
		tk, err := taskReg.Create(ctx, "dangling-link task", "desc")
		if err != nil {
			t.Fatalf("create task: %v", err)
		}
		if serr := taskReg.LinkSession(ctx, tk.ID, "session-does-not-exist"); serr != nil {
			t.Fatalf("link session: %v", serr)
		}
		step := task.NewTaskStep(tk.ID, "unscoped step", 0)
		step.ToolCalls = []task.StepToolCall{
			{Tool: "file_read", ArgsSummary: `{"path":"/x"}`, Timestamp: "2026-12-27T00:00:00Z"},
		}
		if err := taskReg.StepStore().Create(step); err != nil {
			t.Fatalf("create step: %v", err)
		}

		w := httptest.NewRecorder()
		srv.handleStepToolCalls(w, stepToolCallsRequest(t, step.ID, "bob"))
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body: %s)", w.Code, w.Body.String())
		}
		if _, calls := decodeStepToolCallsResponse(t, w.Body.Bytes()); len(calls) != 1 {
			t.Errorf("calls = %+v, want one legacy call", calls)
		}
	})
}
