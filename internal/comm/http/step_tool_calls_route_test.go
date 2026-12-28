package http

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/services"
	"github.com/bhodgens/meept/internal/session"
	"github.com/bhodgens/meept/internal/task"
)

// newStepToolCallsHarness builds a Server whose services carry a real task
// registry (step store) and a real SQLite session store (messages + tool
// calls) so the IC1 route is exercised end-to-end without the daemon.
func newStepToolCallsHarness(t *testing.T) (*Server, *task.Registry, *session.SQLiteStore) {
	t.Helper()
	dir := t.TempDir()

	taskReg, err := task.NewRegistry(filepath.Join(dir, "tasks.db"), nil, nil)
	if err != nil {
		t.Fatalf("task registry: %v", err)
	}
	t.Cleanup(func() {
		if cerr := taskReg.Close(); cerr != nil {
			t.Errorf("close task registry: %v", cerr)
		}
	})

	sessStore, err := session.NewSQLiteStore(filepath.Join(dir, "sessions.db"), nil)
	if err != nil {
		t.Fatalf("session store: %v", err)
	}
	t.Cleanup(func() {
		if cerr := sessStore.Close(); cerr != nil {
			t.Errorf("close session store: %v", cerr)
		}
	})

	srv := &Server{services: &services.ServiceRegistry{
		Task:    services.NewTaskService(taskReg),
		Session: services.NewSessionService(sessStore),
	}}
	return srv, taskReg, sessStore
}

func decodeStepToolCallsResponse(t *testing.T, body []byte) (map[string]any, []task.StepToolCall) {
	t.Helper()
	var resp struct {
		StepID         string              `json:"step_id"`
		ConversationID string              `json:"conversation_id"`
		Calls          []task.StepToolCall `json:"calls"`
		Source         string              `json:"source"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		t.Fatalf("decode response %s: %v", body, err)
	}
	var raw map[string]any
	if err := json.Unmarshal(body, &raw); err != nil {
		t.Fatalf("decode raw response %s: %v", body, err)
	}
	var checks = map[string]any{
		"step_id":         resp.StepID,
		"conversation_id": resp.ConversationID,
		"source":          resp.Source,
	}
	return checks, resp.Calls
}

// T4 route: happy path returns the seeded step-row ledger; unknown step ->
// 404; step with no conversation and no calls -> empty calls array; the
// source field reports the REAL provenance (A5, bughunt 2026-12-27):
// "step-ledger" when the step row's ledger served the calls (even when it is
// empty) and "session-fallback" when the session-store fallback did.
func TestStepToolCallsRoute(t *testing.T) {
	t.Run("happy path returns step ledger", func(t *testing.T) {
		srv, taskReg, _ := newStepToolCallsHarness(t)
		step := task.NewTaskStep("task-route-1", "ledger step", 0)
		step.ConversationID = "phase-p1-" + step.ID
		step.ToolCalls = []task.StepToolCall{
			{Tool: "file_read", ArgsSummary: `{"path":"/x"}`, ResultSize: 12, DurationMS: 5, Timestamp: "2026-12-27T00:00:00Z"},
			{Tool: "shell_exec", ArgsSummary: `{"cmd":"false"}`, ResultSize: 0, DurationMS: 2, Error: "exit 1", Timestamp: "2026-12-27T00:00:01Z"},
		}
		if err := taskReg.StepStore().Create(step); err != nil {
			t.Fatalf("create step: %v", err)
		}

		req := httptest.NewRequest(http.MethodGet, "/api/v1/tasks/steps/"+step.ID+"/tool-calls", nil)
		req.SetPathValue("step_id", step.ID)
		w := httptest.NewRecorder()
		srv.handleStepToolCalls(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body: %s)", w.Code, w.Body.String())
		}
		checks, calls := decodeStepToolCallsResponse(t, w.Body.Bytes())
		if checks["step_id"] != step.ID {
			t.Errorf("step_id = %v, want %s", checks["step_id"], step.ID)
		}
		if checks["conversation_id"] != step.ConversationID {
			t.Errorf("conversation_id = %v, want %s", checks["conversation_id"], step.ConversationID)
		}
		if checks["source"] != "step-ledger" {
			t.Errorf("source = %v, want step-ledger (persisted ledger served the calls)", checks["source"])
		}
		if len(calls) != 2 {
			t.Fatalf("calls = %d, want 2: %s", len(calls), w.Body.String())
		}
		if calls[0].Tool != "file_read" || calls[0].ResultSize != 12 || calls[0].DurationMS != 5 {
			t.Errorf("calls[0] = %+v", calls[0])
		}
		if calls[1].Tool != "shell_exec" || calls[1].Error != "exit 1" {
			t.Errorf("calls[1] = %+v", calls[1])
		}
	})

	t.Run("unknown step -> 404", func(t *testing.T) {
		srv, _, _ := newStepToolCallsHarness(t)
		req := httptest.NewRequest(http.MethodGet, "/api/v1/tasks/steps/step-missing/tool-calls", nil)
		req.SetPathValue("step_id", "step-missing")
		w := httptest.NewRecorder()
		srv.handleStepToolCalls(w, req)
		if w.Code != http.StatusNotFound {
			t.Errorf("status = %d, want 404 (body: %s)", w.Code, w.Body.String())
		}
	})

	t.Run("no conversation and no calls -> empty array", func(t *testing.T) {
		srv, taskReg, _ := newStepToolCallsHarness(t)
		step := task.NewTaskStep("task-route-2", "empty step", 0)
		if err := taskReg.StepStore().Create(step); err != nil {
			t.Fatalf("create step: %v", err)
		}
		req := httptest.NewRequest(http.MethodGet, "/api/v1/tasks/steps/"+step.ID+"/tool-calls", nil)
		req.SetPathValue("step_id", step.ID)
		w := httptest.NewRecorder()
		srv.handleStepToolCalls(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body: %s)", w.Code, w.Body.String())
		}
		if !strings.Contains(w.Body.String(), `"calls":[]`) {
			t.Errorf("body %s must serialize calls as an empty array", w.Body.String())
		}
		checks, calls := decodeStepToolCallsResponse(t, w.Body.Bytes())
		// No fallback ran (no conversation), so the (empty) step ledger is
		// the provenance — never the fallback label.
		if checks["source"] != "step-ledger" {
			t.Errorf("source = %v, want step-ledger (empty step ledger, no fallback)", checks["source"])
		}
		if checks["conversation_id"] != "" {
			t.Errorf("conversation_id = %v, want empty", checks["conversation_id"])
		}
		if len(calls) != 0 {
			t.Errorf("calls = %d, want 0", len(calls))
		}
	})

	t.Run("session store fallback", func(t *testing.T) {
		srv, taskReg, sessStore := newStepToolCallsHarness(t)
		sess, err := sessStore.Create("fallback session")
		if err != nil {
			t.Fatalf("create session: %v", err)
		}
		msgTime := time.Date(2026, 12, 27, 10, 0, 1, 0, time.UTC)
		longArgs := `{"cmd":"` + strings.Repeat("a", 300) + `"}`
		if err := sessStore.SaveMessagesWithToolCalls(sess.ID, []session.Message{
			{SessionID: sess.ID, Role: "assistant", Content: "calling", Timestamp: msgTime, EntryType: "message", BranchID: "main"},
		}, map[int][]session.ToolCall{
			0: {{ToolName: "shell_exec", ToolCallID: "tc-1", Arguments: longArgs, Seq: 0}},
		}); err != nil {
			t.Fatalf("save messages with tool calls: %v", err)
		}

		step := task.NewTaskStep("task-route-3", "fallback step", 0)
		step.ConversationID = sess.ConversationID
		if err := taskReg.StepStore().Create(step); err != nil {
			t.Fatalf("create step: %v", err)
		}

		req := httptest.NewRequest(http.MethodGet, "/api/v1/tasks/steps/"+step.ID+"/tool-calls", nil)
		req.SetPathValue("step_id", step.ID)
		w := httptest.NewRecorder()
		srv.handleStepToolCalls(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body: %s)", w.Code, w.Body.String())
		}
		checks, calls := decodeStepToolCallsResponse(t, w.Body.Bytes())
		// The fallback lane served these rows: the wire must say so instead
		// of replaying the step-ledger constant (A5).
		if checks["source"] != "session-fallback" {
			t.Errorf("source = %v, want session-fallback (session-store fallback served the calls)", checks["source"])
		}
		if checks["conversation_id"] != sess.ConversationID {
			t.Errorf("conversation_id = %v, want %s", checks["conversation_id"], sess.ConversationID)
		}
		if len(calls) != 1 {
			t.Fatalf("fallback calls = %d, want 1: %s", len(calls), w.Body.String())
		}
		if calls[0].Tool != "shell_exec" {
			t.Errorf("fallback tool = %q, want shell_exec", calls[0].Tool)
		}
		if n := len([]rune(calls[0].ArgsSummary)); n != 200 {
			t.Errorf("fallback args_summary length = %d runes, want 200", n)
		}
		if calls[0].ResultSize != 0 || calls[0].DurationMS != 0 {
			t.Errorf("fallback size/duration = %d/%d, want 0/0", calls[0].ResultSize, calls[0].DurationMS)
		}
		if calls[0].Timestamp != msgTime.Format(time.RFC3339) {
			t.Errorf("fallback timestamp = %q, want %q", calls[0].Timestamp, msgTime.Format(time.RFC3339))
		}
	})
}
