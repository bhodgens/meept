package llm

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"
)

// TestCompactionTelemetrySplitTurnFallback pins the C-G4 outcome telemetry
// on the split-turn fallback path: one failed history attempt plus one
// successful single-summary attempt yields attempt=2, fallback_used=true,
// a recorded failure, token counts, and the summary model.
func TestCompactionTelemetrySplitTurnFallback(t *testing.T) {
	mock := &multiResponseMock{
		responses: []*Response{
			nil,
			{Content: "## Goal\nFallback summary\n\n## Progress\nWork", Model: "local-summarizer"},
		},
		errors: []error{
			fmt.Errorf("history summarization failed"),
			nil,
		},
	}

	cfg := DefaultCompactorConfig()
	cfg.KeepRecentTokens = 200
	c := NewContextCompactor(cfg, mock, nil, nil)

	msgs := []ChatMessage{
		{Role: RoleSystem, Content: "system"},
		{Role: RoleUser, Content: "task" + makeLongString(90)},
		{Role: RoleAssistant, Content: "reply" + makeLongString(90)},
		{Role: RoleUser, Content: "followup" + makeLongString(90)},
		{Role: RoleAssistant, Content: "work", ToolCalls: []ToolCall{
			{ID: "tc1", Function: ToolCallFunction{Name: "run", Arguments: "{}"}},
		}},
		{Role: RoleUser, Content: "keep this" + makeLongString(90)},
		{Role: RoleAssistant, Content: "final" + makeLongString(90)},
	}

	res := c.Compact(context.Background(), msgs)
	if !res.Compacted {
		t.Fatal("expected compaction via fallback")
	}
	if res.Attempt != 2 {
		t.Errorf("Attempt = %d, want 2", res.Attempt)
	}
	if !res.FallbackUsed {
		t.Error("FallbackUsed = false, want true")
	}
	if len(res.Failures) != 1 || !strings.Contains(res.Failures[0], "history summarization failed") {
		t.Errorf("Failures = %v, want one history failure", res.Failures)
	}
	if res.TokensBefore <= 0 || res.TokensAfter <= 0 {
		t.Errorf("token counts = before %d after %d, want both > 0", res.TokensBefore, res.TokensAfter)
	}
	if res.SummaryModel != "local-summarizer" {
		t.Errorf("SummaryModel = %q, want local-summarizer", res.SummaryModel)
	}
}

// TestCompactionTelemetryProgressiveBlockPersist pins that the progressive
// background summarize carries the C-G4 telemetry through BlockPersist.
func TestCompactionTelemetryProgressiveBlockPersist(t *testing.T) {
	fake := &fakeSegmentStore{msgs: []SegmentMessage{
		{ID: 1, Role: "user", Content: "fix the bug"},
		{ID: 2, Role: "assistant", Content: "fixed it in main.go"},
	}}
	chatter := &compactorMockChatter{response: &Response{
		Content: "segment summary text",
		Model:   "seg-model",
	}}
	cfg := DefaultProgressiveConfig()
	cfg.Enabled = true
	p := NewProgressiveCompactor(cfg, fake, chatter, nil)
	if p == nil {
		t.Fatal("enabled compactor must construct")
	}

	got := make(chan BlockPersist, 1)
	p.SetBlockSink(func(bp BlockPersist) error {
		got <- bp
		return nil
	})
	p.StartSegment(SegmentSnapshot{SessionID: "sess-prog", FromMsgID: 1, ToMsgID: 2})

	select {
	case bp := <-got:
		if bp.SessionID != "sess-prog" {
			t.Errorf("SessionID = %q, want sess-prog", bp.SessionID)
		}
		if bp.BlockText != "segment summary text" {
			t.Errorf("BlockText = %q", bp.BlockText)
		}
		if bp.Attempt != 1 {
			t.Errorf("Attempt = %d, want 1", bp.Attempt)
		}
		if bp.FallbackUsed {
			t.Error("FallbackUsed = true, want false")
		}
		if bp.TokensBefore <= 0 || bp.TokensAfter <= 0 {
			t.Errorf("token counts = before %d after %d, want both > 0", bp.TokensBefore, bp.TokensAfter)
		}
		if bp.SummaryModel != "seg-model" {
			t.Errorf("SummaryModel = %q, want seg-model", bp.SummaryModel)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("block sink was not invoked within 5s")
	}
}
