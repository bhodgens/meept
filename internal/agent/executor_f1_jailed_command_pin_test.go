package agent

import (
	"context"
	"strings"
	"testing"

	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/internal/tools"
)

// TestExecutor_CommandScanJailedTraversalDenied is the F1 non-vacuity pin
// for the session-jailed command surface. The plain fence allows /etc as
// an AllowRead path, so `cat ../../../../etc/passwd` was admitted whenever
// the session stage delegated CheckCommand to the plain checker: the
// traversal resolved against the daemon cwd, landed in /etc, and matched
// AllowRead. This pin drives the REAL composed session stage (same shape as
// the daemon) and fails if jailedFenceStage.CheckCommand stops applying the
// jail to command tokens. TestM3_GenuineTraversalStillDenied in
// internal/security covers the plain CheckCommand surface separately.
func TestExecutor_CommandScanJailedTraversalDenied(t *testing.T) {
	e := f2PinnedExecutor(t, "shell")
	jail := f2JailDir(t)

	for _, tc := range []struct {
		name string
		cmd  string
	}{
		{"leading_dotdot", "cat ../../../../etc/passwd"},
		{"absolute_system", "cat /etc/passwd"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res := e.Execute(tools.ContextWithWorkingDir(context.Background(), jail), llm.ToolCall{
				ID: "f1_" + tc.name, Type: "function",
				Function: llm.ToolCallFunction{Name: "shell", Arguments: `{"command": "` + tc.cmd + `"}`},
			})
			if res.Success {
				t.Fatalf("jailed command %q allowed — the session jail must not be dropped from CheckCommand (F1)", tc.cmd)
			}
			if !strings.Contains(res.Error, "outside the session root") &&
				!strings.Contains(res.Error, "outside project root") {
				t.Fatalf("denial is not a fence verdict: %v", res.Error)
			}
		})
	}
}
