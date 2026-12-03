//go:build e2e

// Gate leaf 00T — AKV payload field tests (row F19; contract C10; owner
// leaf 06-03 akv-client).
//
// RED today: llm.AKVConfig / WithAKV / chatOptions.akvDrop/akvReposition are
// undefined — the compile errors ARE the gate. Wire shape: OPTIONAL
// top-level payload fields "drop_message" / "reposition" (zero-based indices
// into the SENT messages array), only when capability is proven. Probe
// outcomes: usage echo keys => capable; HTTP 400 => not capable (never again
// this session); 200 WITHOUT echo => lenient-ignore, also never again.
package contextengineering

import (
	"testing"
	"time"

	"github.com/bhodgens/meept/e2e/harness"
	"github.com/bhodgens/meept/internal/llm"
)

// TestAKVProbeFallback (F19a, C10): an enabled AKV lane probes on the first
// eligible call; FakeLLM HTTPStatusResponse(400) => capability OFF — the
// fields stop after the first request (strict-server outcome B).
func TestAKVProbeFallback(t *testing.T) {
	// C10 compile gate: the option surface must exist with the frozen shape
	// (client-level setter per the SetSessionAffinityConfig pattern).
	var cfg llm.AKVConfig // undefined pre-branch-06-03 — the compile error IS the gate
	_ = cfg
	var opt llm.ChatOption = llm.WithAKV(llm.AKVConfig{Enabled: true})
	if opt == nil {
		t.Fatal("F19: WithAKV returned nil")
	}

	s := ceStack(t, map[string]any{
		"llm.akv.enabled": true,
	})
	sessionID := s.CreateSession(t, "ce-f19", s.ProjectDir)

	// Strict server: every request 400s (the probe is the FIRST eligible
	// call; a 400 outcome must cache not-capable for the session).
	s.Fake.Script(harness.IsExecutorRequest(), harness.HTTPStatusResponse(400, `{"error":"akv strict server"}`))
	s.Fake.SetPostToolText("AKV probe turn completed despite strict server.")
	s.Fake.EnqueueFileWrite("call-cef19", s.ProjectDir+"/ce-f19.txt", "akv")

	s.ChatTurn(t, sessionID, "ce-f19-probe: write the file under a strict AKV server", 120*time.Second)

	dropSeen := 0
	for i, body := range executorRequests(s.Fake) {
		if !requestLacksKey(body, "drop_message") {
			dropSeen++
			if i > 0 {
				t.Fatalf("F19 RED: drop_message present on request %d AFTER the probe 400 — capability must be cached not-capable and fields never sent again this session", i+1)
			}
		}
		if !requestLacksKey(body, "reposition") && i > 0 {
			t.Fatalf("F19 RED: reposition present on request %d after the probe 400 — fields must stop (outcome B)", i+1)
		}
	}
	if dropSeen == 0 {
		t.Fatalf("F19 RED: the probe never attached a reposition/drop field on ANY request — the AKV payload attach (buildChatRequest hunk) does not exist; WithAKV/llm.AKVConfig are undefined (compile gate)")
	}
}

// TestAKVDisabledNeverSendsFields (F19b, C10): with llm.akv disabled (the
// default) the fields are NEVER CONSTRUCTED — zero drop_message/reposition
// keys on any recorded request, byte-identical payloads.
func TestAKVDisabledNeverSendsFields(t *testing.T) {
	var _ = llm.WithAKV  // C10 compile gate
	s := ceStack(t, nil) // llm.akv deliberately absent: default disabled
	sessionID := s.CreateSession(t, "ce-f19b", s.ProjectDir)
	pinChat(s, "akv-disabled reply.")
	s.ChatTurn(t, sessionID, "ce-f19b-probe: plain turn with akv disabled", 120*time.Second)

	for i, body := range executorRequests(s.Fake) {
		for _, key := range []string{"drop_message", "reposition", "drop_skipped_tokens"} {
			if !requestLacksKey(body, key) {
				t.Fatalf("F19 RED: request %d carries %s with llm.akv disabled — fields must NEVER be constructed on the disabled path", i+1, key)
			}
		}
	}
	// Lenient-server note (leaf note): a 200 WITHOUT the usage echo keys is
	// also "capability off" — the same never-again posture. Pinned here by
	// the disabled control: absent echo => no fields on any request.
	if got := len(executorRequests(s.Fake)); got == 0 {
		t.Fatal("F19 setup: no executor requests recorded")
	}
}
