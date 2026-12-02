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
	"log/slog"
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
// when personalized, the tier-2 prewarm (keyed) — the latter after the
// caller name resolves (leaf 08b), on its own goroutine so the answer never
// waits on the contact store. Both are fire-and-forget.
func (w *VoiceWiring) answerHold(_ context.Context, ev telnyx.CallEvent) time.Duration {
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
	id := ResolveTTSIdentity(vcfg, employee, voice.LegPhone, w.ttsRefHash(vcfg))
	if !id.Complete() {
		// No clip identity: the pickup cannot come from the store, so a hold
		// would buy nothing.
		w.inboundHoldLog(0, "off")
		return 0
	}
	greeting := strings.TrimSpace(vcfg.GreetingLine)
	if greeting == "" {
		// No pickup line to wait for — but the OPENING lane still renders
		// before the answer (CP7 fire point: PrewarmAsync on call.initiated
		// whenever answer_hold_ms > 0).
		w.fireOpeningPrewarm(employee)
		w.fireTierTwoAsync(vcfg, employee, ev)
		w.inboundHoldLog(0, "ready")
		return 0
	}
	budget := time.Duration(budgetMs) * time.Millisecond
	key := clipstore.ClipKey(greeting, id.Vendor, id.Model, id.Voice, id.RefHash)
	if w.prewarmHas(key) {
		// Tier 1 present: answer now. Still fire tier 2 — it plays as line
		// 2 only if its clip is ready at answer time, and never delays us.
		// The opening-pool render fires unconditionally: tier 1 is the
		// PERSISTENT pickup clip, so it is warm after the first call, and
		// gating the whole CP7 fire point on it would leave CP3's branch
		// pools never pre-rendered on inbound calls.
		w.fireOpeningPrewarm(employee)
		w.fireTierTwoAsync(vcfg, employee, ev)
		w.inboundHoldLog(0, "ready")
		return 0
	}
	// Tier 1 missing: render the pickup as persistent and hold for the budget.
	w.PrewarmAsync(w.prewarmLifetimeCtx(), PrewarmRequest{
		EmployeeID: employee,
		Leg:        voice.LegPhone, // inbound calls are phone-leg calls
		Lines:      []string{greeting},
		Class:      clipstore.ClassPersistent,
	})
	w.fireTierTwoAsync(vcfg, employee, ev)
	w.inboundHoldLog(budgetMs, "budget")
	return budget
}

// fireOpeningPrewarm fires the CP7 inbound prewarm fire point for the
// configured OPENING lane (voice.opening.lines + branches, or a compose when
// generate is on). No Lines: the request renders exactly what the config
// authored, so the pool CP3 later says comes from the store. Fire-and-forget
// and nil-safe; a disabled lane renders nothing (PrewarmAsync gates it).
func (w *VoiceWiring) fireOpeningPrewarm(employee string) {
	if w == nil || employee == "" {
		return
	}
	w.PrewarmAsync(w.prewarmLifetimeCtx(), PrewarmRequest{EmployeeID: employee, Leg: voice.LegPhone})
}

// fireTierTwoAsync fires the best-effort personalized prewarm when
// personalized_greeting is on. The CALLER NAME is resolved here, on its own
// goroutine, BEFORE any tier-2 prewarm is queued: the template's {name} slot
// must be substituted before the render, and the answer path must never wait
// on the contact store (leaf 08b; the hold is for audio, not for sqlite).
// No name = tier 2 is skipped entirely: prewarming a generic line under a
// named-template key would be a permanent miss and a privacy-shaped lie.
// Class keyed: the clip is LRU-bounded, not immortal. A miss at answer time
// is dropped silently — no retry, no hold extension.
func (w *VoiceWiring) fireTierTwoAsync(vcfg config.VoiceConfig, employee string, ev telnyx.CallEvent) {
	if w == nil || !vcfg.Inbound.Personalized || len(tierTwoTemplateNames(vcfg)) == 0 {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), callerResolveBudget)
		defer cancel()
		name := w.inboundCallerName(ctx, ev.From, ev.CallControlID)
		if name == "" {
			return
		}
		lines := tierTwoLines(vcfg, name)
		if len(lines) == 0 {
			return
		}
		w.PrewarmAsync(w.prewarmLifetimeCtx(), PrewarmRequest{
			EmployeeID: employee,
			Leg:        voice.LegPhone, // inbound calls are phone-leg calls
			Lines:      lines,
			Class:      clipstore.ClassKeyed,
		})
	}()
}

// inboundCallerName resolves the inbound caller's contact name through the
// SAME fail-soft seam the answer site uses (contact store behind the
// caller-resolver slot, keyed on the Telnyx from number). "" on a nil slot,
// an unknown number, any error, or an expiring budget: identity resolution
// never gates a greeting either.
func (w *VoiceWiring) inboundCallerName(ctx context.Context, e164, ccid string) string {
	if w == nil || w.caller == nil || strings.TrimSpace(e164) == "" {
		return ""
	}
	logger := w.logger
	if logger == nil {
		logger = slog.Default()
	}
	info := voice.ResolveCallerOrFailSoft(ctx, w.caller.get(), e164, logger.With("ccid", ccid))
	return strings.TrimSpace(info.Name)
}

// tierTwoTemplateNames returns the known-caller templates that carry the
// "{name}" slot, in config order. Empty = no personalized line is possible.
func tierTwoTemplateNames(vcfg config.VoiceConfig) []string {
	if !vcfg.Inbound.Personalized {
		return nil
	}
	out := make([]string, 0, len(vcfg.Inbound.KnownLines))
	for _, l := range vcfg.Inbound.KnownLines {
		if strings.Contains(l, "{name}") {
			out = append(out, l)
		}
	}
	return out
}

// tierTwoLines substitutes name into every named template and normalizes
// each line EXACTLY ONCE. These are the same bytes the prewarm renders and
// the talk loop later says, so the ClipKey (which hashes text verbatim)
// cannot drift into a permanent miss.
func tierTwoLines(vcfg config.VoiceConfig, name string) []string {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil
	}
	out := make([]string, 0, len(vcfg.Inbound.KnownLines))
	seen := make(map[string]bool, len(vcfg.Inbound.KnownLines))
	for _, tpl := range tierTwoTemplateNames(vcfg) {
		line := opening.NormalizeLine(strings.ReplaceAll(tpl, "{name}", name))
		if line == "" || seen[line] {
			continue
		}
		seen[line] = true
		out = append(out, line)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// inboundPostGreetingLine is the CP8 tier-2 SETUP decision (leaf 08b): the
// line the talk loop speaks right after the greeting. It is returned ONLY
// when the call is inbound, personalized_greeting is on (with the hold that
// makes prewarm reachable at all), a caller name resolved, and the line's
// clip is ALREADY in the store. Every other case returns "": the talk loop
// then plays exactly the pre-08b shape.
func (w *VoiceWiring) inboundPostGreetingLine(vcfg config.VoiceConfig, employee, callerName string, outbound bool) string {
	if w == nil || outbound {
		return ""
	}
	if !vcfg.Inbound.Personalized || vcfg.Inbound.AnswerHoldMs <= 0 {
		return ""
	}
	if strings.TrimSpace(callerName) == "" {
		return ""
	}
	id := ResolveTTSIdentity(vcfg, employee, voice.LegPhone, w.ttsRefHash(vcfg))
	if !id.Complete() {
		return ""
	}
	for _, line := range tierTwoLines(vcfg, callerName) {
		if w.prewarmHas(clipstore.ClipKey(line, id.Vendor, id.Model, id.Voice, id.RefHash)) {
			return line
		}
	}
	return ""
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
