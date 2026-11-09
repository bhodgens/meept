package services

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/bus"
	"github.com/bhodgens/meept/internal/session"
)

func testBus() *bus.MessageBus {
	return bus.New(&bus.Config{
		BufferSize: 100,
	}, slog.New(slog.DiscardHandler))
}

func TestNewPushService(t *testing.T) {
	store := &fakeStore{}
	b := testBus()
	defer b.Close()

	s := NewPushService(store, b, nil)
	if s == nil {
		t.Fatal("expected non-nil PushService")
	}
	if s.logger == nil {
		t.Error("expected non-nil logger")
	}
}

func TestPush_NilRequest(t *testing.T) {
	store := &fakeStore{}
	b := testBus()
	defer b.Close()

	s := NewPushService(store, b, nil)
	_, err := s.Push(context.Background(), nil)
	if err == nil {
		t.Error("expected error for nil request")
	}
}

func TestPush_EmptyContent(t *testing.T) {
	store := &fakeStore{}
	b := testBus()
	defer b.Close()

	s := NewPushService(store, b, nil)
	_, err := s.Push(context.Background(), &PushRequest{
		Content: "",
	})
	if err == nil {
		t.Error("expected error for empty content")
	}
}

func TestPush_WithoutBus(t *testing.T) {
	store := &fakeStore{}
	s := NewPushService(store, nil, nil)
	_, err := s.Push(context.Background(), &PushRequest{
		Content: "hello",
	})
	if err == nil {
		t.Error("expected error for nil bus")
	}
}

func TestPush_PublishesMessage(t *testing.T) {
	store := &fakeStore{}
	b := testBus()
	defer b.Close()

	s := NewPushService(store, b, nil)

	result, err := s.Push(context.Background(), &PushRequest{
		Content:    "test notification",
		SessionIDs: []string{"sess-1"},
		Source:     "test",
		Type:       PushTypeAlert,
		Priority:   PushPriorityUrgent,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.Delivered != 1 {
		t.Errorf("expected 1 delivered, got %d", result.Delivered)
	}
}

func TestPush_Defaults(t *testing.T) {
	store := &fakeStore{}
	b := testBus()
	defer b.Close()

	s := NewPushService(store, b, nil)

	result, err := s.Push(context.Background(), &PushRequest{
		Content: "test",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	_ = result
}

func TestPush_MultiSession(t *testing.T) {
	store := &fakeStore{}
	b := testBus()
	defer b.Close()

	s := NewPushService(store, b, nil)

	result, err := s.Push(context.Background(), &PushRequest{
		Content:    "broadcast",
		SessionIDs: []string{"sess-1", "sess-2", "sess-3"},
		Type:       PushTypeNotification,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.Delivered != 3 {
		t.Errorf("expected 3 delivered, got %d", result.Delivered)
	}
}

func TestPush_ContextCanceled(t *testing.T) {
	store := &fakeStore{}
	b := testBus()
	defer b.Close()

	s := NewPushService(store, b, nil)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, _ = s.Push(ctx, &PushRequest{
		Content:    "should be skipped",
		SessionIDs: []string{"sess-1"},
	})
}

func TestPushType_Values(t *testing.T) {
	for _, pt := range []PushType{PushTypeNotification, PushTypeAlert, PushTypeSummary} {
		if pt == "" {
			t.Errorf("expected non-empty PushType value, got empty")
		}
	}
}

func TestPushPriority_Values(t *testing.T) {
	for _, pp := range []PushPriority{PushPriorityLow, PushPriorityNormal, PushPriorityHigh, PushPriorityUrgent} {
		if pp == "" {
			t.Errorf("expected non-empty PushPriority value, got empty")
		}
	}
}

// --- test helpers ---

type fakeStore struct{}

func (f *fakeStore) Create(name string) (*session.Session, error) { return nil, nil } //nolint:nilnil // test stub: never invoked, only satisfies the interface
func (f *fakeStore) Get(string) *session.Session                  { return nil }
func (f *fakeStore) GetByConversationID(string) *session.Session  { return nil }
func (f *fakeStore) GetMostRecent() *session.Session              { return nil }
func (f *fakeStore) List() ([]*session.Session, error)            { return nil, nil }
func (f *fakeStore) Delete(string) bool                           { return false }
func (f *fakeStore) Attach(string, string) error                  { return nil }
func (f *fakeStore) Detach(string, string) error                  { return nil }
func (f *fakeStore) UpdateActivity(string) error                  { return nil }
func (f *fakeStore) AddWorker(string, string) error               { return nil }
func (f *fakeStore) RemoveWorker(string, string) error            { return nil }
func (f *fakeStore) SaveMessages(string, []session.Message) error { return nil }
func (f *fakeStore) GetMessages(string, int, int) ([]session.Message, error) {
	return nil, nil //nolint:nilnil // test stub: never invoked, only satisfies the interface
}
func (f *fakeStore) GetMessageCount(string) (int, error)    { return 0, nil }
func (f *fakeStore) UpdateDescription(string, string) error { return nil }
func (f *fakeStore) UpdateName(string, string) error        { return nil }
func (f *fakeStore) HasResponses(string) (bool, error)      { return false, nil }
func (f *fakeStore) Close() error                           { return nil }

// SetLifecycleHook satisfies the session-affinity leaf-05 addition to
// session.Store (the fake is a stub: the hook is stored nowhere).
func (f *fakeStore) SetLifecycleHook(session.SessionLifecycleHook) {}
func (f *fakeStore) GetLeafMessageID(string) (int64, error)        { return 0, nil }
func (f *fakeStore) SetLeafMessageID(string, int64) error          { return nil }
func (f *fakeStore) GetMessagePath(string, int64) ([]session.Message, error) {
	return nil, nil
}
func (f *fakeStore) GetMessageBranches(string) ([]session.Branch, error) { return nil, nil }
func (f *fakeStore) NavigateToBranch(string, int64) (int64, error)       { return 0, nil }
func (f *fakeStore) CreateBranch(string, int64, int64, string) (*session.Branch, error) {
	return nil, nil //nolint:nilnil // test stub: never invoked, only satisfies the interface
}
func (f *fakeStore) GetBranch(string, string) (*session.Branch, error) { return nil, nil } //nolint:nilnil // test stub: never invoked, only satisfies the interface
func (f *fakeStore) DeleteBranch(string, string) error                 { return nil }
func (f *fakeStore) ListBranches(string) ([]session.Branch, error)     { return nil, nil }
func (f *fakeStore) GetTree(string) ([]session.TreeNode, error)        { return nil, nil }
func (f *fakeStore) ForkSession(string, int64, string) (*session.Session, error) {
	return nil, nil //nolint:nilnil // test stub: never invoked, only satisfies the interface
}
func (f *fakeStore) SaveToolCalls(int64, []session.ToolCall) error { return nil }
func (f *fakeStore) SaveMessagesWithToolCalls(string, []session.Message, map[int][]session.ToolCall) error {
	return nil
}
func (f *fakeStore) GetToolCalls(int64) ([]session.ToolCall, error) { return nil, nil }
func (f *fakeStore) GetToolCallsForMessages([]int64) (map[int64][]session.ToolCall, error) {
	return nil, nil //nolint:nilnil // test stub: never invoked, only satisfies the interface
}
func (f *fakeStore) SetProject(string, string, string) error                     { return nil }
func (f *fakeStore) SetWorktree(string, string, string) error                    { return nil }
func (f *fakeStore) SetDetectionContext(string, *session.DetectionContext) error { return nil }
func (f *fakeStore) SetGoalID(string, string) error                              { return nil }
func (f *fakeStore) SetEmployeeID(string, string) error                          { return nil }

// SetPlanMode satisfies session.Store (dsh DSH-9c added it); unused here.
func (f *fakeStore) SetPlanMode(string, bool) error                                  { return nil }
func (f *fakeStore) ClearMessages(string) error                                      { return nil }
func (f *fakeStore) UpdateSessionsProjectPath(context.Context, string, string) error { return nil }

// Stubs for the session.Store ChildDescriptor methods (dsh-convergence
// merge; same lane as the F-04 FIX stubs below — never invoked, only
// satisfies the interface).
func (f *fakeStore) SaveChildDescriptor(context.Context, session.ChildDescriptorRecord) error {
	return nil
}
func (f *fakeStore) GetChildDescriptor(context.Context, string) (session.ChildDescriptorRecord, error) {
	return session.ChildDescriptorRecord{}, nil
}
func (f *fakeStore) RemoveChildDescriptor(context.Context, string) error { return nil }

// GetSchemaVersion stub (same interface-drift lane).
func (f *fakeStore) GetSchemaVersion(string) (int, error) { return 0, nil }
func (f *fakeStore) MigrateSchema(string) error           { return nil }

// F-04 FIX: stub for new Store interface method.
func (f *fakeStore) SetNoFence(string, bool) error              { return nil }
func (f *fakeStore) SetForeground(string, bool) error           { return nil }
func (f *fakeStore) SetLastUserMessage(string, time.Time) error { return nil }
func (f *fakeStore) SearchMessages(context.Context, string, int) ([]session.MessageSearchResult, error) {
	return nil, nil
}
func (f *fakeStore) SearchMessagesSemantic(context.Context, []float32, int) ([]session.MessageSearchResult, error) {
	return nil, nil
}
func (f *fakeStore) StoreEmbedding(context.Context, int64, []float32) error { return nil }
func (f *fakeStore) UnembeddedMessages(context.Context, int) ([]session.MessageSearchResult, error) {
	return nil, nil
}
func (f *fakeStore) GetActiveThread(context.Context, string) (*session.Thread, error) {
	return nil, nil //nolint:nilnil // test stub: never invoked, only satisfies the interface
}
func (f *fakeStore) ListThreadsBySession(context.Context, string) ([]*session.Thread, error) {
	return nil, nil
}
func (f *fakeStore) CreateThread(context.Context, *session.Thread) error        { return nil }
func (f *fakeStore) GetThread(context.Context, string) (*session.Thread, error) { return nil, nil } //nolint:nilnil // test stub: never invoked, only satisfies the interface
func (f *fakeStore) UpdateThread(context.Context, *session.Thread) error        { return nil }
func (f *fakeStore) DeleteThread(context.Context, string) error                 { return nil }
func (f *fakeStore) SetActiveThread(context.Context, string, string) error      { return nil }
func (f *fakeStore) GetDesignatedSessionIDs() ([]string, error)                 { return nil, nil }
func (f *fakeStore) UpdateDesignation(string, session.DesignationStatus, string, string) error {
	return nil
}
func (f *fakeStore) ClearDesignation(string) error { return nil }
func (f *fakeStore) Archive(string, bool) error    { return nil }
