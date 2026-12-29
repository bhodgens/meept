package daemon

// Tests for S-04 (UAC #510): the installation dev key is NOT a kanban sidecar
// credential. Earlier builds seeded it into the shared token store; boot now
// revokes any legacy grant while preserving other tokens. The KEY VALUE is
// never printed — only its presence as a token-store key.

import (
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/kanbansvc"
	"github.com/bhodgens/meept/pkg/constants"
)

// TestKanbanDevKeyLegacyGrantRevoked pins the upgrade migration: a tokens.json
// pre-seeded with the dev key (from an older build) loses that grant on boot
// while every other token survives; a second run is an idempotent no-op.
func TestKanbanDevKeyLegacyGrantRevoked(t *testing.T) {
	home := t.TempDir()
	t.Setenv(config.EnvMeeptHome, home)

	// A known dev_key fixture at the documented location. DevAPIKey() is
	// process-cached (sync.Once), so read the key through it — the revoke
	// uses the same cached value, keeping the assertion coherent even if an
	// earlier test primed the cache under a different home.
	keyPath := filepath.Join(home, "dev_key")
	if err := os.WriteFile(keyPath, []byte("kanban-devkey-fixture-32-bytes-long-0001"), 0o600); err != nil { //nolint:gosec // test fixture, owner-only
		t.Fatalf("write dev_key fixture: %v", err)
	}
	key := constants.DevAPIKey()
	if key == "" {
		t.Fatal("DevAPIKey() returned empty")
	}

	// Simulate an older install: dev key granted all three board grants
	// plus a legitimate paired browser token.
	store, err := kanbansvc.NewTokenStore("")
	if err != nil {
		t.Fatalf("open token store: %v", err)
	}
	if err := store.Grant(key, kanbansvc.GrantRead, kanbansvc.GrantMutate, kanbansvc.GrantTakeover); err != nil {
		t.Fatalf("seed legacy dev-key grant: %v", err)
	}
	if err := store.Grant("paired-browser-token", kanbansvc.GrantRead, kanbansvc.GrantMutate); err != nil {
		t.Fatalf("seed paired token: %v", err)
	}

	if err := revokeKanbanDevKeyToken(slog.New(slog.DiscardHandler)); err != nil {
		t.Fatalf("revokeKanbanDevKeyToken: %v", err)
	}

	// The shared store (same default path the sidecar loads) no longer
	// knows the dev key.
	reloaded, err := kanbansvc.NewTokenStore("")
	if err != nil {
		t.Fatalf("reopen token store: %v", err)
	}
	if _, ok := reloaded.Grants(key); ok {
		t.Fatal("dev key still granted in the shared token store after boot")
	}
	// Other tokens are untouched.
	grants, ok := reloaded.Grants("paired-browser-token")
	if !ok || len(grants) != 2 {
		t.Fatalf("paired token lost after dev-key revoke: %v,%v", grants, ok)
	}

	// Idempotent second run.
	if err := revokeKanbanDevKeyToken(slog.New(slog.DiscardHandler)); err != nil {
		t.Fatalf("second revokeKanbanDevKeyToken: %v", err)
	}

	// Owner-only file: no group/other access bits.
	tokensPath := filepath.Join(home, "kanban", "tokens.json")
	info, err := os.Stat(tokensPath)
	if err != nil {
		t.Fatalf("stat token store: %v", err)
	}
	if perm := info.Mode().Perm(); perm&0o077 != 0 {
		t.Fatalf("token store mode %o has group/other access bits", perm)
	}
}

// TestKanbanDevKeyRevokeNoopOnFreshInstall pins that a fresh install writes
// nothing: no tokens.json is created and no error is returned.
func TestKanbanDevKeyRevokeNoopOnFreshInstall(t *testing.T) {
	home := t.TempDir()
	t.Setenv(config.EnvMeeptHome, home)

	keyPath := filepath.Join(home, "dev_key")
	if err := os.WriteFile(keyPath, []byte("kanban-devkey-fixture-32-bytes-long-0002"), 0o600); err != nil { //nolint:gosec // test fixture, owner-only
		t.Fatalf("write dev_key fixture: %v", err)
	}
	if key := constants.DevAPIKey(); key == "" {
		t.Fatal("DevAPIKey() returned empty")
	}
	if err := revokeKanbanDevKeyToken(slog.New(slog.DiscardHandler)); err != nil {
		t.Fatalf("revokeKanbanDevKeyToken: %v", err)
	}
	if _, err := os.Stat(filepath.Join(home, "kanban", "tokens.json")); !os.IsNotExist(err) {
		t.Fatalf("fresh install must not create tokens.json (stat err = %v)", err)
	}
}
