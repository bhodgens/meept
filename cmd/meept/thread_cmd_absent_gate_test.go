package main

// Test gate 03-threads-backend-removal/00T (C6: thread subsystem removal).
//
// RED intent: the root command still registers `meept thread`
// (cmd/meept/thread.go, wired in main.go). After removal the root CLI help
// lists no `thread` command.
//
// Deviation from "newRootCmd()": the root command is built inline inside
// main() (no newRootCmd helper exists), and tests cannot invoke main(). The
// gate therefore builds and runs the real CLI (`go run . --help`) and parses
// the "Available Commands:" block from the actual root command tree.

import (
	"context"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func threadGateRootHelp(t *testing.T) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 180*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "go", "run", ".", "--help")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("`go run . --help` failed: %v\n%s", err, out)
	}
	return string(out)
}

func TestThreadCommandAbsent(t *testing.T) {
	out := threadGateRootHelp(t)

	inCommands := false
	listed := false
	for _, line := range strings.Split(out, "\n") {
		trimmed := strings.TrimSpace(line)
		if !inCommands {
			if trimmed == "Available Commands:" {
				inCommands = true
			}
			continue
		}
		// The command block ends at the first blank line or unindented
		// section header (e.g. "Flags:").
		if trimmed == "" || !strings.HasPrefix(line, " ") {
			break
		}
		fields := strings.Fields(line)
		if len(fields) > 0 && fields[0] == "thread" {
			listed = true
		}
	}
	if !inCommands {
		t.Fatalf("could not locate `Available Commands:` block in root help:\n%s", out)
	}
	if listed {
		t.Fatalf("`meept thread` command is still registered in the root command tree")
	}
}
