package rpc

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/bhodgens/meept/internal/agent"
	"github.com/bhodgens/meept/internal/bus"
	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/errcls"
)

// newTestQueueHandler creates a QueueHandler with a real AgentRegistry
// that has a MessageQueue registered for the given conversationID.
func newTestQueueHandler(t *testing.T, conversationID string) (*QueueHandler, *agent.AgentRegistry) {
	t.Helper()

	msgBus := bus.New(nil, nil)
	reg := agent.NewAgentRegistry(agent.RegistryConfig{
		MessageBus: msgBus,
		Queues: config.AgentQueuesConfig{
			MaxFollowUp: 20,
		},
	})

	q := agent.NewMessageQueue(
		agent.WithQueueBus(msgBus),
		agent.WithQueueAgentID("test"),
	)
	reg.RegisterActiveQueue(conversationID, q, nil)

	return NewQueueHandler(reg), reg
}

func TestQueueHandler_Steer_Success(t *testing.T) {
	t.Parallel()
	const convID = "conv-rpc-steer-ok"

	h, reg := newTestQueueHandler(t, convID)
	defer reg.Close()

	params := json.RawMessage(`{"message":"change approach","conversation_id":"` + convID + `","source":"cli"}`)
	result, err := h.handleSteer(context.Background(), params)
	if err != nil {
		t.Fatalf("handleSteer() error = %v", err)
	}

	resp, ok := result.(queueEnqueueResult)
	if !ok {
		t.Fatalf("expected queueEnqueueResult result, got %T", result)
	}
	if resp.Status != "queued" {
		t.Errorf("status = %v, want %q", resp.Status, "queued")
	}
	if resp.Queue != "steer" {
		t.Errorf("queue = %v, want %q", resp.Queue, "steer")
	}

	// Verify the message was actually steered.
	q, _ := reg.GetActiveQueue(convID)
	if !q.HasSteering() {
		t.Error("expected steering message in queue")
	}
}

func TestQueueHandler_Steer_NoRegistry(t *testing.T) {
	t.Parallel()

	h := NewQueueHandler(nil)

	params := json.RawMessage(`{"message":"test","conversation_id":"conv-42"}`)
	_, err := h.handleSteer(context.Background(), params)
	if err == nil {
		t.Fatal("expected error when registry is nil")
	}
	// The reg() helper returns "queue feature not enabled".
	if err.Error() != "queue feature not enabled" {
		t.Errorf("expected 'queue feature not enabled', got %v", err)
	}
}

func TestQueueHandler_Steer_MissingParams(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		params json.RawMessage
	}{
		{"empty params", json.RawMessage(`{}`)},
		{"missing conversation_id", json.RawMessage(`{"message":"test"}`)},
		{"missing message", json.RawMessage(`{"conversation_id":"conv-42"}`)},
		{"invalid json", json.RawMessage(`not json`)},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h, reg := newTestQueueHandler(t, "conv-42")
			defer reg.Close()

			_, err := h.handleSteer(context.Background(), tt.params)
			if err == nil {
				t.Fatal("expected error for invalid params")
			}
		})
	}
}

func TestQueueHandler_Steer_QueueNotFound(t *testing.T) {
	t.Parallel()

	msgBus := bus.New(nil, nil)
	reg := agent.NewAgentRegistry(agent.RegistryConfig{MessageBus: msgBus})
	defer reg.Close()
	h := NewQueueHandler(reg)

	params := json.RawMessage(`{"message":"test","conversation_id":"nonexistent"}`)
	_, err := h.handleSteer(context.Background(), params)
	if err == nil {
		t.Fatal("expected error when queue not found")
	}
	if !errors.Is(err, agent.ErrQueueNotFound) {
		t.Errorf("expected ErrQueueNotFound, got %v", err)
	}
}

func TestQueueHandler_Steer_QueueClosed(t *testing.T) {
	t.Parallel()
	const convID = "conv-steer-closed"

	msgBus := bus.New(nil, nil)
	reg := agent.NewAgentRegistry(agent.RegistryConfig{MessageBus: msgBus})
	defer reg.Close()

	q := agent.NewMessageQueue()
	reg.RegisterActiveQueue(convID, q, nil)
	// UnregisterActiveQueue closes the queue AND removes it from the map,
	// so the RPC handler sees ErrQueueNotFound (not ErrQueueClosed).
	reg.UnregisterActiveQueue(convID)

	h := NewQueueHandler(reg)
	params := json.RawMessage(`{"message":"after close","conversation_id":"` + convID + `"}`)
	_, err := h.handleSteer(context.Background(), params)
	if err == nil {
		t.Fatal("expected error when queue is closed/unregistered")
	}
	// The handler sees the queue as not found because UnregisterActiveQueue
	// removes it from the map. ErrQueueClosed is tested at the queue level.
	if !errors.Is(err, agent.ErrQueueNotFound) {
		t.Errorf("expected ErrQueueNotFound, got %v", err)
	}
}

func TestQueueHandler_FollowUp_Success(t *testing.T) {
	t.Parallel()
	const convID = "conv-rpc-followup-ok"

	h, reg := newTestQueueHandler(t, convID)
	defer reg.Close()

	params := json.RawMessage(`{"message":"also do this","conversation_id":"` + convID + `","source":"tui"}`)
	result, err := h.handleFollowUp(context.Background(), params)
	if err != nil {
		t.Fatalf("handleFollowUp() error = %v", err)
	}

	resp, ok := result.(queueEnqueueResult)
	if !ok {
		t.Fatalf("expected queueEnqueueResult result, got %T", result)
	}
	if resp.Status != "queued" {
		t.Errorf("status = %v, want %q", resp.Status, "queued")
	}
	if resp.Queue != "followup" {
		t.Errorf("queue = %v, want %q", resp.Queue, "followup")
	}

	q, _ := reg.GetActiveQueue(convID)
	if !q.HasFollowUp() {
		t.Error("expected follow-up message in queue")
	}
}

func TestQueueHandler_FollowUp_MissingParams(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		params json.RawMessage
	}{
		{"empty params", json.RawMessage(`{}`)},
		{"missing conversation_id", json.RawMessage(`{"message":"test"}`)},
		{"missing message", json.RawMessage(`{"conversation_id":"conv-42"}`)},
		{"invalid json", json.RawMessage(`not json`)},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h, reg := newTestQueueHandler(t, "conv-42")
			defer reg.Close()

			_, err := h.handleFollowUp(context.Background(), tt.params)
			if err == nil {
				t.Fatal("expected error for invalid params")
			}
		})
	}
}

func TestQueueHandler_FollowUp_NoRegistry(t *testing.T) {
	t.Parallel()

	h := NewQueueHandler(nil)

	params := json.RawMessage(`{"message":"test","conversation_id":"conv-42"}`)
	_, err := h.handleFollowUp(context.Background(), params)
	if err == nil {
		t.Fatal("expected error when registry is nil")
	}
	if err.Error() != "queue feature not enabled" {
		t.Errorf("expected 'queue feature not enabled', got %v", err)
	}
}

func TestQueueHandler_FollowUp_QueueNotFound(t *testing.T) {
	t.Parallel()

	msgBus := bus.New(nil, nil)
	reg := agent.NewAgentRegistry(agent.RegistryConfig{MessageBus: msgBus})
	defer reg.Close()
	h := NewQueueHandler(reg)

	params := json.RawMessage(`{"message":"test","conversation_id":"nonexistent"}`)
	_, err := h.handleFollowUp(context.Background(), params)
	if err == nil {
		t.Fatal("expected error when queue not found")
	}
	if !errors.Is(err, agent.ErrQueueNotFound) {
		t.Errorf("expected ErrQueueNotFound, got %v", err)
	}
}

func TestQueueHandler_FollowUp_QueueFull(t *testing.T) {
	t.Parallel()
	const convID = "conv-followup-full"

	msgBus := bus.New(nil, nil)
	reg := agent.NewAgentRegistry(agent.RegistryConfig{MessageBus: msgBus})
	defer reg.Close()

	q := agent.NewMessageQueue(agent.WithQueueConfig(agent.QueueConfig{
		MaxFollowUp:     2,
		PersistFollowUp: false,
	}))
	reg.RegisterActiveQueue(convID, q, nil)

	h := NewQueueHandler(reg)

	// Fill the queue.
	for i := range 2 {
		params := json.RawMessage(`{"message":"msg","conversation_id":"` + convID + `"}`)
		if _, err := h.handleFollowUp(context.Background(), params); err != nil {
			t.Fatalf("FollowUp %d unexpected error: %v", i, err)
		}
	}

	// Third should fail.
	params := json.RawMessage(`{"message":"overflow","conversation_id":"` + convID + `"}`)
	_, err := h.handleFollowUp(context.Background(), params)
	if err == nil {
		t.Fatal("expected error when queue is full")
	}
	if !errors.Is(err, agent.ErrQueueFull) {
		t.Errorf("expected ErrQueueFull, got %v", err)
	}
}

func TestQueueHandler_Status_Active(t *testing.T) {
	t.Parallel()
	const convID = "conv-rpc-status-active"

	h, reg := newTestQueueHandler(t, convID)
	defer reg.Close()

	// Add messages to both queues.
	q, _ := reg.GetActiveQueue(convID)
	_ = q.Steer(context.Background(), "steer", "test")
	_ = q.FollowUp(context.Background(), "follow", "test")

	params := json.RawMessage(`{"conversation_id":"` + convID + `"}`)
	result, err := h.handleStatus(context.Background(), params)
	if err != nil {
		t.Fatalf("handleStatus() error = %v", err)
	}

	resp, ok := result.(queueStatusResult)
	if !ok {
		t.Fatalf("expected queueStatusResult result, got %T", result)
	}
	if resp.SteeringDepth != 1 {
		t.Errorf("steering_depth = %v, want 1", resp.SteeringDepth)
	}
	if resp.FollowUpDepth != 1 {
		t.Errorf("followup_depth = %v, want 1", resp.FollowUpDepth)
	}
	if !resp.IsActive {
		t.Errorf("is_active = %v, want true", resp.IsActive)
	}
	if resp.Generation == uint64(0) {
		t.Error("generation should be non-zero after modifications")
	}
}

func TestQueueHandler_Status_NoQueue(t *testing.T) {
	t.Parallel()

	msgBus := bus.New(nil, nil)
	reg := agent.NewAgentRegistry(agent.RegistryConfig{MessageBus: msgBus})
	defer reg.Close()
	h := NewQueueHandler(reg)

	params := json.RawMessage(`{"conversation_id":"nonexistent"}`)
	result, err := h.handleStatus(context.Background(), params)
	if err != nil {
		t.Fatalf("handleStatus() error = %v", err)
	}

	resp, ok := result.(queueStatusResult)
	if !ok {
		t.Fatalf("expected queueStatusResult result, got %T", result)
	}
	if resp.SteeringDepth != 0 {
		t.Errorf("steering_depth = %v, want 0", resp.SteeringDepth)
	}
	if resp.FollowUpDepth != 0 {
		t.Errorf("followup_depth = %v, want 0", resp.FollowUpDepth)
	}
	if resp.IsActive {
		t.Errorf("is_active = %v, want false", resp.IsActive)
	}
}

func TestQueueHandler_Status_MissingConversationID(t *testing.T) {
	t.Parallel()

	h, reg := newTestQueueHandler(t, "conv-42")
	defer reg.Close()

	params := json.RawMessage(`{}`)
	_, err := h.handleStatus(context.Background(), params)
	if err == nil {
		t.Fatal("expected error for missing conversation_id")
	}
}

func TestQueueHandler_Restore_Active(t *testing.T) {
	t.Parallel()
	const convID = "conv-rpc-restore-active"

	h, reg := newTestQueueHandler(t, convID)
	defer reg.Close()

	// Add follow-ups to the queue.
	q, _ := reg.GetActiveQueue(convID)
	_ = q.FollowUp(context.Background(), "restored msg 1", "test")
	_ = q.FollowUp(context.Background(), "restored msg 2", "test")

	params := json.RawMessage(`{"conversation_id":"` + convID + `"}`)
	result, err := h.handleRestore(context.Background(), params)
	if err != nil {
		t.Fatalf("handleRestore() error = %v", err)
	}

	resp, ok := result.(queueRestoreResult)
	if !ok {
		t.Fatalf("expected queueRestoreResult result, got %T", result)
	}
	if resp.Restored != 2 {
		t.Errorf("restored = %v, want 2", resp.Restored)
	}
	if !resp.Active {
		t.Errorf("active = %v, want true", resp.Active)
	}
}

func TestQueueHandler_Restore_NoQueue(t *testing.T) {
	t.Parallel()

	msgBus := bus.New(nil, nil)
	reg := agent.NewAgentRegistry(agent.RegistryConfig{MessageBus: msgBus})
	defer reg.Close()
	h := NewQueueHandler(reg)

	params := json.RawMessage(`{"conversation_id":"nonexistent"}`)
	result, err := h.handleRestore(context.Background(), params)
	if err != nil {
		t.Fatalf("handleRestore() error = %v", err)
	}

	resp, ok := result.(queueRestoreResult)
	if !ok {
		t.Fatalf("expected queueRestoreResult result, got %T", result)
	}
	if resp.Restored != 0 {
		t.Errorf("restored = %v, want 0", resp.Restored)
	}
	if resp.Active {
		t.Errorf("active = %v, want false", resp.Active)
	}
}

func TestQueueHandler_Restore_NoRegistry(t *testing.T) {
	t.Parallel()

	h := NewQueueHandler(nil)

	params := json.RawMessage(`{"conversation_id":"conv-42"}`)
	_, err := h.handleRestore(context.Background(), params)
	if err == nil {
		t.Fatal("expected error when registry is nil")
	}
	if err.Error() != "queue feature not enabled" {
		t.Errorf("expected 'queue feature not enabled', got %v", err)
	}
}

func TestQueueHandler_Restore_MissingConversationID(t *testing.T) {
	t.Parallel()

	h, reg := newTestQueueHandler(t, "conv-42")
	defer reg.Close()

	params := json.RawMessage(`{}`)
	_, err := h.handleRestore(context.Background(), params)
	if err == nil {
		t.Fatal("expected error for missing conversation_id")
	}
}

func TestQueueHandler_ServerRegistration(t *testing.T) {
	h, reg := newTestQueueHandler(t, "conv-reg")
	defer reg.Close()

	server := New(&Config{}, nil, nil)
	h.RegisterQueueMethods(server)

	expected := []string{
		"chat.steer",
		"chat.followup",
		"chat.queue_status",
		"chat.queue.restore",
	}
	for _, method := range expected {
		handler, ok := server.handlers[method]
		if !ok {
			t.Errorf("handler for %s not registered", method)
		}
		if handler == nil {
			t.Errorf("handler for %s is nil", method)
		}
	}
}

// L4 pin: a session-level conversation id matching more than one live
// queue is AMBIGUOUS, not missing. Both RPC handlers must surface
// ErrAmbiguousQueue's actionable guidance (mapped to a parameter error) and
// must NOT flatten it into ErrQueueNotFound/404.
func TestQueueHandler_AmbiguousQueue_IsActionable(t *testing.T) {
	msgBus := bus.New(nil, nil)
	reg := agent.NewAgentRegistry(agent.RegistryConfig{MessageBus: msgBus})
	defer reg.Close()

	reg.RegisterActiveQueue("conv-amb-thread-work-aa01", agent.NewMessageQueue(), nil)
	reg.RegisterActiveQueue("conv-amb-thread-work-bb02", agent.NewMessageQueue(), nil)
	h := NewQueueHandler(reg)

	for _, call := range []struct {
		name   string
		method func() (any, error)
	}{
		{"steer", func() (any, error) {
			return h.handleSteer(context.Background(), json.RawMessage(`{"message":"change","conversation_id":"conv-amb"}`))
		}},
		{"followup", func() (any, error) {
			return h.handleFollowUp(context.Background(), json.RawMessage(`{"message":"more","conversation_id":"conv-amb"}`))
		}},
		{"queue_status", func() (any, error) {
			return h.handleStatus(context.Background(), json.RawMessage(`{"conversation_id":"conv-amb"}`))
		}},
	} {
		t.Run(call.name, func(t *testing.T) {
			_, err := call.method()
			if err == nil {
				t.Fatal("expected an actionable error for an ambiguous queue")
			}
			if !errors.Is(err, agent.ErrAmbiguousQueue) {
				t.Errorf("error = %v, want it to wrap ErrAmbiguousQueue", err)
			}
			if errors.Is(err, agent.ErrQueueNotFound) {
				t.Errorf("error = %v, ambiguity must NOT be reported as ErrQueueNotFound", err)
			}
			if !errcls.IsParameterError(err) {
				t.Errorf("error = %v, want a parameter error (JSON-RPC -32602)", err)
			}
			if !strings.Contains(err.Error(), "full conversation id") {
				t.Errorf("error = %q, want the resolver's actionable full-conversation-id guidance", err.Error())
			}
		})
	}
}

// L4 companion: a genuinely absent queue still maps to ErrQueueNotFound.
func TestQueueHandler_NotFound_StaysErrQueueNotFound(t *testing.T) {
	msgBus := bus.New(nil, nil)
	reg := agent.NewAgentRegistry(agent.RegistryConfig{MessageBus: msgBus})
	defer reg.Close()
	h := NewQueueHandler(reg)

	_, err := h.handleSteer(context.Background(), json.RawMessage(`{"message":"x","conversation_id":"conv-nope"}`))
	if !errors.Is(err, agent.ErrQueueNotFound) {
		t.Errorf("error = %v, want ErrQueueNotFound for a true miss", err)
	}
	if errcls.IsParameterError(err) {
		t.Errorf("error = %v, a true miss must not be a parameter error", err)
	}
}
