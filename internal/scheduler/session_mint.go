package scheduler

// C2 SessionMinter seam (leaf 01-delivery-targets/02-agentjob-mint).
//
// The scheduler must be able to mint a backing conversation for a delivery
// target, but the package never imports internal/session or internal/services
// — the daemon supplies the implementation and injects it via
// SetSessionMinter. With no minter bound, a creating target (kind new /
// new_once without a reserved id) fails visibly at fire time; delivery NEVER
// silently degrades to the legacy broadcast path.

import "context"

// MintOptions carries the C2 mint hints (values come from ScheduleTarget).
// Title is set by the scheduler to the job name; Origin to "daemon".
type MintOptions struct {
	Cwd    string
	Preset string
	Title  string
	Origin string
}

// SessionMinter creates a backing conversation/session and returns its id.
// Implemented daemon-side over the services.SessionStore surface; the
// scheduler package never imports internal/session.
type SessionMinter interface {
	MintSession(ctx context.Context, opts MintOptions) (sessionID string, err error)
}

// SessionCompleter is the optional C-G1 capability a minter may implement:
// close a per-run minted session with end_reason=cron_complete once its
// scheduled delivery has completed. Minters without it keep the prior
// bookkeeping-only behavior (type assertion at the call site).
type SessionCompleter interface {
	CompleteSession(ctx context.Context, sessionID string) error
}
