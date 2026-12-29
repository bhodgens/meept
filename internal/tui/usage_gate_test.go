package tui

// 04-cost-usage TEST-GATE T5 (master GC6; branch contract C-D4; plan leaf
// 00T-cost-usage-tests.md, leaf 04 T2).
//
// C-D4 TUI: `/usage` prints daemon totals AND a current-session block with
// tokens in / out / cached / reasoning and the cost estimate. The current
// session id is supplied by the TUI app via a CommandHandler option
// (WithSessionIDGetter, mirroring WithProjectIDGetter), and the session block
// is fetched over RPC `usage.session {session_id}` returning the C-D4 shape
// {session_id, totals{...}, by_model[...]}.
//
// RED reason: WithSessionIDGetter and the usage.session RPC block do not
// exist; /usage prints only daemon totals.
// GREEN path: option + session getter wired; /usage fetches usage.session and
// renders the session block beneath daemon totals.

import (
	"strings"
	"testing"
)

// TestGateUsage_TUISessionBlock drives /usage through the real command
// handler + real RPC client against the shared unix-socket stub.
func TestGateUsage_TUISessionBlock(t *testing.T) {
	stub := newRPCStub(t)
	stub.setResult("status", map[string]any{
		"status":           "ok",
		"tokens_used":      1000,
		"tokens_remaining": 500,
		"budget_used":      0.5,
		"budget_remaining": 1.5,
	})
	stub.setResult("usage.session", map[string]any{
		"session_id": "session-tui-1",
		"totals": map[string]any{
			"calls":             4,
			"input_tokens":      1200,
			"output_tokens":     300,
			"cached_tokens":     50,
			"reasoning_tokens":  25,
			"cost_usd":          0.0123,
			"estimated":         0.0123,
			"provider_reported": 0.0,
			"unpriced":          0.0,
		},
		"by_model": []any{},
	})

	client := NewRPCClient(stub.socketPath)
	if err := client.Connect(); err != nil {
		t.Fatalf("connect stub: %v", err)
	}
	t.Cleanup(func() { _ = client.Close() })

	h := NewCommandHandler(client, WithSessionIDGetter(func() string { return "session-tui-1" }))
	res := h.executeSync(&SlashCommand{Name: "usage"})
	if res == nil {
		t.Fatal("executeSync(/usage) returned nil")
	}
	if res.IsError {
		t.Fatalf("/usage returned error: %q", res.Output)
	}
	out := strings.ToLower(res.Output)

	if !strings.Contains(out, "daemon totals") {
		t.Errorf("/usage output missing daemon totals block: %q", res.Output)
	}
	// Current-session block: session id + tokens in/out/cached/reasoning + cost.
	if !strings.Contains(out, "session-tui-1") {
		t.Errorf("/usage output missing current session id session-tui-1: %q", res.Output)
	}
	for _, label := range []string{"cached", "reasoning", "cost"} {
		if !strings.Contains(out, label) {
			t.Errorf("/usage output missing %q label in session block: %q", label, res.Output)
		}
	}
	if !strings.Contains(out, "0.012") {
		t.Errorf("/usage output missing session cost estimate (0.0123): %q", res.Output)
	}
}
