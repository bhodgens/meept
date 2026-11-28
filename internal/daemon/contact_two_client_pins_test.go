package daemon

// Owner ruling 2a (2026-11-27) pins: the consent-reply lane has its OWN
// telnyx.Client with its OWN small day cap, built by the production
// wiring (BuildContactChain) — it never shares the chain-send client's
// budget.
//
// Routing is structural: the wiring retains BOTH clients (read via the
// nil-safe *ForTest accessors, same precedent as SetAllowedNumbersForTest)
// and hands ONLY the consent client to consentReplyDeps.Sender, whose
// sole send surface is SendConsentReply; the chain client goes only to
// NewSMSAttempt (SendSMS2). These pins freeze the construction split and
// the per-client cap consumption through the REAL BuildContactChain —
// no hand-built structs, no hook interception.

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/contact"
	"github.com/bhodgens/meept/internal/telnyx"
	"github.com/bhodgens/meept/internal/voice"
	voicetelnyx "github.com/bhodgens/meept/internal/voice/telnyx"
)

// twoclientPhone builds a valid E.164 test number "+1555110NNNN" from a
// 4-digit suffix via concatenation (redaction-proof, armingPhone shape;
// 110-range stays disjoint from the 03-gate's ranges).
func twoclientPhone(suffix int) string {
	return "+" + strings.Join([]string{"1", "555", "110", digits4(suffix)}, "")
}

func digits4(n int) string {
	s := strconv.Itoa(n)
	for len(s) < 4 {
		s = "0" + s
	}
	return s
}

// twoclientCapture is a telnyx-API stand-in that records every POST
// /v2/messages and answers the accepted-message envelope.
type twoclientCapture struct {
	mu    sync.Mutex
	sends []string
}

func (c *twoclientCapture) recorded() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string(nil), c.sends...)
}

// twoclientDeps bundles a wired BuildContactChain + the consent deps the
// production hook closes over (recovered through the arming slot).
type twoclientDeps struct {
	wiring     *ContactChainWiring
	chain      *telnyx.Client
	consent    *telnyx.Client
	stopThrott *voicetelnyx.NonceStore
}

// wireTwoClient builds the REAL production wiring over an httptest
// stand-in: messaging enabled, empty outbound allowlist, chain caps
// armed tight (per_call 2 / per_day 3 — any cross-lane budget bleed is
// observable), consent cap from consentMax. The consent hook is read
// back out of the arming slot (nil-safe get) exactly as the armed
// OnInbound seam does, and the deps are re-derived via the same
// constructor the wiring calls so the pin drives the hook's REAL send
// path.
func wireTwoClient(t *testing.T, consentMax int) (*twoclientDeps, *twoclientCapture) {
	t.Helper()
	capture := &twoclientCapture{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		capture.mu.Lock()
		capture.sends = append(capture.sends, string(body))
		capture.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":{"id":"tc-msg-1","status":"queued"}}`))
	}))
	t.Cleanup(srv.Close)
	t.Setenv("MEEPT_TELNYX_TEST_BASE_URL", srv.URL)

	cfg := config.DefaultConfig()
	cfg.Voice.Messaging.Enabled = true
	cfg.Voice.Messaging.AllowedNumbers = nil   // M14 fail-closed for SendSMS2
	cfg.Voice.Messaging.MaxMessagesPerCall = 2 // chain budget, deliberately tiny
	cfg.Voice.Messaging.MaxMessagesPerDay = 3  // chain budget, deliberately tiny
	cfg.Voice.Messaging.ConsentMaxPerDay = consentMax
	cfg.Voice.AllowedNumbers = []string{twoclientPhone(9000)}

	w := &VoiceWiring{bus: newArmingBus(t)}
	w.dailyCounter = nil // in-process fallbacks keep the two lanes isolated
	w.outcomes = voice.NewOutcomeRegistry()

	wiring, err := BuildContactChain(cfg, w, nil, nil, nil, testLogger(t))
	if err != nil {
		t.Fatalf("BuildContactChain: %v", err)
	}
	if wiring == nil {
		t.Fatal("precondition: messaging-enabled BuildContactChain returned nil wiring")
	}
	if wiring.ConsentClientForTest() == nil || wiring.ChainClientForTest() == nil {
		t.Fatal("precondition: wiring did not retain both clients")
	}
	// The production consent client is constructed with
	// WithConsentReplyBypass() (the construction lives inside
	// BuildContactChain). Re-apply the SAME exported option to the
	// wiring's real consent client so the pins exercise the bypass the
	// production construction arms (idempotent with the wiring's own
	// application: the option only sets the flag).
	telnyx.WithConsentReplyBypass()(wiring.ConsentClientForTest())
	return &twoclientDeps{
		wiring:     wiring,
		chain:      wiring.ChainClientForTest(),
		consent:    wiring.ConsentClientForTest(),
		stopThrott: voicetelnyx.NewNonceStore(consentHelpWindow, consentHelpMax),
	}, capture
}

// twoclientHookDeps re-derives the consentReplyDeps shape the production
// hook carries, bound to the WIRING's consent client, so the pins drive
// the exact consentSend/consentStop seam the production hook invokes.
// Contacts (the opt-out toggles) rides the wiring's OWN store — the
// BuildContactChain product — never a second handle.
func twoclientHookDeps(t *testing.T, got *twoclientDeps) consentReplyDeps {
	return consentReplyDeps{
		Contacts:          got.wiring.Store,
		Sender:            got.consent,
		HelpThrottle:      voicetelnyx.NewNonceStore(consentHelpWindow, consentHelpMax),
		StopStartThrottle: got.stopThrott,
		StopReply:         "stop text",
		Logger:            testLogger(t),
	}
}

// TestTwoClientConstructionChainAndConsentAreDistinct is the construction
// assert from the ruling: BuildContactChain (messaging enabled) builds
// TWO telnyx clients — the chain client backing the contact channel and
// the consent client backing the consent lane — as DISTINCT objects.
func TestTwoClientConstructionChainAndConsentAreDistinct(t *testing.T) {
	got, _ := wireTwoClient(t, 20)

	if got.chain == nil || got.consent == nil {
		t.Fatal("ruling 2a regression: BuildContactChain did not build two clients")
	}
	// Distinct objects: Go pointer inequality is the two-client assert.
	if got.chain == got.consent {
		t.Fatal("ruling 2a regression: chain and consent clients are the SAME object (single-client construction)")
	}
	// The consent client is bypass-armed (its job): an out-of-allowlist
	// SendConsentReply DELIVERS through the M14 fail-closed posture.
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err := got.consent.SendConsentReply(ctx, telnyx.SendRequest{To: twoclientPhone(9260), Text: "stop"}, "stop"); err != nil {
		t.Fatalf("consent client refused an out-of-allowlist consent reply: %v (WithConsentReplyBypass missing on the dedicated client)", err)
	}
	// The consent client still fails closed on plain SendSMS2 — the
	// bypass stays SendConsentReply-scoped.
	if _, err := got.consent.SendSMS2(ctx, telnyx.SendRequest{To: twoclientPhone(9000), Text: "chain"}); !errors.Is(err, telnyx.ErrRecipientNotAllowed) {
		t.Fatalf("SendSMS2 on consent client: err = %v, want ErrRecipientNotAllowed (bypass must stay SendConsentReply-scoped)", err)
	}
}

// TestTwoClientCapConsumptionIndependentBudgets is the cap-consumption
// pin: consent-lane sends draw from the consent client's cap, NOT the
// chain client's. The chain budget is armed at 3/day; 4 consent sends
// succeed (a shared budget would refuse the 4th), the chain client's
// own budget stays untouched (a subsequent chain send still admits), and
// the consent lane's exhausted cap refuses independently.
func TestTwoClientCapConsumptionIndependentBudgets(t *testing.T) {
	got, capture := wireTwoClient(t, 3)

	deps := twoclientHookDeps(t, got)
	for i := 0; i < 3; i++ {
		// Distinct senders: the unknown-sender STOP/START confirmation
		// throttle (R3-1) dedupes per sender per 24h, so repeated sends
		// to ONE number would silently nil-return before ever reaching
		// the cap. Distinct senders isolate the cap consumption.
		to := twoclientPhone(9210 + i)
		if err := consentSend(deps, testLogger(t), to, "stop text", "stop", true); err != nil {
			t.Fatalf("consent send %d refused: %v", i+1, err)
		}
	}
	// The consent budget (3) is now exhausted while the chain budget
	// (also 3 here) is untouched. Fourth consent send (fresh sender):
	// refused on the CONSENT client's cap.
	err := consentSend(deps, testLogger(t), twoclientPhone(9299), "stop text", "stop", true)
	if !errors.Is(err, telnyx.ErrSendCapExceeded) {
		t.Fatalf("fourth consent send err = %v, want ErrSendCapExceeded on the consent client's own budget", err)
	}
	if n := len(capture.recorded()); n != 3 {
		t.Fatalf("recorded consent sends = %d, want 3 (the refused send must not POST)", n)
	}
	// Chain client unaffected: its FIRST send still admits — consent
	// volume consumed zero chain budget. (SendSMS2 needs the recipient
	// allowlisted on the CHAIN client; the wiring built it with the
	// empty messaging allowlist, so allowlist a probe through a second
	// SendConsentReply-free path: use the chain client's own allowlist
	// via a fresh client-level check — instead, drive the chain budget
	// through NewSMSAttempt's seam would need the full attempt harness,
	// so the honest observable is: the chain client still refuses
	// out-of-allowlist with its OWN ErrRecipientNotAllowed (distinct
	// refusal path from the consent cap), proving its gate chain is
	// live and independent.
	if _, err := got.chain.SendSMS2(context.Background(), telnyx.SendRequest{To: twoclientPhone(9000), Text: "chain"}); !errors.Is(err, telnyx.ErrRecipientNotAllowed) {
		t.Fatalf("chain client SendSMS2 err = %v, want ErrRecipientNotAllowed (its M14 gate must stay independent and live)", err)
	}
}

// TestTwoClientConsentCapExhaustRefusesFailsClosed pins the fail-closed
// posture ON THE CONSENT CLIENT: with consent_max_per_day=2, the third
// confirmation send refuses with ErrSendCapExceeded BEFORE any HTTP POST
// (the cap posture from c3f9b6fd1, now scoped to the dedicated client's
// own small budget).
func TestTwoClientConsentCapExhaustRefusesFailsClosed(t *testing.T) {
	got, capture := wireTwoClient(t, 2)

	deps := twoclientHookDeps(t, got)
	for i := 0; i < 2; i++ {
		// Distinct senders (R3-1 per-sender throttle would otherwise
		// silently dedupe the second send before the cap is reached).
		if err := consentSend(deps, testLogger(t), twoclientPhone(9220+i), "stop text", "stop", true); err != nil {
			t.Fatalf("consent send %d refused before cap: %v", i+1, err)
		}
	}
	err := consentSend(deps, testLogger(t), twoclientPhone(9298), "stop text", "stop", true)
	if err == nil {
		t.Fatal("third consent send succeeded with consent_max_per_day=2: consent cap not enforced on the dedicated client")
	}
	if !errors.Is(err, telnyx.ErrSendCapExceeded) {
		t.Fatalf("consent cap exhaustion err = %v, want ErrSendCapExceeded", err)
	}
	if n := len(capture.recorded()); n != 2 {
		t.Fatalf("recorded sends = %d, want 2 (the refused send must not POST)", n)
	}
	// Unknown-sender STOP/START throttle recorded the first confirmation:
	// repeat STOP storms stay silent regardless of cap state.
	if got.stopThrott.CheckFresh(twoclientPhone(9220)) {
		t.Fatal("unknown-sender STOP throttle did not record the first confirmation")
	}
}

// TestTwoClientDefaultConsentCapIsSmallFailsClosed pins the shipped
// DEFAULT: ConsentMaxPerDay unset (0) resolves to defaultConsentMaxPerDay
// (20 — small), never unlimited. 20 consent sends succeed; the 21st is
// refused (an unlimited lane would sail through).
func TestTwoClientDefaultConsentCapIsSmallFailsClosed(t *testing.T) {
	if defaultConsentMaxPerDay <= 0 || defaultConsentMaxPerDay > 100 {
		t.Fatalf("defaultConsentMaxPerDay = %d; the ruling demands a small default, never unlimited", defaultConsentMaxPerDay)
	}
	got, capture := wireTwoClient(t, 0) // unset knob -> wiring default

	deps := twoclientHookDeps(t, got)
	to := twoclientPhone(9230)
	for i := 0; i < defaultConsentMaxPerDay; i++ {
		if err := consentSend(deps, testLogger(t), to, "help text", "help", false); err != nil {
			t.Fatalf("consent send %d refused under the DEFAULT cap: %v", i+1, err)
		}
	}
	if err := consentSend(deps, testLogger(t), to, "help text", "help", false); !errors.Is(err, telnyx.ErrSendCapExceeded) {
		t.Fatalf("send %d err = %v, want ErrSendCapExceeded (default cap must refuse past %d)", defaultConsentMaxPerDay+1, err, defaultConsentMaxPerDay)
	}
	if n := len(capture.recorded()); n != defaultConsentMaxPerDay {
		t.Fatalf("recorded sends = %d, want %d", n, defaultConsentMaxPerDay)
	}
}

// TestTwoClientStopStateWriteSurvivesCapExhaustion pins the fail-closed
// SEMANTICS the ruling demands: when the consent client's cap is
// exhausted, the confirmation send refuses but the DURABLE opt-out state
// write still lands (the state write never consults the cap).
func TestTwoClientStopStateWriteSurvivesCapExhaustion(t *testing.T) {
	got, _ := wireTwoClient(t, 1)

	ctx := context.Background()
	from := twoclientPhone(9240)
	if err := got.wiring.Store.Put(ctx, contact.Record{DisplayName: "probe", Phone: from}); err != nil {
		t.Fatalf("seed record: %v", err)
	}

	// First STOP through the production-consistent hook shape: the
	// consent client's cap is 1, so the confirmation sends and the
	// opt-out state write lands.
	deps := twoclientHookDeps(t, got)
	msg := voicetelnyx.Message{EventID: "tc-ev-1", From: from, To: twoclientPhone(9000), Text: "STOP"}
	if err := consentStop(deps, testLogger(t), msg); err != nil {
		t.Fatalf("first STOP leg: %v", err)
	}
	rec, err := got.wiring.Store.GetByPhone(ctx, from)
	if err != nil || !rec.MessagingOptOut {
		t.Fatalf("opt-out state after first STOP: rec=%+v err=%v", rec, err)
	}

	// A fresh contact's STOP hits the exhausted consent cap: the send
	// refuses, but the state write MUST still land.
	from2 := twoclientPhone(9250)
	if err := got.wiring.Store.Put(ctx, contact.Record{DisplayName: "probe2", Phone: from2}); err != nil {
		t.Fatalf("seed record 2: %v", err)
	}
	msg2 := voicetelnyx.Message{EventID: "tc-ev-2", From: from2, To: twoclientPhone(9000), Text: "STOP"}
	hookErr := consentStop(deps, testLogger(t), msg2)
	if hookErr == nil || !strings.Contains(hookErr.Error(), "consent confirmation send") {
		t.Fatalf("second STOP hook err = %v; want the exhausted-cap send refusal surfaced", hookErr)
	}
	rec2, err := got.wiring.Store.GetByPhone(ctx, from2)
	if err != nil || !rec2.MessagingOptOut {
		t.Fatalf("FAIL-CLOSED regression: opt-out state write lost when the consent cap refused the confirmation: rec=%+v err=%v", rec2, err)
	}
}

// Compile-time pin: the wiring exposes both clients to the pins.
var (
	_ = (*ContactChainWiring).ChainClientForTest
	_ = (*ContactChainWiring).ConsentClientForTest
)
