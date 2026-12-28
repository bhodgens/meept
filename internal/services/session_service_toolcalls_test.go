package services

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/session"
)

// DM-9 (#469): GetSessionToolCalls pages past the first 1000 messages so a
// tool call sitting past message 1000 is returned with its owning message's
// RFC3339 timestamp.
func TestSessionService_GetSessionToolCallsPaginatesPastThousand(t *testing.T) {
	ctx := context.Background()
	store := newOwnerServiceTestStore(t)
	svc := NewSessionService(store)

	sess, err := svc.CreateSession(ctx, CreateSessionRequest{Name: "long-history"})
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}

	const total = sessionToolCallMessagePageSize + 5
	base := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	msgs := make([]session.Message, total)
	for i := range msgs {
		msgs[i] = session.Message{
			SessionID: sess.ID,
			Role:      "assistant",
			Content:   fmt.Sprintf("message %d", i),
			Timestamp: base.Add(time.Duration(i) * time.Second),
			EntryType: "message",
			BranchID:  "main",
		}
	}
	late := total - 1 // past the old 1000-message cap
	toolCalls := map[int][]session.ToolCall{
		0: {
			{ToolName: "shell", ToolCallID: "early-call", Arguments: `{"command":"echo early"}`, Result: "early", Seq: 0},
		},
		late: {
			{ToolName: "shell", ToolCallID: "late-call", Arguments: `{"command":"echo late"}`, Result: "late", Seq: 0},
		},
	}
	if err := store.SaveMessagesWithToolCalls(sess.ID, msgs, toolCalls); err != nil {
		t.Fatalf("SaveMessagesWithToolCalls: %v", err)
	}

	calls, err := svc.GetSessionToolCalls(ctx, sess.ID)
	if err != nil {
		t.Fatalf("GetSessionToolCalls: %v", err)
	}
	if len(calls) != 2 {
		t.Fatalf("tool calls = %d, want 2 (early + past message 1000)", len(calls))
	}
	wantEarly := base.Format(time.RFC3339)
	if calls[0].ToolName != "shell" || calls[0].Arguments != `{"command":"echo early"}` || calls[0].Timestamp != wantEarly {
		t.Errorf("early call = %+v, want shell/echo early @ %s", calls[0], wantEarly)
	}
	wantLate := base.Add(time.Duration(late) * time.Second).Format(time.RFC3339)
	if calls[1].ToolName != "shell" || calls[1].Arguments != `{"command":"echo late"}` || calls[1].Timestamp != wantLate {
		t.Errorf("late call = %+v, want shell/echo late @ %s (message %d sits past the old cap)", calls[1], wantLate, late)
	}
}
