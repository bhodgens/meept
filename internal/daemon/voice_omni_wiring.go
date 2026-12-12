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
//
// TRANSCRIPT ROWS (H15, bughunt 2026-11-30): ONE writer per row per
// turn. The binding's RunTurn rows are the transcript home per the
// AGENTS.md contract ("Run turn rows are their transcript home, so an
// answer is never double-rowed"): Binding.RunTurn appends the user row
// before the LLM step and the assistant row after it (source stamped
// per call via RegisterRunTurnSource - omni-injected on omni legs,
// cascade on cascade legs). The former omniDedupeSink +
// omniSuppressionRunner suppression machinery was retired by 624d9d372
// with nothing replacing it, and the loop-side duplicate row appends
// (the dispatch-time user row + the per-sentence assistant rows in
// playVerdict's omni branch) were removed in the same fix - the
// NATIVE-router branch keeps its user row (the sole writer: no turn
// runs, so Binding.RunTurn never fires for it). The residual
// omniBindingSuppress/omniDedupeMu/dropOmniDedupe fields were removed in
// a later cleanup: H15 (af48d2ae6) made Binding.RunTurn the sole
// transcript writer on omni legs, so no suppression window is needed.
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
	"github.com/bhodgens/meept/internal/tools"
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

// omniGatedDispatcher is the gated dispatch entry point the hosted tool
// lane must route through: the production *tools.Registry.Execute
// (internal/tools/registry.go:309 — the method the F2 finding called
// "Dispatch", there is no Dispatch symbol). It brackets every call with
// ValidateToolArgs (the server-side Required-schema gate) and the G1-G4
// per-execution enforcement gate (BeforeExecute before the tool body —
// a block returns a typed gate_blocked result and the tool NEVER runs —
// plus AfterExecute for the audit tier), where the raw reg.Get +
// tool.Execute handle calls bypassed all of it.
type omniGatedDispatcher interface {
	Execute(ctx context.Context, name string, args map[string]any) (*tools.ToolResult, error)
}

// omniToolExecFor builds the hosted tool lane (handoff iv): ONE dispatch
// through the daemon's EXISTING tool registry's gated entry point —
// Registry.Execute runs ValidateToolArgs + the G1-G4 BeforeExecute/
// AfterExecute bracket, so a gate block answers the tool_response lane
// with the {"error":...} payload and the tool body never runs. The
// execution context derives from the CALLER's ctx (the talk loop's
// loopCtx — call teardown cancels in-flight execs) under the fixed
// per-exec budget, carrying the SAME context stamps the text lane's turn
// ctx presents (employee attribution + caller authz; local legs trusted
// by construction — the bindingTurnRunner precedents). The registry is
// the daemon template's full set: per-employee tool FILTERING is a
// session-clone concern and does not reach this lane v1 (recorded as a
// discovered issue, not silently assumed). A registry that does not
// implement the gated entry point (a test placeholder, never the
// production *tools.Registry) keeps the legacy ungated Get+Execute
// shape as an explicit compatibility fallback.
func (w *VoiceWiring) omniToolExecFor(inst voice.Instance) func(ctx context.Context, callID, name, argsJSON string) string {
	reg := w.omniTools
	if reg == nil {
		return nil
	}
	disp, gated := reg.(omniGatedDispatcher)
	return func(ctx context.Context, _ string, name, argsJSON string) string {
		if ctx == nil {
			ctx = context.Background()
		}
		// M9: the 30s exec budget rides the CALL ctx, not a detached
		// Background — barge-in/teardown cancels the loop ctx, which must
		// cancel an in-flight tool execution with it.
		cctx, cancel := context.WithTimeout(ctx, omniToolExecTimeout)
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

		args := map[string]any{}
		if argsJSON != "" {
			if err := json.Unmarshal([]byte(argsJSON), &args); err != nil {
				return omniToolErrPayload(fmt.Sprintf("invalid tool arguments: %v", err))
			}
		}

		if gated {
			res, err := disp.Execute(turnCtx, name, args)
			if err != nil {
				// Go errors from the gated entry point are the
				// pre-execution refusals (tool not found); every other
				// failure arrives as a typed error RESULT envelope.
				return omniToolErrPayload(err.Error())
			}
			if res == nil {
				return `{"ok":true}`
			}
			if !res.Success {
				// Gate block (err_code gate_blocked), schema rejection
				// (invalid_args), or a tool failure — the reason text is
				// the payload the hosted model reads.
				msg := res.Error
				if msg == "" {
					msg = "tool execution failed"
				}
				return omniToolErrPayload(msg)
			}
			if res.Result == nil {
				return `{"ok":true}`
			}
			b, err := json.Marshal(res.Result)
			if err != nil {
				return `{"ok":true}`
			}
			return string(b)
		}

		// Legacy compatibility shape for registries without the gated
		// entry point (test placeholders). The production daemon
		// registry is *tools.Registry and always takes the gated path.
		tool := reg.Get(name)
		if tool == nil {
			return omniToolErrPayload(fmt.Sprintf("tool not found: %s", name))
		}
		res, err := tool.Execute(turnCtx, args)
		if err != nil {
			return omniToolErrPayload(err.Error())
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

// omniToolErrPayload renders the lane's stable error shape
// ({"error":"..."}) with JSON-escaping the reason text.
func omniToolErrPayload(reason string) string {
	b, err := json.Marshal(map[string]string{"error": reason})
	if err != nil {
		return `{"error":"tool execution failed"}`
	}
	return string(b)
}
