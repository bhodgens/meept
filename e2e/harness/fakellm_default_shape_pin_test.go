package harness

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

// postCompletions POSTs one completion request body to the fake and
// returns the raw response bytes (the wire shape, for byte-identity pins).
func postCompletions(t *testing.T, f *FakeLLM, body map[string]any) []byte {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatalf("postCompletions: marshal body: %v", err)
	}
	resp, err := http.Post(f.URL()+"/v1/chat/completions", "application/json", bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("postCompletions: POST: %v", err)
	}
	defer resp.Body.Close()
	out, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("postCompletions: read body: %v", err)
	}
	return out
}

// TestFakeLLMDefaultScriptShapeUnchanged is the issue #229 DEFAULT SCRIPT
// BYTE-IDENTICAL pin: an unscripted FakeLLM plain-chat response carries
// EXACTLY the pre-#229 shape — finish_reason "stop" on a 200 envelope with
// the canned usage counters — and the scripted-shape fields (Finish,
// Status/Body, RefusalFinishResponse, HTTPStatusResponse) exist ONLY as
// opt-in scripting: a response served WITHOUT a script can never carry a
// refusal finish reason or a non-200 status (the heuristics hard-code
// "stop"/"tool_calls" and the 200 encode path).
//
// Red-proof (pre-#229): ScriptedResponse had NO Finish/Status/Body fields
// and NO RefusalFinishResponse/HTTPStatusResponse constructors — the
// refusal suite's gap comment (e2e/suites/refusal/refusal_test.go, before
// this change) documented exactly that: "it has no error-injection seam
// (no 429, no refusal finish reason, no error-body scripting)". Scripting
// a refusal was IMPOSSIBLE because the option did not exist.
func TestFakeLLMDefaultScriptShapeUnchanged(t *testing.T) {
	f := NewFakeLLM()
	t.Cleanup(f.Close)

	// Plain chat turn (no tools, no classifier/planner markers): the shape
	// heuristics' chat arm answers. Assert the WIRE BYTES, not a decoded
	// struct — byte-identity means the envelope the client parses.
	body := map[string]any{
		"model": "fake-model",
		"messages": []any{
			map[string]any{"role": "system", "content": "you are helpful"},
			map[string]any{"role": "user", "content": "say something plain"},
		},
	}
	resp := postCompletions(t, f, body)

	var envelope struct {
		ID      string `json:"id"`
		Object  string `json:"object"`
		Model   string `json:"model"`
		Choices []struct {
			Index        int    `json:"index"`
			FinishReason string `json:"finish_reason"`
			Message      struct {
				Role      string `json:"role"`
				Content   string `json:"content"`
				ToolCalls []any  `json:"tool_calls,omitempty"`
			} `json:"message"`
		} `json:"choices"`
		Usage struct {
			PromptTokens     int `json:"prompt_tokens"`
			CompletionTokens int `json:"completion_tokens"`
			TotalTokens      int `json:"total_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(resp, &envelope); err != nil {
		t.Fatalf("default-shape pin: decode envelope: %v\nraw: %s", err, resp)
	}
	if len(envelope.Choices) != 1 {
		t.Fatalf("default-shape pin: want exactly 1 choice, got %d (raw: %s)", len(envelope.Choices), resp)
	}
	c := envelope.Choices[0]
	if c.FinishReason != "stop" {
		t.Fatalf("default-shape pin: unscripted plain chat finish_reason = %q, want \"stop\" (raw: %s)", c.FinishReason, resp)
	}
	if c.Message.Role != "assistant" || c.Message.Content != "ok" {
		t.Fatalf("default-shape pin: unscripted plain chat message = %+v, want assistant/\"ok\"", c.Message)
	}
	if len(c.Message.ToolCalls) != 0 {
		t.Fatalf("default-shape pin: unscripted plain chat carries tool calls (raw: %s)", resp)
	}
	if envelope.Usage.PromptTokens != 10 || envelope.Usage.CompletionTokens != 10 || envelope.Usage.TotalTokens != 20 {
		t.Fatalf("default-shape pin: canned usage counters changed: %+v (raw: %s)", envelope.Usage, resp)
	}
	if envelope.ID != "chatcmpl-fake" || envelope.Object != "chat.completion" || envelope.Model != "fake-model" {
		t.Fatalf("default-shape pin: envelope identity changed: id=%q object=%q model=%q", envelope.ID, envelope.Object, envelope.Model)
	}

	// Executor shape: the queue-empty arm keeps finish "stop" with the
	// post-tool text (byte-identical legacy shape, never tool_calls).
	body["tools"] = []any{map[string]any{
		"type":     "function",
		"function": map[string]any{"name": "file_write", "parameters": map[string]any{}},
	}}
	resp2 := postCompletions(t, f, body)
	var envelope2 struct {
		Choices []struct {
			FinishReason string `json:"finish_reason"`
			Message      struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(resp2, &envelope2); err != nil {
		t.Fatalf("default-shape pin: decode executor envelope: %v\nraw: %s", err, resp2)
	}
	if len(envelope2.Choices) != 1 || envelope2.Choices[0].FinishReason != "stop" ||
		envelope2.Choices[0].Message.Content != "done" {
		t.Fatalf("default-shape pin: unscripted executor (empty queue) shape changed: raw %s", resp2)
	}

	// Scripted-shape opt-in sanity: scripting does NOT leak into the
	// unscripted default — a MaxServes=1 refusal script serves once, then
	// the default shape returns.
	f.Reset()
	f.ScriptOnce(MessageContains("say something plain"), RefusalFinishResponse())
	resp3 := postCompletions(t, f, map[string]any{
		"model": "fake-model",
		"messages": []any{
			map[string]any{"role": "user", "content": "please say something plain now"},
		},
	})
	if !strings.Contains(string(resp3), `"finish_reason":"content_filter"`) {
		t.Fatalf("scripted refusal shape pin: scripted response lost its finish_reason (raw: %s)", resp3)
	}
	resp4 := postCompletions(t, f, map[string]any{
		"model": "fake-model",
		"messages": []any{
			map[string]any{"role": "user", "content": "say something plain again"},
		},
	})
	if !strings.Contains(string(resp4), `"finish_reason":"stop"`) {
		t.Fatalf("default-shape pin: the unscripted response AFTER the consumed script lost the default shape (raw: %s)", resp4)
	}
}
