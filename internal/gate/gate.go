// Package gate implements command-level quality gates: a shell check that
// must pass before work may be reported as complete.
//
// This package is the neutral home of RunGate. It was extracted from
// internal/employee so that the agent loop (internal/agent) can reuse the
// SAME gate implementation for roster AGENT.md gates without importing
// internal/employee, which transitively drags in bot → comm/http → agent and
// creates an import cycle. internal/employee re-exports these symbols via
// type/var aliases, so all employee-side callers are unaffected.
//
// This is ORTHOGONAL to the employee enforcement engine (enforcement.go):
// enforcement polices individual actions pre-execution; the quality gate
// decides whether work may be marked complete after execution. Do not
// conflate them.
package gate

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"time"

	"github.com/bhodgens/meept/internal/runtime"
)

// DefaultGateTimeoutSeconds is used when GateConfig.TimeoutSeconds is unset.
const DefaultGateTimeoutSeconds = 300

// GateConfig configures the quality gate for a goal. An empty Command means
// no gate is configured (legacy behaviour: the model's own judgment completes
// the goal).
//
//nolint:revive // package-qualified name (gate.GateConfig) is intentional; package name matches domain
type GateConfig struct {
	// Command is the shell command run in the employee's workspace. Empty
	// means no gate (legacy) UNLESS Type is GateTypeApproval (human signoff
	// gate: the command is not run; a human must approve the gate).
	Command string `json:"command"`
	// TimeoutSeconds kills the gate command after this many seconds.
	// Zero/negative means DefaultGateTimeoutSeconds (300).
	TimeoutSeconds int `json:"timeout_seconds"`
	// SkipWhenUnchanged skips re-running a previously FAILED gate when the
	// workspace hash is unchanged since the failure. Callers loading config
	// from JSON5/TOML should default this to true explicitly (a plain bool
	// cannot distinguish unset from false in Go).
	SkipWhenUnchanged bool `json:"skip_when_unchanged"`
	// Type selects the gate kind (audit HITL-1). Empty or "command" is the
	// legacy shell-command gate. "approval" is a HUMAN-approval gate: the
	// goal loop parks the turn through the gate checkpoint parker
	// (agent.GateParkData, GateKind "goal") and resumes only when an
	// operator approves (agents.goals.approve_gate). An approval gate never
	// shells out.
	Type string `json:"type,omitempty"`
}

// Gate type discriminators for GateConfig.Type.
const (
	// GateTypeCommand is the legacy shell-command gate (empty Type
	// normalizes to this).
	GateTypeCommand = "command"
	// GateTypeApproval is the human-approval gate (audit HITL-1): parks
	// the goal turn pending operator signoff instead of running a shell
	// command.
	GateTypeApproval = "approval"
)

// IsApproval reports whether the gate config selects the human-approval
// gate kind (audit HITL-1). Empty Type defaults to the command gate.
func (c GateConfig) IsApproval() bool {
	return c.Type == GateTypeApproval
}

// EffectiveCommand returns the shell command that applies to this gate
// config: empty for an approval gate (approval gates never shell out) even
// when a command string is present in the JSON, the command otherwise.
func (c GateConfig) EffectiveCommand() string {
	if c.IsApproval() {
		return ""
	}
	return c.Command
}

// timeout returns the effective timeout.
func (c GateConfig) timeout() time.Duration {
	if c.TimeoutSeconds <= 0 {
		return DefaultGateTimeoutSeconds * time.Second
	}
	return time.Duration(c.TimeoutSeconds) * time.Second
}

// GateResult reports the outcome of a gate run.
//
//nolint:revive // package-qualified name (gate.GateResult) is intentional; package name matches domain
type GateResult struct {
	// Passed is true iff the gate command exited 0.
	Passed bool
	// Output is the combined command output (may contain code — never log
	// above debug level).
	Output string
	// Skipped is true when the gate was skipped (workspace unchanged since
	// a previous failure and SkipWhenUnchanged is set).
	Skipped bool
	// Reason explains a skip (or other non-run outcome).
	Reason string
}

// GateState carries the cross-round memory needed for skip-on-unchanged.
//
//nolint:revive // package-qualified name (gate.GateState) is intentional; package name matches domain
type GateState struct {
	// WorkspaceHash is the sha256 over `git status --porcelain` output plus
	// the HEAD sha of the workspace at the time of the last gate run.
	WorkspaceHash string
	// LastFailedOutput is the (possibly truncated) output of the last failed
	// gate run. Empty when the last run passed.
	LastFailedOutput string
}

// workspaceHash computes a cheap determinism hash over the workspace's git
// state: sha256(`git status --porcelain` output || HEAD sha). Commands run
// through the provided backend in workdir. If the directory is not a git
// repository the commands still produce deterministic output (git error text),
// which is hashed as-is — the hash remains stable across no-op rounds either
// way.
func workspaceHash(ctx context.Context, backend runtime.ExecutionBackend, workdir string) (string, error) {
	var combined strings.Builder
	for _, cmd := range []string{"git status --porcelain", "git rev-parse HEAD"} {
		res, err := backend.Execute(ctx, runtime.Command{
			Cmd: cmd,
			Dir: workdir,
		})
		if err != nil {
			return "", fmt.Errorf("gate hash %q: %w", cmd, err)
		}
		combined.WriteString(res.Output)
		combined.WriteByte(0)
	}
	sum := sha256.Sum256([]byte(combined.String()))
	return hex.EncodeToString(sum[:]), nil
}

// RunGate executes the configured quality gate in the given workspace.
//
// Behaviour:
//   - Computes the current workspace hash first.
//   - If cfg.SkipWhenUnchanged is set and prev records a failed gate against
//     an identical hash, returns a skipped result WITHOUT re-running the
//     command (prime-agent semantics: don't burn cycles re-proving a known
//     failure).
//   - Otherwise runs cfg.Command via the backend with the configured timeout;
//     the timeout kills the command.
//
// prev may be nil (first round). The returned GateState must be threaded back
// into the next call by the caller. backend may be nil — RunGate falls back
// to a local backend (with a debug-level warning).
func RunGate(ctx context.Context, cfg GateConfig, backend runtime.ExecutionBackend, workdir string, prev *GateState) (*GateResult, GateState, error) {
	logger := slog.Default()

	// Local invariant (audit e25f2512 follow-up): an approval gate NEVER
	// shells out. The Reflect branches gate on IsApproval() before ever
	// reaching RunGate, but the guard lives here too so a future call
	// path cannot turn a human-approval gate into a command execution.
	// EffectiveCommand() returns "" for approval gates even when a
	// command string is present in the config JSON.
	if cfg.IsApproval() {
		return &GateResult{
			Passed:  false,
			Skipped: true,
			Reason:  "approval gate reached RunGate: human signoff required (approval gates never shell out)",
		}, GateState{}, nil
	}

	if backend == nil {
		logger.Debug("gate: no execution backend configured; falling back to local backend")
		backend = runtime.NewLocalBackend(runtime.Config{}, os.Environ())
	}

	hash, err := workspaceHash(ctx, backend, workdir)
	if err != nil {
		return nil, GateState{}, fmt.Errorf("gate: compute workspace hash: %w", err)
	}
	state := GateState{WorkspaceHash: hash}

	// Skip-on-unchanged: only when there IS a previous FAILURE and the
	// workspace has not changed since.
	if cfg.SkipWhenUnchanged && prev != nil && prev.LastFailedOutput != "" && prev.WorkspaceHash == hash {
		logger.Debug("gate: skipping, workspace unchanged since last failure")
		return &GateResult{
			Passed:  false,
			Skipped: true,
			Reason:  "workspace unchanged since last gate failure",
		}, state, nil
	}

	res, err := backend.Execute(ctx, runtime.Command{
		Cmd:     cfg.Command,
		Dir:     workdir,
		Timeout: cfg.timeout(),
	})
	if err != nil {
		return nil, state, fmt.Errorf("gate: execute %q: %w", cfg.Command, err)
	}

	result := &GateResult{
		Passed: res.ExitCode == 0,
		Output: res.Output,
	}
	if !result.Passed {
		state.LastFailedOutput = truncate(res.Output, 4096)
	}
	logger.Debug("gate run complete",
		"passed", result.Passed,
		"exit_code", res.ExitCode,
		"output_len", len(result.Output))
	return result, state, nil
}

// truncate caps s at maxLen bytes, appending an elision marker.
func truncate(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	return s[:maxLen] + "..."
}
