package tts

// player_fade_test.go - burst-edge fade guards and the crossfade-style
// handoff (clipping fix 2026-12-14).
//
// Byte-level forensics on a live local-call recording showed each burst
// is handed to oto at FULL PCM amplitude: a burst starting mid-phoneme is
// a hard attack (audible click at every burst edge), and overlapping
// bursts SUM in oto's mixer and can exceed device range (digital
// clipping). The fix:
//   - a 5 ms linear fade-in + 10 ms fade-out on every burst (in the
//     burst copy Play already makes - no extra allocation), and
//   - no explicit pause of the previous burst at handoff (the chop
//     regression stays fixed); the fades bound the overlap-sum window
//     instead.
//
// The readerCapture driver below captures the EXACT bytes the fake
// driver receives (what oto would play), so the ramp assertions run
// against the real output path, not a re-derived copy.

import (
	"bytes"
	"encoding/binary"
	"io"
	"testing"
)

// readerCapture is an audioDriver fake that records the reader handed to
// NewPlayer so the test can drain the exact bytes oto would consume.
type readerCapture struct {
	readers []io.Reader
}

func (d *readerCapture) NewPlayer(r io.Reader) burstPlayer {
	d.readers = append(d.readers, r)
	return &fakeBurst{}
}

func (d *readerCapture) Suspend() error { return nil }

// drainReaders reads each captured reader to EOF and returns the byte
// slices (s16le mono PCM, same rate as the PlaybackConfig).
func drainReaders(rs []io.Reader) [][]byte {
	out := make([][]byte, 0, len(rs))
	for _, r := range rs {
		var buf bytes.Buffer
		_, _ = io.Copy(&buf, r)
		out = append(out, buf.Bytes())
	}
	return out
}

// s16leSamples decodes little-endian int16 samples.
func s16leSamples(b []byte) []int16 {
	n := len(b) / 2
	out := make([]int16, n)
	for i := 0; i < n; i++ {
		out[i] = int16(binary.LittleEndian.Uint16(b[i*2 : i*2+2]))
	}
	return out
}

// constantBurst builds len(samples) s16le samples of the given amplitude.
func constantBurst(samples int, amp int16) []byte {
	b := make([]byte, samples*2)
	for i := 0; i < samples; i++ {
		binary.LittleEndian.PutUint16(b[i*2:], uint16(amp))
	}
	return b
}

func TestPlayFadesBurstEdges(t *testing.T) {
	d := &readerCapture{}
	withFakeDriver(t, d)
	p := NewAudioPlayer(PlaybackConfig{SampleRate: 16000})

	// 100 ms @16k, constant amplitude 8000.
	const (
		rate     = 16000
		amp      = int16(8000)
		nSamples = rate / 10
	)
	if err := p.Play(constantBurst(nSamples, amp)); err != nil {
		t.Fatalf("play: %v", err)
	}

	got := s16leSamples(drainReaders(d.readers)[0])
	if len(got) != nSamples {
		t.Fatalf("fade must not change the sample count: got %d want %d", len(got), nSamples)
	}

	// Fade-in: strictly non-decreasing across the ramp, first sample 0,
	// reaches full amplitude after burstFadeInMs.
	inN := rate * burstFadeInMs / 1000
	for i := 1; i < inN; i++ {
		if got[i] < got[i-1] {
			t.Fatalf("fade-in not monotonic at sample %d: %d < %d", i, got[i], got[i-1])
		}
	}
	if got[0] != 0 {
		t.Fatalf("first sample must be silent (fade-in from 0), got %d", got[0])
	}
	if got[inN] != amp {
		t.Fatalf("fade-in must reach full amplitude at sample %d, got %d", inN, got[inN])
	}

	// Middle: full amplitude untouched.
	mid := nSamples / 2
	if got[mid] != amp {
		t.Fatalf("mid-burst amplitude must be untouched, got %d want %d", got[mid], amp)
	}

	// Fade-out: last sample 0, monotonic down across the ramp; the
	// sample immediately BEFORE the window is still full amplitude (a
	// linear ramp over N window samples reaches amp*(N-1)/N at its top
	// edge, never amp itself).
	outN := rate * burstFadeOutMs / 1000
	if got[len(got)-1] != 0 {
		t.Fatalf("last sample must be silent (fade-out to 0), got %d", got[len(got)-1])
	}
	for i := len(got) - outN; i < len(got)-1; i++ {
		if got[i+1] > got[i] {
			t.Fatalf("fade-out not monotonic at sample %d: %d > %d", i+1, got[i+1], got[i])
		}
	}
	if got[len(got)-outN-1] != amp {
		t.Fatalf("sample before the fade-out window must stay full amplitude, got %d", got[len(got)-outN-1])
	}
}

func TestPlayFadeShortBurst(t *testing.T) {
	d := &readerCapture{}
	withFakeDriver(t, d)
	p := NewAudioPlayer(PlaybackConfig{SampleRate: 16000})

	// A burst far shorter than the fade windows fades as a whole: its
	// single sample ramps to (len/fadeLen)*amp < amp.
	if err := p.Play(constantBurst(1, 10000)); err != nil {
		t.Fatalf("play short burst: %v", err)
	}
	got := s16leSamples(drainReaders(d.readers)[0])
	if len(got) != 1 {
		t.Fatalf("short burst length must be preserved, got %d samples", len(got))
	}
	if got[0] >= 10000 {
		t.Fatalf("short burst must be faded (below full amp), got %d", got[0])
	}
}

func TestPlayZeroLengthBurstNoop(t *testing.T) {
	d := &readerCapture{}
	withFakeDriver(t, d)
	p := NewAudioPlayer(PlaybackConfig{SampleRate: 16000})

	// Empty bursts (nil or zero-length) are no-ops: no burst handed to
	// the driver. A 1-byte burst still reaches the driver (legacy
	// behavior pinned by player_recall_test.go, which plays 1-byte
	// bursts); only a WHOLE sample (>= 2 bytes) is decodable PCM for the
	// fade, which no-ops below that.
	if err := p.Play(nil); err != nil {
		t.Fatalf("play nil: %v", err)
	}
	if err := p.Play([]byte{}); err != nil {
		t.Fatalf("play empty: %v", err)
	}
	if len(d.readers) != 0 {
		t.Fatalf("zero-length burst must not reach the driver, got %d players", len(d.readers))
	}
	// Odd byte count: the trailing half-sample byte is not decodable PCM;
	// the fade operates on whole samples only. Must not panic.
	if err := p.Play([]byte{0x01}); err != nil {
		t.Fatalf("play odd byte: %v", err)
	}
	if len(d.readers) != 1 {
		t.Fatalf("1-byte burst keeps the legacy driver path, got %d players", len(d.readers))
	}
}

func TestPlayKeepsPreviousBurstLiveAtHandoff(t *testing.T) {
	// The chop-regression pin, re-pinned after the clipping fix: a new
	// burst must NOT pause the previous still-live one - paced real-time
	// audio splits at short internal gaps, and a per-handoff pause killed
	// the old tail (the 2026-11-09 regression, commit 1cfc360bf). The
	// clipping fix bounds the overlap sum with the fades instead.
	d := &fakeDriver{}
	withFakeDriver(t, d)
	p := NewAudioPlayer(PlaybackConfig{SampleRate: 16000})

	if err := p.Play(constantBurst(3200, 8000)); err != nil { // 200 ms burst
		t.Fatalf("play 1: %v", err)
	}
	first := d.created[0]
	if err := p.Play(constantBurst(3200, 8000)); err != nil {
		t.Fatalf("play 2: %v", err)
	}
	if first.pauseN != 0 || !first.playing {
		t.Fatalf("previous burst must stay live at handoff (no chop): pauseN=%d playing=%v", first.pauseN, first.playing)
	}
	if d.created[1].playN != 1 {
		t.Fatalf("new burst must play immediately (no sequential-start delay)")
	}
}

func TestFadeHelpersOddTrailingByte(t *testing.T) {
	// Direct unit pins on the helpers: a trailing byte that does not
	// decode to a whole sample must not be treated as amplitude data.
	buf := []byte{0x10, 0x27, 0x00} // 1 whole sample + 1 stray byte
	fadeBurstEdges(buf, 16000)
	if len(buf) != 3 {
		t.Fatalf("fade must not drop or add bytes, len=%d", len(buf))
	}
	// A buffer of ONLY a canonical WAV header (44 bytes, no data) must
	// not panic and must not rewrite the header bytes.
	hdr := NewWAVHeaderEquivalent(16000, 1, 0)
	fadeBurstEdges(hdr, 16000)
	if string(hdr[0:4]) != "RIFF" {
		t.Fatalf("header-only buffer must keep its header intact")
	}
	// A WAV-wrapped burst fades the DATA region, not the header.
	wav := NewWAVHeaderEquivalent(16000, 1, 4)
	wav = append(wav, constantBurst(2, 8000)...)
	fadeBurstEdges(wav, 16000)
	if string(wav[0:4]) != "RIFF" || string(wav[8:12]) != "WAVE" || string(wav[12:16]) != "fmt " {
		t.Fatalf("fade must not rewrite WAV header bytes")
	}
	data := wav[44:]
	if s := s16leSamples(data); s[0] != 0 || s[1] == 8000 {
		t.Fatalf("wav data must be fade-ramped: %v", s)
	}
}

// NewWAVHeaderEquivalent builds the canonical 44-byte header layout the
// piper path's WAV files carry (same byte layout as
// internal/voice.NewWAVHeader; re-declared here to keep the tts package
// dependency-free).
func NewWAVHeaderEquivalent(sampleRate, channels, dataLen int) []byte {
	h := make([]byte, 44)
	copy(h[0:4], "RIFF")
	copy(h[8:12], "WAVE")
	copy(h[12:16], "fmt ")
	return h
}
