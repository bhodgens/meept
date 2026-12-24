package tools

import "context"

// unattendedPostureCtxKey is the context key for the C6 unattended posture
// (leaf 03-unattended-perms/01), injected by the agent loop before tool
// execution — the exact shape of workingDirCtxKey in workdir_ctx.go: an
// unexported struct{} key, value-only carriers, no mutable shared state.
type unattendedPostureCtxKey struct{}

// UnattendedPosture describes the permission posture of an UNATTENDED
// (scheduler-delivered) turn. Source is the discriminator: "" means the
// turn is not unattended, so ContextWithUnattendedPosture stores nothing
// and every consumer keeps today's interactive behavior byte-identically.
// Permission uses the scheduler's wire vocabulary
// ("full"|"workspace-write"|"read-only"; "" = full default). SessionRoot is
// the creator's jailed root for workspace-write (may be ""). Enforcement is
// leaf 03/02's job — this carrier only moves the declaration.
type UnattendedPosture struct {
	Source      string // "scheduler" | "" ("" = not unattended)
	JobID       string
	Permission  string // full|workspace-write|read-only ("" = full)
	SessionRoot string // jail root for workspace-write (may be "")
}

// UnattendedPostureFromContext extracts the unattended posture from ctx, if
// one was stamped. ok=false (zero value) for any non-scheduler turn — the
// same no-stamp posture every legacy caller sees.
func UnattendedPostureFromContext(ctx context.Context) (UnattendedPosture, bool) {
	if v, ok := ctx.Value(unattendedPostureCtxKey{}).(UnattendedPosture); ok {
		return v, true
	}
	return UnattendedPosture{}, false
}

// ContextWithUnattendedPosture returns a new context carrying the posture.
// A posture without a Source is not unattended: it stores nothing and the
// original context comes back unchanged (empty = legacy behavior).
func ContextWithUnattendedPosture(ctx context.Context, p UnattendedPosture) context.Context {
	if p.Source == "" {
		return ctx
	}
	return context.WithValue(ctx, unattendedPostureCtxKey{}, p)
}
