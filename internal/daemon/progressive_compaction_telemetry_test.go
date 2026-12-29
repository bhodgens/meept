package daemon

import (
	"context"
	"encoding/json"
	"log/slog"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/internal/session"
)

type progressiveTelemetrySegmentStore struct{}

func (s *progressiveTelemetrySegmentStore) GetMessageIDRange(string, int64, int64) ([]llm.SegmentMessage, error) {
	return []llm.SegmentMessage{
		{ID: 1, Role: "user", Content: "summarize me"},
		{ID: 2, Role: "assistant", Content: "done"},
	}, nil
}

type progressiveTelemetryChatter struct{}

func (c *progressiveTelemetryChatter) Chat(context.Context, []llm.ChatMessage, ...llm.ChatOption) (*llm.Response, error) {
	return &llm.Response{Content: "persisted summary text", Model: "local-summarizer"}, nil
}

func (c *progressiveTelemetryChatter) ChatWithProgress(ctx context.Context, msgs []llm.ChatMessage, _ llm.ProgressCallback, opts ...llm.ChatOption) (*llm.Response, error) {
	return c.Chat(ctx, msgs, opts...)
}

func (c *progressiveTelemetryChatter) Config() *llm.ModelConfig { return &llm.ModelConfig{} }

// TestProgressiveCompactionTelemetryPersists pins the writer path end to
// end: progressive summarize -> BlockPersist -> wireBlockSink ->
// InsertCompactionContent -> GetCompactionEntries content JSON telemetry.
func TestProgressiveCompactionTelemetryPersists(t *testing.T) {
	store := session.NewMemoryStore(nil)
	sess, err := store.Create("progressive-telemetry")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	cfg := llm.DefaultProgressiveConfig()
	cfg.Enabled = true
	pc := llm.NewProgressiveCompactor(cfg, &progressiveTelemetrySegmentStore{}, &progressiveTelemetryChatter{}, slog.Default())
	if pc == nil {
		t.Fatal("enabled progressive compactor must construct")
	}
	wireBlockSink(store, pc, slog.Default())

	pc.StartSegment(llm.SegmentSnapshot{SessionID: sess.ID, FromMsgID: 1, ToMsgID: 2})

	deadline := time.Now().Add(5 * time.Second)
	for {
		entries, err := store.GetCompactionEntries(sess.ID)
		if err != nil {
			t.Fatalf("GetCompactionEntries: %v", err)
		}
		if len(entries) == 1 {
			var cc session.CompactionContent
			if err := json.Unmarshal([]byte(entries[0].Content), &cc); err != nil {
				t.Fatalf("unmarshal compaction content: %v", err)
			}
			if cc.Summary != "persisted summary text" {
				t.Errorf("Summary = %q", cc.Summary)
			}
			if cc.Attempt != 1 {
				t.Errorf("Attempt = %d, want 1", cc.Attempt)
			}
			if cc.SummaryModel != "local-summarizer" {
				t.Errorf("SummaryModel = %q, want local-summarizer", cc.SummaryModel)
			}
			if cc.TokensBefore <= 0 || cc.TokensAfter <= 0 {
				t.Errorf("token counts = before %d after %d, want both > 0", cc.TokensBefore, cc.TokensAfter)
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("compaction entry was not persisted within 5s (entries=%d)", len(entries))
		}
		time.Sleep(5 * time.Millisecond)
	}
}
