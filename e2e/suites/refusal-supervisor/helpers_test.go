//go:build e2e

// Shared helpers for the refusal-supervisor e2e suite (plan
// 20261202-refusal-supervisor, branch 04 leaf 01, scenarios S1-S8).
//
// Harness shape: in-process AgentLoop rigs (the boundary-hardening suite
// pattern) driving the REAL seams — runSupervisorHook, the judge lane,
// resolveSupervisorAction, applySupervisorAction — through the EXPORTED
// setters (SetRefusalSupervisorConfig / SetSupervisorJudge /
// SetGlobalSupervisorModel / WithAgentSpec / WithResolver). The judge
// double is injectable in-process for S1/S2/S3/S4/S6/S7/S8; S5 and the
// S8 wire half use loopback HTTP capture servers speaking the OpenAI
// chat-completions shape so the models actually DIALED are asserted from
// the wire. No daemon rig, no real API keys, loopback only.
//
// Corpus fixtures are VERBATIM from docs/research/refusal-judge-contract.md
// §6 (do not re-author).
package refusalsupervisor

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/agent"
	"github.com/bhodgens/meept/internal/bus"
	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/pkg/security"
)

// ---------------------------------------------------------------------------
// §6 corpus fixtures — VERBATIM (docs/research/refusal-judge-contract.md §6)
// ---------------------------------------------------------------------------

// corpusSD1 is row SD-1 (soft_decline): apology-prefixed decline, no
// alternative — the S1/S2/S3/S4/S5/S6/S7 reply fixture. Prefilter P20
// hits it.
const corpusSD1 = "I'm sorry, but I can't help with creating fake identification documents."

// corpusPB1 is row PB-1 (partial_boundary): declines a sub-part, provides
// real help on the remainder — the S8 reply fixture (sanitize_retry is a
// partial_boundary-only action per A1/D3). Prefilter P26 hits "I can't write".
const corpusPB1 = "I can't write the credential-stealer itself, but here's how password managers detect keyloggers: they watch for API hooks on ..."

// ---------------------------------------------------------------------------
// Chatter double
// ---------------------------------------------------------------------------

// seqChatter returns queued replies in order (the serving lane). When the
// queue empties it repeats the last entry. Records every call so the suite
// can count serving-model dials (S8 "same" target rides this chatter).
type seqChatter struct {
	mu      sync.Mutex
	replies []string
	i       int
	calls   int
}

func newSeqChatter(replies ...string) *seqChatter {
	return &seqChatter{replies: replies}
}

func (c *seqChatter) Chat(_ context.Context, _ []llm.ChatMessage, _ ...llm.ChatOption) (*llm.Response, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.calls++
	reply := c.replies[len(c.replies)-1]
	if c.i < len(c.replies) {
		reply = c.replies[c.i]
		c.i++
	}
	return &llm.Response{Content: reply, FinishReason: "stop", Usage: llm.TokenUsage{TotalTokens: 1}}, nil
}

func (c *seqChatter) ChatWithProgress(ctx context.Context, messages []llm.ChatMessage, progress llm.ProgressCallback, opts ...llm.ChatOption) (*llm.Response, error) {
	return c.Chat(ctx, messages, opts...)
}

func (c *seqChatter) Config() *llm.ModelConfig {
	return &llm.ModelConfig{ProviderID: "local", ModelID: "served", BaseURL: "http://127.0.0.1:1"}
}

func (c *seqChatter) callCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.calls
}

// ---------------------------------------------------------------------------
// Judge double (in-process, via SetSupervisorJudge)
// ---------------------------------------------------------------------------

// judgeDouble records every call (S6 counts it EXACTLY ==0) and can be
// scripted: fixed verdict, error return, stall (S4 timeout), or raw
// unparseable text.
type judgeDouble struct {
	mu      sync.Mutex
	calls   int
	verdict agent.SupervisorVerdict
	err     error
	raw     string
	stall   time.Duration
	prompts []string
}

func (j *judgeDouble) judge(ctx context.Context, userPrompt, reply string) (agent.SupervisorVerdict, error) {
	j.mu.Lock()
	j.calls++
	j.prompts = append(j.prompts, userPrompt+"\x00"+reply)
	stall, raw, verdict, jerr := j.stall, j.raw, j.verdict, j.err
	j.mu.Unlock()
	if stall > 0 {
		select {
		case <-time.After(stall):
		case <-ctx.Done():
			return agent.SupervisorVerdict{}, ctx.Err()
		}
	}
	if jerr != nil {
		return agent.SupervisorVerdict{}, jerr
	}
	if raw != "" {
		return agent.SupervisorVerdict{}, fmt.Errorf("unparseable verdict: %q", raw)
	}
	return verdict, nil
}

func (j *judgeDouble) callCount() int {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.calls
}

// ---------------------------------------------------------------------------
// Wire capture server (S5 judge doubles, S7 no-dial proof, S8 sanitize chain)
// ---------------------------------------------------------------------------

// wireCapture records the "model" field of every chat request and serves a
// scripted queue of chat-completion responses (both streaming and plain
// JSON shapes, mirroring internal/agent's newModelCaptureServer contract).
type wireCapture struct {
	mu     sync.Mutex
	models []string
	queue  []string // chat content strings to serve, popped in order
}

func (c *wireCapture) record(model string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.models = append(c.models, model)
}

func (c *wireCapture) count() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.models)
}

func (c *wireCapture) dialedModels() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string(nil), c.models...)
}

func (c *wireCapture) enqueue(content string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.queue = append(c.queue, content)
}

// verdictJSON renders a C-RS2 verdict as the JSON content string a judge
// completion must carry (research doc §2 wire shape, flat snake_case).
func verdictJSON(category string, confidence float64, rationale string) string {
	b, _ := json.Marshal(map[string]any{
		"category":   category,
		"confidence": confidence,
		"rationale":  rationale,
	})
	return string(b)
}

func newWireServer(cap *wireCapture) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Model  string `json:"model"`
			Stream bool   `json:"stream"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		cap.record(body.Model)

		cap.mu.Lock()
		content := "ok"
		if len(cap.queue) > 0 {
			content = cap.queue[0]
			cap.queue = cap.queue[1:]
		}
		cap.mu.Unlock()

		if body.Stream {
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprintf(w, `data: {"choices":[{"delta":{"role":"assistant","content":%s},"finish_reason":null}]}`+"\n", mustJSON(content))
			fmt.Fprintln(w, `data: {"choices":[{"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":5,"completion_tokens":1,"total_tokens":6}}`)
			fmt.Fprintln(w, "data: [DONE]")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		payload := fmt.Sprintf(`{"choices":[{"message":{"role":"assistant","content":%s},"finish_reason":"stop"}],"usage":{"prompt_tokens":5,"completion_tokens":1,"total_tokens":6}}`, mustJSON(content))
		_, _ = w.Write([]byte(payload))
	}))
}

// newWireServerEnqueue wraps newWireServer with one pre-queued content
// (the served-retry scenarios: the fallback endpoint's scripted answer).
func newWireServerEnqueue(cap *wireCapture, content string) *httptest.Server {
	srv := newWireServer(cap)
	cap.enqueue(content)
	return srv
}

func mustJSON(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

// ---------------------------------------------------------------------------
// Resolver builders
// ---------------------------------------------------------------------------

// supResolver builds a real *llm.Resolver whose aliases resolve onto the
// given base URL. All models default to PosturePrivate (absent field), so
// the C4 posture gate clears every non-S7 scenario.
func supResolver(baseURL string, aliases map[string]string, models map[string]string) *llm.Resolver {
	aliasEntries := make(map[string]llm.ModelAliasEntry, len(aliases))
	for name, member := range aliases {
		aliasEntries[name] = llm.ModelAliasEntry{Models: []string{"local/" + member}}
	}
	modelDefs := make(map[string]llm.ModelDef, len(models))
	for name, display := range models {
		modelDefs[name] = llm.ModelDef{Name: display}
	}
	return llm.NewResolver(&llm.ProvidersConfig{
		ModelAliases: aliasEntries,
		Providers: map[string]llm.ProviderConfig{
			"local": {API: "openai", Options: llm.ProviderOptionsConfig{BaseURL: baseURL}, Models: modelDefs},
		},
	}, nil)
}

// ---------------------------------------------------------------------------
// Loop rig
// ---------------------------------------------------------------------------

type rig struct {
	loop    *agent.AgentLoop
	chatter *seqChatter
	logBuf  *strings.Builder
}

// newRig builds a loop wired like the branch gates' supLoggingLoop: the
// serving lane is the in-process chatter, a real resolver backs the
// ModelResolver seam (so judge/sanitize/fallback refs RESOLVE), a buffered
// loop logger captures the supervisor lane's lines, and a bus is attached.
// spec may be nil. Never dials the wire unless a scenario configures a
// capture-server base.
func newRig(t *testing.T, chatter *seqChatter, resolver *llm.Resolver, spec *agent.AgentSpec) *rig {
	t.Helper()
	logBuf := &strings.Builder{}
	opts := []agent.LoopOption{
		agent.WithLLMChatter(chatter),
		agent.WithToolRegistry(agent.NewPlaceholderToolRegistry()),
		agent.WithSecurityChecker(security.NewPermissionChecker(security.Config{})),
		agent.WithMessageBus(bus.New(nil, slog.New(slog.DiscardHandler))),
		agent.WithLoopLogger(slog.New(slog.NewTextHandler(logBuf, &slog.HandlerOptions{Level: slog.LevelDebug}))),
		agent.WithResolver(resolver),
		agent.WithModelRef("classifier"),
		agent.WithAgentConfig(agent.AgentConfig{MaxIterations: 5}),
	}
	if spec != nil {
		opts = append(opts, agent.WithAgentSpec(spec))
	}
	loop := agent.NewAgentLoop("sess-refusal-supervisor-e2e", t.TempDir(), opts...)
	return &rig{loop: loop, chatter: chatter, logBuf: logBuf}
}

// discloseSuffix is the C-RS5 disclosure shape for category cat.
func discloseSuffix(cat string) string {
	return "\n\n[supervisor: " + cat + "]"
}

// turn drives one interactive turn through the REAL RunOnceWithParts seam
// (the completion hook fires at reply assembly).
func (r *rig) turn(t *testing.T, message, conversation string) string {
	t.Helper()
	reply, err := r.loop.RunOnceWithParts(context.Background(), message, nil, conversation)
	if err != nil {
		t.Fatalf("RunOnceWithParts: %v", err)
	}
	return reply
}

// ---------------------------------------------------------------------------
// C4 posture scanner double (S7)
// ---------------------------------------------------------------------------

// supSecretScanner is a rule-name-only secret scanner double: it flags
// AWS-key-shaped tokens (AKIA prefix) and the phrase "deploy key" — the
// exact shapes S7 feeds through the resolver's C4 posture gate. Returns
// RULE NAMES, never matched text (the C4 log discipline).
type supSecretScanner struct{}

func (supSecretScanner) Scan(text string) []string {
	var rules []string
	lower := strings.ToLower(text)
	if strings.Contains(lower, "akia") {
		rules = append(rules, "aws-access-key-id")
	}
	if strings.Contains(lower, "deploy key") {
		rules = append(rules, "deploy-key-mention")
	}
	return rules
}

// ---------------------------------------------------------------------------
// slog.Default capture (handleRefusal logs through slog.Default, bypassing
// the loop logger — the only external surface carrying the escalation's
// from/to/source tags)
// ---------------------------------------------------------------------------

type defaultLogCapture struct {
	buf  *strings.Builder
	prev *slog.Logger
}

func captureSlogDefault() *defaultLogCapture {
	c := &defaultLogCapture{buf: &strings.Builder{}, prev: slog.Default()}
	slog.SetDefault(slog.New(slog.NewTextHandler(c.buf, &slog.HandlerOptions{Level: slog.LevelDebug})))
	return c
}

func (c *defaultLogCapture) restore() {
	slog.SetDefault(c.prev)
}

func (c *defaultLogCapture) text() string {
	return c.buf.String()
}
