//go:build e2e

// normalizeView is the harness-side volatile-field freezer for view
// content diffs (issue #232, decided semantics): the TUI embeds
// genuinely volatile strings — daemon uptime counters and HH:MM(:SS) wall
// clocks — so two structurally identical runs diverge on timing alone.
// normalizeView freezes exactly those shapes before diffing; the
// state-leak assertion in TestDeterministicRepeat stays byte-exact for
// everything else, and the pins below prove the normalizer cannot mask a
// real leak (content-only diffs survive).

package tuiflows

import (
	"regexp"
	"strings"
	"testing"
)

// volatilePatterns pairs each volatile view shape with its frozen
// replacement. Order matters: the uptime line is consumed whole first,
// then wall clocks freeze. Both patterns are ANSI-aware by construction:
// lipgloss interleaves color escapes inside rendered cells, so a
// `\S+`-style value match stops early — the uptime rule consumes to end
// of line instead, and the clock rule avoids \b (an escape's trailing
// 'm' and the next digit are both word chars, so no boundary exists).
var volatilePatterns = []struct {
	re      *regexp.Regexp
	repl    string
	freezer func(string) string // set when repl is a custom freeze
}{
	// Daemon uptime line: "uptime:" label + styled value + whatever
	// ANSI/padding follows on that line. The shape was the retired
	// sidebar's uptime row (since deleted; the session column has no
	// uptime line); the freeze stays as the normalizer's documented
	// contract pin and archives the former sidebar render.
	{re: regexp.MustCompile(`uptime:[^\n]*`), repl: "uptime: <volatile>"},
	// Wall clocks: 24h HH:MM with optional seconds (activity rows,
	// chat timestamps, agents-panel rows). A digit-free boundary on
	// each side plus the hour/minute range check keeps ordinary numeric
	// content from matching.
	{re: nil, repl: "<clock>", freezer: clockPattern{}.replaceAll},
	// Truncated sandbox project-path chip (shortProjectDir: "..." + last
	// 22 cells of the harness temp dir, <tmp>/meept-e2e-<digits>/project).
	// The temp dir's random digit suffix has a variable length, so the
	// left-cut window keeps a different prefix on each stack
	// ("...e2e-.../project" vs "...-e2e-.../project"); freeze the whole
	// chip so two runs compare equal.
	{re: regexp.MustCompile(`\.\.\.[-A-Za-z0-9_/]*/project`), repl: "...<sandbox>/project"},
	// Sandbox project path: harness.Start creates a random
	// e2e-<digits> temp dir per stack, and the rail-shell status bar
	// renders the resolved project path verbatim. Two runs therefore
	// embed two different random ids. Freeze the digits only, so a real
	// path change still shows (e2e-<volatile>/project).
	{re: regexp.MustCompile(`e2e-\d+`), repl: "e2e-<volatile>"},
	// Session / conversation UUIDs. The shell header renders the active
	// session's conversation id (often clipped mid-segment by the column
	// width), and harness.Start mints a fresh random id per stack. Freeze
	// the UUID shape (the trailing group may be partial when clipped).
	{re: regexp.MustCompile(`[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{1,12}`), repl: "<id>"},
}

// clockPattern is an ANSI-safe freezing rule for wall-clock stamps.
// A plain regex with ^-less lookarounds (Go RE2 has none) either
// double-matches the boundary chars or stops chaining after the first
// hit, so this scans explicitly: find the next HH:MM(:SS) run whose
// neighbors are digit-free, copy everything before it, emit the frozen
// token, and resume AFTER the match (boundaries are not re-consumed, so
// back-to-back stamps still freeze).
type clockPattern struct{}

func (clockPattern) replaceAll(s string) string {
	locs := clockRe.FindAllStringIndex(s, -1)
	var b strings.Builder
	prev := 0
	for _, loc := range locs {
		b.WriteString(s[prev:loc[0]])
		b.WriteString("<clock>")
		prev = loc[1]
	}
	b.WriteString(s[prev:])
	return b.String()
}

// clockRe matches 24h HH:MM with optional :SS, bounded by non-digits
// (or string edges). The alternation on each side is checked but NOT
// consumed — the scanner advances past the match itself only.
var clockRe = regexp.MustCompile(`(?:[^0-9]|^)((?:[01]?\d|2[0-3]):[0-5]\d(?::[0-5]\d)?)(?:[^0-9]|$)`)

// normalizeView freezes volatile fields (uptime counters, wall clocks)
// in a rendered TUI view so timing-only divergence never fails the
// deterministic-repeat diff. Everything else passes through untouched.
func normalizeView(view string) string {
	for _, p := range volatilePatterns {
		if p.freezer != nil {
			view = p.freezer(view)
			continue
		}
		view = p.re.ReplaceAllString(view, p.repl)
	}
	return view
}

// TestNormalizeViewUptimeOnlyDiffNormalizesEqual pins the decided
// semantics: two views differing ONLY in the uptime counter normalize
// equal (that divergence is timing, not leakage).
func TestNormalizeViewUptimeOnlyDiffNormalizesEqual(t *testing.T) {
	first := "daemon:   connected\nuptime:   01s\nagents:   10 active"
	second := "daemon:   connected\nuptime:   07s\nagents:   10 active"
	if normalizeView(first) != normalizeView(second) {
		t.Fatalf("views differing only in uptime must normalize equal:\n%q\n%q",
			normalizeView(first), normalizeView(second))
	}
	// Long-form FormatUptime values freeze too ("1m05s", "2d3h4m5s").
	long := "daemon:   connected\nuptime:   2d3h4m5s\nagents:   10 active"
	if normalizeView(long) != normalizeView(first) {
		t.Fatalf("long-form uptime value must freeze to the same shape:\n%q", normalizeView(long))
	}
}

// TestNormalizeViewWallClockOnlyDiffNormalizesEqual pins the wall-clock
// half of the freezer: HH:MM(:SS)-only divergence is timing.
func TestNormalizeViewWallClockOnlyDiffNormalizesEqual(t *testing.T) {
	first := "14:03:07 agent draft completed"
	second := "09:41 agent draft completed"
	if normalizeView(first) != normalizeView(second) {
		t.Fatalf("views differing only in wall clocks must normalize equal:\n%q\n%q",
			normalizeView(first), normalizeView(second))
	}
}

// TestNormalizeViewSessionIDOnlyDiffNormalizesEqual pins the session-id
// half of the freezer: two views differing ONLY in the session/conversation
// UUID (rendered in the shell header, possibly clipped mid-segment) are
// timing/identity-only divergence, not leakage.
func TestNormalizeViewSessionIDOnlyDiffNormalizesEqual(t *testing.T) {
	first := "t ✓144d606f-0272-4dde-baca-9  resumed session: repeat"
	second := "t ✓9bc452ad-668a-4228-92a1-e  resumed session: repeat"
	if normalizeView(first) != normalizeView(second) {
		t.Fatalf("views differing only in the session id must normalize equal:\n%q\n%q",
			normalizeView(first), normalizeView(second))
	}
}

// TestNormalizeViewCannotMaskRealLeaks is the anti-overreach pin: the
// normalizer removes ONLY the volatile substrings — any other content
// difference survives the freeze, so the deterministic-repeat assertion
// keeps its power to catch state leakage.
func TestNormalizeViewCannotMaskRealLeaks(t *testing.T) {
	leakFree := "repeat │ transcript line one\nuptime:   01s\nagents:   10 active"
	leaked := "repeat │ transcript line OTHER\nuptime:   01s\nagents:   10 active"
	if normalizeView(leakFree) == normalizeView(leaked) {
		t.Fatal("normalizer masked a real content diff — it must only freeze volatile substrings")
	}
	// The volatile freeze itself is not license: a diff hiding inside
	// the uptime VALUE shape still survives when the label is absent.
	if normalizeView("tokens: 42 used") == normalizeView("tokens: 43 used") {
		t.Fatal("non-volatile numeric content must not be frozen")
	}
}
