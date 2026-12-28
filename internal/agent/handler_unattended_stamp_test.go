package agent

// C6 unattended-stamp pins (leaf 03-unattended-perms/01): the handler
// parses the scheduler's posture keys off the chat.request payload and
// threads them onto the resolved turn's loop + tool context. A payload
// without source=="scheduler" (every interactive turn) takes the stamping
// path not at all — posture ok=false, zero behavior change (D2).

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/bus"
	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/internal/tools"
	"github.com/bhodgens/meept/pkg/models"
	"github.com/bhodgens/meept/pkg/security"
)

// ChatRequest is the wire contract: the scheduler stamps source/job_id and
// (non-default posture only) permission/session_root. Legacy payloads
// without the keys decode to empty fields.
func TestChatRequest_UnattendedStampParsed(t *testing.T) {
	raw := `{"message":"m","conversation_id":"c","source":"scheduler",` +
		`"job_id":"sched-7","permission":"read-only","session_root":"/srv/root"}`
	var req ChatRequest
	if err := json.Unmarshal([]byte(raw), &req); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if req.Source != "scheduler" || req.JobID != "sched-7" ||
		req.Permission != "read-only" || req.SessionRoot != "/srv/root" {
		t.Fatalf("stamp fields lost: %+v", req)
	}
	var legacy ChatRequest
	if err := json.Unmarshal([]byte(`{"message":"m","conversation_id":"c"}`), &legacy); err != nil {
		t.Fatalf("legacy unmarshal: %v", err)
	}
	if legacy.Source != "" || legacy.JobID != "" || legacy.Permission != "" || legacy.SessionRoot != "" {
		t.Fatalf("legacy payload gained stamps: %+v", legacy)
	}
}

// The handler resolves the posture off the parsed request: scheduler
// source only, with the [scheduler] default_permission knob applied when
// the payload carries no posture (master A1 R13 — resolution happens at
// delivery time, never retro-applied).
func TestChatHandler_UnattendedPostureResolution(t *testing.T) {
	loop := NewAgentLoop("test-session", "/tmp")
	h := NewChatHandler(loop, nil, nil, slogDiscardLogger())

	// Interactive turn: never unattended regardless of stray fields.
	if _, ok := h.unattendedPostureFor(ChatRequest{}); ok {
		t.Fatal("sourceless turn reported unattended")
	}
	if _, ok := h.unattendedPostureFor(ChatRequest{Source: "cli", Permission: "read-only"}); ok {
		t.Fatal("non-scheduler source reported unattended")
	}

	// Scheduler turn with an explicit posture.
	p, ok := h.unattendedPostureFor(ChatRequest{Source: "scheduler", JobID: "j1", Permission: "workspace-write", SessionRoot: "/r"})
	if !ok || p.Source != "scheduler" || p.JobID != "j1" || p.Permission != "workspace-write" || p.SessionRoot != "/r" {
		t.Fatalf("scheduler posture = %+v ok=%v", p, ok)
	}
	// Explicit "full" normalizes to the empty posture (today's behavior).
	p, ok = h.unattendedPostureFor(ChatRequest{Source: "scheduler", Permission: "full"})
	if !ok || p.Permission != "" {
		t.Fatalf("full posture = %+v, want Permission \"\"", p)
	}
	// Empty posture + knob unset: today's posture.
	h.SetSchedulerDefaultPermission("")
	p, ok = h.unattendedPostureFor(ChatRequest{Source: "scheduler"})
	if !ok || p.Permission != "" {
		t.Fatalf("default posture = %+v", p)
	}
	// Empty posture + knob read-only: knob materializes (R13 handler-side).
	h.SetSchedulerDefaultPermission("read-only")
	p, ok = h.unattendedPostureFor(ChatRequest{Source: "scheduler", JobID: "j2"})
	if !ok || p.Permission != "read-only" {
		t.Fatalf("knob posture = %+v ok=%v, want read-only", p, ok)
	}
	// A junk posture value on the wire never trusts through: degrades to
	// the resolved knob posture, never an unknown string.
	p, _ = h.unattendedPostureFor(ChatRequest{Source: "scheduler", Permission: "sudo-mode"})
	if p.Permission != "read-only" {
		t.Fatalf("junk wire posture leaked: %+v", p)
	}
	// Setter normalizes: a junk knob reads back as no-knob.
	h.SetSchedulerDefaultPermission("bogus")
	p, _ = h.unattendedPostureFor(ChatRequest{Source: "scheduler"})
	if p.Permission != "" {
		t.Fatalf("bogus knob leaked: %+v", p)
	}
}

// TestChatHandler_ExplicitFullOutranksDefaultPermission pins bughunt C-03:
// the [scheduler] default_permission knob applies ONLY to a delivery that
// never declared a posture (the plan contract's `cfg.Permission == ""`
// scope). An explicit wire "full" — now stamped by scheduler.AgentJob.deliver
// — must SURVIVE a tightening knob, and an unset posture must INHERIT it.
// Both halves are asserted against the same knob value so neither can pass
// vacuously.
func TestChatHandler_ExplicitFullOutranksDefaultPermission(t *testing.T) {
	loop := NewAgentLoop("test-session", "/tmp")
	h := NewChatHandler(loop, nil, nil, slogDiscardLogger())
	h.SetSchedulerDefaultPermission("read-only")

	// Explicit "full" declaration: not tightened by the knob.
	p, ok := h.unattendedPostureFor(ChatRequest{Source: "scheduler", JobID: "j-full", Permission: "full"})
	if !ok || p.Permission != "" {
		t.Fatalf("explicit full was tightened by the knob: %+v (ok=%v)", p, ok)
	}
	// Unset posture: the knob applies (today's behavior, unchanged).
	p, ok = h.unattendedPostureFor(ChatRequest{Source: "scheduler", JobID: "j-unset"})
	if !ok || p.Permission != "read-only" {
		t.Fatalf("unset posture did not inherit the knob: %+v (ok=%v)", p, ok)
	}
	// Workspace-write still wins over the knob verbatim (regression guard).
	p, _ = h.unattendedPostureFor(ChatRequest{Source: "scheduler", JobID: "j-ww", Permission: "workspace-write", SessionRoot: "/r"})
	if p.Permission != "workspace-write" || p.SessionRoot != "/r" {
		t.Fatalf("workspace-write posture lost: %+v", p)
	}
}

// unattendedProbeLoop builds a loop whose one tool records the posture it
// sees on the dispatch context — the same probe shape as
// autonomous_context_test.go.
func unattendedProbeLoop(t *testing.T, seen *[]tools.UnattendedPosture, seenOK *[]bool) *AgentLoop {
	t.Helper()
	registry := NewPlaceholderToolRegistry()
	// file_read (not file_write): leaf 03/02's posture gate now DENIES
	// file_write under a read-only stamp — this pin tests ctx REACH of the
	// stamp at the dispatch site, and an enforced-deny would stop the tool
	// body before the probe records. file_read is outside the read-only
	// deny set, so the probe still runs on the stamped turn.
	registry.Register(NewMockTool("file_read", "records posture", func(ctx context.Context, _ map[string]any) (any, error) {
		p, ok := tools.UnattendedPostureFromContext(ctx)
		*seen = append(*seen, p)
		*seenOK = append(*seenOK, ok)
		return map[string]any{"ok": true}, nil
	}))
	secChecker := security.NewPermissionChecker(security.Config{})
	loop := NewAgentLoop("test-session", "/tmp",
		WithToolRegistry(registry),
		WithSecurityChecker(secChecker),
	)
	loop.executor = NewExecutor(registry, secChecker)
	return loop
}

var unattendedProbeCalls = []llm.ToolCall{
	{ID: "tc-1", Function: llm.ToolCallFunction{Name: "file_read", Arguments: `{"path":"/tmp/x"}`}},
}

// The loop stamp reaches the tool-dispatch context (the leaf 02 gate reads
// it there) and NEVER survives the unattended turn on a shared loop.
func TestUnattendedPostureReachesToolContext(t *testing.T) {
	var seen []tools.UnattendedPosture
	var seenOK []bool
	loop := unattendedProbeLoop(t, &seen, &seenOK)

	// Interactive baseline: nothing stamped, tool sees ok=false.
	loop.executeToolCalls(context.Background(), unattendedProbeCalls)
	if len(seenOK) != 1 || seenOK[0] {
		t.Fatalf("interactive turn saw an unattended posture: %+v", seen)
	}

	// Scheduler turn: the handler-equivalent stamp threads through.
	loop.SetUnattendedPosture(tools.UnattendedPosture{Source: "scheduler", JobID: "j", Permission: "read-only"})
	seen, seenOK = nil, nil
	loop.executeToolCalls(context.Background(), unattendedProbeCalls)
	if len(seenOK) != 1 || !seenOK[0] {
		t.Fatalf("scheduler turn did not reach tool ctx: %+v", seen)
	}
	if seen[0].Permission != "read-only" || seen[0].JobID != "j" {
		t.Fatalf("tool saw wrong posture: %+v", seen[0])
	}

	// The next interactive turn on the SAME loop is clean again (the
	// handler clears after the turn — no latch, same posture as the
	// autonomous-marker pin).
	loop.SetUnattendedPosture(tools.UnattendedPosture{})
	seen, seenOK = nil, nil
	loop.executeToolCalls(context.Background(), unattendedProbeCalls)
	if len(seenOK) != 1 || seenOK[0] {
		t.Fatalf("posture latched across turns: %+v", seen)
	}
}

// Handler-level end-to-end: handleRequest with a scheduler-stamped payload
// arms the resolved loop's posture for the turn and clears it afterwards.
func TestHandleRequestSchedulerTurnStampsLoop(t *testing.T) {
	msgBus := bus.New(nil, slogDiscardLogger())
	loop := NewAgentLoop("test-session", "/tmp")
	h := NewChatHandler(loop, nil, msgBus, slogDiscardLogger())

	payload, _ := json.Marshal(ChatRequest{
		Message:        "scheduled probe",
		ConversationID: "conv-unattended",
		Source:         "scheduler",
		JobID:          "sched-42",
		Permission:     "read-only",
	})
	reqMsg := &models.BusMessage{
		ID:        "req-unattended",
		Type:      models.MessageTypeRequest,
		Source:    "scheduler",
		Timestamp: time.Now().UTC(),
		Payload:   payload,
	}
	h.handleRequest(context.Background(), reqMsg)

	// Mid-turn stamp proof: the getter saw it while the turn ran is not
	// directly observable after return (the turn has cleared it by
	// design); assert the clear + the resolution contract instead —
	// the posture the handler resolved for THIS request:
	var decoded ChatRequest
	if err := json.Unmarshal(payload, &decoded); err != nil {
		t.Fatalf("decode: %v", err)
	}
	p, ok := h.unattendedPostureFor(decoded)
	if !ok || p.Permission != "read-only" || p.JobID != "sched-42" {
		t.Fatalf("handler resolution = %+v ok=%v", p, ok)
	}
	if got := loop.GetUnattendedPosture(); got != (tools.UnattendedPosture{}) {
		t.Fatalf("posture survived the turn (latch leak): %+v", got)
	}
}
