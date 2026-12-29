package services

// Focused coverage for C-B2: the HTTP/services unregister lane
// (ProjectService.UnregisterProject) clears dangling session project
// references, matching the RPC project.unregister path.

import (
	"context"
	"testing"

	"github.com/bhodgens/meept/internal/session"
)

// TestUnregisterProjectClearsSessionRefs: deleting a project through the
// services layer clears project_id/project_path on sessions bound to it while
// preserving their detection context (git fields included).
func TestUnregisterProjectClearsSessionRefs(t *testing.T) {
	repo := gateGitSvcNewRepo(t, "main", "")
	store := gateGitSvcNewSessionStore(t)
	pm := newTestProjectManager(t)
	ctx := context.Background()

	p, err := pm.CreateOrResolve(ctx, repo)
	if err != nil {
		t.Fatalf("CreateOrResolve(repo): %v", err)
	}
	if _, err := store.CreateSession(ctx, session.CreateParams{
		ID:               "session-unregcleanup01",
		Name:             "unreg-bound",
		Origin:           session.OriginCLI,
		ProjectID:        p.ID,
		ProjectPath:      p.LocalPath,
		DetectionContext: session.DetectionContext{CWD: repo, GitRepoRoot: repo, GitBranch: "main"},
	}); err != nil {
		t.Fatalf("CreateSession(bound): %v", err)
	}

	svc := NewProjectService(pm, store)
	if err := svc.UnregisterProject(ctx, p.ID); err != nil {
		t.Fatalf("UnregisterProject(%s): %v", p.ID, err)
	}

	got := store.Get("session-unregcleanup01")
	if got == nil {
		t.Fatal("session disappeared after project unregister")
	}
	if got.ProjectID != "" {
		t.Errorf("project_id = %q, want empty after unregister", got.ProjectID)
	}
	if got.ProjectPath != "" {
		t.Errorf("project_path = %q, want empty after unregister", got.ProjectPath)
	}
	if got.DetectionContext == nil {
		t.Fatal("DetectionContext dropped by ClearProjectRef")
	}
	if got.DetectionContext.GitRepoRoot != repo || got.DetectionContext.GitBranch != "main" {
		t.Errorf("git detection fields changed: %+v, want root %q branch main", *got.DetectionContext, repo)
	}
}
