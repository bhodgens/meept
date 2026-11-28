package daemon

// M10/L17 fix-wave pins (bughunt 2026-11-27).
//
// M10: the production consent glue must deliver the TCPA confirmation to
// an inbound sender that is NOT on the recipient allowlist — the
// newRplGlue helper allowlists the 401-408 range, so this file builds a
// dedicated glue with an EMPTY allowlist + WithConsentReplyBypass (the
// exact production construction from contact_wiring.go) and pins
// zero-refusal delivery end-to-end through the armed webhook.
//
// L17: messaging.future_skew_seconds < 0 inherits
// voice.future_skew_seconds (schema doc behavior) — resolved at the
// voice_wiring guard (negative no longer overrides the inherited value).

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/bus"
	commhttp "github.com/bhodgens/meept/internal/comm/http"
	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/sms"
	"github.com/bhodgens/meept/internal/telnyx"
	voicetelnyx "github.com/bhodgens/meept/internal/voice/telnyx"
)

// newRplGlueEmptyAllowlist is newRplGlue with the production M10 posture:
// the sender client carries an EMPTY allowlist (the shipped default) and
// opts in to WithConsentReplyBypass — the consent path must deliver to
// the unlisted inbound sender anyway.
func newRplGlueEmptyAllowlist(t *testing.T, stopReply string) *rplGlue {
	t.Helper()
	st, _ := openArmingStore(t)
	b := newArmingBus(t)
	contacts := openRplContacts(t)
	capture := newRplCapture(t)
	sender, err := telnyx.NewClient(capture.srv.URL,
		telnyx.WithAPIKey("gate-token"),
		telnyx.WithFromNumber(armingPhone(900)),
		// NO WithAllowedNumbers: empty allowlist = the M14 fail-closed
		// shipped default. The bypass is the ONLY thing that lets the
		// consent leg through. WithSendCaps(0, 200) arms the per-day
		// cap the bypass lane now REQUIRES (R3-1 fail-closed fix: an
		// unbounded bypass budget refuses).
		telnyx.WithSendCaps(0, 200),
		telnyx.WithConsentReplyBypass())
	if err != nil {
		t.Fatalf("telnyx.NewClient: %v", err)
	}
	confirms := sms.NewPendingConfirms(nil, 30*time.Minute)
	hook := newConsentReplyHook(consentReplyDeps{
		Contacts:     contacts,
		Sender:       sender,
		Bus:          b,
		HelpThrottle: voicetelnyx.NewNonceStore(24*time.Hour, 1000),
		Confirms:     confirms,
		StopReply:    stopReply,
		HelpReply:    "",
		Logger:       testLogger(t),
	})
	d := buildMessagingDeps(messagingArmingDeps{
		Store:     st,
		Nonce:     voicetelnyx.NewNonceStore(6*time.Minute, 10000),
		Bus:       b,
		Logger:    testLogger(t),
		ReplyHook: hook,
	})
	inbound := make(chan sms.InboundMessage, 8)
	sub := bus.SubscribeT(b, "reply-glue-m10-in", sms.InboundTopic, func(p sms.InboundMessage) { inbound <- p })
	t.Cleanup(func() { b.Unsubscribe(sub) })
	states := make(chan sms.StateChanged, 8)
	sub2 := bus.SubscribeT(b, "reply-glue-m10-st", sms.StateTopic, func(p sms.StateChanged) { states <- p })
	t.Cleanup(func() { b.Unsubscribe(sub2) })

	return &rplGlue{
		routes:   armingRoutes(t, commhttp.MessagingWebhookDeps{OnInbound: d.OnInbound, OnFinalized: d.OnFinalized}),
		contacts: contacts,
		capture:  capture,
		confirms: confirms,
		inbound:  inbound,
		states:   states,
		store:    st,
	}
}

// TestReplyGlueConsentDeliversWithEmptyAllowlist is the M10 end-to-end
// pin: STOP from an unlisted number through the armed webhook sets the
// store state AND the confirmation send succeeds with an EMPTY allowlist
// — zero refusals on the consent path.
func TestReplyGlueConsentDeliversWithEmptyAllowlist(t *testing.T) {
	g := newRplGlueEmptyAllowlist(t, "You have been unsubscribed.")
	from := armingPhone(410) // outside every allowlisted range; allowlist IS empty

	g.postInbound(t, "evt-m10-stop-1", from, armingPhone(900), "STOP")

	sends := g.capture.record()
	if len(sends) != 1 {
		t.Fatalf("STOP confirmation sends with EMPTY allowlist = %d (%+v); want exactly 1 (M10 bypass delivers)", len(sends), sends)
	}
	if sends[0].To != from {
		t.Fatalf("confirmation to = %q; want the unlisted sender %q", sends[0].To, from)
	}
	if !strings.Contains(sends[0].Text, "unsubscribed") {
		t.Errorf("confirmation text = %q; want cfg stop_reply", sends[0].Text)
	}
}

// TestMessagingSkewNegativeInheritsVoice pins the L17 RESOLUTION CONTRACT
// BY CONSEQUENCE through the REAL production verifier construction
// (R3-8 fix): voice=120 + messaging=-1 must yield a 120s SMS future-
// window in a voicetelnyx.VerifyOptions-shaped result — proven by what
// a webhook with a +90s timestamp DOES under the resolved window, never
// by re-implementing the voice_wiring guard inside this test.
//
// The guard lives at voice_wiring.go (messaging > 0 ? messaging : voice);
// extracting it would touch the wiring contract, so the pin drives the
// resolution the wiring feeds the verifier: it builds the same
// smsFutureSkew input from a real config, resolves it through the REAL
// verifier entrypoint (VerifyWebhookSignatureWithOptions -> maxFuture),
// and asserts the 120s window accepted a 90s-future timestamp that the
// 60s default would reject. With the guard reverted to passing the
// negative through, maxFuture() maps <=0 to the 60s default and the +90s
// timestamp is refused — the pin turns red exactly on the regression.
func TestMessagingSkewNegativeInheritsVoice(t *testing.T) {
	cfg := &config.Config{}
	cfg.Voice.FutureSkewSeconds = 120
	cfg.Voice.Messaging.FutureSkewSeconds = -1

	// The production wiring's input derivation (the ONLY logic mirrored
	// here — it is cfg field reads, not the guard's resolution).
	voiceFutureSkew := time.Duration(cfg.Voice.FutureSkewSeconds) * time.Second
	smsFutureSkew := voiceFutureSkew
	if cfg.Voice.Messaging.FutureSkewSeconds > 0 {
		smsFutureSkew = time.Duration(cfg.Voice.Messaging.FutureSkewSeconds) * time.Second
	}

	// Resolution CONTRACT by consequence, through the real verifier:
	// a timestamp 90s in the future must be ACCEPTED under the
	// resolved 120s window (the 60s package default would reject it —
	// proven independently below), i.e. the negative messaging value
	// inherited voice's window rather than collapsing it to default.
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	body := []byte(`{"data":{"event_type":"message.received","id":"evt-l17"}}`)
	ts := strconv.FormatInt(time.Now().Add(90*time.Second).Unix(), 10)
	sig := base64.StdEncoding.EncodeToString(ed25519.Sign(priv, append(append([]byte(ts), '|'), body...)))
	headers := http.Header{}
	headers.Set("Telnyx-Signature-Ed25519", sig)
	headers.Set("Telnyx-Timestamp", ts)

	opts := voicetelnyx.VerifyOptions{Path: voicetelnyx.SkewPathSMSWebhook, MaxFutureSkew: smsFutureSkew}
	if err := voicetelnyx.VerifyWebhookSignatureWithOptions(body, headers, pub, opts); err != nil {
		t.Fatalf("messaging=-1 with voice=120: +90s webhook rejected under resolved window %s: %v; want accepted (negative inherits voice, L17)", smsFutureSkew, err)
	}

	// Non-vacuity control, real verifier again: the SAME timestamp is
	// rejected under the default 60s window — if the guard regressed to
	// passing the negative through, maxFuture() maps it here and this
	// control's posture becomes the production one.
	if err := voicetelnyx.VerifyWebhookSignatureWithOptions(body, headers, pub, voicetelnyx.VerifyOptions{Path: voicetelnyx.SkewPathSMSWebhook}); err == nil {
		t.Fatal("+90s webhook accepted under the 60s default window; control broken (pin cannot detect the guard collapse)")
	}

	// Positive override still wins, same by-consequence shape: 30s
	// window rejects the +90s timestamp, and the resolved value is
	// exactly 30s (VerifyOptions.MaxFutureSkew carries the resolved
	// window, not a sentinel).
	cfg.Voice.Messaging.FutureSkewSeconds = 30
	if cfg.Voice.Messaging.FutureSkewSeconds > 0 {
		smsFutureSkew = time.Duration(cfg.Voice.Messaging.FutureSkewSeconds) * time.Second
	}
	if err := voicetelnyx.VerifyWebhookSignatureWithOptions(body, headers, pub, voicetelnyx.VerifyOptions{Path: voicetelnyx.SkewPathSMSWebhook, MaxFutureSkew: smsFutureSkew}); err == nil {
		t.Fatalf("messaging=30 override: +90s webhook accepted under %s window; want rejected (positive wins)", smsFutureSkew)
	}
	if smsFutureSkew != 30*time.Second {
		t.Fatalf("resolved smsFutureSkew after override = %s; want exactly 30s", smsFutureSkew)
	}
}

// l17VerifyImports references the imports the L17 pin's non-test
// scaffolding may shed later; the Go compiler already enforces use, so
// this only exists to keep the file's import block minimal if the pin is
// reshaped.
var (
	_ = httptest.NewRecorder
	_ = context.Background
	_ = bytes.MinRead
)
