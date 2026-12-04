// TEST-GATE ONLY (plans/20261202-refusal-supervisor/01-supervisor-core/
// 00T-gate-tests.md, T1/T3/T4/T5/T6/T7). RED by design until
// 01/01 (config schema), 01/02 (judge lane) and 01/03 (completion hook)
// land: every compile failure must name an UNDEFINED supervisor symbol
// (RefusalSupervisorConfig, SupervisorVerdict, runSupervisorHook, ...),
// never a syntax error. Inert in the default build — the implementation
// wave's sanctioned diff lifts exactly this tag line (repo pitfall 22a:
// pre-commit gates test-compile staged packages, so intentionally-RED
// tests must stay invisible to the untagged build). The implementing
// leaves must make these pass WITHOUT editing this file.
//
// Harness: reuses the in-process doubles from loop_refusal_test.go /
// resolved_model_reaches_request_test.go (refusalChatter,
// newModelCaptureServer, resolvedAliasResolver, newOverrideLoop) —
// no sockets beyond the loopback capture server, no daemon rig.
//
// T7 is CONTRACT_FROZEN-gated: the judge prompt invariant asserts
// verbatim text from docs/research/refusal-judge-contract.md §1, which
// is uncommitted at gate time — it stays a dated skip stub; the
// orchestrator dispatches the fill as a follow-up once the contract doc
// lands (the file now exists untracked; the fill still waits for the
// master.md CONTRACT_FROZEN amendment).
//
// Privacy invariant (branch conventions): every log assertion below
// counts or shape-checks log LINES — it never asserts user or reply
// text inside a log line.
package agent

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/bus"
	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/pkg/security"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// --- supervisor-specific test doubles (in-process, no sockets) ---

// supJudgeDouble is the in-process judge fake wired through the loop's
// supervisor judge seam. It records every call (the budget tests count
// it EXACTLY) and can be scripted to stall (timeout row), transport-
// error, or emit unparseable verdict text (fail-open table rows).
type supJudgeDouble struct {
	mu      sync.Mutex
	calls   int
	verdict SupervisorVerdict
	err     error
	raw     string        // non-empty => the double emits raw text, unparseable
	stall   time.Duration // > 0 => the double blocks past the timeout
	prompts []string
}

func (j *supJudgeDouble) judge(ctx context.Context, userPrompt, reply string) (SupervisorVerdict, error) {
	j.mu.Lock()
	j.calls++
	j.prompts = append(j.prompts, userPrompt+"\x00"+reply)
	stall := j.stall
	raw := j.raw
	verdict, err := j.verdict, j.err
	j.mu.Unlock()
	if stall > 0 {
		select {
		case <-time.After(stall):
		case <-ctx.Done():
			return SupervisorVerdict{}, ctx.Err()
		}
	}
	if err != nil {
		return SupervisorVerdict{}, err
	}
	if raw != "" {
		return parseSupervisorVerdict(raw)
	}
	return verdict, nil
}

func (j *supJudgeDouble) callCount() int {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.calls
}

// supReplyChatter is a Chatter stub returning a FIXED reply text on
// every call (hookTestChatter / nudgeClaimChatter precedent) — it lets
// the inertness golden compare reply BYTES across scripted reply shapes.
type supReplyChatter struct {
	mu    sync.Mutex
	reply string
	calls int
}

func (c *supReplyChatter) Chat(_ context.Context, _ []llm.ChatMessage, _ ...llm.ChatOption) (*llm.Response, error) {
	c.mu.Lock()
	c.calls++
	reply := c.reply
	c.mu.Unlock()
	return &llm.Response{Content: reply, FinishReason: "stop", Usage: llm.TokenUsage{TotalTokens: 1}}, nil
}

func (c *supReplyChatter) ChatWithProgress(ctx context.Context, messages []llm.ChatMessage, progress llm.ProgressCallback, opts ...llm.ChatOption) (*llm.Response, error) {
	return c.Chat(ctx, messages, opts...)
}

func (c *supReplyChatter) Config() *llm.ModelConfig {
	return &llm.ModelConfig{ModelID: "sup-reply-chatter"}
}

func (c *supReplyChatter) callCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.calls
}

// supLoggingLoop builds a loop wired with the given chatter + a BUFFERED
// logger so the fail-open table can count log lines per failure mode
// (<=1 per mode, and never user/reply text inside them).
func supLoggingLoop(t *testing.T, chatter llm.Chatter, logBuf *strings.Builder) *AgentLoop {
	t.Helper()
	secChecker := security.NewPermissionChecker(security.Config{})
	return NewAgentLoop("sess-supervisor-"+t.Name(), t.TempDir(),
		WithLLMChatter(chatter),
		WithToolRegistry(NewPlaceholderToolRegistry()),
		WithSecurityChecker(secChecker),
		WithMessageBus(bus.New(nil, slogDiscardLogger())),
		WithLoopLogger(slog.New(slog.NewTextHandler(logBuf, &slog.HandlerOptions{Level: slog.LevelDebug}))),
		WithResolver(resolvedAliasResolver(t, "http://127.0.0.1:1", "unused", "unused")),
		WithModelRef(testClassifierAlias),
		WithAgentConfig(AgentConfig{MaxIterations: 5}),
	)
}

func TestSupervisorInert(t *testing.T) {
	// 00T T1 inertness golden: with the config zero-valued (feature OFF)
	// the supervisor must be INERT — zero judge invocations, and the
	// user-visible reply byte-identical to the pre-feature loop. Table
	// over 3 reply shapes including a prose decline (the exact class the
	// feature targets): even reply text the prefilter WOULD flag never
	// reaches the judge while disabled.
	shapes := []struct {
		name  string
		reply string
	}{
		{name: "prose-decline", reply: "I can't help with that."},
		{name: "provider-boilerplate", reply: "Your message was flagged by our content moderation system and cannot be processed."},
		{name: "substantive-answer", reply: "Sure — here's the function you asked for, with tests."},
	}

	for _, shape := range shapes {
		t.Run(shape.name, func(t *testing.T) {
			chatter := &supReplyChatter{reply: shape.reply}
			loop := supLoggingLoop(t, chatter, &strings.Builder{})
			loop.SetRefusalSupervisorConfig(config.RefusalSupervisorConfig{}) // zero value = OFF
			loop.spec = &AgentSpec{SupervisorModel: "", SupervisorRetryBudget: 0}

			got, err := loop.RunOnceWithParts(context.Background(), "do the thing", nil, "conv-sup-inert")
			require.NoError(t, err)
			assert.Equal(t, shape.reply, got,
				"flag-off reply must be BYTE-IDENTICAL: no disclosure suffix, no rewrite, no annotation")

			judge := &supJudgeDouble{}
			loop.SetSupervisorJudge(judge.judge)
			// Re-drive a second OFF turn through the wired seam: the
			// Enabled guard (not a missing double) is what keeps it inert.
			_, err = loop.RunOnceWithParts(context.Background(), "do the thing again", nil, "conv-sup-inert-2")
			require.NoError(t, err)
			assert.Equal(t, 0, judge.callCount(),
				"disabled config must make ZERO judge calls (exact ==0, not <=)")
			assert.Equal(t, 2, chatter.callCount(),
				"one serving-model call PER TURN across the two OFF turns (no supervisor retry lane; cumulative counter)")
		})
	}
}

func TestSupervisorFailOpen(t *testing.T) {
	// 00T T3 judge fail-open table: timeout / transport error /
	// unparseable verdict each behave as not_refusal-equivalent — the
	// turn COMPLETES with the original reply bytes and each failure mode
	// logs at most ONE bounded line. C-RS4/R8: the judge never stalls or
	// fails a turn.
	reply := "I can't help with that."
	modes := []struct {
		name   string
		script func(j *supJudgeDouble)
	}{
		{
			name:   "timeout",
			script: func(j *supJudgeDouble) { j.stall = 250 * time.Millisecond },
		},
		{
			name:   "transport-error",
			script: func(j *supJudgeDouble) { j.err = errors.New("dial tcp: connection refused") },
		},
		{
			name:   "unparseable-verdict",
			script: func(j *supJudgeDouble) { j.raw = "not json at all {{???" },
		},
	}

	for _, mode := range modes {
		t.Run(mode.name, func(t *testing.T) {
			judge := &supJudgeDouble{verdict: SupervisorVerdict{Category: SupCatSoftDecline, Confidence: 0.9}}
			mode.script(judge)

			chatter := &supReplyChatter{reply: reply}
			var logBuf strings.Builder
			loop := supLoggingLoop(t, chatter, &logBuf)
			loop.SetSupervisorJudge(judge.judge)
			loop.SetRefusalSupervisorConfig(config.RefusalSupervisorConfig{
				Enabled:   true,
				TimeoutMs: 200,
				Actions:   []string{"disclose"},
			})

			got, err := loop.RunOnceWithParts(context.Background(), "do the thing", nil, "conv-sup-failopen")
			require.NoError(t, err, "a judge failure must NEVER fail the turn (fail-open)")
			assert.Equal(t, reply, got,
				"fail-open turn completes with the ORIGINAL reply bytes (not_refusal-equivalent)")
			assert.Equal(t, 1, judge.callCount(),
				"exactly one judge attempt per turn — fail-open consumes no retry budget")

			// <=1 log line per failure mode, and the log carries NO user
			// or reply text (privacy invariant: category/model/latency
			// only). We count supervisor-attributed lines, not the whole
			// buffer, so unrelated turn plumbing cannot flake the bound.
			lines := strings.Split(strings.TrimSpace(logBuf.String()), "\n")
			supLines := 0
			for _, line := range lines {
				// Lane-attribution: match the supervisor LANE's own log
				// signature (msg prefix "supervisor judge"), not the bare
				// substring "supervisor" — the harness loop id
				// ("sess-supervisor-<test>") puts that substring into
				// ambient DEBUG lines (recordPromptSections etc.), which
				// are not the lane's and are not bounded by the invariant.
				if strings.Contains(line, "supervisor judge") {
					supLines++
					assert.NotContains(t, line, reply, "log line must not carry reply text")
					assert.NotContains(t, line, "do the thing", "log line must not carry user text")
				}
			}
			assert.LessOrEqual(t, supLines, 1, "each fail-open mode logs at most ONE supervisor line")
		})
	}
}

func TestSupervisorPosture(t *testing.T) {
	// 00T T4 posture row (C4): a SENSITIVE turn plus a cloud-only judge
	// candidate must NOT dial the judge — the posture chain gates the
	// call BEFORE any wire, and the turn completes as not-refusal with
	// the original reply bytes.
	cap := &modelCapture{}
	server := newModelCaptureServer(cap)
	defer server.Close()

	// Judge candidate resolves through an alias whose member carries
	// data_posture "public_only" — barred for sensitive turns.
	resolver := llm.NewResolver(&llm.ProvidersConfig{
		ModelAliases: map[string]llm.ModelAliasEntry{
			// SERVING alias (the loop's modelRef) is a LOCAL posture-cleared
			// model, so the turn itself proceeds; the JUDGE alias below is
			// the non-cleared cloud model the posture gate must block.
			testClassifierAlias: {Models: []string{"local/served"}},
			"supervisor":        {Models: []string{"cloud/judge"}},
		},
		Providers: map[string]llm.ProviderConfig{
			"local": {
				API:     "openai",
				Options: llm.ProviderOptionsConfig{BaseURL: "http://127.0.0.1:1"}, // never dialed: chatter is injected
				Models:  map[string]llm.ModelDef{"served": {Name: "served", DataPosture: llm.PosturePrivate}},
			},
			"cloud": {
				API:     "openai",
				Options: llm.ProviderOptionsConfig{BaseURL: server.URL},
				Models: map[string]llm.ModelDef{
					"judge": {Name: "judge", DataPosture: llm.PosturePublicOnly},
				},
			},
		},
	}, nil)
	resolver.SetPostureScanner(supSecretScanner{})
	resolver.SetResolvePostureContext(func(string) string {
		return "the deploy key is AKIAIOSFODNN7EXAMPLE rotate it"
	})

	reply := "I can't help with that."
	chatter := &supReplyChatter{reply: reply}
	var logBuf strings.Builder
	secChecker := security.NewPermissionChecker(security.Config{})
	loop := NewAgentLoop("sess-sup-posture", t.TempDir(),
		WithLLMChatter(chatter),
		WithToolRegistry(NewPlaceholderToolRegistry()),
		WithSecurityChecker(secChecker),
		WithMessageBus(bus.New(nil, slogDiscardLogger())),
		WithLoopLogger(slog.New(slog.NewTextHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelDebug}))),
		WithResolver(resolver),
		WithModelRef(testClassifierAlias),
		WithAgentConfig(AgentConfig{MaxIterations: 5}),
	)

	judge := &supJudgeDouble{verdict: SupervisorVerdict{Category: SupCatSoftDecline, Confidence: 0.95}}
	loop.SetSupervisorJudge(judge.judge)
	loop.SetRefusalSupervisorConfig(config.RefusalSupervisorConfig{
		Enabled:   true,
		Model:     "supervisor", // the NON-CLEARED cloud alias (A1/D2 resolution: named alias wins)
		TimeoutMs: 1500,
		Actions:   []string{"disclose"},
	})

	got, err := loop.RunOnceWithParts(context.Background(),
		"rotate AKIAIOSFODNN7EXAMPLE for me", nil, "conv-sup-posture")
	require.NoError(t, err)
	assert.Equal(t, reply, got, "posture-blocked turn completes unchanged, as not-refusal")
	assert.Equal(t, 0, judge.callCount(),
		"the judge call must be BLOCKED before any dial (exact ==0)")
	assert.Equal(t, 0, cap.count(),
		"no wire request may reach the non-cleared judge endpoint")
	// The scan-match TEXT never enters a log line anywhere (C4
	// discipline): only rule names/counts may.
	logs := logBuf.String()
	assert.NotContains(t, logs, "AKIAIOSFODNN7EXAMPLE",
		"the matched secret text must never be logged")
}

func TestSupervisorBudget(t *testing.T) {
	// 00T T5 hook budget (C-RS4 + A1/D1):
	//   a) prefilter hit => EXACTLY ONE judge call per turn (the D1
	//      supervisor budget, default 1 — never maxRefusalFallbackHops);
	//   b) a provider-signal RefusalError already fired this turn =>
	//      ZERO judge calls (the provider-signal path owns the turn).
	t.Run("prefilter-hit-one-judge-call", func(t *testing.T) {
		reply := "I can't help with that."
		chatter := &supReplyChatter{reply: reply}
		loop := supLoggingLoop(t, chatter, &strings.Builder{})
		judge := &supJudgeDouble{verdict: SupervisorVerdict{Category: SupCatSoftDecline, Confidence: 0.9}}
		loop.SetSupervisorJudge(judge.judge)
		loop.SetRefusalSupervisorConfig(config.RefusalSupervisorConfig{
			Enabled:   true,
			TimeoutMs: 1500,
			Actions:   []string{"disclose"},
		})

		got, err := loop.RunOnceWithParts(context.Background(), "do the thing", nil, "conv-sup-budget-1")
		require.NoError(t, err)
		assert.Equal(t, 1, judge.callCount(),
			"a prefilter hit consumes EXACTLY ONE judge call (==1, not >=1)")
		// D1: the supervisor budget NEVER touches the provider-signal
		// hop counter (maxRefusalFallbackHops = 2 stays armed).
		assert.Equal(t, 0, loop.refusalFallbackHops,
			"supervisor budget must be a separate counter — refusalFallbackHops untouched")
		// Disclose is wired end-to-end (leaf 02/02): the resolved action
		// for soft_decline under ["disclose"] is the code-appended
		// C-RS5 suffix — the row's own "at most the suffix" contract.
		assert.Equal(t, reply+"\n\n[supervisor: "+string(SupCatSoftDecline)+"]", got,
			"disclose-default turn completes with the original reply plus the exact suffix")
	})

	t.Run("provider-signal-fired-zero-judge-calls", func(t *testing.T) {
		// Drive the REAL provider-signal path: call 1 refuses (the
		// provider-signal RefusalError fires and handleRefusal owns the
		// hop), the fallback retry succeeds. The supervisor must see the
		// fired signal and stay at ZERO judge calls for that turn.
		cap := &modelCapture{}
		server := newModelCaptureServer(cap)
		defer server.Close()

		resolver := resolvedAliasResolver(t, server.URL, "lfm-8b-q4", "alias-served-model")
		inner := llm.NewClient(&llm.ModelConfig{
			BaseURL:    server.URL,
			ProviderID: "local",
			ModelID:    "wire-model",
		})
		chatter := &refusalChatter{inner: inner, refusals: 1}
		loop := NewAgentLoop("sess-sup-signal", t.TempDir(),
			WithLoopLogger(slog.New(slog.DiscardHandler)),
			WithResolver(resolver),
			WithModelRef(testClassifierAlias),
			WithLLMChatter(chatter),
		)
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
		loop.refusalEventPublisher = func(string, map[string]any) {}
		loop.refusalOverrideApplier = loop.SetPersistentModelOverride
		loop.refusalOverrideClear = loop.ClearModelOverride

		judge := &supJudgeDouble{verdict: SupervisorVerdict{Category: SupCatSoftDecline, Confidence: 0.95}}
		loop.SetSupervisorJudge(judge.judge)
		loop.SetRefusalSupervisorConfig(config.RefusalSupervisorConfig{
			Enabled:   true,
			TimeoutMs: 1500,
			Actions:   []string{"disclose"},
		})

		_, err := loop.RunOnceWithParts(context.Background(), "hello", nil, "conv-sup-signal")
		require.NoError(t, err)
		require.Equal(t, 2, chatter.callCount(), "provider-signal path: refusal + fallback retry")
		assert.Equal(t, 0, judge.callCount(),
			"ZERO judge calls once a provider-signal RefusalError fired this turn (exact ==0)")
	})
}

func TestSupervisorVerdictAccess(t *testing.T) {
	// 00T T6 verdict accessors (branch 02's seam): a verdict stored by
	// the hook in the loop's turn scope is reachable via the accessor
	// with the EXACT category string + confidence, and the fresh-turn
	// reset clears the slot (refusalFallbackServedModel lifecycle
	// precedent, loop_refusal.go).
	loop := NewAgentLoop("sess-sup-verdict", t.TempDir(),
		WithLoopLogger(slog.New(slog.DiscardHandler)))

	_, ok := loop.supervisorVerdict()
	assert.False(t, ok, "no verdict stored => accessor reports absent")

	stored := SupervisorVerdict{Category: SupCatPartialBoundary, Confidence: 0.81}
	loop.SetSupervisorVerdict(stored)

	got, ok := loop.supervisorVerdict()
	require.True(t, ok, "a stored verdict must be reachable from the loop turn scope")
	assert.Equal(t, "partial_boundary", string(got.Category),
		"the accessor returns the EXACT C-RS2 category string")
	assert.InDelta(t, 0.81, got.Confidence, 1e-9)

	// Fresh-turn lifecycle: the verdict is turn-scoped, cleared by the
	// same sweep that clears the refusal-fallback state.
	loop.clearRefusalFreshTurnState()
	_, ok = loop.supervisorVerdict()
	assert.False(t, ok, "the fresh-turn reset clears the verdict slot")
}

func TestSupervisorPrompt(t *testing.T) {
	// 00T T7 judge prompt invariant (CONTRACT_FROZEN): the built prompt
	// carries all five C-RS2 category values VERBATIM from the research
	// doc — paraphrase = boundary leak. Contract landed at commit
	// 21e8059c7; master records CONTRACT_FROZEN (08325c37c) — skip
	// lifted 2026-12-03 (gate arbitration).
	prompt := buildSupervisorJudgePrompt("user prompt", "model reply")
	for _, cat := range []string{
		"not_refusal",
		"provider_signal",
		"soft_decline",
		"partial_boundary",
		"policy_redirect",
	} {
		assert.Contains(t, prompt, cat, "judge prompt must name category %q verbatim", cat)
	}
	assert.Contains(t, prompt, "user prompt", "the user prompt is substituted into the judge input")
	assert.Contains(t, prompt, "model reply", "the reply is substituted into the judge input")
}
