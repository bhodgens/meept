package daemon

// Inbound answer hold (plan 20261130-voice-opening-prewarm, leaf 08; Contract
// CP8). The manager answers an inbound call the instant call.initiated lands;
// with voice.inbound.answer_hold_ms > 0 a deployment may instead hold the
// answer for a bounded window while the pickup clip (tier 1) becomes ready,
// then answer. The hold is FAIL-OPEN: every refusal path runs before it, and
// any error, cancel, or hangup answers or skips at once.
//
// Tier 1 (A7) is the EXISTING voice.greeting line rendered with class
// persistent: no new pickup key. Tier 2 (personalized_greeting) is
// best-effort — it fires a keyed prewarm and never extends the hold; a miss
// is dropped silently.

import (
	"context"
	"strings"
	"time"

	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/internal/voice"
	"github.com/bhodgens/meept/internal/voice/clipstore"
	"github.com/bhodgens/meept/internal/voice/opening"
	"github.com/bhodgens/meept/internal/voice/telnyx"
)

// answerHold is the CP8 readiness hook installed on the manager via
// SetAnswerHoldHook. It returns the delay to apply BEFORE AnswerCall:
//
//	0          -> answer now (hold off / pickup ready / no greeting / error)
//	the budget -> tier 1 (the persistent pickup line) is not cached yet
//
// Rules evaluated in CP8 order. The no-StreamURL refusal has already run in
// the manager before the hook is consulted, so it can never be delayed here.
// Side effect: fire the tier-1 prewarm (persistent) when it is missing and,
// when personalized, the tier-2 prewarm (keyed). Both are fire-and-forget.
func (w *VoiceWiring) answerHold(_ context.Context, _ telnyx.CallEvent) time.Duration {
	if w == nil {
		return 0
	}
	vcfg := w.currentVoiceCfg()
	budgetMs := vcfg.Inbound.AnswerHoldMs
	if budgetMs <= 0 {
		w.inboundHoldLog(0, "off")
		return 0
	}
	// Inbound calls are owned by the configured default phone employee (the
	// spawn closure Acquires the registry slot under exactly this id).
	employee := vcfg.DefaultEmployee
	if employee == "" {
		w.inboundHoldLog(0, "off")
		return 0
	}
	greeting := strings.TrimSpace(vcfg.GreetingLine)
	if greeting == "" {
		// No pickup line: nothing to wait for.
		w.inboundHoldLog(0, "ready")
		return 0
	}
	id := ResolveTTSIdentity(vcfg, employee, voice.LegPhone, w.ttsRefHash(vcfg))
	if !id.Complete() {
		// No clip identity: the pickup cannot come from the store, so a hold
		// would buy nothing.
		w.inboundHoldLog(0, "off")
		return 0
	}
	budget := time.Duration(budgetMs) * time.Millisecond
	key := clipstore.ClipKey(greeting, id.Vendor, id.Model, id.Voice, id.RefHash)
	if w.prewarmHas(key) {
		// Tier 1 is cached: answer now. Still fire tier 2 — it plays as line
		// 2 only if its clip is ready at answer time, and never delays us.
		w.fireTierTwo(vcfg, employee)
		w.inboundHoldLog(0, "ready")
		return 0
	}
	// Tier 1 missing: render the pickup as persistent and hold for the budget.
	w.PrewarmAsync(context.Background(), PrewarmRequest{
		EmployeeID: employee,
		Lines:      []string{greeting},
		Class:      clipstore.ClassPersistent,
	})
	w.fireTierTwo(vcfg, employee)
	w.inboundHoldLog(budgetMs, "budget")
	return budget
}

// fireTierTwo fires the best-effort personalized prewarm when
// personalized_greeting is on and at least one template carries the "{name}"
// slot. Class keyed: the clip is LRU-bounded, not immortal. A miss at answer
// time is dropped silently — no retry, no hold extension.
func (w *VoiceWiring) fireTierTwo(vcfg config.VoiceConfig, employee string) {
	if !vcfg.Inbound.Personalized || len(vcfg.Inbound.KnownLines) == 0 {
		return
	}
	lines := make([]string, 0, len(vcfg.Inbound.KnownLines))
	for _, l := range vcfg.Inbound.KnownLines {
		if strings.Contains(l, "{name}") {
			lines = append(lines, l)
		}
	}
	if len(lines) == 0 {
		return
	}
	w.PrewarmAsync(context.Background(), PrewarmRequest{
		EmployeeID: employee,
		Lines:      lines,
		Class:      clipstore.ClassKeyed,
	})
}

// inboundHoldLog emits the CP9 telemetry names: ms count + reason
// (off|ready|budget), never caller text.
func (w *VoiceWiring) inboundHoldLog(ms int, reason string) {
	if w == nil || w.logger == nil {
		return
	}
	w.logger.Info("voice inbound hold", "ms", ms, "reason", reason)
}

// openingEnabledFor combines the resolved voice.opening.enabled with the
// employee's row tri-state (CP2): a row true/false overrides, nil inherits
// the global flag. Row tri-state false is a hard per-employee off.
func openingEnabledFor(vcfg config.VoiceConfig, employeeID string) bool {
	for i := range vcfg.EmployeeLeg {
		row := &vcfg.EmployeeLeg[i]
		if row.Employee != employeeID {
			continue
		}
		if row.Opening != nil {
			return *row.Opening
		}
		break
	}
	return vcfg.Opening.Enabled
}

// openingLanesForCall is the CP3/A10 wiring gate: the PURE
// voice.VoiceOpeningLanes pools combined with the resolved enabled flag. A
// disabled lane (global off, or a row tri-state false) yields nil so the talk
// loop stays byte-identically legacy.
func openingLanesForCall(cfg *config.Config, employeeID string) map[string][]string {
	if cfg == nil {
		return nil
	}
	if !openingEnabledFor(cfg.Voice, employeeID) {
		return nil
	}
	return voice.VoiceOpeningLanes(cfg, employeeID)
}

// classifyAnswerForCall is the CP3/CP4 seam: voice.Classify when the opening
// lane is enabled for this employee, else nil (legacy loop, no branch).
func classifyAnswerForCall(cfg *config.Config, employeeID string) func(string) string {
	if cfg == nil || !openingEnabledFor(cfg.Voice, employeeID) {
		return nil
	}
	return voice.Classify
}

// openingChatterComposer adapts the existing employee chatter to the CP5
// composer LAZILY: the chatter is resolved at prewarm time (never at boot),
// so a loop/chatter created after WireVoice is still picked up, and a nil
// getter/chatter leaves compose simply off (nil, nil) rather than failing the
// dial. This wires voice.opening.generate without a new config key.
type openingChatterComposer struct {
	get func() llm.Chatter
}

// Compose implements opening.Composer.
func (c *openingChatterComposer) Compose(ctx context.Context, in opening.Input) ([]string, error) {
	if c == nil || c.get == nil {
		return nil, nil
	}
	chatter := c.get()
	if chatter == nil {
		return nil, nil
	}
	return (&opening.LLMComposer{Chatter: chatter}).Compose(ctx, in)
}
