//go:build e2e

// T6 - F11 (CP7): gate ordering, driven through the REAL dial path.
//
// A dial the allowlist denies must render NOTHING: no clip_render frame on
// any text socket, no store write, no TTS request. The prewarm dispatch is
// only ever reachable from the post-gate call site ("after allowlist +
// effects reservation + audit-before-dial, in parallel with DialOut ... a
// denied dial must render nothing").
//
// ISSUE #208 REWRITE: the RPC voice.dial surface (internal/rpc/
// voice_dial.go) is now externally reachable and wired to the daemon's
// REAL dialer seam (VoiceWiring.dialSeam - the same closure the voice_call
// tool uses), with the suite's fake carrier (MEEPT_TELNYX_TEST_BASE_URL)
// standing in for Telnyx. So both cases below call voice.dial over the
// sandbox daemon's real Unix socket: the denial refuses inside the real
// voice.Dialer gate order (before audit, before effects, before the
// carrier POST, before the CP7 prewarm dispatch), and the allowed dial
// crosses every gate and fires the prewarm for real. The old
// firePrewarmAfterGate model (an in-process stand-in for the fire point)
// is gone; the fire point IS the production call site now.
//
// Observables are all real: the fake carrier's POST /calls counter (no
// carrier egress on deny, exactly one on allow), the bound text socket's
// mirrored daemon->child lines via the clipchild ctrl mirror (zero
// clip_render frames on deny; keys + clip_render after the gate on
// allow), the clip store dir, and the fake TTS request counters.
package voiceopening

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/bhodgens/meept/e2e/harness"
	"github.com/bhodgens/meept/internal/voice"
)

const (
	// gateOpeningLine is the authored opening line the dial-time CP7
	// prewarm renders (tier 1: voice.opening.branches is part of the
	// resolved render set, internal/daemon/voice_prewarm.go).
	gateOpeningLine = "the gate admitted this dial, render me."
	// gateAllowedTarget is in voice.allowed_numbers; gateDeniedTarget is
	// NOT (the allowlist is fail-closed: an unlisted target refuses
	// before any side effect).
	gateAllowedTarget = "+15551230000"
	gateDeniedTarget  = "+15551230999"
)

// rpcErrorMessage extracts the message from an RPC error envelope
// (voice-local suite's helper shape, suite-local copy).
func dialRPCErrorMessage(t *testing.T, method string, resp map[string]any) string {
	t.Helper()
	e, ok := resp["error"]
	if !ok || e == nil {
		t.Fatalf("%s: expected an error envelope, got result: %v", method, resp["result"])
	}
	em, ok := e.(map[string]any)
	if !ok {
		return fmt.Sprint(e)
	}
	if m, ok := em["message"].(string); ok && m != "" {
		return m
	}
	return fmt.Sprint(em)
}

// dialCarrierPosts counts fake-carrier POST /calls requests dialed so far
// (the ONLY carrier path an outbound dial takes; the fake carrier records
// every hit).
func dialCarrierPosts(carrier *fakeCarrier) int {
	carrier.mu.Lock()
	defer carrier.mu.Unlock()
	n := 0
	for _, a := range carrier.actions {
		if a.Path == "/calls" {
			n++
		}
	}
	return n
}

func TestOpeningGateOrder(t *testing.T) {
	carrier := newFakeCarrier(t)
	tts := newFakeTTS(t)
	extras := map[string]any{
		"allowed_numbers": []string{gateAllowedTarget},
		"opening": map[string]any{
			"enabled":  true,
			"branches": map[string]any{"yes": []string{gateOpeningLine}},
			"class":    "ephemeral",
		},
	}
	s, ctrlPath := bootOpeningStack(t, carrier, tts, extras)
	const emp = "voice-fixture-employee"

	// The real voice.dial employee gate checks the employee store
	// (same rule as voice.local.open): register the fixture employee.
	rpcCreateOpeningEmployee(t, s, emp)

	// ---- prewarm the shared child so the render lane is OBSERVABLE ----
	// A warm call spawns the child (idle_stop keeps it alive), the ctrl
	// mirror then attaches, so EVERY daemon->child text-socket line from
	// here on is observable. Without this, the deny assertion would only
	// prove "nothing could render"; with it, it proves "the real prewarm
	// dispatch never fired for a denied dial".
	const warm = "cc-gate-warm"
	carrier.deliverCallInitiated(s, warm, "incoming")
	carrier.dialMedia(s, warm)
	awaitLogLine(t, s, "voice media: start frame", 20*time.Second)
	carrier.deliverHangup(s, warm)
	awaitLogLine(t, s, "voice call ended", 20*time.Second)
	carrier.connectChild(ctrlPath, 20*time.Second)
	client := harness.DialRPC(t, s.SocketPath)
	prewarmID := voice.PrewarmCallIDPrefix + emp
	// Quiesce the warm call's OWN renders before baselining: its setup
	// fired the filler-pool clip planner renders and (inert here, no
	// voice.inbound.answer_hold_ms) would fire an inbound CP7 pass — all
	// async. When the prewarm-id clip_render frames and the fake TTS
	// total stop moving, every later movement is attributable to the
	// voice.dial calls below. The opening line itself is NOT in the store
	// yet (no fire point ran before the dial): the allowed dial's CP7
	// pass is the first renderer of gateOpeningLine in this boot.
	waitRenderQuiescent(t, carrier, tts, prewarmID, 60*time.Second)
	if have, _ := storedClipKeys(s); have[openingKey(t, gateOpeningLine)] {
		t.Fatalf("opening line was already in the store before any dial — the cold-render premise is lost")
	}

	// ---- DENY: the real RPC drives the real Dialer; gate refuses ----
	denyBeforeFrames := len(carrier.framesFor(prewarmID, `"event":"clip_render"`))
	denyBeforeTTS := tts.totalCount()
	denyBeforePosts := dialCarrierPosts(carrier)
	denyResp := client.CallError("voice.dial", map[string]any{
		"employee_id": emp,
		"target":      gateDeniedTarget,
		"request_id":  "req-opening-denied-dial",
	})
	msg := dialRPCErrorMessage(t, "voice.dial", denyResp)
	if !strings.Contains(msg, "voice.allowed_numbers") {
		t.Fatalf("denied voice.dial error = %q, want the named allowlist refusal (voice.ErrNumberNotAllowed)", msg)
	}

	// Observable 1: zero carrier egress - the dial never reached the POST.
	if got := dialCarrierPosts(carrier); got != denyBeforePosts {
		t.Errorf("carrier POST /calls count moved to %d on a denied dial; want %d (the gate precedes the POST)", got, denyBeforePosts)
	}
	// The refusal is a NAMED error (the voice sentinel surfaces through
	// the RPC error text).
	if !strings.Contains(msg, "not in voice.allowed_numbers") {
		t.Errorf("denied voice.dial error = %q, want the 'not in voice.allowed_numbers' text", msg)
	}
	// The effects reservation and audit row live AFTER the allowlist gate
	// in voice.Dialer.Dial, so the refusal short-circuited before both:
	// the dial also never reached the registry (a duplicate retry of the
	// denied request id stays a refusal, never a reserved result).
	retry := client.CallError("voice.dial", map[string]any{
		"employee_id": emp,
		"target":      gateDeniedTarget,
		"request_id":  "req-opening-denied-dial",
	})
	if !strings.Contains(dialRPCErrorMessage(t, "voice.dial", retry), "voice.allowed_numbers") {
		t.Errorf("denied-dial retry escaped the allowlist refusal: %v", retry)
	}

	// Observable 1b: the CLI surface (`meept voice dial`) rides the same
	// RPC and prints the refusal verbatim — a non-zero exit naming the
	// allowlist, and still zero carrier egress.
	cliOut, cliErr := s.RunCLI(t, 60*time.Second, true,
		"voice", "dial", "--employee", emp, "--to", gateDeniedTarget,
		"--request-id", "req-opening-denied-cli")
	if !strings.Contains(cliErr, "voice.allowed_numbers") {
		t.Errorf("`meept voice dial` refusal stderr = %q (stdout %q), want the named allowlist error", cliErr, cliOut)
	}
	if got := dialCarrierPosts(carrier); got != denyBeforePosts {
		t.Errorf("carrier POST /calls count moved to %d after CLI denied dial; want %d", got, denyBeforePosts)
	}

	// Observable 2: zero clip_render frames reached the bound text socket
	// for the reserved prewarm id (CP7: the dispatch is only reachable
	// from the post-gate call site), and no synthesis ran.
	settle := time.Now().Add(750 * time.Millisecond)
	for time.Now().Before(settle) {
		if n := len(carrier.framesFor(prewarmID, `"event":"clip_render"`)); n != denyBeforeFrames {
			t.Fatalf("denied dial produced clip_render frames on the text socket: %d (was %d)", n, denyBeforeFrames)
		}
		if got := tts.totalCount(); got != denyBeforeTTS {
			t.Fatalf("denied dial synthesized %d line(s) beyond the baseline %d; want 0 (CP7: a denied dial renders nothing)", got-denyBeforeTTS, denyBeforeTTS)
		}
		time.Sleep(25 * time.Millisecond)
	}

	// Observable 3: the store holds nothing for the opening line yet. The
	// warm call's own inbound CP7 pass may already have rendered it (the
	// prewarm test proves that fire point), so force the cold state the
	// allow case measures from: the dial-time render must ADD the entry.
	removeStoreClip(t, s, openingKey(t, gateOpeningLine))

	// ---- ALLOW: the same RPC, the allowlisted target, the REAL path ----
	allowBeforeFrames := len(carrier.framesFor(prewarmID, `"event":"clip_render"`))
	allowBeforeTTS := tts.countFor(gateOpeningLine)
	res := client.CallResult("voice.dial", map[string]any{
		"employee_id": emp,
		"target":      gateAllowedTarget,
		"request_id":  "req-opening-allowed-dial",
	})
	ccid, _ := res["call_control_id"].(string)
	if ccid == "" {
		t.Fatalf("voice.dial returned no call_control_id: %v", res)
	}
	// The fake carrier hands out a fixed ccid for POST /calls (the same
	// helper the sibling voice suites use); the dial crossed every gate
	// and the carrier POST happened exactly once.
	if got := dialCarrierPosts(carrier); got != denyBeforePosts+1 {
		t.Errorf("carrier POST /calls count = %d after the allowed dial; want %d", got, denyBeforePosts+1)
	}
	awaitLogLine(t, s, "voice: outbound dial placed", 20*time.Second)

	// Observable 4 (post-gate fire point): the CP7 prewarm dispatch ran
	// for real - the keys line and at least one clip_render frame reached
	// the bound text socket under the reserved prewarm id, the child
	// consumed the dispatch, and the render landed in the store. The
	// whole point of CP7: these frames exist ONLY because the gate
	// admitted this dial.
	carrier.awaitMirrored(prewarmID, `"event":"keys"`, 30*time.Second)
	if n := len(carrier.framesFor(prewarmID, `"event":"clip_render"`)); n <= allowBeforeFrames {
		t.Fatalf("allowed dial produced no NEW clip_render frames on the text socket (%d, was %d); CP7 dispatch unreachable from the real gate?", n, allowBeforeFrames)
	}
	carrier.awaitChildLogAny(prewarmID, 30*time.Second,
		"prewarm rendered key=", "render-skip key=")
	waitStoreKeys(t, s, map[string]bool{openingKey(t, gateOpeningLine): true}, 45*time.Second,
		"opening line rendered through the REAL dial gate (voice.dial -> Dialer.Dial -> CP7)")
	if got := tts.countFor(gateOpeningLine); got <= allowBeforeTTS {
		t.Errorf("fake TTS synthesized the opening line %d time(s) after the allowed dial; want > %d (cold render)", got, allowBeforeTTS)
	}

	// Observable 5 (idempotency, the SAME gate order): a retry of the
	// completed request_id returns the reserved ccid and rings ZERO
	// additional times - no second POST.
	retryRes := client.CallResult("voice.dial", map[string]any{
		"employee_id": emp,
		"target":      gateAllowedTarget,
		"request_id":  "req-opening-allowed-dial",
	})
	if got, _ := retryRes["call_control_id"].(string); got != ccid {
		t.Errorf("retry of the completed request_id returned %q, want the reserved %q (effects ledger short-circuit)", got, ccid)
	}
	if got := dialCarrierPosts(carrier); got != denyBeforePosts+1 {
		t.Errorf("carrier POST /calls count = %d after the idempotent retry; want %d (a retry never rings twice)", got, denyBeforePosts+1)
	}
}

// rpcCreateOpeningEmployee registers the fixture employee through
// agents.create — the voice.dial employee gate checks the employee store
// (the voice-local suite's helper shape, copied per suite convention).
func rpcCreateOpeningEmployee(t *testing.T, s *harness.Stack, employee string) {
	t.Helper()
	client := harness.DialRPC(t, s.SocketPath)
	created := client.CallResult("agents.create", map[string]any{
		"id":      employee,
		"name":    employee,
		"prompt":  "You are " + employee + ", an e2e gate-order voice probe.",
		"enabled": true,
		"triggers": []map[string]any{
			{"type": "cron", "schedule": "0 4 * * *", "enabled": false},
		},
		"constitution": map[string]any{
			"purpose":       "e2e gate-order voice probe",
			"role":          "e2e gate-order voice probe",
			"charter":       "Answer the caller briefly.",
			"autonomy_tier": "tier_1_reactive",
			"escalates_to":  []string{"user"},
			"constraints": map[string]any{
				"tools_allowed": []string{"*"},
				"risk_ceiling":  "medium",
			},
			"amendment_policy": map[string]any{
				"self_propose_allowed": false,
				"requires_approval":    true,
				"frozen_fields":        []string{},
			},
			"version":     1,
			"authored_by": "user",
		},
	})
	if created["id"] != employee {
		t.Fatalf("agents.create id = %v, want %s", created["id"], employee)
	}
}

// waitRenderQuiescent blocks until the render lane is QUIET: the reserved
// prewarm id's clip_render frame count and the fake TTS total both stay
// unchanged for a full stability window. The warm call's own setup-time
// renders (filler pool + CP7 pass) are async and share every counter the
// gate-order assertions read; quiescence is what makes a later movement
// attributable to the voice.dial call that caused it.
func waitRenderQuiescent(t *testing.T, carrier *fakeCarrier, tts *fakeTTS, prewarmID string, within time.Duration) {
	t.Helper()
	const stableFor = 1500 * time.Millisecond
	deadline := time.Now().Add(within)
	lastFrames := -1
	lastTTS := -1
	stableSince := time.Now()
	for time.Now().Before(deadline) {
		frames := len(carrier.framesFor(prewarmID, `"event":"clip_render"`))
		total := tts.totalCount()
		if frames != lastFrames || total != lastTTS {
			lastFrames, lastTTS = frames, total
			stableSince = time.Now()
		} else if time.Since(stableSince) >= stableFor {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("render lane never quiesced within %s (prewarm clip_render frames=%d, tts total=%d; carrier: %s)",
		within, lastFrames, lastTTS, carrier.dumpFrames(prewarmID))
}
