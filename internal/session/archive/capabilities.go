package archive

// Capability surface of the ArchivedStore facade (C-01 / C-02 class).
//
// The daemon wires Components.SessionStore to this facade whenever session
// aging is enabled (internal/daemon/components_boot_session.go, "selectedStore
// = facade"), so every `store.(session.X)` probe made by the daemon, the
// services, the RPC handlers and the agent layer runs against the FACADE —
// never against the *session.SQLiteStore it wraps. The facade forwards a
// hand-written subset of the store's method set, so a capability the hot store
// implements but the facade does not forward is INVISIBLE at runtime: the type
// assertion simply fails and the caller quietly takes its fallback path (or
// does nothing at all, which is exactly C-01 and C-02).
//
// The rule this file enforces: every capability a production caller
// type-asserts on the session store MUST be forwarded here AND have a
// compile-time assertion below. Deleting a forward then breaks the BUILD
// instead of silently disabling a runtime feature. The runtime enumeration
// lives in capability_pin_test.go.

import (
	"context"
	"fmt"
	"time"

	"github.com/bhodgens/meept/internal/session"
)

// sessionLeaseCapability mirrors the structural durable-lease capability
// production probes on the session store: internal/agent's sessionLeaseStore
// (internal/agent/handler.go) and internal/services' sessionLeaseStore
// (internal/services/session_service.go). Kept here so deleting a forward
// breaks the build instead of silently disarming turn leases.
type sessionLeaseCapability interface {
	AcquireLease(ctx context.Context, sessionID, kind, holder string, ttl time.Duration) (session.ReleaseFunc, error)
	LeaseHeldBy(ctx context.Context, sessionID, kind string) (holder string, expiresAt time.Time, ok bool, err error)
	RenewLease(ctx context.Context, sessionID, kind, holder string, ttl time.Duration) error
}

// compactionLeaseCapability mirrors internal/agent's compactionLeaseStore
// (internal/agent/handler.go), the progressive-compaction lock probe.
type compactionLeaseCapability interface {
	AcquireCompactionLease(ctx context.Context, sessionID, holder string, ttl time.Duration) (session.ReleaseFunc, error)
}

// Compile-time assertions: the facade's capability surface. Each entry names
// the production probe(s) that depend on it.
var (
	// session.Store is the baseline surface the facade exists to provide
	// (C-H2). Every other capability below is additive on top of it.
	_ session.Store = (*ArchivedStore)(nil)

	// ProjectRefRebinder — the project-store git-identity MERGE replay. The
	// boot backfill merges duplicate projects (same normalized git_url) and
	// deletes the loser rows in projects.db; sessions bound to a deleted id
	// would keep a dangling project_id forever. The merge is recorded as a
	// durable alias and the daemon boot path replays it onto this facade,
	// which forwards to the hot store. Archived rows keep the pre-merge id
	// (immutable snapshots, exactly like ClearProjectRef above); the merge
	// only ever names ids that were live when the alias was recorded.
	_ session.ProjectRefRebinder = (*ArchivedStore)(nil)

	// ProjectRefClearer — C-01. Probed by the daemon boot path
	// (internal/daemon/components_boot_session.go:672, the auto-project
	// removed hook), the project service
	// (internal/services/project_service.go:107) and the project RPC
	// (internal/rpc/projects.go:212). Without the forward, project
	// unregister and the auto-project sweep leave dangling
	// sessions.project_id refs behind: the hook is never installed.
	_ session.ProjectRefClearer = (*ArchivedStore)(nil)

	// SessionCreator — C-02. Probed by the session.CreateSession package
	// helper (internal/session/store.go), reached from the employee chat
	// seam (internal/daemon/employee_chat_session.go:65). Without the
	// forward, the helper falls back to Create(name), which mints a RANDOM
	// session id and discards the caller-chosen employee session id, so
	// every employee turn creates a new session row.
	_ session.SessionCreator = (*ArchivedStore)(nil)

	// SessionGitContextWriter — probed by the boot git-context backfill
	// (internal/services/session_service.go:333). Without the forward the
	// backfill falls back to SetDetectionContext, which bumps last_activity
	// for what is not session activity.
	_ session.SessionGitContextWriter = (*ArchivedStore)(nil)

	// SessionExporter / SessionImporter — the session export/import RPC
	// seams (C-G5/C-G6).
	_ session.SessionExporter = (*ArchivedStore)(nil)
	_ session.SessionImporter = (*ArchivedStore)(nil)

	// ImportBindingWriter — the session.import binding-validation seam
	// (finding A-1). Probed by the daemon boot wiring
	// (internal/daemon/components_surfaces.go:2023,
	// wireSessionImportBindings). Without the forward the import-binding
	// validator is never installed on the hot store behind the facade, so
	// every imported project binding field is default-denied.
	_ session.ImportBindingWriter = (*ArchivedStore)(nil)

	// ArchiveSessionLister — probed by the session list handler
	// (internal/session/session.go, handleList) to union hot + archive
	// metadata.
	_ session.ArchiveSessionLister = (*ArchivedStore)(nil)

	// Durable turn/compaction leases (G-03) — probed by the agent chat path
	// (internal/agent/handler.go, sessionLeaseStore + compactionLeaseStore)
	// and the compaction lock (internal/services/session_service.go). Without
	// these forwards the facade hides the capability and every lease fix is
	// dormant on the production default store.
	_ sessionLeaseCapability    = (*ArchivedStore)(nil)
	_ compactionLeaseCapability = (*ArchivedStore)(nil)
)

// Capabilities production code probes for that this facade deliberately does
// NOT satisfy. Each exclusion is argued, not assumed; the pin test asserts the
// exclusion too, so forwarding one of them later is an explicit decision
// (add the assertion above and flip the case in capability_pin_test.go).
//
//   - session.OwnerStore (internal/services/session_service.go:46,
//     internal/comm/http/server.go:3418). Both probes are two-value and have a
//     documented in-process fallback (viewer filtering over List()). Forwarding
//     it would move viewer-scoped reads into SQL where ListForViewer /
//     GetForViewer carry NO archive fan-out: an owner's archived sessions would
//     become invisible on the scoped path while Get() still sees them. That is
//     a behavior change in the auth surface, outside the C-01/C-02 class.
//
//   - the row-ensure capability (internal/agent/handler.go:239
//     sessionRowEnsurer, probed on the message saver, which the daemon wires to
//     this facade — components_boot_runtime2.go "SetMessageSaver(c.SessionStore)").
//     EnsureSessionRow's mint branch keys on CONVERSATION id, and the facade's
//     locator is keyed by SESSION id: a blind forward would mint a fresh hot
//     row for a conversation that already lives in an archive, shadowing the
//     archived identity. A safe forward needs a conversation-id -> archive
//     lookup (a per-file scan today) plus a thaw-or-refuse policy; neither
//     exists, so the backstop stays a best-effort skip rather than a corrupting
//     forward.
//
//   - ListProjectScopes (internal/daemon/attention_rpc.go:61
//     sessionScopeLister). The daemon already resolves this one explicitly
//     through Components.sessionScopeSource(), which falls back to
//     SessionHotStore when the facade is installed — an existing, documented
//     call-site fix for exactly this class, so no facade forward is needed.

// ClearProjectRef implements session.ProjectRefClearer (C-01): project
// unregister and the auto-project sweep must not leave sessions pointing at a
// dead project id.
//
// It clears the HOT table only, and that is complete for every writable
// session: the facade creates sessions in the hot store, so anything a caller
// can still write to is hot-resident. Archive files are immutable snapshots —
// the facade exposes no archive write path at all — so an archived row keeps
// the project ref it was rolled over with. That residue is inert by design:
// readers resolve a session's project through the project manager and skip
// dangling ids (internal/services/session_service.go "dangling project ref"),
// and a thaw restores the snapshot as it was archived.
func (s *ArchivedStore) ClearProjectRef(ctx context.Context, projectID string) (int, error) {
	return s.hot.ClearProjectRef(ctx, projectID)
}

// RebindProjectRef implements session.ProjectRefRebinder: replay a recorded
// project-merge alias (duplicate id -> surviving id) onto the hot sessions
// table. Hot-only for the same reason as ClearProjectRef above — the facade
// creates sessions in the hot store, so every writable session is
// hot-resident, and archive files are immutable snapshots that keep the id
// they were rolled over with.
func (s *ArchivedStore) RebindProjectRef(ctx context.Context, oldProjectID, newProjectID string) (int, error) {
	return s.hot.RebindProjectRef(ctx, oldProjectID, newProjectID)
}

// CreateSession implements session.SessionCreator (C-02) so the
// session.CreateSession helper keeps the caller's session id instead of
// falling back to Create(name)'s random mint.
//
// New sessions are always hot-resident, so the create delegates to the hot
// store — after an archive guard: a caller-chosen id that names an
// archive-resident session is REFUSED (ErrArchivedReadOnly) rather than
// silently minting a second, hot row with the same id. Such a row would shadow
// the archived copy on every id-addressed read (Get checks hot first) and
// split one session's history across two stores. An empty id mints a fresh id
// in the hot store and can never collide with an archive.
func (s *ArchivedStore) CreateSession(ctx context.Context, p session.CreateParams) (session.Session, error) {
	if p.ID != "" {
		if err := s.guardWrite(p.ID); err != nil {
			return session.Session{}, err
		}
	}
	return s.hot.CreateSession(ctx, p)
}

// UpdateSessionGitContext implements session.SessionGitContextWriter: a boot
// backfill rewrite of detection_context that must not count as activity.
// Archived sessions are refused by the same guard every other facade write
// uses (the SetDetectionContext fallback refuses them identically).
func (s *ArchivedStore) UpdateSessionGitContext(ctx context.Context, sessionID string, dc *session.DetectionContext) error {
	if err := s.guardWrite(sessionID); err != nil {
		return err
	}
	return s.hot.UpdateSessionGitContext(ctx, sessionID, dc)
}

// prepareLeaseAccess resolves the archive guard for the lease capabilities
// (R3-03 / G-03). With AutoThaw on, an archive-resident id is THAWED into hot
// first — the same policy prepareMessageRead applies to message reads — so
// the first turn/resume on an archived session acquires a real lease on the
// thawed row instead of warning and running unleased. With AutoThaw off (or
// when the thaw fails) archived ids stay refused with ErrArchivedReadOnly, so
// no lock row is ever created for a dead snapshot.
func (s *ArchivedStore) prepareLeaseAccess(ctx context.Context, sessionID string) error {
	if !s.archivedReadOnly(sessionID) {
		return nil
	}
	if !s.opts.AutoThaw {
		return fmt.Errorf("%w: %s", ErrArchivedReadOnly, sessionID)
	}
	if err := s.Thaw(ctx, sessionID); err != nil {
		return fmt.Errorf("archive: auto-thaw %s: %w", sessionID, err)
	}
	if s.archivedReadOnly(sessionID) {
		return fmt.Errorf("%w: %s", ErrArchivedReadOnly, sessionID)
	}
	return nil
}

// AcquireLease implements the durable-lease capability (G-03): turn leases
// (C-G2) and the compaction lock must see the same store through the facade
// as through the hot store. An archive-resident id is refused with
// ErrArchivedReadOnly when AutoThaw is off; with AutoThaw on (the default) it
// is thawed first and the lease lands on the hot row (R3-03).
func (s *ArchivedStore) AcquireLease(ctx context.Context, sessionID, kind, holder string, ttl time.Duration) (session.ReleaseFunc, error) {
	if err := s.prepareLeaseAccess(ctx, sessionID); err != nil {
		return nil, err
	}
	return s.hot.AcquireLease(ctx, sessionID, kind, holder, ttl)
}

// LeaseHeldBy implements the durable-lease capability (G-03). Archive-resident
// ids follow the same AutoThaw policy as AcquireLease (R3-03): thaw on access
// when enabled, refuse with ErrArchivedReadOnly when disabled.
func (s *ArchivedStore) LeaseHeldBy(ctx context.Context, sessionID, kind string) (string, time.Time, bool, error) {
	if err := s.prepareLeaseAccess(ctx, sessionID); err != nil {
		return "", time.Time{}, false, err
	}
	return s.hot.LeaseHeldBy(ctx, sessionID, kind)
}

// RenewLease implements the durable-lease capability (G-03): the turn
// heartbeat renews through the facade. AutoThaw policy as AcquireLease.
func (s *ArchivedStore) RenewLease(ctx context.Context, sessionID, kind, holder string, ttl time.Duration) error {
	if err := s.prepareLeaseAccess(ctx, sessionID); err != nil {
		return err
	}
	return s.hot.RenewLease(ctx, sessionID, kind, holder, ttl)
}

// AcquireCompactionLease implements the compaction-lock capability (G-03):
// progressive compaction and out-of-band session compaction acquire the
// cross-kind lock through the facade. AutoThaw policy as AcquireLease.
func (s *ArchivedStore) AcquireCompactionLease(ctx context.Context, sessionID, holder string, ttl time.Duration) (session.ReleaseFunc, error) {
	if err := s.prepareLeaseAccess(ctx, sessionID); err != nil {
		return nil, err
	}
	return s.hot.AcquireCompactionLease(ctx, sessionID, holder, ttl)
}
