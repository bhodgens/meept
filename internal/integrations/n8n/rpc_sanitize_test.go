package n8n

// rpc_sanitize_test.go — A6 (bughunt 2026-12-27): sanitizeURLErr must
// actually strip URL userinfo. The pre-fix guard required the userinfo to
// contain no ':' (so the real user:pass@ case was skipped entirely) and,
// when it did fire, rebuilt the text AT the '@', leaving the '@' and
// double-prefixing "request failed: ".

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

// TestSanitizeURLErrStripsUserinfo pins user:pass@host, token@host, and
// the no-userinfo case, plus the negative that an '@' outside the
// authority is not treated as credentials.
func TestSanitizeURLErrStripsUserinfo(t *testing.T) {
	cases := []struct {
		name    string
		msg     string
		want    string
		leaks   []string
		keepAll bool
	}{
		{
			name:  "user:pass@host",
			msg:   `Post "http://ops:s3cret-pw@n8n.local:5678/mcp-server/http": dial tcp 10.0.0.9:5678: connect: connection refused`,
			want:  `Post "http://n8n.local:5678/mcp-server/http": dial tcp 10.0.0.9:5678: connect: connection refused`,
			leaks: []string{"ops", "s3cret-pw"},
		},
		{
			name:  "token@host",
			msg:   `Post "https://npm_tok_abc123@n8n.example.com/mcp-server/http": EOF`,
			want:  `Post "https://n8n.example.com/mcp-server/http": EOF`,
			leaks: []string{"npm_tok_abc123"},
		},
		{
			name:    "no userinfo unchanged",
			msg:     `Post "http://n8n.local:5678/mcp-server/http": i/o timeout`,
			want:    `Post "http://n8n.local:5678/mcp-server/http": i/o timeout`,
			keepAll: true,
		},
		{
			name:    "at in path is not userinfo",
			msg:     `Post "http://n8n.local/hooks/a@b/run": EOF`,
			want:    `Post "http://n8n.local/hooks/a@b/run": EOF`,
			keepAll: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := sanitizeURLErr(errors.New(tc.msg))
			if got != tc.want {
				t.Fatalf("sanitizeURLErr =\n  %q\nwant\n  %q", got, tc.want)
			}
			for _, leak := range tc.leaks {
				if strings.Contains(got, leak) {
					t.Errorf("userinfo fragment %q survived redaction: %q", leak, got)
				}
			}
			if strings.HasPrefix(got, "request failed: ") {
				t.Errorf("sanitizeURLErr must not add the caller's prefix: %q", got)
			}
			if !tc.keepAll && !strings.Contains(got, "//") {
				t.Errorf("redacted text lost the scheme separator: %q", got)
			}
		})
	}
}

// TestTransportErrorDropsUserinfoAndKeepsOnePrefix is the end-to-end pin:
// a client pointed at a BaseURL carrying userinfo reports a TRANSPORT
// failure whose message names the host, never the credentials, and
// carries exactly one "request failed: " prefix.
func TestTransportErrorDropsUserinfoAndKeepsOnePrefix(t *testing.T) {
	// Port 1 on loopback refuses immediately.
	c := NewClient(Config{BaseURL: "http://ops:s3cret-pw@127.0.0.1:1", APIToken: "tok", Timeout: 2 * time.Second})
	defer c.Close()
	_, err := c.SearchWorkflows(context.Background(), SearchQuery{})
	if err == nil {
		t.Fatal("SearchWorkflows against a dead endpoint returned nil error")
	}
	msg := err.Error()
	if strings.Contains(msg, "s3cret-pw") || strings.Contains(msg, "ops:") {
		t.Fatalf("credentials leaked into the transport error: %q", msg)
	}
	if n := strings.Count(msg, "request failed: "); n != 1 {
		t.Fatalf("request failed prefix appears %d times, want 1: %q", n, msg)
	}
	if !strings.Contains(msg, "127.0.0.1:1") {
		t.Fatalf("redaction dropped the host too: %q", msg)
	}
}
