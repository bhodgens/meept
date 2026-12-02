package voicechild

// Unit-test gate T7 for plan tree 20261130-voice-opening-prewarm
// (master.md Contract CP6, Test Gate rows F10). TESTS ONLY: leaf
// 06-child-render-lane.md lands the prewarm mode. The build tag is
// lifted by that leaf; this file is never edited afterwards.
//
// Contract pins exercised here:
//
//	CP6  PrewarmCallIDPrefix = "prewarm:" — a clip_render whose call_id
//	     carries the prefix renders into the store with NO audio
//	     pipeline, then answers ONE clip_ready carrying the SAME call id.
//	CP6  Meta.Class = the keys-line clip_class (absent = "keyed") and
//	     Meta.Ref = the employee id from the call-id suffix.
//	CP6  A non-prewarm call id with no live pipeline stays on today's
//	     path: unknown call -> debug no-op, no clip_ready, no store write
//	     (the daemon never waits on a render it did not request).
//	CP1  A warm key answers clip_ready ok:true with zero synth.
//
// The fixture is deliberately pipeline-free: no setup frame, no audio
// pair sockets. A prewarm render must work exactly there — that absence
// IS the contract. Store is a temp dir (clipstore.NewStoreAt), never the
// user's $MEEPT_HOME.

import (
	"context"
	"fmt"
	"net"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/voice/clipstore"
	"github.com/bhodgens/meept/internal/voiceframe"
)

// prewarmGateFixture is a running child with a text socket, a temp clip
// store and a counting TTS provider, and NO call pipeline.
type prewarmGateFixture struct {
	d       *fakeDaemon
	child   *Child
	conn    net.Conn
	store   *clipstore.Store
	tts     *recordingTTS
	cleanup func()
}

func newPrewarmGateFixture(t *testing.T) *prewarmGateFixture {
	t.Helper()
	dir := shortTempDir(t)
	d := newFakeDaemon(t, dir)
	store := clipstore.NewStoreAt(filepath.Join(dir, "clips"))
	child := New(ChildConfig{
		TextSocketPath: filepath.Join(dir, "t.sock"),
		AudioDir:       dir,
		TokenReader:    strings.NewReader("tok\n"),
	})
	child.SetClipStore(store)
	tts := newRecordingTTS()
	child.SetProviderFactories(nil, func(ProviderConfig, string) (TTSProvider, error) {
		return tts, nil
	})
	runDone := make(chan error, 1)
	go func() { runDone <- child.Run(context.Background()) }()
	conn := d.serveText()
	if n := child.pipelineCount(); n != 0 {
		t.Fatalf("fixture is not pipeline-free: %d pipelines", n)
	}
	return &prewarmGateFixture{
		d: d, child: child, conn: conn, store: store, tts: tts,
		cleanup: func() {
			_ = conn.Close()
			if err := <-runDone; err != nil {
				t.Errorf("Run returned error on close: %v", err)
			}
		},
	}
}

// sendKeysLine sends the C1 keys line with the CP6 selectors (raw JSON so
// the test does not depend on the KeysFrame field names beyond the
// contract's wire keys). callID must be the SAME prewarm id the clip_render
// frames will carry (bughunt 2026-11-30 P2-H3: the stash is keyed by the
// keys line's own call id — an identity mismatched to its render never
// satisfies the lookup).
func (f *prewarmGateFixture) sendKeysLine(t *testing.T, callID, clipClass string) {
	t.Helper()
	line := fmt.Sprintf(`{"call_id":%q,"event":"keys","stt_key":"s","tts_key":"t",`+
		`"tts_vendor":"qwen3","tts_model":"","tts_voice":"vivian","clip_class":%q}`, callID, clipClass)
	if _, err := f.conn.Write([]byte(line + "\n")); err != nil {
		t.Fatalf("write keys line: %v", err)
	}
}

// TestPrewarmRenderNoPipeline pins F10/CP6: the prewarm frame renders and
// stores with no pipeline, and stamps the CP1 class + CP6 ref.
func TestPrewarmRenderNoPipeline(t *testing.T) {
	f := newPrewarmGateFixture(t)
	defer f.cleanup()
	f.sendKeysLine(t, PrewarmCallIDPrefix+"emp-1", clipstore.ClassEphemeral)

	const text = "Hi, this is Ava."
	key := clipstore.ClipKey(text, "qwen3", "", "vivian", nil)
	f.d.sendLine(f.conn, voiceframe.Frame{
		CallID: PrewarmCallIDPrefix + "emp-1",
		Event:  voiceframe.EventClipRender,
		Clips:  []voiceframe.ClipSpec{{Key: key, Text: text}},
	})

	frame := f.d.waitFrame(t)
	if frame.Event != voiceframe.EventClipReady {
		t.Fatalf("first frame = %q, want clip_ready (CP6)", frame.Event)
	}
	if frame.CallID != PrewarmCallIDPrefix+"emp-1" {
		t.Errorf("clip_ready call_id = %q, want %q (CP6: same call id echo)",
			frame.CallID, PrewarmCallIDPrefix+"emp-1")
	}
	if frame.Key != key {
		t.Errorf("clip_ready key = %q, want %q", frame.Key, key)
	}
	if frame.OK == nil || !*frame.OK {
		t.Fatalf("clip_ready ok = %v, want true", frame.OK)
	}

	if !f.store.Has(key) {
		t.Fatalf("prewarm render did not persist %s (CP6: renders into the store with no pipeline)", key)
	}
	_, meta, err := f.store.Get(key)
	if err != nil {
		t.Fatalf("get rendered clip: %v", err)
	}
	if meta.Class != clipstore.ClassEphemeral {
		t.Errorf("meta class = %q, want %q (CP6: Meta.Class = the keys-line clip_class)", meta.Class, clipstore.ClassEphemeral)
	}
	if meta.Ref != "emp-1" {
		t.Errorf("meta ref = %q, want the employee id from the call-id suffix (CP6)", meta.Ref)
	}
	if meta.Text != text {
		t.Errorf("meta text = %q, want the render text", meta.Text)
	}

	if n := f.child.pipelineCount(); n != 0 {
		t.Errorf("the prewarm render created %d pipelines, want 0 (CP6: no audio pipeline)", n)
	}
	if got := f.tts.calls(); len(got) != 1 || got[0] != text {
		t.Errorf("provider Speak calls = %v, want exactly one of %q", got, text)
	}
}

// TestPrewarmClipReadyEcho pins F10/CP6: exactly ONE clip_ready per
// requested key, and a warm re-request answers ok:true with zero synth.
func TestPrewarmClipReadyEcho(t *testing.T) {
	f := newPrewarmGateFixture(t)
	defer f.cleanup()
	f.sendKeysLine(t, PrewarmCallIDPrefix+"emp-2", "") // absent clip_class = "keyed" (CP6 default)

	const text = "Thanks for calling Acme."
	key := clipstore.ClipKey(text, "qwen3", "", "vivian", nil)
	render := voiceframe.Frame{
		CallID: PrewarmCallIDPrefix + "emp-2",
		Event:  voiceframe.EventClipRender,
		Clips:  []voiceframe.ClipSpec{{Key: key, Text: text}},
	}

	f.d.sendLine(f.conn, render)
	first := f.d.waitFrame(t)
	if first.Event != voiceframe.EventClipReady || first.Key != key || first.OK == nil || !*first.OK {
		t.Fatalf("first clip_ready = %+v, want ok:true for %s", first, key)
	}
	_, meta, err := f.store.Get(key)
	if err != nil {
		t.Fatalf("get rendered clip: %v", err)
	}
	if meta.Class != clipstore.ClassKeyed {
		t.Errorf("absent clip_class must default to %q, got %q (CP6)", clipstore.ClassKeyed, meta.Class)
	}

	// A second identical request is a warm hit: one more clip_ready, no
	// extra synth (CP1: a warm key costs one stat, never a synth call).
	before := f.tts.count()
	f.d.sendLine(f.conn, render)
	second := f.d.waitFrame(t)
	if second.Event != voiceframe.EventClipReady || second.Key != key || second.OK == nil || !*second.OK {
		t.Fatalf("warm re-request clip_ready = %+v, want ok:true", second)
	}
	if after := f.tts.count(); after != before {
		t.Errorf("warm re-request synthesized %d extra times (CP6/CP1: zero synth on a hit)", after-before)
	}

	// Exactly one clip_ready per requested key per frame: the queue holds
	// no third frame.
	select {
	case <-f.d.frameSignal:
		f.d.mu.Lock()
		var evs []string
		for _, fr := range f.d.queue {
			evs = append(evs, fr.Event+":"+fr.Key)
		}
		f.d.mu.Unlock()
		t.Fatalf("unexpected extra child frame(s): %v (CP6: ONE clip_ready per key)", evs)
	case <-time.After(200 * time.Millisecond):
	}
}

// TestPrewarmOutsidePrewarmCallID pins CP6's compatibility half: a
// clip_render for a call id with NO live pipeline and NO prewarm prefix is
// still a debug no-op — no clip_ready, nothing stored. An old daemon/child
// mismatch degrades silently, never errors the call.
func TestPrewarmOutsidePrewarmCallID(t *testing.T) {
	f := newPrewarmGateFixture(t)
	defer f.cleanup()
	f.sendKeysLine(t, PrewarmCallIDPrefix+"emp-nopipe", clipstore.ClassKeyed)

	const text = "Not a prewarm render."
	key := clipstore.ClipKey(text, "qwen3", "", "vivian", nil)
	f.d.sendLine(f.conn, voiceframe.Frame{
		CallID: "cc-no-such-call",
		Event:  voiceframe.EventClipRender,
		Clips:  []voiceframe.ClipSpec{{Key: key, Text: text}},
	})

	select {
	case <-f.d.frameSignal:
		f.d.mu.Lock()
		var evs []string
		for _, fr := range f.d.queue {
			evs = append(evs, fr.Event)
		}
		f.d.mu.Unlock()
		t.Fatalf("unknown non-prewarm call answered %v, want a silent no-op (CP6)", evs)
	case <-time.After(250 * time.Millisecond):
	}
	if f.store.Has(key) {
		t.Error("a non-prewarm render for an unknown call wrote to the store (CP6: no call, no pipeline, no render)")
	}
	if n := f.tts.count(); n != 0 {
		t.Errorf("a non-prewarm unknown-call render synthesized %d times, want 0", n)
	}
}
