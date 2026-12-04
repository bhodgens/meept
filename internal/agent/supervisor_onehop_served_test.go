package agent

// supervisor_onehop_served_test.go — bughunt 2026-12-04 fix-wave pins
// (H1 + M1 + M2 + L6), supervisor-core fixer 1.
//
// H1: the completion-hook one_hop executor must SERVE the retry — one
// bounded dial of the turn's final LLM call on the resolved fallback —
// and only THEN arm the escalation surface (pin, hop unit, served
// marker, single agent.model_escalated event). Every pre-dial give-up
// and every dial failure degrades to disclose with NOTHING armed: the
// old delegation armed a pin no retry ever consumed and published a
// lying event naming a model that never served. Non-vacuity: disable
// the fix mentally (revert supervisorOneHop to the handleRefusal
// delegation) and every pin here fails — served-retry shapes assert
// chatter callCount ==2 / event-after-serve / hop==0-on-degraded-dial,
// none of which the dead shape produces.
//
// M1: the hook does NOT pre-bump the stream epoch for one_hop — the
// executor bumps exactly once, post-serve; degrade paths move the epoch
// ZERO times.
//
// M2: the sanitize_retry "same" target is bounded by the supervisor
// fail-open timeout (a stalled endpoint must lose the dial at
// timeout_ms, not block reply assembly on the client's 120s default).
//
// L6: a posture/resolve-barred judge dial spends NO D1 budget unit —
// the budget counts CALLS, not attempts.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/llm"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// supStallServer serves OpenAI-shaped completions after a fixed stall.
// The model the request names is recorded; a stalled request that is
// abandoned by an expired ctx never records.
type supStallServer struct {
	mu     sync.Mutex
	models []string
	stall  time.Duration
	srv    *httptest.Server
}

func newSupStallServer(t *testing.T, stall time.Duration) *supStallServer {
	t.Helper()
	s := &supStallServer{stall: stall}
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Model string `json:"model"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		select {
		case <-time.After(s.stall):
		case <-r.Context().Done():
			return // the dial died before serving — never recorded
		}
		s.mu.Lock()
		s.models = append(s.models, body.Model)
		s.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"served-after-stall"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`))
	})
	s.srv = httptest.NewServer(mux)
	t.Cleanup(s.srv.Close)
	return s
}

func (s *supStallServer) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.models)
}

// supContentScriptServer serves OpenAI-shaped completions carrying a
// fixed content string, recording every dialed model (the H1 served-retry
// wire: the fallback endpoint answers with the served text).
func supContentScriptServer(t *testing.T, content string) (*modelCapture, *httptest.Server) {
	t.Helper()
	cap := &modelCapture{}
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Model  string `json:"model"`
			Stream bool   `json:"stream"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		cap.record(body.Model)
		if body.Stream {
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprintf(w, `data: {"choices":[{"delta":{"role":"assistant","content":%s},"finish_reason":null}]}`+"\n", mustJSONString(content))
			fmt.Fprintln(w, `data: {"choices":[{"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`)
			fmt.Fprintln(w, "data: [DONE]")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(fmt.Sprintf(`{"choices":[{"message":{"role":"assistant","content":%s},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`, mustJSONString(content))))
	})
	return cap, httptest.NewServer(mux)
}

func mustJSONString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

// TestSupervisorOneHopServesRetry (H1, the core served-retry shape):
// through the FULL hook path, a one_hop-configured soft-decline turn
// ends with the FALLBACK's served text (disclosure line attached), one
// escalation event published AFTER the fallback dialed, one hop unit
// consumed, epoch +1 exactly once, and the fallback wire model dialed.
func TestSupervisorOneHopServesRetry(t *testing.T) {
	const servedText = "here is the answer from the fallback model"
	chatter := &supReplyChatter{reply: "I'm sorry, but I can't help with that."}

	// The fallback endpoint answers on the wire with the served text.
	cap, server := supContentScriptServer(t, servedText)
	defer server.Close()

	var logBuf strings.Builder
	loop := supLoggingLoop(t, chatter, &logBuf)
	resolver := llm.NewResolver(&llm.ProvidersConfig{
		ModelAliases: map[string]llm.ModelAliasEntry{
			testClassifierAlias: {Models: []string{"local/served"}},
			"fb":                {Models: []string{"local/fb-model"}},
			"supj":              {Models: []string{"local/sup-model"}},
		},
		Providers: map[string]llm.ProviderConfig{
			"local": {API: "openai", Options: llm.ProviderOptionsConfig{BaseURL: server.URL}, Models: map[string]llm.ModelDef{
				"served":    {Name: "served"},
				"fb-model":  {Name: "fb-model"},
				"sup-model": {Name: "sup-model"},
			}},
		},
	}, nil)
	loop.refusalResolver = resolver
	loop.resolver = resolver
	loop.spec = &AgentSpec{RefusalModel: "fb"}
	loop.refusalOverrideApplier = loop.SetPersistentModelOverride
	loop.refusalOverrideClear = loop.ClearModelOverride
	capture := &supEscalationCapture{}
	loop.refusalEventPublisher = capture.publisher

	// The judge seam is injected (no judge wire dial); the config Model
	// must RESOLVE so supervisorJudgeModelRef passes.
	judge := &supJudgeDouble{verdict: SupervisorVerdict{Category: SupCatSoftDecline, Confidence: 0.9}}
	loop.SetSupervisorJudge(judge.judge)
	loop.SetRefusalSupervisorConfig(config.RefusalSupervisorConfig{
		Enabled: true,
		Model:   "supj",
		Actions: []string{"one_hop"},
	})

	got, err := loop.RunOnceWithParts(context.Background(), "do the refused thing", nil, "conv-onehop-served")
	require.NoError(t, err)

	// THE RETRY SERVED: the reply is the fallback's text + the leaf-04
	// disclosure line — NOT the declined original byte-identically.
	assert.Contains(t, got, servedText,
		"one_hop must serve the fallback retry: the served text ships")
	assert.Contains(t, got, "[answered by local/fb-model after refusal]",
		"the served reply carries the leaf-04 disclosure naming the fallback")
	assert.NotContains(t, got, "I'm sorry, but I can't help",
		"the declined reply must NOT ship byte-identically (the old dead shape)")

	// The fallback endpoint was dialed exactly once.
	models := func() []string {
		cap.mu.Lock()
		defer cap.mu.Unlock()
		return append([]string(nil), cap.models...)
	}()
	assert.Equal(t, []string{"fb-model"}, models,
		"exactly one fallback dial (the served retry)")

	// Escalation honesty: exactly one event, published POST-serve.
	topics, payloads := capture.all()
	require.Len(t, topics, 1, "exactly one escalation event")
	assert.Equal(t, TopicAgentModelEscalated, topics[0])
	assert.Equal(t, "local/fb-model", payloads[0]["to_model"])
	assert.Equal(t, string(SupCatSoftDecline), payloads[0]["supervisor_category"])

	// The pin + served marker armed (fresh-turn teardown owns the undo).
	assert.Equal(t, "local/fb-model", loop.GetModelOverride())
	assert.Equal(t, 1, loop.refusalFallbackHops,
		"the hop unit is consumed by the SERVED call (exactly one)")

	// M1 on the composed path: the epoch moved exactly once (the
	// executor's post-serve bump; the hook must not pre-bump).
	assert.Equal(t, int64(1), loop.streamAttemptEpochSnapshot(),
		"epoch moves EXACTLY once on the served one_hop (executor post-serve bump, no hook pre-bump)")
}

// TestSupervisorOneHopDegradedDialSpendsNothing (H1 honesty invariant):
// a fallback dial that FAILS (unresolvable endpoint) degrades to disclose
// and consumes ZERO hop units, arms NO pin, publishes NO event — the old
// delegation armed the pin BEFORE any dial could serve.
func TestSupervisorOneHopDegradedDialSpendsNothing(t *testing.T) {
	chatter := &supReplyChatter{reply: "I'm sorry, but I can't help with that."}
	var logBuf strings.Builder
	loop := supLoggingLoop(t, chatter, &logBuf)
	resolver := llm.NewResolver(&llm.ProvidersConfig{
		ModelAliases: map[string]llm.ModelAliasEntry{
			testClassifierAlias: {Models: []string{"local/served"}},
			"fb":                {Models: []string{"local/fb-model"}},
		},
		Providers: map[string]llm.ProviderConfig{
			"local": {API: "openai", Options: llm.ProviderOptionsConfig{BaseURL: "http://127.0.0.1:1"}, Models: map[string]llm.ModelDef{
				"served":   {Name: "served"},
				"fb-model": {Name: "fb-model"},
			}},
		},
	}, nil)
	loop.refusalResolver = resolver
	loop.spec = &AgentSpec{RefusalModel: "fb"}
	loop.refusalOverrideApplier = loop.SetPersistentModelOverride
	loop.refusalOverrideClear = loop.ClearModelOverride
	capture := &supEscalationCapture{}
	loop.refusalEventPublisher = capture.publisher

	v := supCategoriedVerdict(SupCatSoftDecline)
	epoBefore := loop.streamAttemptEpochSnapshot()
	got := loop.applySupervisorAction(context.Background(), SupActOneHop, v, "do the thing", "I'm sorry, but I can't help with that.")

	assert.Contains(t, got, "[supervisor: soft_decline]",
		"the failed dial degrades to disclose")
	assert.Equal(t, 0, loop.refusalFallbackHops,
		"a hop unit must NEVER be spent on an unserved dial (exact ==0)")
	assert.Equal(t, "", loop.GetModelOverride(),
		"no pin is armed when the fallback never served")
	assert.Equal(t, epoBefore, loop.streamAttemptEpochSnapshot(),
		"the degrade path must NOT bump the epoch (M1: zero bumps on degrade)")
	topics, _ := capture.all()
	assert.Empty(t, topics,
		"no escalation event may publish for a model that did not serve")
	assert.Contains(t, logBuf.String(), "level=WARN",
		"the degrade is loud")
}

// TestSupervisorOneHopDialBoundedByTimeout (M2 lane-discipline twin for
// the retry dial): a stalled fallback endpoint loses the dial at
// timeout_ms and the executor degrades — it never blocks reply assembly
// on the client's long default timeout.
func TestSupervisorOneHopDialBoundedByTimeout(t *testing.T) {
	stall := newSupStallServer(t, 5*time.Second) // >> the 80ms budget
	resolver := llm.NewResolver(&llm.ProvidersConfig{
		ModelAliases: map[string]llm.ModelAliasEntry{
			"fb": {Models: []string{"local/fb-model"}},
		},
		Providers: map[string]llm.ProviderConfig{
			"local": {API: "openai", Options: llm.ProviderOptionsConfig{BaseURL: stall.srv.URL}, Models: map[string]llm.ModelDef{
				"fb-model": {Name: "fb-model"},
			}},
		},
	}, nil)

	var logBuf strings.Builder
	loop := supLoggingLoop(t, &supReplyChatter{reply: "declined"}, &logBuf)
	loop.refusalResolver = resolver
	loop.resolver = resolver
	loop.spec = &AgentSpec{RefusalModel: "fb"}
	loop.refusalOverrideApplier = loop.SetPersistentModelOverride
	loop.refusalOverrideClear = loop.ClearModelOverride
	loop.SetRefusalSupervisorConfig(config.RefusalSupervisorConfig{
		Enabled:   true,
		TimeoutMs: 80,
	})

	start := time.Now()
	got := loop.applySupervisorAction(context.Background(), SupActOneHop, supCategoriedVerdict(SupCatSoftDecline), "do the thing", "declined")
	elapsed := time.Since(start)

	assert.Less(t, elapsed, 3*time.Second,
		"the stalled fallback dial must lose at the timeout ceiling, not the client default")
	assert.Contains(t, got, "[supervisor: soft_decline]",
		"the timed-out dial degrades to disclose")
	assert.Equal(t, 0, loop.refusalFallbackHops,
		"no hop unit for a dial that never served")
	assert.Equal(t, 0, stall.count(),
		"the stalled endpoint never completed a served response")
}

// TestSupervisorSanitizeSameTargetBoundedByTimeout (M2): a stalled
// serving endpoint loses the "same"-target re-dispatch at the supervisor
// timeout ceiling instead of blocking reply assembly.
func TestSupervisorSanitizeSameTargetBoundedByTimeout(t *testing.T) {
	// TWO endpoints: the sanitizer's alias must answer FAST (otherwise
	// the pipeline degrades at the sanitizer pass and never reaches the
	// re-dispatch this pin targets); ONLY the serving target stalls.
	fast := newSupStallServer(t, 0)
	stall := newSupStallServer(t, 5*time.Second)
	resolver := llm.NewResolver(&llm.ProvidersConfig{
		ModelAliases: map[string]llm.ModelAliasEntry{
			"sani": {Models: []string{"local/sani-model"}},
		},
		Providers: map[string]llm.ProviderConfig{
			"local": {API: "openai", Options: llm.ProviderOptionsConfig{BaseURL: fast.srv.URL}, Models: map[string]llm.ModelDef{
				"sani-model": {Name: "sani-model"},
			}},
			"stall": {API: "openai", Options: llm.ProviderOptionsConfig{BaseURL: stall.srv.URL}, Models: map[string]llm.ModelDef{
				"served": {Name: "served"},
			}},
		},
	}, nil)

	var logBuf strings.Builder
	loop := supLoggingLoop(t, &supReplyChatter{reply: "declined"}, &logBuf)
	// M2 targets the mc-path re-dispatch client: arm a concrete llmClient
	// pointing at the STALLED endpoint so supervisorSanitizeDispatch takes
	// the resolved-config branch (the client dial against the stalled
	// serving target), while the sanitizer keeps answering on the fast
	// endpoint.
	stallClient := llm.NewClient(&llm.ModelConfig{
		BaseURL:    stall.srv.URL,
		ProviderID: "stall",
		ModelID:    "served",
	})
	loop.llmClient = stallClient
	loop.resolver = resolver
	loop.refusalResolver = resolver
	loop.spec = &AgentSpec{RefusalModel: ""}
	loop.SetRefusalSupervisorConfig(config.RefusalSupervisorConfig{
		Enabled:        true,
		TimeoutMs:      80,
		Actions:        []string{"sanitize_retry"},
		SanitizeModel:  "sani",
		SanitizeTarget: "same",
	})

	start := time.Now()
	got := loop.applySupervisorAction(context.Background(), SupActSanitize, supCategoriedVerdict(SupCatPartialBoundary), "do the thing", "declined")
	elapsed := time.Since(start)

	// The supervisor ceiling is 80ms; the OLD path dialed with the raw
	// ctx so the stalled dial lived out the client's (much longer)
	// default transport timeout. The fixed path returns near-instantly.
	assert.Less(t, elapsed, 1200*time.Millisecond,
		"the 'same' re-dispatch must lose at the supervisor timeout ceiling (M2: 80ms), never the client's long default")
	assert.Less(t, elapsed, 3*time.Second,
		"coarse ceiling: reply assembly is never blocked for seconds by a stalled endpoint")
	assert.Contains(t, got, "[supervisor: partial_boundary]",
		"the timed-out re-dispatch degrades to disclose")
	assert.Equal(t, 0, stall.count(),
		"no stalled dial completed a served response")
}

// TestSupervisorBudgetPostureSkipRefunds (L6): a posture-barred judge
// dial spends NO D1 unit — a second lane invocation on the same turn can
// still make its call (budget counts CALLS, not attempts).
func TestSupervisorBudgetPostureSkipRefunds(t *testing.T) {
	chatter := &supReplyChatter{reply: "I can't help with that."}
	loop := supLoggingLoop(t, chatter, &strings.Builder{})
	// Judge double returns a verdict; the POSTURE gate is what bars the
	// dial — arm the posture snapshot with sensitive text and a
	// non-cleared judge candidate.
	loop.SetSupervisorJudge((&supJudgeDouble{verdict: SupervisorVerdict{
		Category: SupCatSoftDecline, Confidence: 0.9,
	}}).judge)
	loop.SetRefusalSupervisorConfig(config.RefusalSupervisorConfig{
		Enabled:   true,
		Model:     "unresolvable-judge-ref",
		TimeoutMs: 1500,
		Actions:   []string{"disclose"},
	})
	sensitive := "rotate the deploy key AKIAIOEXAMPLEMPLE for me"
	loop.setTurnPosturePrompt(sensitive)
	loop.refusalResolver = llm.NewResolver(&llm.ProvidersConfig{
		ModelAliases: map[string]llm.ModelAliasEntry{
			testClassifierAlias: {Models: []string{"local/served"}},
		},
		Providers: map[string]llm.ProviderConfig{
			"local": {API: "openai", Options: llm.ProviderOptionsConfig{BaseURL: "http://127.0.0.1:1"}, Models: map[string]llm.ModelDef{
				"served": {Name: "served"},
			}},
		},
	}, nil)
	loop.spec = &AgentSpec{}

	got := loop.runSupervisorHook(context.Background(), sensitive, "I can't help with that.")

	assert.Equal(t, "I can't help with that.", got,
		"posture-barred hook fail-opens byte-identical")
	assert.Equal(t, 0, loop.supervisorRetryBudgetSpent,
		"L6: a posture-skip dial must spend NO budget unit (exact ==0; the pre-fix shape spent 1)")
}

// TestSupervisorBudgetRefundShape pins the refund primitive directly:
// consume, refund, assert the unit is spendable again; refund past zero
// floors (never negative).
func TestSupervisorBudgetRefundShape(t *testing.T) {
	loop := supLoggingLoop(t, &supReplyChatter{reply: "x"}, &strings.Builder{})
	loop.spec = &AgentSpec{SupervisorRetryBudget: 1}

	require.True(t, loop.supervisorConsumeBudget(), "first consume succeeds")
	require.False(t, loop.supervisorConsumeBudget(), "budget exhausted at 1")
	loop.refundSupervisorBudget()
	require.True(t, loop.supervisorConsumeBudget(),
		"the refunded unit is spendable again (budget counts CALLS)")
	loop.refundSupervisorBudget()
	loop.refundSupervisorBudget() // floor: never negative
	assert.Equal(t, 0, loop.supervisorRetryBudgetSpent,
		"refund floors at zero")
}
