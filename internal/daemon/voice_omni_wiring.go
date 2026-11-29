package daemon

// Daemon wiring for the C-O7 omni router (plan 20261128-voice-omni-leg,
// leaf 04/03; master.md C-O7 + the four 04/01 handoff items). The loop
// side (routeHostedTurn: native/director/auto + fail-open + the ToolCall
// ack) landed with 04/01 in internal/voice/talkloop.go; this file is the
// wiring half:
//
//   - omniLegActive: the per-call leg/admission resolution mirroring
//     resolveOmniLeg exactly (the child selects the hosted leg on the
//     SAME non-empty admitted omni_vendor — the loop flag and the keys
//     line can never disagree).
//   - omniClassifyFor: the auto-router classifier seam over the EXISTING
//     classifier alias lane (schema.go:3012 ClassifierModel; resolved
//     through the same auxiliary-client factory the supervisor chatter
//     uses, alias "classifier"). The loop owns the timeout budget and
//     the fail-open-to-NATIVE enforcement (04/01); this closure only
//     dials. Nil client (no classifier alias resolvable) => nil closure
//     => the loop's documented nil-classifier fail-open (auto behaves
//     as NATIVE, loudly inert — never a stall).
//   - omniToolExecFor: the REAL tool lane behind the loop's ToolCall
//     route (handoff iv): one dispatch through the daemon's existing
//     tool registry with the caller/employee context stamps the text
//     lane's turn ctx carries, result JSON as the tool_response payload.
//   - omniDedupeSink + omniSuppressionRunner: handoff (i), the
//     assistant-row dedupe. Binding.RunTurn appends BOTH its rows
//     (user + assistant, source omni-injected per 04/01) AND the loop
//     appends the same rows through the turn-transcript registry (the
//     gate's T3/T7 contract, frozen). RULING: the loop's registry rows
//     are the C-O9 rows of record; the wiring suppresses the binding's
//     rows for the exact window a director turn is inside RunTurn (the
//     loop's user row precedes the runner; the inject/stale assistant
//     rows follow its return — defect-B ordering and the A8 stale-row
//     contract are preserved by construction). Cascade calls never
//     register the suppressor: byte-identical.
//
// Privacy: no user text and no tool args in any log line here (C4/T9).

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/bhodgens/meept/internal/callerid"
	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/internal/voice"
)

// omniRouterClassifyPrompt is the C-O7 classifier prompt, pinned
// verbatim from the leaf brief. The turn text rides as a suffixed
// "Turn:" line — the verdict question itself never changes.
const omniRouterClassifyPrompt = "does answering this turn require tools, memory, or facts the voice model cannot answer?"

// omniClassifyMaxTokens bounds the classifier reply; the parse reads a
// yes/no verdict, never prose.
const omniClassifyMaxTokens = 8

// omniToolExecTimeout bounds ONE hosted tool-lane execution. A hung tool
// answers an error payload, never a wedged tool_response lane (the
// hosted session's own request budget expires without an answer).
const omniToolExecTimeout = 30 * time.Second

// omniLegActive reports whether THIS call dials the hosted omni leg:
// the exact admission chain resolveOmniLeg runs on the keys path
// (non-empty ref > provider-registry resolution > R4 posture admission
// over the setup turn text). Mirroring it keeps the loop's OmniLeg flag
// and the child's leg selection in lockstep — a posture-skipped call is
// cascade to BOTH sides. Same-package access to the injectable seams
// (omniModelRef / providersConfig / omniLegAdmitted) is deliberate: the
// posture gate exercises the identical predicates.
func (w *VoiceWiring) omniLegActive(vcfg config.VoiceConfig, employeeID, turnText string) bool {
	ref := ""
	if w.omniModelRef != nil {
		ref = w.omniModelRef("", employeeID)
	} else {
		ref = voice.OmniModelRef(vcfg, employeeID)
	}
	if ref == "" {
		return false
	}
	providers := w.providersConfig()
	if providers == nil {
		return false
	}
	mc := llm.ResolveModelRef(ref, providers)
	if mc == nil {
		return false
	}
	return w.omniLegAdmitted(mc, turnText)
}

// omniClassifyFor builds the auto-router classifier closure over the
// daemon's existing classifier alias lane (schema.go:3012). Nil client
// (no resolvable classifier alias) returns nil: the loop's nil-seam
// fail-open applies (auto => NATIVE), the conversation never stalls.
func (w *VoiceWiring) omniClassifyFor() func(prompt string) (bool, error) {
	client := w.omniClassifyClient
	if client == nil {
		return nil
	}
	return func(prompt string) (bool, error) {
		resp, err := client.Chat(context.Background(), []llm.ChatMessage{
			{Role: llm.RoleUser, Content: omniRouterClassifyPrompt + "\n\nTurn: " + prompt},
		}, llm.WithMaxTokens(omniClassifyMaxTokens))
		if err != nil {
			return false, fmt.Errorf("omni router classifier: %w", err)
		}
		if resp == nil {
			return false, fmt.Errorf("omni router classifier: nil response")
		}
		verdict := strings.ToLower(strings.TrimSpace(resp.Content))
		switch {
		case strings.Contains(verdict, "yes"):
			return true, nil
		case strings.Contains(verdict, "no"):
			return false, nil
		default:
			return false, fmt.Errorf("omni router classifier: unparseable verdict")
		}
	}
}

// omniToolExecFor builds the hosted tool lane (handoff iv): one dispatch
// through the daemon's EXISTING tool registry under the SAME context
// stamps the text lane's turn ctx carries (employee attribution +
// caller authz; local legs trusted by construction — the
// bindingTurnRunner precedents). The registry is the daemon template's
// full set: per-employee tool FILTERING is a session-clone concern and
// does not reach this lane v1 — the per-execution enforcement gate
// (G1-G4 BeforeExecute) still brackets every call (recorded as a
// discovered issue, not silently assumed).
func (w *VoiceWiring) omniToolExecFor(inst voice.Instance) func(ctx context.Context, callID, name, argsJSON string) string {
	reg := w.omniTools
	if reg == nil {
		return nil
	}
	return func(_ context.Context, _ string, name, argsJSON string) string {
		cctx, cancel := context.WithTimeout(context.Background(), omniToolExecTimeout)
		defer cancel()
		// Turn-ctx parity with the text lane: the tool sees the calling
		// employee and the caller identity exactly as a loopTurnRunner
		// turn would present them.
		turnCtx := context.WithValue(cctx, employeeIDContextKey{}, inst.EmployeeID)
		caller := inst.Caller
		if inst.Leg == voice.LegLocal {
			caller.Approved = true
			caller.Known = true
		}
		turnCtx = callerid.With(turnCtx, caller)

		tool := reg.Get(name)
		if tool == nil {
			return fmt.Sprintf(`{"error":%q}`, fmt.Sprintf("tool not found: %s", name))
		}
		args := map[string]any{}
		if argsJSON != "" {
			if err := json.Unmarshal([]byte(argsJSON), &args); err != nil {
				return fmt.Sprintf(`{"error":%q}`, fmt.Sprintf("invalid tool arguments: %v", err))
			}
		}
		res, err := tool.Execute(turnCtx, args)
		if err != nil {
			return fmt.Sprintf(`{"error":%q}`, err.Error())
		}
		if res == nil {
			return `{"ok":true}`
		}
		b, err := json.Marshal(res)
		if err != nil {
			return `{"ok":true}`
		}
		return string(b)
	}
}

// ---- handoff (i): the assistant-row dedupe seam ----

// suppressBindingRows arms the per-call suppression window (the wiring's
// director dispatch is inside Binding.RunTurn). Depth-counted so a
// defensive double-arm can never early-release. Nil-map-safe (hand-built
// test wirings never took the WireVoice init).
func (w *VoiceWiring) suppressBindingRows(ccid string) {
	w.omniDedupeMu.Lock()
	defer w.omniDedupeMu.Unlock()
	if w.omniBindingSuppress == nil {
		w.omniBindingSuppress = make(map[string]int)
	}
	w.omniBindingSuppress[ccid]++
}

// releaseBindingRows closes one suppression window; the row lands
// through the sink again once the count returns to zero.
func (w *VoiceWiring) releaseBindingRows(ccid string) {
	w.omniDedupeMu.Lock()
	defer w.omniDedupeMu.Unlock()
	if n := w.omniBindingSuppress[ccid]; n <= 1 {
		delete(w.omniBindingSuppress, ccid)
	} else {
		w.omniBindingSuppress[ccid] = n - 1
	}
}

// bindingRowsSuppressed reports whether the call is inside a director
// dispatch's RunTurn window.
func (w *VoiceWiring) bindingRowsSuppressed(ccid string) bool {
	w.omniDedupeMu.Lock()
	defer w.omniDedupeMu.Unlock()
	return w.omniBindingSuppress[ccid] > 0
}

// dropOmniDedupe clears the call's suppression state at release (the
// registry sink itself is unregistered by Binding.OnCallEnd).
func (w *VoiceWiring) dropOmniDedupe(ccid string) {
	w.omniDedupeMu.Lock()
	defer w.omniDedupeMu.Unlock()
	delete(w.omniBindingSuppress, ccid)
}

// omniDedupeSink wraps the call's registered turn-transcript sink on
// omni legs: rows appended while the director dispatch is inside
// Binding.RunTurn are SUPPRESSED (the binding's user + assistant rows —
// the loop's registry rows own the C-O9 record on omni legs); every
// other row (scripted spoken lines, the loop's dispatch/inject/stale
// rows, NATIVE user rows) passes through untouched.
type omniDedupeSink struct {
	real voice.TurnTranscriptSink
	w    *VoiceWiring
}

// AppendTranscript implements voice.TurnTranscriptSink.
func (s omniDedupeSink) AppendTranscript(ctx context.Context, callID string, line voice.TranscriptLine) error {
	if s.w.bindingRowsSuppressed(callID) {
		return nil
	}
	return s.real.AppendTranscript(ctx, callID, line)
}

// omniSuppressionRunner wraps the cascade turn runner on omni legs: it
// arms the binding-row suppression window around exactly the RunTurn
// call. The runner semantics (gates, ctx stamps, binding.RunTurn) are
// the inner value's, unchanged (R2: loopTurnRunner.Run untouched).
type omniSuppressionRunner struct {
	inner voice.TurnRunner
	w     *VoiceWiring
	ccid  string
}

// Run implements voice.TurnRunner.
func (r omniSuppressionRunner) Run(ctx context.Context, sess voice.SessionHandle, prompt string) (string, error) {
	r.w.suppressBindingRows(r.ccid)
	defer r.w.releaseBindingRows(r.ccid)
	return r.inner.Run(ctx, sess, prompt)
}
