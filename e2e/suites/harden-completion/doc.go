// Package harden_completion holds the G-INT gate pins for the
// 20261218-review-hardening tree contracts HI-1 (strict completion
// semantics: agent.completion_strict, step Unreviewed flag, StepNeedsInfo
// state, Task.AllStepsHaveTerminalEvidence) and HI-3 (registry-applied
// tool timeout: tools.default_timeout_secs, typed ErrToolTimeout, per-tool
// override, MCP exemption).
//
// The ` && harden_completion_pending` token was lifted by impl leaves
// 01 (completion_gate_test.go, HI-1 D1/D2/D3) and 03 (timeout_gate_test.go,
// HI-3); both files now run in the default e2e sweep. This doc.go keeps
// the package loadable for the pre-commit analyzers.
package harden_completion
