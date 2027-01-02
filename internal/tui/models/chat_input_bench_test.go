package models

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

// BenchmarkChatInputBackspace pins the TUI composer per-key cost for issue
// #595 (owner acceptance): one backspace Update at drafts of 100 / 1000 /
// 4000 chars on one line and for a wrapped 120-line draft (132x43 shell).
//
// Budget: < 0.3 ms per backspace at 4000 chars after the pinned bubbles/v2
// textarea wrap patch (third_party/bubbles-v2, go.mod replace; upstream PR
// charmbracelet/bubbles#1184).
//
// Run: go test ./internal/tui/models -run '^$' -bench BenchmarkChatInputBackspace -benchtime=500x
func BenchmarkChatInputBackspace(b *testing.B) {
	cases := []struct {
		name string
		text string
	}{
		{"100chars", strings.Repeat("a", 100)},
		{"1000chars", strings.Repeat("a", 1000)},
		{"4000chars", strings.Repeat("a", 4000)},
		{"wrapped120lines", strings.Repeat("word ", 24) + strings.Repeat("\nline", 119)},
	}
	for _, tc := range cases {
		b.Run(tc.name, func(b *testing.B) {
			m := newTestChatModel()
			m.SetSize(132, 43)
			m.Init()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				b.StopTimer()
				m.SetInputValue(tc.text)
				b.StartTimer()
				m.Update(tea.KeyPressMsg{Code: tea.KeyBackspace})
			}
		})
	}
}
