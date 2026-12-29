package llm

// Issue #216 attribution pin (d): endpointProviderLocked (the auto-restart
// attribution seam) names the provider whose config OWNS the endpoint — the
// first registrant that declared the endpoint spawn config — falling back to
// sorted-id order only when no owner is determinable.

import (
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// tempModelFile216 is the in-package variant of createTempModelFile
// (which lives in package llm_test and is therefore not visible here).
func tempModelFile216(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "model-216.bin")
	if err := os.WriteFile(path, []byte("dummy"), 0o600); err != nil {
		t.Fatalf("create temp model file: %v", err)
	}
	return path
}

func TestRuntimeManager_RestartAttribution_OwnerProvider(t *testing.T) {
	mgr := NewRuntimeManager(slog.New(slog.NewTextHandler(os.Stderr, nil)))

	// "zzz-owner" registers FIRST (alphabetically last) and owns the
	// endpoint; "aaa-later" merges in. Sorted-id order would pick
	// "aaa-later"; the config owner is "zzz-owner".
	cfg1 := &RuntimeConfig{
		Type:            RuntimeLlamaCpp,
		ModelPath:       tempModelFile216(t),
		ModelPaths:      map[string]string{"alpha": tempModelFile216(t)},
		EndpointKey:     "llama-cpp:127.0.0.1:21762",
		PIDFile:         filepath.Join(t.TempDir(), "owner.pid"),
		AutoStart:       false,
		SpawnCommand:    []string{"sleep", "1"},
		SpawnTimeout:    fixtureSpawnTimeout,
		HealthEndpoint:  "/health",
		HealthInterval:  1 * time.Second,
		HealthTimeout:   1 * time.Second,
		HealthThreshold: 1,
	}
	cfg2 := &RuntimeConfig{
		Type:            RuntimeLlamaCpp,
		ModelPath:       tempModelFile216(t),
		ModelPaths:      map[string]string{"beta": tempModelFile216(t)},
		EndpointKey:     "llama-cpp:127.0.0.1:21762",
		PIDFile:         filepath.Join(t.TempDir(), "later.pid"),
		AutoStart:       false,
		SpawnCommand:    []string{"sleep", "1"},
		SpawnTimeout:    fixtureSpawnTimeout,
		HealthEndpoint:  "/health",
		HealthInterval:  1 * time.Second,
		HealthTimeout:   1 * time.Second,
		HealthThreshold: 1,
	}
	if err := mgr.RegisterConfig("zzz-owner", cfg1, "http://127.0.0.1:21762"); err != nil {
		t.Fatalf("RegisterConfig zzz-owner: %v", err)
	}
	if err := mgr.RegisterConfig("aaa-later", cfg2, "http://127.0.0.1:21762"); err != nil {
		t.Fatalf("RegisterConfig aaa-later: %v", err)
	}

	mgr.mu.Lock()
	got := mgr.endpointProviderLocked("llama-cpp:127.0.0.1:21762")
	mgr.mu.Unlock()
	if got != "zzz-owner" {
		t.Errorf("endpointProviderLocked = %q, want config owner %q", got, "zzz-owner")
	}

	// Fallback: an endpoint with no determinable owner (ownerProvider empty)
	// falls back to sorted-id order.
	mgr.mu.Lock()
	mgr.providerEndpoint["p-b"] = "llama-cpp:127.0.0.1:21763"
	mgr.providerEndpoint["p-a"] = "llama-cpp:127.0.0.1:21763"
	mgr.endpoints["llama-cpp:127.0.0.1:21763"] = &endpointProcess{
		cfg:       cfg1,
		providers: map[string]map[string]struct{}{},
		// ownerProvider deliberately empty.
	}
	gotFallback := mgr.endpointProviderLocked("llama-cpp:127.0.0.1:21763")
	gotMiss := mgr.endpointProviderLocked("llama-cpp:127.0.0.1:99999")
	mgr.mu.Unlock()
	if gotFallback != "p-a" {
		t.Errorf("fallback endpointProviderLocked = %q, want sorted-first %q", gotFallback, "p-a")
	}
	if gotMiss != "llama-cpp:127.0.0.1:99999" {
		t.Errorf("no-provider endpointProviderLocked = %q, want the endpoint key", gotMiss)
	}
}
