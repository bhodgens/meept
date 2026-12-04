package tui

import (
	"bufio"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// #220: every a.chat.Update(...) call site in app.go must either capture the
// returned tea.Cmd (schedule it, or return it) or explicitly discard it with
// a trailing `// cmd discarded: <reason>` comment. A bare
//
//	a.chat.Update(msg)
//
// statement silently swallows any cmd the ChatModel branch returns — exactly
// the bug class behind #197, where SessionMessagesLoadedMsg's async
// badge-hydration cmd was swallowed and restored transcripts rendered no mode
// badges. This pin re-reads app.go source on every test run so a future
// bare-discard regression fails CI instead of silently dropping commands.
//
// Allowed shapes (checked line-by-line on the statement line):
//  1. assignment / single-return:   `x := a.chat.Update(...)` or
//     `return a, a.chat.Update(...)`
//  2. if-scoped capture:            `if cmd := a.chat.Update(...); cmd != nil {`
//  3. explicit discard with reason: `a.chat.Update(...)` followed on the SAME
//     line by `// cmd discarded: <reason>`
//
// Anything else fails this test.
func TestAppGoChatUpdateDiscardsAreExplicit(t *testing.T) {
	src, err := os.ReadFile(filepath.Join("..", "tui", "app.go"))
	if err != nil {
		// The test lives in internal/tui, next to app.go; try the flat path
		// too in case the test layout moves.
		src, err = os.ReadFile(filepath.Join(".", "app.go"))
		if err != nil {
			t.Fatalf("read app.go: %v", err)
		}
	}

	type site struct {
		line int
		text string
	}
	var sites []site
	sc := bufio.NewScanner(strings.NewReader(string(src)))
	lineNo := 0
	for sc.Scan() {
		lineNo++
		line := sc.Text()
		trimmed := strings.TrimSpace(line)
		if !strings.Contains(trimmed, "a.chat.Update(") {
			continue
		}
		// Skip pure-comment mentions of a.chat.Update( (e.g. doc comments
		// describing the invariant); only actual call statements count.
		if strings.HasPrefix(trimmed, "//") {
			continue
		}
		sites = append(sites, site{line: lineNo, text: trimmed})
	}
	if err := sc.Err(); err != nil {
		t.Fatalf("scan app.go: %v", err)
	}
	if len(sites) == 0 {
		t.Fatal("no a.chat.Update call sites found in app.go — the pin went blind; fix its detector")
	}

	// Statement shapes that capture the returned cmd.
	capture := []*regexp.Regexp{
		// cmd := a.chat.Update(...)  /  return a, a.chat.Update(...)
		regexp.MustCompile(`(:?=|return\s.*)\s*a\.chat\.Update\(`),
		// if cmd := a.chat.Update(...); ... {
		regexp.MustCompile(`if\s+\w+\s*:=\s*a\.chat\.Update\(`),
	}
	const discardMarker = "// cmd discarded:"

	var violations []string
	for _, s := range sites {
		captured := false
		for _, re := range capture {
			if re.MatchString(s.text) {
				captured = true
				break
			}
		}
		if captured {
			continue
		}
		if strings.Contains(s.text, discardMarker) {
			// Explicit discard: marker must carry a non-empty reason.
			reason := s.text[strings.Index(s.text, discardMarker)+len(discardMarker):]
			if strings.TrimSpace(reason) == "" {
				violations = append(violations,
					"app.go:"+itoa(s.line)+": explicit discard marker present but reason is empty")
			}
			continue
		}
		violations = append(violations,
			"app.go:"+itoa(s.line)+": bare discard of a.chat.Update return — "+
				"capture and schedule the cmd, or append `// cmd discarded: <reason>`")
	}

	if len(violations) > 0 {
		t.Errorf("#220 pin: %d a.chat.Update call site(s) discard their return value:\n%s",
			len(violations), strings.Join(violations, "\n"))
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		b[i] = '-'
	}
	return string(b[i:])
}
