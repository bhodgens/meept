//go:build e2e

// Callback conformance pins (plan tree 20261224-n8n-promotion, leaf
// 02-surface-docs/03-callback-conformance; master contract C10, req R5).
//
// These tests PIN the CURRENT behavior of the n8n -> meept inbound
// callback half: an n8n workflow's final HTTP node POSTs to
// POST /api/v1/webhooks/{bot-id} on the daemon's HTTP server, and the
// employee webhook trigger route answers 202 and fires a detached goal
// round whose prompt carries the RAW request body. The rig is the
// real comm/http Server (bearer-auth + rate-limit chain, TLS on
// loopback) wrapping the real employee.Manager route mount — the same
// composition daemon.go performs at its WithWebhookRoute site
// (internal/daemon/daemon.go ~1896; mount point
// internal/comm/http/server.go ~2025, inside the protected mux).
//
// SECURITY NOTE (dated 2026-12-25): the raw-body-becomes-bot-prompt
// behavior asserted in TestCallbackBasic is a prompt-injection conduit BY
// DESIGN — the webhook poster controls the prompt text verbatim. These
// tests PIN current behavior; they are NOT an endorsement. The accepted
// mitigation (owner decision 2026-12-24, master.md Notes/C10) is a
// restricted bot persona on the receiving employee, not body parsing.
// If this assertion ever needs changing, that is a product decision, not
// a test fix.
//
// Suite choice: goal-loop is already mapped to internal/employee/ in
// e2e/manifest.json path_map (and the suite's existing tests drive
// employee.Manager goal rounds over real stores), so no manifest edit is
// required for this file — the manifest is owned by leaf 01-client this
// wave.
package goalloop

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bhodgens/meept/e2e/harness"
	"github.com/bhodgens/meept/internal/bot"
	commhttp "github.com/bhodgens/meept/internal/comm/http"
	"github.com/bhodgens/meept/internal/employee"
	"github.com/bhodgens/meept/internal/llm"
)

// cbMaxBody mirrors the unexported webhookMaxBody
// (internal/employee/webhook_trigger.go:21, "1 << 20" = 1 MiB). The pin
// hardcodes the size on purpose: an operator silently raising the cap
// MUST break this conformance test, not drift past it.
const cbMaxBody = 1 << 20

// cbRetryAfter mirrors webhookRetryAfter (webhook_trigger.go:39).
const cbRetryAfter = "5"

// c10Envelope is the C10-shaped body an n8n workflow's final node posts
// (master.md C10). NOTE: the route does NOT parse it — the exact JSON
// text below must show up verbatim as the bot's prompt payload.
var c10Envelope = `{"n8n_workflow_id":"wf-42","n8n_version_id":"ver-7","n8n_execution_id":"exec-1234","purpose":"promotion-round-trip","data":{"ok":true}}`

// ---------------------------------------------------------------------------
// Fixtures
// ---------------------------------------------------------------------------

// cbPromptRecorder records every prompt the detached goal round sends to
// the LLM seam, so the test can observe the raw-body-as-prompt behavior
// through the public Trigger -> GoalLoop path (same side-channel shape as
// the in-package webhook_trigger_test.go reflector).
type cbPromptRecorder struct {
	mu       sync.Mutex
	contents []string
}

func (r *cbPromptRecorder) Chat(_ context.Context, msgs []llm.ChatMessage, _ ...llm.ChatOption) (*llm.Response, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, m := range msgs {
		r.contents = append(r.contents, m.Content)
	}
	return &llm.Response{Content: `{"candidates":[]}`}, nil
}

func (r *cbPromptRecorder) ChatWithProgress(ctx context.Context, msgs []llm.ChatMessage, _ llm.ProgressCallback, opts ...llm.ChatOption) (*llm.Response, error) {
	return r.Chat(ctx, msgs, opts...)
}

func (r *cbPromptRecorder) Config() *llm.ModelConfig {
	return &llm.ModelConfig{ModelID: "callback-conformance-stub"}
}

func (r *cbPromptRecorder) joined() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return strings.Join(r.contents, "\n")
}

// cbSource extracts the round's trigger source from the "**source:** "
// marker the goal loop renders into its assess prompt.
func (r *cbPromptRecorder) cbSource() string {
	const mark = "**source:** "
	joined := r.joined()
	i := strings.Index(joined, mark)
	if i < 0 {
		return ""
	}
	rest := joined[i+len(mark):]
	line, _, _ := strings.Cut(rest, "\n")
	return strings.TrimSpace(line)
}

// cbTriggerPayload decodes the trigger-payload JSON the goal loop renders
// into the assess prompt (goal_loop.go buildAssessUserPrompt: "**payload:**"
// followed by the json.Marshal of the Trigger payload map). Returns the
// decoded map. The raw body appears here as the "prompt" field VALUE in
// JSON-escaped form — the exact body string is recovered by decoding,
// which pins the Trigger(ctx, id, {"source":"webhook","prompt":string(body)})
// call shape verbatim rather than by substring luck.
func cbTriggerPayload(joined string) (map[string]any, bool) {
	const mark = "**payload:**\n"
	i := strings.Index(joined, mark)
	if i < 0 {
		return nil, false
	}
	rest := joined[i+len(mark):]
	line, _, _ := strings.Cut(rest, "\n")
	var m map[string]any
	if err := json.Unmarshal([]byte(line), &m); err != nil {
		return nil, false
	}
	return m, true
}

// cbBlockingRecorder parks every round inside Chat until its ctx is
// cancelled (the manager's shutdown context), holding the in-flight slot.
// Used by the burst pin so the cap is observed while rounds are live.
type cbBlockingRecorder struct {
	mu      sync.Mutex
	inside  int
	maxSeen int
	entered int
	gate    chan struct{}
}

func newCBBlockingRecorder() *cbBlockingRecorder {
	return &cbBlockingRecorder{gate: make(chan struct{}, 64)}
}

func (r *cbBlockingRecorder) Chat(ctx context.Context, _ []llm.ChatMessage, _ ...llm.ChatOption) (*llm.Response, error) {
	r.mu.Lock()
	r.entered++
	r.inside++
	if r.inside > r.maxSeen {
		r.maxSeen = r.inside
	}
	r.mu.Unlock()
	select {
	case r.gate <- struct{}{}:
	default:
	}
	<-ctx.Done()
	r.mu.Lock()
	r.inside--
	r.mu.Unlock()
	return nil, ctx.Err()
}

func (r *cbBlockingRecorder) ChatWithProgress(ctx context.Context, msgs []llm.ChatMessage, _ llm.ProgressCallback, opts ...llm.ChatOption) (*llm.Response, error) {
	return r.Chat(ctx, msgs, opts...)
}

func (r *cbBlockingRecorder) Config() *llm.ModelConfig { return nil }

func (r *cbBlockingRecorder) awaitEntries(t *testing.T, n int) {
	t.Helper()
	for i := 0; i < n; i++ {
		select {
		case <-r.gate:
		case <-time.After(10 * time.Second):
			t.Fatalf("callback-burst: only %d of %d detached rounds reached the LLM call", i, n)
		}
	}
}

func (r *cbBlockingRecorder) counts() (entered, inside, maxSeen int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.entered, r.inside, r.maxSeen
}

// cbFixture wires a real employee.Manager over a real bot store, with
// webhook-trigger-enabled bots registered on fresh goal loops.
type cbFixture struct {
	mgr *employee.Manager
}

// newCBFixture creates count bots (ids "cb-bot-a", ...), each with an
// enabled webhook trigger and a goal loop backed by rec.
func newCBFixture(t *testing.T, count int, rec employee.Reflector) *cbFixture {
	t.Helper()
	store, err := bot.NewStore(filepath.Join(t.TempDir(), "bots.db"))
	if err != nil {
		t.Fatalf("callback: bot.NewStore: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	botMgr := bot.NewManager(store, nil)
	mgr := employee.NewManager(botMgr)
	mgr.SetLogger(slog.New(slog.DiscardHandler))
	ctx := context.Background()
	for i := 0; i < count; i++ {
		id := cbBotID(i)
		loop := employee.NewGoalLoop(id, &employee.Constitution{Purpose: "callback conformance"}, nil, slog.New(slog.DiscardHandler))
		loop.WithReflector(rec)
		mgr.RegisterGoalLoop(id, loop)
		if err := botMgr.CreateBot(ctx, bot.BotDefinition{
			ID:       id,
			Name:     id,
			Prompt:   "handle the callback",
			Enabled:  true,
			Triggers: []bot.BotTrigger{{Type: bot.TriggerTypeWebhook, Enabled: true}},
		}); err != nil {
			t.Fatalf("callback: CreateBot %s: %v", id, err)
		}
	}
	t.Cleanup(func() { mgr.StopAll() })
	return &cbFixture{mgr: mgr}
}

// cbBotID maps an index to a bot id (a, b, c, ... — same shape as the
// in-package burst fixture).
func cbBotID(i int) string { return "cb-bot-" + string(rune('a'+i)) }

// startCBServer boots the REAL comm/http server (auth + rate-limit chain)
// with the webhook route mounted via WithWebhookRoute — the exact seam
// daemon.go uses — on a loopback TLS listener. Returns base URL + an
// insecure client.
func startCBServer(t *testing.T, fx *cbFixture, requireAuth bool, apiKeys []string) (string, *http.Client) {
	t.Helper()
	port := harness.FreePort(t)
	home := t.TempDir()
	cfg := commhttp.DefaultServerConfig()
	cfg.Addr = "127.0.0.1:" + strconv.Itoa(port)
	cfg.RequireAuth = requireAuth
	cfg.APIKeys = apiKeys
	cfg.TLSCertFile = filepath.Join(home, "tls", "cert.pem")
	cfg.TLSKeyFile = filepath.Join(home, "tls", "key.pem")
	cfg.FingerprintFile = filepath.Join(home, "tls", "fingerprint.txt")

	srvCtx, srvCancel := context.WithCancel(context.Background())
	t.Cleanup(srvCancel)
	srv := commhttp.NewServer(cfg, nil, nil, nil, nil, slog.New(slog.DiscardHandler),
		commhttp.WithWebhookRoute(fx.mgr.RegisterWebhookRoute))
	if srv == nil {
		t.Fatalf("callback: commhttp.NewServer returned nil")
	}
	srvErr := make(chan error, 1)
	go func() { srvErr <- srv.Start(srvCtx) }()

	transport := &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}} //nolint:gosec // self-signed scratch cert
	client := &http.Client{Transport: transport, Timeout: 15 * time.Second}
	t.Cleanup(func() { transport.CloseIdleConnections() })

	base := "https://127.0.0.1:" + strconv.Itoa(port)
	// Readiness: poll /health (auth-exempt by design) until it answers.
	deadline := time.Now().Add(15 * time.Second)
	for {
		resp, err := client.Get(base + "/health")
		if err == nil {
			_ = resp.Body.Close()
			return base, client
		}
		if time.Now().After(deadline) {
			select {
			case e := <-srvErr:
				t.Fatalf("callback: http server never became ready: %v", e)
			default:
				t.Fatalf("callback: http server never became ready (no start error)")
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// cbPost sends a POST with the given body + optional bearer token;
// returns status, headers, body.
func cbPost(t *testing.T, client *http.Client, url, body, bearer string) (int, http.Header, string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, strings.NewReader(body))
	if err != nil {
		t.Fatalf("callback: build request: %v", err)
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("callback: POST %s: %v", url, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, resp.Header, string(raw)
}

// cbWaitFor polls cond with a deadline (no sleeps-as-sync; the sleep is
// only the poll interval, exactly the harness.WaitFor shape).
func cbWaitFor(t *testing.T, timeout time.Duration, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("callback: timed out after %s waiting for %s", timeout, what)
}

// ---------------------------------------------------------------------------
// T1 — TestCallbackBasic (C10 POST -> 202 -> detached round, raw body as
// prompt, source "webhook")
// ---------------------------------------------------------------------------

// TestCallbackBasic pins the accept path of contract C10: a C10-shaped
// JSON body POSTed to /api/v1/webhooks/{bot-id} (auth off for this case;
// the auth posture has its own pin) answers 202 Accepted with a JSON
// "accepted" body, and the bot's goal round fires DETACHED with the
// exact raw body string as its prompt payload and source "webhook".
//
// SECURITY PIN (2026-12-25): the prompt == raw body assertion is the
// prompt-injection conduit described in the file header. Pinned, not
// endorsed; mitigation is the restricted bot persona, per master.md.
func TestCallbackBasic(t *testing.T) {
	rec := &cbPromptRecorder{}
	fx := newCBFixture(t, 1, rec)
	base, client := startCBServer(t, fx, false, nil)

	code, hdr, body := cbPost(t, client, base+"/api/v1/webhooks/"+cbBotID(0), c10Envelope, "")
	if code != http.StatusAccepted {
		t.Fatalf("basic: status = %d, want 202 (body %s)", code, body)
	}
	if got := hdr.Get("Content-Type"); got != "application/json" {
		t.Fatalf("basic: content-type = %q, want application/json", got)
	}
	if !strings.Contains(body, `"accepted"`) {
		t.Fatalf("basic: body = %s, want the accepted JSON ack", body)
	}
	// The 202 is the WHOLE synchronous answer: the round is detached, so
	// the response must arrive before the prompt is observable. We simply
	// require the prompt shows up on the side channel — no timing assert.

	// The detached round lands the EXACT body string as the trigger
	// payload's "prompt" value and tags source=webhook
	// (webhook_trigger.go:171-174: Trigger(ctx, id,
	// {"source":"webhook","prompt":string(body)})). The goal loop renders
	// that payload as one JSON line under "**payload:**"; we decode it and
	// compare the prompt field for byte equality with the posted body.
	cbWaitFor(t, 10*time.Second, "detached webhook round to reach the LLM seam", func() bool {
		return rec.cbSource() == "webhook"
	})
	if got := rec.cbSource(); got != "webhook" {
		t.Fatalf("basic: round source = %q, want %q", got, "webhook")
	}
	payload, ok := cbTriggerPayload(rec.joined())
	if !ok {
		t.Fatalf("basic: assess prompt carries no decodable **payload:** line:\n%s", rec.joined())
	}
	if got, _ := payload["prompt"].(string); got != c10Envelope {
		t.Fatalf("basic: prompt payload = %q, want the EXACT posted body (raw-body-as-prompt pin)", got)
	}
	if got, _ := payload["source"].(string); got != "webhook" {
		t.Fatalf("basic: payload source = %q, want %q", got, "webhook")
	}
}

// ---------------------------------------------------------------------------
// T2a — TestCallbackOversize (1 MiB cap -> 413)
// ---------------------------------------------------------------------------

// TestCallbackOversize pins the body cap: exactly webhookMaxBody bytes
// are accepted (202), one byte more is refused with 413 and a JSON error
// — the raw body is never queued or truncated.
func TestCallbackOversize(t *testing.T) {
	rec := &cbPromptRecorder{}
	fx := newCBFixture(t, 1, rec)
	base, client := startCBServer(t, fx, false, nil)
	url := base + "/api/v1/webhooks/" + cbBotID(0)

	// Boundary accept: exactly 1 MiB.
	edge := strings.Repeat("x", cbMaxBody)
	code, _, body := cbPost(t, client, url, edge, "")
	if code != http.StatusAccepted {
		t.Fatalf("oversize: 1MiB-exact status = %d, want 202 (body %s)", code, body)
	}

	// Over the cap: 413 with the JSON error, and NO round spawns for it.
	over := strings.Repeat("y", cbMaxBody+1)
	code, _, body = cbPost(t, client, url, over, "")
	if code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversize: 1MiB+1 status = %d, want 413 (body %s)", code, body)
	}
	if !strings.Contains(body, "too large") {
		t.Fatalf("oversize: body = %s, want the too-large JSON error", body)
	}
	var errBody map[string]string
	if err := json.Unmarshal([]byte(body), &errBody); err != nil {
		t.Fatalf("oversize: error body is not JSON: %v (%s)", err, body)
	}

	// The oversized payload must never surface as a prompt (the boundary
	// 202 round renders its payload TRUNCATED to 4000 chars —
	// buildAssessUserPrompt truncate(); a plain 'x' run is escape-free so
	// the boundary round is still observable). Give the detached x-round
	// time to land first, then verify no y-runway ever appears.
	cbWaitFor(t, 10*time.Second, "boundary round to reach the LLM seam", func() bool {
		return rec.cbSource() == "webhook" && strings.Contains(rec.joined(), strings.Repeat("x", 1024))
	})
	if strings.Contains(rec.joined(), strings.Repeat("y", 1024)) {
		t.Fatal("oversize: the 1MiB+1 body leaked into a bot prompt")
	}
}

// ---------------------------------------------------------------------------
// T2b — TestCallbackBurst (in-flight cap 8 -> 503 + Retry-After)
// ---------------------------------------------------------------------------

// TestCallbackBurst pins the in-flight cap (webhookMaxInFlight = 8,
// bughunt L11): with rounds blocked inside the LLM seam, the first 8
// concurrent POSTs answer 202 and the 9th is REFUSED with 503 +
// Retry-After 5 — a loud refusal, never a silent queue. Distinct bots:
// one bot's rounds serialize on the per-employee invoke mutex and could
// never saturate the gate concurrently.
func TestCallbackBurst(t *testing.T) {
	const cap = 8 // webhookMaxInFlight (webhook_trigger.go:34) — pinned literal
	rec := newCBBlockingRecorder()
	fx := newCBFixture(t, cap+1, rec)
	base, client := startCBServer(t, fx, false, nil)

	for i := 0; i < cap; i++ {
		code, _, body := cbPost(t, client, base+"/api/v1/webhooks/"+cbBotID(i), "burst-body", "")
		if code != http.StatusAccepted {
			t.Fatalf("burst: POST %d status = %d, want 202 (body %s)", i, code, body)
		}
	}
	// All 8 slots must be genuinely held before the overflow probe, or the
	// 9th POST could legally slip into a freed slot (the rounds block on
	// ctx, so they cannot free themselves before StopAll).
	rec.awaitEntries(t, cap)

	code, hdr, body := cbPost(t, client, base+"/api/v1/webhooks/"+cbBotID(cap), "burst-body", "")
	if code != http.StatusServiceUnavailable {
		t.Fatalf("burst: overflow POST status = %d, want 503 (body %s)", code, body)
	}
	if got := hdr.Get("Retry-After"); got != cbRetryAfter {
		t.Fatalf("burst: overflow Retry-After = %q, want %q", got, cbRetryAfter)
	}
	if !strings.Contains(body, "busy") {
		t.Fatalf("burst: overflow body = %s, want the busy JSON error", body)
	}

	// Concurrency actually capped: exactly `cap` rounds spawned, never more.
	entered, _, maxSeen := rec.counts()
	if entered != cap {
		t.Fatalf("burst: rounds spawned = %d, want %d", entered, cap)
	}
	if maxSeen > cap {
		t.Fatalf("burst: max concurrent rounds = %d, want <= %d", maxSeen, cap)
	}

	// Slots return after shutdown: StopAll cancels the rounds; once all
	// have left the seam, the pool is free again.
	fx.mgr.StopAll()
	cbWaitFor(t, 10*time.Second, "all blocked rounds to leave the in-flight gate", func() bool {
		_, inside, _ := rec.counts()
		return inside == 0
	})
}

// ---------------------------------------------------------------------------
// T3 — TestCallbackAuth (bearer posture of the route)
// ---------------------------------------------------------------------------

// TestCallbackAuth pins the CURRENT auth posture of the webhook route.
// The route is mounted on the protected mux (server.go ~2025) and has NO
// early-dispatch bearer exemption — unlike the slack/voice/messaging
// webhook branches (server.go middleware closure), it inherits the
// rate-limit + bearer chain. Findings pinned here:
//
//   - Default config posture: DefaultServerConfig() ships RequireAuth:
//     true (server.go:99), so on a default daemon the route is BEARER-
//     REQUIRED — a live n8n final node MUST carry the daemon API key in
//     Authorization: Bearer <key>.
//   - RequireAuth on, no Authorization header -> 401 "missing
//     authorization" (never reaching the route; no round fires).
//   - RequireAuth on, wrong key -> the distinctive 418 teapot.
//   - RequireAuth on, right key -> 202.
//   - RequireAuth off (operator overlay transport.http.require_auth=
//     false) -> 202 without any credential (the posture webhook_trigger.
//     go's L11 comment assumes; the in-flight cap is the only gate).
func TestCallbackAuth(t *testing.T) {
	const key = "e2e-n8n-callback-scratch-key"

	t.Run("auth-required", func(t *testing.T) {
		rec := &cbPromptRecorder{}
		fx := newCBFixture(t, 2, rec)
		base, client := startCBServer(t, fx, true, []string{key})
		url := base + "/api/v1/webhooks/" + cbBotID(0)

		// No token -> 401 from the auth middleware.
		code, _, body := cbPost(t, client, url, c10Envelope, "")
		if code != http.StatusUnauthorized {
			t.Fatalf("auth-on: no-token status = %d, want 401 (body %s)", code, body)
		}
		if !strings.Contains(body, "missing authorization") {
			t.Fatalf("auth-on: no-token body = %s, want the missing-authorization error", body)
		}
		// No round may fire for a rejected request: the recorder stays
		// empty (no assess prompt was ever built).
		if rec.joined() != "" {
			t.Fatal("auth-on: a 401-rejected POST still spawned a bot round")
		}

		// Wrong key -> 418 teapot (the chain's distinctive bad-key answer)
		// AND no round fires for the rejected POST (negative control on a
		// dedicated rig: its fresh recorder must stay empty).
		badRec := &cbPromptRecorder{}
		badFx := newCBFixture(t, 1, badRec)
		badBase, badClient := startCBServer(t, badFx, true, []string{key})
		code, _, _ = cbPost(t, badClient, badBase+"/api/v1/webhooks/"+cbBotID(0), c10Envelope, "definitely-not-the-key")
		if code != http.StatusTeapot {
			t.Fatalf("auth-on: bad-key status = %d, want 418", code)
		}
		if badRec.joined() != "" {
			t.Fatal("auth-on: a 418-rejected POST still spawned a bot round")
		}

		// Right key -> 202 (documents the credential n8n must carry live).
		code, _, body = cbPost(t, client, url, c10Envelope, key)
		if code != http.StatusAccepted {
			t.Fatalf("auth-on: good-key status = %d, want 202 (body %s)", code, body)
		}
		cbWaitFor(t, 10*time.Second, "authenticated round to reach the LLM seam", func() bool {
			return rec.cbSource() == "webhook"
		})
	})

	t.Run("auth-disabled", func(t *testing.T) {
		rec := &cbPromptRecorder{}
		fx := newCBFixture(t, 1, rec)
		base, client := startCBServer(t, fx, false, nil)

		code, _, body := cbPost(t, client, base+"/api/v1/webhooks/"+cbBotID(0), c10Envelope, "")
		if code != http.StatusAccepted {
			t.Fatalf("auth-off: no-token status = %d, want 202 (body %s)", code, body)
		}
		cbWaitFor(t, 10*time.Second, "unauthenticated round to reach the LLM seam", func() bool {
			return rec.cbSource() == "webhook"
		})
	})
}

// TestCallbackEnvelopeIsC10JSON guards against fixture rot: the route
// itself never parses the body, so a typo in the C10 literal would quietly
// turn the other pins into assertions about a non-C10 shape. The live n8n
// final node posts JSON — the pinned literal must stay valid JSON with the
// C10 keys.
func TestCallbackEnvelopeIsC10JSON(t *testing.T) {
	if !json.Valid([]byte(c10Envelope)) {
		t.Fatalf("c10Envelope is not valid JSON: %s", c10Envelope)
	}
	var fields map[string]any
	if err := json.Unmarshal([]byte(c10Envelope), &fields); err != nil {
		t.Fatalf("c10Envelope decode: %v", err)
	}
	for _, k := range []string{"n8n_workflow_id", "n8n_version_id", "n8n_execution_id", "purpose", "data"} {
		if _, ok := fields[k]; !ok {
			t.Errorf("c10Envelope missing C10 key %q", k)
		}
	}
}
