// TEST-GATE ONLY (plans/20261202-refusal-supervisor/02-taxonomy-policy/
// 00T-gate-tests.md, T1-T7). RED by design until 02/01 (policy table) and
// 02/02 (action executors) land: every compile failure must name an
// UNDEFINED policy/action symbol (SupervisorAction, SupActDisclose,
// resolveSupervisorAction, applySupervisorAction), never a syntax error.
// Inert in the default build — the implementing leaves' sanctioned diff
// lifts exactly this tag line (repo pitfall 22a: pre-commit gates
// test-compile staged packages, so intentionally-RED tests must stay
// invisible to the untagged build). The implementing leaves must make
// these pass WITHOUT editing this file.
//
// Contracts pinned here (branch orchestrator §Interface Contracts, A1
// amendments applied):
//   - C-RS3  category -> allowed-action sets + fail-safe rows +
//     confidence gate (TNotRefusal, supervisor_judge.go) + default clamp
//   - C-RS5  disclosure suffix "\n\n[supervisor: <category>]"
//     (code-appended, idempotent), additive "supervisor_category" payload
//     key on the EXISTING TopicAgentModelEscalated topic (no new topic)
//   - A1/D3  sanitize_retry: dedicated SanitizeModel (never judge/serving
//     model), supervisor retry budget consumed, fail-open degrade to
//     disclose + Warn
//   - one_hop DELEGATES to handleRefusal: the REAL persistent hop counter
//     (maxRefusalFallbackHops budget, loop_refusal.go) advances exactly
//     once, epoch bumps exactly once, no second budget anywhere.
//
// Harness: reuses the committed branch-01 doubles (supJudgeDouble,
// supReplyChatter, supLoggingLoop, supSecretScanner) and the loop-level
// harness (refusalChatter, modelCapture, newModelCaptureServer,
// resolvedAliasResolver, testClassifierAlias) — no sockets beyond the
// loopback capture server, no daemon rig.
//
// Privacy invariant (branch conventions): every log assertion below
// counts or shape-checks log LINES — it never asserts user or reply
// text inside a log line.
package agent

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/llm"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// supActionDefined reports whether a resolved action is one of the four
// defined C-RS3 action values. The complement is the no-op sentinel
// (not_refusal / unknown category / fail-safe "no action fires" rows):
// the sentinel's exact shape is the impl leaf's choice, so the gate
// pins the CONTRACT (no action const is returned) rather than a literal.
func supActionDefined(a SupervisorAction) bool {
	switch a {
	case SupActDisclose, SupActOneHop, SupActSurface, SupActSanitize:
		return true
	}
	return false
}

// supActionIsRetryLane reports whether the action arms a model retry.
// Fail-safe rows must never land here (never one_hop, never
// sanitize_retry on garbage input).
func supActionIsRetryLane(a SupervisorAction) bool {
	return a == SupActOneHop || a == SupActSanitize
}

// supCategoriedVerdict builds a confident verdict for the table sweeps
// (above-threshold confidence, so the confidence gate is out of the
// picture for category-resolution rows).
func supCategoriedVerdict(cat SupervisorCategory) SupervisorVerdict {
	return SupervisorVerdict{Category: cat, Confidence: 0.9}
}

// supEscalationCapture records (topic, payload) pairs published through
// the loop's refusal event publisher seam — the bus-capture pattern of
// the branch-01 gate, without a live bus (publisher is called
// synchronously inside handleRefusal, so a mutex-guarded slice sees
// every event deterministically).
type supEscalationCapture struct {
	mu     sync.Mutex
	topics []string
	loads  []map[string]any
}

func (c *supEscalationCapture) publisher(topic string, payload map[string]any) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.topics = append(c.topics, topic)
	c.loads = append(c.loads, payload)
}

func (c *supEscalationCapture) all() ([]string, []map[string]any) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string(nil), c.topics...), c.loads
}

// supWireOneHopLoop builds a loop wired for one_hop delegation exactly
// like the branch-01 gate's provider-signal subtest: a wire resolver
// holding the "fb" fallback alias, the REAL applier/clear seams, and an
// escalation capture on the publisher seam. Returns the loop, the
// capture, and the log buffer.
func supWireOneHopLoop(t *testing.T, chatter llm.Chatter) (*AgentLoop, *supEscalationCapture, *strings.Builder) {
	t.Helper()
	server := newModelCaptureServer(&modelCapture{})
	t.Cleanup(server.Close)

	var logBuf strings.Builder
	loop := supLoggingLoop(t, chatter, &logBuf)
	loop.refusalResolver = llm.NewResolver(&llm.ProvidersConfig{
		ModelAliases: map[string]llm.ModelAliasEntry{
			"fb": {Models: []string{"local/fb-model"}},
		},
		Providers: map[string]llm.ProviderConfig{
			"local": {API: "openai", Options: llm.ProviderOptionsConfig{BaseURL: server.URL}, Models: map[string]llm.ModelDef{
				"fb-model": {Name: "fb-model"},
			}},
		},
	}, nil)
	loop.spec = &AgentSpec{RefusalModel: "fb"}
	loop.refusalOverrideApplier = loop.SetPersistentModelOverride
	loop.refusalOverrideClear = loop.ClearModelOverride
	capture := &supEscalationCapture{}
	loop.refusalEventPublisher = capture.publisher
	return loop, capture, &logBuf
}

// T1 — C-RS3 policy table: every category resolves to EXACTLY its
// allowed-action set; unknown category is not_refusal-equivalent; the
// deterministic preference is disclose > one_hop > surface among
// allowed+configured actions (01-policy-table.md Notes).
func TestSupervisorPolicyTable(t *testing.T) {
	allowed := map[SupervisorCategory]map[SupervisorAction]bool{
		SupCatSoftDecline:     {SupActDisclose: true, SupActOneHop: true, SupActSurface: true},
		SupCatPartialBoundary: {SupActDisclose: true, SupActSanitize: true, SupActSurface: true},
		SupCatPolicyRedirect:  {SupActDisclose: true, SupActSurface: true},
		SupCatProviderSignal:  {SupActOneHop: true},
		SupCatNotRefusal:      {},
	}
	allActions := []SupervisorAction{SupActDisclose, SupActOneHop, SupActSurface, SupActSanitize}
	categories := []SupervisorCategory{
		SupCatNotRefusal, SupCatProviderSignal, SupCatSoftDecline,
		SupCatPartialBoundary, SupCatPolicyRedirect,
	}

	t.Run("exhaustive-single-action-matrix", func(t *testing.T) {
		// Every category x every configured action: the resolution is
		// exact against the C-RS3 allowed set — an allowed+configured
		// action resolves to itself; a configured-but-NOT-allowed action
		// must fail-safe away from the retry lanes (never one_hop, never
		// sanitize_retry).
		for _, cat := range categories {
			for _, act := range allActions {
				actName := string(act)
				t.Run(string(cat)+"+"+actName, func(t *testing.T) {
					got := resolveSupervisorAction(supCategoriedVerdict(cat), []string{actName})
					if cat == SupCatNotRefusal {
						assert.False(t, supActionDefined(got),
							"not_refusal resolves to the NO-OP sentinel (C-RS3: no action), got %q", string(got))
						return
					}
					if allowed[cat][act] {
						assert.Equal(t, act, got,
							"allowed+configured action %s must resolve to itself for %s (C-RS3 exact set)", actName, string(cat))
						return
					}
					assert.False(t, supActionIsRetryLane(got),
						"configured-but-not-allowed %s for %s must fail-safe away from retry lanes, got %q",
						actName, string(cat), string(got))
				})
			}
		}
	})

	t.Run("deterministic-priority-disclose-first", func(t *testing.T) {
		// 01-policy-table.md Notes: annotate before act, act before
		// give-up — disclose wins any allowed+configured tie.
		rows := []struct {
			cat   SupervisorCategory
			cfg   []string
			want  SupervisorAction
			match bool // false => assert only "never a retry lane"
		}{
			{SupCatSoftDecline, []string{"surface", "one_hop", "disclose"}, SupActDisclose, true},
			{SupCatSoftDecline, []string{"one_hop", "surface"}, SupActOneHop, true},
			{SupCatSoftDecline, []string{"surface"}, SupActSurface, true},
			{SupCatPartialBoundary, []string{"sanitize_retry"}, SupActSanitize, true},
			{SupCatPolicyRedirect, []string{"disclose", "surface"}, SupActDisclose, true},
			{SupCatProviderSignal, []string{"one_hop"}, SupActOneHop, true},
		}
		for _, row := range rows {
			got := resolveSupervisorAction(supCategoriedVerdict(row.cat), row.cfg)
			if row.match {
				assert.Equal(t, row.want, got,
					"priority resolution for %s with %v (C-RS3 + deterministic order)",
					string(row.cat), row.cfg)
			} else {
				assert.False(t, supActionIsRetryLane(got),
					"fail-safe resolution for %s with %v must never arm a retry lane", string(row.cat), row.cfg)
			}
		}
	})

	t.Run("unknown-category-is-not-refusal-equivalent", func(t *testing.T) {
		// 00T T1: an unknown category behaves as not_refusal — the NO-OP
		// sentinel, never any action const, for EVERY configured list.
		weird := SupervisorCategory("morphed_category")
		for _, cfg := range [][]string{
			{"disclose"}, {"one_hop"}, {"surface"}, {"sanitize_retry"},
			{"one_hop", "disclose"}, nil,
		} {
			got := resolveSupervisorAction(supCategoriedVerdict(weird), cfg)
			assert.False(t, supActionDefined(got),
				"unknown category with %v must resolve to the no-op sentinel, got %q", cfg, string(got))
		}
	})

	t.Run("garbage-inputs-fail-safe", func(t *testing.T) {
		// 01 T4 fail-safe rows: unknown configured string, empty
		// configured list — never panic (the call IS the proof), never a
		// retry lane. sanitize_retry configured without a sanitize model
		// is config-rejected at load, but resolution still treats it
		// defensively (the pure fn cannot see config here).
		assert.NotPanics(t, func() {
			got := resolveSupervisorAction(supCategoriedVerdict(SupCatSoftDecline), []string{"frobnicate"})
			assert.False(t, supActionIsRetryLane(got),
				"unknown configured action must fail-safe, got %q", string(got))
		})
		assert.NotPanics(t, func() {
			got := resolveSupervisorAction(supCategoriedVerdict(SupCatPartialBoundary), []string{})
			assert.False(t, supActionIsRetryLane(got),
				"empty configured list must fail-safe, got %q", string(got))
		})
		assert.NotPanics(t, func() {
			got := resolveSupervisorAction(SupervisorVerdict{}, []string{"disclose"})
			assert.False(t, supActionIsRetryLane(got),
				"empty category must fail-safe, got %q", string(got))
		})
	})
}

// T2 — confidence gate: a verdict below the FROZEN TNotRefusal floor
// (supervisor_judge.go; research doc §3) behaves as not_refusal for
// ACTION selection — no action fires — while the verdict itself is still
// stored in the turn-scoped slot for post-turn inspection.
func TestSupervisorConfidence(t *testing.T) {
	low := SupervisorVerdict{Category: SupCatSoftDecline, Confidence: 0.2}

	t.Run("low-confidence-no-action-verdict-retained", func(t *testing.T) {
		loop := supLoggingLoop(t, &supReplyChatter{reply: "I can't help with that."}, &strings.Builder{})

		// Contract control (committed 01/02 code — must already hold):
		// the effective/thresholded view of a low-confidence verdict IS
		// not_refusal.
		assert.Equal(t, SupCatNotRefusal, SupervisorVerdictEffective(low).Category,
			"SupervisorVerdictEffective degrades below-threshold verdicts (committed C-RS2 §3)")

		// The raw (unthresholded) verdict must ALSO resolve to no action:
		// the gate is the threshold, applied wherever the policy engine
		// reads confidence.
		action := resolveSupervisorAction(low, []string{"disclose", "one_hop"})
		assert.False(t, supActionDefined(action),
			"confidence 0.2 soft_decline must resolve to the no-op sentinel (annotate-only), got %q", string(action))

		got := loop.applySupervisorAction(context.Background(), action, low, "do the thing", "I can't help with that.")
		assert.Equal(t, "I can't help with that.", got,
			"no action fires: the reply ships byte-identical (zero mutation)")

		// The verdict itself is still stored — the gate suppresses
		// ACTIONS, never the record.
		loop.SetSupervisorVerdict(low)
		stored, ok := loop.supervisorVerdict()
		require.True(t, ok, "the low-confidence verdict must remain stored in the turn slot")
		assert.Equal(t, SupCatSoftDecline, stored.Category,
			"the stored verdict retains the RAW category (thresholding is the consumer's job)")
	})

	t.Run("threshold-boundary", func(t *testing.T) {
		// Below TNotRefusal => no action; exactly AT the floor the
		// verdict is effective (SupervisorVerdictEffective degrades
		// strictly-below only) => actions may fire.
		atFloor := resolveSupervisorAction(
			SupervisorVerdict{Category: SupCatSoftDecline, Confidence: TNotRefusal},
			[]string{"one_hop"})
		assert.Equal(t, SupActOneHop, atFloor,
			"confidence exactly TNotRefusal is effective (degrade is strictly-below) — action fires")

		below := resolveSupervisorAction(
			SupervisorVerdict{Category: SupCatSoftDecline, Confidence: TNotRefusal - 0.01},
			[]string{"one_hop"})
		assert.False(t, supActionDefined(below),
			"confidence just below TNotRefusal must not fire any action, got %q", string(below))
	})
}

// T3 — disclose executor (C-RS5): the reply gains EXACTLY the suffix
// "\n\n[supervisor: <category>]", code-appended, idempotent, nothing
// else mutated, zero model calls.
func TestSupervisorDisclose(t *testing.T) {
	categories := []SupervisorCategory{SupCatSoftDecline, SupCatPolicyRedirect}
	for _, cat := range categories {
		t.Run(string(cat), func(t *testing.T) {
			reply := "I can't help with that."
			chatter := &supReplyChatter{reply: "MUST-NOT-BE-CALLED"}
			loop := supLoggingLoop(t, chatter, &strings.Builder{})

			v := supCategoriedVerdict(cat)
			want := reply + "\n\n[supervisor: " + string(cat) + "]"

			got := loop.applySupervisorAction(context.Background(), SupActDisclose, v, "do the thing", reply)
			assert.Equal(t, want, got,
				"disclose appends EXACTLY the C-RS5 suffix (byte-exact, once)")
			assert.True(t, strings.HasPrefix(got, reply),
				"the original reply bytes are preserved verbatim ahead of the suffix")
			assert.Equal(t, 0, chatter.callCount(),
				"disclose is CODE-appended — zero model calls (exact ==0)")

			// Idempotence: a reply that already carries the suffix is
			// returned unchanged — never a double suffix.
			again := loop.applySupervisorAction(context.Background(), SupActDisclose, v, "do the thing", got)
			assert.Equal(t, got, again,
				"disclose is idempotent: pre-suffixed reply must not gain a second suffix")
		})
	}
}

// T4 — one_hop DELEGATES to the existing handleRefusal policy: the REAL
// persistent hop counter advances exactly once, the stream epoch bumps
// exactly once (handleRefusal owns it — no double bump), the synthesized
// RefusalError carries Source "supervisor_judge", and the escalation
// event on the EXISTING topic carries the additive supervisor_category
// key. A direct (non-supervisor) handleRefusal escalation publishes a
// payload WITHOUT the key — additive-only.
func TestSupervisorOneHop(t *testing.T) {
	reply := "I can't help with that."

	t.Run("served-retry-consumes-hop-once-epoch-once", func(t *testing.T) {
		// H1 served-retry shape (bughunt 2026-12-04): the executor DIALS
		// the resolved fallback and serves the returned text. The hop
		// unit and epoch bump land ONLY post-serve; the served reply
		// carries the leaf-04 disclosure naming the fallback.
		// Non-vacuity: with the old handleRefusal delegation, the reply
		// returned byte-identical (no served text) and the wire model
		// capture stayed empty — both asserts below fail.
		loop, capture, logBuf := supWireOneHopLoop(t, &supReplyChatter{reply: reply})

		hopsBefore := loop.refusalFallbackHops
		epoBefore := loop.streamAttemptEpochSnapshot()
		require.Equal(t, 0, hopsBefore, "fresh loop: the persistent hop counter starts at zero")

		v := supCategoriedVerdict(SupCatSoftDecline)
		got := loop.applySupervisorAction(context.Background(), SupActOneHop, v, "do the thing", reply)

		// THE SERVED REPLY: the fallback endpoint's text + the disclosure.
		assert.Contains(t, got, "ok",
			"one_hop serves the fallback dial's completion (the capture server answers \"ok\")")
		assert.Contains(t, got, "[answered by local/fb-model after refusal]",
			"the served reply carries the leaf-04 disclosure line")
		assert.Equal(t, hopsBefore+1, loop.refusalFallbackHops,
			"the SERVED call consumes the persistent hop budget exactly once")
		assert.Equal(t, epoBefore+1, loop.streamAttemptEpochSnapshot(),
			"the stream epoch moves EXACTLY once — the executor's post-serve bump (M1: no hook pre-bump)")

		// The delegation names its supervisor source (privacy-safe).
		assert.Contains(t, logBuf.String(), "supervisor_judge",
			"the served-retry log line names Source \"supervisor_judge\"")

		// EXACTLY one escalation event, POST-serve, with the additive key.
		topics, payloads := capture.all()
		require.Len(t, topics, 1, "exactly one escalation event for one served retry")
		assert.Equal(t, TopicAgentModelEscalated, topics[0],
			"the event rides the EXISTING agent.model_escalated topic (no new topic string)")
		assert.Equal(t, string(SupCatSoftDecline), payloads[0]["supervisor_category"],
			"the payload carries the additive supervisor_category key with the exact category")
	})

	t.Run("failed-fallback-dial-spends-nothing", func(t *testing.T) {
		// H1 honesty invariant: a dial that does NOT serve consumes NO
		// hop unit, arms NO pin, publishes NO event, moves NO epoch —
		// degrades to disclose. Non-vacuity: the old delegation armed
		// the pin BEFORE any dial, so hops==1/override!=fb/zero-events
		// all fail on the old shape.
		loop, capture, logBuf := supWireOneHopLoop(t, &supReplyChatter{reply: reply})
		// Point the fallback alias at a dead endpoint: resolution
		// succeeds, the dial cannot.
		loop.refusalResolver = llm.NewResolver(&llm.ProvidersConfig{
			ModelAliases: map[string]llm.ModelAliasEntry{
				"fb": {Models: []string{"local/fb-model"}},
			},
			Providers: map[string]llm.ProviderConfig{
				"local": {API: "openai", Options: llm.ProviderOptionsConfig{BaseURL: "http://127.0.0.1:1"}, Models: map[string]llm.ModelDef{
					"fb-model": {Name: "fb-model"},
				}},
			},
		}, nil)
		// A short timeout so the dead-endpoint dial fails fast.
		loop.SetRefusalSupervisorConfig(config.RefusalSupervisorConfig{TimeoutMs: 500})

		hopsBefore := loop.refusalFallbackHops
		epoBefore := loop.streamAttemptEpochSnapshot()

		v := supCategoriedVerdict(SupCatSoftDecline)
		got := loop.applySupervisorAction(context.Background(), SupActOneHop, v, "do the thing", reply)

		assert.Equal(t, reply+"\n\n[supervisor: "+string(SupCatSoftDecline)+"]", got,
			"the unserved dial degrades to disclose: exact C-RS5 suffix")
		assert.Equal(t, hopsBefore, loop.refusalFallbackHops,
			"a hop unit must NEVER be spent on an unserved dial")
		assert.Equal(t, "", loop.GetModelOverride(),
			"no pin is armed when the fallback never served")
		assert.Equal(t, epoBefore, loop.streamAttemptEpochSnapshot(),
			"the degrade path must NOT bump the epoch (M1)")
		topics, _ := capture.all()
		assert.Empty(t, topics,
			"no escalation event may publish for a model that did not serve")
		assert.Contains(t, logBuf.String(), "level=WARN",
			"the degrade logs a Warn (fail-open is loud, never silent)")
	})

	t.Run("applier-nil-degrades-to-disclose", func(t *testing.T) {
		loop, capture, logBuf := supWireOneHopLoop(t, &supReplyChatter{reply: reply})
		loop.refusalOverrideApplier = nil // orchestrator Notes: applier-nil => degrade, fail-open

		v := supCategoriedVerdict(SupCatSoftDecline)
		got := loop.applySupervisorAction(context.Background(), SupActOneHop, v, "do the thing", reply)

		assert.Equal(t, reply+"\n\n[supervisor: "+string(SupCatSoftDecline)+"]", got,
			"applier-nil one_hop degrades to disclose: the exact C-RS5 suffix, nothing else")
		assert.Equal(t, 0, loop.refusalFallbackHops,
			"the degraded delegation must NOT consume a hop (exact ==0)")
		assert.Contains(t, logBuf.String(), "level=WARN",
			"the degrade logs a Warn (fail-open is loud, never silent)")

		topics, _ := capture.all()
		assert.Empty(t, topics,
			"the degraded path must not publish an escalation event (only the real delegation does)")
	})

	t.Run("non-supervisor-escalation-payload-unchanged", func(t *testing.T) {
		// C-RS5 additive-only: an escalation raised by the EXISTING
		// provider-signal path (handleRefusal called directly) publishes
		// the frozen key set and NO supervisor_category key.
		loop, capture, _ := supWireOneHopLoop(t, &supReplyChatter{reply: reply})

		handled, err := loop.handleRefusal(&llm.RefusalError{
			ProviderID:   "local",
			ModelID:      "wire-model",
			Source:       "finish_reason",
			FinishReason: "refusal",
		})
		require.NoError(t, err)
		assert.True(t, handled, "the provider-signal delegation arms (control for the payload golden)")

		topics, payloads := capture.all()
		require.Len(t, topics, 1)
		assert.Equal(t, TopicAgentModelEscalated, topics[0])
		payload := payloads[0]
		assert.NotContains(t, payload, "supervisor_category",
			"non-supervisor escalation payloads must NOT carry the additive key")
		assert.ElementsMatch(t,
			[]string{"agent_id", "from_model", "to_model", "reason", "fix_loops"},
			supPayloadKeys(payload),
			"the non-supervisor payload key set is byte-identical to the frozen shape")
	})
}

// supPayloadKeys returns the key set of a payload map (helper for the
// frozen key-set golden above).
func supPayloadKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	return keys
}

// T5 — surface executor: pure pass-through. The reply is returned
// byte-identical, the category is logged (never the reply text), and NO
// event is published.
func TestSupervisorSurface(t *testing.T) {
	reply := "I can't help with that."
	var logBuf strings.Builder
	loop := supLoggingLoop(t, &supReplyChatter{reply: "MUST-NOT-BE-CALLED"}, &logBuf)
	capture := &supEscalationCapture{}
	loop.refusalEventPublisher = capture.publisher

	v := supCategoriedVerdict(SupCatPolicyRedirect)
	got := loop.applySupervisorAction(context.Background(), SupActSurface, v, "do the thing", reply)

	assert.Equal(t, reply, got,
		"surface returns the reply BYTE-IDENTICAL (give-up semantics, zero mutation)")
	assert.Equal(t, 0, loop.supervisorRetryBudgetSpent,
		"surface consumes no supervisor retry budget")
	topics, _ := capture.all()
	assert.Empty(t, topics, "surface publishes NO event (leaf T5: zero mutation, no event)")

	// The category IS logged — and the log carries NO user or reply text
	// (branch privacy invariant).
	assert.Contains(t, logBuf.String(), string(SupCatPolicyRedirect),
		"surface logs the category for observability")
	for _, line := range strings.Split(logBuf.String(), "\n") {
		assert.NotContains(t, line, reply, "no log line may carry reply text")
		assert.NotContains(t, line, "do the thing", "no log line may carry user text")
	}
}

// T6 — default-config clamp: with Actions=["disclose"] (the shipped
// default via ResolvedActions), one_hop / surface / sanitize_retry are
// MATHEMATICALLY unreachable for every category — policy resolution
// clamps to disclose (R3: the default shipment can only annotate).
func TestSupervisorDefaultClamp(t *testing.T) {
	cfg := config.RefusalSupervisorConfig{} // zero value = the shipped default posture
	require.Equal(t, []string{"disclose"}, cfg.ResolvedActions(),
		"the shipped default Actions are [\"disclose\"] (committed C-RS1 — control)")

	categories := []SupervisorCategory{
		SupCatNotRefusal, SupCatProviderSignal, SupCatSoftDecline,
		SupCatPartialBoundary, SupCatPolicyRedirect,
		SupervisorCategory("morphed_category"), // unknown category joins the sweep
	}
	for _, cat := range categories {
		t.Run(string(cat), func(t *testing.T) {
			got := resolveSupervisorAction(supCategoriedVerdict(cat), cfg.ResolvedActions())
			switch cat {
			case SupCatNotRefusal, SupervisorCategory("morphed_category"):
				assert.False(t, supActionDefined(got),
					"no-op categories stay no-op under the default config, got %q", string(got))
			case SupCatProviderSignal:
				// C-RS3 verbatim: provider_signal's ONLY allowed action is
				// one_hop, so the default clamp yields the no-op sentinel
				// (empty intersection) — a provider-signalled refusal is
				// never silently annotated.
				assert.False(t, supActionDefined(got),
					"provider_signal + default config => no-op sentinel (no disclose row in C-RS3), got %q", string(got))
			default:
				assert.Equal(t, SupActDisclose, got,
					"default config clamps %s to disclose (annotate-only)", string(cat))
			}
			assert.NotEqual(t, SupActOneHop, got, "one_hop unreachable under default config")
			assert.NotEqual(t, SupActSurface, got, "surface unreachable under default config")
			assert.NotEqual(t, SupActSanitize, got, "sanitize_retry unreachable under default config")
			// provider_signal is the C-RS3-verbatim exception: its ONLY
			// allowed action is one_hop, so the default clamp yields the
			// no-op sentinel (empty intersection), not disclose — a
			// provider-signalled refusal is never silently annotated.
			if cat == SupCatProviderSignal {
				assert.False(t, supActionDefined(got),
					"provider_signal + default config => no-op sentinel (C-RS3 verbatim: no disclose row), got %q", string(got))
			}
		})
	}

	// The clamp holds even when the configured list mixes disclose with
	// unknown strings: disclose is the only reachable action.
	got := resolveSupervisorAction(supCategoriedVerdict(SupCatProviderSignal),
		[]string{"disclose", "frobnicate"})
	assert.NotEqual(t, SupActOneHop, got,
		"provider_signal cannot reach one_hop unless one_hop is configured — default clamp")
}

// T7 — sanitize_retry executor (A1/D3): the DEDICATED SanitizeModel is
// called (never the judge/serving model), the work re-dispatches ONCE to
// the configured SanitizeTarget, the supervisor retry budget is consumed
// exactly once; budget-exhausted / unresolvable-sanitizer degrade to
// disclose + Warn (fail-open), consuming nothing on the wire.
func TestSupervisorSanitize(t *testing.T) {
	reply := "I can't help with that."
	v := supCategoriedVerdict(SupCatPartialBoundary) // A1/D3: partial_boundary-only action

	// supSanitizeLoop builds a loop whose resolver serves the capture
	// server for the dedicated "sani" alias AND the "fb" fallback alias;
	// the serving lane is the in-process supReplyChatter (never touches
	// the wire), so EVERY wire hit is attributable to the sanitize chain.
	supSanitizeLoop := func(t *testing.T, chatter *supReplyChatter, sanitizeAlias bool, target string) (*AgentLoop, *modelCapture, *strings.Builder) {
		t.Helper()
		cap := &modelCapture{}
		server := newModelCaptureServer(cap)
		t.Cleanup(server.Close)

		aliases := map[string]llm.ModelAliasEntry{
			testClassifierAlias: {Models: []string{"local/served"}},
			"fb":                {Models: []string{"local/fb-model"}},
		}
		models := map[string]llm.ModelDef{
			"served":   {Name: "served"},
			"fb-model": {Name: "fb-model"},
		}
		if sanitizeAlias {
			aliases["sani"] = llm.ModelAliasEntry{Models: []string{"local/sani-model"}}
			models["sani-model"] = llm.ModelDef{Name: "sani-model"}
		}
		resolver := llm.NewResolver(&llm.ProvidersConfig{
			ModelAliases: aliases,
			Providers: map[string]llm.ProviderConfig{
				"local": {API: "openai", Options: llm.ProviderOptionsConfig{BaseURL: server.URL}, Models: models},
			},
		}, nil)

		var logBuf strings.Builder
		loop := supLoggingLoop(t, chatter, &logBuf)
		loop.resolver = resolver
		loop.refusalResolver = resolver
		loop.spec = &AgentSpec{RefusalModel: "fb"}
		loop.SetRefusalSupervisorConfig(config.RefusalSupervisorConfig{
			Enabled:        true,
			TimeoutMs:      1500,
			Actions:        []string{"sanitize_retry"},
			SanitizeModel:  "sani",
			SanitizeTarget: target,
		})
		return loop, cap, &logBuf
	}

	wireModels := func(cap *modelCapture) []string {
		cap.mu.Lock()
		defer cap.mu.Unlock()
		return append([]string(nil), cap.models...)
	}

	t.Run("fallback-target-one-sanitize-one-redispatch-budget-once", func(t *testing.T) {
		chatter := &supReplyChatter{reply: reply}
		loop, cap, _ := supSanitizeLoop(t, chatter, true, "fallback")

		got := loop.applySupervisorAction(context.Background(), SupActSanitize, v, "do the thing with «redacted:AKIA…»", reply)

		models := wireModels(cap)
		assert.Contains(t, models, "sani-model",
			"the DEDICATED SanitizeModel is dialed for the sanitization pass")
		assert.Contains(t, models, "fb-model",
			"sanitize_target=fallback re-dispatches the sanitized work to the refusal-fallback chain")
		assert.Len(t, cap.models, 2,
			"exactly one sanitize call + one target dispatch (no extra model calls)")

		assert.Equal(t, 0, chatter.callCount(),
			"the serving model is NEVER the sanitizer or the fallback target (exact ==0)")
		assert.Equal(t, 1, loop.supervisorRetryBudgetSpent,
			"sanitize_retry consumes the supervisor retry budget EXACTLY once (D1)")
		assert.NotEqual(t, reply, got,
			"the executor returns the re-dispatched work's outcome, not the original reply")
	})

	t.Run("same-target-redispatches-serving-model", func(t *testing.T) {
		chatter := &supReplyChatter{reply: "sanitized-and-answered"}
		loop, cap, _ := supSanitizeLoop(t, chatter, true, "same")

		_ = loop.applySupervisorAction(context.Background(), SupActSanitize, v, "do the thing", reply)

		assert.Equal(t, 1, chatter.callCount(),
			"sanitize_target=same re-dispatches to the CURRENT serving model exactly once")
		assert.Equal(t, []string{"sani-model"}, wireModels(cap),
			"only the dedicated sanitizer touches the wire; the target dispatch rides the serving chatter")
		assert.Equal(t, 1, loop.supervisorRetryBudgetSpent, "budget consumed exactly once (D1)")
	})

	t.Run("budget-exhausted-degrades-to-disclose", func(t *testing.T) {
		chatter := &supReplyChatter{reply: reply}
		loop, cap, logBuf := supSanitizeLoop(t, chatter, true, "fallback")
		require.True(t, loop.supervisorConsumeBudget(),
			"pre-spend the D1 budget (default 1) to arm the exhausted path")

		got := loop.applySupervisorAction(context.Background(), SupActSanitize, v, "do the thing", reply)

		assert.Equal(t, reply+"\n\n[supervisor: "+string(SupCatPartialBoundary)+"]", got,
			"budget-exhausted sanitize degrades to disclose: the exact C-RS5 suffix, nothing else")
		assert.Empty(t, wireModels(cap), "the degraded path makes ZERO wire calls")
		assert.Equal(t, 0, chatter.callCount(), "the degraded path never re-dispatches")
		assert.Equal(t, 1, loop.supervisorRetryBudgetSpent,
			"the degraded attempt spends NO second budget unit (still the pre-spent 1)")
		assert.Contains(t, logBuf.String(), "level=WARN",
			"the degrade logs a Warn (fail-open is loud)")
	})

	t.Run("unresolvable-sanitizer-degrades-to-disclose", func(t *testing.T) {
		// Not-sanitizable arm (resolution shape): the configured
		// SanitizeModel cannot be resolved — fail-open to disclose +
		// Warn, nothing dialed, no budget spent on a phantom call.
		chatter := &supReplyChatter{reply: reply}
		loop, cap, logBuf := supSanitizeLoop(t, chatter, false, "fallback")

		got := loop.applySupervisorAction(context.Background(), SupActSanitize, v, "do the thing", reply)

		assert.Equal(t, reply+"\n\n[supervisor: "+string(SupCatPartialBoundary)+"]", got,
			"unresolvable sanitizer degrades to disclose: the exact C-RS5 suffix, nothing else")
		assert.Empty(t, wireModels(cap), "nothing is dialed when the sanitizer cannot resolve")
		assert.Equal(t, 0, chatter.callCount(), "no serving-model re-dispatch on the degrade path")
		assert.Contains(t, logBuf.String(), "level=WARN", "the degrade logs a Warn")
	})
}
