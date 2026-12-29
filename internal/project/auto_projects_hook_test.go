package project

// Focused coverage for the auto-project sweep's post-delete cleanup hook
// (C-B2): SweepAutoProjects invokes the wired hook with each removed project
// id, and a hook error never fails the sweep.

import (
	"context"
	"errors"
	"testing"
)

func TestSweepAutoProjectsInvokesRemovedHook(t *testing.T) {
	localRequireGit(t)
	pm, root := newAutoProjectTestManager(t)
	p := registerAutoProject(t, pm, root, "hook-clean-slug")

	var got []string
	pm.SetAutoProjectRemovedHook(func(_ context.Context, projectID string) error {
		got = append(got, projectID)
		return nil
	})

	removed, err := pm.SweepAutoProjects(context.Background(), func(string) bool { return false })
	if err != nil {
		t.Fatalf("SweepAutoProjects: %v", err)
	}
	if len(removed) != 1 || removed[0] != p.ID {
		t.Fatalf("removed = %v, want [%s]", removed, p.ID)
	}
	if len(got) != 1 || got[0] != p.ID {
		t.Errorf("removed hook calls = %v, want [%s]", got, p.ID)
	}
}

func TestSweepAutoProjectsHookErrorDoesNotFailSweep(t *testing.T) {
	localRequireGit(t)
	pm, root := newAutoProjectTestManager(t)
	p := registerAutoProject(t, pm, root, "hook-error-slug")

	pm.SetAutoProjectRemovedHook(func(context.Context, string) error {
		return errors.New("cleanup boom")
	})

	removed, err := pm.SweepAutoProjects(context.Background(), func(string) bool { return false })
	if err != nil {
		t.Fatalf("SweepAutoProjects with failing hook: %v, want nil (hook is best-effort)", err)
	}
	if len(removed) != 1 || removed[0] != p.ID {
		t.Errorf("removed = %v, want [%s]", removed, p.ID)
	}
}
