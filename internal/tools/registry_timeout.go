package tools

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Registry-level tool-execution timeout (20261218-review-hardening HI-3,
// leaf 03). Registry.Execute bounds every tool call it dispatches with a
// context deadline resolved from config `tools.default_timeout_secs`
// (plus optional per-tool `tools.timeouts` overrides), applied ONLY when
// the tool declares no self-timeout of its own — declare-and-respect keeps
// the agent executor's TimeoutMs lane (dsh convergence contract B1)
// byte-identical. ExecuteWithRetry calls Execute, so both paths share this
// one wrapper.
//
// Exemptions (unbounded delegate, upstream ctx passes through unadorned):
//   - tools declaring TimeoutMs() > 0 (their own budget is the contract);
//   - MCP-proxied tools (dotted "server.tool" registry names — the format
//     mcp/manager.go:572 registers with): their CallTool stdio path
//     already holds its own read context, double-wrapping would race it.
//
// A budget expiry through this wrapper substitutes the structured
// ErrToolTimeout error (never a raw context.DeadlineExceeded) with the
// machine-readable ErrCodeToolTimeout class, so the agent loop sees a
// normalized "tool failed" envelope, and upstream/turn-level cancellation
// is never masked (parent ctx still alive is required to substitute).

// ErrCodeToolTimeout is the machine-readable ErrCode stamped on result
// envelopes whose execution was cut short by the registry-applied
// timeout. The agent executor uses the same string for its declared
// TimeoutMs lane (internal/agent toolTimeoutErrCode).
const ErrCodeToolTimeout = "TOOL_TIMEOUT"

// SetDefaultToolTimeout arms the registry-wide per-call budget applied to
// tools without a self-declared timeout and without a per-name override.
// d <= 0 disables the wrapper (legacy unbounded delegate). This is the
// daemon's config seam for tools.default_timeout_secs.
func (r *Registry) SetDefaultToolTimeout(d time.Duration) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if d <= 0 {
		r.defaultToolTimeout = 0
		return
	}
	r.defaultToolTimeout = d
}

// SetToolTimeout sets the per-tool override budget for one exact tool
// name (the registry seam for the tools.timeouts map). The daemon wires
// it from config at registry construction. d <= 0 removes an override and
// falls back to the default.
func (r *Registry) SetToolTimeout(name string, d time.Duration) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if d <= 0 {
		delete(r.toolTimeouts, name)
		return
	}
	if r.toolTimeouts == nil {
		r.toolTimeouts = make(map[string]time.Duration)
	}
	r.toolTimeouts[name] = d
}

// TimeoutBudgetFor exposes the resolved registry budget for one call
// (the same precedence Execute applies: self-timeout declaration or MCP
// dotted-name exempt → per-name override → default; 0 = do not wrap).
// It is the observability seam for the reload paths (issue #263): a
// config reload re-arms the budgets in place, and callers/tests can
// verify the live budget without executing a tool against the clock.
func (r *Registry) TimeoutBudgetFor(name string, tool Tool) time.Duration {
	return r.timeoutFor(name, tool)
}

// ReplaceToolTimeouts atomically swaps the whole per-tool override map:
// overrides that were configured before but are ABSENT from the new map
// are removed (falling back to the default), absent-name additions are
// set, and the swap happens under one lock so a concurrent Execute
// resolves either the old map or the new map whole — never a mixture.
// This is the config-reload seam (issue #263): a reload that drops a
// tools.timeouts entry must not leave the stale override live. The boot
// path may still use SetToolTimeout (a fresh registry has no stale
// entries).
func (r *Registry) ReplaceToolTimeouts(m map[string]time.Duration) {
	if r == nil {
		return
	}
	next := make(map[string]time.Duration, len(m))
	for name, d := range m {
		if d > 0 {
			next[name] = d
		}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.toolTimeouts = next
}

// timeoutFor resolves the registry budget for one call, applying the
// precedence: self-timeout declaration or MCP shape exempt (0), then the
// per-name override, then the default. 0 means "do not wrap".
func (r *Registry) timeoutFor(name string, tool Tool) time.Duration {
	if t, ok := tool.(interface{ TimeoutMs() time.Duration }); ok && t.TimeoutMs() > 0 {
		return 0
	}
	// MCP-proxied tools register under dotted "server.tool" names
	// (mcp/manager.go); their CallTool stdio read ctx is the exemption.
	if strings.Contains(name, ".") {
		return 0
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	if d, ok := r.toolTimeouts[name]; ok && d > 0 {
		return d
	}
	return r.defaultToolTimeout
}

// timeoutContext derives the execution context for one call. When no
// budget applies it returns the parent ctx unchanged with a no-op cancel,
// so call sites never branch on nil.
func (r *Registry) timeoutContext(ctx context.Context, name string, tool Tool) (context.Context, context.CancelFunc, time.Duration) {
	budget := r.timeoutFor(name, tool)
	if budget <= 0 {
		return ctx, func() {}, 0
	}
	execCtx, cancel := context.WithTimeout(ctx, budget)
	return execCtx, cancel, budget
}

// timeoutSubstitute converts a cooperative tool's deadline error into the
// structured ErrToolTimeout when the REGISTRY timer fired — i.e. the
// derived execCtx expired with DeadlineExceeded while the parent ctx is
// still alive. Mirrors the executor's contract B1 substitution rule: an
// upstream cancellation or any other error propagates verbatim, never
// masked through this sentinel.
func timeoutSubstitute(budget time.Duration, parentCtx, execCtx context.Context, execErr error) error {
	if execErr == nil || budget <= 0 {
		return nil
	}
	if !errors.Is(execErr, context.DeadlineExceeded) {
		return nil
	}
	if parentCtx.Err() != nil || execCtx.Err() == nil {
		// Upstream cancellation (or a deadline error unrelated to the
		// derived timer): never substitute.
		return nil
	}
	return fmt.Errorf("%w after %s", ErrToolTimeout, budget)
}

// executeBounded is the single HI-3 wrapper site shared by Registry.Execute
// (both the gated and the nil-gate path) — and therefore by
// ExecuteWithRetry, which routes through Execute. It resolves the
// registry budget (self-timeout declarations and dotted MCP names are
// exempt), runs the tool under the derived deadline, and substitutes the
// structured ErrToolTimeout when the registry timer fired while the parent
// ctx stayed alive. The returned error is already the final normalized
// shape; stampErrCodeTimeout reports whether the caller must stamp
// ErrCodeToolTimeout on the result envelope.
func (r *Registry) executeBounded(ctx context.Context, name string, tool Tool, args map[string]any) (result any, execErr error, stampErrCodeTimeout bool) {
	execCtx, cancel, budget := r.timeoutContext(ctx, name, tool)
	defer cancel()

	result, execErr = tool.Execute(execCtx, args)
	if sub := timeoutSubstitute(budget, ctx, execCtx, execErr); sub != nil {
		return result, sub, true
	}
	return result, execErr, false
}
