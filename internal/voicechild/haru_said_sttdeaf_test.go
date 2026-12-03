package voicechild

// haru_said_sttdeaf_test.go — the child-side half of the voice
// speaker-attribution improvement: (1) Haru's self-text stream relays
// as ADDITIVE haru_said C1 frames (trimmed, non-empty) so the daemon
// ring can render "[haru] said:"; (2) the permanent STT-open failure
// rides an ADDITIVE stt_deaf C1 frame so the operator feed surfaces
// "STT UNAVAILABLE (deaf call):". Both are old-daemon-safe by the
// unknown-event tolerance: an old daemon drops them silently.
//
// UNTAGGED (bughunt 2026-11-30 RG3-H2): the haru rows previously rode
// //go:build e2e INSIDE internal/voicechild/, a tag no make target
// compiles (every -tags e2e target scopes ./e2e/ only). They now run
// in the plain `go test ./internal/voicechild/` tier; the stt_deaf row
// always rode the plain transcript harness.

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/voiceframe"
)

// TestHaruSelfTextRelaysHaruSaidFrame: the fake CA server's per-frame
// text events (fakeHaruText) surface on the daemon seam as haru_said
// frames carrying the trimmed text. Drives the REAL registered adapter
// over the fake dialogue (the same shape the duck pins use).
func TestHaruSelfTextRelaysHaruSaidFrame(t *testing.T) {
	fake := fakeHaruServerNew(t)
	const ccid = "harusaid"
	h := newHaruE2EHarness(t, ccid, haruKeysLine(ccid, map[string]string{
		"haru_addr":        fake.addr(),
		"haru_temperature": "0.6",
	}))
	// Feed real audio so the dialogue advances: each binary frame
	// answers with one text event (fakeHaruText) + one audio chunk.
	chunk := make([]byte, haruChunkBytes)
	for i := range chunk {
		chunk[i] = byte(i % 7)
	}
	for range 3 {
		if _, err := h.micIn.Write(chunk); err != nil {
			t.Fatalf("mic feed: %v", err)
		}
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		h.d.mu.Lock()
		found := false
		for _, f := range h.d.queue {
			if f.Event == voiceframe.EventHaruSaid {
				found = true
				if got := f.Text; got != fakeHaruText {
					h.d.mu.Unlock()
					t.Fatalf("haru_said text = %q, want %q (trimmed self-text)", got, fakeHaruText)
				}
				if f.CallID != ccid {
					h.d.mu.Unlock()
					t.Fatalf("haru_said call_id = %q, want %q", f.CallID, ccid)
				}
			}
		}
		h.d.mu.Unlock()
		if found {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("no haru_said frame on the daemon seam within the bound (self-text relay not wired)")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// TestSttDeafFrameOnPermanentFailure extends the alwaysFailSTT pin: the
// deaf log is accompanied by an stt_deaf frame on the daemon seam whose
// Reason carries the last open error. An old daemon has no routeFrame
// case for it and drops it silently (back-compat by absence).
func TestSttDeafFrameOnPermanentFailure(t *testing.T) {
	restore := pushFastRetryDelay(t)
	defer restore()

	const ccid = "rtdeaf"
	logger := newCaptureLogger()
	dir := shortTempDir(t)
	d := newFakeDaemon(t, dir)
	d.listenPair(ccid)
	child := New(ChildConfig{
		TextSocketPath: dir + "/t.sock",
		AudioDir:       dir,
		TokenReader:    strings.NewReader("tok\n"),
		Logger:         logger.logger(),
	})
	f := &alwaysFailSTT{}
	child.SetProviderFactories(
		func(cfg ProviderConfig, key string) (STTProvider, error) { return f, nil },
		func(cfg ProviderConfig, key string) (TTSProvider, error) { return stubTTS{}, nil },
	)
	runDone := make(chan error, 1)
	go func() { runDone <- child.Run(context.Background()) }()
	childConn := d.serveText()
	t.Cleanup(func() {
		_ = childConn.Close()
		select {
		case err := <-runDone:
			if err != nil {
				t.Errorf("Run returned error on close: %v", err)
			}
		case <-time.After(testPollDeadline):
			t.Errorf("Run did not return after socket close")
		}
	})
	d.sendLine(childConn, voiceframe.Frame{CallID: ccid, Event: voiceframe.EventSetup, Codec: "L16", SampleRate: 16000})
	in, out := d.acceptAll(ccid)
	defer func() { _ = in.Close() }()
	defer func() { _ = out.Close() }()
	waitFor(t, func() bool { return child.pipelineCount() == 1 })
	sendRaw(t, childConn, `{"call_id":"`+ccid+`","event":"keys","stt_key":"k","tts_key":"k"}`)

	// Bounded: exactly sttOpenAttempts Stream calls, then the deaf log
	// AND the stt_deaf frame.
	waitFor(t, func() bool {
		f.mu.Lock()
		defer f.mu.Unlock()
		return f.calls >= sttOpenAttempts
	})
	// The deaf WARN is logged after the last Speak attempt settles, which
	// can lag the call count under load - wait for the log line itself
	// rather than asserting it immediately after the count check.
	waitFor(t, func() bool {
		return logger.contains("stt stream open permanently failed")
	})
	deadline := time.Now().Add(testPollDeadline)
	for {
		d.mu.Lock()
		found := false
		for _, fr := range d.queue {
			if fr.Event == voiceframe.EventSttDeaf {
				found = true
				if fr.CallID != ccid {
					d.mu.Unlock()
					t.Fatalf("stt_deaf call_id = %q, want %q", fr.CallID, ccid)
				}
				if fr.Reason == "" {
					d.mu.Unlock()
					t.Fatal("stt_deaf Reason empty, want the last open error text")
				}
				if !strings.Contains(fr.Reason, "permanent stt open failure") {
					d.mu.Unlock()
					t.Fatalf("stt_deaf Reason = %q, want the provider error text", fr.Reason)
				}
			}
		}
		d.mu.Unlock()
		if found {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("no stt_deaf frame on the daemon seam after the deaf log (emitter not wired)")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// TestHaruSaidEmptyTextNotRelayed: a whitespace-only self-text segment
// produces NO haru_said frame (the trimmed-empty refusal).
func TestHaruSaidEmptyTextNotRelayed(t *testing.T) {
	fake := fakeHaruServerNewWhitespaceText(t)
	const ccid = "harusaidempty"
	h := newHaruE2EHarness(t, ccid, haruKeysLine(ccid, map[string]string{
		"haru_addr":        fake.addr(),
		"haru_temperature": "0.6",
	}))
	chunk := make([]byte, haruChunkBytes)
	for range 3 {
		if _, err := h.micIn.Write(chunk); err != nil {
			t.Fatalf("mic feed: %v", err)
		}
	}
	// Give the dialogue a real beat for the text events to arrive and be
	// refused, then assert none relayed.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if !strings.Contains(h.capLog.everything(), "haru self-text observed") {
			time.Sleep(20 * time.Millisecond)
			continue
		}
		break
	}
	h.d.mu.Lock()
	defer h.d.mu.Unlock()
	for _, f := range h.d.queue {
		if f.Event == voiceframe.EventHaruSaid {
			t.Fatalf("whitespace-only self-text relayed a haru_said frame: %+v", f)
		}
	}
}

// fakeHaruServerNewWhitespaceText is the fake server variant whose text
// events are whitespace-only (the trimmed-empty refusal fixture).
func fakeHaruServerNewWhitespaceText(t *testing.T) *fakeHaruServer {
	t.Helper()
	s := fakeHaruServerNew(t)
	s.whitespaceText = true
	return s
}
