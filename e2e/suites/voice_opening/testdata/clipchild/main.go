// Command clipchild is the voice_opening suite's hermetic child stand-in.
//
// COPIED from e2e/suites/voice_clips/testdata/clipchild (the filler-clip
// tree's gate child) and kept suite-local on purpose: the e2e convention
// is one self-contained package per suite, and the voice_clips suite is
// frozen for this tree. The copy is unmodified except for this header, so
// the audio/material behaviour it proves is byte-identical to the tree's
// existing child stand-in. Nothing here is production code.
//
// It is the same fake as the voice_clips suite's: like the
// voice-lifecycle fakechild it speaks C1 over
// the REAL daemon text socket and C2 over the per-call audio pairs and
// exposes a control socket the suite drives/observes — with THREE
// clip-era additions the shared fakechild cannot make (sibling suites
// depend on it unchanged):
//
//  1. EVERY daemon->child frame is mirrored to the control socket with
//     its RAW line verbatim (keys lines mirrored with key VALUES
//     redacted), so the suite can assert the exact C3 wire shapes the
//     daemon planner emits (clip_render clips arrays and say clip_id
//     never survive a re-encode through the sibling's stripped frame
//     struct).
//  2. clip_render handling: for each {key,text} not present in the REAL
//     clipstore (internal/voice/clipstore, Contract C2 paths under the
//     daemon's MEEPT_HOME), synthesize through the SAME providers.NewTTS
//     adapter the real child constructs from the keys line, store via
//     Put, and answer one C3 clip_ready frame (ok:true/false).
//  3. say with clip_id + store hit: stream the stored PCM to the .out
//     socket with NO provider call; miss/absent: today's live Speak
//     path (the fake TTS endpoint can be configured slow, which is how
//     the suite proves cached filler latency).
//
// CONTRACT PROVENANCE: render/playback CODE here is a suite-local driver
// over the real clipstore package + real provider adapter; the REAL
// child-side semantics are unit-pinned in internal/voicechild
// (clip_playback_test.go + leaf 03's own suite). What THIS binary proves
// e2e is the DAEMON side: keys -> clip_render emission, pool->file set
// equality, identity-change regeneration, say frames carrying clip_id,
// and farewell-before-end ordering.
//
// Barge-in/STT/turn-confirm machinery is deliberately absent — the
// voice_clips scenarios never exercise it, and a missing feature here
// must not be mistaken for a daemon bug.
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/bhodgens/meept/internal/voice/clipstore"
	"github.com/bhodgens/meept/internal/voicechild"
	"github.com/bhodgens/meept/internal/voicechild/providers"
	"github.com/bhodgens/meept/internal/voiceframe"
)

// ctrlMsg is one control-socket message (either direction). Raw carries
// the verbatim mirrored line (daemon->child frames only).
type ctrlMsg struct {
	Ctrl      string `json:"ctrl"`
	CallID    string `json:"call_id,omitempty"`
	Text      string `json:"text,omitempty"`
	Last      *bool  `json:"last,omitempty"`
	From      string `json:"from,omitempty"`
	To        string `json:"to,omitempty"`
	Direction string `json:"direction,omitempty"`
	Raw       string `json:"raw,omitempty"`
}

// keysWire mirrors the daemon keys line fields (same JSON keys; values of
// stt_key/tts_key are consumed here and REDACTED before mirroring).
type keysWire struct {
	CallID     string `json:"call_id"`
	Event      string `json:"event"`
	STTKey     string `json:"stt_key"`
	TTSKey     string `json:"tts_key"`
	STTVendor  string `json:"stt_vendor"`
	STTModel   string `json:"stt_model"`
	STTBaseURL string `json:"stt_base_url"`
	TTSVendor  string `json:"tts_vendor"`
	TTSModel   string `json:"tts_model"`
	TTSBaseURL string `json:"tts_base_url"`
	TTSVoice   string `json:"tts_voice"`
	// CP6 prewarm selectors. The daemon ships them only on the reserved
	// prewarm call id's keys line; the render lane reads them.
	ClipClass         string `json:"clip_class,omitempty"`
	ClipSweepMaxKeyed int    `json:"clip_sweep_max_keyed,omitempty"`
	ClipSweepTTLMin   int    `json:"clip_sweep_ttl_min,omitempty"`
}

// clipRenderWire mirrors the C3 clip_render line: {"event":
// "clip_render","call_id":"...","clips":[{"key":...,"text":...}]}.
type clipRenderWire struct {
	Event  string `json:"event"`
	CallID string `json:"call_id"`
	Clips  []struct {
		Key  string `json:"key"`
		Text string `json:"text"`
	} `json:"clips"`
}

type callState struct {
	tts      voicechild.TTSProvider
	ident    keysWire // selectors only (keys zeroed after construction)
	out      net.Conn
	sayQ     chan voiceframe.Frame
	gen      uint64 // bumped by clear: playback of a superseded gen dies
	closed   bool
	inParked bool // .in reader dialed once
}

type child struct {
	mu          sync.Mutex
	ctrlWriteMu sync.Mutex            // serializes whole-line ctrl writes
	conns       map[net.Conn]struct{} // control conns
	text        net.Conn

	audioDir string
	store    *clipstore.Store

	calls map[string]*callState

	// Prewarm render lane (CP6), CONNECTION scoped like the real child
	// (internal/voicechild/prewarmKeysFor): the daemon ships a keys line
	// addressed to the reserved prewarm call id, then clip_render frames
	// under that id, with no live call pipeline anywhere.
	prewarmIdent keysWire
	prewarmTTS   voicechild.TTSProvider
	prewarmSeen  bool

	// Keyed single-flight over CLIP renders (bughunt 2026-12-02 CI): the
	// warm call's live render and the next call's prewarm render overlap
	// on the shared connection — both checked Has -> miss -> Speak before
	// either Put, and the same text was synthesized twice on the 2-core CI
	// box (the e2e pin "at most the one prewarm render"). Keyed by clip
	// key: the first claimant owns the render and releases the flight on
	// exit; a later claimant waits (the suite's TTS can be slow), then
	// re-checks the store — a landed Put answers the hit (touch +
	// ok:true), a failed owner releases the waiter to render itself.
	flightsMu sync.Mutex
	flights   map[string]chan struct{}
}

// renderFlightFor claims the keyed flight for spec.Key: ok=true means an
// EXISTING flight was joined (the caller is a waiter; wait on it, then
// re-check the store); ok=false means the caller CREATED the flight and
// owns the render (it must call renderFlightDone when the render ends).
func (c *child) renderFlightFor(key string) (chan struct{}, bool) {
	c.flightsMu.Lock()
	defer c.flightsMu.Unlock()
	if c.flights == nil {
		c.flights = make(map[string]chan struct{})
	}
	if done, ok := c.flights[key]; ok {
		return done, true
	}
	done := make(chan struct{})
	c.flights[key] = done
	return done, false
}

// renderFlightDone releases the key's flight (close + map delete), waking
// every waiter and keeping the map leak-free. Only the owning claimant
// calls it, exactly once per render.
func (c *child) renderFlightDone(key string, done chan struct{}) {
	c.flightsMu.Lock()
	if cur, ok := c.flights[key]; ok && cur == done {
		delete(c.flights, key)
	}
	c.flightsMu.Unlock()
	close(done)
}

// renderFlightWait blocks until the flight completes or ctx is done.
func (c *child) renderFlightWait(ctx context.Context, done chan struct{}) bool {
	select {
	case <-done:
		return true
	case <-ctx.Done():
		return false
	}
}

// renderFlightedShared renders ONE {key,text} spec under the keyed
// single-flight (the body both render handlers share). ok=false when the
// caller should answer clip_ready false (nil tts / speak failure / Put
// failure); the CALLER still owns the Put meta shape, so the speak+Put
// closure receives the identity pre-resolved.
func (c *child) renderFlightedShared(ctx context.Context, key, text string, render func() bool) bool {
	done, isWaiter := c.renderFlightFor(key)
	if !isWaiter {
		defer c.renderFlightDone(key, done)
		return render()
	}
	if !c.renderFlightWait(ctx, done) {
		return false // cancelled while waiting
	}
	if c.store.Has(key) {
		noteErr("prewarm touch:", c.store.Touch(key))
		return true // the owner's Put landed: serve the cache, zero synth
	}
	return render() // the owner failed: render here
}

func (c *child) toCtrl(m ctrlMsg) {
	b, err := json.Marshal(m)
	if err != nil {
		return
	}
	c.mu.Lock()
	conns := make([]net.Conn, 0, len(c.conns))
	for conn := range c.conns {
		conns = append(conns, conn)
	}
	c.mu.Unlock()
	// Serialize whole-line writes: concurrent mirrors (text reader +
	// playback worker + heartbeat) must never interleave JSON lines.
	c.ctrlWriteMu.Lock()
	defer c.ctrlWriteMu.Unlock()
	for _, conn := range conns {
		if _, werr := conn.Write(append(b, '\n')); werr != nil {
			noteErr("ctrl write:", werr) // observer lane; harness discards stderr
		}
	}
}

func (c *child) logf(ccid, format string, args ...any) {
	c.toCtrl(ctrlMsg{Ctrl: "log", CallID: ccid, Text: fmt.Sprintf(format, args...)})
}

// call returns (lazily creating) the call's state and arms its playback
// worker exactly once, at creation, under c.mu.
func (c *child) call(ccid string) *callState {
	c.mu.Lock()
	st, ok := c.calls[ccid]
	if !ok {
		st = &callState{sayQ: make(chan voiceframe.Frame, 32)}
		c.calls[ccid] = st
		c.mu.Unlock()
		go c.playback(ccid)
		return st
	}
	c.mu.Unlock()
	return st
}

// sendFrame writes one child->daemon C1 line.
func (c *child) sendFrame(f any) error {
	c.mu.Lock()
	conn := c.text
	c.mu.Unlock()
	if conn == nil {
		return fmt.Errorf("clipchild: no text connection")
	}
	b, err := json.Marshal(f)
	if err != nil {
		return err
	}
	_, err = conn.Write(append(b, '\n'))
	return err
}

// redactKeysLine strips stt_key/tts_key VALUES for the mirror (the
// sibling's posture: key material never leaves the child).
func redactKeysLine(line string) string {
	var m map[string]any
	if err := json.Unmarshal([]byte(line), &m); err != nil {
		return line
	}
	if s, ok := m["stt_key"].(string); ok && s != "" {
		m["stt_key"] = "[REDACTED]"
	}
	if s, ok := m["tts_key"].(string); ok && s != "" {
		m["tts_key"] = "[REDACTED]"
	}
	b, err := json.Marshal(m)
	if err != nil {
		return line
	}
	return string(b)
}

// handleLine processes one raw daemon->child line: mirror it, then act
// on the clip-relevant events.
func (c *child) handleLine(line string) {
	var probe struct {
		CallID string `json:"call_id"`
		Event  string `json:"event"`
	}
	if err := json.Unmarshal([]byte(line), &probe); err != nil {
		c.toCtrl(ctrlMsg{Ctrl: "log", Text: "clipchild rx unparseable: " + line})
		return
	}
	mirrorRaw := line
	switch probe.Event {
	case "keys":
		mirrorRaw = redactKeysLine(line)
		var k keysWire
		if err := json.Unmarshal([]byte(line), &k); err == nil {
			c.handleKeys(k)
		}
	case "clip_render":
		var r clipRenderWire
		if err := json.Unmarshal([]byte(line), &r); err == nil {
			if strings.HasPrefix(r.CallID, voicechild.PrewarmCallIDPrefix) {
				go c.handlePrewarmRender(r)
			} else {
				go c.handleClipRender(r)
			}
		}
	case "say":
		var f voiceframe.Frame
		if err := json.Unmarshal([]byte(line), &f); err == nil {
			st := c.call(f.CallID)
			st.sayQ <- f
		}
	case "clear":
		st := c.call(probe.CallID)
		c.mu.Lock()
		st.gen++
		c.mu.Unlock()
	case "end":
		c.mu.Lock()
		if st, ok := c.calls[probe.CallID]; ok {
			st.closed = true
		}
		c.mu.Unlock()
	case "open":
		// Answer exactly like the real child (the local-leg topology is
		// unused by this suite but the open frame must not go unhandled).
		noteErr("open setup send:", c.sendFrame(map[string]any{
			"call_id": probe.CallID, "event": "setup",
			"codec": "L16", "sample_rate": 16000,
		}))
	}
	c.toCtrl(ctrlMsg{Ctrl: "frame", CallID: probe.CallID, Raw: mirrorRaw})
}

// handleKeys constructs the call's REAL TTS adapter from the keys line
// (same C3 dispatch cmd/meept-voice installs) and stores the identity
// selectors for render meta.
//
// A keys line addressed to the reserved prewarm call id (CP6) arms the
// CONNECTION-scoped render lane instead: there is no pipeline for that id,
// and the very next clip_render under the same id must render with exactly
// this identity (internal/voicechild/prewarmKeysFor).
func (c *child) handleKeys(k keysWire) {
	if strings.HasPrefix(k.CallID, voicechild.PrewarmCallIDPrefix) {
		tts, err := providers.NewTTS(voicechild.ProviderConfig{
			Vendor:     k.TTSVendor,
			Model:      k.TTSModel,
			BaseURL:    k.TTSBaseURL,
			Voice:      k.TTSVoice,
			SampleRate: 16000,
		}, k.TTSKey)
		if err != nil {
			c.logf(k.CallID, "clipchild prewarm tts construct failed: %v", err)
			return
		}
		k.STTKey, k.TTSKey = "", ""
		c.mu.Lock()
		c.prewarmTTS = tts
		c.prewarmIdent = k
		c.prewarmSeen = true
		c.mu.Unlock()
		c.logf(k.CallID, "clipchild prewarm tts constructed vendor=%s class=%q", k.TTSVendor, k.ClipClass)
		return
	}
	st := c.call(k.CallID)
	tts, err := providers.NewTTS(voicechild.ProviderConfig{
		Vendor:     k.TTSVendor,
		Model:      k.TTSModel,
		BaseURL:    k.TTSBaseURL,
		Voice:      k.TTSVoice,
		SampleRate: 16000, // this suite streams the fake endpoint at the negotiated rate
	}, k.TTSKey)
	if err != nil {
		c.logf(k.CallID, "clipchild tts construct failed: %v", err)
		return
	}
	k.STTKey, k.TTSKey = "", ""
	c.mu.Lock()
	st.tts = tts
	st.ident = k
	c.mu.Unlock()
	c.logf(k.CallID, "clipchild tts constructed vendor=%s model=%s voice=%s", k.TTSVendor, k.TTSModel, k.TTSVoice)
}

// ensureOut dials the call's .out socket once (lazy: the daemon listens
// from media start onward).
func (c *child) ensureOut(ccid string) net.Conn {
	st := c.call(ccid)
	c.mu.Lock()
	if st.out != nil {
		out := st.out
		c.mu.Unlock()
		return out
	}
	c.mu.Unlock()
	out, err := net.Dial("unix", filepath.Join(c.audioDir, ccid+".out"))
	if err != nil {
		c.logf(ccid, "clipchild dial .out: %v", err)
		return nil
	}
	c.mu.Lock()
	st.out = out
	c.mu.Unlock()
	return out
}

// playback drains the say queue in wire order: clip_id + store hit
// streams stored PCM with ZERO provider calls; otherwise today's live
// Speak.
func (c *child) playback(ccid string) {
	st := c.call(ccid)
	for f := range st.sayQ {
		c.mu.Lock()
		gen := st.gen
		c.mu.Unlock()
		out := c.ensureOut(ccid)
		if out == nil {
			c.logf(ccid, "clipchild say dropped (no audio out) text=%q", f.Text)
			continue
		}
		var pcm io.ReadCloser
		source := "live"
		started := time.Now()
		if f.ClipID != "" && c.store.Has(f.ClipID) {
			rc, _, err := c.store.Get(f.ClipID)
			if err == nil {
				pcm = rc
				source = "clip"
			}
		}
		if pcm == nil {
			c.mu.Lock()
			tts := st.tts
			c.mu.Unlock()
			if tts == nil {
				c.logf(ccid, "clipchild say: no tts adapter, text=%q", f.Text)
				continue
			}
			r, err := tts.Speak(context.Background(), f.Text)
			if err != nil {
				c.logf(ccid, "clipchild live speak failed: %v", err)
				continue
			}
			pcm = r
		}
		buf := make([]byte, 640)
		total := 0
		for {
			c.mu.Lock()
			curGen := st.gen
			c.mu.Unlock()
			if curGen != gen {
				noteErr("barge-in abort close:", pcm.Close())
				c.logf(ccid, "clipchild playback aborted clip=%s", f.ClipID)
				break
			}
			n, rerr := pcm.Read(buf)
			if n > 0 {
				if _, werr := out.Write(buf[:n]); werr != nil {
					break
				}
				total += n
			}
			if rerr != nil {
				noteErr("drain close:", pcm.Close())
				break
			}
		}
		c.logf(ccid, "clipchild say-played source=%s key=%q bytes=%d ms=%d",
			source, f.ClipID, total, time.Since(started).Milliseconds())
	}
}

// handleClipRender renders misses through the call's adapter and answers
// clip_ready per spec (C3). Each miss rides the keyed single-flight: the
// prewarm lane may be rendering this exact key concurrently.
func (c *child) handleClipRender(r clipRenderWire) {
	st := c.call(r.CallID)
	for _, spec := range r.Clips {
		if c.store.Has(spec.Key) {
			c.logf(r.CallID, "clipchild render-skip key=%s", spec.Key)
			continue // existing key: no synth, no re-emit (leaf-03 parity; CP-4 ambiguity noted in 00T)
		}
		c.mu.Lock()
		tts := st.tts
		ident := st.ident
		c.mu.Unlock()
		ok := c.renderFlightedShared(context.Background(), spec.Key, spec.Text, func() bool {
			if tts == nil {
				return false
			}
			buf, err := speakAll(tts, spec.Text)
			if err != nil {
				c.logf(r.CallID, "clipchild render speak failed key=%s: %v", spec.Key, err)
				return false
			}
			rerr := c.store.Put(spec.Key, clipstore.Meta{
				Key:        spec.Key,
				Text:       spec.Text,
				Vendor:     ident.TTSVendor,
				Model:      ident.TTSModel,
				Voice:      ident.TTSVoice,
				SampleRate: 16000,
				Bytes:      int64(len(buf)),
				CreatedAt:  time.Now().UTC(),
			}, strings.NewReader(string(buf)))
			if rerr != nil {
				c.logf(r.CallID, "clipchild render store failed key=%s: %v", spec.Key, rerr)
				return false
			}
			c.logf(r.CallID, "clipchild rendered key=%s bytes=%d", spec.Key, len(buf))
			return true
		})
		// C3: {"event":"clip_ready","call_id":"<ccid>","key":"<64 hex>","ok":true}
		if err := c.sendFrame(map[string]any{
			"event": "clip_ready", "call_id": r.CallID, "key": spec.Key, "ok": ok,
		}); err != nil {
			c.logf(r.CallID, "clipchild clip_ready send: %v", err)
		}
	}
}

// handlePrewarmRender is the CP6 render lane for the reserved call id: NO
// pipeline, NO audio socket, NO say path. A store hit answers clip_ready
// true with zero synthesis and a Touch (CP1 LRU); a miss synthesises
// through the identity the prewarm keys line armed under the keyed
// single-flight (the warm call's live render may hold this exact key
// mid-Speak), Puts the clip with Meta.Class = the keys-line class and
// Meta.Ref = the call-id suffix (the employee id), then answers clip_ready
// echoing the SAME call id. Every failure answers ok:false and writes
// nothing — the daemon treats that as not-ready and never waits (CP6
// degradation).
func (c *child) handlePrewarmRender(r clipRenderWire) {
	ref := strings.TrimPrefix(r.CallID, voicechild.PrewarmCallIDPrefix)
	c.mu.Lock()
	tts := c.prewarmTTS
	ident := c.prewarmIdent
	seen := c.prewarmSeen
	c.mu.Unlock()
	if !seen {
		c.logf(r.CallID, "clipchild prewarm render before keys line")
	}
	class := clipstore.Meta{Class: ident.ClipClass}.EffectiveClass()
	for _, spec := range r.Clips {
		ok := false
		switch {
		case spec.Key == "":
			c.logf(r.CallID, "clipchild prewarm render entry with empty key")
		case c.store.Has(spec.Key):
			noteErr("prewarm touch:", c.store.Touch(spec.Key))
			c.logf(r.CallID, "clipchild render-skip key=%s", spec.Key)
			ok = true
		case tts == nil || !seen:
			// Warned above; the clip_ready echo still fires per key.
		default:
			ok = c.renderFlightedShared(context.Background(), spec.Key, spec.Text, func() bool {
				buf, err := speakAll(tts, spec.Text)
				if err != nil {
					c.logf(r.CallID, "clipchild prewarm render speak failed key=%s: %v", spec.Key, err)
					return false
				}
				rerr := c.store.Put(spec.Key, clipstore.Meta{
					Key:        spec.Key,
					Text:       spec.Text,
					Vendor:     ident.TTSVendor,
					Model:      ident.TTSModel,
					Voice:      ident.TTSVoice,
					SampleRate: 16000,
					Bytes:      int64(len(buf)),
					Class:      class,
					Ref:        ref,
					CreatedAt:  time.Now().UTC(),
				}, strings.NewReader(string(buf)))
				if rerr != nil {
					c.logf(r.CallID, "clipchild prewarm store failed key=%s: %v", spec.Key, rerr)
					return false
				}
				c.logf(r.CallID, "clipchild prewarm rendered key=%s bytes=%d class=%s", spec.Key, len(buf), class)
				return true
			})
		}
		// C3: one clip_ready per key, echoing the RECEIVED call id.
		if err := c.sendFrame(map[string]any{
			"event": "clip_ready", "call_id": r.CallID, "key": spec.Key, "ok": ok,
		}); err != nil {
			c.logf(r.CallID, "clipchild prewarm clip_ready send: %v", err)
		}
	}
}

// speakAll synthesises one line and drains it. A failed drain is retried
// ONCE so a transport hiccup in the stand-in endpoint is never mistaken for
// a render-lane failure; a second failure is a real failure.
func speakAll(tts voicechild.TTSProvider, text string) ([]byte, error) {
	var lastErr error
	for attempt := 0; attempt < 2; attempt++ {
		pcm, err := tts.Speak(context.Background(), text)
		if err != nil {
			return nil, err
		}
		buf, rerr := io.ReadAll(pcm)
		noteErr("sink close:", pcm.Close())
		if rerr == nil {
			return buf, nil
		}
		lastErr = rerr
	}
	return nil, lastErr
}

func firstErr(a, b error) error {
	if a != nil {
		return a
	}
	return b
}

// noteErr logs a benign transport/close error to stderr. The harness
// discards this binary's stderr, so the call changes neither frame timing
// nor frame content — it exists so no error is silently ignored.
func noteErr(op string, err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, "clipchild:", op, err)
	}
}

// handleCtrl acts on one suite command (subset of the sibling fakechild's
// protocol: setup/prompt/dial-audio).
func (c *child) handleCtrl(raw []byte) {
	var m ctrlMsg
	if err := json.Unmarshal(raw, &m); err != nil {
		return
	}
	switch m.Ctrl {
	case "setup":
		c.logf(m.CallID, "clipchild ctrl setup received")
		noteErr("ctrl setup send:", c.sendFrame(map[string]any{
			"call_id": m.CallID, "event": "setup",
			"from": m.From, "to": m.To, "direction": m.Direction,
			"codec": "L16", "sample_rate": 16000,
		}))
	case "prompt":
		f := map[string]any{"call_id": m.CallID, "event": "prompt", "text": m.Text}
		if m.Last != nil && *m.Last {
			f["last"] = true
		}
		noteErr("ctrl prompt send:", c.sendFrame(f))
	case "dial-audio":
		c.ensureOut(m.CallID)
		// Keep the .in read side parked (the splice writes inbound audio;
		// this suite never feeds a real STT).
		st := c.call(m.CallID)
		c.mu.Lock()
		already := st.inParked || st.closed
		st.inParked = true
		c.mu.Unlock()
		if !already {
			go func() {
				in, err := net.Dial("unix", filepath.Join(c.audioDir, m.CallID+".in"))
				if err != nil {
					return
				}
				buf := make([]byte, 4096)
				for {
					if _, err := in.Read(buf); err != nil {
						return
					}
				}
			}()
		}
	}
}

func main() {
	textSocket := flag.String("text-socket", "", "daemon text socket (C1)")
	audioDir := flag.String("audio-dir", "", "per-call audio pair dir (C2)")
	control := flag.String("control", "", "control socket path (suite drives)")
	flag.Parse()
	if *textSocket == "" || *audioDir == "" {
		fmt.Fprintln(os.Stderr, "clipchild: -text-socket and -audio-dir are required")
		os.Exit(2)
	}
	if *control == "" {
		*control = filepath.Join(filepath.Dir(*audioDir), "ctrl.sock")
	}

	token := ""
	line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
	token = strings.TrimSpace(line)
	if token == "" {
		fmt.Fprintln(os.Stderr, "clipchild: empty start token on stdin")
		os.Exit(3)
	}

	c := &child{
		conns:    map[net.Conn]struct{}{},
		audioDir: *audioDir,
		store:    clipstore.NewStore(), // $MEEPT_HOME/voice_clips (C2)
		calls:    map[string]*callState{},
	}

	conn, err := net.Dial("unix", *textSocket)
	if err != nil {
		fmt.Fprintf(os.Stderr, "clipchild: dial text socket: %v\n", err)
		os.Exit(4)
	}
	if _, err := fmt.Fprintf(conn, "%s\n", token); err != nil {
		fmt.Fprintf(os.Stderr, "clipchild: token proof: %v\n", err)
		os.Exit(6)
	}
	c.mu.Lock()
	c.text = conn
	c.mu.Unlock()

	ln, err := net.Listen("unix", *control)
	if err != nil {
		fmt.Fprintf(os.Stderr, "clipchild: listen control: %v\n", err)
		os.Exit(5)
	}
	go func() {
		for {
			ctrlConn, err := ln.Accept()
			if err != nil {
				return
			}
			c.mu.Lock()
			c.conns[ctrlConn] = struct{}{}
			c.mu.Unlock()
			go func() {
				sc := bufio.NewScanner(ctrlConn)
				sc.Buffer(make([]byte, 0, 16*1024), 1024*1024)
				for sc.Scan() {
					c.handleCtrl(sc.Bytes())
				}
				c.mu.Lock()
				delete(c.conns, ctrlConn)
				c.mu.Unlock()
				noteErr("ctrl conn close:", ctrlConn.Close())
			}()
		}
	}()

	textErr := make(chan error, 1)
	go func() {
		sc := bufio.NewScanner(conn)
		sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
		for sc.Scan() {
			c.handleLine(sc.Text())
		}
		textErr <- io.EOF
	}()

	c.toCtrl(ctrlMsg{Ctrl: "log", Text: "clipchild ready: text connected + ctrl listening"})

	sigs := make(chan os.Signal, 1)
	signal.Notify(sigs, syscall.SIGTERM, syscall.SIGINT)
	select {
	case <-sigs:
	case <-textErr:
	case <-time.After(24 * time.Hour):
	}
	if cerr := ln.Close(); cerr != nil {
		noteErr("shutdown listen close:", cerr)
	}
	if cerr := conn.Close(); cerr != nil {
		noteErr("shutdown text close:", cerr)
	}
}
