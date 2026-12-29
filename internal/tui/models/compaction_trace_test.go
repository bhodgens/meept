package models

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"charm.land/lipgloss/v2"
)

type compactionTraceRPC struct {
	*MockChatRPCClient
	payload json.RawMessage
}

func (c *compactionTraceRPC) Call(method string, params any) (json.RawMessage, error) {
	if method == "session.messages.get" && c.payload != nil {
		return c.payload, nil
	}
	return c.MockChatRPCClient.Call(method, params)
}

func TestCompactionTraceParse(t *testing.T) {
	if _, ok := ParseCompactionTrace("message", `{"summary":"x"}`); ok {
		t.Error("non-compaction entry type must not parse")
	}
	if _, ok := ParseCompactionTrace("compaction", "not-json"); ok {
		t.Error("invalid JSON must not parse")
	}

	legacy, ok := ParseCompactionTrace("compaction", `{"summary":"old","compressed_ids":[1]}`)
	if !ok {
		t.Fatal("legacy compaction JSON must parse")
	}
	if legacy.HasTelemetry() {
		t.Error("legacy compaction must report no telemetry")
	}

	ct, ok := ParseCompactionTrace("compaction", `{
		"summary":"s","compressed_ids":[1,2],"attempt":2,"fallback_used":true,
		"tokens_before":4200,"tokens_after":900,"summary_model":"local-summarizer",
		"failures":["primary timeout","secondary 503"]}`)
	if !ok {
		t.Fatal("telemetry compaction JSON must parse")
	}
	if !ct.HasTelemetry() {
		t.Error("HasTelemetry = false, want true")
	}
	line := FormatCompactionTrace(ct)
	for _, want := range []string{"attempt=2", "fallback=true", "tokens=4200→900", "model=local-summarizer", "failures=2"} {
		if !strings.Contains(line, want) {
			t.Errorf("FormatCompactionTrace = %q, missing %q", line, want)
		}
	}
}

func TestCompactionTraceRenderOnExpand(t *testing.T) {
	payload, err := json.Marshal(map[string]any{
		"messages": []map[string]any{
			{
				"entry_type": "compaction",
				"content": `{"summary":"rolled up the middle","compressed_ids":[1,2],` +
					`"attempt":2,"fallback_used":true,"tokens_before":4200,` +
					`"tokens_after":900,"summary_model":"local-summarizer",` +
					`"failures":["primary timeout","secondary 503"]}`,
			},
			{
				"entry_type": "message",
				"content":    "reply",
				"tool_calls": []map[string]any{
					{"name": "read_file", "args_summary": "a.go", "result_summary": "ok"},
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}

	rpc := &compactionTraceRPC{payload: payload}
	mock := NewMockChatRPCClient()
	rpc.MockChatRPCClient = mock
	style := lipgloss.NewStyle()
	m := NewChatModelWithConfig(rpc, style, style, style, "once", InputBehaviorConfig{}, ChatConfig{LivenessTimeout: time.Minute})
	m.sessionID = "sess-compaction-trace"
	msg := ChatMessage{ID: "msg-1", Role: RoleAssistant, Content: "reply"}

	m.fetchTrace(msg)
	got := m.renderTraceRowsFor(msg)
	for _, want := range []string{
		"compaction", "attempt=2", "fallback=true", "tokens=4200→900",
		"model=local-summarizer", "failures=2", "rolled up the middle",
		"primary timeout",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("trace render missing %q:\n%s", want, got)
		}
	}
}
