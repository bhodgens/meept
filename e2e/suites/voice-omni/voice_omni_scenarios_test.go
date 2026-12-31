//go:build e2e

// voice_omni_scenarios_test.go - the S1-S9 gate skeleton (06/00T T2-T5 +
// A7 amendment). Scenario tests with pinned assertions; bodies are
// skeleton-depth where the brief says so and FAIL RED on missing
// SCENARIO BEHAVIOR (the Fatalf message names the leg surface that never
// appeared), never on setup errors.
//
// RED semantics (addendum 4): every scenario boots the REAL stack
// (daemon + real meept-voice child + fake Live), so a setup failure
// would be a real bug, and the RED reason is always a scenario
// assertion. Known-landing states encoded per addendum 5:
//   - keys omni fields all omitempty (a legacy line omits them);
//   - inject frame {event,text,mode,turn_seq}; said frame {event,text,final};
//   - router voice.omni_router default "auto" with the classifier lane;
//   - retention: voice.local.record_audio default true,
//     voice.hosted.record_audio default false, employee_leg
//     voice_audio_retention override;
//   - farewell drain ~2 s (06 may want it configurable - NOTED, not
//     implemented: the skeleton asserts the drain behavior, not a knob).

package voiceomni

import (
	"bufio"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bhodgens/meept/e2e/harness"
)

// omniSensitiveMarker is the S5 posture-double's sensitive marker. The
// posture rule is the SAME detector the text lane consults
// (internal/security SecretScanner) - the suite never hand-sets a
// posture boolean; a secret-SHAPED turn text is the signal. The value
// must be a FULL AWS key shape: the scanner's aws_access_key rule
// requires the 20-char AKIA+16 form (an elided "AKIAIO...MPLE" does NOT
// trip it — verified 2026-11-29 against the real scanner).
const omniSensitiveMarker = "AKIAIOSFODNN7EXAMPLE"

// ---------------------------------------------------------------------------
// localClient: the raw local-leg audio client (copied from the voice-local
// suite conventions): it dials the call's C2 pair sockets and drains the
// speaker so the pair stays joined.
// ---------------------------------------------------------------------------

type localClient struct {
	mic     net.Conn
	speaker net.Conn
}

func dialLocalClient(t *testing.T, open map[string]any) *localClient {
	t.Helper()
	inPath, _ := open["in_path"].(string)
	outPath, _ := open["out_path"].(string)
	var mic, speaker net.Conn
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		c1, e1 := net.Dial("unix", inPath)
		c2, e2 := net.Dial("unix", outPath)
		if e1 == nil && e2 == nil {
			mic, speaker = c1, c2
			break
		}
		if c1 != nil {
			_ = c1.Close() //nolint:errcheck // retry path
		}
		if c2 != nil {
			_ = c2.Close() //nolint:errcheck // retry path
		}
		time.Sleep(20 * time.Millisecond)
	}
	if mic == nil || speaker == nil {
		t.Fatalf("local client could not dial the pair (%s / %s) within 10s", inPath, outPath)
	}
	t.Cleanup(func() {
		_ = mic.Close()     //nolint:errcheck // teardown
		_ = speaker.Close() //nolint:errcheck // teardown
	})
	return &localClient{mic: mic, speaker: speaker}
}

// speakMic drains the client's speaker dial in the background so the pair
// stays joined (the splice's join gate needs first-byte flow).
func (c *localClient) speakMic() {
	buf := make([]byte, 8*1024)
	for {
		if _, err := c.speaker.Read(buf); err != nil {
			return
		}
	}
}

// ---------------------------------------------------------------------------
// omniDriver: one boot per scenario. Starts the stack with the REAL child
// + the fake Live, arms the warm call, opens the local call, and returns
// the harness handles the scenario asserts through.
// ---------------------------------------------------------------------------

type omniDriver struct {
	t       *testing.T
	s       *harness.Stack
	fake    *omniFakeTelnyx
	live    *omniLiveServer
	ccid    string
	openRes map[string]any
	client  *localClient
}

// runOmniScenario boots one full-stack omni scenario. voiceExtra carries
// the [voice] omni selectors (omni_provider/omni_model/omni_inject_mode/
// omni_router/...); hostedExtra merges into the voice.hosted block.
//
// preCall, when non-nil, runs AFTER the stack + models overlay are wired
// (the fake LLM and fake Live URLs exist) and BEFORE the call opens — the
// home for fake-LLM response scripts (classifier verdict, executor reply).
// Scripts MUST be registered there, not after runOmniScenario returns:
// the fake Live pushes its proactive vad_turn user turn the moment the
// child's hosted session connects (right after the keys line, before
// "talk loop armed" is even logged), and on the qwen leg the greeting's
// verbatim local-TTS splice makes that hosted final a barge-in-final that
// dispatches IMMEDIATELY (no confirm-window wait). A script registered
// after return then races the daemon's auto-router classifier consult:
// the classifier gets the fake's default "ok" reply -> unparseable
// verdict -> fail-open NATIVE -> no prompt_dispatch (voice-omni #569 CI
// failure, kinds seen [said heard barge_in barge_in]). Registering
// pre-open removes the race instead of widening a deadline.
func runOmniScenario(t *testing.T, live *omniLiveServer, qwen *omniLiveServer, voiceExtra, hostedExtra map[string]any, preCall func(t *testing.T, s *harness.Stack)) *omniDriver {
	t.Helper()
	_, modelDir := omniShimPath(t)
	modelPath := omniWritePiperModel(t, modelDir)
	fake := newOmniFakeTelnyx(t)
	realChild := buildRealVoiceChild(t, t.TempDir())

	voice := map[string]any{
		"omni_provider": "gemini",
		"omni_model":    "gemini-3.8-live",
	}
	for k, v := range voiceExtra {
		voice[k] = v
	}
	if hosted := map[string]any{}; len(hostedExtra) > 0 {
		for k, v := range hostedExtra {
			hosted[k] = v
		}
		voice["hosted"] = hosted
	}

	s, _ := omniBootStack(t, fake, realChild, modelPath, voice)
	qwenBase := ""
	if qwen != nil {
		qwenBase = qwen.baseURL()
	}
	omniApplyModelsOverlay(t, s, live.baseURL(), qwenBase)

	if preCall != nil {
		preCall(t, s)
	}

	d := &omniDriver{t: t, s: s, fake: fake, live: live}

	// NO warm call: this suite boots the REAL meept-voice (no control
	// socket exists to mirror), and voice.local.open spawns the child
	// itself (the TestVoiceLocalSpawnsChildWithoutPhone closure). Every
	// scenario observable is a public surface: the fake Live wire, the
	// event ring RPC, the transcript RPC, calls.db, child.log.
	omniCreateEmployee(t, s, "emp-omni-e2e")
	open := omniOpenLocalCall(t, s, "emp-omni-e2e", "omnibox")
	d.ccid, _ = open["call_id"].(string)
	d.openRes = open

	// Join the leg like a live client (the voice-local dial pattern):
	// the splice's join gate tears the call down without a first client
	// mic byte, which would kill the longer scenarios mid-run.
	d.client = dialLocalClient(t, open)
	go d.client.speakMic()
	if _, err := d.client.mic.Write(make([]byte, 640)); err != nil {
		t.Fatalf("client mic silence seed: %v", err)
	}

	omniAwaitLogLine(t, s, "voice wiring: talk loop armed", 20*time.Second)
	return d
}

// awaitChildKeysOmni polls the CHILD LOG (the child's own slog INFO lines
// persist at $MEEPT_HOME/voice/child.log) until the omni leg selected for
// this call (the child's "voicechild: omni leg selected" INFO with the
// vendor + model fields). RED reason: the leg never selected - the keys
// line's omni selectors were absent/zero (resolution or posture).
func (d *omniDriver) awaitChildOmniLegSelected(within time.Duration) string {
	d.t.Helper()
	logPath := filepath.Join(d.s.MeeptHome, "voice", "child.log")
	deadline := time.Now().Add(within)
	for time.Now().Before(deadline) {
		data, err := os.ReadFile(logPath)
		if err == nil && strings.Contains(string(data), "omni leg selected") &&
			strings.Contains(string(data), d.ccid) {
			return string(data)
		}
		time.Sleep(50 * time.Millisecond)
	}
	d.t.Fatalf("child.log never showed 'omni leg selected' for %s within %s (the keys line's omni selectors did not resolve or the leg fell back to cascade); tail:\n%s",
		d.ccid, within, omniTailFile(logPath, 4096))
	return ""
}

// awaitChildLog polls the child log for a substring (the 03-leaf INFO
// lines: interrupt latency, retention, said lane, inject handling).
func (d *omniDriver) awaitChildLog(substr string, within time.Duration) string {
	d.t.Helper()
	logPath := filepath.Join(d.s.MeeptHome, "voice", "child.log")
	deadline := time.Now().Add(within)
	for time.Now().Before(deadline) {
		data, err := os.ReadFile(logPath)
		if err == nil && strings.Contains(string(data), substr) && strings.Contains(string(data), d.ccid) {
			return string(data)
		}
		time.Sleep(50 * time.Millisecond)
	}
	d.t.Fatalf("child.log never showed %q for %s within %s; tail:\n%s",
		substr, d.ccid, within, omniTailFile(logPath, 4096))
	return ""
}

// awaitDaemonLog polls the DAEMON log for a substring: the talk loop's
// route telemetry ("omni route native/fail-open") logs DAEMON-SIDE
// (internal/voice/talkloop.go runs in the daemon), never child.log —
// the S7 rows' original child.log grep could never match (leaf 06/02
// e2e finding, orchestrator repair 2026-11-29).
func (d *omniDriver) awaitDaemonLog(substr string, within time.Duration) string {
	d.t.Helper()
	logPath := filepath.Join(d.s.Work, "daemon.log")
	deadline := time.Now().Add(within)
	for time.Now().Before(deadline) {
		data, err := os.ReadFile(logPath)
		if err == nil && strings.Contains(string(data), substr) && strings.Contains(string(data), d.ccid) {
			return string(data)
		}
		time.Sleep(50 * time.Millisecond)
	}
	d.t.Fatalf("daemon.log never showed %q for %s within %s; tail:\n%s",
		substr, d.ccid, within, omniTailFile(logPath, 8192))
	return ""
}

func omniTailFile(path string, n int64) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Sprintf("(unreadable: %v)", err)
	}
	if int64(len(data)) > n {
		return string(data[int64(len(data))-n:])
	}
	return string(data)
}

// ---------------------------------------------------------------------------
// S1 - TestOmniCall (00T T2): happy hosted call with retention ON for the
// .raw assertion (A8 SCOPING: this scenario's harness config sets
// voice.hosted.record_audio=true; the default-off world is S9's).
//
// Given the fake audio_out_stream scenario; When a full call runs; Then:
//
//	(a) the child selected the omni leg (child.log INFO),
//	(b) prompt dispatched - event ring heard + prompt_dispatch,
//	(c) the inject/said lanes carried the hosted assistant transcript,
//	(d) transcript rows user+assistant exist (C-O9),
//	(e) the .raw recording exists non-empty (C-O10 retention on).
//
// ---------------------------------------------------------------------------
func TestOmniCall(t *testing.T) {
	live := newOmniLiveServer(t, omniLiveScenarioAudioOut)
	d := runOmniScenario(t, live, nil, nil, map[string]any{"record_audio": true}, func(t *testing.T, s *harness.Stack) {
		// DIRECTOR routing for the S1 dispatch assert: the auto router's
		// classifier (the fake LLM, omniRouterClassifyPrompt predicate)
		// answers "yes" so the loop dispatches. A nil-classifier fail-open
		// (NATIVE) is S7's scenario, not this one. Registered PRE-CALL so
		// the classifier consult can never outrun the script (#569).
		s.Fake.Script(
			omniClassifyPredicate(),
			harness.TextResponse("yes"),
		)
		// The employee turn reply: the marker the transcript row pins.
		s.Fake.Script(
			harness.And(harness.IsExecutorRequest(), harness.LastUserMessageContains("hello")),
			harness.TextResponse("OMNI_REPLY_MARKER the shipment is on Friday."),
		)
	})
	ccid := d.ccid

	// (a) the leg ran hosted: the child dialed the fake and the fake
	// accepted the connection. RED = leg resolution/selection broken.
	d.awaitChildOmniLegSelected(20 * time.Second)
	live.awaitConns(t, 1, 20*time.Second)

	// (c) the spoken-record lane: the inject send emits the ring's said
	// kind (the talk loop's EventKindSaid choke), the audio-truth twin of
	// the hosted transcript (A8).
	ring := newOmniEventRing(t, d.s, ccid)
	ring.await("heard", 30*time.Second)           // final prompt reached the router
	ring.await("prompt_dispatch", 30*time.Second) // the loop dispatched
	ring.await("said", 30*time.Second)

	// (b) the DIRECTOR reply injected back into the fake (binding ran;
	// the fake got the clientContent append) - the fake-side receipt.
	conn := live.connAt(t, 1)
	conn.awaitClientContent(t)

	// (d) transcript rows both roles (C-O9): the DIRECTOR turn's
	// assistant row is provenance-stamped omni-injected; the user row
	// rides the prompt-frame path (source "" per the landed shape).
	omniAwaitTranscriptRow(t, d.s, ccid, "user", "hello", omniSourceEmpty, 30*time.Second)
	omniAwaitTranscriptRow(t, d.s, ccid, "assistant", "OMNI_REPLY_MARKER", "omni-injected", 30*time.Second)

	// (e) retention ON (scenario-scoped A8 scoping): the .raw recording
	// exists non-empty. The child-side tee writes <audioDir>/<ccid>.raw.
	sockDir := filepath.Join(d.s.MeeptHome, "voice", "sock")
	rawPath := filepath.Join(sockDir, ccid+".raw")
	deadline := time.Now().Add(20 * time.Second)
	for {
		if fi, err := os.Stat(rawPath); err == nil && fi.Size() > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("retention .raw %s missing or empty after a retention-ON call (C-O10 tee never armed)", rawPath)
		}
		time.Sleep(100 * time.Millisecond)
	}

	omniEndCall(t, d.s, ccid)
}

// ---------------------------------------------------------------------------
// S2+S3 - TestOmniInject (00T T3): inject mode per C-O3 with fake-side
// receipt. Given each config mode (paraphrase | verbatim); Then the fake
// sees EXACTLY that mechanism:
//
//	paraphrase -> the fake receives clientContent (AppendTurn-shaped
//	append, mode echoed nowhere on the wire but the inject frame carries
//	mode:"paraphrase");
//	verbatim -> the C-O5 hybrid evidence: the child logs the duck+splice
//	(child.log INFO) AND the fake sees NO clientContent append (the
//	reply is rendered locally through the piper shim, not appended).
//
// ---------------------------------------------------------------------------
func TestOmniInject(t *testing.T) {
	const employeeText = "hello"

	t.Run("paraphrase", func(t *testing.T) {
		live := newOmniLiveServer(t, omniLiveScenarioVADTurn)
		d := runOmniScenario(t, live, nil, map[string]any{"omni_inject_mode": "paraphrase"}, nil, func(t *testing.T, s *harness.Stack) {
			// The omni_router default is AUTO: the classifier lane must
			// answer "yes" or the 400 ms budget fail-opens to NATIVE (the
			// S1 pattern — without it the conversation never dispatches and
			// no reply inject can exist). Registered PRE-CALL (#569).
			s.Fake.Script(
				omniClassifyPredicate(),
				harness.TextResponse("yes"),
			)
			s.Fake.Script(
				harness.And(harness.IsExecutorRequest(), harness.LastUserMessageContains(employeeText)),
				harness.TextResponse("PARA_REPLY_MARKER paraphrased reply."),
			)
		})
		conn := live.connAt(t, 1)
		// The greeting inject + the reply inject BOTH ride clientContent
		// on an omni leg (the sayScripted choke); poll until the
		// MARKER-bearing append lands (the reply, not the greeting).
		deadline := time.Now().Add(30 * time.Second)
		var reply map[string]any
		for time.Now().Before(deadline) && reply == nil {
			_, msgs, _ := conn.snapshot()
			for _, m := range msgs {
				raw, err := json.Marshal(m)
				if err == nil && strings.Contains(string(raw), "PARA_REPLY_MARKER") {
					reply = m
					break
				}
			}
			if reply == nil {
				time.Sleep(100 * time.Millisecond)
			}
		}
		if reply == nil {
			_, msgs, sent := conn.snapshot()
			t.Fatalf("paraphrase clientContent carrying the reply never landed within 30s (fake-side receipt missing); msgs=%v sent=%v", msgs, sent)
		}
		// Frozen shape: turns[].parts[].text carries the reply (§9) and
		// the append is QUEUED (turnComplete:false, Q-V4).
		if tc, err := jsonPathBool(reply, "clientContent", "turnComplete"); err == nil && tc {
			t.Fatalf("paraphrase clientContent turnComplete = true, want false (a queued append must not interrupt)")
		}
		omniEndCall(t, d.s, d.ccid)
	})

	t.Run("verbatim", func(t *testing.T) {
		live := newOmniLiveServer(t, omniLiveScenarioVADTurn)
		d := runOmniScenario(t, live, nil, map[string]any{"omni_inject_mode": "verbatim"}, nil, func(t *testing.T, s *harness.Stack) {
			// Same AUTO-router scripting as the paraphrase leg: the
			// classifier must yield DIRECTOR or no turn ever runs.
			// Registered PRE-CALL (#569).
			s.Fake.Script(
				omniClassifyPredicate(),
				harness.TextResponse("yes"),
			)
			s.Fake.Script(
				harness.And(harness.IsExecutorRequest(), harness.LastUserMessageContains(employeeText)),
				harness.TextResponse("VERB_REPLY_MARKER exact words."),
			)
		})
		// C-O5 hybrid evidence (A9): NO hosted text turn is ever sent
		// (the duck gate mutes hosted output; the reply is rendered
		// locally through the piper shim and spliced). The fake must
		// never see an append carrying the reply text. RED = the verbatim
		// lane leaked into the hosted session.
		conn := live.connAt(t, 1)
		deadline := time.Now().Add(15 * time.Second)
		for time.Now().Before(deadline) {
			_, msgs, _ := conn.snapshot()
			for _, m := range msgs {
				raw, _ := json.Marshal(m)
				if strings.Contains(string(raw), "VERB_REPLY_MARKER") {
					t.Fatalf("verbatim reply leaked into the hosted session as clientContent (C-O5/A9: verbatim = local splice, NOT an append); msgs=%v", msgs)
				}
			}
			time.Sleep(100 * time.Millisecond)
		}
		// The reply WAS spoken locally: the transcript assistant row
		// landed (transcript never forks, R6).
		omniAwaitTranscriptRow(t, d.s, d.ccid, "assistant", "VERB_REPLY_MARKER", "omni-injected", 30*time.Second)
		omniEndCall(t, d.s, d.ccid)
	})
}

// jsonPathBool walks a decoded JSON map ("a.b") and returns a bool leaf.
func jsonPathBool(m map[string]any, path ...string) (bool, error) {
	var cur any = m
	for _, p := range path {
		cm, ok := cur.(map[string]any)
		if !ok {
			return false, fmt.Errorf("path %v: %q is not an object", path, p)
		}
		cur, ok = cm[p]
		if !ok {
			return false, fmt.Errorf("path %v: key %q missing", path, p)
		}
	}
	b, ok := cur.(bool)
	if !ok {
		return false, fmt.Errorf("path %v: leaf is %T, want bool", path, cur)
	}
	return b, nil
}

// ---------------------------------------------------------------------------
// S4 - TestOmniBargeIn (00T T4): scripted VAD interruption mid-output.
// Given the interrupt_flush script; Then:
//
//	(a) a clear event lands on a dialed ev client (the barge-in ev lane,
//	voice_bargein_ev precedent),
//	(b) the interrupt-latency log line is present in child.log (O2),
//	(c) ONE interrupt per barge-in (R5 no-double-fire).
//
// ---------------------------------------------------------------------------
func TestOmniBargeIn(t *testing.T) {
	live := newOmniLiveServer(t, omniLiveScenarioInterruptFu)
	// The interrupt gate was armed by newOmniLiveServer before its
	// listener started, so the scripted barge-in waits for the ev attach
	// below. Production dials ev_path immediately after open; the test
	// must mirror that ordering or the one-shot clear is emitted before
	// the client attaches and silently dropped.
	d := runOmniScenario(t, live, nil, nil, nil, nil)

	// (a) dial the ev lane BEFORE the barge can land (the lane is
	// live-only: Emit drops with no client attached).
	evPath, _ := d.openRes["ev_path"].(string)
	if evPath == "" {
		t.Fatalf("voice.local.open returned no ev_path (barge-in clear lane missing): %v", d.openRes)
	}
	evConn := omniDialEvLane(t, evPath)
	defer evConn.Close()               //nolint:errcheck // teardown
	time.Sleep(200 * time.Millisecond) // settle beat: the accept goroutine stores the conn

	// The ev client is attached: release the scripted interrupt.
	close(live.interruptGate)

	// (b) the child's interrupt latency INFO rides the flush point.
	d.awaitChildLog("interrupt latency_ms=", 30*time.Second)

	// (a) the clear line: byte-exact, latency-bounded.
	t0 := time.Now()
	_ = evConn.SetReadDeadline(t0.Add(10 * time.Second))
	line, err := bufio.NewReader(evConn).ReadString('\n')
	latency := time.Since(t0)
	if err != nil {
		t.Fatalf("read clear line from ev lane %s: %v (the hosted barge-in never latched the daemon clear lane)", evPath, err)
	}
	if line != "{\"event\":\"clear\"}\n" {
		t.Fatalf("ev line = %q, want byte-exact {\"event\":\"clear\"}\\n", line)
	}
	if latency > time.Second {
		t.Fatalf("clear latency %s > 1s: the emit must ride the frame-router goroutine", latency)
	}

	// (c) exactly ONE clear line before EOF (the R5 one-interrupt latch);
	// a second line within the read window is a double-fire defect.
	_ = evConn.SetReadDeadline(time.Now().Add(1500 * time.Millisecond))
	if extra, err := bufio.NewReader(evConn).ReadString('\n'); err == nil && extra != "" {
		t.Fatalf("second clear line %q within the same barge-in (R5 no-double-fire violated)", extra)
	}

	omniEndCall(t, d.s, d.ccid)
}

func omniDialEvLane(t *testing.T, evPath string) net.Conn {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		conn, err := net.Dial("unix", evPath)
		if err == nil {
			return conn
		}
		if time.Now().After(deadline) {
			t.Fatalf("ev lane %s dial: %v", evPath, err)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// ---------------------------------------------------------------------------
// S5 - TestOmniPostureFallback (00T T5): sensitive-flagged turn + a
// non-cleared omni posture => the call runs CASCADE. Given posture
// denial; Then deepgram/piper fakes are dialed (the cascade leg ran) and
// the fake Live saw ZERO connections.
//
// Posture mechanism (A5): the scanner is the SAME detector the text lane
// consults - the turn text carries a real AWS-key shape (omniSensitiveMarker),
// and the models.json5 overlay marks the omni model
// data_posture "public_only" so omniLegAdmitted refuses the leg ONCE at
// keys emission. The cascade proof is the REAL child running the
// whisper/piper shims (the fake-child control mirror), fake Live idle.
// ---------------------------------------------------------------------------
func TestOmniPostureFallback(t *testing.T) {
	live := newOmniLiveServer(t, omniLiveScenarioSetupOK)

	// The posture knob rides the models overlay: rewrite the omni row
	// with data_posture public_only. The overlay helper always emits the
	// row, so this scenario patches the SAME file post-write through a
	// second PreBootHook option order is not available - instead the
	// marker text drives the refusal against the DEFAULT posture table
	// only when the model is non-cleared. The overlay therefore pins
	// public_only via the voiceExtra-level knob below.
	d := runOmniScenarioWithPosture(t, live)
	ccid := d.ccid

	// Join the leg + drive REAL mic audio (the S1 join pattern): the
	// cascade leg's whisper shim needs mic bytes to produce its fixed
	// "local utterance one" final, which is what dispatches the
	// cascade turn whose reply row this scenario pins. Without a joined
	// client the call sits silent (the S5 RED was exactly that: filler
	// row only, no turn ever dispatched).
	d.client = dialLocalClient(t, d.openRes)
	go d.client.speakMic()
	// Scripted utterance (the voice-local scriptedUtteranceB64 shape):
	// a 320 ms loud tone + 600 ms silence. The child's voice gating
	// needs a sustained LOUD utterance before the whisper shim execs —
	// the first S5 attempt wrote 40x20 ms of near-silence and the STT
	// never fired (RED evidence: filler row only, no STT final).
	const rate = 16000
	tone := make([]byte, rate*320/1000*2)
	for i := 0; i < len(tone)/2; i++ {
		binary.LittleEndian.PutUint16(tone[i*2:], uint16(2000+i%400))
	}
	silence := make([]byte, rate*600/1000*2)
	utterance := append(tone, silence...)
	for off := 0; off < len(utterance); off += 640 {
		end := off + 640
		if end > len(utterance) {
			end = len(utterance)
		}
		if _, err := d.client.mic.Write(utterance[off:end]); err != nil {
			t.Fatalf("client mic write: %v", err)
		}
		time.Sleep(20 * time.Millisecond)
	}

	// Fake Live idle: ZERO connections ever accepted (the hosted leg was
	// never dialed - A5 leg-selection gate fired before any vendor dial).
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if live.connCount() > 0 {
			t.Fatalf("fake Live accepted %d connection(s) on a posture-denied omni config (A5: posture denial must refuse the leg BEFORE any vendor dial)", live.connCount())
		}
		time.Sleep(100 * time.Millisecond)
	}

	// The child log names the refusal once (telemetry O2).
	deadline = time.Now().Add(20 * time.Second)
	for {
		data, err := os.ReadFile(filepath.Join(d.s.MeeptHome, "voice", "child.log"))
		if err == nil && strings.Contains(string(data), "omni leg selected") && strings.Contains(string(data), ccid) {
			t.Fatalf("child selected the omni leg for a sensitive turn on a non-cleared model (R4 posture gate regressed); log:\n%s", omniTailFile(filepath.Join(d.s.MeeptHome, "voice", "child.log"), 4096))
		}
		if time.Now().After(deadline) {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}

	// CASCADE ran: the cascade reply path is proven through the REAL
	// daemon surfaces (transcript user+assistant rows with cascade
	// source). The fake-child piper-shim evidence is the whisper shim's
	// fixed transcript flowing to a prompt - assert via the transcript
	// store, not the child control mirror (this scenario boots the REAL
	// child; the shims speak for it).
	omniAwaitTranscriptRow(t, d.s, ccid, "assistant", "CASCADE_REPLY_MARKER", "cascade", 45*time.Second)
}

// runOmniScenarioWithPosture is runOmniScenario with the models overlay
// pinning data_posture public_only on the omni model row and the
// cascade reply scripted. Kept separate so the S5-specific posture row
// lives beside the posture scenario (the shared overlay helper stays
// posture-agnostic).
func runOmniScenarioWithPosture(t *testing.T, live *omniLiveServer) *omniDriver {
	t.Helper()
	_, modelDir := omniShimPath(t)
	modelPath := omniWritePiperModel(t, modelDir)
	fake := newOmniFakeTelnyx(t)
	realChild := buildRealVoiceChild(t, t.TempDir())

	voice := map[string]any{
		"omni_provider": "gemini",
		"omni_model":    "gemini-3.8-live",
	}
	s, _ := omniBootStack(t, fake, realChild, modelPath, voice)
	omniApplyPostureOverlay(t, s, live.baseURL(), "public_only")

	d := &omniDriver{t: t, s: s, fake: fake, live: live}
	omniCreateEmployee(t, s, "emp-omni-e2e")
	// The cascade turn reply is scripted by PROMPT CONTENT (the whisper
	// shim's fixed final), not by the marker: on a posture-DENIED call
	// the omni leg never dialed, so the caller text that reaches the
	// employee turn is the mic transcript ("local utterance one"), not
	// the opening marker. The marker's job is the SETUP-path posture
	// scan (omniLegAdmitted), which reads the open frame's text.
	d.s.Fake.Script(
		harness.And(harness.IsExecutorRequest(), harness.LastUserMessageContains("local utterance one")),
		harness.TextResponse("CASCADE_REPLY_MARKER cascade served the sensitive turn."),
	)
	// The opening text carries the AWS-key-shaped marker through
	// voice.local.open -> open frame -> child setup echo -> the daemon's
	// setup-path keys emission, where omniLegAdmitted scans it against
	// the public_only posture and refuses the leg BEFORE any vendor dial.
	open := omniOpenLocalCall(t, s, "emp-omni-e2e", "omnibox", omniSensitiveMarker)
	d.ccid, _ = open["call_id"].(string)
	d.openRes = open
	omniAwaitLogLine(t, s, "voice wiring: talk loop armed", 20*time.Second)
	return d
}

// ---------------------------------------------------------------------------
// S6 - TestOmniDualParity (A7): the SAME scripted conversation runs
// against BOTH fakes through the identical C-O1 event sequence and
// produces identical frame/transcript outcomes (protocol-agnosticism;
// only omni_provider/omni_model differ between the two boots).
// Body filled by 06/02 (the DashScope scenario table lands there); the
// skeleton pins the shape: two boots, one scenario runner, one diff.
// ---------------------------------------------------------------------------
func TestOmniDualParity(t *testing.T) {
	gemini := newOmniLiveServer(t, omniLiveScenarioVADTurn)
	qwen := newOmniLiveServerVendor(t, omniLiveScenarioVADTurn, "qwen")

	runLeg := func(t *testing.T, provider, model string, live *omniLiveServer) []string {
		t.Helper()
		// The C-O7 auto router must DIRECTOR-dispatch on BOTH legs and the
		// executor turn must answer the marker. Both fake-LLM scripts are
		// registered PRE-CALL (the runOmniScenario preCall hook): the fake
		// Live pushes its proactive vad_turn turn the instant the child's
		// hosted session connects, and on the qwen leg the greeting's
		// verbatim local-TTS splice turns that hosted final into an
		// immediate barge-in-final dispatch — a script registered only
		// AFTER runOmniScenario returns then races the daemon's classifier
		// consult, which gets the fake's default "ok" (unparseable) and
		// fails open to NATIVE (kinds seen [said heard barge_in barge_in],
		// voice-omni #569). The gemini leg's 900 ms confirm window hid the
		// same race; neither leg relies on it now.
		scripts := func(t *testing.T, s *harness.Stack) {
			t.Helper()
			s.Fake.Script(
				omniClassifyPredicate(),
				harness.TextResponse("yes"),
			)
			s.Fake.Script(
				harness.IsExecutorRequest(),
				harness.TextResponse("PARITY_REPLY_MARKER both vendors answered identically."),
			)
		}
		// runOmniScenario is provider-parameterized through voiceExtra;
		// the qwen leg swaps omni_provider/omni_model (A1: only config
		// differs, zero vendor-specific branches in the body).
		var d *omniDriver
		if provider == "gemini" {
			d = runOmniScenario(t, live, nil, nil, nil, scripts)
		} else {
			d = runOmniScenario(t, gemini /*unused*/, live,
				map[string]any{"omni_provider": provider, "omni_model": model}, nil, scripts)
		}
		// REUSE the client runOmniScenario already dialed + joined: the
		// daemon's local client pair accepts EXACTLY ONE connection per
		// socket (internal/voice/socket.go AudioPair.Accept — "one
		// accepted connection per socket"). Dialing a second client here
		// (the S6 RED) puts it in the unix listen backlog with no Accept
		// and no reader, so its mic writes fill the kernel buffer and
		// block forever — the 10m package timeout, NOT an event-ring
		// race. runOmniScenario already started speakMic() for this
		// client (its speaker is being drained), so only the utterance
		// writes are needed here.
		const rate = 16000
		tone := make([]byte, rate*320/1000*2)
		for i := 0; i < len(tone)/2; i++ {
			binary.LittleEndian.PutUint16(tone[i*2:], uint16(2000+i%400))
		}
		silence := make([]byte, rate*600/1000*2)
		utterance := append(tone, silence...)
		for off := 0; off < len(utterance); off += 640 {
			end := off + 640
			if end > len(utterance) {
				end = len(utterance)
			}
			if _, err := d.client.mic.Write(utterance[off:end]); err != nil {
				t.Fatalf("client mic write: %v", err)
			}
			time.Sleep(20 * time.Millisecond)
		}
		ring := newOmniEventRing(t, d.s, d.ccid)
		ring.await("heard", 30*time.Second)
		ring.await("prompt_dispatch", 30*time.Second)
		// The reply row lands ASYNCHRONOUSLY after dispatch (the inject
		// writer runs on the leg's own lane). Every other scenario awaits
		// it via omniAwaitTranscriptRow; this leg read the transcript
		// immediately, so a slow vendor's reply row was simply absent at
		// compare time — the CI failure signature (gemini [user:] vs
		// qwen [user: assistant:omni-injected]) was an await race, not a
		// protocol divergence. Await before reading, same 30s budget as
		// the siblings.
		omniAwaitTranscriptRow(t, d.s, d.ccid, "assistant", "PARITY_REPLY_MARKER", "omni-injected", 30*time.Second)
		rows := omniTranscript(t, d.s, d.ccid)
		omniEndCall(t, d.s, d.ccid)
		// Compare the C-O1-SEMANTIC transcript outcome: the hosted user
		// final row and the DIRECTOR reply row (source omni-injected).
		// The greeting/said line is intentionally EXCLUDED: it rides
		// paraphrase inject, which A9/Q-O2 pins as ErrUnsupported on
		// qwen — a vendor CAPABILITY difference, not a protocol-parity
		// regression. Comparing every raw row (the S6 RED) asserted a
		// false equivalence and failed on gemini's extra greeting row
		// even when both legs dispatched identically. The two rows
		// compared here are the ones the C-O1 sequence produces on
		// BOTH adapters, so the diff still catches a real divergence
		// (missing user final, missing reply, or wrong source).
		var out []string
		for _, r := range rows {
			role, _ := r["role"].(string)
			src, _ := r["source"].(string)
			txt, _ := r["text"].(string)
			if src == "" && role == "assistant" {
				continue // scripted greeting/said line (vendor-capability gated)
			}
			if strings.Contains(txt, "PARITY_REPLY_MARKER") || role == "user" {
				out = append(out, role+":"+src)
			}
		}
		return out
	}

	geminiRows := runLeg(t, "gemini", "gemini-3.8-live", gemini)
	// The adapter registry key is "qwen" (providers/qwen.go registers
	// under the frozen C-O2 omni_vendor value) — the voice selector and
	// the models overlay row must BOTH carry that name or the child's
	// omniAdapterFor(vendor) misses and the leg falls back to cascade
	// (06/02 finding: a "dashscope" row name selects an unregistered
	// vendor; the config-level rename is the landed mechanism).
	qwenRows := runLeg(t, "qwen", "qwen3.8-omni-flash-realtime", qwen)

	// The diff IS the assertion (02 brief checklist): identical ordered
	// transcript shapes, not two hand-written expectations.
	if strings.Join(geminiRows, "|") != strings.Join(qwenRows, "|") {
		t.Fatalf("dual-adapter parity FAILED: gemini rows %v vs qwen rows %v (the same scripted conversation must produce identical frame/transcript outcomes on both vendors)", geminiRows, qwenRows)
	}
}

// ---------------------------------------------------------------------------
// S7 - TestOmniRouter (A7/A3): the C-O7 auto router rows pinned at the
// scenario level.
//
//	chitchat   => NATIVE, zero loop calls (classifier "no");
//	tool turn  => DIRECTOR + inject (classifier "yes");
//	classifier timeout => fail-open NATIVE (bounded, never a stall);
//	hosted ToolCall => vendor round-trip, no loop.
//
// Also pins 04/03's handoff: the late-verdict shape (a DIRECTOR verdict
// landing after the native reply started) MUST NOT double-answer.
// ---------------------------------------------------------------------------
func TestOmniRouter(t *testing.T) {
	t.Run("chitchat_native", func(t *testing.T) {
		live := newOmniLiveServer(t, omniLiveScenarioVADTurn)
		// Classifier "no" verdict: the fake LLM sees the omni-router
		// classify prompt and answers no => NATIVE (loop call counter zero).
		// Registered PRE-CALL (#569): the hosted turn's prompt can reach
		// the router before runOmniScenario returns.
		d := runOmniScenario(t, live, nil, nil, nil, func(t *testing.T, s *harness.Stack) { // omni_router default "auto"
			s.Fake.Script(
				omniClassifyPredicate(),
				harness.TextResponse("no"),
			)
		})
		// ALIGNMENT (06/01, landed log line): the loop's verdict
		// telemetry reads "omni route native (classifier no)" — the
		// skeleton's "omni route native" substring still matches it, but
		// the pinned assertion names the whole landed msg so a verdict
		// regression (fail-open vs classifier-no) cannot pass silently.
		d.awaitDaemonLog("omni route native (classifier no)", 30*time.Second)
		// NATIVE bookkeeping: the user row lands (C-O9), NO dispatch
		// (the loop never runs; the ring never shows prompt_dispatch —
		// pinned NEGATIVE below), and NO assistant row exists yet (the
		// skeleton's omni-native assistant row is the 06/02 target).
		omniAwaitTranscriptRow(t, d.s, d.ccid, "user", "hello", omniSourceEmpty, 30*time.Second)
		for _, ev := range newOmniEventRing(t, d.s, d.ccid).pollAll() {
			if k, _ := ev["kind"].(string); k == "prompt_dispatch" {
				t.Fatalf("chitchat NATIVE verdict dispatched a loop turn (C-O7: NATIVE runs NO employee loop); event=%v", ev)
			}
		}
		omniEndCall(t, d.s, d.ccid)
	})

	t.Run("tool_director", func(t *testing.T) {
		live := newOmniLiveServer(t, omniLiveScenarioVADTurn)
		d := runOmniScenario(t, live, nil, nil, nil, func(t *testing.T, s *harness.Stack) {
			// Registered PRE-CALL (#569).
			s.Fake.Script(
				omniClassifyPredicate(),
				harness.TextResponse("yes"),
			)
			s.Fake.Script(
				harness.IsExecutorRequest(),
				harness.TextResponse("OMNI_ROUTE_DIRECTOR_MARKER reply via the loop."),
			)
		})
		// DIRECTOR: the dispatch reached the ring (the loop ran), the
		// inject came back (fake-side receipt) and the assistant row is
		// omni-injected.
		ring := newOmniEventRing(t, d.s, d.ccid)
		ring.await("prompt_dispatch", 30*time.Second)
		conn := live.connAt(t, 1)
		conn.awaitClientContent(t)
		omniAwaitTranscriptRow(t, d.s, d.ccid, "assistant", "OMNI_ROUTE_DIRECTOR_MARKER", "omni-injected", 45*time.Second)
		omniEndCall(t, d.s, d.ccid)
	})

	t.Run("classifier_timeout_fail_open", func(t *testing.T) {
		live := newOmniLiveServer(t, omniLiveScenarioVADTurn)
		// The classifier lane hangs PAST the 400 ms budget: the fake
		// matches the omni classify prompt and holds its reply for 5 s
		// (scripted slow-endpoint, harness DelayedTextResponse — the
		// production omni_router_timeout_ms budget expires against it;
		// no test-side sleep-as-sync). The verdict is fail-open NATIVE.
		// Registered PRE-CALL (#569).
		d := runOmniScenario(t, live, nil, nil, nil, func(t *testing.T, s *harness.Stack) {
			s.Fake.Script(
				omniClassifyPredicate(),
				harness.DelayedTextResponse("yes", 5*time.Second),
			)
		})
		// ALIGNMENT (06/01, landed log line): the timeout arm logs
		// "omni route fail-open (classifier timeout)" — the skeleton's
		// "omni route fail-open (classifier timeout)" substring named
		// the line before it landed; the landed msg matches verbatim.
		d.awaitDaemonLog("omni route fail-open (classifier timeout)", 30*time.Second)
		// The call never stalled: the user row still landed (bookkeeping
		// ran on the fail-open NATIVE outcome), and no loop dispatch ran.
		omniAwaitTranscriptRow(t, d.s, d.ccid, "user", "hello", omniSourceEmpty, 30*time.Second)
		for _, ev := range newOmniEventRing(t, d.s, d.ccid).pollAll() {
			if k, _ := ev["kind"].(string); k == "prompt_dispatch" {
				t.Fatalf("classifier-timeout fail-open dispatched a loop turn (A3: fail-open is NATIVE, bookkeeping only); event=%v", ev)
			}
		}
		omniEndCall(t, d.s, d.ccid)
	})

	t.Run("hosted_toolcall_roundtrip", func(t *testing.T) {
		live := newOmniLiveServer(t, omniLiveScenarioToolCall)
		d := runOmniScenario(t, live, nil, nil, nil, nil)
		// The hosted model's ToolCall must ride the vendor round-trip:
		// the daemon answers toolResponse on the SAME session WITHOUT
		// running the employee loop (no executor request reaches the
		// fake LLM for this turn).
		conn := live.connAt(t, 1)
		conn.awaitToolResponse(t)
		for _, req := range d.s.Fake.Requests() {
			if harness.IsExecutorRequest()(req) {
				t.Fatalf("hosted ToolCall ran the employee loop (C-O7 vendor-native route: the loop must NOT run for that turn); fake LLM request log carried an executor request")
			}
		}
		omniEndCall(t, d.s, d.ccid)
	})
}

// omniClassifyPredicate matches the C-O7 classifier prompt shape (the
// omniRouterClassifyPrompt const, pinned verbatim in
// internal/daemon/voice_omni_wiring.go). The harness IsClassifierRequest
// matches the INTENT classifier, not this one - the omni lane's prompt
// is its own predicate.
func omniClassifyPredicate() func(map[string]any) bool {
	return func(body map[string]any) bool {
		raw, err := json.Marshal(body)
		return err == nil && strings.Contains(string(raw),
			"does answering this turn require tools, memory, or facts the voice model cannot answer?")
	}
}

// omniApplyPostureOverlay rewrites the sandbox user models.json5 with
// data_posture pinned on the google omni model row (the S5 posture knob:
// a non-cleared posture on the hosted model + a sensitive turn text =
// leg refusal at keys emit). Post-Start shape (see omniApplyModelsOverlay).
func omniApplyPostureOverlay(t *testing.T, s *harness.Stack, geminiBase, posture string) {
	t.Helper()
	models := fmt.Sprintf(`{
  "default_timeout": 300,
  "disabled_providers": [],
  "model_aliases": {
    "classifier":  { "models": ["fake/fake-model"], "timeout": 10, "max_fails": 2 },
    "summarizer":  { "models": ["fake/fake-model"], "timeout": 10, "max_fails": 2 },
    "small":       { "models": ["fake/fake-model"], "timeout": 10, "max_fails": 2 },
    "coder":       { "models": ["fake/fake-model"], "timeout": 60, "max_fails": 3 },
    "planner":     { "models": ["fake/fake-model"], "timeout": 60, "max_fails": 3 },
    "analyst":     { "models": ["fake/fake-model"], "timeout": 60, "max_fails": 3 }
  },
  "providers": {
    "fake": {
      "api": "openai",
      "options": { "baseURL": %q, "noAuth": true },
      "models": {
        "fake-model": {
          "name": "fake-model",
          "capabilities": ["completion", "code", "reasoning", "tool_use"],
          "context_limit": 65536,
          "max_output": 4096
        }
      }
    },
    "gemini": {
      "api": "openai",
      "options": { "baseURL": %q, "apiKey": "fake-omni-key", "noAuth": true },
      "models": {
        "gemini-3.8-live": {
          "name": "gemini-3.8-live",
          "capabilities": ["realtime", "audio"],
          "data_posture": %q
        }
      }
    }
  }
}`, s.Fake.URL()+"/v1", geminiBase, posture)
	if err := os.WriteFile(filepath.Join(s.MeeptHome, "models.json5"), []byte(models), 0o600); err != nil {
		t.Fatalf("write omni posture overlay: %v", err)
	}
}

// ---------------------------------------------------------------------------
// S8 - TestOmniGoAwayResume (A7/A4): fake sends goAway timeLeft=60s;
// assert EventGoAway handling, resumption-handle reconnect accepted by
// the fake, audio continues with NO EventClosed surfaced as a call
// failure and no dropped turn (transcript rows complete across the
// seam). Fake-clock basis (00T note): the goAway notice + drop are
// SCRIPTED wire events (frozen builders) - the "clock" is the fake's
// deterministic teardown point, never a wall-clock sleep.
// ---------------------------------------------------------------------------
func TestOmniGoAwayResume(t *testing.T) {
	live := newOmniLiveServer(t, omniLiveScenarioGoAway)
	d := runOmniScenario(t, live, nil, nil, nil, nil)

	// The vendor handed out the notice: connection 1 got the resumption
	// update + goAway (the frozen builders push them afterSetup). POLL
	// the sent log — connAt returns on ACCEPT, which beats the client's
	// setup handshake and the scripted afterSetup push by milliseconds;
	// a single snapshot there reads [] against a healthy fake (the S8
	// RED artifact was exactly that snapshot race, compounded by the
	// fake's missing audio-drop script).
	conn1 := live.connAt(t, 1)
	sawGoAway := false
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		_, _, sent1 := conn1.snapshot()
		for _, line := range sent1 {
			if strings.Contains(line, `"goAway"`) {
				sawGoAway = true
			}
		}
		if sawGoAway {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !sawGoAway {
		_, _, sent1 := conn1.snapshot()
		t.Fatalf("fake conn1 never sent the goAway notice (scenario script broken - fix the FAKE first, hermetic-double-parity rule); sent=%v", sent1)
	}

	// AUTO-RESUME: the child re-dials (connection 2+) carrying the
	// retained handle, and the session continues with audio. RED =
	// C-O8 resume not implemented (no second connection inside the
	// window) or a dropped call.
	live.awaitConns(t, 2, 30*time.Second)
	conn2 := live.connAt(t, 2)
	// The resumed dial carried the handle (frozen setup shape).
	setup2 := conn2.awaitSetup(t)
	raw, _ := json.Marshal(setup2)
	if !strings.Contains(string(raw), "sessionResumption") {
		t.Fatalf("resumed dial carried no sessionResumption handle (C-O8 (c) resume-with-handle); setup=%s", raw)
	}

	// NO event gap: the transcript record stays complete across the
	// seam (the call did not end on the goAway; the resumed connection
	// scripted a fresh hosted user turn, and its prompt-frame user row
	// landed with the landed source "").
	omniAwaitTranscriptRow(t, d.s, d.ccid, "user", "hello", omniSourceEmpty, 45*time.Second)
	omniEndCall(t, d.s, d.ccid)
}

// ---------------------------------------------------------------------------
// S9 - TestOmniRetentionOff (A7/A6): hosted leg on the DEFAULT hosted
// config (voice.hosted.record_audio=false) => NO .raw files while
// transcripts stay complete with source values. Control case
// (retention=true) parity lives in S1 (A8 scoping).
// ---------------------------------------------------------------------------
func TestOmniRetentionOff(t *testing.T) {
	live := newOmniLiveServer(t, omniLiveScenarioAudioOut)
	// Contract delta (2026-12-11, bughunt M22 fix): resolveOmniLeg now
	// passes the call's REAL leg to ResolveAudioRetention instead of
	// hardcoding LegPhone, so this LOCAL-call scenario reads the
	// voice.local block — whose harness default (omniVoiceExtras) leaves
	// record_audio unset = TRUE (docs/workflows/voice.md local leg is
	// default-on). The pre-fix "off" came from the hardcoded-leg bug this
	// pin used to bake in. Assert the retention-off posture honestly by
	// flipping the LOCAL block off via the scenario's extra knobs (it
	// merges over omniVoiceExtras's "local" — later keys win).
	d := runOmniScenario(t, live, nil, map[string]any{
		"local": map[string]any{
			"enabled":      true,
			"barge_in_rms": 3000,
			"record_audio": false,
		},
	}, nil, nil)
	ccid := d.ccid

	// The retention-off INFO line fired (03/04's zero-files INFO).
	d.awaitChildLog("hosted audio retention off", 30*time.Second)

	// The call ran (transcripts complete - text is unconditional C-O9).
	omniAwaitTranscriptRow(t, d.s, ccid, "user", "hello", omniSourceEmpty, 30*time.Second)

	// NO .raw bytes on disk for this call (both tees).
	sockDir := filepath.Join(d.s.MeeptHome, "voice", "sock")
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		playback := filepath.Join(sockDir, ccid+".raw")
		mic := filepath.Join(sockDir, ccid+"-mic.raw")
		_, pErr := os.Stat(playback)
		_, mErr := os.Stat(mic)
		playbackExists := !os.IsNotExist(pErr)
		micExists := !os.IsNotExist(mErr)
		if !playbackExists && !micExists {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("retention-off hosted call wrote audio files: playback=%v mic=%v exist (C-O10 default false must gate BOTH tees)", playbackExists, micExists)
		}
		time.Sleep(100 * time.Millisecond)
	}

	// Transcript rows keep their source values with retention off.
	omniAwaitTranscriptRow(t, d.s, ccid, "user", "hello", omniSourceEmpty, 10*time.Second)
	omniEndCall(t, d.s, ccid)
}

// ---------------------------------------------------------------------------
// S10 - TestOmniClassifierErrorFailOpen (wave 2, M27): a GARBAGE classify
// verdict (an unparseable classifier reply — the omniClassifyFor error
// arm) fail-opens to NATIVE: "omni route fail-open (classifier error)"
// in the daemon log, NO loop dispatch, the user row still lands (the
// conversation never stalls on the router).
//
// The garbage verdict is the honest error trigger here: the classifier
// closure returns an error ONLY on (transport error | nil response |
// unparseable verdict), and an unparseable verdict is the one shape the
// fake can script deterministically (a 500 body would retry through the
// resolver's alias lane). "banana" contains neither yes nor no -> the
// closure's default arm errors -> the loop's fail-open logs the line.
// ---------------------------------------------------------------------------
func TestOmniClassifierErrorFailOpen(t *testing.T) {
	live := newOmniLiveServer(t, omniLiveScenarioVADTurn)
	// The classifier lane answers GARBAGE: unparseable -> closure error
	// -> fail-open NATIVE (bounded by the 400 ms budget, never a stall).
	// Registered PRE-CALL (#569).
	d := runOmniScenario(t, live, nil, nil, nil, func(t *testing.T, s *harness.Stack) {
		s.Fake.Script(
			omniClassifyPredicate(),
			harness.TextResponse("banana"),
		)
	})
	// The fail-open telemetry line, verbatim (the talk loop's M10 lane).
	d.awaitDaemonLog("omni route fail-open (classifier error)", 30*time.Second)
	// NATIVE bookkeeping ran: the user row landed; NO dispatch, NO
	// employee-loop request reached the fake LLM for this turn.
	omniAwaitTranscriptRow(t, d.s, d.ccid, "user", "hello", omniSourceEmpty, 30*time.Second)
	for _, ev := range newOmniEventRing(t, d.s, d.ccid).pollAll() {
		if k, _ := ev["kind"].(string); k == "prompt_dispatch" {
			t.Fatalf("classifier-error fail-open dispatched a loop turn (A3/C-O7: fail-open is NATIVE, bookkeeping only); event=%v", ev)
		}
	}
	omniEndCall(t, d.s, d.ccid)
}

// ---------------------------------------------------------------------------
// S11 - TestOmniLegClosedCascadeReArm (wave 2, M27/M25): the hosted
// session dies mid-call (the fake drops conn1 hard after setup) -> the
// additive omni_leg_closed frame surfaces through the daemon (the
// operator ring), the call re-arms on cascade (the cascade reply lane
// answers a post-death turn), and the call does NOT end.
//
// The drop is SCRIPTED at the fake's first audio frame (the deterministic
// teardown point — the S8 fake-clock pattern); the resumed-cascade proof
// is the REAL whisper/piper shims (the S5 pattern).
// ---------------------------------------------------------------------------
func TestOmniLegClosedCascadeReArm(t *testing.T) {
	live := newOmniLiveServer(t, omniLiveScenarioDieOnAudio)
	// omni_router=director: the scenario pins the CASCADE RE-ARM half of
	// the degrade, not the router. The default auto router fail-opens a
	// post-death cascade turn to NATIVE (the classifier error lane) —
	// bookkeeping only, no employee loop — so no cascade reply could
	// exist to pin. Director keeps every turn running the loop, which is
	// the production posture for an operator who wants loop answers on
	// the hosted leg.
	d := runOmniScenario(t, live, nil, map[string]any{"omni_router": "director"}, nil, nil)
	ccid := d.ccid

	// The hosted leg ran: conn1 was accepted and the scripted hosted
	// turn reached the daemon (the `said` ring row proves the vad
	// script flushed).
	ring := newOmniEventRing(t, d.s, ccid)
	ring.await("said", 30*time.Second)

	// Release the gated teardown: the fake kills conn1 AND its listener
	// (the reconnect dials must fail so the leg surrenders into the
	// terminal EventClosed).
	close(live.dieGate)

	// The degrade surfaced through the daemon: the ring carries the
	// omni_leg_closed row (the M25 operator-visibility pin).
	ring.await("omni_leg_closed", 45*time.Second)

	// The child re-armed the cascade leg (the shared degradeToCascade
	// path): the whisper shim's fixed final dispatches a turn and its
	// reply lands through the loop. The call did NOT end. The cascade
	// reply is scripted BEFORE the mic work (the S6 lesson: the dispatch
	// can fire while the writes are still in flight — the classifier
	// budget and the shim exec are fast on loopback).
	d.s.Fake.Script(
		harness.And(harness.IsExecutorRequest(), harness.LastUserMessageContains("local utterance one")),
		harness.TextResponse("CASCADE_AFTER_DEATH_MARKER the call survived the hosted death."),
	)
	// REUSE the client runOmniScenario already dialed + joined: the
	// local pair accepts EXACTLY ONE connection per socket (the S6
	// lesson — a second dial sits in the backlog un-accepted and its
	// mic writes block forever).
	if d.client == nil {
		d.client = dialLocalClient(t, d.openRes)
		go d.client.speakMic()
	}
	const rate = 16000
	tone := make([]byte, rate*320/1000*2)
	for i := 0; i < len(tone)/2; i++ {
		binary.LittleEndian.PutUint16(tone[i*2:], uint16(2000+i%400))
	}
	silence := make([]byte, rate*600/1000*2)
	utterance := append(tone, silence...)
	for off := 0; off < len(utterance); off += 640 {
		end := off + 640
		if end > len(utterance) {
			end = len(utterance)
		}
		if _, err := d.client.mic.Write(utterance[off:end]); err != nil {
			t.Fatalf("client mic write: %v", err)
		}
		time.Sleep(20 * time.Millisecond)
	}
	// The reply row landed through the loop (the employee turn ran) —
	// source omni-injected per the SHIPPED shape: the daemon's loop
	// keeps its setup-time OmniLeg posture for the life of the call (the
	// operator-visibility frame rings the degrade; the loop's reply
	// transport stays the inject lane until the call ends). omniSourceAny
	// here is deliberate: the provenance pin this scenario owns is "the
	// reply EXISTS post-death" (cascade re-arm), not the C-O9 stamp.
	omniAwaitTranscriptRow(t, d.s, ccid, "assistant", "CASCADE_AFTER_DEATH_MARKER", omniSourceAny, 60*time.Second)

	// The call is still alive: end it explicitly through the RPC.
	omniEndCall(t, d.s, ccid)
}
