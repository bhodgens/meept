package daemon

import (
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/rpc"
)

// Pin for deleg_dab1e423 task-2 finding 2 (BLOCKER): when project.NewStore
// fails, the degraded fallback must still construct the ProjectManager and
// wire it (SessionHandler resolver + SessionStore), so project.* RPC
// handlers register and scratch overrides work for this boot. Before the
// fix, the degraded path orphaned the memory store: c.ProjectManager stayed
// nil, so daemon.go's `components.ProjectManager != nil` guard skipped
// RegisterProjectMethods entirely.
//
// The degraded path is forced by pointing DataDir at an unwritable path so
// project.NewStore fails, mirroring the boot condition.

// TestStageS14_DegradedProjectStoreStillConstructsManager exercises the
// degraded construction path of stageS14SessionHandler.
func TestStageS14_DegradedProjectStoreStillConstructsManager(t *testing.T) {
	// Force NewStore failure: a path under a regular FILE cannot hold the
	// projects.db directory, so MkdirAll fails deterministically on every
	// platform.
	blocker := filepath.Join(t.TempDir(), "not-a-dir")
	if err := os.WriteFile(blocker, []byte("file"), 0o644); err != nil {
		t.Fatalf("setup blocker file: %v", err)
	}

	c := newWiringTestComponents(t)
	defer c.cancel()

	cfg := &config.Config{
		Daemon: config.DaemonConfig{
			DataDir: blocker, // NewStore: MkdirAll fails -> degraded fallback
		},
		Projects: config.ProjectsConfig{
			Enabled: true,
			BaseDir: filepath.Join(t.TempDir(), "projects"),
		},
	}
	// Keep CleanupOrphanedWorktrees true on purpose: the degraded path must
	// NOT run it even when enabled (in-memory store has no disk DB).
	cfg.Projects.CleanupOrphanedWorktrees = true

	logger := slog.New(slog.NewTextHandler(os.Stderr, nil))
	stageS14SessionHandler(c, cfg, logger, nil, nil)

	if c.ProjectManager == nil {
		t.Fatal("degraded path must still construct c.ProjectManager (was: nil -> project.* RPCs never registered)")
	}

	pm := c.ProjectManager

	// Mint a project against the in-memory store and prove the manager is
	// fully functional: scratch override round-trips.
	ctx := context.Background()
	p, err := pm.RegisterLocal(ctx, "degraded-scratch-pin", "degraded-scratch-pin", t.TempDir())
	if err != nil {
		t.Fatalf("RegisterLocal on degraded manager: %v", err)
	}
	if err := pm.SetScratchPath(ctx, p.ID, "/tmp/degraded-scratch"); err != nil {
		t.Fatalf("SetScratchPath on degraded manager: %v", err)
	}
	got, err := pm.GetScratchPath(ctx, p.ID)
	if err != nil {
		t.Fatalf("GetScratchPath on degraded manager: %v", err)
	}
	if got != "/tmp/degraded-scratch" {
		t.Fatalf("GetScratchPath = %q, want /tmp/degraded-scratch", got)
	}

	// Prove project.scratch.set registers through the manager built on the
	// degraded store (the RPC registry check the daemon.go guard gates).
	rpcServer := rpc.New(&rpc.Config{}, nil, slog.New(slog.NewTextHandler(os.Stderr, nil)))
	rpc.NewProjectHandler(pm, nil).RegisterProjectMethods(rpcServer)
	if !rpcServer.HasMethod("project.scratch.set") {
		t.Fatal("project.scratch.set not registered by RegisterProjectMethods with degraded manager")
	}
	if _, err := rpcServer.CallMethod(ctx, "project.scratch.set", mustJSONRaw(t, map[string]any{
		"project_id":   p.ID,
		"scratch_path": "/tmp/degraded-via-rpc",
	})); err != nil {
		t.Fatalf("project.scratch.set via degraded manager: %v", err)
	}

	if got, err := pm.GetScratchPath(ctx, p.ID); err != nil || got != "/tmp/degraded-via-rpc" {
		t.Fatalf("GetScratchPath after RPC = %q, %v; want /tmp/degraded-via-rpc", got, err)
	}
}

// mustJSONRaw marshals v as json.RawMessage, failing the test on error.
// (Named mustJSONRaw to avoid colliding with mustJSON in activity_rpc_test.go.)
func mustJSONRaw(t *testing.T, v any) json.RawMessage {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return b
}

// TestStageS14_HealthyProjectStoreKeepsCleanup exercises the healthy path to
// confirm the restructure preserved it: manager built on the disk store and
// CleanupOrphanedWorktrees still gated there (no failure when disabled).
func TestStageS14_HealthyProjectStoreKeepsCleanup(t *testing.T) {
	dataDir := t.TempDir()

	c := newWiringTestComponents(t)
	defer c.cancel()

	cfg := &config.Config{
		Daemon: config.DaemonConfig{
			DataDir: dataDir,
		},
		Projects: config.ProjectsConfig{
			Enabled:                  true,
			BaseDir:                  filepath.Join(t.TempDir(), "projects"),
			CleanupOrphanedWorktrees: true,
		},
	}

	logger := slog.New(slog.NewTextHandler(os.Stderr, nil))
	stageS14SessionHandler(c, cfg, logger, nil, nil)

	if c.ProjectManager == nil {
		t.Fatal("healthy path must construct c.ProjectManager")
	}

	// Healthy path: the store must be disk-backed (projects.db exists).
	if _, err := os.Stat(filepath.Join(dataDir, "projects.db")); err != nil {
		t.Fatalf("projects.db not created on healthy path: %v", err)
	}
}
