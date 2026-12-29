package agent

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/bus"
	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/internal/session"
	"github.com/bhodgens/meept/internal/task"
	"github.com/bhodgens/meept/pkg/models"
)

func TestChatRequest_Unmarshal(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		wantMsg string
		wantErr bool
	}{
		{
			name:    "valid request",
			input:   `{"message": "hello", "conversation_id": "conv-1"}`,
			wantMsg: "hello",
			wantErr: false,
		},
		{
			name:    "missing message",
			input:   `{"conversation_id": "conv-1"}`,
			wantMsg: "",
			wantErr: false,
		},
		{
			name:    "invalid json",
			input:   `{invalid`,
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var req ChatRequest
			err := json.Unmarshal([]byte(tt.input), &req)
			if (err != nil) != tt.wantErr {
				t.Errorf("unmarshal error = %v, wantErr %v", err, tt.wantErr)
				return
			}
			if !tt.wantErr && req.Message != tt.wantMsg {
				t.Errorf("Message = %q, want %q", req.Message, tt.wantMsg)
			}
		})
	}
}

func TestChatResponse_Marshal(t *testing.T) {
	resp := ChatResponse{
		Reply:          "Hello there!",
		ConversationID: "conv-123",
	}

	data, err := json.Marshal(resp)
	if err != nil {
		t.Fatalf("Marshal failed: %v", err)
	}

	var decoded ChatResponse
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatalf("Unmarshal failed: %v", err)
	}

	if decoded.Reply != resp.Reply {
		t.Errorf("Reply = %q, want %q", decoded.Reply, resp.Reply)
	}
	if decoded.ConversationID != resp.ConversationID {
		t.Errorf("ConversationID = %q, want %q", decoded.ConversationID, resp.ConversationID)
	}
}

func TestChatResponse_WithError(t *testing.T) {
	resp := ChatResponse{
		Reply:          "Error occurred",
		ConversationID: "conv-123",
		Error:          "something went wrong",
	}

	data, err := json.Marshal(resp)
	if err != nil {
		t.Fatalf("Marshal failed: %v", err)
	}

	var decoded ChatResponse
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatalf("Unmarshal failed: %v", err)
	}

	if decoded.Error != resp.Error {
		t.Errorf("Error = %q, want %q", decoded.Error, resp.Error)
	}
}

func TestWorker_JSONMarshal(t *testing.T) {
	worker := &Worker{
		ID:             "worker-1",
		ConversationID: "conv-1",
		RequestID:      "req-1",
		State:          "processing",
		CurrentTool:    "bash",
	}

	data, err := json.Marshal(worker)
	if err != nil {
		t.Fatalf("Marshal failed: %v", err)
	}

	var decoded Worker
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatalf("Unmarshal failed: %v", err)
	}

	if decoded.ID != worker.ID {
		t.Errorf("ID = %q, want %q", decoded.ID, worker.ID)
	}
	if decoded.State != worker.State {
		t.Errorf("State = %q, want %q", decoded.State, worker.State)
	}
	if decoded.CurrentTool != worker.CurrentTool {
		t.Errorf("CurrentTool = %q, want %q", decoded.CurrentTool, worker.CurrentTool)
	}
}

func TestPlanRequest_JSONMarshal(t *testing.T) {
	req := PlanRequest{
		TaskID:    "task-123",
		SessionID: "session-456",
		Input:     "Write a CSV parser",
		Intent:    "code",
	}

	data, err := json.Marshal(req)
	if err != nil {
		t.Fatalf("Marshal failed: %v", err)
	}

	var decoded PlanRequest
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatalf("Unmarshal failed: %v", err)
	}

	if decoded.TaskID != req.TaskID {
		t.Errorf("TaskID = %q, want %q", decoded.TaskID, req.TaskID)
	}
	if decoded.Input != req.Input {
		t.Errorf("Input = %q, want %q", decoded.Input, req.Input)
	}
	if decoded.Intent != req.Intent {
		t.Errorf("Intent = %q, want %q", decoded.Intent, req.Intent)
	}
}

func TestTruncateString(t *testing.T) {
	tests := []struct {
		input  string
		maxLen int
		want   string
	}{
		{"hello", 10, "hello"},
		{"hello world", 5, "he..."},
		{"abc", 3, "abc"},
		{"abcd", 3, "..."},
		{"", 5, ""},
	}

	for _, tt := range tests {
		got := truncateString(tt.input, tt.maxLen)
		if got != tt.want {
			t.Errorf("truncateString(%q, %d) = %q, want %q", tt.input, tt.maxLen, got, tt.want)
		}
	}
}

func TestGenerateMessageID(t *testing.T) {
	id1 := generateMessageID()
	id2 := generateMessageID()

	if id1 == "" {
		t.Error("generateMessageID returned empty string")
	}
	// IDs should be unique (with nanosecond timestamp, extremely unlikely to collide)
	if id1 == id2 {
		t.Log("Warning: Two consecutive IDs were equal (very unlikely)")
	}
}

func TestGenerateWorkerID(t *testing.T) {
	id := generateWorkerID()
	if id == "" {
		t.Error("generateWorkerID returned empty string")
	}
	if len(id) < 8 {
		t.Errorf("generateWorkerID returned short ID: %q", id)
	}
	if id[:7] != "worker-" {
		t.Errorf("generateWorkerID should start with 'worker-', got %q", id)
	}
}

// slogDiscardLogger creates a logger that discards all output.
func slogDiscardLogger() *slog.Logger {
	return slog.New(slog.DiscardHandler)
}

func TestChatHandler_PublishPlanRequest(t *testing.T) {
	msgBus := bus.New(nil, slogDiscardLogger())

	// Subscribe to orchestrator.plan
	sub := msgBus.Subscribe("test", "orchestrator.plan")
	defer msgBus.Unsubscribe(sub)

	handler := NewChatHandler(nil, nil, msgBus, slogDiscardLogger())

	result := &DispatchResult{
		Task: &task.Task{
			ID:          "task-123",
			Description: "build a feature",
		},
		Intent: &Intent{
			Type: "code",
		},
	}

	handler.publishPlanRequest(result, "session-456")

	// Verify message was published
	select {
	case msg := <-sub.Channel:
		if msg.Topic != "orchestrator.plan" {
			t.Errorf("expected topic orchestrator.plan, got %s", msg.Topic)
		}

		var req PlanRequest
		if err := json.Unmarshal(msg.Payload, &req); err != nil {
			t.Fatalf("failed to unmarshal: %v", err)
		}
		if req.TaskID != "task-123" {
			t.Errorf("expected task-123, got %s", req.TaskID)
		}
		if req.SessionID != "session-456" {
			t.Errorf("expected session-456, got %s", req.SessionID)
		}
		if req.Input != "build a feature" {
			t.Errorf("expected 'build a feature', got %s", req.Input)
		}
		if req.Intent != "code" {
			t.Errorf("expected intent 'code', got %s", req.Intent)
		}
	case <-time.After(100 * time.Millisecond):
		t.Fatal("timeout - message not published")
	}
}

func TestChatHandler_PublishPlanRequest_Compound(t *testing.T) {
	msgBus := bus.New(nil, slogDiscardLogger())

	sub := msgBus.Subscribe("test", "orchestrator.plan")
	defer msgBus.Unsubscribe(sub)

	handler := NewChatHandler(nil, nil, msgBus, slogDiscardLogger())

	meta, _ := json.Marshal(map[string]any{
		"compound_type": "sequential",
	})

	result := &DispatchResult{
		Task: &task.Task{
			ID:          "task-456",
			Description: "multi-step task",
			Metadata:    meta,
		},
		Intent: &Intent{
			Type: "compound",
		},
	}

	handler.publishPlanRequest(result, "session-789")

	select {
	case msg := <-sub.Channel:
		var req PlanRequest
		if err := json.Unmarshal(msg.Payload, &req); err != nil {
			t.Fatalf("failed to unmarshal: %v", err)
		}
		if !req.IsCompound {
			t.Error("expected IsCompound to be true")
		}
		if req.CompoundType != "sequential" {
			t.Errorf("expected CompoundType 'sequential', got %s", req.CompoundType)
		}
	case <-time.After(100 * time.Millisecond):
		t.Fatal("timeout - message not published")
	}
}

func TestChatHandler_PublishPlanRequest_WarnsOnNoSubscribers(t *testing.T) {
	// Create a bus with no subscribers
	msgBus := bus.New(nil, slogDiscardLogger())

	handler := NewChatHandler(nil, nil, msgBus, slogDiscardLogger())

	result := &DispatchResult{
		Task: &task.Task{
			ID:          "task-no-sub",
			Description: "test task",
		},
		Intent: &Intent{
			Type: "code",
		},
	}

	// Should not panic, should log warning (we can't easily test log output,
	// but we verify the method completes without error)
	handler.publishPlanRequest(result, "session-test")
	// Test passes if no panic occurred
}

func TestChatHandler_FormatEnhancedAsyncTaskAck(t *testing.T) {
	h := NewChatHandler(nil, nil, nil, slogDiscardLogger())

	steps := []TaskStepSummary{
		{Description: "Create database migrations", AgentID: "committer"},
		{Description: "Implement API endpoints", AgentID: "coder"},
		{Description: "Write integration tests", AgentID: "tester"},
	}

	result := &DispatchResult{
		Task: &task.Task{
			ID:   "task-123",
			Name: "build new feature",
		},
		AgentID:       "orchestrator",
		SuggestedMode: "plan",
	}

	ack := h.FormatEnhancedAsyncTaskAck(result, steps, 5, "plan-456")

	// Verify required elements
	if !strings.Contains(ack, "3 subtasks") {
		t.Error("missing subtask count")
	}
	if !strings.Contains(ack, "plan-456") {
		t.Error("missing plan reference")
	}
	if !strings.Contains(ack, "create database migrations") {
		t.Error("missing first step")
	}
	if !strings.Contains(ack, "est.") {
		t.Error("missing estimated duration")
	}
	if !strings.Contains(ack, "**mode:**") || !strings.Contains(ack, "planned") {
		t.Errorf("missing or incorrect mode line in ACK:\n%s", ack)
	}
	// Verify line count (should be under 15)
	lines := strings.Split(ack, "\n")
	if len(lines) > 15 {
		t.Errorf("ack too long: %d lines", len(lines))
	}
}

func TestChatHandler_FormatEnhancedAsyncTaskAck_NoSteps(t *testing.T) {
	h := NewChatHandler(nil, nil, nil, slogDiscardLogger())

	result := &DispatchResult{
		Task: &task.Task{
			ID:   "task-456",
			Name: "simple task",
		},
		AgentID: "chat",
	}

	ack := h.FormatEnhancedAsyncTaskAck(result, nil, 0, "plan-789")

	if !strings.Contains(ack, "0 subtasks") {
		t.Error("missing subtask count for empty steps")
	}
	if !strings.Contains(ack, "plan-789") {
		t.Error("missing plan reference")
	}
}

// TestModeToLabel_QuickPlan pins bughunt 2026-09-10 L1: approval-free
// quickplan ACKs must display "mode: quick plan" (lowercase per the UI
// convention), not fall through to the generic "planned" default.
func TestModeToLabel_QuickPlan(t *testing.T) {
	if got := modeToLabel("quick_plan"); got != "quick plan" {
		t.Errorf("modeToLabel(quick_plan) = %q, want %q", got, "quick plan")
	}
	// The other explicit labels are unchanged.
	if got := modeToLabel("plan"); got != "planned" {
		t.Errorf("modeToLabel(plan) = %q, want %q", got, "planned")
	}
	if got := modeToLabel("direct"); got != "executing directly" {
		t.Errorf("modeToLabel(direct) = %q, want %q", got, "executing directly")
	}
}

func TestChatHandler_FormatEnhancedAsyncTaskAck_Truncation(t *testing.T) {
	h := NewChatHandler(nil, nil, nil, slogDiscardLogger())

	steps := []TaskStepSummary{
		{
			Description: "This is a very long description that should be truncated to fit within the line limit of fifty characters",
			AgentID:     "coder",
		},
	}

	result := &DispatchResult{
		Task: &task.Task{
			ID:   "task-trunc",
			Name: "truncation test",
		},
		AgentID: "coder",
	}

	ack := h.FormatEnhancedAsyncTaskAck(result, steps, 0, "plan-123")

	lines := strings.Split(ack, "\n")
	found := false
	for _, line := range lines {
		if strings.Contains(line, "this is a very long") {
			found = true
			if len(line) > 70 {
				t.Errorf("step line too long (%d chars): %s", len(line), line)
			}
			if !strings.Contains(line, "...") {
				t.Error("expected truncation indicator '...'")
			}
		}
	}
	if !found {
		t.Error("could not find the step line with description")
	}
}

func TestChatHandler_FormatEnhancedAsyncTaskAck_MultiAgent(t *testing.T) {
	h := NewChatHandler(nil, nil, nil, slogDiscardLogger())

	steps := []TaskStepSummary{
		{Description: "step 1", AgentID: "coder"},
		{Description: "step 2", AgentID: "tester"},
	}

	result := &DispatchResult{
		Task: &task.Task{
			ID:   "task-multi",
			Name: "multi agent task",
		},
		AgentID: "orchestrator",
	}

	ack := h.FormatEnhancedAsyncTaskAck(result, steps, 0, "plan-123")

	if !strings.Contains(ack, "agents:") {
		t.Error("missing agents line for multi-agent task")
	}
	if !strings.Contains(ack, "coder") {
		t.Error("missing coder agent")
	}
	if !strings.Contains(ack, "tester") {
		t.Error("missing tester agent")
	}
}

func TestChatHandler_FormatEnhancedAsyncTaskAck_SingleAgent(t *testing.T) {
	h := NewChatHandler(nil, nil, nil, slogDiscardLogger())

	steps := []TaskStepSummary{
		{Description: "step 1", AgentID: "coder"},
		{Description: "step 2", AgentID: "coder"},
	}

	result := &DispatchResult{
		Task: &task.Task{
			ID:   "task-single",
			Name: "single agent task",
		},
		AgentID: "coder",
	}

	ack := h.FormatEnhancedAsyncTaskAck(result, steps, 0, "plan-123")

	if strings.Contains(ack, "agents:") {
		t.Error("agents line should not appear for single-agent task")
	}
}

// TestChatHandler_FormatEnhancedAsyncTaskAck_IncludesMode verifies that the
// **mode:** line appears in the ACK and reflects result.SuggestedMode for each
// of the four defined modes plus the empty/default fallback.
func TestChatHandler_FormatEnhancedAsyncTaskAck_IncludesMode(t *testing.T) {
	h := NewChatHandler(nil, nil, nil, slogDiscardLogger())

	cases := []struct {
		mode      string
		wantLabel string
	}{
		{"direct", "executing directly"},
		{"plan", "planned"},
		{"spec_plan", "spec-planned (multi-phase)"},
		{"spec_pair", "pair session"},
		{"", "planned"},      // empty falls back to default
		{"bogus", "planned"}, // unknown falls back to default
	}

	for _, c := range cases {
		result := &DispatchResult{
			Task: &task.Task{
				ID:   "task-mode-" + c.mode,
				Name: "mode test",
			},
			AgentID:       "orchestrator",
			SuggestedMode: c.mode,
		}

		ack := h.FormatEnhancedAsyncTaskAck(result, nil, 0, "plan-mode")
		if !strings.Contains(ack, "**mode:**") {
			t.Errorf("mode %q: missing **mode:** line in ACK:\n%s", c.mode, ack)
		}
		if !strings.Contains(ack, c.wantLabel) {
			t.Errorf("mode %q: ACK missing label %q;\ngot: %s", c.mode, c.wantLabel, ack)
		}
	}
}

func TestCompoundTaskAck_FullFlow(t *testing.T) {
	// Simulate a compound task with 4 subtasks across multiple agents
	h := NewChatHandler(nil, nil, nil, slogDiscardLogger())

	steps := []TaskStepSummary{
		{Description: "Create database migrations", AgentID: "committer"},
		{Description: "Implement API endpoints", AgentID: "coder"},
		{Description: "Write integration tests", AgentID: "tester"},
		{Description: "Deploy to staging", AgentID: "devops"},
	}

	result := &DispatchResult{
		Task: &task.Task{
			ID:   "task-compound-full",
			Name: "Build a feature with API, database, and tests",
		},
		AgentID: "orchestrator",
	}

	ack := h.FormatEnhancedAsyncTaskAck(result, steps, 16, "plan-compound-001")

	// 1. Subtask count
	if !strings.Contains(ack, "4 subtasks") {
		t.Error("missing subtask count '4 subtasks'")
	}

	// 2. Plan reference
	if !strings.Contains(ack, "plan-compound-001") {
		t.Error("missing plan reference")
	}

	// 3. Estimated duration
	if !strings.Contains(ack, "est.") {
		t.Error("missing estimated duration")
	}

	// 4. All steps present (all under 5 so none truncated)
	expectedSteps := []string{"create database migrations", "implement api endpoints", "write integration tests", "deploy to staging"}
	for _, step := range expectedSteps {
		if !strings.Contains(ack, step) {
			t.Errorf("missing step: %s", step)
		}
	}

	// 5. Multi-agent line
	if !strings.Contains(ack, "agents:") {
		t.Error("missing agents line for multi-agent compound task")
	}
	for _, agent := range []string{"committer", "coder", "tester", "devops"} {
		if !strings.Contains(ack, agent) {
			t.Errorf("missing agent: %s", agent)
		}
	}

	// 6. Line count under 15
	lines := strings.Split(ack, "\n")
	// Filter out empty trailing lines
	nonEmpty := 0
	for _, l := range lines {
		if strings.TrimSpace(l) != "" {
			nonEmpty++
		}
	}
	if nonEmpty > 15 {
		t.Errorf("ack has too many non-empty lines: %d\nfull output:\n%s", nonEmpty, ack)
	}
}

func TestCompoundTaskAck_TruncationOverflow(t *testing.T) {
	// Test with more than 5 steps (should truncate with overflow message)
	h := NewChatHandler(nil, nil, nil, slogDiscardLogger())

	steps := []TaskStepSummary{
		{Description: "Step 1", AgentID: "coder"},
		{Description: "Step 2", AgentID: "coder"},
		{Description: "Step 3", AgentID: "tester"},
		{Description: "Step 4", AgentID: "coder"},
		{Description: "Step 5", AgentID: "devops"},
		{Description: "Step 6", AgentID: "coder"},
		{Description: "Step 7", AgentID: "tester"},
	}

	result := &DispatchResult{
		Task: &task.Task{
			ID:   "task-overflow",
			Name: "overflow test",
		},
		AgentID: "orchestrator",
	}

	ack := h.FormatEnhancedAsyncTaskAck(result, steps, 28, "plan-overflow")

	// Should show 7 subtasks
	if !strings.Contains(ack, "7 subtasks") {
		t.Error("expected '7 subtasks'")
	}

	// Should show first 5 steps
	for i := 1; i <= 5; i++ {
		if !strings.Contains(ack, fmt.Sprintf("step %d", i)) {
			t.Errorf("missing step %d", i)
		}
	}

	// Should NOT show steps 6 and 7
	if strings.Contains(ack, "step 6") {
		t.Error("step 6 should be hidden (overflow)")
	}

	// Should show overflow message
	if !strings.Contains(ack, "... and 2 more") {
		t.Error("missing overflow message")
	}

	// Line count under 15
	lines := strings.Split(ack, "\n")
	nonEmpty := 0
	for _, l := range lines {
		if strings.TrimSpace(l) != "" {
			nonEmpty++
		}
	}
	if nonEmpty > 15 {
		t.Errorf("ack has too many non-empty lines: %d\nfull output:\n%s", nonEmpty, ack)
	}
}

func TestCompoundTaskAck_MinimalTask(t *testing.T) {
	// Test simplest case: no steps, no duration
	h := NewChatHandler(nil, nil, nil, slogDiscardLogger())

	result := &DispatchResult{
		Task: &task.Task{
			ID:   "task-minimal",
			Name: "minimal task",
		},
		AgentID: "chat",
	}

	ack := h.FormatEnhancedAsyncTaskAck(result, nil, 0, "plan-min")

	if !strings.Contains(ack, "0 subtasks") {
		t.Error("expected '0 subtasks'")
	}
	if strings.Contains(ack, "agents:") {
		t.Error("agents line should not appear with no steps")
	}
	if strings.Contains(ack, "est.") {
		t.Error("duration should not appear when 0")
	}
}

func TestChatRequestSourceClient(t *testing.T) {
	raw := `{"message": "hello", "conversation_id": "conv-1", "source_client": "claude"}`
	var req ChatRequest
	if err := json.Unmarshal([]byte(raw), &req); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if req.SourceClient != "claude" {
		t.Errorf("SourceClient = %q, want %q", req.SourceClient, "claude")
	}
	if req.Message != "hello" {
		t.Errorf("Message = %q, want %q", req.Message, "hello")
	}
}

func TestChatRequestSourceClientDefault(t *testing.T) {
	raw := `{"message": "hello", "conversation_id": "conv-1"}`
	var req ChatRequest
	if err := json.Unmarshal([]byte(raw), &req); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if req.SourceClient != "" {
		t.Errorf("SourceClient should be empty when not provided, got %q", req.SourceClient)
	}
}

func TestChatRequestSourceClientOmitEmpty(t *testing.T) {
	req := ChatRequest{
		Message:        "hello",
		ConversationID: "conv-1",
	}
	data, err := json.Marshal(req)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}

	var m map[string]any
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatalf("unmarshal to map: %v", err)
	}
	if _, exists := m["source_client"]; exists {
		t.Error("source_client should be omitted when empty")
	}
}

func TestChatMessageReceivedData(t *testing.T) {
	data := ChatMessageReceivedData{
		SessionID:    "sess-1",
		SourceClient: "tui",
		Content:      "hello world",
	}

	raw, err := json.Marshal(data)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}

	var decoded ChatMessageReceivedData
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}

	if decoded.SessionID != "sess-1" {
		t.Errorf("SessionID = %q, want %q", decoded.SessionID, "sess-1")
	}
	if decoded.SourceClient != "tui" {
		t.Errorf("SourceClient = %q, want %q", decoded.SourceClient, "tui")
	}
	if decoded.Content != "hello world" {
		t.Errorf("Content = %q, want %q", decoded.Content, "hello world")
	}
}

func TestChatClientDisconnectedData(t *testing.T) {
	data := ChatClientDisconnectedData{
		SessionID:    "sess-2",
		SourceClient: "claude",
	}

	raw, err := json.Marshal(data)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}

	var decoded ChatClientDisconnectedData
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}

	if decoded.SessionID != "sess-2" {
		t.Errorf("SessionID = %q, want %q", decoded.SessionID, "sess-2")
	}
	if decoded.SourceClient != "claude" {
		t.Errorf("SourceClient = %q, want %q", decoded.SourceClient, "claude")
	}
}

func TestHandleRequestBroadcastsMessageReceived(t *testing.T) {
	msgBus := bus.New(nil, slogDiscardLogger())
	loop := NewAgentLoop("test-session", "/tmp")
	handler := NewChatHandler(loop, nil, msgBus, slogDiscardLogger())

	// Subscribe to chat.message.received to verify broadcast
	sub := msgBus.Subscribe("test-handler", "chat.message.received")
	defer msgBus.Unsubscribe(sub)

	// Build a chat request with source_client and call handleRequest directly
	payload, _ := json.Marshal(ChatRequest{
		Message:        "hello from claude",
		ConversationID: "conv-test",
		SourceClient:   "claude",
	})
	reqMsg := &models.BusMessage{
		ID:        "req-1",
		Type:      models.MessageTypeRequest,
		Source:    "test",
		Timestamp: time.Now().UTC(),
		Payload:   payload,
	}

	// Call handleRequest directly (not through bus subscription)
	// so we don't need a fully wired AgentLoop for RunOnce.
	// Note: handleRequest will call RunOnce which may fail without LLM client,
	// but the broadcast happens before that point.
	handler.handleRequest(context.Background(), reqMsg)

	// Wait for broadcast
	select {
	case msg := <-sub.Channel:
		var event map[string]any
		if err := json.Unmarshal(msg.Payload, &event); err != nil {
			t.Fatalf("unmarshal event: %v", err)
		}
		if event["source_client"] != "claude" {
			t.Errorf("source_client = %v, want claude", event["source_client"])
		}
		if event["content"] != "hello from claude" {
			t.Errorf("content = %v, want 'hello from claude'", event["content"])
		}
		if event["session_id"] != "conv-test" {
			t.Errorf("session_id = %v, want 'conv-test'", event["session_id"])
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for chat.message.received broadcast")
	}
}

func TestHandleRequestNoBroadcastWithoutSourceClient(t *testing.T) {
	msgBus := bus.New(nil, slogDiscardLogger())
	loop := NewAgentLoop("test-session", "/tmp")
	handler := NewChatHandler(loop, nil, msgBus, slogDiscardLogger())

	// Subscribe to chat.message.received
	sub := msgBus.Subscribe("test-handler", "chat.message.received")
	defer msgBus.Unsubscribe(sub)

	// Build a chat request WITHOUT source_client
	payload, _ := json.Marshal(ChatRequest{
		Message:        "hello world",
		ConversationID: "conv-no-source",
	})
	reqMsg := &models.BusMessage{
		ID:        "req-2",
		Type:      models.MessageTypeRequest,
		Source:    "test",
		Timestamp: time.Now().UTC(),
		Payload:   payload,
	}

	handler.handleRequest(context.Background(), reqMsg)

	// Should NOT receive a broadcast
	select {
	case msg := <-sub.Channel:
		t.Errorf("unexpected broadcast when source_client is empty: %+v", msg)
	case <-time.After(200 * time.Millisecond):
		// Expected: no broadcast
	}
}

// Bughunt (2026-11-23): a THREAD-scoped id sent in session_id must NOT be
// rewritten to the parent session's base conversation id. The canonical
// identity mapping (handleRequest, C-1) resolves req.SessionID through
// session.ResolveThreadConversationID, which unwraps
// '<conv>-thread-<topic>-<n>' to the base conv id — collapsing the
// thread's LLM continuity lane and contradicting the mapping comment's
// own contract. Observed via the chat.processing event's conversation_id
// (published right after the canonical mapping).
func TestHandleRequestThreadScopedSessionIDKeepsThreadIdentity(t *testing.T) {
	msgBus := bus.New(nil, slogDiscardLogger())
	loop := NewAgentLoop("test-session", "/tmp")
	handler := NewChatHandler(loop, nil, msgBus, slogDiscardLogger())

	const baseConv = "conv-base"
	threadID := baseConv + session.ThreadIDSeparator + "general-1"
	store := &stubSessionStore{
		sessions: map[string]*session.Session{
			baseConv: {ID: "session-primary", ConversationID: baseConv},
		},
	}
	handler.SetSessionStore(store)

	sub := msgBus.Subscribe("test-thread-id", "chat.processing")
	defer msgBus.Unsubscribe(sub)

	payload, _ := json.Marshal(ChatRequest{
		Message:        "hello thread",
		SessionID:      threadID,
		ConversationID: threadID,
	})
	reqMsg := &models.BusMessage{
		ID:        "req-thread",
		Type:      models.MessageTypeRequest,
		Source:    "test",
		Timestamp: time.Now().UTC(),
		Payload:   payload,
	}

	handler.handleRequest(context.Background(), reqMsg)

	select {
	case msg := <-sub.Channel:
		var event map[string]any
		if err := json.Unmarshal(msg.Payload, &event); err != nil {
			t.Fatalf("unmarshal event: %v", err)
		}
		if event["conversation_id"] != threadID {
			t.Errorf("conversation_id = %v, want the thread-scoped id %q (thread identity collapsed to the parent session)",
				event["conversation_id"], threadID)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for chat.processing")
	}
}

func TestChatVisibilityEventTypes(t *testing.T) {
	if AgentEventChatMessageReceived != "chat_message_received" {
		t.Errorf("AgentEventChatMessageReceived = %q, want %q", AgentEventChatMessageReceived, "chat_message_received")
	}
	if AgentEventChatClientDisconnected != "chat_client_disconnected" {
		t.Errorf("AgentEventChatClientDisconnected = %q, want %q", AgentEventChatClientDisconnected, "chat_client_disconnected")
	}
}

// TestRouteToAgent_NilIntentRegression verifies that RouteToAgent returns an
// error instead of panicking when result.Intent is nil. This was the root
// cause of a SIGSEGV when ClassifyAndRoute returned a DispatchResult with no
// Intent (e.g., clarification results from ambiguous model directives).
func TestRouteToAgent_NilIntentRegression(t *testing.T) {
	d := &Dispatcher{
		logger: slogDiscardLogger(),
	}

	// nil result
	_, err := d.RouteToAgent(context.Background(), nil, "conv-test")
	if err == nil {
		t.Fatal("expected error for nil result, got nil")
	}

	// non-nil result but nil Intent
	result := &DispatchResult{
		AgentID: "chat",
	}
	_, err = d.RouteToAgent(context.Background(), result, "conv-test")
	if err == nil {
		t.Fatal("expected error for nil intent, got nil")
	}
}

// stubSessionStore is a minimal SessionStoreReader for testing.
type stubSessionStore struct {
	sessions map[string]*session.Session
}

func (s *stubSessionStore) Get(id string) *session.Session {
	return s.sessions[id]
}

func (s *stubSessionStore) GetByConversationID(conversationID string) *session.Session {
	for _, sess := range s.sessions {
		if sess.ConversationID == conversationID {
			return sess
		}
	}
	return nil
}

func TestChatHandler_SessionLoop_FallsBackToSingleton_WhenManagerNil(t *testing.T) {
	singletonLoop := NewAgentLoop("singleton", "/tmp")
	h := NewChatHandler(singletonLoop, nil, nil, slogDiscardLogger())

	got := h.sessionLoop("any-session")
	if got != singletonLoop {
		t.Error("expected singleton loop when manager is nil")
	}
}

func TestChatHandler_SessionLoop_FallsBackToSingleton_WhenSessionStoreNil(t *testing.T) {
	singletonLoop := NewAgentLoop("singleton", "/tmp")
	h := NewChatHandler(singletonLoop, nil, nil, slogDiscardLogger())
	// Set a manager but no session store
	mgr := NewManager(ManagerConfig{})
	h.SetAgentLoopManager(mgr)

	got := h.sessionLoop("any-session")
	if got != singletonLoop {
		t.Error("expected singleton loop when session store is nil")
	}
}

func TestChatHandler_SessionLoop_FallsBackToSingleton_WhenSessionUnknown(t *testing.T) {
	singletonLoop := NewAgentLoop("singleton", "/tmp")
	h := NewChatHandler(singletonLoop, nil, nil, slogDiscardLogger())

	store := &stubSessionStore{sessions: map[string]*session.Session{}}
	h.SetSessionStore(store)
	mgr := NewManager(ManagerConfig{})
	h.SetAgentLoopManager(mgr)

	got := h.sessionLoop("unknown-session")
	if got != singletonLoop {
		t.Error("expected singleton loop when session is unknown")
	}
}

func TestChatHandler_SessionLoop_FallsBackToSingleton_WhenNoProjectPath(t *testing.T) {
	singletonLoop := NewAgentLoop("singleton", "/tmp")
	h := NewChatHandler(singletonLoop, nil, nil, slogDiscardLogger())

	store := &stubSessionStore{
		sessions: map[string]*session.Session{
			"sess-no-project": {ID: "sess-no-project", ProjectPath: ""},
		},
	}
	h.SetSessionStore(store)
	mgr := NewManager(ManagerConfig{})
	h.SetAgentLoopManager(mgr)

	got := h.sessionLoop("sess-no-project")
	if got != singletonLoop {
		t.Error("expected singleton loop when session has no project path")
	}
}

func TestChatHandler_SessionLoop_ReturnsSessionScopedLoop(t *testing.T) {
	singletonLoop := NewAgentLoop("singleton", "/tmp")
	h := NewChatHandler(singletonLoop, nil, nil, slogDiscardLogger())

	const sessionID = "sess-with-project"
	const projectPath = "/repos/myproject"
	store := &stubSessionStore{
		sessions: map[string]*session.Session{
			sessionID: {ID: sessionID, ConversationID: sessionID, ProjectPath: projectPath},
		},
	}
	h.SetSessionStore(store)
	mgr := NewManager(ManagerConfig{})
	h.SetAgentLoopManager(mgr)

	got := h.sessionLoop(sessionID)
	if got == nil {
		t.Fatal("expected non-nil loop")
	}
	if got == singletonLoop {
		t.Fatal("expected session-scoped loop, got singleton")
	}
	if got.GetSessionID() != sessionID {
		t.Errorf("GetSessionID() = %q, want %q", got.GetSessionID(), sessionID)
	}
	if got.GetWorkingDir() != projectPath {
		t.Errorf("GetWorkingDir() = %q, want %q", got.GetWorkingDir(), projectPath)
	}
}

func TestChatHandler_SessionLoop_CachesLoopAcrossCalls(t *testing.T) {
	singletonLoop := NewAgentLoop("singleton", "/tmp")
	h := NewChatHandler(singletonLoop, nil, nil, slogDiscardLogger())

	const sessionID = "sess-cache"
	const projectPath = "/repos/cached"
	store := &stubSessionStore{
		sessions: map[string]*session.Session{
			sessionID: {ID: sessionID, ConversationID: sessionID, ProjectPath: projectPath},
		},
	}
	h.SetSessionStore(store)
	mgr := NewManager(ManagerConfig{})
	h.SetAgentLoopManager(mgr)

	first := h.sessionLoop(sessionID)
	second := h.sessionLoop(sessionID)
	if first != second {
		t.Error("expected the same loop instance on repeated calls (cached by manager)")
	}
}

// Bughunt (2026-11-23) scopedLoops cache pins:
//   - concurrent misses for one conversation must not orphan a loop
//     (build-and-swap now runs under one scopedLoopsMu hold);
//   - ChatHandler.Stop closes every cached scoped loop (previously they
//     accumulated unclosed for the handler's lifetime).
func TestChatHandler_ScopedLoopsConcurrentMissNoOrphan(t *testing.T) {
	singletonLoop := NewAgentLoop("singleton", "/tmp")
	h := NewChatHandler(singletonLoop, nil, nil, slogDiscardLogger())

	const convID = "conv-scoped-race"
	const workDir = "/repos/scoped"

	const n = 16
	loops := make([]*AgentLoop, n)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			loops[idx] = h.scopedChatLoop(convID, workDir, nil)
		}(i)
	}
	wg.Wait()

	h.scopedLoopsMu.Lock()
	cached, ok := h.scopedLoops[convID]
	h.scopedLoopsMu.Unlock()
	if !ok || cached == nil {
		t.Fatal("no cached loop after concurrent misses")
	}
	for i, l := range loops {
		if l == nil {
			t.Fatalf("caller %d got a nil loop", i)
		}
		if l != cached {
			t.Fatalf("caller %d got an orphaned loop (build-and-swap race): %p != cached %p", i, l, cached)
		}
	}

	// Stop closes every cached scoped loop.
	if err := h.Stop(t.Context()); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if !cached.closed.Load() {
		t.Fatal("cached scoped loop not closed after Stop")
	}
	h.scopedLoopsMu.Lock()
	remaining := len(h.scopedLoops)
	h.scopedLoopsMu.Unlock()
	if remaining != 0 {
		t.Fatalf("scopedLoops not drained by Stop: %d entries remain", remaining)
	}
}

// A workingDir change replaces (and closes) the cached loop, and the cache
// keeps exactly one entry for the conversation.
func TestChatHandler_ScopedLoopsWorkingDirChangeClosesStale(t *testing.T) {
	singletonLoop := NewAgentLoop("singleton", "/tmp")
	h := NewChatHandler(singletonLoop, nil, nil, slogDiscardLogger())
	defer func() {
		if err := h.Stop(t.Context()); err != nil {
			t.Fatalf("Stop: %v", err)
		}
	}()

	const convID = "conv-scoped-replace"
	first := h.scopedChatLoop(convID, "/repos/a", nil)
	if first == nil {
		t.Fatal("first scopedChatLoop returned nil")
	}
	second := h.scopedChatLoop(convID, "/repos/b", nil)
	if second == nil {
		t.Fatal("second scopedChatLoop returned nil")
	}
	if second == first {
		t.Fatal("workingDir change returned the stale cached loop")
	}
	if !first.closed.Load() {
		t.Fatal("stale loop not closed on workingDir change")
	}
	if second.GetWorkingDir() != "/repos/b" {
		t.Errorf("replacement workingDir = %q, want /repos/b", second.GetWorkingDir())
	}
	h.scopedLoopsMu.Lock()
	count := len(h.scopedLoops)
	h.scopedLoopsMu.Unlock()
	if count != 1 {
		t.Fatalf("scopedLoops holds %d entries, want 1", count)
	}
}

// Bughunt residual 5b (2026-11-23): a workingDir change while a turn is
// IN FLIGHT on the stale loop must NOT close it inline — Close's rewake/
// teardown can disturb the running turn. The close is deferred to a bounded
// waiter that fires as soon as the turn marker clears.
func TestChatHandler_ScopedLoopsInFlightStaleCloseDeferred(t *testing.T) {
	singletonLoop := NewAgentLoop("singleton", "/tmp")
	h := NewChatHandler(singletonLoop, nil, nil, slogDiscardLogger())
	defer func() {
		if err := h.Stop(t.Context()); err != nil {
			t.Fatalf("Stop: %v", err)
		}
	}()

	const convID = "conv-scoped-inflight"
	first := h.scopedChatLoop(convID, "/repos/a", nil)
	if first == nil {
		t.Fatal("first scopedChatLoop returned nil")
	}

	// Simulate a live turn: RunOnceWithParts holds isActive for the turn's
	// duration; the test arms the same marker directly.
	first.SetActive(true)

	second := h.scopedChatLoop(convID, "/repos/b", nil)
	if second == nil {
		t.Fatal("second scopedChatLoop returned nil")
	}
	if first.closed.Load() {
		t.Fatal("stale loop with an in-flight turn was closed inline; Close must be deferred until the turn ends")
	}

	// The turn ends: the deferred waiter must close the stale loop.
	first.SetActive(false)
	deadline := time.Now().Add(3 * time.Second)
	for !first.closed.Load() && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if !first.closed.Load() {
		t.Fatal("stale loop never closed after the in-flight turn ended")
	}
	// The replacement stays live and cached.
	if second.closed.Load() {
		t.Fatal("replacement loop was closed by the deferred waiter")
	}
	h.scopedLoopsMu.Lock()
	cached := h.scopedLoops[convID]
	h.scopedLoopsMu.Unlock()
	if cached != second {
		t.Fatalf("cache holds %p, want the replacement %p", cached, second)
	}
}

func TestChatHandler_SetAgentLoopManager_NilSafe(t *testing.T) {
	h := NewChatHandler(nil, nil, nil, slogDiscardLogger())
	h.SetAgentLoopManager(nil) // should not panic
	if h.loopManager != nil {
		t.Error("loopManager should remain nil after SetAgentLoopManager(nil)")
	}
}

func TestChatHandler_SetSessionStore_NilSafe(t *testing.T) {
	h := NewChatHandler(nil, nil, nil, slogDiscardLogger())
	h.SetSessionStore(nil) // should not panic
	if h.sessionStore != nil {
		t.Error("sessionStore should remain nil after SetSessionStore(nil)")
	}
}

// TestChatHandler_SessionLoop_DistinctSessionAndConversationIDs reproduces the
// production bug where a session's primary ID differs from its conversation ID.
// Before the fix, sessionLoop called Get(conversationID) which looked up by
// primary key and returned nil, silently falling back to the singleton loop
// with workingDir="" — causing the agent to resolve the daemon's own CWD.
func TestChatHandler_SessionLoop_DistinctSessionAndConversationIDs(t *testing.T) {
	singletonLoop := NewAgentLoop("singleton", "/tmp")
	h := NewChatHandler(singletonLoop, nil, nil, slogDiscardLogger())

	const (
		sessionID      = "session-abc123"
		conversationID = "conv-xyz789"
		projectPath    = "/repos/rebellion-the-game"
	)
	store := &stubSessionStore{
		sessions: map[string]*session.Session{
			sessionID: {ID: sessionID, ConversationID: conversationID, ProjectPath: projectPath},
		},
	}
	h.SetSessionStore(store)
	mgr := NewManager(ManagerConfig{})
	h.SetAgentLoopManager(mgr)

	// The dispatcher/handler pass conversationID, not sessionID.
	got := h.sessionLoop(conversationID)
	if got == nil {
		t.Fatal("expected non-nil loop")
	}
	if got == singletonLoop {
		t.Fatal("expected session-scoped loop, got singleton — session lookup by conversation ID failed")
	}
	if got.GetWorkingDir() != projectPath {
		t.Errorf("GetWorkingDir() = %q, want %q", got.GetWorkingDir(), projectPath)
	}
}

// TestChatHandler_BestStepResult covers bestStepResult selection: nil steps,
// empty results, preference for done (completed/approved) steps, and
// highest-sequence-wins ordering.
func TestChatHandler_BestStepResult(t *testing.T) {
	tests := []struct {
		name  string
		steps []*task.TaskStep
		want  string
	}{
		{"nil steps", nil, ""},
		{"empty results", []*task.TaskStep{{State: task.StepCompleted}}, ""},
		{"picks completed result", []*task.TaskStep{
			{State: task.StepCompleted, Result: ""},
			{State: task.StepApproved, Result: "I created water_reminder.py for you. Run it with python3."},
		}, "I created water_reminder.py for you. Run it with python3."},
		{"highest sequence wins", []*task.TaskStep{
			{Sequence: 0, State: task.StepApproved, Result: "first"},
			{Sequence: 1, State: task.StepApproved, Result: "second"},
		}, "second"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := bestStepResult(tc.steps)
			if got != tc.want {
				t.Errorf("bestStepResult = %q, want %q", got, tc.want)
			}
		})
	}
}

// newTestChatHandlerWithStores builds a ChatHandler wired to a real sqlite
// task store and step store in a temp dir (mirrors newTestTaskAndStepStore
// from handoff_test.go — the task store creates both tables in the same DB;
// the step store gets its own connection to the same file so both stores
// see each other's data).
func newTestChatHandlerWithStores(t *testing.T) *ChatHandler {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "tasks.db")
	taskStore, err := task.NewStore(dbPath, nil)
	if err != nil {
		t.Fatalf("failed to create task store: %v", err)
	}
	t.Cleanup(func() { taskStore.Close() })

	db, err := sql.Open("sqlite", dbPath+"?_journal_mode=WAL&_busy_timeout=5000")
	if err != nil {
		t.Fatalf("failed to open db for step store: %v", err)
	}
	t.Cleanup(func() { db.Close() })

	stepStore, err := task.NewStepStore(db, nil)
	if err != nil {
		t.Fatalf("failed to create step store: %v", err)
	}

	h := NewChatHandler(nil, nil, nil, slogDiscardLogger())
	h.SetTaskStore(taskStore)
	h.SetStepStore(stepStore)
	return h
}

// seedCompletedTaskWithStepResult creates a completed task with a single
// approved step whose Result is the given user-facing reply.
func seedCompletedTaskWithStepResult(t *testing.T, h *ChatHandler, result string) string {
	t.Helper()
	taskStore := h.taskStore
	stepStore := h.stepStore

	tk := task.NewTask("sync reply task", "seed task for waitForTaskCompletion")
	tk.State = task.StateCompleted
	if err := taskStore.Create(tk); err != nil {
		t.Fatalf("failed to create task: %v", err)
	}

	step := task.NewTaskStep(tk.ID, "summarize result", 0)
	step.State = task.StepApproved
	step.Result = result
	if err := stepStore.Create(step); err != nil {
		t.Fatalf("failed to create step: %v", err)
	}
	return tk.ID
}

// TestChatHandler_WaitForTaskCompletion_ReturnsStepResult verifies that the
// sync reply carries the terminal step's real Result text instead of the
// "Task <id> completed." stub.
func TestChatHandler_WaitForTaskCompletion_ReturnsStepResult(t *testing.T) {
	h := newTestChatHandlerWithStores(t)
	want := "I created water_reminder.py. Run: python3 water_reminder.py"
	taskID := seedCompletedTaskWithStepResult(t, h, want)

	reply := h.waitForTaskCompletion(context.Background(), taskID)

	if reply != want {
		t.Errorf("reply = %q, want the step result text %q", reply, want)
	}
	if reply == fmt.Sprintf("Task %s completed.", taskID) {
		t.Fatal("reply is the task-ID stub — regression")
	}
}

// TestChatHandler_WaitForTaskCompletion_StubGuard guards the sync-reply
// stub: a completed task with a non-empty step Result must never yield the
// "Task <id> completed." stub. The stub is acceptable only when the steps
// carry no usable result text (empty-result case) or the step store is
// unreadable (store-error case — per the leaf Notes, the handler logs Debug
// and falls through to the stub, same as before this change).
func TestChatHandler_WaitForTaskCompletion_StubGuard(t *testing.T) {
	const realResult = "Refactored auth middleware. All 42 tests pass."

	t.Run("real step result never yields stub", func(t *testing.T) {
		h := newTestChatHandlerWithStores(t)
		taskID := seedCompletedTaskWithStepResult(t, h, realResult)

		reply := h.waitForTaskCompletion(context.Background(), taskID)

		if reply != realResult {
			t.Errorf("reply = %q, want %q", reply, realResult)
		}
		if reply == fmt.Sprintf("Task %s completed.", taskID) {
			t.Error("reply is the task-ID stub despite a non-empty step Result")
		}
	})

	t.Run("empty step results yield stub", func(t *testing.T) {
		h := newTestChatHandlerWithStores(t)
		taskID := seedCompletedTaskWithStepResult(t, h, "")

		reply := h.waitForTaskCompletion(context.Background(), taskID)

		if reply != fmt.Sprintf("Task %s completed.", taskID) {
			t.Errorf("reply = %q, want the stub as last-resort fallback", reply)
		}
	})

	t.Run("store error falls back to stub without panic", func(t *testing.T) {
		dbPath := filepath.Join(t.TempDir(), "tasks.db")
		taskStore, err := task.NewStore(dbPath, nil)
		if err != nil {
			t.Fatalf("failed to create task store: %v", err)
		}
		t.Cleanup(func() { taskStore.Close() })

		db, err := sql.Open("sqlite", dbPath+"?_journal_mode=WAL&_busy_timeout=5000")
		if err != nil {
			t.Fatalf("failed to open db for step store: %v", err)
		}
		stepStore, err := task.NewStepStore(db, nil)
		if err != nil {
			t.Fatalf("failed to create step store: %v", err)
		}
		// Close the underlying DB so ListByTaskID errors at poll time.
		db.Close()

		h := NewChatHandler(nil, nil, nil, slogDiscardLogger())
		h.SetTaskStore(taskStore)
		h.SetStepStore(stepStore)

		tk := task.NewTask("sync reply task", "seed task for waitForTaskCompletion")
		tk.State = task.StateCompleted
		if err := taskStore.Create(tk); err != nil {
			t.Fatalf("failed to create task: %v", err)
		}

		reply := h.waitForTaskCompletion(context.Background(), tk.ID)

		if reply != fmt.Sprintf("Task %s completed.", tk.ID) {
			t.Errorf("reply = %q, want the stub fallback on store error", reply)
		}
	})
}

// TestChatHandler_RecordExchangeInSessionConv verifies that the task-path
// recorder writes both sides of the exchange into the SESSION conversation:
// user entry with the request text, assistant entry with the reply text,
// no assistant entry when the reply is empty, no duplication when called
// again for the same exchange, and full nil-safety.
func TestChatHandler_RecordExchangeInSessionConv(t *testing.T) {
	t.Run("records_user_and_assistant_entries", func(t *testing.T) {
		h := NewChatHandler(nil, nil, nil, slogDiscardLogger())
		loop := NewAgentLoop("test-session", "/tmp")
		h.loop = loop

		h.recordExchangeInSessionConv("conv-rec", "fix the build", "done: build green")

		conv := h.loop.SessionConversation("conv-rec")
		msgs := conv.GetMessages()
		if len(msgs) != 2 {
			t.Fatalf("conversation has %d messages, want 2 (user+assistant)", len(msgs))
		}
		if msgs[0].Role != llm.RoleUser || msgs[0].Content != "fix the build" {
			t.Errorf("msgs[0] = {%s %q}, want {user %q}", msgs[0].Role, msgs[0].Content, "fix the build")
		}
		if msgs[1].Role != llm.RoleAssistant || msgs[1].Content != "done: build green" {
			t.Errorf("msgs[1] = {%s %q}, want {assistant %q}", msgs[1].Role, msgs[1].Content, "done: build green")
		}
	})

	t.Run("empty_reply_no_assistant_entry", func(t *testing.T) {
		h := NewChatHandler(nil, nil, nil, slogDiscardLogger())
		h.loop = NewAgentLoop("test-session", "/tmp")

		h.recordExchangeInSessionConv("conv-empty", "fix the build", "")

		msgs := h.loop.SessionConversation("conv-empty").GetMessages()
		if len(msgs) != 1 {
			t.Fatalf("conversation has %d messages, want 1 (user only)", len(msgs))
		}
		if msgs[0].Role != llm.RoleUser {
			t.Errorf("msgs[0].Role = %q, want user", msgs[0].Role)
		}
	})

	t.Run("no_duplicate_on_second_call", func(t *testing.T) {
		h := NewChatHandler(nil, nil, nil, slogDiscardLogger())
		h.loop = NewAgentLoop("test-session", "/tmp")

		h.recordExchangeInSessionConv("conv-dup", "fix the build", "done")
		h.recordExchangeInSessionConv("conv-dup", "fix the build", "done")

		msgs := h.loop.SessionConversation("conv-dup").GetMessages()
		if len(msgs) != 2 {
			t.Fatalf("conversation has %d messages after repeat call, want 2 (no double-record)", len(msgs))
		}
	})

	t.Run("separate_exchanges_both_recorded", func(t *testing.T) {
		h := NewChatHandler(nil, nil, nil, slogDiscardLogger())
		h.loop = NewAgentLoop("test-session", "/tmp")

		h.recordExchangeInSessionConv("conv-multi", "turn one", "reply one")
		h.recordExchangeInSessionConv("conv-multi", "turn two", "reply two")

		msgs := h.loop.SessionConversation("conv-multi").GetMessages()
		if len(msgs) != 4 {
			t.Fatalf("conversation has %d messages after two distinct exchanges, want 4", len(msgs))
		}
		if msgs[2].Content != "turn two" || msgs[3].Content != "reply two" {
			t.Errorf("second exchange not appended in order: %q / %q", msgs[2].Content, msgs[3].Content)
		}
	})

	t.Run("nil_loop_no_panic", func(t *testing.T) {
		h := NewChatHandler(nil, nil, nil, slogDiscardLogger())
		h.recordExchangeInSessionConv("conv-nil", "msg", "reply") // must not panic
	})

	t.Run("empty_conversation_id_no_panic", func(t *testing.T) {
		h := NewChatHandler(nil, nil, nil, slogDiscardLogger())
		h.loop = NewAgentLoop("test-session", "/tmp")
		h.recordExchangeInSessionConv("", "msg", "reply") // must not panic
	})
}

// TestChatResponse_ProvenanceMeta_Marshal verifies the additive Meta field
// serializes under the "meta" JSON key and round-trips (leaf 01 of
// classifier-observability).
func TestChatResponse_ProvenanceMeta_Marshal(t *testing.T) {
	resp := ChatResponse{
		Reply:          "did the thing",
		ConversationID: "conv-prov",
		Meta: map[string]string{
			"classification_method": "llm",
			"classification_model":  "agnes/glm",
			"ambiguity":             "0.80",
			"session_digest_used":   "true",
		},
	}

	data, err := json.Marshal(resp)
	if err != nil {
		t.Fatalf("Marshal failed: %v", err)
	}
	if !strings.Contains(string(data), `"meta":{`) {
		t.Errorf("marshaled response missing meta key: %s", data)
	}

	var decoded ChatResponse
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatalf("Unmarshal failed: %v", err)
	}
	if decoded.Meta["classification_method"] != "llm" ||
		decoded.Meta["classification_model"] != "agnes/glm" ||
		decoded.Meta["ambiguity"] != "0.80" ||
		decoded.Meta["session_digest_used"] != "true" {
		t.Errorf("Meta round-trip mismatch: %+v", decoded.Meta)
	}
}

// TestChatResponse_MetaOmittedWhenNil verifies meta is absent (not an empty
// object) when unclassified.
func TestChatResponse_MetaOmittedWhenNil(t *testing.T) {
	data, err := json.Marshal(ChatResponse{Reply: "hi", ConversationID: "c"})
	if err != nil {
		t.Fatalf("Marshal failed: %v", err)
	}
	if strings.Contains(string(data), "meta") {
		t.Errorf("meta key must be omitted when Meta is nil: %s", data)
	}
}

// ambiguousAnalysisResponse returns a chat completion whose content is a
// valid analysis JSON with ambiguity 0.9 (above the 0.6 default threshold),
// forcing the clarification path.
func ambiguousAnalysisResponse() string {
	b, _ := json.Marshal(map[string]any{
		"choices": []map[string]any{
			{"message": map[string]any{"role": "assistant", "content": `{"goal":"do something","ambiguity":0.9,"scope":"broad","category":"other","suggested_questions":["what?"],"confidence":0.9}`}},
		},
	})
	return string(b)
}

// TestHandleRequest_ProvenanceMetaOnClassifiedReply drives the full
// classified reply path through handleRequest -> ClassifyAndRoute -> analyzer
// (httptest failover to the secondary alias candidate) -> clarification
// result -> chat.response. The reply must carry provenance metadata from the
// analyzer's TrueAnalysis (ambiguity + digest usage); method/model stay empty
// because no classifier branch served this intent — honest provenance.
func TestHandleRequest_ProvenanceMetaOnClassifiedReply(t *testing.T) {
	msgBus := bus.New(nil, slogDiscardLogger())

	_, _, primaryCfg, secondaryCfg := failoverTestServers(
		t, emptyContentResponse(), ambiguousAnalysisResponse())
	resolver := newFailoverResolver(t, primaryCfg, secondaryCfg)

	dispatcher := NewDispatcher(DispatcherConfig{
		ClassifierClient:      llm.NewClient(primaryCfg),
		ClassifierModel:       "primary",
		ClassifierModelConfig: primaryCfg,
		Resolver:              resolver,
	})

	handler := NewChatHandler(nil, dispatcher, msgBus, slogDiscardLogger())

	sub := msgBus.Subscribe("prov-test", "chat.response")
	defer msgBus.Unsubscribe(sub)

	payload, _ := json.Marshal(ChatRequest{
		Message:        "what are your capabilities",
		ConversationID: "conv-prov-meta",
	})
	reqMsg := &models.BusMessage{
		ID:        "prov-req-1",
		Type:      models.MessageTypeRequest,
		Source:    "test",
		Timestamp: time.Now().UTC(),
		Payload:   payload,
	}

	handler.handleRequest(context.Background(), reqMsg)

	select {
	case msg := <-sub.Channel:
		var resp ChatResponse
		if err := json.Unmarshal(msg.Payload, &resp); err != nil {
			t.Fatalf("unmarshal chat.response: %v", err)
		}
		if resp.Error != "" {
			t.Fatalf("unexpected error response: %s", resp.Error)
		}
		if resp.Meta == nil {
			t.Fatal("classified reply missing Meta entirely")
		}
		if _, ok := resp.Meta["classification_method"]; !ok {
			t.Errorf("classification_method key missing: %+v", resp.Meta)
		}
		if resp.Meta["ambiguity"] != "0.90" {
			t.Errorf("ambiguity = %q, want 0.90", resp.Meta["ambiguity"])
		}
		if resp.Meta["session_digest_used"] != "true" {
			t.Errorf("session_digest_used = %q, want true", resp.Meta["session_digest_used"])
		}
		if resp.Meta["classification_model"] != "" {
			t.Errorf("classification_model = %q, want empty (no classifier branch served this intent)", resp.Meta["classification_model"])
		}
		if resp.Reply == "" {
			t.Error("reply text must be unchanged (non-empty)")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for chat.response")
	}
}

// TestHandleRequest_ProvenanceMetaOmittedOnUnclassified verifies the direct
// mode contract: no dispatcher → no Intent → Meta omitted entirely.
func TestHandleRequest_ProvenanceMetaOmittedOnUnclassified(t *testing.T) {
	msgBus := bus.New(nil, slogDiscardLogger())
	loop := NewAgentLoop("test-session", "/tmp")
	handler := NewChatHandler(loop, nil, msgBus, slogDiscardLogger())

	sub := msgBus.Subscribe("prov-test-nil", "chat.response")
	defer msgBus.Unsubscribe(sub)

	payload, _ := json.Marshal(ChatRequest{
		Message:        "hello from claude",
		ConversationID: "conv-prov-nil",
		SourceClient:   "claude",
	})
	reqMsg := &models.BusMessage{
		ID:        "prov-req-2",
		Type:      models.MessageTypeRequest,
		Source:    "test",
		Timestamp: time.Now().UTC(),
		Payload:   payload,
	}

	handler.handleRequest(context.Background(), reqMsg)

	select {
	case msg := <-sub.Channel:
		var raw map[string]json.RawMessage
		if err := json.Unmarshal(msg.Payload, &raw); err != nil {
			t.Fatalf("unmarshal chat.response: %v", err)
		}
		if _, ok := raw["meta"]; ok {
			t.Errorf("meta key present on unclassified reply: %s", msg.Payload)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for chat.response")
	}
}

// TestHandleRequest_WorkerTerminalStateHoldsWorkersMu pins issue 4: the
// chat request path used to assign worker.State and worker.LastActivity
// after registerWorker with no workersMu. handleAgentProgress writes those
// same fields under the lock, and GetWorkers copies the struct under
// RLock. The request path must mutate under workersMu, copy, unlock, then
// publish the copy — a live pointer races json.Marshal in
// publishWorkerEvent.
//
// The AST half fails without -race if the writes move back inline or the
// lock drops. The hammer half is what `go test -race` actually flags.
func TestHandleRequest_WorkerTerminalStateHoldsWorkersMu(t *testing.T) {
	pinWorkerTerminalStateLocked(t)

	t.Run("request path publishes terminal snapshot", func(t *testing.T) {
		msgBus := bus.New(nil, slogDiscardLogger())
		loop := NewAgentLoop("lock-pin", "/tmp")
		h := NewChatHandler(loop, nil, msgBus, slogDiscardLogger())
		sub := msgBus.Subscribe("lock-pin", "chat.worker.error")
		defer msgBus.Unsubscribe(sub)

		payload, err := json.Marshal(ChatRequest{
			Message:        "hi",
			ConversationID: "conv-lock-wire",
		})
		if err != nil {
			t.Fatal(err)
		}
		h.handleRequest(context.Background(), &models.BusMessage{
			ID:      "req-lock-wire",
			Type:    models.MessageTypeRequest,
			Payload: payload,
		})

		select {
		case msg := <-sub.Channel:
			var got Worker
			if err := json.Unmarshal(msg.Payload, &got); err != nil {
				t.Fatalf("unmarshal worker event: %v", err)
			}
			if got.State != string(MessageTypeError) {
				t.Fatalf("published state = %q, want %q", got.State, MessageTypeError)
			}
			if got.LastActivity.IsZero() {
				t.Fatal("published LastActivity is zero")
			}
			if got.ConversationID != "conv-lock-wire" {
				t.Fatalf("conversation_id = %q, want conv-lock-wire", got.ConversationID)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("timed out waiting for chat.worker.error")
		}
	})

	msgBus := bus.New(nil, slogDiscardLogger())
	h := NewChatHandler(nil, nil, msgBus, slogDiscardLogger())
	w := &Worker{
		ID:             "worker-lock-pin",
		ConversationID: "conv-lock-pin",
		RequestID:      "req-lock-pin",
		State:          "processing",
		StartTime:      time.Now(),
	}
	h.registerWorker(w)
	defer h.unregisterWorker(w.ID)

	progressPayload, err := json.Marshal(map[string]string{
		"conversation_id": w.ConversationID,
		"stage":           "executing",
		"detail":          "bash",
	})
	if err != nil {
		t.Fatal(err)
	}
	progressMsg := &models.BusMessage{Payload: progressPayload}

	var wg sync.WaitGroup
	stop := make(chan struct{})
	wg.Add(2)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-stop:
				return
			default:
				_ = h.GetWorkers()
			}
		}
	}()
	go func() {
		defer wg.Done()
		for {
			select {
			case <-stop:
				return
			default:
				h.handleAgentProgress(progressMsg)
			}
		}
	}()

	for i := range 200 {
		// Re-open the non-terminal window so handleAgentProgress keeps
		// writing the same fields the terminal update writes.
		h.workersMu.Lock()
		w.State = "processing"
		w.CurrentTool = ""
		h.workersMu.Unlock()

		failed := i%2 == 0
		snap := h.setWorkerTerminalState(w, failed)
		if snap == w {
			t.Fatal("terminal snapshot aliases the live worker")
		}
		want := ReportStatusCompleted
		topic := "chat.worker.completed"
		if failed {
			want = string(MessageTypeError)
			topic = "chat.worker.error"
		}
		if snap.State != want {
			t.Fatalf("snapshot state = %q, want %q", snap.State, want)
		}
		if snap.LastActivity.IsZero() {
			t.Fatal("snapshot LastActivity is zero")
		}
		if w.State != want {
			t.Fatalf("live state = %q, want %q", w.State, want)
		}
		// Publish the copy while readers and writers still run. Passing
		// the live pointer here races json.Marshal.
		h.publishWorkerEvent(topic, snap)
		snap.State = "mutated-snapshot"
		if w.State == "mutated-snapshot" {
			t.Fatal("mutating the snapshot wrote the live worker")
		}
	}

	close(stop)
	wg.Wait()
}

// pinWorkerTerminalStateLocked is the source half of the issue-4 pin.
// A behavioural test of the helper passes with the lock deleted unless
// -race is on; this fails either way if handleRequest assigns the fields
// itself, if the helper drops workersMu, or if a terminal publish still
// hands out the live worker pointer.
func pinWorkerTerminalStateLocked(t *testing.T) {
	t.Helper()
	_, caller, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	path := filepath.Join(filepath.Dir(caller), "handler.go")
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, path, nil, 0)
	if err != nil {
		t.Fatalf("parse handler.go: %v", err)
	}

	handleRequest := findHandlerFunc(t, file, "handleRequest")
	ast.Inspect(handleRequest.Body, func(n ast.Node) bool {
		as, ok := n.(*ast.AssignStmt)
		if !ok {
			return true
		}
		for _, lhs := range as.Lhs {
			sel, ok := lhs.(*ast.SelectorExpr)
			if !ok {
				continue
			}
			id, ok := sel.X.(*ast.Ident)
			if !ok || id.Name != "worker" {
				continue
			}
			if sel.Sel.Name == "State" || sel.Sel.Name == "LastActivity" {
				t.Fatalf("handleRequest assigns worker.%s directly; route it through setWorkerTerminalState under workersMu", sel.Sel.Name)
			}
		}
		return true
	})
	if !funcCalls(handleRequest, "setWorkerTerminalState") {
		t.Fatal("handleRequest must record terminal worker state via setWorkerTerminalState")
	}
	for _, call := range publishWorkerEventCalls(handleRequest) {
		topic, arg := workerEventCall(t, call)
		if topic != "chat.worker.error" && topic != "chat.worker.completed" {
			continue
		}
		if id, ok := arg.(*ast.Ident); ok && id.Name == "worker" {
			t.Fatalf("handleRequest publishes the live worker on %s; copy under workersMu, unlock, then publish the snapshot", topic)
		}
	}

	helper := findHandlerFunc(t, file, "setWorkerTerminalState")
	lockPos, unlockPos := workersMuLockSpan(t, helper)
	var sawActivity, sawState bool
	ast.Inspect(helper.Body, func(n ast.Node) bool {
		if callName(n) == "publishWorkerEvent" {
			t.Fatal("setWorkerTerminalState must not publish; unlock, then publish the snapshot")
		}
		as, ok := n.(*ast.AssignStmt)
		if !ok {
			return true
		}
		for _, lhs := range as.Lhs {
			sel, ok := lhs.(*ast.SelectorExpr)
			if !ok {
				continue
			}
			if sel.Sel.Name != "State" && sel.Sel.Name != "LastActivity" {
				continue
			}
			if as.Pos() <= lockPos || as.End() >= unlockPos {
				t.Fatalf("worker.%s write is outside workersMu (lock %s, unlock %s, write %s)",
					sel.Sel.Name, fset.Position(lockPos), fset.Position(unlockPos), fset.Position(as.Pos()))
			}
			switch sel.Sel.Name {
			case "LastActivity":
				sawActivity = true
			case "State":
				sawState = true
			}
		}
		return true
	})
	if !sawActivity || !sawState {
		t.Fatal("setWorkerTerminalState must assign LastActivity and State under workersMu")
	}
}

func findHandlerFunc(t *testing.T, file *ast.File, name string) *ast.FuncDecl {
	t.Helper()
	for _, d := range file.Decls {
		fn, ok := d.(*ast.FuncDecl)
		if ok && fn.Name.Name == name && fn.Recv != nil && fn.Body != nil {
			return fn
		}
	}
	t.Fatalf("func %s not found on a receiver in handler.go", name)
	return nil
}

func funcCalls(fn *ast.FuncDecl, name string) bool {
	found := false
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		if callName(n) == name {
			found = true
			return false
		}
		return true
	})
	return found
}

func callName(n ast.Node) string {
	call, ok := n.(*ast.CallExpr)
	if !ok {
		return ""
	}
	switch fun := call.Fun.(type) {
	case *ast.Ident:
		return fun.Name
	case *ast.SelectorExpr:
		return fun.Sel.Name
	default:
		return ""
	}
}

func publishWorkerEventCalls(fn *ast.FuncDecl) []*ast.CallExpr {
	var calls []*ast.CallExpr
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if ok && callName(call) == "publishWorkerEvent" {
			calls = append(calls, call)
		}
		return true
	})
	return calls
}

func workerEventCall(t *testing.T, call *ast.CallExpr) (string, ast.Expr) {
	t.Helper()
	if len(call.Args) < 2 {
		t.Fatal("publishWorkerEvent call missing args")
	}
	lit, ok := call.Args[0].(*ast.BasicLit)
	if !ok || lit.Kind != token.STRING {
		t.Fatal("publishWorkerEvent topic is not a string literal")
	}
	topic, err := strconv.Unquote(lit.Value)
	if err != nil {
		t.Fatalf("unquote topic: %v", err)
	}
	return topic, call.Args[1]
}

func workersMuLockSpan(t *testing.T, fn *ast.FuncDecl) (token.Pos, token.Pos) {
	t.Helper()
	var lockPos, unlockPos token.Pos
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		if isWorkersMuCall(n, "Lock") && lockPos == token.NoPos {
			lockPos = n.Pos()
		}
		if isWorkersMuCall(n, "Unlock") && unlockPos == token.NoPos {
			unlockPos = n.End()
		}
		return true
	})
	if lockPos == token.NoPos || unlockPos == token.NoPos || unlockPos <= lockPos {
		t.Fatal("setWorkerTerminalState must Lock and Unlock workersMu around the field writes")
	}
	return lockPos, unlockPos
}

func isWorkersMuCall(n ast.Node, method string) bool {
	call, ok := n.(*ast.CallExpr)
	if !ok {
		return false
	}
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != method {
		return false
	}
	inner, ok := sel.X.(*ast.SelectorExpr)
	return ok && inner.Sel.Name == "workersMu"
}

// leaseRenewFake satisfies the optional C-G2 sessionLeaseStore capability and
// records RenewLease calls for the per-iteration renewal pin.
type leaseRenewFake struct {
	calls []string
	err   error
}

func (f *leaseRenewFake) AcquireLease(context.Context, string, string, string, time.Duration) (session.ReleaseFunc, error) {
	return func() {}, nil
}

func (f *leaseRenewFake) LeaseHeldBy(context.Context, string, string) (string, time.Time, bool, error) {
	return "", time.Time{}, false, nil
}

func (f *leaseRenewFake) RenewLease(_ context.Context, sessionID, kind, holder string, _ time.Duration) error {
	f.calls = append(f.calls, sessionID+"|"+kind+"|"+holder)
	return f.err
}

func TestLeaseTurnRenewFromContext(t *testing.T) {
	if err := renewTurnLeaseFromContext(context.Background()); err != nil {
		t.Fatalf("renew without renewer = %v, want nil", err)
	}

	fake := &leaseRenewFake{}
	ctx := withTurnLeaseRenewer(context.Background(), &turnLeaseRenewer{
		store:     fake,
		sessionID: "session-lease-1",
		holder:    "4321:inst-x",
		ttl:       session.DefaultLeaseTTL,
	})
	if err := renewTurnLeaseFromContext(ctx); err != nil {
		t.Fatalf("renew with renewer = %v", err)
	}
	if len(fake.calls) != 1 || fake.calls[0] != "session-lease-1|turn|4321:inst-x" {
		t.Fatalf("RenewLease calls = %v, want one turn renewal for session-lease-1", fake.calls)
	}

	fake.err = session.ErrLeaseNotHeld
	if err := renewTurnLeaseFromContext(ctx); !errors.Is(err, session.ErrLeaseNotHeld) {
		t.Fatalf("renew error = %v, want ErrLeaseNotHeld propagated", err)
	}

	holder := session.ProcessLeaseHolder()
	if !strings.Contains(holder, ":") || !strings.Contains(holder, strconv.Itoa(os.Getpid())) {
		t.Errorf("ProcessLeaseHolder() = %q, want <pid>:<instance>", holder)
	}
}
