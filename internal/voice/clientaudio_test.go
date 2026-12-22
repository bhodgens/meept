package voice

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/sysutil"
)

// fakePlayer records Play calls and honors Clear.
type fakePlayer struct {
	bursts [][]byte
	playN  int
	closed bool
}

func (f *fakePlayer) Play(b []byte) error {
	f.playN++
	f.bursts = append(f.bursts, append([]byte(nil), b...))
	return nil
}
func (f *fakePlayer) Clear() { f.bursts = nil }
func (f *fakePlayer) Close() { f.closed = true }

func wavHeader(pcmLen int) []byte {
	return NewWAVHeader(16000, 1, pcmLen)
}

func TestWAVHeaderShape(t *testing.T) {
	pcm := bytes.Repeat([]byte{0x01, 0x02}, 160) // 320 bytes = 10ms @16k mono s16
	h := wavHeader(len(pcm))
	if len(h) != 44 {
		t.Fatalf("want 44-byte header, got %d", len(h))
	}
	if string(h[0:4]) != "RIFF" || string(h[8:12]) != "WAVE" {
		t.Fatalf("missing RIFF/WAVE magic: %v", h[0:12])
	}
	if string(h[36:40]) != "data" {
		t.Fatalf("missing data chunk id: %v", h[36:40])
	}
	// data size == pcmLen (little endian, last 4 bytes)
	want := uint32(len(pcm)) //nolint:gosec // G115: test WAV data-length; pcm is bounded by the fixture
	got := uint32(h[40]) | uint32(h[41])<<8 | uint32(h[42])<<16 | uint32(h[43])<<24
	if got != want {
		t.Fatalf("data size %d, want %d", got, want)
	}
}

func TestSpeakerSinkBurst(t *testing.T) {
	fp := &fakePlayer{}
	sink := NewSpeakerSink(fp, 50*time.Millisecond)
	if _, err := sink.Write([]byte("pcm-pcm")); err != nil {
		t.Fatalf("write: %v", err)
	}
	if err := sink.Flush(); err != nil {
		t.Fatalf("flush: %v", err)
	}
	if fp.playN != 1 {
		t.Fatalf("want 1 play after flush, got %d", fp.playN)
	}
	if got := fp.bursts[0]; !bytes.Equal(got, []byte("pcm-pcm")) {
		t.Fatalf("burst is not raw pcm: %d bytes %q", len(got), got)
	}
	time.Sleep(60 * time.Millisecond)
	if _, err := sink.Write([]byte("more")); err != nil {
		t.Fatalf("write 2: %v", err)
	}
	if err := sink.Flush(); err != nil {
		t.Fatalf("flush 2: %v", err)
	}
	if fp.playN != 2 {
		t.Fatalf("want 2 plays, got %d", fp.playN)
	}
	if _, err := sink.Write([]byte("pending")); err != nil {
		t.Fatalf("write 3: %v", err)
	}
	sink.Clear()
	if err := sink.Flush(); err != nil {
		t.Fatalf("flush 3: %v", err)
	}
	if fp.playN != 2 {
		t.Fatalf("clear must drop pending burst: playN=%d", fp.playN)
	}
	sink.Close()
	if !fp.closed {
		t.Fatalf("close must close the player seam")
	}
}

func TestSpeakerSinkZeroPlayer(t *testing.T) {
	sink := NewSpeakerSink(nil, time.Second)
	if _, err := sink.Write([]byte("x")); err != nil {
		t.Fatalf("write: %v", err)
	}
	if err := sink.Flush(); err != nil {
		t.Fatalf("flush: %v", err)
	}
}

func TestRawMicCaptureFileMode(t *testing.T) {
	pcm := bytes.Repeat([]byte{0x07, 0x08}, 100)
	wav := append(wavHeader(len(pcm)), pcm...)
	path := t.TempDir() + "/in.wav"
	if err := os.WriteFile(path, wav, 0o600); err != nil {
		t.Fatalf("write wav: %v", err)
	}
	cap, err := NewRawMicCapture(path, "")
	if err != nil {
		t.Fatalf("capture: %v", err)
	}
	defer cap.Close()
	got, err := io.ReadAll(cap)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if !bytes.Equal(got, pcm) {
		t.Fatalf("want raw pcm, got %d bytes with prefix %v", len(got), got[:min(4, len(got))])
	}
}

func TestRawMicCaptureFileModeRefusesWrongWavFormat(t *testing.T) {
	pcm := bytes.Repeat([]byte{0x03, 0x04}, 80)

	// Build a canonical 44-byte header with arbitrary fmt fields.
	// NewWAVHeader only emits PCM/mono/16k, so malformed variants are
	// patched in over the canonical layout (audioFormat@20, channels@22,
	// sampleRate@24).
	build := func(tag uint16, channels uint16, rate uint32) string {
		h := wavHeader(len(pcm))
		binary.LittleEndian.PutUint16(h[20:22], tag)
		binary.LittleEndian.PutUint16(h[22:24], channels)
		binary.LittleEndian.PutUint32(h[24:28], rate)
		path := filepath.Join(t.TempDir(), "in.wav")
		if err := os.WriteFile(path, append(h, pcm...), 0o600); err != nil {
			t.Fatalf("write wav: %v", err)
		}
		return path
	}
	cases := []struct {
		name             string
		tag              uint16
		channels         uint16
		rate             uint32
		wantErrmicFormat bool
	}{
		{name: "8k mono pcm", tag: 1, channels: 1, rate: 8000, wantErrmicFormat: true},
		{name: "16k stereo pcm", tag: 1, channels: 2, rate: 16000, wantErrmicFormat: true},
		{name: "16k mono float32", tag: 3, channels: 1, rate: 16000, wantErrmicFormat: true},
		{name: "valid 16k mono s16le pcm", tag: 1, channels: 1, rate: 16000},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := build(tc.tag, tc.channels, tc.rate)
			cap, err := NewRawMicCapture(path, "")
			if tc.wantErrmicFormat {
				if err == nil {
					cap.Close() //nolint:errcheck // test cleanup
					t.Fatalf("want ErrMicFormat, got nil error")
				}
				if !errors.Is(err, ErrMicFormat) {
					t.Fatalf("want ErrMicFormat wrap, got %v", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("valid 16k mono capture: %v", err)
			}
			defer cap.Close()
			got, rerr := io.ReadAll(cap)
			if rerr != nil {
				t.Fatalf("read: %v", rerr)
			}
			if !bytes.Equal(got, pcm) {
				t.Fatalf("want raw pcm, got %d bytes", len(got))
			}
		})
	}
}

func TestRawMicCaptureMalformedHeaderKeepsLegacyPassThrough(t *testing.T) {
	// No RIFF/WAVE/fmt magic at the canonical offsets: legacy behavior
	// keeps the raw file (extension chunks / non-standard layouts).
	pcm := bytes.Repeat([]byte{0x05, 0x06}, 40)
	blob := append([]byte("NOTAWAVEFONTMAT"), pcm...)
	path := filepath.Join(t.TempDir(), "in.wav")
	if err := os.WriteFile(path, blob, 0o600); err != nil {
		t.Fatalf("write blob: %v", err)
	}
	cap, err := NewRawMicCapture(path, "")
	if err != nil {
		t.Fatalf("malformed header must keep legacy pass-through, got %v", err)
	}
	defer cap.Close()
	got, rerr := io.ReadAll(cap)
	if rerr != nil {
		t.Fatalf("read: %v", rerr)
	}
	// Legacy behavior strips the 44-byte canonical header regardless of
	// its contents; the tail passes through unvalidated.
	if want := blob[44:]; !bytes.Equal(got, want) {
		t.Fatalf("want %d-byte tail, got %d bytes", len(want), len(got))
	}
}

func TestRawMicCaptureMissingFile(t *testing.T) {
	if _, err := NewRawMicCapture("/nonexistent/x.wav", ""); err == nil {
		t.Fatalf("want error for missing file")
	}
}

func TestRawMicCaptureSymbolicInputRejected(t *testing.T) {
	src := t.TempDir() + "/src.wav"
	srcRaw := []byte{0x01, 0x02, 0x03, 0x04, 0x05, 0x06, 0x07, 0x08}
	wav := append(wavHeader(len(srcRaw)), srcRaw...)
	if werr := os.WriteFile(src, wav, 0o600); werr != nil {
		t.Fatalf("write src: %v", werr)
	}
	link := t.TempDir() + "/link.wav"
	if lerr := os.Symlink(src, link); lerr != nil {
		t.Skipf("symlink unsupported on %s", runtime.GOOS)
	}
	_, lerr := NewRawMicCapture(link, "")
	if lerr == nil {
		t.Fatalf("want error for symlink input, got nil")
	}
	if !strings.Contains(lerr.Error(), "symlink input not allowed") {
		t.Fatalf("want symlink-rejection error, got %v", lerr)
	}
	cap, serr := NewRawMicCapture(src, "")
	if serr != nil {
		t.Fatalf("src capture: %v", serr)
	}
	defer cap.Close()
	got2, rerr := io.ReadAll(cap)
	if rerr != nil {
		t.Fatalf("read src: %v", rerr)
	}
	if len(got2) != len(srcRaw) {
		t.Fatalf("want %d raw bytes, got %d", len(srcRaw), len(got2))
	}
}

func TestRawMicCaptureLiveUnsupportedOnLinux(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("linux-only refusal check")
	}
	_, err := NewRawMicCapture("", "")
	if err == nil || !strings.Contains(err.Error(), "mic capture unsupported on linux") {
		t.Fatalf("want named GOOS refusal, got %v", err)
	}
	if !strings.Contains(err.Error(), "--in") {
		t.Fatalf("refusal must name the --in fallback: %v", err)
	}
}

func TestRawMicCaptureCtxCancelKillsFFmpeg(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("darwin-only: avfoundation pipe path")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	cap, err := newRawMicCaptureCtx(ctx, "")
	if err != nil {
		cancel()
		t.Skipf("no mic/ffmpeg on this host: %v", err)
	}
	cancel()
	if err := cap.Close(); err != nil {
		t.Logf("close: %v", err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		cap.mu.Lock()
		cmd := cap.cmd
		cap.mu.Unlock()
		if cmd == nil || cmd.Process == nil {
			break
		}
		// Zombie-aware (issue #267): Signal(0) succeeds on the killed
		// ffmpeg's unreaped zombie (its reaper lives behind cap.Close's
		// cmd.Wait), so a bare probe reads a dead child as an orphan.
		if err := cmd.Process.Signal(syscall.Signal(0)); err != nil || !sysutil.ProcessAlive(cmd.Process) {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	cap.mu.Lock()
	cmd := cap.cmd
	cap.mu.Unlock()
	if cmd != nil && cmd.Process != nil {
		if err := cmd.Process.Signal(syscall.Signal(0)); err == nil && sysutil.ProcessAlive(cmd.Process) {
			t.Fatalf("ffmpeg survived ctx cancel (orphan)")
		}
	}
	_ = exec.Command
	_ = errors.Is
}
