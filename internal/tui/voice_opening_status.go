// Package tui - voice_opening_status.go renders the opening-lane /
// inbound-hold status element (plan docs/plans/20261130-voice-opening-prewarm,
// leaf 10). Display only: one lowercase status line, no bus topic, no
// event-ring kind, no refresh loop.
//
// PARITY SHAPE: the Flutter GUI mirrors this string in
// ui/flutter_ui/lib/services/voice_service.dart (voiceOpeningStatusLine)
// BYTE-EXACTLY - same field order, same labels, same separator. Change
// one side and change the other in the same commit; the Go parity test
// (TestVoiceOpeningStatusDartParitySource) greps that Dart file for the
// rendered literals, and the Dart test pins the same literals.
//
// UI RULES (each documented per the repo rule):
//   - lowercase: every label and the resolved class are lowercase.
//   - separator: a middle dot (U+00B7), never an em-dash.
//   - bubblezone: this tree runs bubbletea v2 without the bubblezone
//     dependency; the established status-bar tokens (voice StatusLine,
//     quota badges, acp counter, haru element) are plain rendered
//     strings. This element is a member of that family: a non-clickable
//     status render, no new deviation.
//   - tableutil: sizing applies to bubbles/table viewports. This element
//     is a single rendered line, not a table, so there is no viewport to
//     size and no SetRows call.
//
// UNKNOWN STATE: a zero OpeningStatusInput (no config file, absent
// block, nil snapshot) renders "opening: off" - the element never
// panics on absent state. Cached/Total are rendered exactly as given;
// the TUI mount passes 0/0 until a snapshot carries a store count
// (voice.local.status has no such field yet), which reads as "not
// reported" - never a fabricated cache hit rate.
package tui

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/bhodgens/meept/internal/config"

	"github.com/tailscale/hujson"
)

// OpeningStatusInput is the display input for the opening status
// element: voice.opening supplies Enabled and Class,
// voice.inbound.answer_hold_ms supplies HoldMs, and Cached/Total carry
// the store counts once a status snapshot exposes them.
type OpeningStatusInput struct {
	Enabled bool
	Cached  int
	Total   int
	HoldMs  int
	Class   string
}

// VoiceOpeningStatusView renders the one-line opening status:
//
//	opening: cached <n>/<m> · hold <ms>ms · class <class>
//
// and "opening: off" when the lane is disabled or the state is absent
// (zero input). An empty class resolves to "keyed", matching
// clipstore.EffectiveClass (CP1: a clip with no class reads as keyed),
// so the display never shows an empty label or a different class than
// the store would apply.
func VoiceOpeningStatusView(cfg OpeningStatusInput) string {
	if !cfg.Enabled {
		return "opening: off"
	}
	class := strings.ToLower(cfg.Class)
	if class == "" {
		class = "keyed"
	}
	return fmt.Sprintf("opening: cached %d/%d · hold %dms · class %s",
		cfg.Cached, cfg.Total, cfg.HoldMs, class)
}

// loadVoiceOpeningStatus reads the opening/hold display state once at
// App construction (NewApp) - there is deliberately no live refresh
// loop and no bus subscription. A missing file, an absent block, or a
// parse failure returns the zero input, which renders "opening: off".
//
// Scope limit: the global voice.opening.enabled flag is the only
// enable signal the client can see; a per-employee opening_lines pool
// (which enables the lane for that employee without the global flag)
// is not visible here until the daemon exposes a per-call status row.
func loadVoiceOpeningStatus() OpeningStatusInput {
	// Project-local first, then the user home config - the same lookup
	// order loadBranchesEnabled uses.
	if in, ok := loadVoiceOpeningStatusFromFile(".meept/meept.json5"); ok {
		return in
	}
	if homeDir, err := os.UserHomeDir(); err == nil {
		if in, ok := loadVoiceOpeningStatusFromFile(filepath.Join(homeDir, ".meept", "meept.json5")); ok {
			return in
		}
	}
	return OpeningStatusInput{}
}

// loadVoiceOpeningStatusFromFile reads voice.opening and voice.inbound
// from one JSON5 config file. ok=false means the file is absent or
// unreadable/unparseable; the caller then tries the next path.
func loadVoiceOpeningStatusFromFile(path string) (OpeningStatusInput, bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return OpeningStatusInput{}, false
	}
	standardJSON, err := hujson.Standardize(data)
	if err != nil {
		return OpeningStatusInput{}, false
	}
	var mainCfg config.Config
	if err := json.Unmarshal(standardJSON, &mainCfg); err != nil {
		return OpeningStatusInput{}, false
	}
	opening := mainCfg.Voice.Opening
	return OpeningStatusInput{
		Enabled: opening.Enabled,
		HoldMs:  mainCfg.Voice.Inbound.AnswerHoldMs,
		Class:   opening.Class,
		// Cached/Total stay 0 here: this construction-time config read
		// has no daemon snapshot. The LIVE counts arrive on
		// voice.local.status (opening_cached / opening_total, bughunt
		// 2026-11-30 P1-2 daemon half) — the session model's List is
		// the refresh path, not this one-shot mount read.
	}, true
}
