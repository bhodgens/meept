package daemon

// Regression pin (voice streaming gate live-reload): the CT5 streaming gate
// and its CT7 connected-utterance companion must read the daemon.reloaded
// [voice] snapshot (currentVoiceCfg), NOT the frozen construction value.
// An operator toggling stream_reply / supervisor_enabled at runtime takes
// effect on the next call without a daemon restart. This test drives the
// REAL WireVoice construction and the exact production gate methods, then
// swaps cfgLive the same way reloadVoiceConfig does.
//
// NON-VACUITY: this test fails if the gate reads the boot snapshot (w.cfg)
// instead of the live one. It was verified RED against the pre-fix code and
// GREEN after the fix.

import (
	"context"
	"testing"

	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/voice"
)

// setLiveVoiceCfg swaps cfgLive under cfgMu exactly as reloadVoiceConfig
// does; it leaves w.cfg (the immutable construction value) untouched.
func setLiveVoiceCfg(t *testing.T, w *VoiceWiring, vcfg config.VoiceConfig) {
	t.Helper()
	w.cfgMu.Lock()
	w.cfgLive = &vcfg
	w.cfgMu.Unlock()
}

// TestStreamGateFollowsLiveReload drives WireVoice with a boot config where
// streaming is OFF (stream_reply=false, supervisor off), then republishes a
// live [voice] snapshot with stream_reply=true. The gate must flip to ON
// with no restart while the boot snapshot stays false.
func TestStreamGateFollowsLiveReload(t *testing.T) {
	deps := wireVoiceTestDeps(t, "") // supervisor model empty => no dedicated chatter
	// Boot posture: supervisor OFF, streaming explicitly OFF.
	off := false
	deps.Config.Voice.SupervisorEnabled = false
	deps.Config.Voice.StreamReply = &off

	w, err := WireVoice(context.Background(), deps)
	if err != nil {
		t.Fatalf("WireVoice: %v", err)
	}
	if w == nil {
		t.Fatal("WireVoice returned nil wiring")
	}
	defer w.Employee.Close()

	call := voice.Instance{CallControlID: "cc-stream-reload"}
	// Boot read: gate OFF (stream_reply=false).
	if w.streamEnabledForCall(call) {
		t.Fatal("boot stream gate = true, want false (stream_reply=false at construction)")
	}

	// Reload republish (reloadVoiceConfig's exact seam): flip stream_reply
	// ON live; boot snapshot untouched.
	on := true
	live := w.cfg
	live.StreamReply = &on
	setLiveVoiceCfg(t, w, live)

	if !w.streamEnabledForCall(call) {
		t.Fatal("post-reload stream gate = false, want true (live stream_reply toggle froze at boot snapshot)")
	}
	if w.cfg.StreamReply == nil || *w.cfg.StreamReply {
		t.Fatal("test corrupted the boot snapshot (w.cfg must stay immutable)")
	}

	// Reload back OFF live; gate must follow again.
	live.StreamReply = &off
	setLiveVoiceCfg(t, w, live)
	if w.streamEnabledForCall(call) {
		t.Fatal("second-swap stream gate = true, want false (live off toggle)")
	}
}

// TestStreamGateSupervisorDisqualifierLive pins the P1 posture (plan
// master.md:384): supervisor_enabled=true makes streaming INERT regardless
// of stream_reply, and the connected-utterance gate is forced off — both
// read from the LIVE snapshot. This must hold after a reload, not just at
// construction.
func TestStreamGateSupervisorDisqualifierLive(t *testing.T) {
	deps := wireVoiceTestDeps(t, "")
	on := true
	deps.Config.Voice.SupervisorEnabled = false
	deps.Config.Voice.StreamReply = &on

	w, err := WireVoice(context.Background(), deps)
	if err != nil {
		t.Fatalf("WireVoice: %v", err)
	}
	if w == nil {
		t.Fatal("WireVoice returned nil wiring")
	}
	defer w.Employee.Close()

	call := voice.Instance{CallControlID: "cc-supervisor-disqualifier"}
	// Boot: supervisor off + stream on => gate ON, connected sentences ON.
	if !w.streamEnabledForCall(call) {
		t.Fatal("boot stream gate = false, want true (stream_reply=true, supervisor=false)")
	}
	if !w.connectSentencesForCall(call.CallControlID) {
		t.Fatal("boot connectSentences = false, want true (supervisor off)")
	}

	// Live reload: supervisor ON, stream_reply still ON. P1 => stream
	// INERT, connected sentences forced off.
	live := w.cfg
	live.SupervisorEnabled = true
	setLiveVoiceCfg(t, w, live)

	if w.streamEnabledForCall(call) {
		t.Fatal("post-reload stream gate = true with supervisor_enabled=true; P1 matrix requires stream INERT")
	}
	if w.connectSentencesForCall(call.CallControlID) {
		t.Fatal("post-reload connectSentences = true with supervisor_enabled=true; per-sentence path is mandatory")
	}

	// Flip supervisor back off live: gate and connected sentences recover.
	live.SupervisorEnabled = false
	setLiveVoiceCfg(t, w, live)
	if !w.streamEnabledForCall(call) {
		t.Fatal("after supervisor off, stream gate = false, want true")
	}
	if !w.connectSentencesForCall(call.CallControlID) {
		t.Fatal("after supervisor off, connectSentences = false, want true")
	}
}

// TestRunnerStreamReplyFollowsLiveReload pins the runner half of the fix:
// the loopTurnRunner resolved at WireVoice construction consults the live
// stream_reply snapshot per turn. The slot is armed by WireVoice; this
// asserts the arm reaches the runner through the real wiring chain.
func TestRunnerStreamReplyFollowsLiveReload(t *testing.T) {
	deps := wireVoiceTestDeps(t, "")
	off := false
	deps.Config.Voice.SupervisorEnabled = false
	deps.Config.Voice.StreamReply = &off

	w, err := WireVoice(context.Background(), deps)
	if err != nil {
		t.Fatalf("WireVoice: %v", err)
	}
	if w == nil {
		t.Fatal("WireVoice returned nil wiring")
	}
	defer w.Employee.Close()

	runner := w.Employee.streamRunner
	if runner == nil {
		t.Fatal("WireVoice did not retain the wired loopTurnRunner")
	}
	if runner.streamReplyLive == nil {
		t.Fatal("WireVoice did not arm the runner's live stream_reply resolver")
	}
	if runner.streamEnabledForTurn(context.Background()) {
		t.Fatal("boot runner stream = true, want false (stream_reply=false at construction)")
	}

	on := true
	live := w.cfg
	live.StreamReply = &on
	setLiveVoiceCfg(t, w, live)
	if !runner.streamEnabledForTurn(context.Background()) {
		t.Fatal("post-reload runner stream = false, want true (live toggle did not reach the runner)")
	}

	live.StreamReply = &off
	setLiveVoiceCfg(t, w, live)
	if runner.streamEnabledForTurn(context.Background()) {
		t.Fatal("second-swap runner stream = true, want false")
	}
}
