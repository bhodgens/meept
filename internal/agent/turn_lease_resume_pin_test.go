package agent

// B-02 red-proof pin (fix/delta-dlease).
//
// The quota resume lane must acquire the SAME durable turn lease the chat path
// does, through the shared helper, and re-park rather than run when another
// holder is live. Revert the acquisition and the AcquireLease call count is 0
// and the loop runs lease-less.

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/internal/session"
)

// acquireFake embeds leaseLaneFake and overrides AcquireLease to record the
// acquisition and refuse with a live holder, exercising the resume-lane park.
type acquireFake struct {
	*leaseLaneFake
	acquires   int
	acquireK   string // "<session>|<kind>|<holder>"
	acquireErr error
}

func (f *acquireFake) AcquireLease(_ context.Context, sessionID, kind, holder string, _ time.Duration) (session.ReleaseFunc, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.acquires++
	f.acquireK = sessionID + "|" + kind + "|" + holder
	return func() {}, f.acquireErr
}

func (f *acquireFake) acquireCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.acquires
}

func (f *acquireFake) acquireKey() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.acquireK
}

// countingChatter records how many times the loop actually reached the model.
type countingChatter struct {
	mu    sync.Mutex
	calls int
}

func (c *countingChatter) Chat(context.Context, []llm.ChatMessage, ...llm.ChatOption) (*llm.Response, error) {
	c.mu.Lock()
	c.calls++
	c.mu.Unlock()
	return &llm.Response{Content: "ran", FinishReason: "stop", Usage: llm.TokenUsage{TotalTokens: 5}}, nil
}

func (c *countingChatter) ChatWithProgress(ctx context.Context, msgs []llm.ChatMessage, _ llm.ProgressCallback, opts ...llm.ChatOption) (*llm.Response, error) {
	return c.Chat(ctx, msgs, opts...)
}

func (c *countingChatter) Config() *llm.ModelConfig {
	return &llm.ModelConfig{ModelID: "counting-chatter"}
}

func (c *countingChatter) count() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.calls
}

// TestQuotaResumeAcquiresLeaseAndParksOnBusy (B-02 pin): the quota resume lane
// must acquire the durable turn lease through the shared helper, and when
// another holder is live it must re-park instead of running the loop.
func TestQuotaResumeAcquiresLeaseAndParksOnBusy(t *testing.T) {
	fake := &acquireFake{
		leaseLaneFake: &leaseLaneFake{},
		acquireErr:    &session.ErrLeaseHeld{Holder: "other:inst", ExpiresAt: time.Now().Add(time.Minute)},
	}
	chatter := &countingChatter{}
	loop := NewAgentLoop("sess-quota-busy", t.TempDir(), WithLLMChatter(chatter))
	loop.security = nil
	h := NewChatHandler(loop, nil, nil, testLogger())
	h.sessionStore = fake
	watcher := NewQuotaResumeWatcher(testLogger(), func(context.Context, QuotaParkedTurn) {}, 10*time.Minute)
	h.quotaResumeWatcher = watcher

	h.resumeQuotaParkedTurn(context.Background(), QuotaParkedTurn{
		SessionID:      "sess-quota-busy",
		ConversationID: "conv-quota-busy",
		Message:        "go",
		ProviderID:     "p1",
		CredentialKey:  "ck",
		TurnID:         "turn-qb",
	})

	if got := fake.acquireCount(); got != 1 {
		t.Fatalf("AcquireLease calls = %d, want 1 (resume lane must acquire the turn lease)", got)
	}
	if key := fake.acquireKey(); !strings.HasPrefix(key, "conv-quota-busy|turn|") {
		t.Fatalf("AcquireLease key = %q, want prefix %q", key, "conv-quota-busy|turn|")
	}
	if got := watcher.Pending(); got != 1 {
		t.Fatalf("quota watcher pending = %d, want 1 (busy resume re-parks instead of running)", got)
	}
	if got := chatter.count(); got != 0 {
		t.Fatalf("model calls = %d, want 0 (busy resume must not run the loop)", got)
	}
}
