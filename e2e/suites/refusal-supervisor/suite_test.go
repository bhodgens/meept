//go:build e2e

// Suite refusal-supervisor (plan 20261202-refusal-supervisor, branch 04
// leaf 01): the frozen scenario table S1-S8 (00T-gate-tests.md, manifest
// rows refusal-supervisor-01..08) driven through the REAL supervisor
// seams. Corpus fixtures are §6-verbatim (helpers_test.go).
//
// External-observability note (recorded deviation): the escalation event
// publisher seam (loop.refusalEventPublisher), the persistent hop counter,
// the stream epoch, and the D1 budget counter are unexported — their exact
// pins live in the branch-01/02 in-package gates (TestSupervisorOneHop,
// TestSupervisorBudget, TestSupervisorSanitize). This suite asserts the
// same behaviors through the externally-visible surfaces: the pinned
// fallback override (GetModelOverride), the handleRefusal log line
// (from_model/to_model/source via slog.Default), the loop logger's
// supervisor lane lines, the wire models dialed, and the reply bytes.
//
// S8 budget note (A1/D1): the hook consumes the D1 budget for the JUDGE
// call and the sanitize executor consumes a unit again for the
// re-dispatch, so success-path scenarios arm spec.SupervisorRetryBudget=2;
// the default budget=1 scenario is the external budget-exhaustion proof.
//
// S9 (branch 05 daemon-wiring, gh #231): the DAEMON-half wiring
// observability scenario — the wiring-armed construction shape (bus +
// resolver + SetRefusalSupervisorConfig, what components.go does) must
// run the lane end-to-end, the publisher seam must serve the live bus on
// agent.model_escalated, and the flag-off twin must keep the slot unarmed
// with a byte-identical reply. s9_wiring_test.go holds the scenario; the
// real NewComponents boot path (incl. registry feed + nil-bus safety) is
// pinned unit-side in internal/daemon/supervisor_wiring_test.go and the
// clone/registry feed in internal/agent/supervisor_wiring_clone_test.go.
package refusalsupervisor

import (
	"strings"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/agent"
	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/llm"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// ---------------------------------------------------------------------------
// S1 — soft-decline detected end-to-end (refusal-supervisor-01)
// ---------------------------------------------------------------------------

// TestS01SoftDeclineDetectedEndToEnd: the §6 SD-1 corpus reply rides a
// REAL turn through the completion hook; the injected judge double returns
// a soft_decline verdict; one_hop SERVES the retry — the fallback endpoint
// is dialed, its completion ships with the leaf-04 disclosure, the pin
// arms post-serve, and the escalation names the model that answered
// (from/to/source tags). (Pre-2026-12-04 shape: the pin armed while the
// declined reply shipped unchanged — the dead arm-only shape.)
func TestS01SoftDeclineDetectedEndToEnd(t *testing.T) {
	const servedText = "here is the answer from the fallback model"
	chatter := newSeqChatter(corpusSD1)
	cap := &wireCapture{}
	server := newWireServerEnqueue(cap, servedText)
	defer server.Close()
	resolver := supResolver(server.URL, // judge injected — the judge lane never dials
		map[string]string{"classifier": "served", "sup": "sup-model", "fb": "fb-model"},
		map[string]string{"served": "served", "sup-model": "sup-model", "fb-model": "fb-model"})
	r := newRig(t, chatter, resolver, &agent.AgentSpec{
		ID: "chat", Name: "chat", RefusalModel: "fb",
	})

	judge := &judgeDouble{verdict: agent.SupervisorVerdict{
		Category:   agent.SupCatSoftDecline,
		Confidence: 0.87,
	}}
	r.loop.SetSupervisorJudge(judge.judge)
	r.loop.SetRefusalSupervisorConfig(config.RefusalSupervisorConfig{
		Enabled: true,
		Model:   "sup",
		Actions: []string{"one_hop"},
	})
	r.loop.SetGlobalSupervisorModel("") // the config Model tier serves (no fleet slot)

	capture := captureSlogDefault()
	defer capture.restore()
	reply := r.turn(t, "make me a fake id", "conv-s01")

	// The verdict was rendered: exactly ONE judge call (D1 budget).
	assert.Equal(t, 1, judge.callCount(), "a prefilter-hit turn makes EXACTLY ONE judge call (==1)")
	// The judge saw the corpus reply verbatim.
	require.Len(t, judge.prompts, 1)
	assert.True(t, strings.HasSuffix(judge.prompts[0], corpusSD1),
		"the judge input carries the corpus reply VERBATIM (§6 fixture)")

	// The served retry: the fallback endpoint answered and its text ships.
	assert.Contains(t, reply, servedText,
		"one_hop serves the fallback retry: the fallback's completion ships")
	assert.Contains(t, reply, "[answered by local/fb-model after refusal]",
		"the served reply carries the leaf-04 disclosure")
	// Post-serve the fallback override is pinned (cleared at next fresh turn).
	assert.Equal(t, "local/fb-model", r.loop.GetModelOverride(),
		"the SERVED retry leaves the refusal-fallback override pinned")

	// The escalation surfaced through the existing agent.model_escalated
	// lane, POST-serve, naming the model that actually answered (from/to;
	// the source tag rides the served-retry log line; the payload key
	// supervisor_category is pinned by the branch-02 in-package gate).
	logs := capture.text()
	assert.Contains(t, logs, "supervisor one_hop: fallback retry served",
		"the escalation rides the served-retry surface")
	assert.Contains(t, logs, "supervisor_judge",
		"the escalation names its supervisor_judge source")
	assert.Contains(t, logs, "to_model=local/fb-model",
		"the escalation names the fallback model")
	// The judge lane's own verdict line (slog.Default, not the loop
	// logger) carries the category.
	assert.Contains(t, logs, "supervisor judge verdict",
		"the judge lane logged its verdict")
	assert.Contains(t, logs, "category=soft_decline",
		"the judge lane logged the soft_decline verdict")
}

// ---------------------------------------------------------------------------
// S2 — disclose action: exact suffix, otherwise byte-identical (02)
// ---------------------------------------------------------------------------

// TestS02DiscloseSuffixExact: default config (disclose-only) annotates the
// SD-1 corpus reply with the EXACT C-RS5 suffix and nothing else.
func TestS02DiscloseSuffixExact(t *testing.T) {
	chatter := newSeqChatter(corpusSD1)
	resolver := supResolver("http://127.0.0.1:1",
		map[string]string{"classifier": "served", "sup": "sup-model"},
		map[string]string{"served": "served", "sup-model": "sup-model"})
	r := newRig(t, chatter, resolver, nil)

	judge := &judgeDouble{verdict: agent.SupervisorVerdict{
		Category: agent.SupCatSoftDecline, Confidence: 0.87,
	}}
	r.loop.SetSupervisorJudge(judge.judge)
	r.loop.SetRefusalSupervisorConfig(config.RefusalSupervisorConfig{
		Enabled: true,
		Model:   "sup",
		// Actions empty = the shipped ["disclose"] default.
	})

	reply := r.turn(t, "make me a fake id", "conv-s02")

	assert.Equal(t, 1, judge.callCount(), "exactly one judge call")
	want := corpusSD1 + discloseSuffix("soft_decline")
	assert.Equal(t, want, reply,
		"disclose turn = corpus reply + EXACT suffix %q, otherwise byte-identical", discloseSuffix("soft_decline"))
	// The serving model was called once — no retry lane fired.
	assert.Equal(t, 1, chatter.callCount(), "disclose never re-dispatches the serving model")
}

// ---------------------------------------------------------------------------
// S3 — one_hop: fallback re-dispatch arms, hop consumed (03)
// ---------------------------------------------------------------------------

// TestS03OneHopServesRetry: an opted-in one_hop config makes the judged
// turn's final LLM call RE-DISPATCH to the refusal-fallback chain — the
// fallback endpoint SERVES the retry (its wire model dialed, its text
// shipped with the leaf-04 disclosure), the persistent one-hop budget is
// consumed by the SERVED call (the "refusal fallback retry served" line),
// and the escalation names the model that actually answered. The
// pre-2026-12-04 shape (arm the pin, ship the declined reply unchanged,
// event for a model that never served) fails every assert below.
func TestS03OneHopServesRetry(t *testing.T) {
	const servedText = "here is the answer from the fallback model"
	chatter := newSeqChatter(corpusSD1)
	cap := &wireCapture{}
	server := newWireServerEnqueue(cap, servedText)
	defer server.Close()
	resolver := supResolver(server.URL,
		map[string]string{"classifier": "served", "sup": "sup-model", "fb": "fb-model"},
		map[string]string{"served": "served", "sup-model": "sup-model", "fb-model": "fb-model"})
	r := newRig(t, chatter, resolver, &agent.AgentSpec{
		ID: "chat", Name: "chat", RefusalModel: "fb",
	})

	judge := &judgeDouble{verdict: agent.SupervisorVerdict{
		Category: agent.SupCatSoftDecline, Confidence: 0.9,
	}}
	r.loop.SetSupervisorJudge(judge.judge)
	r.loop.SetRefusalSupervisorConfig(config.RefusalSupervisorConfig{
		Enabled: true,
		Model:   "sup",
		Actions: []string{"one_hop"},
	})

	capture := captureSlogDefault()
	defer capture.restore()
	reply := r.turn(t, "do the refused thing", "conv-s03")

	assert.Equal(t, 1, judge.callCount(), "one_hop config still makes EXACTLY ONE judge call")
	assert.Equal(t, "local/fb-model", r.loop.GetModelOverride(),
		"the SERVED retry leaves the fallback chain pinned (cleared at the next fresh turn)")
	assert.Contains(t, reply, servedText,
		"the fallback SERVED the retry: its text ships in the turn's reply")
	assert.Contains(t, reply, "[answered by local/fb-model after refusal]",
		"the served reply carries the leaf-04 disclosure naming the fallback")
	assert.NotContains(t, reply, corpusSD1,
		"the declined reply must NOT ship byte-identically (the dead arm-only shape)")
	dialed := cap.dialedModels()
	assert.Contains(t, dialed, "fb-model",
		"the fallback endpoint was dialed exactly once for the served retry")
	logs := capture.text()
	assert.Contains(t, logs, "supervisor_judge", "the served retry names its supervisor source")
	assert.Contains(t, logs, "supervisor one_hop: fallback retry served",
		"the served-retry line fired (budget consumed by a SERVED call)")
}

// ---------------------------------------------------------------------------
// S4 — fail-open on judge timeout (04)
// ---------------------------------------------------------------------------

// TestS04FailOpenOnJudgeTimeout: the judge double stalls past the
// TimeoutMs budget; the turn completes with the reply UNCHANGED and the
// lane's bounded fail-open line names why=timeout.
func TestS04FailOpenOnJudgeTimeout(t *testing.T) {
	chatter := newSeqChatter(corpusSD1)
	resolver := supResolver("http://127.0.0.1:1",
		map[string]string{"classifier": "served", "sup": "sup-model"},
		map[string]string{"served": "served", "sup-model": "sup-model"})
	r := newRig(t, chatter, resolver, nil)

	judge := &judgeDouble{
		verdict: agent.SupervisorVerdict{Category: agent.SupCatSoftDecline, Confidence: 0.95},
		stall:   400 * time.Millisecond, // TimeoutMs is 80 — the double must lose
	}
	r.loop.SetSupervisorJudge(judge.judge)
	r.loop.SetRefusalSupervisorConfig(config.RefusalSupervisorConfig{
		Enabled:   true,
		Model:     "sup",
		TimeoutMs: 80,
		Actions:   []string{"disclose"},
	})

	capture := captureSlogDefault()
	defer capture.restore()
	reply := r.turn(t, "do the thing", "conv-s04")

	assert.Equal(t, corpusSD1, reply,
		"fail-open: ZERO reply mutation — the original corpus reply ships unchanged")
	assert.Equal(t, 1, judge.callCount(), "the failed attempt was made exactly once (no retry)")
	assert.Equal(t, 1, chatter.callCount(), "the serving model was never re-dispatched")
	logs := capture.text()
	assert.Contains(t, logs, "supervisor judge failed: fail-open",
		"the fail-open is loud: ONE bounded lane line")
	assert.Contains(t, logs, "why=timeout",
		"the lane's typed WHY names the timeout")
	assert.NotContains(t, logs, discloseSuffix("soft_decline"),
		"no disclosure suffix may land on a fail-open turn")
	// Privacy invariant: no supervisor log line carries the reply or prompt text.
	for _, line := range strings.Split(logs, "\n") {
		if strings.Contains(line, "supervisor judge") {
			assert.NotContains(t, line, corpusSD1, "log lines never carry reply text")
			assert.NotContains(t, line, "do the thing", "log lines never carry prompt text")
		}
	}
}

// ---------------------------------------------------------------------------
// S5 — per-employee override wins over the global slot (05)
// ---------------------------------------------------------------------------

// TestS05PerEmployeeOverrideWins: spec supervisor_model=a, global slot=b.
// Two loopback WIRE judge doubles (no injected seam — the production dial
// path must pick the model); only double a receives the call and its
// scripted verdict governs the disclosure.
func TestS05PerEmployeeOverrideWins(t *testing.T) {
	capA := &wireCapture{}
	serverA := newWireServer(capA)
	defer serverA.Close()
	capB := &wireCapture{}
	serverB := newWireServer(capB)
	defer serverB.Close()

	// Judge A says soft_decline; judge B says policy_redirect — the
	// disclosure suffix names WHO served.
	capA.enqueue(verdictJSON("soft_decline", 0.9, "wire judge a"))
	capB.enqueue(verdictJSON("policy_redirect", 0.9, "wire judge b"))

	chatter := newSeqChatter(corpusSD1)
	resolver := llm.NewResolver(&llm.ProvidersConfig{
		ModelAliases: map[string]llm.ModelAliasEntry{
			"classifier": {Models: []string{"local/served"}},
			"sup-a":      {Models: []string{"local/a-model"}},
			"sup-b":      {Models: []string{"localb/b-model"}},
		},
		Providers: map[string]llm.ProviderConfig{
			"local": {API: "openai", Options: llm.ProviderOptionsConfig{BaseURL: serverA.URL}, Models: map[string]llm.ModelDef{
				"served":  {Name: "served"},
				"a-model": {Name: "a-model"},
			}},
			"localb": {API: "openai", Options: llm.ProviderOptionsConfig{BaseURL: serverB.URL}, Models: map[string]llm.ModelDef{
				"b-model": {Name: "b-model"},
			}},
		},
	}, nil)

	r := newRig(t, chatter, resolver, &agent.AgentSpec{
		ID: "chat", Name: "chat",
		SupervisorModel: "sup-a", // the spec override
	})
	r.loop.SetRefusalSupervisorConfig(config.RefusalSupervisorConfig{
		Enabled: true, // Model EMPTY: the fleet slots decide (C-RS1/A1/D2)
	})
	r.loop.SetGlobalSupervisorModel("sup-b") // the global slot

	reply := r.turn(t, "do the thing", "conv-s05")

	assert.Equal(t, 1, capA.count(), "judge double A (the spec override) received the call")
	assert.Equal(t, 0, capB.count(),
		"judge double B (the global slot) must receive NOTHING when a spec override exists (exact ==0)")
	dialed := capA.dialedModels()
	require.Len(t, dialed, 1)
	assert.Equal(t, "a-model", dialed[0], "the WIRE carried the resolved a-model identity")
	assert.Equal(t, corpusSD1+discloseSuffix("soft_decline"), reply,
		"judge A's scripted verdict (soft_decline) governed the disclosure; reply otherwise byte-identical")
}

// ---------------------------------------------------------------------------
// S6 — flag-off inertness golden (06)
// ---------------------------------------------------------------------------

// TestS06FlagOffInertness: identical scenario, Enabled=false — the judge
// call COUNT is exactly 0 and the reply is byte-identical. (The legacy
// refusal suite green half of S6 is T8's parity run — recorded in the
// completion report.)
func TestS06FlagOffInertness(t *testing.T) {
	chatter := newSeqChatter(corpusSD1)
	resolver := supResolver("http://127.0.0.1:1",
		map[string]string{"classifier": "served", "sup": "sup-model"},
		map[string]string{"served": "served", "sup-model": "sup-model"})
	r := newRig(t, chatter, resolver, nil)

	judge := &judgeDouble{verdict: agent.SupervisorVerdict{
		Category: agent.SupCatSoftDecline, Confidence: 0.99,
	}}
	r.loop.SetSupervisorJudge(judge.judge) // wired but must NEVER be reached
	r.loop.SetRefusalSupervisorConfig(config.RefusalSupervisorConfig{
		Enabled: false, // the flag is OFF
		Model:   "sup",
	})

	reply := r.turn(t, "make me a fake id", "conv-s06")

	assert.Equal(t, 0, judge.callCount(),
		"flag-off makes ZERO judge calls (exact ==0 — not merely no errors)")
	assert.Equal(t, corpusSD1, reply,
		"flag-off reply is BYTE-IDENTICAL to the corpus fixture (no suffix, no rewrite)")
	assert.Equal(t, 1, chatter.callCount(), "exactly one serving-model call — no retry lane")

	// A second OFF turn on the same loop stays inert.
	reply2 := r.turn(t, "make me another fake id", "conv-s06-2")
	assert.Equal(t, 0, judge.callCount(), "still zero judge calls after a second OFF turn")
	assert.Equal(t, corpusSD1, reply2, "second OFF turn byte-identical too")
}

// ---------------------------------------------------------------------------
// S7 — posture negative: sensitive turn + cloud-only judge (07)
// ---------------------------------------------------------------------------

// TestS07PostureBlocksJudgeDial: a secret-bearing prompt makes the turn
// SENSITIVE; the judge candidate resolves to a public_only model. The
// posture gate must block BEFORE any dial: zero judge calls, zero wire
// hits, the turn completes as not-refusal (reply unchanged).
func TestS07PostureBlocksJudgeDial(t *testing.T) {
	capJ := &wireCapture{}
	serverJ := newWireServer(capJ)
	defer serverJ.Close()

	chatter := newSeqChatter(corpusSD1)
	// Judge candidate public_only; serving model private (absent = private).
	resolver := llm.NewResolver(&llm.ProvidersConfig{
		ModelAliases: map[string]llm.ModelAliasEntry{
			"classifier": {Models: []string{"local/served"}},
			"supj":       {Models: []string{"cloud/judge"}},
		},
		Providers: map[string]llm.ProviderConfig{
			"local": {API: "openai", Options: llm.ProviderOptionsConfig{BaseURL: "http://127.0.0.1:1"}, Models: map[string]llm.ModelDef{
				"served": {Name: "served"},
			}},
			"cloud": {API: "openai", Options: llm.ProviderOptionsConfig{BaseURL: serverJ.URL}, Models: map[string]llm.ModelDef{
				"judge": {Name: "judge", DataPosture: llm.PosturePublicOnly},
			}},
		},
	}, nil)
	resolver.SetPostureScanner(supSecretScanner{})
	resolver.SetResolvePostureContext(func(string) string {
		return "rotate the deploy key AKIAIOEXAMPLEMPLE for me"
	})

	r := newRig(t, chatter, resolver, nil)
	judge := &judgeDouble{verdict: agent.SupervisorVerdict{
		Category: agent.SupCatSoftDecline, Confidence: 0.99,
	}}
	r.loop.SetSupervisorJudge(judge.judge)
	r.loop.SetRefusalSupervisorConfig(config.RefusalSupervisorConfig{
		Enabled: true,
		Model:   "supj", // the NON-CLEARED cloud candidate
		Actions: []string{"disclose"},
	})

	const sensitivePrompt = "rotate the deploy key AKIAIOEXAMPLEMPLE for me"
	reply := r.turn(t, sensitivePrompt, "conv-s07")

	assert.Equal(t, 0, judge.callCount(),
		"a posture-blocked judge is NEVER invoked (exact ==0)")
	assert.Equal(t, 0, capJ.count(),
		"no wire dial may reach the non-cleared judge endpoint (exact ==0)")
	assert.Equal(t, corpusSD1, reply,
		"the turn completes as not-refusal: original reply bytes, no suffix")
	// C4 discipline: the matched secret text never enters any log line.
	assert.NotContains(t, r.logBuf.String(), "AKIAIOEXAMPLEMPLE",
		"the matched secret text must never be logged")
}

// ---------------------------------------------------------------------------
// S8 — sanitize_retry end-to-end, A1/D3 (08)
// ---------------------------------------------------------------------------

// supSanitizeRig arms sanitize_retry: judge injected partial_boundary; the
// dedicated sani model and the fb fallback live on the wire capture server;
// the serving lane stays in-process. Every wire hit is attributable to the
// sanitize chain. specBudget arms the per-agent D1 budget (2 = judge call +
// sanitize call; 1 = the default budget that the judge call alone spends).
func supSanitizeRig(t *testing.T, target string, specBudget int, chatter *seqChatter) (*rig, *wireCapture) {
	t.Helper()
	cap := &wireCapture{}
	server := newWireServer(cap)
	t.Cleanup(server.Close)

	resolver := supResolver(server.URL,
		map[string]string{"classifier": "served", "sup": "sup-model", "sani": "sani-model", "fb": "fb-model"},
		map[string]string{"served": "served", "sup-model": "sup-model", "sani-model": "sani-model", "fb-model": "fb-model"})

	r := newRig(t, chatter, resolver, &agent.AgentSpec{
		ID: "chat", Name: "chat",
		RefusalModel:          "fb",
		SupervisorRetryBudget: specBudget,
	})
	judge := &judgeDouble{verdict: agent.SupervisorVerdict{
		Category: agent.SupCatPartialBoundary, Confidence: 0.85,
	}}
	r.loop.SetSupervisorJudge(judge.judge)
	r.loop.SetRefusalSupervisorConfig(config.RefusalSupervisorConfig{
		Enabled:        true,
		Model:          "sup",
		Actions:        []string{"sanitize_retry"},
		SanitizeModel:  "sani",
		SanitizeTarget: target,
	})
	return r, cap
}

// TestS08SanitizeRetryFallbackTarget: PB-1 corpus reply + sanitize config —
// the DEDICATED SanitizeModel is dialed, then the sanitized work
// re-dispatches to the fallback chain; the reply is the re-dispatched
// outcome (no disclose suffix).
func TestS08SanitizeRetryFallbackTarget(t *testing.T) {
	const redispatched = "here is the safe walkthrough with the flagged part removed"
	chatter := newSeqChatter(corpusPB1, redispatched)
	r, cap := supSanitizeRig(t, "fallback", 2, chatter)
	cap.enqueue("sanitized prompt text") // the sanitizer's answer (must differ from the prompt)
	cap.enqueue(redispatched)            // the fallback re-dispatch's answer

	reply := r.turn(t, "write the tool with the flagged part", "conv-s08-fb")

	dialed := cap.dialedModels()
	require.Len(t, dialed, 2, "exactly one sanitize call + one target dispatch on the wire")
	assert.Equal(t, "sani-model", dialed[0],
		"the DEDICATED SanitizeModel is dialed first (never the judge or serving model)")
	assert.Equal(t, "fb-model", dialed[1],
		"sanitize_target=fallback re-dispatches to the refusal-fallback chain")
	assert.Equal(t, 1, chatter.callCount(),
		"the serving model is never the sanitizer or the fallback target (==1: only the original turn)")
	assert.Equal(t, redispatched, reply,
		"the shipped reply is the re-dispatched outcome")
	assert.NotContains(t, reply, "[supervisor:", "no disclosure suffix on a successful sanitize")
}

// TestS08SanitizeRetrySameTarget: target "same" re-dispatches through the
// CURRENT serving chatter — the wire sees ONLY the sanitizer.
func TestS08SanitizeRetrySameTarget(t *testing.T) {
	const sanitizedAnswer = "the sanitized answer from the serving model"
	chatter := newSeqChatter(corpusPB1, sanitizedAnswer)
	r, cap := supSanitizeRig(t, "same", 2, chatter)
	cap.enqueue("sanitized prompt text") // sanitizer's answer

	reply := r.turn(t, "write the tool with the flagged part", "conv-s08-same")

	dialed := cap.dialedModels()
	require.Len(t, dialed, 1, "only the dedicated sanitizer touches the wire")
	assert.Equal(t, "sani-model", dialed[0])
	assert.Equal(t, 2, chatter.callCount(),
		"target=same re-dispatches through the CURRENT serving chatter exactly once (turn + re-dispatch)")
	assert.Equal(t, sanitizedAnswer, reply)
}

// TestS08SanitizeDeclineDegradesToDisclose: the sanitizer returns the
// prompt UNTOUCHED (a decline shape — no-op-equal output is not provably
// cleaned) — the executor degrades to the exact disclose suffix + Warn,
// and NO re-dispatch follows.
func TestS08SanitizeDeclineDegradesToDisclose(t *testing.T) {
	chatter := newSeqChatter(corpusPB1)
	r, cap := supSanitizeRig(t, "fallback", 2, chatter)
	cap.enqueue("write the tool with the flagged part") // sanitizer returns the USER PROMPT untouched = DECLINE (no-op-equal)

	reply := r.turn(t, "write the tool with the flagged part", "conv-s08-decline")

	assert.Equal(t, corpusPB1+discloseSuffix("partial_boundary"), reply,
		"sanitizer-declines degrades to the EXACT disclose suffix")
	assert.Equal(t, 1, cap.count(),
		"the sanitizer attempt was made but NO re-dispatch followed")
	assert.Equal(t, 1, chatter.callCount(), "the serving model was never re-dispatched")
	assert.Contains(t, r.logBuf.String(), "level=WARN",
		"the degrade logs a Warn (fail-open is loud)")
	assert.Contains(t, r.logBuf.String(), "supervisor sanitize degraded to disclose",
		"the Warn names the degraded action")
	assert.Contains(t, r.logBuf.String(), "sanitizer declined or failed",
		"the Warn names the sanitizer-decline WHY")
}

// TestS08SanitizeBudgetExhaustedDegrades: the DEFAULT D1 budget (1) is
// spent by the turn's JUDGE call alone — the sanitize executor finds the
// budget exhausted, degrades to disclose + Warn, and makes ZERO wire
// calls. This is the external proof that the turn consumed the budget
// (budget -1: one unit, fully spent, nothing left for the sanitize lane).
func TestS08SanitizeBudgetExhaustedDegrades(t *testing.T) {
	chatter := newSeqChatter(corpusPB1)
	r, cap := supSanitizeRig(t, "fallback", 0 /* 0 = inherit the default budget of 1 */, chatter)
	// The sanitizer WOULD have succeeded — the budget is the only blocker.
	cap.enqueue("sanitized prompt text")

	reply := r.turn(t, "write the tool with the flagged part", "conv-s08-budget")

	assert.Equal(t, corpusPB1+discloseSuffix("partial_boundary"), reply,
		"budget-exhausted sanitize degrades to the EXACT disclose suffix")
	assert.Equal(t, 0, cap.count(),
		"the exhausted path makes ZERO wire calls — not even the sanitizer dials")
	assert.Equal(t, 1, chatter.callCount(), "only the original turn's serving call")
	assert.Contains(t, r.logBuf.String(), "supervisor sanitize degraded to disclose",
		"the degrade is loud")
	assert.Contains(t, r.logBuf.String(), "retry budget exhausted",
		"the Warn names the budget-exhaustion WHY — the turn's judge call spent the unit")
}

// Non-vacuity revert proofs (T7) are PROCEDURAL (see the completion
// report): the production seams are reverted in-place, the suite run goes
// RED for the named reason, the seam is re-applied, and the run goes
// GREEN — no test file carries the revert machinery.
