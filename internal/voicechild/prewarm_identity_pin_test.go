package voicechild

// Regression pins for bughunt 2026-11-30 P2-H3 (auditor P2, commit
// b203cee8a class): the child's prewarm keys stash was LAST-WRITER-WINS
// across the whole connection. On the production single-connection
// topology (ChildProc.spawn: ONE text connection shared by every call,
// prewarm included) a prewarm clip_render following any live call's keys
// line rendered and Puts clips under the WRONG EMPLOYEE'S identity into
// the shared store. The fix scopes the stash by IDENTITY: only a
// prewarm-prefixed keys line is stashed, keyed by its own call id, and a
// prewarm render resolves its identity by ITS OWN call id.
//
// Pin map:
//   - TestPrewarmKeysIdentityScoped: call A's keys, then a prewarm
//     clip_render for employee B => B's clip renders under B's identity,
//     never A's (the red-proof shape: under the reverted
//     last-writer-wins stash the render inherits A's TTS vendor/voice
//     and Puts A's meta).
//   - TestPrewarmRenderNoIdentityFailClosed: a prewarm with NO identity
//     keys line for its own id resolves fail-closed (skip + WARN +
//     ok:false), never a stale fallback from any other call's keys.
//
// The fixtures drive the REAL dispatch loop (handleKeysFrame ->
// setPrewarmKeys -> handleClipRender -> prewarmRender) over the fake
// daemon's text socket — the same production frame path the daemon's
// voice_prewarm.go feeds on the shared connection.

import (
	"context"
	"net"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/voice/clipstore"
	"github.com/bhodgens/meept/internal/voiceframe"
)

// identityScopedFixture is a running child with a capture logger, a temp
// clip store and a recording TTS, and no call pipeline. textConn is the
// daemon-side end of the shared text socket (the SendRaw seam).
type identityScopedFixture struct {
	d        *fakeDaemon
	child    *Child
	store    *clipstore.Store
	tts      *recordingTTS
	log      *captureLogger
	textConn net.Conn
	cleanup  func()
}

func newIdentityScopedFixture(t *testing.T) *identityScopedFixture {
	t.Helper()
	dir := shortTempDir(t)
	d := newFakeDaemon(t, dir)
	store := clipstore.NewStoreAt(filepath.Join(dir, "clips"))
	capLog := newCaptureLogger()
	child := New(ChildConfig{
		TextSocketPath: filepath.Join(dir, "t.sock"),
		AudioDir:       dir,
		TokenReader:    strings.NewReader("tok\n"),
		Logger:         capLog.logger(),
	})
	child.SetClipStore(store)
	tts := newRecordingTTS()
	child.SetProviderFactories(nil, func(ProviderConfig, string) (TTSProvider, error) {
		return tts, nil
	})
	runDone := make(chan error, 1)
	go func() { runDone <- child.Run(context.Background()) }()
	conn := d.serveText()
	return &identityScopedFixture{
		d: d, child: child, store: store, tts: tts, log: capLog, textConn: conn,
		cleanup: func() {
			_ = conn.Close()
			if err := <-runDone; err != nil {
				t.Errorf("Run returned error on close: %v", err)
			}
		},
	}
}

// sendRawKeysLine writes one raw keys line (the daemon's SendRaw seam).
func (f *identityScopedFixture) sendRawKeysLine(t *testing.T, line string) {
	t.Helper()
	if _, err := f.textConn.Write([]byte(line + "\n")); err != nil {
		t.Fatalf("write keys line: %v", err)
	}
}

// sendClipRender sends one clip_render frame to the child.
func (f *identityScopedFixture) sendClipRender(t *testing.T, callID string, spec voiceframe.ClipSpec) {
	t.Helper()
	f.d.sendLine(f.textConn, voiceframe.Frame{
		CallID: callID,
		Event:  voiceframe.EventClipRender,
		Clips:  []voiceframe.ClipSpec{spec},
	})
}

// TestPrewarmKeysIdentityScoped pins P2-H3 pin 1: call A's keys line
// (a LIVE call id, exactly what the daemon's sendKeysFrame ships), then a
// prewarm clip_render for employee B => B's clip renders under B's
// identity. RED-proof: reverting to the last-writer-wins stash (stash
// every keys frame, read the latest one) makes this render with A's
// tts_vendor and Put A's meta under B's clip key.
func TestPrewarmKeysIdentityScoped(t *testing.T) {
	f := newIdentityScopedFixture(t)
	defer f.cleanup()

	// Live call A's keys line on the shared connection (the daemon's
	// real emission shape: stt/tts selectors, NO clip_* selectors — the
	// absent-invariant; see the daemon-side wire pin for the byte form).
	f.sendRawKeysLine(t, `{"call_id":"cc-live-a","event":"keys",`+
		`"stt_key":"s","tts_key":"t","stt_vendor":"deepgram","tts_vendor":"openai",`+
		`"tts_voice":"alloy"}`)
	// Employee B's prewarm identity line (voice_prewarm.go prewarmSendKeys
	// shape: call id prewarm:<employee>, clip selectors).
	f.sendRawKeysLine(t, `{"call_id":"prewarm:emp-b","event":"keys",`+
		`"stt_key":"s2","tts_key":"t2","tts_vendor":"qwen3","tts_voice":"vivian",`+
		`"clip_class":"ephemeral","clip_sweep_max_keyed":17,"clip_sweep_ttl_min":3}`)

	// The B render is the same call id its keys line carried (the daemon
	// stamps prewarm:<employee> on both).
	const textB = "Thanks for calling Acme."
	keyB := clipstore.ClipKey(textB, "qwen3", "", "vivian", nil)
	f.sendClipRender(t, PrewarmCallIDPrefix+"emp-b", voiceframe.ClipSpec{Key: keyB, Text: textB})

	// Exactly one clip_ready, ok:true for B's key.
	for {
		fr := f.d.waitFrameTimeout(t, 5*time.Second)
		if fr == nil {
			t.Fatal("no clip_ready for the prewarm render")
		}
		if fr.Event != voiceframe.EventClipReady {
			continue // a non-ready frame; keep draining
		}
		if fr.CallID != PrewarmCallIDPrefix+"emp-b" || fr.Key != keyB || fr.OK == nil || !*fr.OK {
			t.Fatalf("clip_ready = call_id:%s key:%s ok:%v, want ok:true for %s under prewarm:emp-b",
				fr.CallID, fr.Key, fr.OK, keyB)
		}
		break
	}

	if !f.store.Has(keyB) {
		t.Fatalf("B's prewarm clip did not persist (the render must succeed under B's own identity)")
	}
	_, meta, err := f.store.Get(keyB)
	if err != nil {
		t.Fatalf("get B's clip: %v", err)
	}
	// THE IDENTITY ASSERTION: the meta must carry B's prewarm identity,
	// never the live call's (openai/alloy would prove the render
	// inherited the last-writer keys).
	if meta.Vendor != "qwen3" || meta.Voice != "vivian" {
		t.Fatalf("clip rendered under the WRONG identity: vendor=%q voice=%q, want qwen3/vivian (employee B's prewarm identity, not live call A's openai/alloy)", meta.Vendor, meta.Voice)
	}
	if meta.Class != clipstore.ClassEphemeral || meta.Ref != "emp-b" {
		t.Errorf("meta class/ref = %q/%q, want the keys-line class and the employee-suffix ref (CP6)", meta.Class, meta.Ref)
	}
	// And the render provider was built from B's identity too.
	if got := f.tts.calls(); len(got) != 1 || got[0] != textB {
		t.Errorf("provider Speak calls = %v, want exactly %q", got, textB)
	}
}

// TestPrewarmRenderNoIdentityFailClosed pins P2-H3 pin 3: a prewarm
// render whose own id has NO stashed identity resolves fail-closed —
// every key answers ok:false, nothing is stored, nothing synthesizes,
// and a WARN names the missing identity — even though OTHER identities
// (a live call's, another employee's prewarm) are present on the same
// connection. The stale-connection fallback is the exact bug shape.
func TestPrewarmRenderNoIdentityFailClosed(t *testing.T) {
	f := newIdentityScopedFixture(t)
	defer f.cleanup()

	// A live call's keys AND another employee's prewarm keys both land
	// first: under last-writer-wins either would have satisfied the
	// render. Under the identity-scoped stash neither can.
	f.sendRawKeysLine(t, `{"call_id":"cc-live-a","event":"keys",`+
		`"stt_key":"s","tts_key":"t","tts_vendor":"openai","tts_voice":"alloy"}`)
	f.sendRawKeysLine(t, `{"call_id":"prewarm:emp-other","event":"keys",`+
		`"stt_key":"s2","tts_key":"t2","tts_vendor":"qwen3","tts_voice":"vivian"}`)
	waitFor(t, func() bool {
		_, ok := f.child.prewarmKeysFor(PrewarmCallIDPrefix + "emp-other")
		return ok
	})

	// A render for an id with NO keys line ever sent.
	const text = "No identity for this one."
	key := clipstore.ClipKey(text, "qwen3", "", "vivian", nil)
	f.sendClipRender(t, PrewarmCallIDPrefix+"emp-nobody", voiceframe.ClipSpec{Key: key, Text: text})

	// The clip_ready ok:false echo still fires (CP6 degradation).
	fr := f.d.waitFrameTimeout(t, 5*time.Second)
	if fr == nil || fr.Event != voiceframe.EventClipReady || fr.Key != key || fr.OK == nil || *fr.OK {
		t.Fatalf("clip_ready = %+v, want ok:false for %s (fail-closed)", fr, key)
	}
	// Nothing stored, nothing synthesized (no fallback to the stale
	// connection keys — the wrong-identity Put never happens).
	if f.store.Has(key) {
		t.Error("a no-identity render wrote to the store (must fail closed)")
	}
	if n := f.tts.count(); n != 0 {
		t.Errorf("a no-identity render synthesized %d times, want 0", n)
	}
	// And the WARN names the fail-closed reason (operator-visible: the
	// daemon-side silence otherwise hides the missing identity line).
	waitFor(t, func() bool {
		return f.log.contains("voicechild: prewarm render before identity keys line") &&
			strings.Contains(f.log.everything(), "call_id="+PrewarmCallIDPrefix+"emp-nobody")
	})
}
