package voicechild

// Issue #212 cascade + attach-ordering pins (hermetic, unit level).
//
// The defect shape under investigation: file-mode mic audio stops
// producing transcripts when the haru leg is attached. These pins lock
// the CHILD-side contract the defect shape depends on:
//
//	PIN A (TestFileModeTranscriptThroughAttachedLeg): the file-mode feed
//	  shape — paced mic chunks into <ccid>.in while the haru attach is
//	  STILL PENDING, with the leg installing MID-FEED — must not disturb
//	  the transcript lane: the STT session keeps receiving chunks and a
//	  final still dispatches a prompt. (The attach is async since H4:
//	  the fan-out and forwardPCM run while the attach goroutine is in
//	  flight.)
//	PIN B (TestFileModeTranscriptIdenticalWithoutAttach): the SAME feed
//	  with NO haru selectors behaves identically (the cascade regression
//	  row of issue #212's acceptance list, at unit level).
//
// Both pins drive the PRODUCTION pipeline (newPipeline -> start ->
// handleKeys -> constructProviders -> startTranscripts -> pumpAudioIn)
// the same way the live file-mode call does; only the STT is a recording
// fake and the haru engine a fake CA server (the committed harness).

import (
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/voiceframe"
)

// pacedFeedChunks writes n 640-byte L16@16k chunks to the daemon side of
// the mic pair at the file-mode pace (copyMicFile: 640 B / 20 ms).
func pacedFeedChunks(t *testing.T, micIn interface{ Write([]byte) (int, error) }, n int) {
	t.Helper()
	chunk := make([]byte, 640)
	for i := range chunk {
		chunk[i] = byte(i % 251)
	}
	for range n {
		if _, err := micIn.Write(chunk); err != nil {
			t.Fatalf("mic feed: %v", err)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// TestFileModeTranscriptThroughAttachedLeg is PIN A: attach pending at
// feed start, leg installed mid-feed, transcript still flows end to end.
func TestFileModeTranscriptThroughAttachedLeg(t *testing.T) {
	fake := fakeHaruServerNew(t)
	const ccid = "fmharu212"
	h := newHaruE2EHarnessNoKeys(t, ccid) // setup only: no keys yet

	// Feed starts BEFORE keys (the attach-gated defect shape): the pump
	// forwards into pcmCh while the transcript session is not yet bound
	// and the haru attach has not even been requested.
	feedDone := make(chan struct{})
	go func() {
		defer close(feedDone)
		pacedFeedChunks(t, h.micIn, 5) // 100 ms of paced audio
	}()

	// Keys land MID-FEED: providers construct, the STT session binds,
	// and the haru attach (async) begins while chunks are still flowing.
	sendRaw(t, h.conn, haruKeysLine(ccid, map[string]string{
		"haru_addr":        fake.addr(),
		"haru_temperature": "0.6",
	}))

	<-feedDone
	// The STT session bound exactly once and received the paced chunks.
	fakeHaruAwait(t, 10*time.Second, "STT session bound during attach", func() bool {
		return h.stt.streamCalls() == 1
	})
	fakeHaruAwait(t, 10*time.Second, "STT received the fed mic chunks", func() bool {
		return len(h.stt.gotChunks()) >= 3
	})
	// The leg attached (the gate condition of the defect shape)...
	fakeHaruAwait(t, 10*time.Second, "haru leg attached", func() bool {
		return fake.connCount() >= 1
	})
	// ...and a FINAL still dispatches the prompt (audio in -> transcript out).
	// Telemetry kinds (haru_leg_attached / haru_duck_* / haru_said) ride the
	// SAME FIFO around the prompt, and arrive asynchronously — so emit the
	// final FIRST, then pop frames until the prompt surfaces (bounded).
	h.stt.emit(Transcript{Text: "file mode heard this through the attach", Final: true})
	// The final aggregates into the confirm window (900 ms default) and the
	// fake engine streams haru_said telemetry per fed chunk, so pop frames
	// until the prompt surfaces — bounded by WALL CLOCK, not pop count.
	deadline := time.Now().Add(10 * time.Second)
	for {
		if time.Now().After(deadline) {
			t.Fatal("final prompt never dispatched within the bound")
		}
		h.d.mu.Lock()
		empty := len(h.d.queue) == 0
		h.d.mu.Unlock()
		if empty {
			time.Sleep(5 * time.Millisecond)
			continue
		}
		f := h.d.waitFrame(t)
		if f.Event == voiceframe.EventPrompt && f.Text == "file mode heard this through the attach" {
			if f.Last == nil || !*f.Last {
				t.Fatalf("final prompt last flag = %v, want true", f.Last)
			}
			return
		}
	}
}

// TestFileModeTranscriptIdenticalWithoutAttach is PIN B: the identical
// feed with NO haru selectors (cascade) must produce the same result —
// the cascade regression row, unit-level.
func TestFileModeTranscriptIdenticalWithoutAttach(t *testing.T) {
	fake := fakeHaruServerNew(t) // registered but NEVER dialed
	const ccid = "fmnoharu212"
	h := newHaruE2EHarness(t, ccid, haruKeysLine(ccid, nil)) // no haru_addr

	feedDone := make(chan struct{})
	go func() {
		defer close(feedDone)
		pacedFeedChunks(t, h.micIn, 5)
	}()
	<-feedDone

	fakeHaruAwait(t, 10*time.Second, "STT session bound", func() bool {
		return h.stt.streamCalls() == 1
	})
	fakeHaruAwait(t, 10*time.Second, "STT received the fed mic chunks", func() bool {
		return len(h.stt.gotChunks()) >= 3
	})
	sttFinal(t, h.d, h.stt, "cascade heard this identically")

	// And the leg never engaged: zero haru dials (O1 byte-identity).
	if n := fake.connCount(); n != 0 {
		t.Fatalf("no-haru call produced %d haru dial(s), want ZERO", n)
	}
}
