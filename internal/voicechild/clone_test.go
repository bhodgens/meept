package voicechild

// clone_test.go — 00T GATE tests for F3 (master.md C2/C3): the
// ensureCloneVoice hook at child open — ensure-on-missing, skip-on-
// existing, skip-non-ensurer, WARN-and-blank on failure, skip-when-
// unconfigured, and the exported-for-test seam ordering pin.
//
// TESTS ONLY. RED by design: VoiceEnsurer (C2), ensureCloneVoice and
// EnsureHook (C3) are undefined today; leaf 02 implements them (clone.go)
// and these gates turn GREEN with ZERO edits here. Do NOT soften a gate.
//
// Pinned surface (verbatim from master.md C2/C3 + 00T T3):
//   type VoiceEnsurer interface {
//       EnsureVoice(ctx context.Context, id, wavPath, refText string) (bool, error)
//   }
//   func ensureCloneVoice(ctx context.Context, ens any, cfg ProviderConfig, wav, ref string, log *slog.Logger) bool
//   var EnsureHook = ensureCloneVoice
//
// GATE-PINNED optional capability (this file is its law, leaf 02/03/04
// satisfy it structurally): before EnsureVoice runs, the hook probes the
// engine's voice list via an optional interface — master Architecture:
// "the ensureCloneVoice hook checks whether the adapter implements the
// optional VoiceEnsurer interface AND whether the engine already lists
// the id; missing => register from wav". A lane whose adapter does NOT
// expose the lister (e.g. hosted omni, C4: "the repo cannot cheaply
// probe") gets EnsureVoice called directly — pinned below.
//
//	listVoicer interface { ListVoices(ctx context.Context) ([]string, error) }

import (
	"context"
	"errors"
	"log/slog"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// gate stub doubles -------------------------------------------------------

// gateEnsurer records VoiceEnsurer + (optionally) listVoicer traffic.
type gateEnsurer struct {
	mu                    sync.Mutex
	calls                 int      // EnsureVoice invocations
	listed                []string // what ListVoices reports (nil = lister absent)
	listHits              int      // ListVoices invocations
	ensureOK              bool     // EnsureVoice return
	ensureEr              error    // EnsureVoice error
	gotID, gotWav, gotRef string
}

// gateNoProbeEnsurer is the hosted-omni posture: implements VoiceEnsurer
// but exposes NO ListVoices method (C4: "the repo cannot cheaply
// probe") — the hook must call EnsureVoice directly, once.
type gateNoProbeEnsurer struct {
	mu    sync.Mutex
	calls int
}

func (e *gateNoProbeEnsurer) EnsureVoice(ctx context.Context, id, wavPath, refText string) (bool, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.calls++
	return true, nil
}

func (e *gateNoProbeEnsurer) snapshot() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.calls
}

func (e *gateEnsurer) ListVoices(ctx context.Context) ([]string, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.listHits++
	return append([]string(nil), e.listed...), nil
}

func (e *gateEnsurer) EnsureVoice(ctx context.Context, id, wavPath, refText string) (bool, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.calls++
	e.gotID, e.gotWav, e.gotRef = id, wavPath, refText
	return e.ensureOK, e.ensureEr
}

func (e *gateEnsurer) snapshot() (calls, listHits int, id, wav, ref string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.calls, e.listHits, e.gotID, e.gotWav, e.gotRef
}

// gatePlainAdapter implements NEITHER VoiceEnsurer NOR listVoicer (the
// non-clone lanes today: deepgram/openai/piper/rumble stubs).
type gatePlainAdapter struct{}

// C2 contract compile pin: the recorder double satisfies the interface
// by its method set; RED until voicechild.VoiceEnsurer exists (leaf 02).
var (
	_ VoiceEnsurer = (*gateEnsurer)(nil)
	_ VoiceEnsurer = (*gateNoProbeEnsurer)(nil)
)

// gateListerShape pins the hook's optional probe contract for leaf 02:
// assert ens against an interface with EXACTLY this method.
type gateListerShape interface {
	ListVoices(ctx context.Context) ([]string, error)
}

var _ gateListerShape = (*gateEnsurer)(nil)

// helpers -----------------------------------------------------------------

func cloneStubWav(t *testing.T) string {
	t.Helper()
	// 00T T3 testdata: tiny valid RIFF WAV (<2KB) standing in for a
	// ~/.meept/voices/<id>.wav clone source.
	return filepath.Join("testdata", "clonestub.wav")
}

// --------------------------------------------------------------------------
// F3 matrix (00T T3 G/W/T, verbatim):
// --------------------------------------------------------------------------

// TestHookEnsuresMissingClone: listed=[] (or unprobeable) + Ensure ok =>
// called once, cfg.Voice preserved (returns true), id/wav/ref threaded.
func TestHookEnsuresMissingClone(t *testing.T) {
	t.Run("lister_says_missing", func(t *testing.T) {
		log := newCaptureLogger()
		e := &gateEnsurer{listed: []string{"other-voice"}, ensureOK: true}
		cfg := ProviderConfig{Vendor: "qwen3", Voice: "caimlas"}
		if !ensureCloneVoice(context.Background(), e, cfg, cloneStubWav(t), "ref-text", log.logger()) {
			t.Fatal("ensureCloneVoice = false, want true (ensure succeeded => Voice stays set)")
		}
		calls, listHits, id, wav, ref := e.snapshot()
		if calls != 1 {
			t.Fatalf("EnsureVoice calls = %d, want 1", calls)
		}
		if listHits != 1 {
			t.Errorf("ListVoices hits = %d, want 1 (probe precedes register, C4 rule)", listHits)
		}
		if id != "caimlas" || wav != cloneStubWav(t) || ref != "ref-text" {
			t.Errorf("threaded args = (%q,%q,%q), want (caimlas,%q,ref-text)", id, wav, ref, cloneStubWav(t))
		}
		if log.contains("level=WARN") {
			t.Errorf("successful ensure must not WARN, captured: %s", log.everything())
		}
	})

	t.Run("unprobeable_lane_calls_ensure_directly", func(t *testing.T) {
		// hosted omni posture (C4): adapter implements VoiceEnsurer but
		// exposes no ListVoices => the hook skips the probe and calls
		// EnsureVoice once (the lane owns its own idempotency).
		log := newCaptureLogger()
		e := &gateNoProbeEnsurer{}
		cfg := ProviderConfig{Vendor: "qwen3", Voice: "caimlas"}
		if !ensureCloneVoice(context.Background(), e, cfg, cloneStubWav(t), "r", log.logger()) {
			t.Fatal("ensureCloneVoice = false, want true")
		}
		if calls := e.snapshot(); calls != 1 {
			t.Fatalf("EnsureVoice calls = %d, want 1 (no-lister lane must still get ensured)", calls)
		}
	})
}

// TestHookSkipsExisting: the engine already lists the id => EnsureVoice
// NOT called, voice kept (true). Zero-POST posture (master: "no-op when
// it already exists").
func TestHookSkipsExisting(t *testing.T) {
	log := newCaptureLogger()
	e := &gateEnsurer{listed: []string{"caimlas"}, ensureOK: true}
	cfg := ProviderConfig{Vendor: "qwen3", Voice: "caimlas"}
	if !ensureCloneVoice(context.Background(), e, cfg, cloneStubWav(t), "r", log.logger()) {
		t.Fatal("ensureCloneVoice = false, want true (already listed => keep the voice)")
	}
	calls, listHits, _, _, _ := e.snapshot()
	if calls != 0 {
		t.Fatalf("EnsureVoice calls = %d, want 0 (listed id must NOT re-register)", calls)
	}
	if listHits != 1 {
		t.Errorf("ListVoices hits = %d, want 1", listHits)
	}
}

// TestHookNonEnsurerSkips: adapter implements VoiceEnsurer NOT => hook is
// a silent no-op, returns true, voice kept (R4: providers that don't
// support clones are untouched).
func TestHookNonEnsurerSkips(t *testing.T) {
	log := newCaptureLogger()
	cfg := ProviderConfig{Vendor: "openai", Voice: "alloy"}
	if !ensureCloneVoice(context.Background(), gatePlainAdapter{}, cfg, cloneStubWav(t), "r", log.logger()) {
		t.Fatal("ensureCloneVoice(non-ensurer) = false, want true (non-ensurer: skip, voice kept)")
	}
	if log.everything() != "" {
		t.Errorf("non-ensurer skip logged %q, want silence (byte-identical legacy posture)", log.everything())
	}
}

// TestHookFailureWarnsAndBlanksVoice: Ensure error => loud WARN via the
// slog logger, hook returns false (caller blanks cfg.Voice => engine
// server default). The call NEVER fails because a clone couldn't be made
// (master, failure posture FROZEN). WARN must not leak wav bytes: path +
// voice id + vendor are fine (02 brief hygiene rule).
func TestHookFailureWarnsAndBlanksVoice(t *testing.T) {
	log := newCaptureLogger()
	e := &gateEnsurer{listed: nil, ensureOK: false, ensureEr: errors.New("boom: engine refused")}
	cfg := ProviderConfig{Vendor: "qwen3", Voice: "caimlas"}
	if ensureCloneVoice(context.Background(), e, cfg, cloneStubWav(t), "r", log.logger()) {
		t.Fatal("ensureCloneVoice(ensure error) = true, want false (false => blank the voice, fall back to engine default)")
	}
	out := log.everything()
	if !strings.Contains(out, "level=WARN") {
		t.Fatalf("ensure failure must log a loud WARN, captured: %q", out)
	}
	if !strings.Contains(out, "caimlas") {
		t.Errorf("WARN must name the clone voice id, captured: %q", out)
	}
	// Hygiene pin (TestNoKeyLogs family): the WAV file CONTENT must never
	// reach the log. The stub wav carries a distinct marker payload check
	// below; a logger dumping file bytes trips this.
	if strings.Contains(out, "\x00\x00\x00\x00\x00") {
		t.Errorf("WARN leaked raw wav bytes: %q", out)
	}
}

// TestHookSkipWhenNoCloneConfigured: wav == "" (preset/non-clone voice,
// or voices entry missing at resolve time) => skip ENTIRELY: no probe,
// no ensure, true, zero log lines — the byte-identical legacy call path.
func TestHookSkipWhenNoCloneConfigured(t *testing.T) {
	log := newCaptureLogger()
	e := &gateEnsurer{listed: []string{"x"}, ensureOK: true}
	cfg := ProviderConfig{Vendor: "qwen3", Voice: "serena"}
	if !ensureCloneVoice(context.Background(), e, cfg, "", "", log.logger()) {
		t.Fatal("ensureCloneVoice(wav==\"\") = false, want true (no clone => voice untouched)")
	}
	calls, listHits, _, _, _ := e.snapshot()
	if calls != 0 || listHits != 0 {
		t.Fatalf("empty wav touched the adapter (calls=%d listHits=%d), want skip-entirely", calls, listHits)
	}
	if log.everything() != "" {
		t.Errorf("empty wav logged %q, want total silence", log.everything())
	}
}

// TestEnsureBeforeFirstSynth pins the open-path seam (R2, "at agent
// launch"): the hook is reachable as the package-level value
// `EnsureHook` — `var EnsureHook = ensureCloneVoice` — with the exact
// C3 signature, so leaf 02's call site (after adapter construction,
// before the first Speak) invokes THIS function. The seam is what the
// boot-order e2e (existing child-boot suites + 02 T3) hooks into; here
// we pin name + type + behavior-equivalence against the direct call.
func TestEnsureBeforeFirstSynth(t *testing.T) {
	// Signature pin: EnsureHook is a var of exactly the C3 func type.
	var fn func(ctx context.Context, ens any, cfg ProviderConfig, wav, ref string, log *slog.Logger) bool = EnsureHook
	if fn == nil {
		t.Fatal("EnsureHook = nil — the seam must be wired to ensureCloneVoice (var EnsureHook = ensureCloneVoice)")
	}

	log := newCaptureLogger()
	e := &gateEnsurer{listed: nil, ensureOK: true}
	cfg := ProviderConfig{Vendor: "qwen3", Voice: "caimlas"}

	// Behavior equivalence: going through the seam drives the same hook.
	if !EnsureHook(context.Background(), e, cfg, cloneStubWav(t), "r", log.logger()) {
		t.Fatal("EnsureHook returned false for a successful ensure")
	}
	if calls, _, _, _, _ := e.snapshot(); calls != 1 {
		t.Fatalf("EnsureVoice calls via seam = %d, want 1", calls)
	}
}
