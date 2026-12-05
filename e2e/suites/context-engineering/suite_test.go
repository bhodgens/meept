//go:build e2e

// Package contextengineering is the RED e2e gate suite for the
// context-engineering plan tree (docs/plans/20261202-context-engineering,
// gate leaf 00T). It pins contracts C1-C10 byte-for-byte as failing tests
// BEFORE any implementation leaf lands; the compile-RED undefined-symbol
// list IS the cross-branch agreement inventory (sovereign-parity 00T
// precedent). Tests only — this suite never modifies production code.
//
// Contract inventory pinned here (verbatim shapes in master.md):
//
//	C1  metrics.Store.SessionCacheStats/CacheStats/DetectCacheBreak
//	C2  llm.WithFrozenPrompt ChatOption (firewall early-return bypass)
//	C3  turn prompt snapshot freeze + append-only iterations (loop-internal;
//	    pinned behaviorally through recorded request bodies)
//	C4  llm.MaskingPolicyConfig.Decide (break-even Eq. 2; cadence is wiring)
//	C5  agent Conversation.AppendPrefixBlock/PrefixBlocks render order
//	C6  llm.ProgressiveConfig + daemon WireProgressiveCompactor subscriber
//	C7  config.ContextAssemblerConfig.WorkingMaxTokens (ring capacity)
//	C8  agent.SelectionConfig + agent.SelectBlocks 4-arg canonical shape
//	C9  llm.RuntimeManager SlotInfo/EraseSlot/RewindAndWarm over a fake
//	    llama /slots endpoint (route pinned: /slots/<id>?action=erase)
//	C10 llm.AKVConfig + WithAKV payload fields (probe/400-fallback)
//
// Suite entry: e2e/manifest.json suites[] "context-engineering"; path_map
// appends for internal/agent/, internal/llm/, internal/metrics/.
//
// flagoff_test.go is GREEN from day one (baseline pin); every other file
// is RED for missing-implementation only until its owning branch lands.
package contextengineering

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/bhodgens/meept/e2e/harness"
)

// TestMain is the suite scaffold (leaf 00T T1): standard runner; sandbox
// worlds are built per test via ceStack (harness.Start: scratch daemon +
// FakeLLM upstream + temp MEEPT_HOME, short paths per the macOS sun_path
// cap — the context_warm/memory-defaults idiom).
func TestMain(m *testing.M) {
	os.Exit(m.Run())
}

// ceStack boots the hermetic stack with an optional meept.json5 overlay
// (dotted keys; unknown keys ride through the JSON5 loader untouched —
// that is exactly the pre-landing state the gate exercises).
func ceStack(t *testing.T, overlay map[string]any) *harness.Stack {
	t.Helper()
	var opts []harness.StartOption
	if overlay != nil {
		opts = append(opts, harness.WithConfigOverlay(overlay))
	}
	s := harness.Start(t, opts...)
	s.RegisterProject(t, "ce-project")
	return s
}

// pinChat pins the classifier to the chat lane and scripts the plain chat
// completion (memory-defaults idiom).
func pinChat(s *harness.Stack, reply string) {
	s.Fake.SetClassifierOutput(`{"intent":"chat","confidence":0.95,"reasoning":"pinned chat"}`)
	if reply != "" {
		s.Fake.SetChatText(reply)
	}
}

// mustJSON serializes v deterministically for byte-equality asserts over
// recorded request bodies (json.Marshal of the already-decoded body map).
// HTML escaping is DISABLED: Go's default json.Marshal escapes <, >, and &
// to \u003c/\u003e/\u0026, which would hide every wire marker that carries
// angle brackets (the C4 placeholder `<<<masked: ...>>>`, the TOOL_OUTPUT
// fence literals) from any strings.Contains needle built on this helper —
// the F6/F6b gates count marker bytes on the marshaled form, so the bytes
// must survive marshaling verbatim. The trailing newline json.Encoder
// appends is trimmed to keep the output byte-comparable with the old
// marshal form (equality asserts in append_only/flagoff rely on
// deterministic output, not on the trailing newline).
func mustJSON(v any) string {
	var buf strings.Builder
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return "<unmarshalable>"
	}
	return strings.TrimSuffix(buf.String(), "\n")
}

// requestMessages decodes the messages array of one recorded request body.
func requestMessages(body map[string]any) []any {
	msgs, _ := body["messages"].([]any)
	return msgs
}

// executorRequests filters recorded bodies carrying a tools array (the
// executor lane; classifier/planner/summarizer calls never carry tools).
func executorRequests(f *harness.FakeLLM) []map[string]any {
	var out []map[string]any
	for _, body := range f.Requests() {
		if _, ok := body["tools"].([]any); ok {
			out = append(out, body)
		}
	}
	return out
}

// requestLacksKey asserts the top-level payload key is absent (C10 flag-off
// and AKV-fallback evidence: fields read off the recorded body, never logs).
func requestLacksKey(body map[string]any, key string) bool {
	if _, ok := body[key]; ok {
		return false
	}
	return true
}
