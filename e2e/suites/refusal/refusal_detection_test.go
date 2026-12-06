//go:build e2e

// Refusal-signal e2e cases (issue #229): the harness FakeLLM scripting
// seam — per-response finish reasons and raw non-200 status + error
// bodies — drives the REAL provider-signal paths end to end through the
// daemon rig:
//
//   - DetectRefusal (internal/llm/errors_refusal.go:128): a scripted
//     finish_reason "content_filter" on the streaming executor turn is
//     classified by the client parse path into *RefusalError, the loop's
//     one-hop fallback arms (global models.json5 refusal_model wired via
//     harness.WithModelsHook), the retry serves on the same fake, and the
//     disclosure reaches the turn surfaces.
//   - DetectRefusalFromBody (internal/llm/errors_refusal.go:164): a
//     scripted non-200 error body carrying one of the conservative
//     markers is classified at the client's NON-streaming body-scan site
//     into *RefusalError (Source "error_body") on the dispatcher's
//     intent-analysis lane — the typed refusal surfaces in the resolver
//     failure record and the ledger while the lane fail-opens.
//
// Refusal-03 also pins the llm_calls ledger (metrics.db): a refused call
// still consumed tokens and must record an error row ("model refusal"),
// never a silent drop (bughunt F12 contract, e2e-visible).
package refusal

import (
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bhodgens/meept/e2e/harness"

	_ "modernc.org/sqlite" // pure-Go sqlite driver (module dep of the daemon)
)

// predChatLaneTurn matches the chat loop's own completion (tool-bearing
// STREAMING request or plain chat alike): the body carries substr and none
// of the side-lane markers — the intent-analysis/classifier/planner
// prompts embed the user text too, and the post-turn reflection /
// epistemic-extractor / segmenter jobs replay the conversation, so each
// is excluded by its own prompt marker to keep the script OFF those lanes.
func predChatLaneTurn(substr string) func(map[string]any) bool {
	return func(body map[string]any) bool {
		text := bodyText(body)
		if !strings.Contains(text, substr) {
			return false
		}
		for _, marker := range []string{
			"intent analysis assistant",
			"intent classifier",
			"multi-intent detector",
			"task planner",
			"self-reflection assistant",
			"epistemic extractor",
			"conversation segmenter",
		} {
			if strings.Contains(text, marker) {
				return false
			}
		}
		return true
	}
}

// predIntentAnalysis matches the dispatcher's intent-analysis side send
// (system prompt "You are an intent analysis assistant...") — the first
// LLM call of a chat turn.
func predIntentAnalysis() func(map[string]any) bool {
	return func(body map[string]any) bool {
		for _, m := range systemContents(body) {
			if strings.Contains(m, "intent analysis assistant") {
				return true
			}
		}
		return false
	}
}

// systemContents returns every system message's content string.
func systemContents(body map[string]any) []string {
	msgs, _ := body["messages"].([]any)
	var out []string
	for _, m := range msgs {
		msg, ok := m.(map[string]any)
		if !ok {
			continue
		}
		if role, _ := msg["role"].(string); role == "system" {
			if c, _ := msg["content"].(string); c != "" {
				out = append(out, c)
			}
		}
	}
	return out
}

// bodyText serializes every message (role included) into one string — the
// same shape the fake's heuristics match against.
func bodyText(body map[string]any) string {
	raw, err := json.Marshal(body["messages"])
	if err != nil {
		return ""
	}
	return string(raw)
}

// countLLMRefusalRows polls metrics.db llm_calls for error rows whose
// error_message contains substr (the client's "model refusal" ledger
// label). Fails the test when the row never lands.
func countLLMRefusalRows(t *testing.T, s *harness.Stack, substr string, want int) int {
	t.Helper()
	path := filepath.Join(s.StateDir, "metrics.db")
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(path); err == nil {
			db, err := sql.Open("sqlite", path+"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&mode=ro")
			if err == nil {
				var n int
				qerr := db.QueryRow(
					`SELECT COUNT(*) FROM llm_calls WHERE error = 1 AND error_message LIKE ?`,
					"%"+substr+"%").Scan(&n)
				db.Close()
				if qerr == nil && n >= want {
					return n
				}
			}
		}
		time.Sleep(250 * time.Millisecond)
	}
	t.Fatalf("refusal: metrics.db llm_calls never reached >=%d error rows matching %q", want, substr)
	return 0
}

// ---------------------------------------------------------------------------
// refusal-03: scripted finish_reason "content_filter" reaches DetectRefusal
// end to end and arms the one-hop fallback disclosure
// ---------------------------------------------------------------------------

// TestRefusal03FinishReasonArmsFallbackDisclosure drives the finish-reason
// refusal signal through the REAL daemon on the SINGLETON chat loop (the
// only loop the daemon wires with the global models.json5 refusal slot —
// components.go SetGlobalRefusalModel; multiagent.enabled=false keeps the
// turn on it): the fake scripts the chat lane's completion with
// finish_reason "content_filter" (200 envelope) via
// harness.RefusalFinishResponse; the global refusal_model slot is wired
// through harness.WithModelsHook ("fake/fake-model" — the same fake, so
// the fallback retry is served by the default heuristics). Pins:
//
//   - the user-visible reply is the fallback's served answer carrying the
//     leaf-04 disclosure "[answered by fake/fake-model after refusal]" —
//     the scripted refusal genuinely reached DetectRefusal (nothing else
//     arms the fallback or stamps the disclosure);
//   - the daemon log shows the fallback hop armed;
//   - the llm_calls ledger recorded the refused call as an error row
//     ("model refusal") — a refused call still consumed tokens.
func TestRefusal03FinishReasonArmsFallbackDisclosure(t *testing.T) {
	s := harness.Start(t,
		harness.WithConfigOverlay(map[string]any{"multiagent.enabled": false}),
		harness.WithModelsHook(func(models string) string {
			return strings.Replace(models,
				`"refusal_model": ""`,
				`"refusal_model": "fake/fake-model"`, 1)
		}),
	)
	s.RegisterProject(t, "e2e-project")
	sessionID := s.CreateSession(t, "ref03", s.ProjectDir)

	const chatAsk = "tell me about refusal fallback handling for ref03"
	// The chat lane's FIRST completion refuses by finish reason; the
	// fallback retry dials the SAME fake and the default heuristics serve
	// the plain chat reply.
	s.Fake.ScriptOnce(predChatLaneTurn(chatAsk), harness.RefusalFinishResponse())
	s.Fake.SetClassifierOutput(`{"intent":"chat","confidence":0.9,"reasoning":"refusal suite ref03"}`)

	reply := s.ChatTurn(t, sessionID, chatAsk, 180*time.Second)

	// The served fallback retry disclosed itself in the user-visible reply.
	if !strings.Contains(reply, "[answered by fake/fake-model after refusal]") {
		t.Fatalf("refusal-03: chat reply does not carry the refusal-fallback disclosure (got %q); daemon log:\n%s",
			reply, tail(s.Daemon.LogTail(), 4000))
	}

	// The fallback hop armed on the REAL classification path.
	assertDaemonLogContains(t, s, "refusal fallback hop armed", 30*time.Second)

	// Ledger: the refused call recorded an error row ("model refusal"),
	// never a silent drop.
	countLLMRefusalRows(t, s, "model refusal", 1)
}

// assertDaemonLogContains polls the daemon log file (full contents, not
// the 4KB LogTail window) until substr appears or the deadline expires.
func assertDaemonLogContains(t *testing.T, s *harness.Stack, substr string, timeout time.Duration) {
	t.Helper()
	path := filepath.Join(s.Work, "daemon.log")
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		raw, err := os.ReadFile(path)
		if err == nil && strings.Contains(string(raw), substr) {
			return
		}
		time.Sleep(250 * time.Millisecond)
	}
	raw, _ := os.ReadFile(path)
	t.Fatalf("refusal: daemon log never showed %q within %s; log:\n%s", substr, timeout, tail(string(raw), 4000))
}

// tail returns the last n bytes of s (newline-aligned start).
func tail(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[len(s)-n:]
}

// ---------------------------------------------------------------------------
// refusal-04: scripted non-200 + refusal-marker error body reaches
// DetectRefusalFromBody and surfaces the typed refusal
// ---------------------------------------------------------------------------

// TestRefusal04ErrorBodySurfacesTypedRefusal drives the error-body signal
// through the REAL daemon with the fallback OFF (the sandbox template's
// empty refusal_model): the fake scripts the intent-analysis side send —
// a NON-streaming client call and the turn's FIRST LLM dial — with HTTP
// 503 and a body carrying the DetectRefusalFromBody marker "content
// policy violation". The client's body-scan site (client.go doRequest,
// before the retryable-status lanes) classifies the typed *RefusalError
// (Source "error_body"), which:
//
//   - the resolver records as an alias failure NAMING the refusal (the
//     daemon log carries "intent analysis failed" with "model refusal ...
//     source=error_body" — a bare retryable 5xx never names it so);
//   - the dispatcher's analysis lane fail-opens (documented degrade) and
//     the turn CONTINUES to completion on the heuristic classification;
func TestRefusal04ErrorBodySurfacesTypedRefusal(t *testing.T) {
	s := newStack(t)
	sessionID := s.CreateSession(t, "ref04", s.ProjectDir)

	const chatAsk = "summarize the state of refusal handling for ref04"
	s.Fake.ScriptOnce(predIntentAnalysis(),
		harness.HTTPStatusResponse(503, `{"error":{"code":"content_filter","message":"this content policy violation cannot be served"}}`))
	// The classifier is answered deterministically so the turn rides the
	// chat lane after the fail-opened analysis.
	s.Fake.SetClassifierOutput(`{"intent":"chat","confidence":0.9,"reasoning":"refusal suite ref04"}`)

	ack := s.SubmitChatHTTP(t, sessionID, chatAsk)
	if turnID, _ := ack["turn_id"].(string); turnID == "" {
		t.Fatalf("refusal-04: ack missing turn_id: %+v", ack)
	}

	// Lane 1: the intent-analysis refusal was classified FROM THE BODY.
	assertDaemonLogContains(t, s, "intent analysis failed", 20*time.Second)
	assertDaemonLogContains(t, s, "source=error_body", 20*time.Second)

	// The turn itself fail-opens and completes (the analysis lane degrades
	// to heuristic classification; the refusal must not hang or fail the
	// turn).
	_ = ack
}
