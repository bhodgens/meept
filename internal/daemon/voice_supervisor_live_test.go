package daemon

// Regression pin (bughunt: supervisor / stream-gate live-config disagreement):
// the CT5 stream gate, the C6 supervisor Check, the CT7 connected-utterance
// gate and the turn runner must ALL read ONE [voice] config snapshot per
// call. Commit 04904d69 made the stream gate read live cfgLive, but the
// Supervisor object was built once from the frozen construction cfg and
// never rebuilt on daemon.reloaded — after a toggle the gate said "stream,
// no per-sentence check" while Check still ran (or vice versa). P1 posture:
// supervisor_enabled=true means streaming is inert and every sentence is
// still fact-checked.
//
// This test drives the REAL WireVoice construction and the REAL production
// gate/Check/runner methods, toggles supervisor_enabled through the REAL
// daemon.reloaded bus subscription (reloadVoiceConfig re-reading the config
// file), and asserts all four consumers agree after a toggle BOTH ways.
//
// NON-VACUITY: reverting either half (gate reads boot snapshot, or Check
// reads the frozen supervisor cfg instead of the shared snapshot) makes a
// direction fail below. Verified by the red-run procedure in the task log.

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/bus"
	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/voice"
	"github.com/bhodgens/meept/pkg/models"
)

// supervisorCountingChatter records Check's chatter reach. ALLOW means a Check
// that actually ran the gate; the shared-snapshot wrapper must short-circuit
// to the disabled allow-all verdict when supervisor is OFF on the snapshot.
type supervisorCountingChatter struct {
	mu    sync.Mutex
	calls int
}

func (c *supervisorCountingChatter) Ask(context.Context, string) (string, error) {
	c.mu.Lock()
	c.calls++
	c.mu.Unlock()
	return "ALLOW", nil
}

func (c *supervisorCountingChatter) count() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.calls
}

// writeSupervisorToggleConfig writes a minimal $MEEPT_HOME/meept.json5 whose
// voice.supervisor_enabled resolves to enabled. LoadDefault merges defaults,
// so the other fields WireVoice needs keep their shipped values.
func writeSupervisorToggleConfig(t *testing.T, home string, enabled bool) {
	t.Helper()
	if err := os.MkdirAll(home, 0o755); err != nil { //nolint:gosec // G703: test-owned temp dir
		t.Fatalf("home: %v", err)
	}
	body := fmt.Sprintf(`{
  "voice": {
    "enabled": true,
    "default_employee": "phone-employee",
    "supervisor_enabled": %t,
    "stream_reply": true
  }
}`, enabled)
	if err := os.WriteFile(filepath.Join(home, "meept.json5"), []byte(body), 0o600); err != nil { //nolint:gosec // G703: fixed leaf under temp dir
		t.Fatalf("write config: %v", err)
	}
}

// streamToggleReloadMsg is the same daemon.reloaded bus message the daemon
// publishes (voice_clip_planner_test.go's newReloadBusMessage seam).
func supervisorToggleReloadMsg(t *testing.T) *models.BusMessage {
	t.Helper()
	msg, err := models.NewBusMessage(models.MessageTypeEvent, "test", map[string]any{"event": "reloaded"})
	if err != nil {
		t.Fatalf("bus message: %v", err)
	}
	return msg
}

// waitSupervisorToggle polls cfgLive until it carries the wanted value (the
// daemon.reloaded subscriber runs on its own goroutine).
func waitSupervisorToggle(t *testing.T, w *VoiceWiring, want bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if vcfg := w.currentVoiceCfg(); vcfg.SupervisorEnabled == want {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("live supervisor_enabled never became %t (cfgLive snapshot stuck)", want)
}

// TestSupervisorGateAgreeOnLiveSnapshot is the cross-consumer pin: after a
// real daemon.reloaded toggles supervisor_enabled, the gate (stream +
// connected sentences), the supervisor Check verdict path and the turn
// runner all agree on the SAME resolved value. Asserted in BOTH directions.
func TestSupervisorGateAgreeOnLiveSnapshot(t *testing.T) {
	deps := wireVoiceTestDeps(t, "") // no dedicated model -> injected chatter
	chatter := &supervisorCountingChatter{}
	deps.SupervisorChatter = chatter
	// Boot posture: supervisor OFF, streaming ON (P1 => streaming allowed).
	deps.Config.Voice.SupervisorEnabled = false
	on := true
	deps.Config.Voice.StreamReply = &on

	// The reload handler re-reads LoadDefault() from MEEPT_HOME. Seed the
	// file to the boot posture first so the first toggle is a real change.
	home := os.Getenv("MEEPT_HOME")
	if home == "" {
		t.Fatal("wireVoiceTestDeps did not set MEEPT_HOME")
	}
	writeSupervisorToggleConfig(t, home, false)

	w, err := WireVoice(context.Background(), deps)
	if err != nil {
		t.Fatalf("WireVoice: %v", err)
	}
	if w == nil {
		t.Fatal("WireVoice returned nil wiring")
	}
	defer w.Employee.Close()

	// Attach the REAL daemon.reloaded subscription (the same one Start arms
	// through startClipReloadWatch) and a stop context for its goroutine.
	w.bus = bus.New(nil, testLogger(t))
	w.stopCtx, w.stopCancel = context.WithCancel(context.Background())
	defer w.stopCancel()
	w.startClipReloadWatch()

	call := voice.Instance{CallControlID: "cc-supervisor-live-pin"}
	runner := w.Employee.streamRunner
	if runner == nil {
		t.Fatal("WireVoice did not retain the wired turn runner")
	}

	// -- Boot/off direction: supervisor OFF => streaming allowed, connected
	// utterances ON, and Check takes the disabled allow-all short-circuit
	// (the chatter is NEVER called).
	w.recordGateSnapshot(call.CallControlID, w.resolveGateSnapshot())
	if !w.streamEnabledForCall(call) {
		t.Fatal("boot stream gate = false, want true (supervisor off, stream_reply=true)")
	}
	if !w.connectSentencesForCall(call.CallControlID) {
		t.Fatal("boot connectSentences = false, want true (supervisor off)")
	}
	snapCtx := withCallGateSnapshot(context.Background(), w.snapshotForCall(call.CallControlID))
	if !runner.streamEnabledForTurn(snapCtx) {
		t.Fatal("boot runner stream = false, want true (supervisor off)")
	}
	verdict, err := w.supervisor.Check(snapCtx, call.CallControlID, "check the calendar")
	if err != nil {
		t.Fatalf("Check(off): %v", err)
	}
	if !verdict.Allowed {
		t.Fatalf("Check(off) verdict = %+v, want allow-all", verdict)
	}
	if got := chatter.count(); got != 0 {
		t.Fatalf("chatter called %d times with supervisor off; the disabled gate must short-circuit", got)
	}

	// -- Live toggle ON via the REAL daemon.reloaded bus topic. The
	// subscriber re-reads the config file and republishes cfgLive.
	writeSupervisorToggleConfig(t, home, true)
	w.bus.Publish("daemon.reloaded", supervisorToggleReloadMsg(t))
	waitSupervisorToggle(t, w, true)

	// Record the snapshot exactly as call setup does for an NEXT call using
	// the post-reload config: gate, supervisor and runner must all see the
	// same supervisor=true. (Existing live calls keep their setup-time
	// snapshot by design; a new call is where the toggle lands.)
	w.recordGateSnapshot(call.CallControlID, w.resolveGateSnapshot())
	if w.streamEnabledForCall(call) {
		t.Fatal("post-reload stream gate = true with supervisor_enabled=true; P1 requires streaming INERT")
	}
	if w.connectSentencesForCall(call.CallControlID) {
		t.Fatal("post-reload connectSentences = true with supervisor_enabled=true; per-sentence path mandatory")
	}
	snapCtx = withCallGateSnapshot(context.Background(), w.snapshotForCall(call.CallControlID))
	if runner.streamEnabledForTurn(snapCtx) {
		t.Fatal("post-reload runner stream = true with supervisor_enabled=true; runner disagrees with gate")
	}
	// With supervisor ON the chatter must actually be consulted (the gate is
	// live, not frozen-off at construction).
	before := chatter.count()
	verdict, err = w.supervisor.Check(snapCtx, call.CallControlID, "check the calendar")
	if err != nil {
		t.Fatalf("Check(on): %v", err)
	}
	if !verdict.Allowed {
		t.Fatalf("Check(on) verdict = %+v, want allow (probe chatter allows)", verdict)
	}
	if got := chatter.count(); got <= before {
		t.Fatalf("chatter count %d -> %d with supervisor on; the live gate must call the chatter", before, got)
	}

	// -- Live toggle OFF again: all consumers recover together.
	writeSupervisorToggleConfig(t, home, false)
	w.bus.Publish("daemon.reloaded", supervisorToggleReloadMsg(t))
	waitSupervisorToggle(t, w, false)
	w.recordGateSnapshot(call.CallControlID, w.resolveGateSnapshot())

	if !w.streamEnabledForCall(call) {
		t.Fatal("after off-toggle stream gate = false, want true")
	}
	if !w.connectSentencesForCall(call.CallControlID) {
		t.Fatal("after off-toggle connectSentences = false, want true")
	}
	snapCtx = withCallGateSnapshot(context.Background(), w.snapshotForCall(call.CallControlID))
	if !runner.streamEnabledForTurn(snapCtx) {
		t.Fatal("after off-toggle runner stream = false, want true")
	}
	before = chatter.count()
	if _, err := w.supervisor.Check(snapCtx, call.CallControlID, "check the calendar"); err != nil {
		t.Fatalf("Check(off-again): %v", err)
	}
	if got := chatter.count(); got != before {
		t.Fatalf("chatter called after supervisor off again (%d -> %d); gate must be inert", before, got)
	}

	// Sanity: a hand-built wiring without the recorded snapshot still falls
	// back to the live config (byte-identical to the pre-fix gate tests).
	live := w.cfg
	live.SupervisorEnabled = true
	setLiveVoiceCfg(t, w, live)
	if w.streamEnabledForCall(voice.Instance{CallControlID: "cc-unrecorded"}) {
		t.Fatal("unrecorded call gate = true with live supervisor_enabled=true; fallback lost")
	}
}

// TestConfigSourceIsSingleSnapshot pins the shared helper itself: one
// resolution yields both the stream disqualifier and the connected-
// utterance flag from the SAME struct, so they cannot diverge.
func TestConfigSourceIsSingleSnapshot(t *testing.T) {
	vcfg := config.VoiceConfig{SupervisorEnabled: true}
	on := true
	vcfg.StreamReply = &on
	w := &VoiceWiring{cfg: vcfg}
	snap := w.resolveGateSnapshot()
	if !snap.supervisorEnabled || !snap.streamReplyOn {
		t.Fatalf("snapshot = %+v, want supervisor=true stream=true", snap)
	}
	if snap.streamEnabled() {
		t.Fatal("P1 violated: supervisor=true must make streaming inert")
	}
	vcfg.SupervisorEnabled = false
	w = &VoiceWiring{cfg: vcfg}
	snap = w.resolveGateSnapshot()
	if !snap.streamEnabled() {
		t.Fatal("supervisor=false + stream_reply=true must allow streaming")
	}
}
