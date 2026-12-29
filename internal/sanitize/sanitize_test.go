package sanitize

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"unicode/utf8"
)

// TestErrMessageStripsPaths pins the core behavior of the shared sanitizer:
// absolute paths, Go import paths, and file.go:NN prefixes are scrubbed while
// sentinel text survives. These are the exact behaviors both internal/comm/http
// and internal/employee relied on when each carried its own regex copies.
func TestErrMessageStripsPaths(t *testing.T) {
	cases := []struct {
		name        string
		input       string
		mustNotHave []string
		mustHave    []string
	}{
		{
			name:        "unix abs path",
			input:       "open /Users/foo/go/src/github.com/bhodgens/meept/secret.go: permission denied",
			mustNotHave: []string{"/Users/foo", "github.com/bhodgens"},
			mustHave:    []string{"permission denied"},
		},
		{
			name:        "windows drive path",
			input:       `read C:\Users\x\app\file.txt failed`,
			mustNotHave: []string{`C:\Users`},
			mustHave:    []string{"failed"},
		},
		{
			name:        "bare import path",
			input:       "dial lookup for gitlab.com/internal-team/tool failed",
			mustNotHave: []string{"gitlab.com/internal-team"},
			mustHave:    []string{"failed"},
		},
		{
			name:        "file line prefix",
			input:       "worker.go:42:43: job queue drained",
			mustNotHave: []string{"worker.go:42"},
			mustHave:    []string{"job queue drained"},
		},
		{
			name:        "sentinel passes through",
			input:       "job not found: abc123",
			mustNotHave: nil,
			mustHave:    []string{"job not found: abc123"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := ErrMessage(tc.input)
			for _, bad := range tc.mustNotHave {
				if strings.Contains(got, bad) {
					t.Errorf("sanitized %q still contains forbidden %q; got %q", tc.input, bad, got)
				}
			}
			for _, good := range tc.mustHave {
				if !strings.Contains(got, good) {
					t.Errorf("sanitized %q lost required %q; got %q", tc.input, good, got)
				}
			}
		})
	}
}

// TestErrMessageTruncates pins the 1024-byte cap shared by every consumer.
func TestErrMessageTruncates(t *testing.T) {
	long := strings.Repeat("x", 2000)
	got := ErrMessage(long)
	if len(got) != MaxMessageLen+len("...(truncated)") {
		t.Errorf("truncated length = %d, want %d", len(got), MaxMessageLen+len("...(truncated)"))
	}
	if !strings.HasSuffix(got, "...(truncated)") {
		t.Errorf("truncated output missing suffix marker: %q", got[len(got)-32:])
	}
}

// TestErrMessageTruncatesOnRuneBoundary pins A9 (bughunt 2026-12-27): the old
// implementation sliced bytes, so a multi-byte rune straddling MaxMessageLen
// was cut in half and the JSON encoder rendered the broken tail as U+FFFD.
// The cap must stay a byte cap (MaxMessageLen) but land on a rune boundary.
func TestErrMessageTruncatesOnRuneBoundary(t *testing.T) {
	// 1020 ASCII bytes then 3-byte runes: MaxMessageLen (1024) falls INSIDE
	// the second "€" (bytes 1023..1025), the exact straddle the byte slice
	// used to split. The first "€" (bytes 1020..1022) fits and must survive.
	msg := strings.Repeat("a", 1020) + strings.Repeat("€", 10)
	got := ErrMessage(msg)

	if !utf8.ValidString(got) {
		t.Fatalf("sanitized message is not valid UTF-8: %q", got)
	}
	if strings.ContainsRune(got, utf8.RuneError) {
		t.Errorf("sanitized message carries U+FFFD (split rune): %q", got)
	}
	if n := strings.Count(got, "€"); n != 1 {
		t.Errorf("kept %d intact runes before the cut, want 1: %q", n, got)
	}
	if !strings.HasSuffix(got, "...(truncated)") {
		t.Errorf("missing truncation marker: %q", got[len(got)-32:])
	}
	if len(got) > MaxMessageLen+len("...(truncated)") {
		t.Errorf("byte cap exceeded: %d > %d", len(got), MaxMessageLen+len("...(truncated)"))
	}

	// The wire shape that made this visible: an error body encoded to JSON
	// must not smuggle the replacement character to the client.
	encoded, err := json.Marshal(map[string]string{"error": got})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if strings.Contains(string(encoded), `\ufffd`) {
		t.Errorf("JSON error body contains \\ufffd: %s", encoded)
	}
}

// TestErrMessageIdempotent pins that re-sanitizing a sanitized message is a
// no-op -- important because the same message can pass through the http
// sanitizer and the employee sanitizer on one error path.
func TestErrMessageIdempotent(t *testing.T) {
	inputs := []string{
		"open /var/lib/meept/store.db: no such file",
		"handler.go:7: github.com/bhodgens/meept/internal/x failed",
		"plain sentinel error",
		strings.Repeat("q", 1500),
	}
	for _, in := range inputs {
		once := ErrMessage(in)
		twice := ErrMessage(once)
		if once != twice {
			t.Errorf("not idempotent for %q: once=%q twice=%q", in, once, twice)
		}
	}
}

// TestConsumersUseSharedPackage is the issue-#20 regression pin: the bug being
// fixed was internal/employee/api_sanitize.go carrying byte-identical copies of
// internal/comm/http/server.go's regexes to dodge an import cycle. This test
// asserts the copies are gone -- neither consumer file may contain any of the
// three pattern literals, and both must import this package. Reverting the
// extraction (restoring local MustCompile copies) fails this test.
//
// Issue #321: internal/comm/web/server.go had grown a third byte-identical
// copy; it is covered here the same way so a re-duplication fails the pin.
func TestConsumersUseSharedPackage(t *testing.T) {
	consumers := []string{
		"../comm/http/server.go",
		"../comm/web/server.go",
		"../employee/api_sanitize.go",
	}
	patterns := []string{
		AbsPathRe.String(),
		GoImportPathRe.String(),
		FileLineRe.String(),
	}
	for _, file := range consumers {
		src, err := os.ReadFile(file)
		if err != nil {
			t.Errorf("read %s: %v", file, err)
			continue
		}
		body := string(src)
		for _, pat := range patterns {
			if strings.Contains(body, pat) {
				t.Errorf("%s still embeds a local copy of the shared pattern %q -- issue #20 duplication is back", file, pat)
			}
		}
		if !strings.Contains(body, "github.com/bhodgens/meept/internal/sanitize") {
			t.Errorf("%s does not import the shared internal/sanitize package", file)
		}
	}
}
