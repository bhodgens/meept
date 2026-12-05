package models

// Issue #187 regression pins: the restored-transcript mode-badge
// hydration joins dispatch rows to bubbles EXACTLY by turn_id (the
// primary join), the async fetch carries a stale-generation guard, and
// the fetch passes an explicit row limit (the RPC default of 50 silently
// truncated long sessions).

import (
	"encoding/json"
	"testing"

	"charm.land/lipgloss/v2"

	"github.com/bhodgens/meept/internal/tui/types"
)

// TestTurnIDJoinBadgesIdenticalInputsCorrectly is the #187 headline pin:
// two IDENTICAL user inputs with DISTINCT turn ids must badge the RIGHT
// bubbles. The M12 positional join passed this only by luck (same count
// on both sides); any off-by-one shift (a client-local notice bubble, a
// missing row) misbadged. The turn_id join is immune.
func TestTurnIDJoinBadgesIdenticalInputsCorrectly(t *testing.T) {
	m := &ChatModel{}
	msgs := []ChatMessage{
		{Role: RoleUser, Content: "yes", TurnID: "turn-A"},
		{Role: RoleAssistant, Content: "planning started"},
		{Role: RoleUser, Content: "yes", TurnID: "turn-B"},
		{Role: RoleAssistant, Content: "done"},
	}
	rows := []dispatchTraceRow{
		{TurnID: "turn-A", InputSummary: "yes", IntentType: "plan", HandlerCase: "async_dispatch"},
		{TurnID: "turn-B", InputSummary: "yes", IntentType: "direct", HandlerCase: "direct_mode"},
	}
	m.applyRestoredClassifications(msgs, rows)
	if msgs[1].IntentType != "plan" || msgs[1].HandlerCase != "async_dispatch" {
		t.Errorf("bubble 1 badges = %q/%q, want plan/async_dispatch (joined by turn-A)", msgs[1].IntentType, msgs[1].HandlerCase)
	}
	if msgs[3].IntentType != "direct" || msgs[3].HandlerCase != "direct_mode" {
		t.Errorf("bubble 3 badges = %q/%q, want direct/direct_mode (joined by turn-B)", msgs[3].IntentType, msgs[3].HandlerCase)
	}
}

// TestTurnIDJoinSurvivesSwappedRowOrder proves the join is by IDENTITY,
// not arrival order: rows arrive newest-first on the wire and the cmd
// reverses them, so even a reversed row list must land the badges on the
// same bubbles.
func TestTurnIDJoinSurvivesSwappedRowOrder(t *testing.T) {
	m := &ChatModel{}
	msgs := []ChatMessage{
		{Role: RoleUser, Content: "yes", TurnID: "turn-A"},
		{Role: RoleAssistant, Content: "planning started"},
		{Role: RoleUser, Content: "yes", TurnID: "turn-B"},
		{Role: RoleAssistant, Content: "done"},
	}
	rows := []dispatchTraceRow{
		{TurnID: "turn-B", InputSummary: "yes", IntentType: "direct", HandlerCase: "direct_mode"},
		{TurnID: "turn-A", InputSummary: "yes", IntentType: "plan", HandlerCase: "async_dispatch"},
	}
	m.applyRestoredClassifications(msgs, rows)
	if msgs[1].IntentType != "plan" || msgs[3].IntentType != "direct" {
		t.Errorf("swapped row order changed the join: bubble1=%q bubble3=%q, want plan/direct", msgs[1].IntentType, msgs[3].IntentType)
	}
}

// TestTurnIDJoinShiftedRowsBadgeRightBubbles is the bug the positional
// join could not survive: an extra assistant bubble the daemon never
// persisted (client-local notice) shifts positional nth<->nth mapping.
// With turn ids the badges still land on the correct bubbles.
func TestTurnIDJoinShiftedRowsBadgeRightBubbles(t *testing.T) {
	m := &ChatModel{}
	msgs := []ChatMessage{
		{Role: RoleUser, Content: "yes", TurnID: "turn-A"},
		{Role: RoleAssistant, Content: "planning started"},
		{Role: RoleSystem, Content: "[local notice the daemon never stored]"},
		{Role: RoleUser, Content: "yes", TurnID: "turn-B"},
		{Role: RoleAssistant, Content: "done"},
	}
	rows := []dispatchTraceRow{
		{TurnID: "turn-A", InputSummary: "yes", IntentType: "plan", HandlerCase: "async_dispatch"},
		{TurnID: "turn-B", InputSummary: "yes", IntentType: "direct", HandlerCase: "direct_mode"},
	}
	m.applyRestoredClassifications(msgs, rows)
	if msgs[1].IntentType != "plan" || msgs[1].HandlerCase != "async_dispatch" {
		t.Errorf("bubble 1 badges = %q/%q, want plan/async_dispatch despite the shifted row lane", msgs[1].IntentType, msgs[1].HandlerCase)
	}
	if msgs[4].IntentType != "direct" || msgs[4].HandlerCase != "direct_mode" {
		t.Errorf("bubble 4 badges = %q/%q, want direct/direct_mode despite the shifted row lane", msgs[4].IntentType, msgs[4].HandlerCase)
	}
}

// TestLegacyTranscriptFallsBackToPositionalJoin pins the M12 fallback:
// no turn ids anywhere => the positional join still runs (the existing
// M12 pins cover its behavior; here we prove the fallback is REACHED and
// badges land positionally).
func TestLegacyTranscriptFallsBackToPositionalJoin(t *testing.T) {
	m := &ChatModel{}
	msgs := m12TwoYesTurns() // no TurnID on the user bubbles
	m.applyRestoredClassifications(msgs, m12PrivacyRows())
	if msgs[1].IntentType != "plan" || msgs[3].IntentType != "direct" {
		t.Errorf("positional fallback not reached: bubble1=%q bubble3=%q, want plan/direct", msgs[1].IntentType, msgs[3].IntentType)
	}
}

// TestMixedLegacyUserBubbleFallsBackToPositionalJoin: one legacy user
// bubble without a turn id makes the exact join refuse the WHOLE
// transcript (it cannot cover it), falling back to position rather than
// silently leaving mixed-shape turns unbadged.
func TestMixedLegacyUserBubbleFallsBackToPositionalJoin(t *testing.T) {
	m := &ChatModel{}
	msgs := []ChatMessage{
		{Role: RoleUser, Content: "first"}, // legacy row: no turn id
		{Role: RoleAssistant, Content: "answer one"},
		{Role: RoleUser, Content: "second", TurnID: "turn-B"},
		{Role: RoleAssistant, Content: "answer two"},
	}
	rows := []dispatchTraceRow{
		{TurnID: "sess-1:1", InputSummary: "first", IntentType: "plan", HandlerCase: "async_dispatch"},
		{TurnID: "turn-B", InputSummary: "second", IntentType: "direct", HandlerCase: "direct_mode"},
	}
	m.applyRestoredClassifications(msgs, rows)
	if msgs[1].IntentType != "plan" || msgs[3].IntentType != "direct" {
		t.Errorf("mixed-shape fallback: bubble1=%q bubble3=%q, want plan/direct", msgs[1].IntentType, msgs[3].IntentType)
	}
}

// TestHydrationCmdCarriesLimitAndGeneration pins the fetch half: the cmd
// must pass an explicit limit (not silently accept the RPC default of
// 50) and capture the generation it was armed with.
func TestHydrationCmdCarriesLimitAndGeneration(t *testing.T) {
	mock := &m12CountingRPC{MockChatRPCClient: NewMockChatRPCClient()}
	style := lipgloss.NewStyle()
	m := NewChatModelWithConfig(mock, style, style, style, "once",
		InputBehaviorConfig{EnterBehavior: "shift_sends"}, ChatConfig{})
	m.sessionID = "sess-1"

	cmd := m.dispatchTraceHydrateCmd("sess-1", []ChatMessage{
		{Role: RoleAssistant, Content: "unbadged"},
	})
	if cmd == nil {
		t.Fatal("hydrate cmd = nil, want an armed fetch")
	}
	if m.badgeHydrationGen != 1 {
		t.Errorf("badgeHydrationGen = %d after arming, want 1", m.badgeHydrationGen)
	}
	// Capture the limit param the cmd passes (limitingRPC records it).
	rec := &m12LimitRecordingRPC{MockChatRPCClient: mock.MockChatRPCClient}
	m.rpc = rec
	cmd = m.dispatchTraceHydrateCmd("sess-1", []ChatMessage{
		{Role: RoleAssistant, Content: "unbadged"},
	})
	msg := cmd()
	if rec.lastLimit != dispatchTraceRowLimit {
		t.Errorf("fetch passed limit = %v, want the explicit dispatchTraceRowLimit (%d); the RPC default of 50 silently truncates long sessions", rec.lastLimit, dispatchTraceRowLimit)
	}
	delivered, ok := msg.(DispatchTraceLoadedMsg)
	if !ok {
		t.Fatalf("cmd delivered %T, want DispatchTraceLoadedMsg", msg)
	}
	if delivered.Generation != 2 {
		t.Errorf("msg.Generation = %d, want 2 (the arming generation)", delivered.Generation)
	}
}

// TestStaleGenerationDropsResult pins the staleness guard: a
// DispatchTraceLoadedMsg from a superseded hydration attempt (an older
// generation) must be dropped by Update — never stamped onto a
// transcript a session switch has since replaced.
func TestStaleGenerationDropsResult(t *testing.T) {
	rows := `[{"session_id":"sess-1","turn_id":"turn-A","intent_type":"plan","handler_case":"async_dispatch"}]`
	traceMock := &mockTraceRPC{MockChatRPCClient: NewMockChatRPCClient(), traceResp: rows}
	style := lipgloss.NewStyle()
	m := NewChatModelWithConfig(traceMock, style, style, style, "once",
		InputBehaviorConfig{EnterBehavior: "shift_sends"}, ChatConfig{})
	m.sessionID = "sess-1"
	// Transcript for sess-1 with one unbadged assistant bubble.
	m.sessionMessages["sess-1"] = []ChatMessage{
		{Role: RoleUser, Content: "yes", TurnID: "turn-A"},
		{Role: RoleAssistant, Content: "planning started"},
	}

	// Arm hydration gen 1, then switch-session style re-arm bumps gen 2:
	// the gen-1 result must be dropped.
	cmd := m.dispatchTraceHydrateCmd("sess-1", m.sessionMessages["sess-1"])
	first := cmd().(DispatchTraceLoadedMsg)
	cmd2 := m.dispatchTraceHydrateCmd("sess-1", m.sessionMessages["sess-1"])
	second := cmd2().(DispatchTraceLoadedMsg)
	if first.Generation == second.Generation {
		t.Fatalf("two arms share generation %d; the counter must be monotonic", first.Generation)
	}

	m.Update(second) // fresh generation: applies
	saved := m.sessionMessages["sess-1"]
	if saved[1].IntentType == "" {
		t.Fatal("fresh-generation hydration was dropped; the current attempt must apply")
	}
	// Reset and prove the STALE one is dropped.
	m.sessionMessages["sess-1"] = []ChatMessage{
		{Role: RoleUser, Content: "yes", TurnID: "turn-A"},
		{Role: RoleAssistant, Content: "planning started"},
	}
	m.Update(first) // stale generation: must be a no-op
	if m.sessionMessages["sess-1"][1].IntentType != "" || m.sessionMessages["sess-1"][1].HandlerCase != "" {
		t.Errorf("stale-generation hydration stamped the transcript (bubble badges %q/%q); it must be dropped", m.sessionMessages["sess-1"][1].IntentType, m.sessionMessages["sess-1"][1].HandlerCase)
	}
}

// m12LimitRecordingRPC records the limit param of every
// session.dispatch_trace call.
type m12LimitRecordingRPC struct {
	*MockChatRPCClient
	lastLimit any
}

func (r *m12LimitRecordingRPC) Call(method string, params any) (json.RawMessage, error) {
	if method == "session.dispatch_trace" {
		if p, ok := params.(map[string]any); ok {
			r.lastLimit = p["limit"]
		}
	}
	return r.MockChatRPCClient.Call(method, params)
}

// mockTraceRPC answers session.dispatch_trace with a canned entries
// payload (everything else falls through).
type mockTraceRPC struct {
	*MockChatRPCClient
	traceResp string
}

func (r *mockTraceRPC) Call(method string, params any) (json.RawMessage, error) {
	if method == "session.dispatch_trace" {
		return json.RawMessage(`{"entries":` + r.traceResp + `,"count":1}`), nil
	}
	return r.MockChatRPCClient.Call(method, params)
}

// TestLoadedMsgTurnIDFromMetadata pins the client decode: a persisted
// user row carrying the metadata "turn_id" key lands it on the
// ChatMessage.TurnID join field (issue #187 producer/consumer pair).
func TestLoadedMsgTurnIDFromMetadata(t *testing.T) {
	mock := &m12CountingRPC{MockChatRPCClient: NewMockChatRPCClient()}
	style := lipgloss.NewStyle()
	m := NewChatModelWithConfig(mock, style, style, style, "once",
		InputBehaviorConfig{EnterBehavior: "shift_sends"}, ChatConfig{})
	m.sessionID = "sess-1"
	m.sessionMessages["sess-1"] = []ChatMessage{}

	m.Update(SessionMessagesLoadedMsg{
		SessionID: "sess-1",
		Messages: []types.SessionMessage{
			{ID: 1, Role: RoleUser, Content: "yes", Metadata: map[string]string{"turn_id": "turn-A"}},
			{ID: 2, Role: RoleAssistant, Content: "planning started"},
		},
	})
	saved := m.sessionMessages["sess-1"]
	if len(saved) != 2 || saved[0].TurnID != "turn-A" {
		t.Fatalf("restored user bubble TurnID = %q (len=%d), want turn-A read from the metadata side channel", saved[0].TurnID, len(saved))
	}
}
