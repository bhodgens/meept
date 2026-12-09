package agent

// MED-ledger fixes, 2026-12-06 regression review (.hermes/audits/
// 2026-12-06-regression-A-agent-llm.md):
//
//   - A-MED-1: a SECOND task-end verdict on an already-claimed turn id is
//     dropped (single-terminal invariant, first-claim-wins stays) but must
//     not vanish at Debug: the refused payload is mapped through the same
//     typed seam the first publication used (relayUserFacingIfTyped) and
//     the mapped USER-FACING sentence is logged at INFO with the turn id
//     and outcome kind.
//   - A-MED-2: a carried masked fence must NEVER be applied to an
//     observation INSIDE the current keepRecent window — when the window
//     shrinks between record and reapply, the fence re-enters the normal
//     candidate path and re-masks exactly once through the idempotent
//     rewrite (byte-equal to a never-carried run), never early via the
//     carry.

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/bus"
	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/internal/task"
	"github.com/bhodgens/meept/pkg/models"
	"github.com/bhodgens/meept/pkg/security"
	"github.com/stretchr/testify/require"
)

// ---------------------------------------------------------------------------
// A-MED-1: second-verdict drop
// ---------------------------------------------------------------------------

// levelCaptureHandler captures slog records so pins can assert the mapped
// user sentence fires at INFO (not Debug) in the claim-refused branch.
type levelCaptureHandler struct {
	mu      sync.Mutex
	records []slog.Record
}

func (h *levelCaptureHandler) Enabled(_ context.Context, _ slog.Level) bool { return true }
func (h *levelCaptureHandler) Handle(_ context.Context, r slog.Record) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.records = append(h.records, r)
	return nil
}
func (h *levelCaptureHandler) WithAttrs(_ []slog.Attr) slog.Handler { return h }
func (h *levelCaptureHandler) WithGroup(_ string) slog.Handler      { return h }

func (h *levelCaptureHandler) suppressedRecords() []slog.Record {
	h.mu.Lock()
	defer h.mu.Unlock()
	var out []slog.Record
	for _, r := range h.records {
		if strings.HasPrefix(r.Message, "turn.terminal relay suppressed") {
			out = append(out, r)
		}
	}
	return out
}

// captureAttrs pulls a string attr out of one record.
func captureAttrs(t *testing.T, r slog.Record, key string) string {
	t.Helper()
	var got string
	found := false
	r.Attrs(func(a slog.Attr) bool {
		if a.Key == key {
			got = a.Value.String()
			found = true
		}
		return true
	})
	if !found {
		t.Fatalf("suppressed-relay record missing %q attr", key)
	}
	return got
}

// TestAMED1_SecondVerdictLoggedNotDropped pins: (a) a second task-end on a
// claimed turn produces NO second turn.terminal (invariant intact) AND an
// INFO log line whose user_sentence attr carries the MAPPED quota sentence
// (qe.UserMessage() copy, not the raw resets_at machine text); (b) the
// first terminal is byte-identical to the un-suppressed relay shape.
//
// RED-PROOF (revert the INFO mapping to the old Debug raw drop): the pin
// fails at the "suppressed-relay record must log at INFO" assertion —
// the captured record's Level is Debug (LevelDebug=4, not LevelInfo=4?
// no: LevelInfo=4 < LevelDebug? no — slog: Debug=4, Info=8 in raw ints;
// the assertion `rec.Level != slog.LevelInfo` fires), and the
// user_sentence attr disappears entirely, failing
// captureAttrs("user_sentence") first.
func TestAMED1_SecondVerdictLoggedNotDropped(t *testing.T) {
	reg, err := task.NewRegistry(filepath.Join(t.TempDir(), "tasks.db"), bus.New(nil, slogDiscardLogger()), slogDiscardLogger())
	if err != nil {
		t.Fatalf("task registry: %v", err)
	}
	t.Cleanup(func() { _ = reg.Close() })

	capture := &levelCaptureHandler{}
	h := NewChatHandler(nil, nil, bus.New(nil, slogDiscardLogger()), slog.New(capture))
	h.SetTurnRegistry(NewTurnRegistry())
	h.SetTaskStore(reg.Store())

	const originalTurnID = "turn-amed1-late-quota"
	const resumedTaskID = "task-amed1-late-quota"
	h.turnRegistry.Register(originalTurnID, "conv-amed1")
	h.completeTurn(originalTurnID)

	tk := task.NewTask("approved quick plan", "do the planned work")
	tk.ID = resumedTaskID
	tk.TurnID = originalTurnID
	if err := reg.Store().Create(tk); err != nil {
		t.Fatalf("create resumed task: %v", err)
	}

	sub := h.bus.Subscribe("test-amed1", "turn.terminal")
	defer h.bus.Unsubscribe(sub)

	// First task-end: completed relay claims the turn id (the real result).
	payload, _ := json.Marshal(map[string]any{
		"task_id":         resumedTaskID,
		"name":            "approved quick plan",
		"completed_jobs":  1,
		"total_jobs":      1,
		"linked_sessions": []string{},
		"result":          "the planned work is done",
		"status":          "completed",
	})
	h.handleTaskCompleted(&models.BusMessage{
		ID: "tc-amed1-first", Type: models.MessageTypeEvent, Source: "test",
		Timestamp: time.Now().UTC(), Payload: payload,
	})
	first := waitTurnTerminal(t, sub)

	// Pin (b): the first terminal is byte-identical to today's shape —
	// same turn id, status, formatted completion card reply (the
	// formatTaskCompletedMessage output, unchanged), empty error, no new
	// payload keys (reply_source task-relay sentinel, empty rejection
	// reason).
	require.Equal(t, originalTurnID, first.TurnID)
	require.Equal(t, "completed", first.Status)
	require.Contains(t, first.Reply, "## task completed: approved quick plan")
	require.Contains(t, first.Reply, "**summary:** the planned work is done")
	require.Equal(t, "", first.Error)
	require.Equal(t, replySourceTaskRelay, first.ReplySource)
	require.Equal(t, "", first.RejectionReason)
	require.Equal(t, "task_completed_relay", first.HandlerCase)
	firstJSON, err := json.Marshal(first)
	require.NoError(t, err)
	require.NotContains(t, string(firstJSON), "rejection_reason\":\"", "first terminal must not carry new payload keys")
	require.NotContains(t, string(firstJSON), "user_sentence", "first terminal must stay untouched by the suppression logging")

	// Second task-end on the SAME turn id: a late task.failed whose error
	// is a typed quota verdict with resets_at (the completed-then-failed
	// shape from the audit). It must NOT publish a second terminal.
	resetAt := time.Now().UTC().Add(2 * time.Hour).Format(time.RFC3339)
	quotaVerdict := "quota limit exceeded: provider=p1 model=m1 code=usage_limit_reached resets_at=" + resetAt
	failPayload, _ := json.Marshal(map[string]any{
		"task_id":         resumedTaskID,
		"name":            "approved quick plan",
		"failed_jobs":     1,
		"completed_jobs":  0,
		"total_jobs":      1,
		"linked_sessions": []string{},
		"error":           quotaVerdict,
	})
	h.handleTaskFailed(&models.BusMessage{
		ID: "tf-amed1-second", Type: models.MessageTypeEvent, Source: "test",
		Timestamp: time.Now().UTC(), Payload: failPayload,
	})
	assertNoSecondTurnTerminal(t, sub)

	// Pin (a): an INFO record carries the MAPPED quota sentence —
	// qe.UserMessage() copy ("quota limit reached ..."), never the raw
	// resets_at machine text.
	recs := capture.suppressedRecords()
	require.Len(t, recs, 1, "exactly one suppressed-relay log line expected")
	rec := recs[0]
	require.Equal(t, slog.LevelInfo, rec.Level,
		"suppressed late verdict must log at INFO (got %v)", rec.Level)
	sentence := captureAttrs(t, rec, "user_sentence")
	require.NotContains(t, sentence, "resets_at=",
		"the logged sentence must be the mapped user copy, not raw machine text")
	require.NotContains(t, sentence, "provider=")
	require.Contains(t, sentence, "quota limit reached",
		"the quota payload must render as the typed quota sentence")
	require.Equal(t, originalTurnID, captureAttrs(t, rec, "turn_id"),
		"the INFO line must carry the turn id")
	require.Equal(t, "task_failed_relay", captureAttrs(t, rec, "handler_case"),
		"the INFO line must carry the outcome kind")
}

// TestAMED1_DuplicateDeliveryLogsDebugNotInfo pins finding 5 (2026-12-08
// regression-meds audit): a BENIGN duplicate task-end delivery on a
// claimed turn — the same task.completed re-published after the turn
// already got its terminal — must stay silent at Debug with a duplicate
// marker. Only a NOVEL verdict (a mapped user sentence that differs from
// the raw payload — the MED-1 shape, pinned above) logs at INFO.
//
// RED-PROOF (flip the levels — Debug for novel, Info for duplicates):
// this pin fails at the "duplicate delivery must NOT log at INFO"
// assertion (an Info record appears), and the INFO pin above fails at
// "suppressed late verdict must log at INFO" — both halves are
// non-vacuous. Mapping behavior is untouched either way: no second
// turn.terminal is asserted as in the pin above.
func TestAMED1_DuplicateDeliveryLogsDebugNotInfo(t *testing.T) {
	reg, err := task.NewRegistry(filepath.Join(t.TempDir(), "tasks.db"), bus.New(nil, slogDiscardLogger()), slogDiscardLogger())
	if err != nil {
		t.Fatalf("task registry: %v", err)
	}
	t.Cleanup(func() { _ = reg.Close() })

	capture := &levelCaptureHandler{}
	h := NewChatHandler(nil, nil, bus.New(nil, slogDiscardLogger()), slog.New(capture))
	h.SetTurnRegistry(NewTurnRegistry())
	h.SetTaskStore(reg.Store())

	const turnID = "turn-amed1-duplicate-delivery"
	const taskID = "task-amed1-duplicate-delivery"
	h.turnRegistry.Register(turnID, "conv-amed1-dup")

	tk := task.NewTask("approved quick plan", "do the planned work")
	tk.ID = taskID
	tk.TurnID = turnID
	if err := reg.Store().Create(tk); err != nil {
		t.Fatalf("create task: %v", err)
	}

	sub := h.bus.Subscribe("test-amed1-dup", "turn.terminal")
	defer h.bus.Unsubscribe(sub)

	// First delivery: the real completed relay claims the turn id.
	payload, _ := json.Marshal(map[string]any{
		"task_id":         taskID,
		"name":            "approved quick plan",
		"completed_jobs":  1,
		"total_jobs":      1,
		"linked_sessions": []string{},
		"result":          "the planned work is done",
		"status":          "completed",
	})
	h.handleTaskCompleted(&models.BusMessage{
		ID: "tc-amed1-dup-first", Type: models.MessageTypeEvent, Source: "test",
		Timestamp: time.Now().UTC(), Payload: payload,
	})
	first := waitTurnTerminal(t, sub)
	require.Equal(t, turnID, first.TurnID)
	require.Equal(t, "completed", first.Status)

	// Second delivery: the SAME benign re-published task.completed on the
	// claimed turn id (the supported duplicate shape from the branch's own
	// comment). No second terminal, and the refusal must log at Debug —
	// never at Info.
	h.handleTaskCompleted(&models.BusMessage{
		ID: "tc-amed1-dup-second", Type: models.MessageTypeEvent, Source: "test",
		Timestamp: time.Now().UTC(), Payload: payload,
	})
	assertNoSecondTurnTerminal(t, sub)

	recs := capture.suppressedRecords()
	require.Len(t, recs, 1, "exactly one suppressed-relay record expected")
	rec := recs[0]
	require.NotEqual(t, slog.LevelInfo, rec.Level,
		"duplicate delivery must NOT log at INFO (benign idempotent re-map)")
	require.Equal(t, slog.LevelDebug, rec.Level,
		"duplicate delivery must log at Debug (got %v)", rec.Level)
	require.Equal(t, "duplicate", captureAttrs(t, rec, "delivery"),
		"the Debug line must carry the duplicate marker")
	require.Equal(t, turnID, captureAttrs(t, rec, "turn_id"))
}

// TestAMED1_NovelSuppressedVerdictStillLogsInfo pins the non-vacuous half
// of finding 5 at the HANDLER seam (the pin above already covers the
// typed-quota shape end-to-end through handleTaskFailed): a direct call to
// publishTaskTerminalRelay with a NOVEL unmapped payload — the machine
// verdict text still transforms under relayUserFacingIfTyped — must keep
// logging at INFO with delivery=novel. Flipping the levels (Debug for
// novel) fails this assertion.
func TestAMED1_NovelSuppressedVerdictStillLogsInfo(t *testing.T) {
	capture := &levelCaptureHandler{}
	h := NewChatHandler(nil, nil, bus.New(nil, slogDiscardLogger()), slog.New(capture))
	h.SetTurnRegistry(NewTurnRegistry())

	const turnID = "turn-amed1-novel-suppressed"
	const taskID = "task-amed1-novel"
	// The relay re-derives the turn id from the task→turn edge: attach it
	// so the second delivery actually collides with a CLAIMED id (a
	// detached task would mint a fresh id and claim successfully — no
	// suppression, no record).
	h.turnRegistry.Register(turnID, "conv-amed1-novel")
	h.turnRegistry.AttachTask(turnID, taskID)

	// Claim the turn directly, then re-deliver with a raw machine verdict
	// that relayUserFacingIfTyped still maps (novel shape).
	if _, claimed := h.claimTurnTerminalRelay(turnID); !claimed {
		t.Fatalf("first claim must succeed")
	}
	resetAt := time.Now().UTC().Add(2 * time.Hour).Format(time.RFC3339)
	machineVerdict := "quota limit exceeded: provider=p1 model=m1 code=usage_limit_reached resets_at=" + resetAt
	h.publishTaskTerminalRelay(taskID, []string{}, "task_failed_relay", "failed", "reply", machineVerdict, "")

	recs := capture.suppressedRecords()
	require.Len(t, recs, 1, "exactly one suppressed-relay record expected")
	rec := recs[0]
	require.Equal(t, slog.LevelInfo, rec.Level,
		"novel suppressed verdict must still log at INFO (got %v)", rec.Level)
	require.Equal(t, "novel", captureAttrs(t, rec, "delivery"))
	sentence := captureAttrs(t, rec, "user_sentence")
	require.Contains(t, sentence, "quota limit reached",
		"the novel verdict must render as the typed quota sentence")
	require.NotContains(t, sentence, "resets_at=")
}

// ---------------------------------------------------------------------------
// A-MED-2: masked-carry window edge
// ---------------------------------------------------------------------------

// TestAMED2_CarriedFenceNeverAppliedInsideShrunkWindow pins (a): a fence
// recorded at depth 0 under keepRecent K1=2 is skipped by the carry when
// the window shrinks to K2=1 (the fence falls to depth 0 there too — the
// boundary moved under it). The fresh observation keeps RAW fence bytes
// after the reapply and is masked EXACTLY ONCE through the normal
// candidate rewrite, byte-equal to a never-carried run.
//
// RED-PROOF (revert the age gate: drop `if currentDepth < rec.age
// { continue }`): the carry restores masked bytes onto the fence inside
// the shrunk window BEFORE the candidate pass judges it, and the
// "fresh observation must still carry RAW fence bytes after the reapply"
// assertion fails with the placeholder already in place.
func TestAMED2_CarriedFenceNeverAppliedInsideShrunkWindow(t *testing.T) {
	secChecker := security.NewPermissionChecker(security.Config{})
	testBus := bus.New(nil, slogDiscardLogger())
	loop := NewAgentLoop("amed2-session", "/tmp",
		WithLLMChatter(newMockChatter(&llm.Response{Content: "done", FinishReason: "stop"})),
		WithSecurityChecker(secChecker),
		WithMessageBus(testBus),
	)

	start := llm.ToolOutputMarkerStart("call-shrink")
	orig := joinToolOutputFence(start,
		"original observation payload kept in history", llm.ToolOutputMarkerEnd)
	masked := rewriteMaskedFence(orig, 42)

	// Record-time shape (what the wired path writes): the fence is masked
	// at beyond-boundary depth 1 under K1=2 — three newer observations
	// stand between it and the window edge.
	recordView := []llm.ChatMessage{
		{Role: llm.RoleTool, Content: masked}, // just-rewritten fence
		{Role: llm.RoleTool, Content: joinToolOutputFence(llm.ToolOutputMarkerStart("call-n1"), "newer payload one", llm.ToolOutputMarkerEnd)},
		{Role: llm.RoleTool, Content: joinToolOutputFence(llm.ToolOutputMarkerStart("call-n2"), "newer payload two", llm.ToolOutputMarkerEnd)},
		{Role: llm.RoleTool, Content: joinToolOutputFence(llm.ToolOutputMarkerStart("call-n3"), "newer payload three", llm.ToolOutputMarkerEnd)},
	}
	originals := map[string]string{start: orig}
	loop.recordMaskedFences(recordView, 2, originals)

	// Apply-time shape: the token-budget window shrank and the older
	// observations dropped out of the view while the call RE-EXECUTED
	// (fresh bytes, same start line). The fence now presents at
	// beyond-boundary depth 0 under K2=1 — one newer observation — which
	// is SHALLOWER than its recorded depth 1: the fence has fallen back
	// toward the window edge, so the carry must not apply and the normal
	// candidate path owns it.
	freshView := []llm.ChatMessage{
		{Role: llm.RoleTool, Content: orig}, // fresh bytes, same start line
		{Role: llm.RoleTool, Content: joinToolOutputFence(llm.ToolOutputMarkerStart("call-n4"), "newest payload four", llm.ToolOutputMarkerEnd)},
	}
	loop.reapplyMaskedFences(freshView, 1)

	// Pin (a), step 1: the fresh observation must still carry RAW fence
	// bytes — the carry must not have applied inside the shrunk window.
	require.False(t, isMaskedFence(freshView[0].Content),
		"carried masked bytes must never land on an observation inside the current keepRecent window")
	require.Equal(t, orig, freshView[0].Content)

	// Pin (a), step 2: the normal candidate pass masks it EXACTLY ONCE,
	// byte-equal to a never-carried run.
	neverCarried := []llm.ChatMessage{
		{Role: llm.RoleTool, Content: orig},
		{Role: llm.RoleTool, Content: joinToolOutputFence(llm.ToolOutputMarkerStart("call-n4"), "newest payload four", llm.ToolOutputMarkerEnd)},
	}
	policy := llm.MaskingPolicyConfig{
		Enabled:               true,
		KeepRecent:            1,
		CadenceMultiplier:     1,
		CachePriceRatio:       0.1,
		BreakEven:             false,
		MinSavingsFloorTokens: 1,
	}
	gotMasked, _ := loop.runPromptMaskingPass(freshView, policy, 4)
	require.Equal(t, 1, gotMasked, "the fence must be masked exactly once via the normal rewrite")
	neverCarriedView := append([]llm.ChatMessage{}, neverCarried...)
	ncMasked, _ := loop.runPromptMaskingPass(neverCarriedView, policy, 4)
	require.Equal(t, 1, ncMasked)
	require.Equal(t, neverCarriedView[0].Content, freshView[0].Content,
		"the re-masked bytes must be byte-equal to a never-carried run")
	require.True(t, isMaskedFence(freshView[0].Content))
	require.Equal(t, 1, strings.Count(freshView[0].Content, "<<<masked: "), "no nested placeholders")
}

// TestAMED2_StableWindowCarryByteIdentical pins (b): with the window
// UNCHANGED between record and reapply, the carry behavior is
// byte-identical to today's restore — the cached masked bytes land on the
// aged observation verbatim, and the inside-window exempt set is untouched.
func TestAMED2_StableWindowCarryByteIdentical(t *testing.T) {
	secChecker := security.NewPermissionChecker(security.Config{})
	testBus := bus.New(nil, slogDiscardLogger())
	loop := NewAgentLoop("amed2b-session", "/tmp",
		WithLLMChatter(newMockChatter(&llm.Response{Content: "done", FinishReason: "stop"})),
		WithSecurityChecker(secChecker),
		WithMessageBus(testBus),
	)

	start := llm.ToolOutputMarkerStart("call-stable")
	orig := joinToolOutputFence(start, "stable-window payload", llm.ToolOutputMarkerEnd)
	masked := rewriteMaskedFence(orig, 42)

	// Record: keepRecent=1, fence at depth 0 (the beyond-boundary edge).
	recordView := []llm.ChatMessage{
		{Role: llm.RoleTool, Content: masked},
		{Role: llm.RoleTool, Content: joinToolOutputFence(llm.ToolOutputMarkerStart("call-s1"), "newer payload", llm.ToolOutputMarkerEnd)},
	}
	loop.recordMaskedFences(recordView, 1, map[string]string{start: orig})

	// Reapply with the SAME window: the aged fence gets the exact masked
	// bytes back (the #236 byte-consistency restore, unchanged).
	view := []llm.ChatMessage{
		{Role: llm.RoleTool, Content: orig},
		{Role: llm.RoleTool, Content: joinToolOutputFence(llm.ToolOutputMarkerStart("call-s2"), "newer payload", llm.ToolOutputMarkerEnd)},
	}
	loop.reapplyMaskedFences(view, 1)
	require.Equal(t, masked, view[0].Content,
		"stable-window carry must restore the exact masked bytes (today's behavior)")

	// The newest observation is still exempt.
	require.False(t, isMaskedFence(view[1].Content),
		"the newest observation is never masked by the carry")

	// A fence at depth 0 with keepRecent=1 and NO newer observation stays
	// exempt (view2 shape from the #236 pin, byte-identical).
	view3 := []llm.ChatMessage{{Role: llm.RoleTool, Content: orig}}
	loop.reapplyMaskedFences(view3, 1)
	require.Equal(t, orig, view3[0].Content)
}

// TestAMED2_ByteConsistencySkipsFreshBytes pins the A-MED-2 byte-guard
// half: a re-executed call-id whose fence content DIFFERS from the
// recorded original must not receive the stale masked bytes — the carry
// skips it and the fresh bytes stand.
func TestAMED2_ByteConsistencySkipsFreshBytes(t *testing.T) {
	secChecker := security.NewPermissionChecker(security.Config{})
	testBus := bus.New(nil, slogDiscardLogger())
	loop := NewAgentLoop("amed2c-session", "/tmp",
		WithLLMChatter(newMockChatter(&llm.Response{Content: "done", FinishReason: "stop"})),
		WithSecurityChecker(secChecker),
		WithMessageBus(testBus),
	)

	start := llm.ToolOutputMarkerStart("call-reexec")
	orig := joinToolOutputFence(start, "first execution payload", llm.ToolOutputMarkerEnd)
	masked := rewriteMaskedFence(orig, 42)
	recordView := []llm.ChatMessage{
		{Role: llm.RoleTool, Content: masked},
		{Role: llm.RoleTool, Content: joinToolOutputFence(llm.ToolOutputMarkerStart("call-r1"), "newer payload", llm.ToolOutputMarkerEnd)},
	}
	loop.recordMaskedFences(recordView, 1, map[string]string{start: orig})

	// Re-executed same-call-id with FRESH bytes (same start line, new
	// content), still aged past the boundary.
	fresh := joinToolOutputFence(start, "second execution payload", llm.ToolOutputMarkerEnd)
	view := []llm.ChatMessage{
		{Role: llm.RoleTool, Content: fresh},
		{Role: llm.RoleTool, Content: joinToolOutputFence(llm.ToolOutputMarkerStart("call-r2"), "newer payload", llm.ToolOutputMarkerEnd)},
	}
	loop.reapplyMaskedFences(view, 1)
	require.Equal(t, fresh, view[0].Content,
		"fresh bytes under a colliding start line must never be clobbered by the carry")
	require.False(t, isMaskedFence(view[0].Content))
}

// TestAMED2_WiredCarryEndToEnd pins the legacy-lane wired path: a real
// multi-iteration turn with the SAME call-id re-presented shows the
// carry still masking aged fences (the #236 contract) while the
// decision-count bound from the #236 pin holds — the carry never masks a
// fence instance inside the current window.
func TestAMED2_WiredCarryEndToEnd(t *testing.T) {
	decisionMu := sync.Mutex{}
	shouldMaskFirings := 0
	capLogger := slog.New(&decisionCountingHandler{cb: func(_ string, _ int) {
		decisionMu.Lock()
		shouldMaskFirings++
		decisionMu.Unlock()
	}})

	probe := &amed2Chatter{total: 4}
	registry := NewPlaceholderToolRegistry()
	registry.Register(NewMockTool("noop_tool", "no-op test tool", func(ctx context.Context, args map[string]any) (any, error) {
		return map[string]any{"output": strings.Repeat("amed2 wired payload. ", 900)}, nil
	}))
	ToolActionMap["noop_tool"] = "platform_read"
	t.Cleanup(func() { delete(ToolActionMap, "noop_tool") })

	secChecker := security.NewPermissionChecker(security.Config{})
	testBus := bus.New(nil, slogDiscardLogger())
	loop := NewAgentLoop("test-session", "/tmp",
		WithLLMChatter(probe),
		WithToolRegistry(registry),
		WithSecurityChecker(secChecker),
		WithMessageBus(testBus),
		WithLoopLogger(capLogger),
		WithAgentConfig(AgentConfig{
			MaxIterations: 8,
			PromptMasking: PromptMaskingAgentConfig{
				Enabled:               true,
				KeepRecent:            1,
				CadenceMultiplier:     1,
				CachePriceRatio:       0.1,
				BreakEven:             false,
				MinSavingsFloorTokens: 4000,
				StaticRemainingCalls:  4,
			},
		}),
	)
	loop.executor = NewExecutor(registry, secChecker)

	_, err := loop.RunOnce(context.Background(), "amed2 wired probe", "conv-amed2-wired")
	require.NoError(t, err)
	require.GreaterOrEqual(t, len(probe.requests), 3)

	// Same aged-bound witness as the #236 pin: at request N with N-1
	// same-start observations and KeepRecent=1, at most (N-1)-1 may be
	// masked. The age gate cannot tighten this (the window is constant
	// here — this run pins (b) wired: stable-window byte identity), but a
	// regression that re-arms the carry inside the window would breach it.
	for reqIdx, req := range probe.requests {
		maskedHere := 0
		obsHere := 0
		for _, msg := range req {
			if msg.Role != llm.RoleTool {
				continue
			}
			if _, _, _, ok := splitToolOutputFence(msg.Content); !ok {
				continue
			}
			obsHere++
			if isMaskedFence(msg.Content) {
				maskedHere++
			}
		}
		agedBound := max(0, obsHere-1)
		require.LessOrEqual(t, maskedHere, agedBound,
			"request %d: %d masked observations exceed the aged bound %d — the carry masked inside the window",
			reqIdx+1, maskedHere, agedBound)
	}
	require.Positive(t, shouldMaskFirings, "the masking pass never fired — probe miswired")
}

// amed2Chatter is a multi-iteration scripted chatter re-presenting the
// SAME call-id every request (the G-00T wire-probe shape).
type amed2Chatter struct {
	mu       sync.Mutex
	requests [][]llm.ChatMessage
	calls    int
	total    int
}

func (m *amed2Chatter) Chat(ctx context.Context, messages []llm.ChatMessage, opts ...llm.ChatOption) (*llm.Response, error) {
	m.mu.Lock()
	m.requests = append(m.requests, append([]llm.ChatMessage{}, messages...))
	call := m.calls
	m.calls++
	m.mu.Unlock()
	if call < m.total-1 {
		return &llm.Response{
			Content:      "calling tool",
			FinishReason: "tool_calls",
			ToolCalls: []llm.ToolCall{
				{ID: "tc-amed2-same", Type: "function", Function: llm.ToolCallFunction{Name: "noop_tool", Arguments: "{}"}},
			},
		}, nil
	}
	return &llm.Response{Content: "amed2 pin done", FinishReason: "stop"}, nil
}

func (m *amed2Chatter) ChatWithProgress(ctx context.Context, messages []llm.ChatMessage, progress llm.ProgressCallback, opts ...llm.ChatOption) (*llm.Response, error) {
	return m.Chat(ctx, messages, opts...)
}

func (m *amed2Chatter) Config() *llm.ModelConfig {
	return &llm.ModelConfig{ModelID: "amed2-probe"}
}

// silence unused-import guards for helpers only used in some builds
var (
	_ = bytes.Compare
)
