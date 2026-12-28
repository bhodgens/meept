package agent

import (
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"
)

// DM-11 (UAC 2026-12-27): summarizeArgs must never split a multi-byte rune.
// The old s[:200] byte slice produced invalid UTF-8 for non-ASCII args, which
// JSON-encoded into U+FFFD in the persisted step ledger args_summary.
func TestSummarizeArgs_RuneSafe(t *testing.T) {
	t.Run("short args unchanged", func(t *testing.T) {
		args := map[string]any{"path": "/tmp/a.txt"}
		got := summarizeArgs(args)
		want, err := json.Marshal(args)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		if got != string(want) {
			t.Errorf("summarizeArgs = %q, want %q", got, string(want))
		}
	})

	t.Run("ascii args keep the byte-length semantics", func(t *testing.T) {
		args := map[string]any{"path": strings.Repeat("a", 400)}
		full, err := json.Marshal(args)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		got := summarizeArgs(args)
		want := string(full)[:200] + "..."
		if got != want {
			t.Errorf("summarizeArgs(ascii) = %q, want %q", got, want)
		}
		if len(got) != 203 {
			t.Errorf("summarizeArgs(ascii) length = %d, want 203", len(got))
		}
	})

	t.Run("non-ascii args are valid utf-8 and bounded", func(t *testing.T) {
		// 3-byte runes across the 200-byte boundary (a byte slice would split
		// one of them). Also an emoji (4-byte) variant.
		for _, tc := range []struct {
			name string
			fill string
		}{
			{"cjk", "\u65e5\u672c\u8a9e\u306e\u30b3\u30de\u30f3\u30c9\u30e9\u30a4\u30f3\u5f15\u6570"},
			{"emoji", "\U0001f680\U0001f527"},
			{"accented", "\u00e9\u00e0\u00fc\u00f1"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				args := map[string]any{"cmd": strings.Repeat(tc.fill, 40)}
				got := summarizeArgs(args)
				if !utf8.ValidString(got) {
					t.Fatalf("summarizeArgs produced invalid UTF-8: %q", got)
				}
				if strings.ContainsRune(got, utf8.RuneError) {
					t.Errorf("summarizeArgs contains U+FFFD: %q", got)
				}
				if !strings.HasSuffix(got, "...") {
					t.Errorf("summarizeArgs = %q, want trailing ellipsis", got)
				}
				body := strings.TrimSuffix(got, "...")
				if len(body) > 200 {
					t.Errorf("summarizeArgs body = %d bytes, want <= 200", len(body))
				}
				// The truncated body must be a prefix of the full JSON.
				full, err := json.Marshal(args)
				if err != nil {
					t.Fatalf("marshal: %v", err)
				}
				if !strings.HasPrefix(string(full), body) {
					t.Errorf("truncated body is not a prefix of the serialized args")
				}
			})
		}
	})
}
