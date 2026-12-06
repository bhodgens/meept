//go:build e2e

// Anti-regression pin for issue #221: the agents.create daemon-restart
// dance must never come back as a registration workaround. The dance was
// introduced by commit 676f8d60 (goals-plans-02 restarted the daemon after
// hire because GoalLoops registered only at Components.Start) and retired
// by the #182 hire-time registration seam (commit 12015a2da): agents.create
// fires registerGoalLoopBestEffort at the hire-commit point via
// SetGoalLoopRegistrar (internal/daemon/goal_loop_hire.go), so a runtime
// hire reaches Manager.Trigger's GoalLoop path on the SAME boot process.
//
// The pin greps the goal-round suites for the dance call sites so the
// pattern cannot silently return; a future restart needs a stated
// non-registration reason (config/model change) in a comment.
package goalroundrestart

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGoalRoundSuites_CarryNoRegistrationRestartDance(t *testing.T) {
	// Files that must not restart the daemon after agents.create for
	// GoalLoop registration. Other suites (execution-observability,
	// scheduler, state-restart, ...) legitimately restart for OTHER
	// reasons and are out of scope here.
	watched := []string{
		filepath.Join("..", "goals-plans", "goals_plans_test.go"),
		filepath.Join("..", "goal-completion", "goal_completion_test.go"),
		filepath.Join("..", "goal-completion", "helpers_test.go"),
		filepath.Join("..", "escalation-resume", "escalation_resume_test.go"),
	}
	// The dance helpers by name (676f8d60 lineage). A raw exec re-boot
	// helper under any of these aliases means the dance came back.
	danceHelpers := []string{
		"restartDaemon", "bootDaemon", "stopDaemon",
		"restartResumeDaemon", "bootResumeDaemon",
	}

	for _, rel := range watched {
		data, err := os.ReadFile(rel)
		if err != nil {
			t.Fatalf("read %s: %v", rel, err)
		}
		lines := strings.Split(string(data), "\n")
		for i, line := range lines {
			for _, helper := range danceHelpers {
				if !strings.Contains(line, helper) {
					continue
				}
				// Allow a documenting comment/reference (the "func" line
				// is a definition, a comment line is documentation); any
				// live CALL SITE is a violation.
				trimmed := strings.TrimSpace(line)
				if strings.HasPrefix(trimmed, "//") {
					continue // documentation only
				}
				if strings.HasPrefix(trimmed, "func "+helper) {
					continue // definition line
				}
				t.Errorf("%s:%d: registration-restart dance call site found (%q): %s — the #182 hire-time GoalLoop registration (commit 12015a2da) makes the 676f8d60 restart dance unnecessary; a restart here must be justified by a non-registration reason in a comment",
					filepath.Clean(rel), i+1, helper, trimmed)
			}
		}
	}
}
