package voicechild

// Hosted-output resample pins (bughunt 2026-12-11, call-out): the omni
// hosted lane delivered the adapter's NegotiatedOutputRate() audio
// (24 kHz for qwen + gemini) UNRESAMPLED into the .out socket, which the
// call negotiated at 16 kHz (C2). Playing 24k samples at 16k stretches
// every hosted answer 1.5x and drops its pitch — "very slow/low pitch,
// sounds time shifted". The splice path resampled (omni_leg.go:1083) and
// the file header promised the same hop for the hosted lane (C-O6) —
// only the hosted lane missed it.
//
// Contract under pin:
//   - resampler wired + vendor rate != call rate -> the .out socket (and
//     the retention tee, documented as the EXACT bytes handed to .out)
//     carry the resampled stream: 24k input bursts of 2400 bytes yield
//     1600-byte output (2/3), ONE converter across the segment chain;
//   - no resampler wired -> passthrough with a WARN (degraded pitch is
//     better than silence; matches the pre-fix behavior for harnesses).

import (
	"io"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/voice/omni"
)

// ratioRS is a deterministic byte-ratio converter standing in for the
// jargo-backed seam: it emits floor(n*2/3) bytes rounded to whole
// samples through a pending buffer, carrying residue across reads (an
// odd vendor burst must not byte-slip the stream).
type ratioRS struct {
	mu      sync.Mutex
	src     io.Reader
	carry   []byte
	pending []byte
}

func testRatioResampler(src io.Reader, inRate, outRate int) (io.ReadCloser, error) {
	if inRate != 24000 || outRate != 16000 {
		panic("omni resample pin: unexpected rate pair")
	}
	return &ratioRS{src: src}, nil
}

func (r *ratioRS) Read(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for len(r.pending) == 0 {
		buf := make([]byte, 2400)
		n, err := r.src.Read(buf)
		if n > 0 {
			data := append(r.carry, buf[:n]...)
			out := len(data) * 2 / 3
			out -= out % 2 // whole s16le samples
			if out == 0 {
				r.carry = data
				continue
			}
			take := out * 3 / 2
			r.carry = append([]byte(nil), data[take:]...)
			r.pending = data[:out]
		}
		if err != nil {
			if len(r.carry) > 0 {
				r.carry = r.carry[:0] // truncated half-sample: discard
			}
			return 0, err
		}
	}
	n := copy(p, r.pending)
	r.pending = r.pending[n:]
	return n, nil
}

func (r *ratioRS) Close() error {
	if c, ok := r.src.(io.Closer); ok {
		return c.Close()
	}
	return nil
}

func omniRSWaitClosed(t *testing.T, p *pipeline) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		p.playMu.Lock()
		live := p.omniStream != nil
		p.playMu.Unlock()
		if !live {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("hosted stream never closed")
}

// Pin 1: with the seam wired, 60 ms of 24k audio (2880 bytes) lands on
// the 16k socket as 1920 resampled bytes, and the retention tee records
// the SAME resampled bytes. RED at HEAD: the socket got 2880 raw bytes.
func TestOmniHostedLaneResamplesVendorRate(t *testing.T) {
	const ccid = "omniresample"
	fake := newFakeChildLive(t, fakeChildLiveScenarioSetupOK)
	h := newOmniHarnessRaw(t, ccid, fake.baseURL(), 40)
	h.child.SetResampler(testRatioResampler)
	p := h.p
	// Enable the retention tee so both the socket bytes and the tee
	// contract are observable after the stream drains.
	p.playMu.Lock()
	dir := t.TempDir()
	f, err := os.Create(filepath.Join(dir, ccid+".raw"))
	p.omniRecPlay = f
	p.playMu.Unlock()
	if err != nil {
		t.Fatal(err)
	}

	burst := make([]byte, 2880)
	for i := range burst {
		burst[i] = byte(i)
	}
	p.omniDispatch(omni.Event{Kind: omni.EventAudioChunk, Audio: burst})
	omniRSWaitClosed(t, p)
	time.Sleep(200 * time.Millisecond) // let the reader drain + tee flush

	raw, err := os.ReadFile(filepath.Join(dir, ccid+".raw"))
	if err != nil {
		t.Fatalf("read tee: %v", err)
	}
	if len(raw) == 0 {
		t.Fatalf("tee empty: hosted burst never reached the lane")
	}
	if len(raw) == len(burst) {
		t.Fatalf("socket/tee got %d RAW vendor bytes (unresampled — RED): want 2/3 resampled", len(raw))
	}
	if len(raw) > 0 && len(raw)%2 != 0 {
		t.Fatalf("resampled stream not sample-aligned: %d bytes", len(raw))
	}
	// 2880 x 2/3 = 1920 (converter may flush slightly less at EOF, never
	// more than raw).
	if len(raw) < 1800 || len(raw) > 1920 {
		t.Fatalf("resampled size = %d bytes, want ~1920 (2880 x 16000/24000)", len(raw))
	}
}

// Pin 2: no seam wired -> bytes still flow (passthrough), never a drop.
func TestOmniHostedLanePassthroughWithoutResampler(t *testing.T) {
	const ccid = "omniresnil"
	fake := newFakeChildLive(t, fakeChildLiveScenarioSetupOK)
	h := newOmniHarnessRaw(t, ccid, fake.baseURL(), 40)
	// Harnesses never wire the seam (nil child.resampler) — this IS the
	// no-resampler posture.
	p := h.p
	p.playMu.Lock()
	dir := t.TempDir()
	f, err := os.Create(filepath.Join(dir, ccid+".raw"))
	p.omniRecPlay = f
	p.playMu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	burst := make([]byte, 2880)
	p.omniDispatch(omni.Event{Kind: omni.EventAudioChunk, Audio: burst})
	omniRSWaitClosed(t, p)
	time.Sleep(200 * time.Millisecond)
	raw, err := os.ReadFile(filepath.Join(dir, ccid+".raw"))
	if err != nil {
		t.Fatalf("read tee: %v", err)
	}
	if len(raw) != len(burst) {
		t.Fatalf("no-seam lane = %d bytes, want passthrough %d", len(raw), len(burst))
	}
}
