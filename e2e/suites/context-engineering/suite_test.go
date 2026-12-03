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
	"context"
	"encoding/json"
	"os"
	"testing"

	"github.com/bhodgens/meept/e2e/harness"
	"github.com/bhodgens/meept/internal/llm"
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
func mustJSON(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return "<unmarshalable>"
	}
	return string(b)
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

// ceStubChatter is the in-process llm.Chatter double for contract-level
// tests (boundary-hardening bhStubChatter shape).
type ceStubChatter struct {
	resp *llm.Response
	seen [][]llm.ChatMessage
}

func (c *ceStubChatter) Chat(_ context.Context, msgs []llm.ChatMessage, _ ...llm.ChatOption) (*llm.Response, error) {
	cp := make([]llm.ChatMessage, len(msgs))
	copy(cp, msgs)
	c.seen = append(c.seen, cp)
	if c.resp != nil {
		return c.resp, nil
	}
	return &llm.Response{Content: "ce-stub-ok", FinishReason: "stop"}, nil
}

func (c *ceStubChatter) ChatWithProgress(ctx context.Context, msgs []llm.ChatMessage, _ llm.ProgressCallback, opts ...llm.ChatOption) (*llm.Response, error) {
	return c.Chat(ctx, msgs, opts...)
}

func (c *ceStubChatter) Config() *llm.ModelConfig {
	return &llm.ModelConfig{ModelID: "ce-stub"}
}
