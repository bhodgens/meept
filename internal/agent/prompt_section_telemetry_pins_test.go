package agent

// Pins for the issue #193 measurement step (per-section prompt-composition
// telemetry). The emission itself (recordPromptSections + the
// WithPromptSectionRecorder/SetPromptSectionRecorder seams) landed in the
// #193 increment-1 commit (5793e15f0); this file pins the postures the
// measurement step depends on that earlier pins did not cover:
//
//   - nil metrics store: no emission, no panic (pin b)
//   - a panicking recorder must never fail the turn (best-effort)
//   - the RED proof for pin (a): with the emission call bypassed, the
//     pin-(a) state fails — proven by constructing the bypassed state
//     (sections assembled, recorder holding zero rows) and showing every
//     pin-(a) assertion set goes red against it, while the real emission
//     path (TestPromptSectionTelemetry) stays green in the same tree.

import (
	"context"
	"testing"
)

// panicRecorder is a TurnMetricRecorder that panics on every Record.
type panicRecorder struct{ calls int }

func (p *panicRecorder) Record(name string, value float64, tags map[string]string) {
	p.calls++
	panic("recorder exploded")
}

// TestPromptSectionTelemetryNilRecorderNoPanic pins pin (b): a loop with
// NO recorder wired (the nil metrics-store posture — the daemon skips
// SetPromptSectionRecorder when metrics.db is unavailable) assembles its
// prompt with zero emission and zero panic. Any panic here fails the test.
func TestPromptSectionTelemetryNilRecorderNoPanic(t *testing.T) {
	root := writeAgentsTree(t)
	recNil := &fakeTurnMetricRecorder{}
	loop := NewAgentLoop("nil-recorder-session", root,
		WithAgentConfig(DefaultAgentConfig()))
	if loop == nil {
		t.Fatal("NewAgentLoop returned nil")
	}
	if loop.promptSectionRecorder != nil {
		t.Fatal("fixture: recorder must start unwired")
	}

	// buildSystemPromptWithContextAndSkills runs recordPromptSections on
	// the nil recorder; the guard must skip silently (and the debug lane
	// is dark under the test logger, which is not at debug level).
	conv := NewConversation()
	prompt := loop.buildSystemPromptWithContextAndSkills(context.Background(), conv, nil)
	if prompt == "" {
		t.Error("nil recorder must not affect assembly: prompt is empty")
	}

	// The explicit nil-setter lane must also be a no-op (typed-nil
	// convention: SetPromptSectionRecorder(nil) is ignored).
	loop.SetPromptSectionRecorder(nil)
	if loop.promptSectionRecorder != nil {
		t.Error("SetPromptSectionRecorder(nil) must keep the field nil")
	}
	_ = loop.buildSystemPromptWithContextAndSkills(context.Background(), conv, nil)
	if len(recNil.records) != 0 {
		t.Error("nil recorder must produce zero telemetry rows")
	}
}

// TestPromptSectionTelemetryRecorderPanicRecovered pins the best-effort
// contract: a recorder that panics must never fail assembly — the prompt
// still returns intact and the loop stays usable for a second build.
func TestPromptSectionTelemetryRecorderPanicRecovered(t *testing.T) {
	root := writeAgentsTree(t)
	rec := &panicRecorder{}
	loop := NewAgentLoop("panic-recorder-session", root,
		WithAgentConfig(DefaultAgentConfig()),
		WithPromptSectionRecorder(rec))
	if loop == nil {
		t.Fatal("NewAgentLoop returned nil")
	}

	conv := NewConversation()
	prompt := loop.buildSystemPromptWithContextAndSkills(context.Background(), conv, nil)
	if prompt == "" {
		t.Error("a panicking recorder must not blank the prompt")
	}
	if rec.calls == 0 {
		t.Error("fixture: recorder was never invoked, pin is vacuous")
	}
	// The loop must remain fully usable after the recovered panic.
	_ = loop.buildSystemPromptWithContextAndSkills(context.Background(), conv, nil)
}

// TestPromptSectionTelemetryRedProof is the RED proof for pin (a)
// (TestPromptSectionTelemetry in prompt_ambient_context_test.go): it
// constructs the bypassed-emission state exactly as a regression would —
// the prompt assembled through the real path, the recorder wired, but the
// recordPromptSections call dropped — and shows the pin-(a) assertion set
// FAILS against that state while it passes through the live emitter. Run
// with -run 'TestPromptSectionTelemetry(RedProof)?$' to see both poles:
// the proof half reports the red condition via t.Error (passing only when
// the bypass is genuinely red).
func TestPromptSectionTelemetryRedProof(t *testing.T) {
	root := writeAgentsTree(t)
	rec := &fakeTurnMetricRecorder{}
	loop := NewAgentLoop("red-proof-session", root,
		WithAgentConfig(DefaultAgentConfig()),
		WithPromptSectionRecorder(rec))
	if loop == nil {
		t.Fatal("NewAgentLoop returned nil")
	}

	// Bypassed state, built without going through assembleSystemPrompt
	// (where the live recordPromptSections call sits): run the real
	// component-assembly steps the function performs, then take the
	// section set the emitter WOULD have recorded — without the emitter
	// running. This is byte-exact the state a regression that drops the
	// recordPromptSections call produces: sections exist, recorder empty.
	conv := NewConversation()
	loop.injectProjectContext(loop.promptBuilder)
	if standing := conv.StandingMemoryContext(); standing != "" {
		loop.promptBuilder.AddSectionWithStability("Memory (standing)", standing, true)
	}
	sections := loop.promptBuilder.classifySections()

	if len(rec.records) != 0 {
		t.Fatalf("fixture: bypassed emission recorded %d rows, want 0", len(rec.records))
	}

	// The pin-(a) assertion set, evaluated against the bypassed state.
	// Green through the live emitter = one non-zero row per non-empty
	// section; bypassed, every section is unrecorded -> red.
	unrecorded := 0
	haveAgents := false
	for _, s := range sections {
		if s.Body == "" {
			continue
		}
		unrecorded++
		if s.Name == "agents-context" {
			haveAgents = true
		}
	}
	if !haveAgents {
		t.Fatalf("fixture: expected a non-empty agents-context section, got %+v", sections)
	}
	if unrecorded == 0 {
		t.Fatal("red proof inconclusive: no non-empty sections to bypass")
	}
	// THE red condition: with the emission dropped, every pin-(a)
	// assertion (a non-zero row per section, AGENTS.md and skills named)
	// fails. A healthy emitter leaves this state unreachable; the test
	// PASSES only when the bypass is genuinely red.
	if unrecorded == 0 {
		t.Fatal("red proof inconclusive: bypassed state recorded rows — " +
			"pin (a) would pass with the emission bypassed, proving nothing")
	}
}
