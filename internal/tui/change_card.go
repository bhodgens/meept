package tui

import (
	"fmt"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// Change cards (TUI-C3): the GUI-C4 anatomy rendered in terminal cells.
//
//	╭──────────────────────────────╮
//	│ file change                4m │
//	│ approve 2 changes in theme/? │
//	│ ▌ why: 2 files · +41/-0 · 4m │
//	│ rec: A · one directory        │
//	│  A  approve all        apply  │
//	│  B  approve one by one        │
//	╰──────────────────────────────╯
//
// Render order is the contract (master §GCONF "TUI change cards" / GUI-C4):
// kind tag and age, question, `why:` line, recommendation when the data
// supports one, then the option rows. Text wraps at the panel width; the
// question is never truncated.

const (
	// changeCardKind is the surface constant every pending-change card
	// carries as its kind tag (GUI-C4).
	changeCardKind = "file change"
	// changeCardsEmpty is the zero-count body: a sentence, not an empty box.
	changeCardsEmpty = "nothing pending."
	// changeCardMinWidth keeps a card legible when the panel is squeezed.
	changeCardMinWidth = 16
	// changeCardRuleWidth is the 2-cell left rule in front of the why line.
	changeCardRuleWidth = 2
	// changeCardRule is the rule glyph in front of the why line, drawn in
	// the border role.
	changeCardRule = "▌"
	// changeCardRecommendMarker marks the recommended option row.
	changeCardRecommendMarker = "apply"
	// changeCardArmedMarker marks the option the operator selected.
	changeCardArmedMarker = "▸"
)

// OnResolve is GUI-C4's `onResolve` widget callback: the one seam an option
// activation funnels through, so the surface that owns the data sees the
// choice exactly once.
type OnResolve func(optionKey string)

// ChangeOption is one option row: a single-cell key and its operator-facing
// label.
type ChangeOption struct {
	Key   string `json:"key"`
	Label string `json:"label"`
}

// ChangeCard is one pending decision. The exported fields mirror the GUI's
// ChangeCardModel field for field so one JSON payload feeds both clients.
type ChangeCard struct {
	ID                      string         `json:"id"`
	Question                string         `json:"question"`
	Why                     string         `json:"why"`
	Options                 []ChangeOption `json:"options"`
	RecommendationKey       string         `json:"recommendation_key,omitempty"`
	RecommendationRationale string         `json:"recommendation_rationale,omitempty"`
	AgeSecs                 int            `json:"age_secs"`

	// OnResolve fires exactly once per card, when an option row is
	// activated. Rendering never touches it.
	OnResolve OnResolve `json:"-"`

	// armed is the option key the operator selected but has not activated
	// yet; the row carries the armed marker while it is set.
	armed string
	// resolved latches the first activation so the seam cannot fire twice
	// (a double enter must not accept the same change twice).
	resolved bool
}

// Arm marks optionKey as the option the operator selected. Activation is a
// separate action, so a destructive option (approve all) always takes a
// deliberate second keystroke.
func (c *ChangeCard) Arm(optionKey string) {
	if c == nil {
		return
	}
	c.armed = optionKey
}

// Resolve activates one option row: it fires OnResolve exactly once and is a
// no-op on a card that already resolved. Rendering is side-effect free.
func (c *ChangeCard) Resolve(optionKey string) {
	if c == nil || c.resolved {
		return
	}
	c.resolved = true
	if c.OnResolve != nil {
		c.OnResolve(optionKey)
	}
}

// Resolved reports whether the card already fired its resolve seam.
func (c ChangeCard) Resolved() bool { return c.resolved }

// Render draws the card at width cells: a rounded box with one cell of
// padding, every line exactly width cells wide.
func (c ChangeCard) Render(width int) string {
	width = max(width, changeCardMinWidth)
	inner := width - 4 // two border cells and one padding cell each side

	theme := changeCardThemeNow()
	border := lipgloss.RoundedBorder()

	rows := make([]string, 0, 6)
	rows = append(rows, changeCardTagRow(theme, changeCardAgeLabel(c.AgeSecs), inner))

	for _, line := range wrapChangeCells(c.Question, inner) {
		rows = append(rows, theme.question.Render(line))
	}

	if c.Why != "" {
		for _, line := range wrapChangeCells("why: "+c.Why, inner-changeCardRuleWidth) {
			rows = append(rows, theme.rule.Render(changeCardRule)+" "+theme.why.Render(line))
		}
	}

	if rec := c.recommendationLine(); rec != "" {
		for _, line := range wrapChangeCells(rec, inner) {
			rows = append(rows, theme.recommendation.Render(line))
		}
	}

	for _, opt := range c.Options {
		rows = append(rows, changeCardOptionRow(theme, opt, c.armed, opt.Key == c.RecommendationKey, inner))
	}

	var b strings.Builder
	b.WriteString(theme.border.Render(border.TopLeft + strings.Repeat(border.Top, width-2) + border.TopRight))
	for _, row := range rows {
		b.WriteString("\n")
		b.WriteString(theme.border.Render(border.Left))
		b.WriteString(" ")
		b.WriteString(fitCells(row, inner))
		b.WriteString(" ")
		b.WriteString(theme.border.Render(border.Right))
	}
	b.WriteString("\n")
	b.WriteString(theme.border.Render(border.BottomLeft + strings.Repeat(border.Bottom, width-2) + border.BottomRight))
	return b.String()
}

// recommendationLine renders "rec: <key> · <rationale>", "" when the data
// carries no recommendation key (the line is absent, not empty).
func (c ChangeCard) recommendationLine() string {
	if c.RecommendationKey == "" {
		return ""
	}
	line := "rec: " + c.RecommendationKey
	if c.RecommendationRationale != "" {
		line += " · " + c.RecommendationRationale
	}
	return line
}

// changeCardTagRow renders the kind tag on the left and the age flush right.
func changeCardTagRow(theme changeCardTheme, age string, inner int) string {
	tagW, ageW := ansi.StringWidth(changeCardKind), ansi.StringWidth(age)
	gap := inner - tagW - ageW
	if gap < 1 {
		// Too narrow for both ends: keep the tag, which names the surface.
		return theme.tag.Render(changeCardKind)
	}
	return theme.tag.Render(changeCardKind) + strings.Repeat(" ", gap) + theme.tag.Render(age)
}

// changeCardOptionRow renders one option row: key chip, label, and the
// recommended marker flush right when this row is the recommendation.
func changeCardOptionRow(theme changeCardTheme, opt ChangeOption, armed string, recommended bool, inner int) string {
	marker := " "
	style := theme.label
	if armed == opt.Key {
		marker = changeCardArmedMarker
		style = theme.armedLabel
	}
	plain := marker + opt.Key + "  " + opt.Label
	tail := ""
	if recommended {
		tail = changeCardRecommendMarker
	}
	gap := inner - ansi.StringWidth(plain) - ansi.StringWidth(tail)
	if gap < 1 {
		return theme.key.Render(marker+opt.Key) + "  " + style.Render(opt.Label)
	}
	return theme.key.Render(marker+opt.Key) + "  " + style.Render(opt.Label) +
		strings.Repeat(" ", gap) + theme.marker.Render(tail)
}

// changeCardTheme is the card's role set, built from the live palette vars on
// every render so a palette swap repaints cards without a restart. No literal
// hex, no `info` role.
type changeCardTheme struct {
	border         lipgloss.Style
	tag            lipgloss.Style
	question       lipgloss.Style
	why            lipgloss.Style
	rule           lipgloss.Style
	recommendation lipgloss.Style
	key            lipgloss.Style
	label          lipgloss.Style
	armedLabel     lipgloss.Style
	marker         lipgloss.Style
}

func changeCardThemeNow() changeCardTheme {
	surface := Current().Surface
	return changeCardTheme{
		border:         lipgloss.NewStyle().Foreground(ColorBorder).Background(surface),
		tag:            lipgloss.NewStyle().Foreground(ColorMuted).Background(surface),
		question:       lipgloss.NewStyle().Foreground(ColorForeground).Background(surface),
		why:            lipgloss.NewStyle().Foreground(ColorMuted).Background(surface),
		rule:           lipgloss.NewStyle().Foreground(ColorBorder).Background(surface),
		recommendation: lipgloss.NewStyle().Foreground(ColorSecondary).Background(surface),
		key:            lipgloss.NewStyle().Foreground(ColorPrimary).Background(surface).Bold(true),
		label:          lipgloss.NewStyle().Foreground(ColorForeground).Background(surface),
		armedLabel:     lipgloss.NewStyle().Foreground(ColorPrimary).Background(surface),
		marker:         lipgloss.NewStyle().Foreground(ColorPrimary).Background(surface),
	}
}

// changeCardAgeLabel renders an age in seconds the way the card tag row
// shows it: 42s, 4m, 3h, 2d.
func changeCardAgeLabel(secs int) string {
	secs = max(secs, 0)
	switch {
	case secs < 60:
		return fmt.Sprintf("%ds", secs)
	case secs < 3600:
		return fmt.Sprintf("%dm", secs/60)
	case secs < 86400:
		return fmt.Sprintf("%dh", secs/3600)
	default:
		return fmt.Sprintf("%dd", secs/86400)
	}
}

// renderChangeCards is the panel's changes body: one bordered card per entry
// joined by one blank line, or the literal empty state when nothing is
// pending (never an empty box).
func renderChangeCards(cards []ChangeCard, width int) string {
	if len(cards) == 0 {
		return changeCardsEmpty
	}
	blocks := make([]string, 0, len(cards))
	for _, card := range cards {
		blocks = append(blocks, card.Render(width))
	}
	return strings.Join(blocks, "\n\n")
}

// wrapChangeCells word-wraps text to width cells and returns the lines. A
// single word wider than the line is broken by cells rather than truncated,
// so no content is lost at a narrow width.
func wrapChangeCells(text string, width int) []string {
	if width <= 0 {
		return []string{text}
	}
	var lines []string
	line := ""
	flush := func() {
		lines = append(lines, line)
		line = ""
	}
	for _, word := range strings.Fields(text) {
		if line != "" && ansi.StringWidth(line)+1+ansi.StringWidth(word) <= width {
			line += " " + word
			continue
		}
		if line != "" {
			flush()
		}
		for ansi.StringWidth(word) > width {
			head, tail := splitChangeCells(word, width)
			lines = append(lines, head)
			word = tail
		}
		line = word
	}
	if line != "" {
		flush()
	}
	if len(lines) == 0 {
		return []string{""}
	}
	return lines
}

// splitChangeCells cuts s after width cells and returns both halves.
func splitChangeCells(s string, width int) (string, string) {
	if width <= 0 {
		return "", s
	}
	var b strings.Builder
	used := 0
	for _, r := range s {
		w := ansi.StringWidth(string(r))
		if used+w > width {
			return b.String(), strings.TrimPrefix(s, b.String())
		}
		b.WriteRune(r)
		used += w
	}
	return b.String(), ""
}
