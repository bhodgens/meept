// Package harden_completion holds the G-INT gate pins for the
// 20261218-review-hardening tree contracts HI-1 (strict completion
// semantics: agent.completion_strict, step Unreviewed flag, StepNeedsInfo
// state, Task.AllStepsHaveTerminalEvidence) and HI-3 (registry-applied
// tool timeout: tools.default_timeout_secs, typed ErrToolTimeout, per-tool
// override, MCP exemption).
//
// The gate tests themselves carry `//go:build e2e && harden_completion_pending`
// and are intentionally excluded from the default e2e sweep until impl
// leaves 01/02/03 land; those leaves lift only the ` &&
// harden_completion_pending` token. This doc.go keeps the package loadable
// for the pre-commit analyzers.
package harden_completion
