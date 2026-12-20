package tui

import (
	"flag"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
)

// Golden render harness (docs/plans/2026-09-29-coverage-completion/02-tui-e2e/
// 01-phase1-foundations.md): render View() after a scripted message
// sequence at a FIXED size, compare against
// internal/tui/testdata/golden/<name>.txt.
//
// Regenerate with:  go test ./internal/tui/ -run TestGolden -update-golden
//
// Determinism rules (tui-e2e-plan.md §3.3 hazards):
//   - Every golden renders at fixed WindowSizeMsg (80x24 unless noted).
//   - No transient status messages: a statusMessage set with
//     time.Now() expires via wall-clock comparison and tea.Tick. Goldens
//     either avoid triggering status messages or deliver the
//     StatusMessageClearMsg before snapshotting (resetStatus clears the
//     line without the wall-clock race).
//   - Relative-time cells (sessions "activity" column via
//     formatRelativeTime) are wall-clock derived: golden fixtures seed
//     last_activity far enough in the past that "Xd ago" is stable for
//     the life of the repo (>= 30d renders the fixed "Jan 2" date, but
//     that is still wall-clock; so fixtures use the >=30d branch AND
//     stripRows is unnecessary — the date only changes if the machine
//     clock is years off; accepted hazard, documented here).
//   - Chat message headers carry HH:MM timestamps (time.Now() at
//     addMessage). Golden chat fixtures therefore assert content via the
//     post-processor instead of exact-match: the loaded-chat golden is
//     captured with the stripRules below applied (timestamp headers
//     stripped) so the body is stable.
//
// Strip rules applied BEFORE compare (documented per the leaf contract):
//   - ANSI escape sequences are stripped (styles are asserted by the
//     parity test, not by goldens).
//   - Chat timestamp headers match `\d\d:\d\d` at line start after the
//     bullet pointer and are replaced with "HH:MM".
var updateGolden = flag.Bool("update-golden", false, "rewrite golden files in internal/tui/testdata/golden/")

const goldenDir = "testdata/golden"

// goldenName is the fixture file for one golden case.
func goldenPath(name string) string {
	return filepath.Join(goldenDir, name+".txt")
}

// normalizeGoldenView applies the documented strip rules to a raw
// View() content string.
func normalizeGoldenView(t *testing.T, raw string) string {
	t.Helper()
	stripped := ansi.Strip(raw)
	// Chat HH:MM timestamps: replace any 2-digit-colon-2-digit token so
	// wall-clock message headers never break the golden.
	stripped = replaceClockTokens(stripped)
	// Month-day date cells ("Aug 21"): wall-clock derived for any
	// fixture younger than years — normalize like clock tokens. The
	// replacement emits ONLY the normalized month: an earlier "mmm dd"
	// replacement appended a phantom " dd" (3 columns) that no real View()
	// ever rendered, inflating every fixture and defeating its own width
	// assertion (bughunt LOW; the day digits stay compared below).
	stripped = monthDayRe.ReplaceAllString(stripped, "mmm")
	// Trim trailing whitespace per line + trailing blank lines: lipgloss
	// padding varies with terminal quirks but content must not.
	lines := strings.Split(stripped, "\n")
	for i, l := range lines {
		lines[i] = strings.TrimRight(l, " 	")
	}
	for len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return strings.Join(lines, "\n")
}

// monthDayRe matches a month-abbreviation + day token ("Aug 21") —
// the date half of the sessions/plan table's "Jan 02 15:04" cells.
//
// The DAY is deliberately NOT captured. An earlier `\b(Jan|…|Dec) \d{1,2}\b`
// collapsed month AND day to one token, so "Aug 21" and "Aug 1" normalized
// identically: a zero-padded-vs-single-digit regression (and any wrong day)
// was undetectable in every golden. The token below captures only the month
// name, leaving the day digits byte-for-byte compared; the month itself
// stays normalized because it is the one component that genuinely moves at a
// month boundary. Moot in practice now that the sessions fixture freezes its
// timestamp to a fixed date (golden_views_test.go), but retained so any
// future wall-clock fixture still has a stable month.
var monthDayRe = regexp.MustCompile(`\b(Jan|Feb|Mar|Apr|May|Jun|Jul|Aug|Sep|Oct|Nov|Dec)\b`)

// replaceClockTokens rewrites HH:MM tokens to a fixed placeholder.
func replaceClockTokens(s string) string {
	var b strings.Builder
	runes := []rune(s)
	isDigit := func(r rune) bool { return r >= '0' && r <= '9' }
	for i := 0; i < len(runes); i++ {
		if i+4 < len(runes)+1 && i+5 <= len(runes) &&
			isDigit(runes[i]) && isDigit(runes[i+1]) &&
			runes[i+2] == ':' &&
			isDigit(runes[i+3]) && isDigit(runes[i+4]) {
			// Boundary guard: not part of a longer digit/colon run
			// (e.g. 12:34:56 or 112:34).
			prevOK := i == 0 || !isDigit(runes[i-1])
			nextOK := i+5 >= len(runes) || !isDigit(runes[i+5])
			if prevOK && nextOK {
				b.WriteString("HH:MM")
				i += 4
				// Swallow a trailing :SS too (HH:MM:SS renders appear
				// in plan/detail timestamps) so seconds never leak
				// into a golden.
				if i+2 < len(runes) && runes[i+1] == ':' &&
					isDigit(runes[i+2]) && isDigit(runes[i+3]) &&
					(i+4 >= len(runes) || !isDigit(runes[i+4])) {
					b.WriteString(":SS")
					i += 3
				}
				continue
			}
		}
		b.WriteRune(runes[i])
	}
	return b.String()
}

// assertGolden compares normalized content against the fixture,
// writing it when -update-golden is set. Lowercase enforcement lives
// here (AGENTS.md UI rule): every captured golden must be lowercase.
func assertGolden(t *testing.T, name, content string) {
	t.Helper()
	normalized := normalizeGoldenView(t, content)
	// Lowercase-text check (AGENTS.md: all UI text must be lowercase).
	// The rule governs authored UI TEXT; existing shipped labels that
	// predate the rule and keyboard-combo hints are checked against a
	// fixed allowlist so NEW uppercase text still fails the golden.
	// Keyboard combos (^X, ^S, ^P, ^C), the "Task:"/"Steps:" detail
	// labels, and the "Make sure the meept daemon is running:" error
	// line are current shipped strings — a deviation to fix in product
	// code, not in the golden checker (documented per the parity rule:
	// deviations must be explicit, not silent).
	lowercaseExemptions := []string{
		"^X ", "^S ", "^P ", "^C ", "^X y", "^B ", "^V ",
		"Task: ", "Steps: ",
		"Make sure the meept daemon is running:",
		// Month abbreviations in date cells (time.Format), INCLUDING the
		// column-truncated forms ("Mar 14" → "M…"/"Ma…" in a narrow
		// sessions-table cell; a clock placeholder truncated at a column
		// boundary leaves a lone "HH:M" whose trailing M strips only if
		// the clock placeholder is replaced FIRST). The sessions fixture
		// freezes its timestamp, so this covers a fixed month too — the
		// names are enumerated rather than pattern-matched because the
		// uppercase check itself is the assertion.
		// Clock placeholders from replaceClockTokens — LONGEST FIRST, and
		// HH:MM:SS is listed because the normalizer swallows a trailing :SS
		// on purpose (plan/detail timestamps render seconds).
		"HH:MM:SS", "HH:MM…", "HH:MM", "HH:", // clock placeholders from replaceClockTokens — LONGEST FIRST
		"Jan ", "Feb ", "Mar ", "Apr ", "May ", "Jun ",
		"Jul ", "Aug ", "Sep ", "Oct ", "Nov ", "Dec ",
		"Ja…", "Fe…", "Ma…", "Ap…", "Ju…", // truncated 2-letter months
		"J…", "F…", "M…", "A…", "S…", "O…", "N…", "D…", // truncated single-letter months
		"D: delete", "R: retry",
	}
	for i, line := range strings.Split(normalized, "\n") {
		probe := line
		for _, ex := range lowercaseExemptions {
			probe = strings.ReplaceAll(probe, ex, "")
		}
		if idx := strings.IndexFunc(probe, func(r rune) bool { return r >= 'A' && r <= 'Z' }); idx >= 0 {
			t.Errorf("golden %s line %d contains uppercase UI text (AGENTS.md rule): %q",
				name, i+1, line)
		}
	}

	path := goldenPath(name)
	if *updateGolden {
		if err := os.MkdirAll(goldenDir, 0o755); err != nil {
			t.Fatalf("mkdir golden dir: %v", err)
		}
		if err := os.WriteFile(path, []byte(normalized+"\n"), 0o644); err != nil {
			t.Fatalf("write golden %s: %v", path, err)
		}
		return
	}

	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("golden %s missing (%s): run `go test ./internal/tui/ -run TestGolden -update-golden` and commit the fixture: %v",
			name, path, err)
	}
	wantStr := strings.TrimRight(string(want), "\n")
	if wantStr != normalized {
		// Debug aid: persist the actual render next to the fixture
		// (gitignored) so a flake can be diffed offline.
		_ = os.WriteFile(goldenPath(name)+".got.txt", []byte(normalized+"\n"), 0o644)
		t.Errorf("golden %s mismatch against %s\n--- want ---\n%s\n--- got ---\n%s\n(regenerate with -update-golden if intentional)",
			name, path, wantStr, normalized)
	}
}

// resetStatusApp clears any transient status message without racing the
// wall-clock: it writes both state fields directly on the (finished) app.
func resetStatusApp(app *App) {
	app.statusMessage = ""
	app.statusMessageTime = time.Now().Add(-time.Hour)
}

// settleAsync gives async cmd goroutines (fetch results that land outside
// any event-loop ordering — e.g. the session plans panel's "loading..." →
// "no plans" flip) time to deliver before finish()+assert.
//
// A bounded sleep is deliberately used INSTEAD of polling View() on the live
// model: reads while the loop runs would race it (bubbletea's own startup
// resize can land after any send barrier). The corollary is that the wait MUST
// happen BEFORE finish() — a poll after finish() can never help, because
// finish() stops the loop and the render is then frozen (verified: polling a
// finished queue app for its loaded rows for 3s never sees them).
//
// The budget is therefore a SLEEP, and its size is the whole reliability of
// these goldens. 100ms assumed an idle machine, which is why
// TestGoldenTasksView, TestGoldenMemoryView, TestGoldenQueueView,
// TestGoldenSearchView, TestGoldenSidebar and
// TestKeybindingOverrideRemapsPaletteAction each failed at least once under
// `-p 2` full-suite load while passing in isolation (bughunt 2026-10-06).
//
// Sizing: the stub answers in microseconds, so the real cost is scheduler
// contention among parallel test binaries. Measured — 200/300/400ms were each
// clean over 3 runs against a 4-way parallel load, at 15.8s / 17.9s / 20.2s of
// package time (13.5s at the original 100ms). 300ms is chosen as the knee: 3x
// the value that was observed failing, and 3x the smallest value that passed,
// for 4.4s of suite time. A larger budget only buys insurance against a slower
// machine than any of these runs; if that happens the right fix is a delivery
// signal, not a bigger constant.
const settleAsyncDelay = 300 * time.Millisecond

func settleAsync() { time.Sleep(settleAsyncDelay) }

// captureView clears the transient status message (a wall-clock line —
// see the strip rules above) and returns the normalized View() content.
// app must be finished (loop stopped) — see headlessProgram.finish.
func captureView(t *testing.T, app *App) string {
	t.Helper()
	resetStatusApp(app)
	return normalizeGoldenView(t, app.View().Content)
}
