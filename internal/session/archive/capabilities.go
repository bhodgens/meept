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

	"github.com/bhodgens/meept/internal/session"
)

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
//   - the durable-lease capability (internal/agent/handler.go:85
//     sessionLeaseStore, internal/services/session_service.go:53). The facade
//     never forwarded it, so turn leases (C-G2) and the compaction lock are
//     dormant while aging is on. Forwarding it ARMS a concurrency control that
//     is currently inactive in production — a runtime behavior change that
//     needs its own review, not a drive-by capability addition.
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
