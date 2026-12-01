package main

// voice_local_record_test.go - leaf 02 (C2) pins on the live-local
// speaker chain:
//
//   1. warm-before-dial ORDER: the silent 20 ms burst must reach the
//      player BEFORE the .out socket is dialed (lazy oto context init
//      ate the first ~150 ms of the greeting on live call
//      local-496a3fd0d2ab3fc6; the monitor's twin was
//      link-d52f032b6e010882). setupLiveSpeaker takes fake player +
//      fake dial seams so the order is observable headlessly.
//   2. the recorder tee: warm-up bytes NEVER enter the .raw
//      (skip-first, monitor convention), real drain bytes do in exact
//      order, and teardownLiveSpeaker closes the recorder file only
//      after the drain goroutine returned.
//   3. --record flag validation: refused in file mode (--in/--out),
//      live mode creates the DIR, unset = zero side effect.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/voice"
)

// seqPlayer is the ordered fake for these tests: it appends every Play
// burst under its own mutex, and the fake dial seam appends to the SAME
// event log (shared seq), so a "warm play precedes dial" assertion is
// race-free. (voice_link_test.go's fakePlayer has no event ordering and
// no error injection, hence this sibling.)
type seqPlayer struct {
	seq *playSeq
	err error // when set, Play returns it (cold-device simulation)
}

func (p *seqPlayer) Play(burst []byte) error {
	if p.err != nil {
		return p.err
	}
	p.seq.event("play:" + strconv.Itoa(len(burst)))
	cp := append([]byte(nil), burst...)
	p.seq.mu.Lock()
	p.seq.bursts = append(p.seq.bursts, cp)
	p.seq.mu.Unlock()
	return nil
}
func (p *seqPlayer) Clear() {}
func (p *seqPlayer) Close() {
	p.seq.mu.Lock()
	defer p.seq.mu.Unlock()
	p.seq.closes++
}

// playSeq is the shared event log between the fake player and the fake
// dial seam.
type playSeq struct {
	mu     sync.Mutex
	events []string
	bursts [][]byte
	closes int
}

func (s *playSeq) event(e string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.events = append(s.events, e)
}

func (s *playSeq) snapshot() ([]string, [][]byte, int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.events...), append([][]byte(nil), s.bursts...), len(s.bursts)
}

// fakeSpeakerDial returns a dial seam that dials NOTHING real: it hands
// back one end of an in-memory net.Pipe (the "socket" the drain reads)
// and the other end for the test to feed bytes into. The dial's position
// in the event log is the point of the seam.
func fakeSpeakerDial(seq *playSeq, fed *net.Conn) func(network, addr string) (net.Conn, error) {
	return func(network, addr string) (net.Conn, error) {
		seq.event("dial:" + network + " " + addr)
		drainSide, feedSide := net.Pipe()
		*fed = feedSide
		return drainSide, nil
	}
}

// isZero reports whether b is all-zero bytes (the warm burst must be silent).
func isZero(b []byte) bool { return len(bytes.TrimLeft(b, "\x00")) == 0 }

// ---------------------------------------------------------------------------
// 1. warm-before-dial order
// ---------------------------------------------------------------------------

func TestSetupLiveSpeakerWarmsBeforeDial(t *testing.T) {
	t.Parallel()
	seq := &playSeq{}
	var feed net.Conn
	open := voiceLocalOpenResult{CallID: "local-test1", OutPath: "/no/such/sock"}

	lspk, err := setupLiveSpeaker(open, "secretary", "",
		func() voice.Player { return &seqPlayer{seq: seq} },
		fakeSpeakerDial(seq, &feed))
	if err != nil {
		t.Fatalf("setupLiveSpeaker: %v", err)
	}
	defer teardownLiveSpeaker(lspk, closedChan())

	events, bursts, n := seq.snapshot()
	if len(events) < 2 {
		t.Fatalf("events = %v, want warm play then dial", events)
	}
	if events[0] != "play:"+strconv.Itoa(liveWarmBurstBytes) {
		t.Fatalf("first event = %q, want the %d B silent warm-up burst", events[0], liveWarmBurstBytes)
	}
	if !strings.HasPrefix(events[1], "dial:") {
		t.Fatalf("dial must FOLLOW the warm-up (open-truncation regression): events = %v", events)
	}
	if n != 1 || !isZero(bursts[0]) {
		t.Fatalf("bursts = %v, want exactly one all-zero %d B warm burst", bursts, liveWarmBurstBytes)
	}
	if lspk.rec != nil {
		t.Fatal("recorder must be nil with --record off (zero behaviour change)")
	}
}

func TestSetupLiveSpeakerWarmFailureNeverDials(t *testing.T) {
	t.Parallel()
	seq := &playSeq{}
	var feed net.Conn
	want := errors.New("no audio device")
	open := voiceLocalOpenResult{CallID: "local-test2", OutPath: "/no/such/sock"}

	_, err := setupLiveSpeaker(open, "secretary", "",
		func() voice.Player { return &seqPlayer{seq: seq, err: want} },
		fakeSpeakerDial(seq, &feed))
	if !errors.Is(err, want) {
		t.Fatalf("warm failure = %v, want wrapped %v", err, want)
	}
	events, _, _ := seq.snapshot()
	for _, e := range events {
		if strings.HasPrefix(e, "dial:") {
			t.Fatalf("a cold player must NEVER dial (the defect this pins): events = %v", events)
		}
	}
}

// ---------------------------------------------------------------------------
// 2. the --record tee on the live local leg
// ---------------------------------------------------------------------------

func TestSetupLiveSpeakerRecordsWithoutWarmBytes(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	seq := &playSeq{}
	var feed net.Conn
	open := voiceLocalOpenResult{CallID: "local-rec1", OutPath: "/no/such/sock"}

	lspk, err := setupLiveSpeaker(open, "secretary", dir,
		func() voice.Player { return &seqPlayer{seq: seq} },
		fakeSpeakerDial(seq, &feed))
	if err != nil {
		t.Fatalf("setupLiveSpeaker: %v", err)
	}
	events, _, _ := seq.snapshot()
	if events[0] != "play:"+strconv.Itoa(liveWarmBurstBytes) || !strings.HasPrefix(events[1], "dial:") {
		t.Fatalf("recording must keep the warm-before-dial order: %v", events)
	}

	// Feed real audio through the same drain the live loop uses (the
	// 21-chunk stream crosses the backlog bound, so mid-stream
	// handoffs AND the EOF tail flush all go through the recorder).
	// net.Pipe is unbuffered/synchronous, so every write pairs with a
	// drain Read: closing the FEED end after the full write is the
	// real socket-EOF shape, and the drain then returns on its own
	// before teardown runs (no feed/teardown race).
	speech := bytes.Repeat([]byte{0x07}, 21*liveSpeakerReadChunk)
	done := make(chan error, 1)
	returned := make(chan struct{})
	go func() { drainLiveSpeaker(lspk.conn, lspk.sink, done, lspk.clears); close(returned) }()
	go func() {
		_, _ = feed.Write(speech)
		_ = feed.Close()
	}()
	<-returned // the drain saw the EOF; every byte is in the recorder
	if derr := <-done; derr != nil {
		t.Fatalf("drain: %v", derr)
	}

	teardownLiveSpeaker(lspk, returned)
	raw, err := os.ReadFile(filepath.Join(dir, "local-rec1.raw"))
	if err != nil {
		t.Fatalf("record file: %v", err)
	}
	if !bytes.Equal(raw, speech) {
		t.Fatalf("recording = %d B, want the exact %d B fed (gap-free, in order, warm bytes excluded)", len(raw), len(speech))
	}
	metaBytes, err := os.ReadFile(filepath.Join(dir, "local-rec1-meta.json"))
	if err != nil {
		t.Fatalf("meta file: %v", err)
	}
	var meta struct {
		CallID     string `json:"call_id"`
		Employee   string `json:"employee"`
		StartedAt  string `json:"started_at"`
		SampleRate int    `json:"sample_rate"`
	}
	if err := json.Unmarshal(metaBytes, &meta); err != nil {
		t.Fatalf("meta JSON: %v (%q)", err, metaBytes)
	}
	if meta.CallID != "local-rec1" || meta.Employee != "secretary" || meta.SampleRate != 16000 || meta.StartedAt == "" {
		t.Fatalf("meta = %+v, want call_id/employee/started_at/sample_rate 16000", meta)
	}
	_, _, n := seq.snapshot()
	if n < 2 {
		t.Fatalf("player bursts = %d, want warm-up + drain bursts", n)
	}
}

// TestTeardownLiveSpeakerEndsDrain pins the teardown contract: closing
// the .out conn ends the blocked drain (no 2 s timeout burn), the
// recorder file is closed after the drain returned, and the device is
// closed once.
func TestTeardownLiveSpeakerEndsDrain(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	seq := &playSeq{}
	var feed net.Conn
	open := voiceLocalOpenResult{CallID: "local-td1", OutPath: "/unused"}
	lspk, err := setupLiveSpeaker(open, "secretary", dir,
		func() voice.Player { return &seqPlayer{seq: seq} },
		fakeSpeakerDial(seq, &feed))
	if err != nil {
		t.Fatalf("setupLiveSpeaker: %v", err)
	}
	done := make(chan error, 1)
	returned := make(chan struct{})
	// The drain blocks on the pipe until teardown's conn.Close ends it.
	go func() { drainLiveSpeaker(lspk.conn, lspk.sink, done, lspk.clears); close(returned) }()
	if _, err := feed.Write(bytes.Repeat([]byte{0x03}, liveSpeakerReadChunk)); err != nil {
		t.Fatalf("write: %v", err)
	}

	start := time.Now()
	teardownLiveSpeaker(lspk, returned)
	if time.Since(start) > time.Second {
		t.Fatalf("teardown took %v: must end the drain via conn.Close, not burn the 2 s wait", time.Since(start))
	}
	if derr := <-done; derr != nil {
		t.Fatalf("drain end should be a clean EOF-shaped nil: %v", derr)
	}
	if _, err := os.Stat(filepath.Join(dir, "local-td1.raw")); err != nil {
		t.Fatalf("recorder file must exist (teardown closed it): %v", err)
	}
	if seq.closes != 1 {
		t.Fatalf("player device closes = %d, want 1", seq.closes)
	}
}

// closedChan returns an already-closed chan struct{} - the shape
// teardownLiveSpeaker sees when the drain has long returned.
func closedChan() chan struct{} {
	ch := make(chan struct{})
	close(ch)
	return ch
}

// ---------------------------------------------------------------------------
// 3. --record flag validation on `voice local`
// ---------------------------------------------------------------------------

func TestVoiceLocalRecordFlagValidation(t *testing.T) {
	t.Parallel()
	// --record with file mode (--out) is refused with the named error.
	f := localFlags{employee: "secretary", outPath: "a.wav", record: "/tmp/x"}
	err := f.validate()
	if err == nil || !strings.Contains(err.Error(), "--record requires live mode") {
		t.Fatalf("validate(record + --out) = %v, want --record requires live mode", err)
	}
	// ...and with --in too.
	f = localFlags{employee: "secretary", inPath: "q.wav", record: "/tmp/x"}
	if err := f.validate(); err == nil || !strings.Contains(err.Error(), "--record requires live mode") {
		t.Fatalf("validate(record + --in) = %v, want --record requires live mode", err)
	}
	// --record live with a NON-EXISTENT dir: validate creates it.
	dir := filepath.Join(t.TempDir(), "nested", "rec")
	f = localFlags{employee: "secretary", record: dir}
	if err := f.validate(); err != nil {
		t.Fatalf("validate(record live) = %v, want nil", err)
	}
	if st, serr := os.Stat(dir); serr != nil || !st.IsDir() {
		t.Fatalf("--record dir not created: stat = %v", serr)
	}
	// record == "" default: zero side effect, no error.
	f = localFlags{employee: "secretary"}
	if err := f.validate(); err != nil {
		t.Fatalf("validate(no record) = %v, want nil", err)
	}
	// --employee gate still binds (and NOT for --list).
	if err := (localFlags{}).validate(); err == nil || !strings.Contains(err.Error(), "--employee is required") {
		t.Fatalf("validate(no employee) = %v, want --employee is required", err)
	}
	if err := (localFlags{list: true}).validate(); err != nil {
		t.Fatalf("validate(--list) = %v, want nil", err)
	}
	// The --record flag is registered on the command surface.
	cmd := newVoiceLocalCmd()
	if _, err := cmd.Flags().GetString("record"); err != nil {
		t.Fatalf("--record flag not registered: %v", err)
	}
	// CLI wiring: the file-mode refusal surfaces through cobra RunE
	// BEFORE any daemon connect (validate runs first; a bad combo never
	// reaches RPC).
	cmd.SetArgs([]string{"--employee", "secretary", "--out", "a.wav", "--record", "/tmp/x"})
	if err := cmd.Execute(); err == nil || !strings.Contains(err.Error(), "--record requires live mode") {
		t.Fatalf("Execute(record + --out) = %v, want refusal", err)
	}
}

// compile-time pin: the fake player satisfies the same seam the live
// loop drives.
var _ voice.Player = (*seqPlayer)(nil)

// ---------------------------------------------------------------------------
// 4. recording is DEFAULT-ON for live calls (call local-9b2b7e4bdcf29778
//    had no audio to analyze because --record was never passed)
// ---------------------------------------------------------------------------

func TestResolvedRecordDir(t *testing.T) {
	// NOTE: no t.Parallel — t.Setenv (MEEPT_HOME isolation) forbids it.
	// The default resolves under a scratch home, never the operator's
	// real ~/.meept.
	home := t.TempDir()
	t.Setenv("MEEPT_HOME", home)

	// Live, no flags: the default dir.
	if got := (localFlags{employee: "e"}).resolvedRecordDir(); got != filepath.Join(home, "voice_recordings") {
		t.Fatalf("default live dir = %q, want %q", got, filepath.Join(home, "voice_recordings"))
	}
	// --record overrides the default.
	if got := (localFlags{employee: "e", record: "/tmp/custom"}).resolvedRecordDir(); got != "/tmp/custom" {
		t.Fatalf("--record override = %q", got)
	}
	// --no-record wins over --record and over the default.
	if got := (localFlags{employee: "e", record: "/tmp/custom", noRecord: true}).resolvedRecordDir(); got != "" {
		t.Fatalf("--no-record = %q, want off", got)
	}
	if got := (localFlags{employee: "e", noRecord: true}).resolvedRecordDir(); got != "" {
		t.Fatalf("--no-record default = %q, want off", got)
	}
	// File mode never default-records (--out IS the recording), but an
	// explicit --record in file mode stays visible for the refusal path.
	if got := (localFlags{employee: "e", outPath: "a.wav"}).resolvedRecordDir(); got != "" {
		t.Fatalf("file mode = %q, want off", got)
	}
	if got := (localFlags{employee: "e", inPath: "q.wav", record: "/tmp/x"}).resolvedRecordDir(); got != "" {
		t.Fatalf("file mode + --record resolved = %q, want off (validate refuses the combo)", got)
	}
}

// ---------------------------------------------------------------------------
// 5. C-O10/A6 config gate (plan 20261128-voice-omni-leg leaf 03/04 T4):
//    voice.local.record_audio=false suppresses ONLY the default dir;
//    flags keep precedence (--record > config-off > default-on; --no-record
//    wins over everything). A broken/unreadable config never turns the
//    shipped default-on recording off.
// ---------------------------------------------------------------------------

func TestResolvedRecordDirConfigGate(t *testing.T) {
	// no t.Parallel: t.Setenv (see TestResolvedRecordDir)
	home := t.TempDir()
	t.Setenv("MEEPT_HOME", home)

	writeGateConfig := func(t *testing.T, recordAudio bool) {
		t.Helper()
		cfg := fmt.Sprintf(`{"voice": {"local": {"enabled": true, "record_audio": %t}}}`, recordAudio)
		if err := os.WriteFile(filepath.Join(home, "meept.json5"), []byte(cfg), 0o600); err != nil {
			t.Fatalf("write meept.json5: %v", err)
		}
	}

	// Default config (record_audio true, the shipped default): the
	// default dir resolves, byte-identical to the pre-gate behavior.
	writeGateConfig(t, true)
	if got := (localFlags{employee: "e"}).resolvedRecordDir(); got != filepath.Join(home, "voice_recordings") {
		t.Fatalf("config default-on dir = %q, want %q", got, filepath.Join(home, "voice_recordings"))
	}

	// Config off, no flag: the default dir is SUPPRESSED.
	writeGateConfig(t, false)
	if got := (localFlags{employee: "e"}).resolvedRecordDir(); got != "" {
		t.Fatalf("config-off dir = %q, want off", got)
	}

	// Config off + --record: the flag wins (flag > config-off).
	if got := (localFlags{employee: "e", record: "/tmp/x"}).resolvedRecordDir(); got != "/tmp/x" {
		t.Fatalf("config-off + --record = %q, want /tmp/x (flag beats config)", got)
	}

	// Config off + --no-record: still off (no-record wins over both).
	if got := (localFlags{employee: "e", noRecord: true, record: "/tmp/x"}).resolvedRecordDir(); got != "" {
		t.Fatalf("config-off + --no-record = %q, want off", got)
	}

	// A broken config NEVER turns the default-on recording off
	// (85bf112bb's shipped behavior must survive a corrupt config the
	// same way it survives no config).
	if err := os.WriteFile(filepath.Join(home, "meept.json5"), []byte("{not json"), 0o600); err != nil {
		t.Fatalf("write broken config: %v", err)
	}
	if got := (localFlags{employee: "e"}).resolvedRecordDir(); got != filepath.Join(home, "voice_recordings") {
		t.Fatalf("broken-config dir = %q, want %q (config errors never disable recording)", got, filepath.Join(home, "voice_recordings"))
	}
}

func TestVoiceLocalDefaultRecordValidateAndNoRecordFlag(t *testing.T) {
	// no t.Parallel: t.Setenv (see TestResolvedRecordDir)
	home := t.TempDir()
	t.Setenv("MEEPT_HOME", home)

	// A flag-free live call validates CLEANLY and must not create the
	// default dir at validate time (lazy creation lives in
	// setupLiveSpeaker; unit tests / --list stay side-effect-free).
	if err := (localFlags{employee: "e"}).validate(); err != nil {
		t.Fatalf("validate(live default) = %v, want nil", err)
	}
	if _, err := os.Stat(filepath.Join(home, "voice_recordings")); !os.IsNotExist(err) {
		t.Fatalf("validate must NOT pre-create the default dir: stat err = %v", err)
	}
	// --no-record + --record together: --no-record wins (resolved off).
	f := localFlags{employee: "e", record: filepath.Join(home, "r"), noRecord: true}
	if err := f.validate(); err != nil {
		t.Fatalf("validate(no-record + record) = %v, want nil", err)
	}
	if _, err := os.Stat(filepath.Join(home, "r")); !os.IsNotExist(err) {
		t.Fatalf("--no-record must suppress the dir creation too")
	}
	// --no-record flag registered on the command surface.
	cmd := newVoiceLocalCmd()
	if _, err := cmd.Flags().GetBool("no-record"); err != nil {
		t.Fatalf("--no-record flag not registered: %v", err)
	}
}

// TestSetupLiveSpeakerRecordsMicLane: with recordDir set, the mic file
// opens next to the playback .raw and the meta names it (mic_file), so
// the gap analyzer gets BOTH sides of the call.
func TestSetupLiveSpeakerRecordsMicLane(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	seq := &playSeq{}
	var feed net.Conn
	open := voiceLocalOpenResult{CallID: "local-mic1", OutPath: "/no/such/sock"}

	lspk, err := setupLiveSpeaker(open, "companion", dir,
		func() voice.Player { return &seqPlayer{seq: seq} },
		fakeSpeakerDial(seq, &feed))
	if err != nil {
		t.Fatalf("setupLiveSpeaker: %v", err)
	}
	if lspk.mic == nil {
		t.Fatal("lspk.mic = nil, want the mic tee open alongside the recorder")
	}
	if lspk.closeMicFile == nil {
		t.Fatal("lspk.closeMicFile = nil")
	}
	// Feed + drain like the live loop, then teardown closes everything.
	speech := bytes.Repeat([]byte{0x09}, 3*liveSpeakerReadChunk)
	done := make(chan error, 1)
	returned := make(chan struct{})
	go func() { drainLiveSpeaker(lspk.conn, lspk.sink, done, lspk.clears); close(returned) }()
	go func() {
		_, _ = feed.Write(speech)
		_ = feed.Close()
	}()
	<-returned
	if derr := <-done; derr != nil {
		t.Fatalf("drain: %v", derr)
	}
	// The mic bytes ride the same tee the copy goroutine uses: simulate
	// a write, close via teardown's owner (the copy goroutine's shape).
	mt := &micTee{dst: io.Discard, f: lspk.mic}
	if _, werr := mt.Write([]byte{1, 2, 3, 4}); werr != nil {
		t.Fatalf("micTee write: %v", werr)
	}
	teardownLiveSpeaker(lspk, returned)
	lspk.closeMicFile()

	raw, err := os.ReadFile(filepath.Join(dir, "local-mic1.raw"))
	if err != nil {
		t.Fatalf("playback file: %v", err)
	}
	if !bytes.Equal(raw, speech) {
		t.Fatalf("playback recording = %d B, want %d B", len(raw), len(speech))
	}
	micRaw, err := os.ReadFile(filepath.Join(dir, "local-mic1-mic.raw"))
	if err != nil {
		t.Fatalf("mic file: %v", err)
	}
	if !bytes.Equal(micRaw, []byte{1, 2, 3, 4}) {
		t.Fatalf("mic recording = %v, want the teed bytes", micRaw)
	}
	metaBytes, err := os.ReadFile(filepath.Join(dir, "local-mic1-meta.json"))
	if err != nil {
		t.Fatalf("meta file: %v", err)
	}
	var meta struct {
		MicFile string `json:"mic_file"`
	}
	if err := json.Unmarshal(metaBytes, &meta); err != nil {
		t.Fatalf("meta JSON: %v", err)
	}
	if meta.MicFile != "local-mic1-mic.raw" {
		t.Fatalf("meta mic_file = %q, want local-mic1-mic.raw", meta.MicFile)
	}
	// Second closeMicFile is a no-op (idempotent once-guard).
	lspk.closeMicFile()
}

// TestSetupLiveSpeakerRecordingsOwnerOnly pins the confidentiality of
// default-on call recordings on the REAL setupLiveSpeaker path (not a
// config echo): after a live setup, every artifact on disk — the
// speaker tee .raw, the mic tee .raw and the meta JSON — must carry
// 0600 permission bits, and the recordings directory itself 0700.
// Raw call audio is as sensitive as the 0600 voice-child log; a 0644
// file or 0755 dir would expose operator speech to every local user.
// Asserts the actual mode bits from a real os.Stat, so reverting any
// of the four creation sites (os.Create / os.WriteFile 0644 / MkdirAll
// 0755) turns this test RED. The companion negative-control test below
// proves the predicate is non-vacuous by showing it rejects artifacts
// left in exactly that legacy shape.
func TestSetupLiveSpeakerRecordingsOwnerOnly(t *testing.T) {
	t.Parallel()
	// Fresh subdir: t.TempDir() itself is 0700, so the recording dir
	// must be created BY setupLiveSpeaker for the 0700 pin to be
	// non-vacuous (an already-existing 0755 parent would mask it).
	dir := filepath.Join(t.TempDir(), "recordings")
	seq := &playSeq{}
	var feed net.Conn
	openResult := voiceLocalOpenResult{CallID: "local-mode1", OutPath: "/no/such/sock"}

	lspk, err := setupLiveSpeaker(openResult, "companion", dir,
		func() voice.Player { return &seqPlayer{seq: seq} },
		fakeSpeakerDial(seq, &feed))
	if err != nil {
		t.Fatalf("setupLiveSpeaker: %v", err)
	}
	if lspk.mic == nil {
		t.Fatal("lspk.mic = nil, want the mic tee open (the mode pin must cover both tees)")
	}
	// Close the files the way the live loop does so every artifact is
	// flushed to disk before Stat (mode bits are set at create time,
	// independent of flush).
	if _, werr := (&micTee{dst: io.Discard, f: lspk.mic}).Write([]byte{1, 2, 3, 4}); werr != nil {
		t.Fatalf("micTee write: %v", werr)
	}
	teardownLiveSpeaker(lspk, closedChan())
	lspk.closeMicFile()

	wantFiles := []string{
		"local-mode1.raw",       // speaker tee (newSideRecorder)
		"local-mode1-mic.raw",   // mic tee (setupLiveSpeaker)
		"local-mode1-meta.json", // meta (writeLocalRecordingMeta)
	}
	for _, name := range wantFiles {
		st, serr := os.Stat(filepath.Join(dir, name))
		if serr != nil {
			t.Fatalf("stat %s: %v", name, serr)
		}
		if got := st.Mode().Perm(); got != 0o600 {
			t.Errorf("%s mode = %04o, want 0600 (owner-only): group/world could read raw call audio", name, got)
		}
	}
	st, err := os.Stat(dir)
	if err != nil {
		t.Fatalf("stat recordings dir: %v", err)
	}
	if !st.IsDir() {
		t.Fatalf("recordings dir is not a directory: %v", st.Mode())
	}
	if got := st.Mode().Perm(); got != 0o700 {
		t.Errorf("recordings dir mode = %04o, want 0700 (owner-only)", got)
	}
}

// TestSetupLiveSpeakerRecordingsOwnerOnly_NegativeControl proves the
// mode pin above is NON-VACUOUS without mutating production source:
// pre-create the SAME artifact paths with the legacy shape (os.Create
// 0644 under umask, MkdirAll 0755), apply the pin's exact predicate to
// those UN-fixed artifacts, and show every one is REJECTED (mode !=
// 0600 / dir != 0700). That shows the assertions fail when the tightened
// creation calls are absent, exactly as a regression would. (The fix's
// tightening of a pre-existing artifact is pinned separately in
// TestSetupLiveSpeakerTightensPreexistingRecording.) The predicate is
// checked BEFORE setupLiveSpeaker runs, so the fix cannot mask it.
func TestSetupLiveSpeakerRecordingsOwnerOnly_NegativeControl(t *testing.T) {
	base := t.TempDir()
	dir := filepath.Join(base, "recordings")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("legacy dir: %v", err)
	}
	defer os.Chmod(dir, 0o700) //nolint:errcheck // let t.TempDir clean up
	const callID = "local-mode-neg"
	legacyFiles := []string{callID + ".raw", callID + "-mic.raw", callID + "-meta.json"}
	for _, name := range legacyFiles {
		f, err := os.Create(filepath.Join(dir, name)) // 0666 & ~022 = 0644
		if err != nil {
			t.Fatalf("legacy create %s: %v", name, err)
		}
		if err := f.Close(); err != nil {
			t.Fatalf("close: %v", err)
		}
		if err := os.Chmod(filepath.Join(dir, name), 0o644); err != nil {
			t.Fatalf("chmod %s: %v", name, err)
		}
	}

	// Apply the pin's exact predicate to the UN-fixed legacy artifacts,
	// BEFORE any setup runs. Each must be rejected (mode != 0600).
	reqs := []struct {
		name string
		want os.FileMode
	}{
		{callID + ".raw", 0o600},
		{callID + "-mic.raw", 0o600},
		{callID + "-meta.json", 0o600},
	}
	allRejected := true
	for _, req := range reqs {
		st, err := os.Stat(filepath.Join(dir, req.name))
		if err != nil {
			t.Fatalf("stat %s: %v", req.name, err)
		}
		if got := st.Mode().Perm(); got == req.want {
			t.Errorf("negative control: %s mode = %04o, expected legacy %04o to be rejected", req.name, got, req.want)
			allRejected = false
		}
	}
	if st, err := os.Stat(dir); err != nil {
		t.Fatalf("stat dir: %v", err)
	} else if got := st.Mode().Perm(); got == 0o700 {
		t.Errorf("negative control: dir mode = %04o, expected legacy 0755 to be rejected", got)
		allRejected = false
	}
	if !allRejected {
		t.Fatal("mode predicate accepts legacy 0644/0755 artifacts — the owner-only pin is vacuous")
	}
}

// ---------------------------------------------------------------------------
// 6. file-mode / pre-existing-file confidentiality pins (file-mode gaps)
// ---------------------------------------------------------------------------

// eofSpeakerSocket binds a throwaway unix socket whose accept loop closes
// the first connection immediately, giving drainSpeakerFile a clean EOF
// (the daemon-ended-call shape) with no real daemon.
func eofSpeakerSocket(t *testing.T) string {
	t.Helper()
	// macOS sun_path caps at ~104 bytes; t.TempDir()'s long path blows
	// it, so use a short /tmp dir name.
	dir, err := os.MkdirTemp("", "vspk-")
	if err != nil {
		t.Fatalf("temp dir: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	path := filepath.Join(dir, "s.sock")
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		conn, aerr := ln.Accept()
		if aerr != nil {
			return
		}
		_ = conn.Close() // immediate EOF -> drainSpeakerFile returns
	}()
	return path
}

// TestDrainSpeakerFileOutIsOwnerOnly pins the --out WAV: a fresh file
// must be 0600, never the 0666&umask (0644) that os.Create produced.
func TestDrainSpeakerFileOutIsOwnerOnly(t *testing.T) {
	t.Parallel()
	sock := eofSpeakerSocket(t)
	out := filepath.Join(t.TempDir(), "reply.wav")
	if err := drainSpeakerFile(context.Background(), sock, out); err != nil {
		t.Fatalf("drainSpeakerFile: %v", err)
	}
	st, err := os.Stat(out)
	if err != nil {
		t.Fatalf("stat out: %v", err)
	}
	if got := st.Mode().Perm(); got != 0o600 {
		t.Errorf("--out WAV mode = %04o, want 0600 (owner-only reply audio)", got)
	}
}

// TestDrainSpeakerFileTightensPreexistingOut pins the retroactive gap:
// a pre-existing 0644 --out file is NOT re-moded by O_CREATE|0600/O_TRUNC
// alone (O_TRUNC preserves the old mode). The best-effort chmod on open
// must close it. Reverting that chmod turns this RED.
func TestDrainSpeakerFileTightensPreexistingOut(t *testing.T) {
	t.Parallel()
	sock := eofSpeakerSocket(t)
	out := filepath.Join(t.TempDir(), "reply.wav")
	if err := os.WriteFile(out, []byte("legacy"), 0o644); err != nil {
		t.Fatalf("legacy out: %v", err)
	}
	if err := os.Chmod(out, 0o644); err != nil {
		t.Fatalf("chmod legacy: %v", err)
	}
	if err := drainSpeakerFile(context.Background(), sock, out); err != nil {
		t.Fatalf("drainSpeakerFile: %v", err)
	}
	st, err := os.Stat(out)
	if err != nil {
		t.Fatalf("stat out: %v", err)
	}
	if got := st.Mode().Perm(); got != 0o600 {
		t.Errorf("pre-existing --out WAV mode = %04o, want 0600 (O_TRUNC alone preserves 0644)", got)
	}
}

// TestSetupLiveSpeakerTightensPreexistingRecording pins the same
// retroactive gap on the live recording files: a pre-existing 0644
// .raw / -mic.raw / -meta.json must be tightened to 0600 by setupLiveSpeaker
// (its best-effort chmod on each opened recording file). Reverting any
// chmod turns this RED.
func TestSetupLiveSpeakerTightensPreexistingRecording(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	const callID = "local-mode-tighten"
	files := []string{callID + ".raw", callID + "-mic.raw", callID + "-meta.json"}
	for _, name := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("legacy"), 0o644); err != nil {
			t.Fatalf("legacy %s: %v", name, err)
		}
		if err := os.Chmod(filepath.Join(dir, name), 0o644); err != nil {
			t.Fatalf("chmod %s: %v", name, err)
		}
	}

	seq := &playSeq{}
	var feed net.Conn
	openResult := voiceLocalOpenResult{CallID: callID, OutPath: "/no/such/sock"}
	lspk, err := setupLiveSpeaker(openResult, "companion", dir,
		func() voice.Player { return &seqPlayer{seq: seq} },
		fakeSpeakerDial(seq, &feed))
	if err != nil {
		t.Fatalf("setupLiveSpeaker: %v", err)
	}
	teardownLiveSpeaker(lspk, closedChan())
	lspk.closeMicFile()

	for _, name := range files {
		st, serr := os.Stat(filepath.Join(dir, name))
		if serr != nil {
			t.Fatalf("stat %s: %v", name, serr)
		}
		if got := st.Mode().Perm(); got != 0o600 {
			t.Errorf("pre-existing %s mode = %04o, want 0600 (O_TRUNC alone preserves 0644)", name, got)
		}
	}
}

// TestMicTeeFileErrorNeverKillsStream: a failing file write (ENOSPC /
// dead volume shape) must NOT surface as a copy error — the mic stream
// to the daemon outranks the recording.
func TestOpenRecordingFileRejectsSymlink(t *testing.T) {
	// openRecordingFile refuses to open an existing symlink so a
	// pre-existing link can't redirect the recording payload to an
	// unexpected target. This is the core of the recording-path
	// symlink risk: without the refusal, os.OpenFile(O_CREATE) would
	// create the payload at the link target and a later tightenRecordingMode
	// os.Chmod would apply to that target, not the recording path.
	t.Parallel()

	testCases := []struct {
		name        string
		setup       func(t *testing.T) string // creates the path state, returns the path
		expectError bool
		want        string // substring of the error for the symlink case
	}{
		// Fresh non-existent path: create succeeds.
		{"fresh non-existent", func(t *testing.T) string {
			dir := t.TempDir()
			return filepath.Join(dir, "new.raw")
		}, false, ""},
		// Pre-existing regular file: truncate + create succeeds.
		{"pre-existing regular", func(t *testing.T) string {
			dir := t.TempDir()
			p := filepath.Join(dir, "old.raw")
			_ = os.WriteFile(p, []byte("legacy"), 0o644)
			return p
		}, false, ""},
		// Pre-existing symlink: must be refused.
		{"pre-existing symlink", func(t *testing.T) string {
			dir := t.TempDir()
			target := filepath.Join(dir, "target.raw")
			_ = os.WriteFile(target, []byte("target"), 0o644)
			link := filepath.Join(dir, "link.raw")
			if err := os.Symlink(target, link); err != nil {
				t.Skipf("symlinks unavailable: %v", err)
			}
			return link
		}, true, "refusing to overwrite existing symlink"},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			p := tc.setup(t)
			_, err := openRecordingFile(p)
			if tc.expectError {
				if err == nil {
					t.Fatalf("openRecordingFile(%q) = nil, want error", p)
				}
				if !strings.Contains(err.Error(), tc.want) {
					t.Fatalf("openRecordingFile(%q) err = %v, want substring %q", p, err, tc.want)
				}
			} else {
				if err != nil {
					t.Fatalf("openRecordingFile(%q) = %v, want nil", p, err)
				}
			}
		})
	}
}
func TestMicTeeFileErrorNeverKillsStream(t *testing.T) {
	t.Parallel()
	// Closed *os.File: every Write fails.
	f, err := os.Create(filepath.Join(t.TempDir(), "x.raw"))
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	_ = f.Close()
	var sink bytes.Buffer
	mt := &micTee{dst: &sink, f: f}
	n, werr := mt.Write([]byte{5, 6, 7, 8})
	if werr != nil {
		t.Fatalf("micTee error = %v, want nil (degrade, never kill the stream)", werr)
	}
	if n != 4 || sink.String() != "\x05\x06\x07\x08" {
		t.Fatalf("forwarded %d bytes to dst, want 4", n)
	}
	// The failure is remembered: a second write still forwards, still
	// never errors, and does not spam the stderr warning path again.
	if _, werr := mt.Write([]byte{9}); werr != nil {
		t.Fatalf("second write error = %v", werr)
	}
	if mt.err == nil {
		t.Fatal("micTee must remember the first file error")
	}
}

// ---------------------------------------------------------------------------
// 7. H21 (bughunt 2026-11-30): loud recording failures + symlink guards
// ---------------------------------------------------------------------------

// TestDrainSpeakerFileSymlinkOutFailsLoudly pins the H21 --out posture: an
// EXPLICIT --out flag whose open fails (the symlink refusal is the named
// case) returns an ERROR to the caller - stderr + non-zero exit - never
// the silent slog.Debug+nil shape that produced a no-recording exit 0.
// Red-proof: reverting drainSpeakerFile to the Debug+nil shape turns this
// RED (err = nil).
func TestDrainSpeakerFileSymlinkOutFailsLoudly(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	target := filepath.Join(dir, "target.wav")
	if err := os.WriteFile(target, []byte("target"), 0o644); err != nil {
		t.Fatalf("target: %v", err)
	}
	link := filepath.Join(dir, "link.wav")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	sock := eofSpeakerSocket(t)
	err := drainSpeakerFile(context.Background(), sock, link)
	if err == nil {
		t.Fatal("drainSpeakerFile(symlink --out) = nil, want a loud error (H21: an explicit --out failure must never silently produce no recording + exit 0)")
	}
	if !strings.Contains(err.Error(), "refusing to overwrite existing symlink") {
		t.Fatalf("err = %v, want the named symlink refusal", err)
	}
	// And the link target is untouched: the refusal happened at open.
	if b, rerr := os.ReadFile(target); rerr != nil || string(b) != "target" {
		t.Fatalf("link target modified: %v (%q)", rerr, b)
	}
}

// TestSetupLiveSpeakerSymlinkedRecordDirWarnsAndContinues pins the H21
// parent-dir containment: a symlinked RECORD DIR resolves through the
// link, so setup degrades recording OFF with a loud stderr WARN naming
// both paths, and the CALL CONTINUES (setupLiveSpeaker returns a live
// speaker, rec nil). Red-proof: removing the EvalSymlinks containment
// check leaves lspk.rec != nil (the tee followed the link) and this REDs.
func TestSetupLiveSpeakerSymlinkedRecordDirWarnsAndContinues(t *testing.T) {
	t.Parallel()
	base := t.TempDir()
	real := filepath.Join(base, "real-recordings")
	if err := os.MkdirAll(real, 0o700); err != nil {
		t.Fatalf("real dir: %v", err)
	}
	link := filepath.Join(base, "linked-recordings")
	if err := os.Symlink(real, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	seq := &playSeq{}
	var feed net.Conn
	open := voiceLocalOpenResult{CallID: "local-h21-dir", OutPath: "/no/such/sock"}
	lspk, err := setupLiveSpeaker(open, "companion", link,
		func() voice.Player { return &seqPlayer{seq: seq} },
		fakeSpeakerDial(seq, &feed))
	if err != nil {
		t.Fatalf("setupLiveSpeaker: %v (H21: a symlinked record dir must WARN + continue, never fail the call)", err)
	}
	defer teardownLiveSpeaker(lspk, closedChan())
	if lspk.rec != nil {
		t.Fatal("recording armed through a symlinked record dir (H21 containment: the tee must degrade off with a WARN, never follow the link)")
	}
	// And nothing landed at the link path either way.
	if _, serr := os.Stat(filepath.Join(link, "local-h21-dir.raw")); !os.IsNotExist(serr) {
		t.Fatalf("artifact landed at the symlinked dir: %v", serr)
	}
}

// TestSetupLiveSpeakerSymlinkedTeeLeafRefused pins the H21 leaf guard on
// the default-on tee paths: a pre-existing SYMLINK at the mic.raw or meta
// name must refuse (recording degrades off with the stderr line), never
// follow the link. Red-proof: reverting the mic/meta opens to bare
// OpenFile/WriteFile follows the link and this REDs.
func TestSetupLiveSpeakerSymlinkedTeeLeafRefused(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"local-h21-leaf-mic.raw", "local-h21-leaf-meta.json"} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			target := filepath.Join(dir, "target.bin")
			if err := os.WriteFile(target, []byte("target"), 0o644); err != nil {
				t.Fatalf("target: %v", err)
			}
			if err := os.Symlink(target, filepath.Join(dir, name)); err != nil {
				t.Skipf("symlinks unavailable: %v", err)
			}
			seq := &playSeq{}
			var feed net.Conn
			open := voiceLocalOpenResult{CallID: "local-h21-leaf", OutPath: "/no/such/sock"}
			lspk, err := setupLiveSpeaker(open, "companion", dir,
				func() voice.Player { return &seqPlayer{seq: seq} },
				fakeSpeakerDial(seq, &feed))
			if err != nil {
				t.Fatalf("setupLiveSpeaker: %v (a symlinked tee leaf degrades recording, never the call)", err)
			}
			teardownLiveSpeaker(lspk, closedChan())
			if lspk.closeMicFile != nil {
				lspk.closeMicFile()
			}
			// The link target is byte-untouched: the guard refused at open.
			b, rerr := os.ReadFile(target)
			if rerr != nil || string(b) != "target" {
				t.Fatalf("link target %s modified through the tee leaf (guard not honored): %v (%q)", name, rerr, b)
			}
			// The mic side specifically: a symlinked mic.raw must leave
			// lspk.mic nil (mic-side recording off), not an open handle
			// at the link target.
			if name == "local-h21-leaf-mic.raw" && lspk.mic != nil {
				t.Fatal("mic tee armed through a symlinked mic.raw leaf (H21 leaf guard)")
			}
		})
	}
}

// TestVoiceEventRenderHaruBranch (H7/D-8, CLI half of the 3-way parity):
// voiceEventRender renders every haru telemetry kind with the lowercase
// label the TUI (internal/tui/haru_status.go) and the Dart GUI
// (voice_service.dart voiceEventLine) pin - the CLI branch closes the
// parity break where the CLI printed the raw kind while the other two
// surfaces rendered labels. Red-proof: deleting the haru cases in
// voiceEventRender drops every row to the raw-kind fallback and this REDs.
func TestVoiceEventRenderHaruBranch(t *testing.T) {
	cases := []struct {
		ev   voiceEventRow
		want string
	}{
		{voiceEventRow{Kind: "haru_leg_attached", At: "2026-11-30T10:00:01Z"},
			"10:00:01 haru: leg attached"},
		{voiceEventRow{Kind: "haru_duck_start", At: "2026-11-30T10:00:02Z"},
			"10:00:02 haru: duck start (employee speaking)"},
		{voiceEventRow{Kind: "haru_duck_end", At: "2026-11-30T10:00:03Z"},
			"10:00:03 haru: duck end"},
		{voiceEventRow{Kind: "haru_inject_done", At: "2026-11-30T10:00:04Z"},
			"10:00:04 haru: inject done"},
		{voiceEventRow{Kind: "haru_duck_cap_reengaged", At: "2026-11-30T10:00:05Z"},
			"10:00:05 haru: duck cap hit, haru re-engaged"},
		{voiceEventRow{Kind: "haru_resume", At: "2026-11-30T10:00:06Z", Reason: "Barge-in Clear"},
			"10:00:06 haru: resumed (barge-in clear)"},
		{voiceEventRow{Kind: "haru_resume", At: "2026-11-30T10:00:06Z"},
			"10:00:06 haru: resumed"},
		{voiceEventRow{Kind: "haru_pool_unavailable", At: "2026-11-30T10:00:07Z"},
			"10:00:07 haru: pool unavailable, call continues on cascade leg"},
	}
	for _, c := range cases {
		if got := voiceEventRender(c.ev); got != c.want {
			t.Errorf("voiceEventRender(%s) = %q, want %q (haru CLI branch, lowercase rule)", c.ev.Kind, got, c.want)
		}
	}
}
