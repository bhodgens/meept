package daemon

// Pin for the R3-1 unknown-sender dedupe predicate (bughunt 2026-11-29).
//
// The production call sites are:
//
//	consentSend(d, log, from, text, "stop",  consentIsUnknown(d, from))
//	consentSend(d, log, from, text, "start", consentIsUnknown(d, from))
//
// consentIsUnknown must return TRUE for a sender with NO contact record —
// only then does consentSend consult StopStartThrottle and bound the
// unknown-number STOP/START storm to one billed confirmation per sender
// per 24h. An inverted predicate leaves the storm unthrottled and instead
// throttles known contacts (whose real dedupe is the record's opt-out
// flag, not the nonce window).
//
// NON-VACUITY: this test drives the EXACT call expression above through
// the real functions, with a real SQLite contact store standing in for
// the fake (an absent row yields the production-wrapped ErrUnknownContact,
// exactly what the fake returns) and a real 24h NonceStore standing in
// for the fake throttle. Reverting the predicate to !errors.Is makes the
// second unknown send pass and the second known send vanish — the test
// fails on BOTH halves of the invariant.

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/contact"
	"github.com/bhodgens/meept/internal/telnyx"
	voicetelnyx "github.com/bhodgens/meept/internal/voice/telnyx"
)

func TestSMSConsentUnknownPredicateBoundsStopStorm(t *testing.T) {
	contacts := openRplContacts(t)
	capture := newRplCapture(t)
	sender, err := telnyx.NewClient(capture.srv.URL,
		telnyx.WithAPIKey("gate-token"),
		telnyx.WithFromNumber(armingPhone(900)),
		telnyx.WithSendCaps(0, 200),     // bypass lane requires an armed cap
		telnyx.WithConsentReplyBypass()) // consent lane: arbitrary inbound numbers
	if err != nil {
		t.Fatalf("telnyx.NewClient: %v", err)
	}
	throttle := voicetelnyx.NewNonceStore(24*time.Hour, 1000)
	log := testLogger(t)
	d := consentReplyDeps{
		Contacts:          contacts,
		Sender:            sender,
		StopStartThrottle: throttle,
		StopReply:         "You have been unsubscribed.",
		Logger:            log,
	}

	unknownFrom := armingPhone(411) // never Put -> GetByPhone returns ErrUnknownContact
	knownFrom := armingPhone(412)   // seeded below -> GetByPhone returns nil

	// Preconditions on the doubles: the "unknown" store really yields the
	// production sentinel, and the "known" one really resolves a record.
	if _, err := contacts.GetByPhone(context.Background(), unknownFrom); !errors.Is(err, contact.ErrUnknownContact) {
		t.Fatalf("unknown sender lookup error = %v; want contact.ErrUnknownContact (fake precondition broken)", err)
	}
	if err := contacts.Put(context.Background(), contact.Record{Phone: knownFrom, DisplayName: "known sender"}); err != nil {
		t.Fatalf("seed known contact: %v", err)
	}
	if _, err := contacts.GetByPhone(context.Background(), knownFrom); err != nil {
		t.Fatalf("known sender lookup: %v", err)
	}

	// Direct predicate check (the function under test), then the
	// by-consequence drive through the production call expression.
	// t.Errorf (not Fatal) so a broken predicate still exercises the
	// by-consequence halves below — the red run then proves all three
	// facets of the contract, not just the first assertion reached.
	if !consentIsUnknown(d, unknownFrom) {
		t.Error("consentIsUnknown(unknown sender) = false; want true")
	}
	if consentIsUnknown(d, knownFrom) {
		t.Error("consentIsUnknown(known contact) = true; want false")
	}

	send := func(from string) {
		t.Helper()
		// Exact production call shape at sms_reply_glue.go:198 / :235.
		if err := consentSend(d, log, from, consentStopText(d.StopReply), "stop", consentIsUnknown(d, from)); err != nil {
			t.Fatalf("consentSend(%s): %v", from, err)
		}
	}

	// UNKNOWN: the first confirmation lands; the repeat inside the 24h
	// window is suppressed by the throttle (the storm bound).
	send(unknownFrom)
	if got := len(capture.record()); got != 1 {
		t.Fatalf("first unknown STOP sends = %d; want 1", got)
	}
	send(unknownFrom)
	if got := len(capture.record()); got != 1 {
		t.Fatalf("second unknown STOP within 24h sends = %d; want 1 (throttle must suppress); inverted predicate leaves the storm unthrottled", got)
	}

	// KNOWN: the unknown-sender throttle must never gate this path —
	// three successive confirmations all go through (record-flag dedupe
	// lives in consentStop, not here).
	for want := 2; want <= 4; want++ {
		send(knownFrom)
		if got := len(capture.record()); got != want {
			t.Fatalf("known contact send #%d: total sends = %d; want %d (known senders are never throttled by StopStartThrottle)", want-1, got, want)
		}
	}
}
