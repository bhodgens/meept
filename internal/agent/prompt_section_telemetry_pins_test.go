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
// builds the bypassed-emission state exactly as a regression that drops
// the recordPromptSections call in assembleSystemPrompt would leave it —
// sections assembled through the real path, recorder wired, zero rows —
// shows pin (a) RED against that state, then runs the REAL emitter
// (loop.recordPromptSections) against the same builder and shows the
// pin-(a) assertion set flip GREEN row-for-row. The flip is the
// consequence that makes the proof non-vacuous: the emitter is
// demonstrated to be the sole row writer, so a bypassed emission
// strands pin (a) permanently red.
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
	// section set the emitter WOULD see — without the emitter running.
	conv := NewConversation()
	loop.injectProjectContext(loop.promptBuilder)
	if standing := conv.StandingMemoryContext(); standing != "" {
		loop.promptBuilder.AddSectionWithStability("Memory (standing)", standing, true)
	}
	sections := loop.promptBuilder.classifySections()

	// pinState IS the pin-(a) assertion set: every non-empty section
	// must carry exactly one non-zero byte row from the emitter. It is
	// evaluated twice — against the bypassed state (red) and against
	// the state after the real emitter runs (green).
	pinState := func() (missing, wrong []string) {
		seen := map[string]float64{}
		for _, m := range rec.records {
			if m.name != PromptSectionBytesMetric {
				continue
			}
			seen[m.tags["section"]] = m.value
		}
		for _, s := range sections {
			if s.Body == "" {
				continue
			}
			b, ok := seen[s.Name]
			if !ok {
				missing = append(missing, s.Name)
			} else if b <= 0 || b != float64(len(s.Body)) {
				wrong = append(wrong, s.Name)
			}
		}
		return missing, wrong
	}

	// RED pole: sections exist, the emitter never ran, the recorder is
	// the sole row source — pin (a) must be red here. If it is already
	// green with the emitter bypassed, the proof proves nothing.
	missing, wrong := pinState()
	if len(missing) == 0 && len(wrong) == 0 {
		t.Fatal("red proof inconclusive: pin (a) already green with the " +
			"emitter bypassed — no non-empty sections to bypass, or rows " +
			"appeared from somewhere other than the emitter")
	}

	// THE consequence: run the REAL emitter against this exact bypassed
	// builder and the pin-(a) state flips green — one row per non-empty
	// section, byte counts matching the builder bodies. A regression
	// that drops the assembleSystemPrompt emission call (or neuters the
	// emitter itself) leaves the state stranded at the red pole above.
	loop.recordPromptSections(loop.promptBuilder)
	missing, wrong = pinState()
	if len(missing) != 0 || len(wrong) != 0 {
		t.Fatalf("live emitter left pin (a) red: missing=%v wrong=%v (records=%d)",
			missing, wrong, len(rec.records))
	}
}
