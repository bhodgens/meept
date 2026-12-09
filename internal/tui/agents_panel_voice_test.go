package tui

// agents_panel_voice_test.go — RED gate tests for contract C2 (plan tree
// voice-agent-visibility, leaf 00T-go T3). Pins: the conditional "voice"
// column between "type" and "active", the frozen cell token format
// `tts_voice·leg` (+`+haru` when haru is *true, legs ", "-joined, bare
// `leg` when tts_voice is empty), total column absence for voice-less
// fleets, and the lowercase `voice: <tokens>` detail line.
//
// AgentSummary.VoiceLegs and (*AgentsPanel).showVoice do NOT exist yet —
// this file is compile-RED by design; 02-tui makes it pass. Rows are
// built by JSON-decoding the C1 wire shape into AgentSummary (not by
// naming rpc.RosterVoiceLeg) so the gate accepts either the rpc type or
// the local twin struct C2 allows, while still pinning the element field
// names Leg/TTSVoice/Haru via direct access. Harness mirrors
// agents_panel_render_test.go (stubAgentsRPC + SetSize + updateAgentsTable).

import (
	"encoding/json"
	"strings"
	"testing"

	"charm.land/bubbles/v2/table"
)

// decodeVoiceRows turns a C1-shaped roster JSON snippet into AgentSummary
// rows through the real decoder path — the same way fetchRoster feeds the
// cache — and pins that AgentSummary carries the voice_legs key.
func decodeVoiceRows(t *testing.T, wire string) []AgentSummary {
	t.Helper()
	var rows []AgentSummary
	if err := json.Unmarshal([]byte(wire), &rows); err != nil {
		t.Fatalf("decode roster rows into AgentSummary: %v", err)
	}
	return rows
}

// voiceColumnIndex returns the index of the "voice" column, failing the
// test when the column is absent.
func voiceColumnIndex(t *testing.T, cols []table.Column) int {
	t.Helper()
	for i, c := range cols {
		if c.Title == "voice" {
			return i
		}
	}
	t.Fatalf("no 'voice' column in %v", columnTitles(cols))
	return -1
}

func columnTitles(cols []table.Column) []string {
	out := make([]string, 0, len(cols))
	for _, c := range cols {
		out = append(out, c.Title)
	}
	return out
}

// TestAgentsPanel_ShowVoiceColumn pins leaf 00T T3.1: one employee row
// carrying voice_legs flips showVoice() on, inserts a "voice" column
// between "type" and "active", and renders the frozen token exactly:
// `vc_nicodemus·local+haru` for the single-leg row (haru *true), and the
// ", "-joined multi-leg tokens in config order for the two-leg row.
func TestAgentsPanel_ShowVoiceColumn(t *testing.T) {
	p := NewAgentsPanel(stubAgentsRPC{})
	p.SetSize(140, 30)

	p.agents = decodeVoiceRows(t, `[
		{"id":"companion","type":"employee","status":"running",
		 "voice_legs":[{"leg":"local","tts_voice":"vc_nicodemus","haru":true}]},
		{"id":"secretary","type":"employee","status":"running",
		 "voice_legs":[{"leg":"local","tts_voice":"vc_nicodemus","haru":true},
		               {"leg":"phone","tts_voice":"vc_secretary"}]}
	]`)
	if !p.showVoice() {
		t.Fatalf("showVoice() = false with voice-bound rows cached")
	}
	// Field-name pin on the decoded twin (compile-RED before 02 lands).
	if len(p.agents[0].VoiceLegs) != 1 || p.agents[0].VoiceLegs[0].Leg != "local" ||
		p.agents[0].VoiceLegs[0].TTSVoice != "vc_nicodemus" ||
		p.agents[0].VoiceLegs[0].Haru == nil || *p.agents[0].VoiceLegs[0].Haru != true {
		t.Fatalf("decoded VoiceLegs mangled: %+v", p.agents[0].VoiceLegs)
	}

	p.updateAgentsTable()

	cols := p.table.Columns()
	vi := voiceColumnIndex(t, cols)
	// Column placement (frozen C2): between "type" and "active".
	if cols[vi-1].Title != "type" || cols[vi+1].Title != "active" {
		t.Errorf("voice column not between 'type' and 'active': %v", columnTitles(cols))
	}
	// Every row keeps the column-count invariant (bubbles/table panics otherwise).
	for i, row := range p.table.Rows() {
		if len(row) != len(cols) {
			t.Fatalf("row %d has %d cells, table has %d columns", i, len(row), len(cols))
		}
	}
	if got := p.table.Rows()[0][vi]; got != "vc_nicodemus·local+haru" {
		t.Errorf("voice cell (single leg, haru=true) = %q, want %q", got, "vc_nicodemus·local+haru")
	}
	// Multi-leg row: order + ", " joiner pinned; the tail may be width-
	// truncated, so prefix-assert the joined form (the FULL join is pinned
	// untruncated in the detail-line test below).
	if got := p.table.Rows()[1][vi]; !strings.HasPrefix(got, "vc_nicodemus·local+haru, ") {
		t.Errorf("voice cell (multi leg) = %q, want prefix %q", got, "vc_nicodemus·local+haru, ")
	}
	if !strings.Contains(p.View(), "vc_nicodemus") {
		t.Errorf("agents panel view missing the voice token\n%s", p.View())
	}
}

// TestAgentsPanel_VoiceColumnAbsent pins R5 on the TUI surface (leaf 00T
// T3.2): when no cached row carries legs, showVoice() is false and the
// column list is byte-identical to today's default — mirror of the
// showExec absence assertion ("exec" header check) in
// agents_panel_render_test.go.
func TestAgentsPanel_VoiceColumnAbsent(t *testing.T) {
	p := NewAgentsPanel(stubAgentsRPC{})
	p.SetSize(140, 30)
	defaultCols := columnTitles(p.table.Columns())

	p.agents = decodeVoiceRows(t, `[
		{"id":"emp-plain","type":"employee","status":"running"},
		{"id":"coder","type":"agent","status":"running"},
		{"id":"empty-legs","type":"employee","status":"running","voice_legs":[]}
	]`)
	if p.showVoice() {
		t.Fatalf("showVoice() = true with no voice-bound rows (empty slice must not count)")
	}
	p.updateAgentsTable()

	got := columnTitles(p.table.Columns())
	if strings.Join(got, ",") != strings.Join(defaultCols, ",") {
		t.Errorf("column list changed for a voice-less fleet:\n got %v\nwant %v", got, defaultCols)
	}
	if out := p.View(); strings.Contains(out, "voice") {
		t.Errorf("voice-less fleet render contains a 'voice' token anywhere:\n%s", out)
	}
	for i, row := range p.table.Rows() {
		if len(row) != len(defaultCols) {
			t.Errorf("row %d has %d cells, want %d (no column added)", i, len(row), len(defaultCols))
		}
	}
}

// TestAgentsPanel_DetailVoiceLine pins leaf 00T T3.3: the detail view of
// a voice-bound selection carries the lowercase `voice: <tokens>` line
// using the SAME frozen format, FULLY joined (no width truncation in
// detail), and a voice-less selection carries no such line.
func TestAgentsPanel_DetailVoiceLine(t *testing.T) {
	p := NewAgentsPanel(stubAgentsRPC{})
	p.SetSize(140, 30)

	bound := decodeVoiceRows(t, `[
		{"id":"companion","type":"employee","status":"running",
		 "voice_legs":[{"leg":"local","tts_voice":"vc_nicodemus","haru":true},
		               {"leg":"phone","tts_voice":"vc_secretary"}]}
	]`)
	p.detail = &AgentDetail{Agent: bound[0]}
	p.subView = agentsViewDetail

	out := p.View()
	if !strings.Contains(out, "voice: vc_nicodemus·local+haru, vc_secretary·phone") {
		t.Errorf("detail view missing the joined voice line\n%s", out)
	}
	if strings.Contains(out, "Voice:") {
		t.Errorf("detail voice line is not lowercase\n%s", out)
	}

	unbound := decodeVoiceRows(t, `[{"id":"emp-plain","type":"employee","status":"running"}]`)
	p.detail = &AgentDetail{Agent: unbound[0]}
	out = p.View()
	if strings.Contains(out, "voice:") {
		t.Errorf("detail view renders a voice line for an unbound employee\n%s", out)
	}
}
