package daemon

// Gate tests T2 (feature F2, master.md C4, leaf 03): VoiceWiring.routeFrame
// on EventSetup emits exactly one C1 keys frame through TextServer.Send,
// mapping VoiceConfig fields to the wire keys and resolving cloud keys
// from the secrets broker. Empty/missing cloud keys are sent as "" (the
// child factory fails the call), never skipped. A duplicate (idempotent)
// setup never re-sends.
//
// RED style: compiles against today's symbols; fails on the MISSING
// emission (verified: no producer of stt_key exists daemon-side today,
// master.md anchor note). Missing symbols named in comments:
//   leaf 03: sendKeysFrame on VoiceWiring + its routeFrame EventSetup
//     call (after loop registration, once per call)
//   leaf 01: VoiceConfig.TTSBaseURL (the other three fields already exist
//     via the voice-local-leg tree, orchestrator-verified cb8c8672)
//
// Seam deviation (documented per the leaf's Notes): TextServer is a
// concrete *voice.TextServer field on VoiceWiring (voice_wiring.go:301),
// not interface-injectable. We therefore run a REAL TextServer on a short
// temp-dir socket and connect a fake child over net.Dial (the established
// internal/voice/socket_test.go pattern); the fake child's raw received
// lines are the recording sender.

import (
	"bufio"
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/voice"
)

// keysEmitFixture builds a VoiceWiring whose TextServer is a REAL socket
// server with a fake child attached: the child's received raw lines are
// the recording-sender seam for C4.
type keysEmitFixture struct {
	w     *VoiceWiring
	lines chan string
}

func newKeysEmitFixture(t *testing.T) *keysEmitFixture {
	t.Helper()
	w, _ := newVoiceWiringForTest(t)

	// Replace the placeholder TextServer with a started one whose socket
	// path lives in a short temp dir (sun_path limit).
	dir := shortKeysDir(t)
	path := filepath.Join(dir, "keys-test.sock")
	srv := voice.NewTextServer(path, testLogger(t))
	ctx, cancel := context.WithCancel(context.Background())
	srvErr := make(chan error, 1)
	go func() { srvErr <- srv.Start(ctx) }()
	waitForSocket(t, path)
	w.TextServer = srv
	t.Cleanup(func() {
		cancel()
		srv.Close()
		if srvErr != nil {
			<-srvErr
		}
	})

	// Fake child: records every raw line the daemon sends. The dial
	// retries: os.Stat sees the socket file at bind() time, a beat
	// before listen() finishes accepting (ECONNREFUSED in that window
	// under suite load - the internal/voice/socket_test.go waitConn
	// pattern). A probe dial cannot be used to wait: the first
	// connection claims the single child slot.
	var conn net.Conn
	dialDeadline := time.Now().Add(5 * time.Second)
	for {
		var err error
		conn, err = net.Dial("unix", path)
		if err == nil {
			break
		}
		if time.Now().After(dialDeadline) {
			t.Fatalf("fake child dial: %v", err)
		}
		time.Sleep(2 * time.Millisecond)
	}
	lines := make(chan string, 16)
	go func() {
		br := bufio.NewScanner(conn)
		for br.Scan() {
			lines <- br.Text()
		}
		close(lines)
	}()
	t.Cleanup(func() { _ = conn.Close() })

	return &keysEmitFixture{w: w, lines: lines}
}

// TestVoiceKeysEmission (gate T2): setup frame -> exactly one keys line
// with the C4 config mapping + broker keys; duplicate setup -> still one.
func TestVoiceKeysEmission(t *testing.T) {
	f := newKeysEmitFixture(t)
	const ccid = "cc-keys-1"
	acquireFor(f.w, ccid)

	// Setup #1 -> exactly one keys line.
	f.w.routeFrame(voice.Frame{CallID: ccid, Event: voice.EventSetup})
	line := readKeysLine(t, f.lines)
	var wire map[string]any
	if err := json.Unmarshal([]byte(line), &wire); err != nil {
		t.Fatalf("keys line not JSON: %v: %s", err, line)
	}
	if wire["event"] != "keys" {
		t.Errorf("event = %v, want \"keys\"", wire["event"])
	}
	if wire["call_id"] != ccid {
		t.Errorf("call_id = %v, want %s", wire["call_id"], ccid)
	}
	// C4 config->wire mapping. The wiring test config sets
	// DefaultEmployee only, so vendor fields read the "empty = default"
	// rule: stt_vendor deepgram, tts_vendor openai (leaf 03's defaults
	// when config empty).
	wantStr := map[string]string{
		"stt_vendor": "deepgram",
		"tts_vendor": "openai",
		"stt_model":  "",
		"tts_model":  "",
		"tts_voice":  "",
	}
	for key, want := range wantStr {
		if got, _ := wire[key].(string); got != want {
			t.Errorf("wire %s = %v, want %q (C4 mapping; empty config = vendor default)", key, wire[key], want)
		}
	}
	// tts_base_url must exist as a wire key (NEW leaf 01 config field
	// mapped through): empty config sends "".
	if got, present := wire["tts_base_url"]; !present || got != "" {
		t.Errorf("missing symbol/behavior: wire tts_base_url = %v (present=%v), want \"\" key (leaf 01 VoiceConfig.TTSBaseURL + C4 mapping)", got, present)
	}

	// Duplicate setup (idempotent) -> still exactly one keys line.
	f.w.routeFrame(voice.Frame{CallID: ccid, Event: voice.EventSetup})
	select {
	case extra := <-f.lines:
		t.Fatalf("duplicate setup emitted a second line %q; keys send once per call (C4)", extra)
	case <-time.After(300 * time.Millisecond):
	}

	t.Cleanup(func() { f.w.releaseCall(ccid, voice.OutcomeHangup) })
}

// TestVoiceKeysEmissionUsesProfileResolution (local-leg leaf 04 tail,
// CL4): the keys line must carry the per-call employee_leg row's TTS
// model/voice over the top-level [voice] config. RED today: sendKeysFrame
// reads w.cfg directly, so the employee row is invisible to the wire.
func TestVoiceKeysEmissionUsesProfileResolution(t *testing.T) {
	f := newKeysEmitFixture(t)
	const ccid = "cc-keys-profile"
	// Employee row wins over top level per CL4 precedence; STT model has
	// no per-employee pin, so top level must still land.
	f.w.cfg.TTSModel = "global-model"
	f.w.cfg.TTSVoice = "global-voice"
	f.w.cfg.STTModel = "global-stt-model"
	f.w.cfg.EmployeeLeg = []config.EmployeeLegConfig{{
		Employee: f.w.cfg.DefaultEmployee,
		Leg:      voice.LegPhone,
		TTSModel: "employee-model",
		TTSVoice: "employee-voice",
	}}
	acquireFor(f.w, ccid)

	f.w.routeFrame(voice.Frame{CallID: ccid, Event: voice.EventSetup})
	line := readKeysLine(t, f.lines)
	var wire map[string]any
	if err := json.Unmarshal([]byte(line), &wire); err != nil {
		t.Fatalf("keys line not JSON: %v: %s", err, line)
	}
	wantStr := map[string]string{
		"tts_model":  "employee-model",
		"tts_voice":  "employee-voice",
		"stt_model":  "global-stt-model",
		"stt_vendor": "deepgram",
		"tts_vendor": "openai",
	}
	for key, want := range wantStr {
		if got, _ := wire[key].(string); got != want {
			t.Errorf("wire %s = %v, want %q (CL4: employee_leg row over top-level config)", key, wire[key], want)
		}
	}

	t.Cleanup(func() { f.w.releaseCall(ccid, voice.OutcomeHangup) })
}

// TestVoiceKeysEmissionTurnConfirmSelector (voice-startguard C1): the
// keys line carries turn_confirm_ms from voice.turn_confirm_ms — a
// hand-built fixture config (unset) sends 0 (legacy per-final dispatch,
// the pre-C1 behavior), and a config-set value threads through to the
// wire. The key is present even at 0 (no omitempty: the child decodes
// ABSENT as its own default, 0 as explicit legacy).
func TestVoiceKeysEmissionTurnConfirmSelector(t *testing.T) {
	f := newKeysEmitFixture(t)
	const ccid = "cc-keys-tc"
	acquireFor(f.w, ccid)

	f.w.routeFrame(voice.Frame{CallID: ccid, Event: voice.EventSetup})
	line := readKeysLine(t, f.lines)
	var wire map[string]any
	if err := json.Unmarshal([]byte(line), &wire); err != nil {
		t.Fatalf("keys line not JSON: %v: %s", err, line)
	}
	if got, present := wire["turn_confirm_ms"]; !present {
		t.Fatal("keys wire lacks turn_confirm_ms (C1 selector must ride the frame)")
	} else if v, ok := got.(float64); !ok || v != 0 {
		t.Errorf("wire turn_confirm_ms = %v, want 0 for an unset fixture VoiceConfig (0 = legacy per-final dispatch)", got)
	}
	f.w.releaseCall(ccid, voice.OutcomeHangup)

	// Config-set value threads through.
	const ccid2 = "cc-keys-tc2"
	acquireFor(f.w, ccid2)
	f.w.cfg.TurnConfirmMs = 1234
	f.w.routeFrame(voice.Frame{CallID: ccid2, Event: voice.EventSetup})
	line2 := readKeysLine(t, f.lines)
	wire2 := map[string]any{}
	if err := json.Unmarshal([]byte(line2), &wire2); err != nil {
		t.Fatalf("keys line not JSON: %v: %s", err, line2)
	}
	if got, _ := wire2["turn_confirm_ms"].(float64); got != 1234 {
		t.Errorf("wire turn_confirm_ms = %v, want 1234 (voice.turn_confirm_ms threaded to the keys frame)", wire2["turn_confirm_ms"])
	}
	t.Cleanup(func() { f.w.releaseCall(ccid2, voice.OutcomeHangup) })
}

// TestVoiceKeysEmissionDefaultConfigSends900 (C1 default threading): a
// DefaultConfig-shaped VoiceConfig — what the daemon actually runs with
// an unmodified install — puts 900 on the wire, proving the load
// boundary default reaches the child (aggregation ON out of the box).
func TestVoiceKeysEmissionDefaultConfigSends900(t *testing.T) {
	f := newKeysEmitFixture(t)
	const ccid = "cc-keys-tc3"
	acquireFor(f.w, ccid)
	f.w.cfg.TurnConfirmMs = config.DefaultConfig().Voice.TurnConfirmMs
	f.w.routeFrame(voice.Frame{CallID: ccid, Event: voice.EventSetup})
	line := readKeysLine(t, f.lines)
	var wire map[string]any
	if err := json.Unmarshal([]byte(line), &wire); err != nil {
		t.Fatalf("keys line not JSON: %v: %s", err, line)
	}
	if got, _ := wire["turn_confirm_ms"].(float64); got != 900 {
		t.Errorf("wire turn_confirm_ms = %v, want 900 (DefaultConfig.Voice.TurnConfirmMs)", wire["turn_confirm_ms"])
	}
	t.Cleanup(func() { f.w.releaseCall(ccid, voice.OutcomeHangup) })
}

// TestVoiceKeysEmissionEmptyCloudKeys sends "" for BOTH cloud keys when
// the broker lacks them: the line is still emitted (the child factory
// fails the call; the child and other calls stay up).
func TestVoiceKeysEmissionEmptyCloudKeys(t *testing.T) {
	f := newKeysEmitFixture(t)
	const ccid = "cc-keys-2"
	acquireFor(f.w, ccid)

	f.w.routeFrame(voice.Frame{CallID: ccid, Event: voice.EventSetup})
	line := readKeysLine(t, f.lines)
	var wire map[string]any
	if err := json.Unmarshal([]byte(line), &wire); err != nil {
		t.Fatalf("keys line not JSON: %v: %s", err, line)
	}
	for _, key := range []string{"stt_key", "tts_key"} {
		got, present := wire[key]
		if !present {
			t.Fatalf("missing behavior: wire key %s absent; empty cloud keys are SENT as \"\" not skipped (C4)", key)
		}
		if got != "" {
			t.Errorf("%s = %v, want \"\" (missing cloud key sent empty, not skipped)", key, got)
		}
	}
	if wire["event"] != "keys" {
		t.Errorf("event = %v, want \"keys\" (empty keys still emit the frame)", wire["event"])
	}
	t.Cleanup(func() { f.w.releaseCall(ccid, voice.OutcomeHangup) })
}

// readKeysLine returns the first keys-event line the fake child receives.
func readKeysLine(t *testing.T, lines <-chan string) string {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case line, ok := <-lines:
			if !ok {
				t.Fatal("fake child line stream closed before any keys line")
			}
			if strings.Contains(line, `"keys"`) {
				return line
			}
			continue // a non-keys frame (e.g. say filler); keep scanning
		case <-time.After(200 * time.Millisecond):
		}
	}
	t.Fatal("missing behavior: no keys line emitted on EventSetup (leaf 03: routeFrame never sends keys)")
	return ""
}

func waitForSocket(t *testing.T, path string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(path); err == nil {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("socket %s never appeared", path)
}

func shortKeysDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "vkeys")
	if err != nil {
		t.Fatalf("MkdirTemp: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

// TestVoiceKeysEmissionMinTurnWordsSelector (voice-microfrag): the keys
// line always carries min_turn_words from voice.min_turn_words — a
// hand-built fixture config (unset) sends 0 (gate disabled = legacy),
// and a config-set value threads through. Mirrors
// TestVoiceKeysEmissionTurnConfirmSelector; unlike that selector, 0 is
// both the absent-default and the disabled value, but the wire sends it
// always (no omitempty, the keys-wire convention).
func TestVoiceKeysEmissionMinTurnWordsSelector(t *testing.T) {
	f := newKeysEmitFixture(t)
	const ccid = "cc-keys-mtw"
	acquireFor(f.w, ccid)

	f.w.routeFrame(voice.Frame{CallID: ccid, Event: voice.EventSetup})
	line := readKeysLine(t, f.lines)
	var wire map[string]any
	if err := json.Unmarshal([]byte(line), &wire); err != nil {
		t.Fatalf("keys line not JSON: %v: %s", err, line)
	}
	if got, present := wire["min_turn_words"]; !present {
		t.Fatal("keys wire lacks min_turn_words (short-final gate selector must ride the frame)")
	} else if v, ok := got.(float64); !ok || v != 0 {
		t.Errorf("wire min_turn_words = %v, want 0 for an unset fixture VoiceConfig (0 = gate disabled)", got)
	}
	f.w.releaseCall(ccid, voice.OutcomeHangup)

	// Config-set value threads through.
	const ccid2 = "cc-keys-mtw2"
	acquireFor(f.w, ccid2)
	f.w.cfg.MinTurnWords = 2
	f.w.routeFrame(voice.Frame{CallID: ccid2, Event: voice.EventSetup})
	line2 := readKeysLine(t, f.lines)
	wire2 := map[string]any{}
	if err := json.Unmarshal([]byte(line2), &wire2); err != nil {
		t.Fatalf("keys line not JSON: %v: %s", err, line2)
	}
	if got, _ := wire2["min_turn_words"].(float64); got != 2 {
		t.Errorf("wire min_turn_words = %v, want 2 (voice.min_turn_words threaded to the keys frame)", got)
	}
	t.Cleanup(func() { f.w.releaseCall(ccid2, voice.OutcomeHangup) })
}

// TestVoiceKeysEmissionGateImprovementSelectors (voice-peragent leaf
// 01): the keys line carries the gate improvements from the RESOLVED
// per-employee acoustic set. Pins:
//   - exempt_phrases is ALWAYS present as an array (the emit site
//     normalizes a nil global list to config.DefaultVoiceExemptPhrases,
//     so the child's "absent = no exemptions" legacy default never
//     binds behind a current daemon);
//   - energy_gate/min_rms/fragment_decay_s/reply_exempt_s thread from
//     the globals, alongside the now-resolved turn_confirm_ms and
//     min_turn_words;
//   - an employee_leg row override beats the global on EVERY one of
//     them (row > global, voice.ResolveAcoustics), including an
//     explicit-false energy_gate overriding a true global.
func TestVoiceKeysEmissionGateImprovementSelectors(t *testing.T) {
	f := newKeysEmitFixture(t)
	const ccid = "cc-keys-gate"
	acquireFor(f.w, ccid)
	f.w.cfg.MinTurnWords = 3
	f.w.cfg.EnergyGate = true
	f.w.cfg.MinRMS = 1500
	f.w.cfg.FragmentDecayS = 30
	f.w.cfg.ReplyExemptS = 8
	f.w.cfg.TurnConfirmMs = 1200

	f.w.routeFrame(voice.Frame{CallID: ccid, Event: voice.EventSetup})
	line := readKeysLine(t, f.lines)
	wire := map[string]any{}
	if err := json.Unmarshal([]byte(line), &wire); err != nil {
		t.Fatalf("keys line not JSON: %v: %s", err, line)
	}
	nums := map[string]float64{
		"min_turn_words": 3, "min_rms": 1500,
		"fragment_decay_s": 30, "reply_exempt_s": 8, "turn_confirm_ms": 1200,
	}
	for k, want := range nums {
		if got, present := wire[k]; !present {
			t.Errorf("keys wire lacks %s (leaf-01 selector must ride the frame)", k)
		} else if v, _ := got.(float64); v != want {
			t.Errorf("wire %s = %v, want %v", k, got, want)
		}
	}
	if wire["energy_gate"] != true {
		t.Errorf("wire energy_gate = %v, want true", wire["energy_gate"])
	}
	phrases, ok := wire["exempt_phrases"].([]any)
	if !ok || len(phrases) != 12 {
		t.Fatalf("wire exempt_phrases = %v, want the 12-item default set emitted for a nil global list", wire["exempt_phrases"])
	}
	if phrases[0] != "stop" {
		t.Errorf("exempt_phrases[0] = %v, want \"stop\" (config.DefaultVoiceExemptPhrases order)", phrases[0])
	}
	f.w.releaseCall(ccid, voice.OutcomeHangup)

	// Row overrides win on every gate selector.
	const ccid2 = "cc-keys-gate-row"
	emp := f.w.cfg.DefaultEmployee
	f.w.cfg.EmployeeLeg = []config.EmployeeLegConfig{{
		Employee:       emp,
		MinTurnWords:   new(5),
		ExemptPhrases:  []string{"pause playback"},
		EnergyGate:     new(false),
		MinRMS:         new(99),
		FragmentDecayS: new(11),
		ReplyExemptS:   new(22),
		TurnConfirmMs:  new(333),
	}}
	acquireFor(f.w, ccid2)
	f.w.routeFrame(voice.Frame{CallID: ccid2, Event: voice.EventSetup})
	line2 := readKeysLine(t, f.lines)
	wire2 := map[string]any{}
	if err := json.Unmarshal([]byte(line2), &wire2); err != nil {
		t.Fatalf("keys line not JSON: %v: %s", err, line2)
	}
	rowNums := map[string]float64{
		"min_turn_words": 5, "min_rms": 99, "fragment_decay_s": 11,
		"reply_exempt_s": 22, "turn_confirm_ms": 333,
	}
	for k, want := range rowNums {
		if v, _ := wire2[k].(float64); v != want {
			t.Errorf("row-override wire %s = %v, want %v (employee_leg row beats global)", k, wire2[k], want)
		}
	}
	if wire2["energy_gate"] != false {
		t.Errorf("row energy_gate override = %v, want explicit false overriding the true global", wire2["energy_gate"])
	}
	p2, _ := wire2["exempt_phrases"].([]any)
	if len(p2) != 1 || p2[0] != "pause playback" {
		t.Errorf("row exempt_phrases = %v, want the row set exactly", wire2["exempt_phrases"])
	}
	t.Cleanup(func() { f.w.releaseCall(ccid2, voice.OutcomeHangup) })
}

// TestVoiceKeysEmissionSTTBaseURL pins the bughunt H1 stt_base_url
// derivation THROUGH the real keys-emission path:
//   - rumble vendor + empty stt_base_url -> the frozen loopback default
//     derived from [voice.rumble_runtime] (before H1 the wire sent "" and
//     the child failed EVERY rumble call's provider construction);
//   - an explicit operator stt_base_url ALWAYS wins byte-identically
//     (the live native transformers server path);
//   - opt-in byte-identity: unset/whisper/deepgram vendors keep the wire
//     exactly as configured ("" stays ""), so nothing new binds for any
//     other provider and nothing ever spawns.
func TestVoiceKeysEmissionSTTBaseURL(t *testing.T) {
	cases := []struct {
		name       string
		provider   string
		baseURL    string
		wantURL    string
		wantVendor string
	}{
		{"rumble_empty_derives_loopback", "rumble", "", "http://" + config.RumbleLoopbackAddr, "rumble"},
		{"rumble_explicit_operator_wins", "rumble", "http://socrates:8000", "http://socrates:8000", "rumble"},
		{"unset_provider_byte_identical", "", "", "", "deepgram"},
		{"whisper_byte_identical", "whisper", "", "", "whisper"},
		{"deepgram_byte_identical", "deepgram", "", "", "deepgram"},
		{"whisper_explicit_url_unchanged", "whisper", "http://127.0.0.1:9000", "http://127.0.0.1:9000", "whisper"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newKeysEmitFixture(t)
			ccid := "cc-keys-stturl-" + tc.name
			f.w.cfg.STTProvider = tc.provider
			f.w.cfg.STTBaseURL = tc.baseURL
			f.w.cfg.RumbleRuntime = config.DefaultVoiceRumbleRuntimeConfig()
			acquireFor(f.w, ccid)
			f.w.routeFrame(voice.Frame{CallID: ccid, Event: voice.EventSetup})
			line := readKeysLine(t, f.lines)
			var wire map[string]any
			if err := json.Unmarshal([]byte(line), &wire); err != nil {
				t.Fatalf("keys line not JSON: %v: %s", err, line)
			}
			if got, _ := wire["stt_vendor"].(string); got != tc.wantVendor {
				t.Errorf("stt_vendor = %v, want %q", wire["stt_vendor"], tc.wantVendor)
			}
			if got, _ := wire["stt_base_url"].(string); got != tc.wantURL {
				t.Errorf("stt_base_url = %v, want %q", wire["stt_base_url"], tc.wantURL)
			}
			t.Cleanup(func() { f.w.releaseCall(ccid, voice.OutcomeHangup) })
		})
	}
}

// TestVoiceKeysEmissionSTTBaseURLLocalLeg pins the local-leg resolution:
// voice.local.stt_provider = "rumble" (with the global provider unset)
// resolves to vendor rumble through ResolveProfile and derives the same
// loopback default; a global whisper with local unset stays byte-identical.
func TestVoiceKeysEmissionSTTBaseURLLocalLeg(t *testing.T) {
	cases := []struct {
		name        string
		global      string
		local       string
		wantVendor  string
		wantBaseURL string
	}{
		{"local_rumble_derives", "", "rumble", "rumble", "http://" + config.RumbleLoopbackAddr},
		{"local_empty_inherits_global_whisper", "whisper", "", "whisper", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newKeysEmitFixture(t)
			ccid := "cc-keys-stturl-local-" + tc.name
			f.w.cfg.STTProvider = tc.global
			f.w.cfg.Local.STTProvider = tc.local
			f.w.cfg.RumbleRuntime = config.DefaultVoiceRumbleRuntimeConfig()
			if _, err := f.w.Registry.AcquireLeg(ccid, f.w.cfg.DefaultEmployee, "local:"+tc.name, voice.LegLocal); err != nil {
				t.Fatalf("registry acquire local leg: %v", err)
			}
			f.w.routeFrame(voice.Frame{CallID: ccid, Event: voice.EventSetup})
			line := readKeysLine(t, f.lines)
			var wire map[string]any
			if err := json.Unmarshal([]byte(line), &wire); err != nil {
				t.Fatalf("keys line not JSON: %v: %s", err, line)
			}
			if got, _ := wire["stt_vendor"].(string); got != tc.wantVendor {
				t.Errorf("stt_vendor = %v, want %q (local-leg resolution)", wire["stt_vendor"], tc.wantVendor)
			}
			if got, _ := wire["stt_base_url"].(string); got != tc.wantBaseURL {
				t.Errorf("stt_base_url = %v, want %q", wire["stt_base_url"], tc.wantBaseURL)
			}
			t.Cleanup(func() { f.w.releaseCall(ccid, voice.OutcomeHangup) })
		})
	}
}
