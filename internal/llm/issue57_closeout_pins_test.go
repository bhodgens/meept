package llm

import (
	"strings"
	"testing"
)

// Issue #57 close-out pins: the LFM2.5-8B tool-call fixes must reach the
// PRODUCTION request construction, not just the config file.
//
// Landed fixes verified here at HEAD:
//   - ce6dfbdda: temperature 0.1 + tool_choice "required" on
//     local-gguf/lfm-8b-gguf per the LiquidAI model card (live A/B:
//     prose-instead-of-tool-call 3/5 at 0.7, 6/6 tool calls at 0.1).
//   - 70ade51c2/6bf9b3ca2: WithAssistantPrefill rides the wire as a final
//     assistant message (the half-written tool call the 8B completes).
//
// NOTE (residual tracked on issue #57): d5639d41d added a qwen-coder
// provider the same day it was replaced by 9d8b61ab4 (agnes cloud coder +
// local-gguf fallback) — the qwen-coder config is NOT part of HEAD.

// TestIssue57_LFM8BSamplingReachesProductionWire (A): the SHIPPED
// config/models.json5 resolves local-gguf/lfm-8b-gguf through the real
// loader (LoadProvidersConfig -> ResolveModelRef -> modelConfigFrom) and
// the resolved config drives the real request builder: the wire payload
// carries temperature 0.1 and tool_choice "required" exactly as the model
// card demands. A config edit that drops either value fails here even
// though every other file still compiles.
func TestIssue57_LFM8BSamplingReachesProductionWire(t *testing.T) {
	cfg, err := LoadProvidersConfig("../../config/models.json5")
	if err != nil {
		t.Fatalf("LoadProvidersConfig: %v", err)
	}
	mc := ResolveModelRef("local-gguf/lfm-8b-gguf", cfg)
	if mc == nil {
		t.Fatal("local-gguf/lfm-8b-gguf does not resolve — the #57 fixes target a model the loader cannot find")
	}
	if mc.Temperature != 0.1 {
		t.Fatalf("Temperature = %v, want 0.1 (ce6dfbdda: the 8B's tool-call format is fragile at high temperature)", mc.Temperature)
	}
	if mc.ToolChoice != ToolChoiceRequired {
		t.Fatalf("ToolChoice = %q, want %q", mc.ToolChoice, ToolChoiceRequired)
	}
	// The served name must stay LFM-family: the loop's exemplar/prefill-retry
	// gating (internal/agent isLFMFamilyModel) keys on it.
	if !strings.Contains(strings.ToLower(mc.ModelID), "lfm") {
		t.Fatalf("resolved ModelID = %q — no 'lfm' substring; the agent-loop LFM gating would never fire", mc.ModelID)
	}

	// Drive the REAL production constructor with the resolved config: the
	// executor-turn request (tools + action-turn mark) must carry both
	// values on the wire.
	c := NewClient(mc)
	_, payload, err := c.buildChatRequest(
		[]ChatMessage{{Role: RoleUser, Content: "create a file named hello.txt containing the word hello"}},
		mc,
		[]ChatOption{
			WithTools([]ToolDefinition{tcToolDef("file_write")}),
			WithToolChoice(ToolChoiceRequired),
		},
		false,
	)
	if err != nil {
		t.Fatalf("buildChatRequest: %v", err)
	}
	if got := payload["temperature"]; got != 0.1 {
		t.Fatalf("wire temperature = %v, want 0.1", got)
	}
	if got := payload["tool_choice"]; got != ToolChoiceRequired {
		t.Fatalf("wire tool_choice = %v, want %q", got, ToolChoiceRequired)
	}
}

// TestIssue57_PrefillRidesWireAsFinalAssistantMessage (B): the
// half-written tool call (prefillToolCallHint's product) must reach the
// wire as the LAST message, role assistant — the exact shape the
// llama.cpp endpoint continues from (measured 1/1 completion on the 8B).
func TestIssue57_PrefillRidesWireAsFinalAssistantMessage(t *testing.T) {
	c := NewClient(&ModelConfig{ModelID: "LFM2.5-8B-A1B-Q4_K_M.gguf", Temperature: 0.1, ToolChoice: ToolChoiceRequired})
	hint := `{"name": "file_write", "arguments": {`
	_, payload, err := c.buildChatRequest(
		[]ChatMessage{{Role: RoleUser, Content: "create hello.txt"}},
		c.config,
		[]ChatOption{
			WithTools([]ToolDefinition{tcToolDef("file_write")}),
			WithAssistantPrefill(hint),
		},
		false,
	)
	if err != nil {
		t.Fatalf("buildChatRequest: %v", err)
	}
	msgs, ok := payload["messages"].([]map[string]any)
	if !ok || len(msgs) == 0 {
		t.Fatalf("payload messages missing/unexpected type: %T", payload["messages"])
	}
	last := msgs[len(msgs)-1]
	if last["role"] != "assistant" || last["content"] != hint {
		t.Fatalf("final wire message = %v, want the assistant prefill %q", last, hint)
	}
}
