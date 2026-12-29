package agent

// Branch 05 test gate (00T-lineage-tests.md): canonical session_tasks write
// path in the dispatcher (contract C-E3, F6c).
//
// RED intent: Dispatcher.createTask stores whatever id it receives (the chat
// path passes the conversation id), so session_tasks rows are keyed by
// conv-* ids. Leaf 03 adds a conversation resolver seam
// (SetConversationResolver) and resolves to the canonical session id before
// LinkSession. Fails RED on compile until that seam exists.

import (
	"context"
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/bhodgens/meept/internal/task"
)

// sfLinkResolver is the gate-pinned resolver shape implementing the
// conversationResolver contract named in leaf 03
// (SessionIDForConversation(ctx, convID) (string, error)).
type sfLinkResolver struct {
	m map[string]string
}

func (r sfLinkResolver) SessionIDForConversation(_ context.Context, convID string) (string, error) {
	if id, ok := r.m[convID]; ok {
		return id, nil
	}
	return "", nil
}

func sfLinkDispatcher(t *testing.T) (*Dispatcher, *task.Registry) {
	t.Helper()
	logger := slog.New(slog.DiscardHandler)
	reg, err := task.NewRegistry(filepath.Join(t.TempDir(), "tasks.db"), nil, logger)
	if err != nil {
		t.Fatalf("sfLink: task registry: %v", err)
	}
	t.Cleanup(func() {
		if cerr := reg.Close(); cerr != nil {
			t.Errorf("sfLink: close registry: %v", cerr)
		}
	})
	d := NewDispatcher(DispatcherConfig{
		TaskStore:    reg.Store(),
		TaskRegistry: reg,
		Logger:       logger,
	})
	d.SetConversationResolver(sfLinkResolver{m: map[string]string{
		"conv-chat-1": "session-canon-1",
	}})
	return d, reg
}

// TestGateLinkDispatcherCanonicalLink pins: a chat-path createTask called with
// a conversation id links the task under the canonical session id.
func TestGateLinkDispatcherCanonicalLink(t *testing.T) {
	ctx := context.Background()
	d, reg := sfLinkDispatcher(t)

	created := d.createTask(ctx, "plan the rollout", &Intent{
		Type:    string(IntentQuickPlan),
		Summary: "plan the rollout",
	}, "conv-chat-1", "coder")
	if created == nil {
		t.Fatal("createTask returned nil")
	}

	links, err := reg.Store().GetLinkedSessions(created.ID)
	if err != nil {
		t.Fatalf("GetLinkedSessions: %v", err)
	}
	if len(links) != 1 || links[0] != "session-canon-1" {
		t.Fatalf("RED: session_tasks links = %v, want [session-canon-1] (conversation id leaked into canonical column)", links)
	}

	bySession, err := reg.Store().GetTasksForSession("session-canon-1")
	if err != nil {
		t.Fatalf("GetTasksForSession(canonical): %v", err)
	}
	if len(bySession) != 1 || bySession[0].ID != created.ID {
		t.Errorf("GetTasksForSession(session-canon-1) = %d tasks, want [%s]", len(bySession), created.ID)
	}
	byConv, err := reg.Store().GetTasksForSession("conv-chat-1")
	if err != nil {
		t.Fatalf("GetTasksForSession(conv): %v", err)
	}
	if len(byConv) != 0 {
		t.Errorf("GetTasksForSession(conv-chat-1) = %d tasks, want 0 (link must be canonical)", len(byConv))
	}
}

// TestGateLinkDispatcherUnresolvedStoresAsGiven pins C-E3: when the resolver
// cannot resolve an id, the link is stored as given (never dropped).
func TestGateLinkDispatcherUnresolvedStoresAsGiven(t *testing.T) {
	ctx := context.Background()
	d, reg := sfLinkDispatcher(t)

	created := d.createTask(ctx, "do the thing", &Intent{
		Type:    string(IntentQuickPlan),
		Summary: "do the thing",
	}, "conv-unknown-2", "coder")
	if created == nil {
		t.Fatal("createTask returned nil")
	}

	links, err := reg.Store().GetLinkedSessions(created.ID)
	if err != nil {
		t.Fatalf("GetLinkedSessions: %v", err)
	}
	if len(links) != 1 || links[0] != "conv-unknown-2" {
		t.Errorf("unresolved link = %v, want the given id [conv-unknown-2] (never drop the link)", links)
	}
}

// TestGateLinkDispatcherConvReadFindsCanonicalTask pins the read side of C-E3:
// after a conversation-id createTask links under the canonical session id,
// dispatcher reads that still pass the conversation id (session digest, recall
// task-set, evidence) must still find the task instead of reporting no prior
// work.
func TestGateLinkDispatcherConvReadFindsCanonicalTask(t *testing.T) {
	ctx := context.Background()
	d, reg := sfLinkDispatcher(t)

	created := d.createTask(ctx, "create hello.txt", &Intent{
		Type:    string(IntentCode),
		Summary: "create hello.txt",
	}, "conv-chat-1", "coder")
	if created == nil {
		t.Fatal("createTask returned nil")
	}
	links, err := reg.Store().GetLinkedSessions(created.ID)
	if err != nil {
		t.Fatalf("GetLinkedSessions: %v", err)
	}
	if len(links) != 1 || links[0] != "session-canon-1" {
		t.Fatalf("session_tasks links = %v, want [session-canon-1]", links)
	}

	digest := d.buildSessionContextDigestExcluding("conv-chat-1", "")
	if digest == nil || digest.LastTaskID != created.ID {
		t.Fatalf("digest for conversation id = %+v, want LastTaskID %q", digest, created.ID)
	}
	tasks, err := d.tasksForSession("conv-chat-1")
	if err != nil {
		t.Fatalf("tasksForSession(conv): %v", err)
	}
	if len(tasks) != 1 || tasks[0].ID != created.ID {
		t.Errorf("tasksForSession(conv) = %d tasks (%v), want [%s]", len(tasks), tasks, created.ID)
	}
}
