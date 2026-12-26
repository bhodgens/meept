package session

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/bhodgens/meept/pkg/models"
)

// autoProjectStubResolver records CreateOrResolveProject calls and returns
// canned bindings — the auto-mint path's resolver seam. Embeds the
// existing stubProjectResolver for GetProject.
type autoProjectStubResolver struct {
	stubProjectResolver
	createPath  string
	createCalls int
	createErr   error
}

func (s *autoProjectStubResolver) CreateOrResolveProject(_ context.Context, path string) (*ProjectBinding, error) {
	s.createCalls++
	s.createPath = path
	if s.createErr != nil {
		return nil, s.createErr
	}
	if s.get != nil {
		return s.get, nil
	}
	return &ProjectBinding{ID: filepath.Base(path), Path: path}, nil
}

// MintProject implements AutoProjectMinter for the stub (the real mint
// capability is optional on the resolver interface).
func (s *autoProjectStubResolver) MintProject(_ context.Context, path string) (*ProjectBinding, error) {
	return s.CreateOrResolveProject(context.Background(), path)
}

// TestDeriveAutoProjectSlug is table-driven over the proposal §2.2 rules:
// lowercase, non-alphanumerics to hyphens, trim, cap 24, min 4 (else
// timestamp fallback).
func TestDeriveAutoProjectSlug(t *testing.T) {
	now := time.Date(2026, 12, 26, 15, 4, 5, 0, time.UTC)
	ts := "20261226-150405"
	tests := []struct {
		name  string
		topic string
		want  string
	}{
		{"simple topic", "Fix the login flow", "fix-the-login-flow"},
		{"fold punctuation", "Fix: the (login) flow!!!", "fix-the-login-flow"},
		{"lowercases", "RESUME-TAILORING", "resume-tailoring"},
		{"caps at 24", "this is a very long session topic indeed", "this-is-a-very-long-sess"},
		{"cap boundary", "aaa bbbb cccc dddd eeee", "aaa-bbbb-cccc-dddd-eeee"},
		{"min falls back: short", "ok", ts},
		{"min falls back: emoji only", "🚀🚀", ts},
		{"empty falls back", "", ts},
		{"trailing hyphens trimmed", "-- hello world --", "hello-world"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := DeriveAutoProjectSlug(tt.topic, now)
			if got != tt.want {
				t.Errorf("DeriveAutoProjectSlug(%q) = %q, want %q", tt.topic, got, tt.want)
			}
			// Deterministic for a fixed clock.
			if again := DeriveAutoProjectSlug(tt.topic, now); again != got {
				t.Errorf("non-deterministic: %q vs %q", got, again)
			}
		})
	}
}

// TestDeriveAutoProjectSlug_FileSystemSafe pins the filesystem-safety
// invariant across a hostile corpus.
func TestDeriveAutoProjectSlug_FileSystemSafe(t *testing.T) {
	now := time.Now()
	hostile := []string{
		"../../etc/passwd", "a/b\\c", "  spaces  everywhere  ",
		"UPPER lower MiXeD", "trailing...", "!!!", "ссылка ссылка",
	}
	safe := regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$|^20\d{6}-\d{6}$`)
	for _, topic := range hostile {
		got := DeriveAutoProjectSlug(topic, now)
		if !safe.MatchString(got) {
			t.Errorf("DeriveAutoProjectSlug(%q) = %q: not filesystem-safe", topic, got)
		}
		if strings.Contains(got, "..") {
			t.Errorf("DeriveAutoProjectSlug(%q) = %q: contains traversal dots", topic, got)
		}
	}
}

// TestSessionCreate_AutoProject_Table is the create-path table:
//
//	off-mode (default) leaves UNBOUND (legacy posture byte-identical)
//	on-mode without a resolver leaves UNBOUND
//	on-mode mints under the root with a deterministic slug
//	on-mode same-topic creates: distinct shortid suffixes, both under the root
//	on-mode resolver failure degrades to UNBOUND, never fails the create
func TestSessionCreate_AutoProject_Table(t *testing.T) {
	t.Run("off-mode leaves unbound", func(t *testing.T) {
		store := NewMemoryStore(slog.Default())
		resolver := &autoProjectStubResolver{}
		handler := NewHandler(store, nil, slog.Default())
		handler.SetProjectResolver(resolver)
		handler.SetAutoProject("off", t.TempDir(), nil) // feature off

		params, _ := json.Marshal(map[string]any{"name": "sess"})
		result, err := handler.handleCreate(&models.BusMessage{Payload: params})
		if err != nil {
			t.Fatalf("handleCreate: %v", err)
		}
		sess := result.(*Session)
		if sess.ProjectID != "" || sess.ProjectPath != "" {
			t.Errorf("off-mode bound session: id=%q path=%q, want unbound", sess.ProjectID, sess.ProjectPath)
		}
		if resolver.createCalls != 0 {
			t.Errorf("off-mode resolver called %d times, want 0", resolver.createCalls)
		}
	})

	t.Run("on-mode unwired resolver leaves unbound", func(t *testing.T) {
		store := NewMemoryStore(slog.Default())
		handler := NewHandler(store, nil, slog.Default())
		handler.SetAutoProject("on", t.TempDir(), nil) // no resolver

		params, _ := json.Marshal(map[string]any{"name": "sess"})
		result, err := handler.handleCreate(&models.BusMessage{Payload: params})
		if err != nil {
			t.Fatalf("handleCreate: %v", err)
		}
		sess := result.(*Session)
		if sess.ProjectID != "" {
			t.Errorf("resolver-less on-mode bound session to %q, want unbound", sess.ProjectID)
		}
	})

	t.Run("on-mode mints under root with deterministic slug", func(t *testing.T) {
		store := NewMemoryStore(slog.Default())
		root := t.TempDir()
		resolver := &autoProjectStubResolver{}
		handler := NewHandler(store, nil, slog.Default())
		handler.SetProjectResolver(resolver)
		handler.SetAutoProject("on", root, nil)

		params, _ := json.Marshal(map[string]any{"name": "sess", "description": "Fix the login flow"})
		result, err := handler.handleCreate(&models.BusMessage{Payload: params})
		if err != nil {
			t.Fatalf("handleCreate: %v", err)
		}
		sess := result.(*Session)
		if sess.ProjectID == "" || sess.ProjectPath == "" {
			t.Fatalf("on-mode left session unbound: id=%q path=%q", sess.ProjectID, sess.ProjectPath)
		}
		if resolver.createCalls != 1 {
			t.Fatalf("resolver createCalls = %d, want 1", resolver.createCalls)
		}
		if !strings.HasPrefix(resolver.createPath, root+string(filepath.Separator)) {
			t.Errorf("mint path %q not under root %q", resolver.createPath, root)
		}
		base := filepath.Base(resolver.createPath)
		// Deterministic slug segment + shortid suffix: <slug>-<8hex>.
		if !strings.HasPrefix(base, "fix-the-login-flow-") {
			t.Errorf("mint dir %q: slug segment wrong, want prefix fix-the-login-flow-", base)
		}
		suffix := strings.TrimPrefix(base, "fix-the-login-flow-")
		if len(suffix) != 8 {
			t.Errorf("mint dir %q: shortid suffix %q, want 8 hex chars", base, suffix)
		}
		// Binding rode the normal SetProject path.
		got := store.Get(sess.ID)
		if got == nil || got.ProjectID != sess.ProjectID || got.ProjectPath != sess.ProjectPath {
			t.Errorf("store binding not persisted: %+v", got)
		}
	})

	t.Run("same-topic creates mint distinct dirs", func(t *testing.T) {
		store := NewMemoryStore(slog.Default())
		root := t.TempDir()
		resolver := &autoProjectStubResolver{}
		handler := NewHandler(store, nil, slog.Default())
		handler.SetProjectResolver(resolver)
		handler.SetAutoProject("on", root, nil)

		seen := map[string]bool{}
		for i := 0; i < 2; i++ {
			params, _ := json.Marshal(map[string]any{"name": "sess", "description": "Same topic every time"})
			if _, err := handler.handleCreate(&models.BusMessage{Payload: params}); err != nil {
				t.Fatalf("create %d: %v", i, err)
			}
			base := filepath.Base(resolver.createPath)
			if seen[base] {
				t.Fatalf("collision: minted %q twice", base)
			}
			seen[base] = true
			// Same deterministic slug prefix on both.
			if !strings.HasPrefix(base, "same-topic-every-time-") {
				t.Errorf("mint dir %q: unexpected slug prefix", base)
			}
		}
	})

	t.Run("resolver failure degrades to unbound", func(t *testing.T) {
		store := NewMemoryStore(slog.Default())
		resolver := &autoProjectStubResolver{createErr: errors.New("git init boom")}
		handler := NewHandler(store, nil, slog.Default())
		handler.SetProjectResolver(resolver)
		handler.SetAutoProject("on", t.TempDir(), nil)

		params, _ := json.Marshal(map[string]any{"name": "sess", "description": "Some topic"})
		result, err := handler.handleCreate(&models.BusMessage{Payload: params})
		if err != nil {
			t.Fatalf("mint failure must not fail the create, got: %v", err)
		}
		sess := result.(*Session)
		if sess.ProjectID != "" {
			t.Errorf("failed mint bound session to %q, want unbound", sess.ProjectID)
		}
	})
}

// TestSessionCreate_AutoProject_CWDBeatsMint pins the precedence: an
// explicit detection CWD still wins — the mint only fires on the truly
// UNBOUND branch (proposal §2.3: the UNBOUND path only).
func TestSessionCreate_AutoProject_CWDBeatsMint(t *testing.T) {
	store := NewMemoryStore(slog.Default())
	resolver := &autoProjectStubResolver{}
	handler := NewHandler(store, nil, slog.Default())
	handler.SetProjectResolver(resolver)
	handler.SetAutoProject("on", t.TempDir(), nil)

	params, _ := json.Marshal(map[string]any{
		"name":              "sess",
		"detection_context": map[string]string{"cwd": "/repos/resolved"},
	})
	if _, err := handler.handleCreate(&models.BusMessage{Payload: params}); err != nil {
		t.Fatalf("handleCreate: %v", err)
	}
	// The CWD path went through CreateOrResolveProject once (with the CWD,
	// not a mint dir) — the mint branch never fired.
	if resolver.createCalls != 1 || resolver.createPath != "/repos/resolved" {
		t.Errorf("CWD binding bypassed: calls=%d path=%q", resolver.createCalls, resolver.createPath)
	}
}

// TestMatchRelevantProject_Table covers the conservative relevance rule:
// exact name token wins; path substring wins; partial tokens never match;
// empty topic never matches.
func TestMatchRelevantProject_Table(t *testing.T) {
	candidates := []*AutoProjectCandidate{
		{ID: "p1", Name: "meept", LocalPath: "/Users/x/git/meept"},
		{ID: "p2", Name: "zeta-object", LocalPath: "/Users/x/git/mini-s3/zeta-object"},
	}
	tests := []struct {
		name  string
		topic string
		want  string // candidate id, "" = no match
	}{
		{"name token", "fix the meept login flow", "p1"},
		{"name token exact", "meept", "p1"},
		{"partial token never matches", "sweet nothing", ""},
		{"prefix token never matches", "meeptify the build", ""},
		{"path substring", "work on /Users/x/git/meept please", "p1"},
		{"path case-insensitive", "work on /users/x/git/meept please", "p1"},
		{"hyphenated name token", "debug zeta-object startup", "p2"},
		{"no reference", "write a poem about cats", ""},
		{"empty topic", "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := MatchRelevantProject(tt.topic, candidates)
			gotID := ""
			if got != nil {
				gotID = got.ID
			}
			if gotID != tt.want {
				t.Errorf("MatchRelevantProject(%q) = %q, want %q", tt.topic, gotID, tt.want)
			}
		})
	}
}

// TestSessionCreate_AutoProject_RelevanceMatchWinsOverMint: when the topic
// references an existing project, the create path binds to THAT project
// (via CreateOrResolveProject on its path) instead of minting a new dir.
func TestSessionCreate_AutoProject_RelevanceMatchWinsOverMint(t *testing.T) {
	store := NewMemoryStore(slog.Default())
	root := t.TempDir()
	resolver := &autoProjectStubResolver{get: &ProjectBinding{ID: "existing-1", Path: "/Users/x/git/meept"}}
	handler := NewHandler(store, nil, slog.Default())
	handler.SetProjectResolver(resolver)
	handler.SetAutoProject("on", root, func(context.Context) ([]*AutoProjectCandidate, error) {
		return []*AutoProjectCandidate{
			{ID: "existing-1", Name: "meept", LocalPath: "/Users/x/git/meept"},
		}, nil
	})

	params, _ := json.Marshal(map[string]any{"name": "sess", "description": "Fix the meept login flow"})
	result, err := handler.handleCreate(&models.BusMessage{Payload: params})
	if err != nil {
		t.Fatalf("handleCreate: %v", err)
	}
	sess := result.(*Session)
	if sess.ProjectID != "existing-1" {
		t.Errorf("bound %q, want existing-1 (relevance match, not mint)", sess.ProjectID)
	}
	if sess.ProjectPath != "/Users/x/git/meept" {
		t.Errorf("bound path %q, want the matched project's path", sess.ProjectPath)
	}
	// CreateOrResolveProject was called with the MATCHED path, not a mint dir.
	if resolver.createCalls != 1 || resolver.createPath != "/Users/x/git/meept" {
		t.Errorf("resolve calls=%d path=%q, want 1 call with the matched path", resolver.createCalls, resolver.createPath)
	}
}
