package services

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/project"
	"github.com/bhodgens/meept/internal/session"
)

// newTestSessionService constructs a SessionService backed by an in-memory
// session store for unit testing.
func newTestSessionService(t *testing.T) *SessionService {
	t.Helper()
	store := session.NewMemoryStore(slog.New(slog.DiscardHandler))
	return NewSessionService(store)
}

func TestSessionServiceArchiveSession(t *testing.T) {
	svc := newTestSessionService(t)

	sess, err := svc.CreateSession(context.Background(), CreateSessionRequest{Name: "to-archive"})
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}

	if err := svc.ArchiveSession(context.Background(), ArchiveSessionRequest{ID: sess.ID, Archived: true}); err != nil {
		t.Fatalf("ArchiveSession: %v", err)
	}

	got, err := svc.GetSession(context.Background(), GetSessionRequest{ID: sess.ID})
	if err != nil {
		t.Fatalf("GetSession: %v", err)
	}
	if !got.Archived {
		t.Fatalf("expected Archived=true, got false")
	}

	// Unarchive round-trip
	if err := svc.ArchiveSession(context.Background(), ArchiveSessionRequest{ID: sess.ID, Archived: false}); err != nil {
		t.Fatalf("ArchiveSession unarchive: %v", err)
	}
	got, _ = svc.GetSession(context.Background(), GetSessionRequest{ID: sess.ID})
	if got.Archived {
		t.Fatalf("expected Archived=false after unarchive, got true")
	}
}

func TestSessionServiceArchiveSession_NotFound(t *testing.T) {
	svc := newTestSessionService(t)

	err := svc.ArchiveSession(context.Background(), ArchiveSessionRequest{ID: "nonexistent", Archived: true})
	if err == nil {
		t.Fatalf("expected error for nonexistent session, got nil")
	}
	// Verify it maps to ErrNotFound for HTTP 404 handling.
	if !isServiceError(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound mapping, got: %v", err)
	}
}

func TestSessionServiceArchiveSession_InvalidInput(t *testing.T) {
	svc := newTestSessionService(t)

	err := svc.ArchiveSession(context.Background(), ArchiveSessionRequest{ID: "", Archived: true})
	if err == nil {
		t.Fatalf("expected error for empty ID, got nil")
	}
	if !isServiceError(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput mapping, got: %v", err)
	}
}

// isServiceError reports whether err is a *ServiceError wrapping target via
// errors.Is. This avoids duplicating error-text checks across tests.
func isServiceError(err, target error) bool {
	var se *ServiceError
	if !errors.As(err, &se) {
		return false
	}
	return errors.Is(se, target)
}

func newTestProjectManager(t *testing.T) *project.ProjectManager {
	t.Helper()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "test.db")
	store, err := project.NewStore(dbPath, nil)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	t.Cleanup(func() { store.Close() })

	cfg := config.ProjectsConfig{
		BaseDir:       filepath.Join(dir, "projects"),
		DefaultBranch: "main",
	}
	if err := os.MkdirAll(cfg.BaseDir, 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	return project.NewProjectManager(store, nil, cfg, nil)
}

// TestCreateSession_DoesNotInheritActiveProject: sessions are scoped
// PER-SESSION, so an active project must NOT leak into a session created
// without a project_id or a client CWD. The session is left unbound.
func TestCreateSession_DoesNotInheritActiveProject(t *testing.T) {
	sessionStore := session.NewMemoryStore(nil)
	pm := newTestProjectManager(t)
	ctx := context.Background()

	// Create an active project — it must not be inherited.
	activeProj, err := pm.EnsureDefault(ctx)
	if err != nil {
		t.Fatalf("EnsureDefault: %v", err)
	}

	svc := NewSessionService(sessionStore)
	svc.SetProjectManager(pm)

	sess, err := svc.CreateSession(ctx, CreateSessionRequest{Name: "test"})
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	if sess.ProjectID != "" {
		t.Errorf("ProjectID = %q, want empty (no active-project fallback)", sess.ProjectID)
	}
	if sess.ProjectPath != "" {
		t.Errorf("ProjectPath = %q, want empty (no active-project fallback)", sess.ProjectPath)
	}
	if _, src := session.ResolveWorkingDir(sess); src != session.WorkingDirFromNone {
		t.Errorf("ResolveWorkingDir source = %q, want none", src)
	}
	// The active project still exists and is untouched.
	still, err := pm.GetActive(ctx)
	if err != nil || still == nil {
		t.Fatalf("GetActive: %v %v", still, err)
	}
	if still.ID != activeProj.ID {
		t.Errorf("active project changed: %q -> %q", activeProj.ID, still.ID)
	}
}

// TestCreateSession_BindsDetectionCWD: the client CWD is resolved into a
// project and bound to that session only.
func TestCreateSession_BindsDetectionCWD(t *testing.T) {
	sessionStore := session.NewMemoryStore(nil)
	pm := newTestProjectManager(t)
	ctx := context.Background()
	dir := t.TempDir()

	svc := NewSessionService(sessionStore)
	svc.SetProjectManager(pm)

	sess, err := svc.CreateSession(ctx, CreateSessionRequest{
		Name:             "cwd-bound",
		DetectionContext: &session.DetectionContext{CWD: dir},
	})
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	if sess.ProjectID == "" || sess.ProjectPath == "" {
		t.Fatalf("expected the CWD to bind a project, got id=%q path=%q", sess.ProjectID, sess.ProjectPath)
	}
	if got, src := session.ResolveWorkingDir(sess); got != sess.ProjectPath || src != session.WorkingDirFromProject {
		t.Errorf("ResolveWorkingDir() = (%q, %q), want the bound project %q", got, src, sess.ProjectPath)
	}
	// The detection context was persisted too, so the CWD survives a restart.
	if sess.DetectionContext == nil || sess.DetectionContext.CWD != dir {
		t.Errorf("DetectionContext = %+v, want CWD %q", sess.DetectionContext, dir)
	}
	reloaded, _ := svc.GetSession(ctx, GetSessionRequest{ID: sess.ID})
	if reloaded == nil || reloaded.DetectionContext == nil || reloaded.DetectionContext.CWD != dir {
		t.Errorf("reloaded session lost its detection CWD: %+v", reloaded)
	}
}

// TestCreateSession_PerSessionProjectIsolation: two sessions created with
// different explicit projects each resolve their own project.
func TestCreateSession_PerSessionProjectIsolation(t *testing.T) {
	sessionStore := session.NewMemoryStore(nil)
	pm := newTestProjectManager(t)
	ctx := context.Background()

	projA, err := pm.CreateOrResolve(ctx, t.TempDir())
	if err != nil {
		t.Fatalf("CreateOrResolve A: %v", err)
	}
	projB, err := pm.CreateOrResolve(ctx, t.TempDir())
	if err != nil {
		t.Fatalf("CreateOrResolve B: %v", err)
	}

	svc := NewSessionService(sessionStore)
	svc.SetProjectManager(pm)

	sessA, err := svc.CreateSession(ctx, CreateSessionRequest{Name: "a", ProjectID: projA.ID})
	if err != nil {
		t.Fatalf("CreateSession A: %v", err)
	}
	sessB, err := svc.CreateSession(ctx, CreateSessionRequest{Name: "b", ProjectID: projB.ID})
	if err != nil {
		t.Fatalf("CreateSession B: %v", err)
	}
	if sessA.ProjectPath != projA.LocalPath {
		t.Errorf("session A path = %q, want %q", sessA.ProjectPath, projA.LocalPath)
	}
	if sessB.ProjectPath != projB.LocalPath {
		t.Errorf("session B path = %q, want %q", sessB.ProjectPath, projB.LocalPath)
	}
	if sessA.ProjectPath == sessB.ProjectPath {
		t.Error("sessions bound to different projects must not share a path")
	}
}

func TestCreateSession_UnboundWhenNoneActive(t *testing.T) {
	sessionStore := session.NewMemoryStore(nil)
	pm := newTestProjectManager(t)
	ctx := context.Background()

	// No active project yet.
	svc := NewSessionService(sessionStore)
	svc.SetProjectManager(pm)

	// Create a session — should NOT auto-create a synthetic default project.
	// The session is left unbound; the caller binds a project later.
	sess, err := svc.CreateSession(ctx, CreateSessionRequest{Name: "test"})
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	if sess.ProjectID != "" {
		t.Errorf("ProjectID should be empty when no active project, got %q", sess.ProjectID)
	}
	if sess.ProjectPath != "" {
		t.Errorf("ProjectPath should be empty when no active project, got %q", sess.ProjectPath)
	}
}

func TestCreateSession_NilProjectManager(t *testing.T) {
	// SessionService without a project manager should still create sessions.
	store := session.NewMemoryStore(nil)
	svc := NewSessionService(store)
	// Do NOT call SetProjectManager — pm stays nil.

	sess, err := svc.CreateSession(context.Background(), CreateSessionRequest{Name: "no-pm"})
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	if sess.ProjectID != "" {
		t.Errorf("expected empty ProjectID, got %q", sess.ProjectID)
	}
}

func TestSetProjectManager_NilGuard(t *testing.T) {
	svc := NewSessionService(session.NewMemoryStore(nil))
	// SetProjectManager(nil) should be a no-op.
	svc.SetProjectManager(nil)
	if svc.pm != nil {
		t.Error("expected nil pm after SetProjectManager(nil)")
	}
}

// failingProjectResolver implements ProjectResolver but always returns an error.
type failingProjectResolver struct{}

func (failingProjectResolver) EnsureDefault(ctx context.Context) (*project.Project, error) {
	return nil, errors.New("simulated failure")
}
func (failingProjectResolver) GetActive(ctx context.Context) (*project.Project, error) {
	return nil, errors.New("simulated failure")
}
func (failingProjectResolver) Get(ctx context.Context, id string) (*project.Project, error) {
	return nil, errors.New("simulated failure")
}
func (failingProjectResolver) CreateOrResolve(ctx context.Context, arg string) (*project.Project, error) {
	return nil, errors.New("simulated failure")
}

func TestCreateSession_ResolverFailuresLeaveSessionUnbound(t *testing.T) {
	// When every project-resolution call fails, CreateSession must still
	// succeed: the session is left unbound (never a global fallback) and the
	// error is logged, not propagated.
	sessionStore := session.NewMemoryStore(nil)
	svc := NewSessionService(sessionStore)
	svc.SetProjectManager(failingProjectResolver{})

	sess, err := svc.CreateSession(context.Background(), CreateSessionRequest{Name: "test"})
	if err != nil {
		t.Fatalf("CreateSession should not fail on resolver error: %v", err)
	}
	if sess == nil || sess.ID == "" {
		t.Error("expected valid session")
	}
	if sess.ProjectID != "" {
		t.Errorf("expected empty ProjectID on resolver failure, got %q", sess.ProjectID)
	}
}

func TestCreateSession_ResolverFailureStillPersistsDetectionCWD(t *testing.T) {
	// A failed CWD->project resolution must NOT lose the client CWD: the
	// detection context is persisted regardless, so the session still
	// resolves its directory at turn time (including after a restart).
	sessionStore := session.NewMemoryStore(nil)
	svc := NewSessionService(sessionStore)
	svc.SetProjectManager(failingProjectResolver{})

	sess, err := svc.CreateSession(context.Background(), CreateSessionRequest{
		Name:             "cwd-only",
		DetectionContext: &session.DetectionContext{CWD: "/tmp/cwd-only"},
	})
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	if sess.ProjectPath != "" {
		t.Errorf("expected no project binding, got %q", sess.ProjectPath)
	}
	if dir, src := session.ResolveWorkingDir(sess); dir != "/tmp/cwd-only" || src != session.WorkingDirFromDetection {
		t.Errorf("ResolveWorkingDir() = (%q, %q), want the detection CWD", dir, src)
	}
}

// --- session-origin-views leaf 03: service filter + stamp plumbing --------

// TestSessionServiceList_OriginAnyFilter pins ListSessionsRequest.OriginAny:
// nil/empty = ALL rows in the legacy order; a set allow-list narrows, ANDing
// with designation/limit rather than overriding them.
func TestSessionServiceList_OriginAnyFilter(t *testing.T) {
	ctx := context.Background()
	store := session.NewMemoryStore(slog.New(slog.DiscardHandler))
	svc := NewSessionService(store)

	mk := func(name, origin string) {
		sess, err := svc.CreateSession(ctx, CreateSessionRequest{Name: name, Origin: origin})
		if err != nil {
			t.Fatalf("CreateSession %s: %v", name, err)
		}
		// MemoryStore.List drops response-less sessions (pre-existing
		// semantics) — seed an assistant message so rows are listable.
		if err := store.SaveMessages(sess.ID, []session.Message{
			{Role: "assistant", Content: "ok", EntryType: "message", BranchID: "main"},
		}); err != nil {
			t.Fatalf("SaveMessages: %v", err)
		}
	}
	mk("gui-a", session.OriginGUI)
	mk("cli-b", session.OriginCLI)
	mk("legacy-c", "")

	names := func(rows []*session.Session) map[string]bool {
		out := map[string]bool{}
		for _, r := range rows {
			out[r.Name] = true
		}
		return out
	}

	all, err := svc.List(ctx, ListSessionsRequest{})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if got := names(all); !got["gui-a"] || !got["cli-b"] || !got["legacy-c"] {
		t.Errorf("absent OriginAny must list ALL, got %v", got)
	}

	filtered, err := svc.List(ctx, ListSessionsRequest{OriginAny: []string{session.OriginGUI}})
	if err != nil {
		t.Fatalf("List origin_any=[gui]: %v", err)
	}
	if got := names(filtered); !got["gui-a"] || got["cli-b"] || got["legacy-c"] {
		t.Errorf("OriginAny=[gui] = %v, want only gui-a", got)
	}

	// Filter ANDs with limit: newest-first order preserved, capped.
	capped, err := svc.List(ctx, ListSessionsRequest{OriginAny: []string{session.OriginGUI, session.OriginCLI}, Limit: 1})
	if err != nil {
		t.Fatalf("List filtered+limit: %v", err)
	}
	if len(capped) != 1 || (capped[0].Name != "cli-b" && capped[0].Name != "gui-a") {
		t.Errorf("filter+limit = %v, want exactly one of the two stamped rows", names(capped))
	}
}

// TestSessionServiceCreateSession_OriginStamp pins the create-path stamp:
// CreateSessionRequest.Origin reaches the store row on the plain-Create
// path (SetOrigin) and the CreateForOwner path (INSERT).
func TestSessionServiceCreateSession_OriginStamp(t *testing.T) {
	ctx := context.Background()
	store := session.NewMemoryStore(slog.New(slog.DiscardHandler))
	svc := NewSessionService(store)

	sess, err := svc.CreateSession(ctx, CreateSessionRequest{Name: "stamped", Origin: session.OriginGUI})
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	if sess.Origin != session.OriginGUI {
		t.Errorf("response row Origin = %q, want %q", sess.Origin, session.OriginGUI)
	}
	if got := store.Get(sess.ID); got == nil || got.Origin != session.OriginGUI {
		t.Errorf("store row Origin = %+v, want stamped %q", got, session.OriginGUI)
	}

	// Owner path rides CreateForOwner (Origin at INSERT).
	owned, err := svc.CreateSession(ctx, CreateSessionRequest{Name: "owned", OwnerID: "user-x", Origin: session.OriginCLI})
	if err != nil {
		t.Fatalf("CreateSession owner: %v", err)
	}
	if owned.Origin != session.OriginCLI {
		t.Errorf("owner row Origin = %q, want %q", owned.Origin, session.OriginCLI)
	}

	// Empty Origin stays unstamped (legacy identity).
	plain, err := svc.CreateSession(ctx, CreateSessionRequest{Name: "plain"})
	if err != nil {
		t.Fatalf("CreateSession plain: %v", err)
	}
	if plain.Origin != "" {
		t.Errorf("origin-less create stamped %q, want \"\"", plain.Origin)
	}
}

func TestLeaseCompactionServiceRefusesDuringTurn(t *testing.T) {
	ctx := context.Background()
	store, err := session.NewSQLiteStore(filepath.Join(t.TempDir(), "sessions.db"), slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("NewSQLiteStore: %v", err)
	}
	defer store.Close()
	svc := NewSessionService(store)
	sess, err := svc.CreateSession(ctx, CreateSessionRequest{Name: "compact-lease"})
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}

	relTurn, err := store.AcquireLease(ctx, sess.ID, session.LeaseKindTurn, "4242:inst-test", session.DefaultLeaseTTL)
	if err != nil {
		t.Fatalf("AcquireLease(turn): %v", err)
	}

	_, err = svc.CompactSession(ctx, CompactSessionRequest{ID: sess.ID})
	var held *session.ErrLeaseHeld
	if !errors.As(err, &held) {
		t.Fatalf("CompactSession during active turn = %v, want *session.ErrLeaseHeld", err)
	}
	if held.Holder != "4242:inst-test" {
		t.Errorf("ErrLeaseHeld.Holder = %q, want 4242:inst-test", held.Holder)
	}

	relTurn()
	// After the turn lease releases, compaction passes the lease gate (this
	// session has no leaf message, so the handler's next error is the
	// no-message validation, never ErrLeaseHeld) and releases its own lease.
	_, err = svc.CompactSession(ctx, CompactSessionRequest{ID: sess.ID})
	if errors.As(err, &held) {
		t.Fatalf("CompactSession after turn release = %v, still refused by lease", err)
	}
	if holder, _, ok, lerr := store.LeaseHeldBy(ctx, sess.ID, session.LeaseKindCompaction); lerr != nil || ok {
		t.Fatalf("compaction lease still held after CompactSession: holder=%q ok=%v err=%v", holder, ok, lerr)
	}
}

// TestSessionServiceList_EndReasonFilter pins ListSessionsRequest.EndReason:
// absent = ALL rows; a set enum value narrows to an exact end_reason match
// (consistent with RPC session.list); unknown values are rejected.
func TestSessionServiceList_EndReasonFilter(t *testing.T) {
	ctx := context.Background()
	store := session.NewMemoryStore(slog.New(slog.DiscardHandler))
	svc := NewSessionService(store)

	mk := func(name string) *session.Session {
		sess, err := svc.CreateSession(ctx, CreateSessionRequest{Name: name})
		if err != nil {
			t.Fatalf("CreateSession %s: %v", name, err)
		}
		if err := store.SaveMessages(sess.ID, []session.Message{
			{Role: "assistant", Content: "ok", EntryType: "message", BranchID: "main"},
		}); err != nil {
			t.Fatalf("SaveMessages(%s): %v", name, err)
		}
		return sess
	}
	archived := mk("end-archived")
	closed := mk("end-closed")
	mk("end-open")
	if err := store.SetEndReason(ctx, archived.ID, session.EndReasonArchive); err != nil {
		t.Fatalf("SetEndReason(archive): %v", err)
	}
	if err := store.SetEndReason(ctx, closed.ID, session.EndReasonCLIClose); err != nil {
		t.Fatalf("SetEndReason(cli_close): %v", err)
	}

	names := func(rows []*session.Session) map[string]bool {
		out := map[string]bool{}
		for _, r := range rows {
			out[r.Name] = true
		}
		return out
	}

	all, err := svc.List(ctx, ListSessionsRequest{})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if got := names(all); !got["end-archived"] || !got["end-closed"] || !got["end-open"] {
		t.Errorf("absent EndReason must list ALL, got %v", got)
	}

	gotArchive, err := svc.List(ctx, ListSessionsRequest{EndReason: session.EndReasonArchive})
	if err != nil {
		t.Fatalf("List end_reason=archive: %v", err)
	}
	if got := names(gotArchive); len(got) != 1 || !got["end-archived"] {
		t.Errorf("EndReason=archive = %v, want only end-archived", got)
	}

	gotClosed, err := svc.List(ctx, ListSessionsRequest{EndReason: session.EndReasonCLIClose})
	if err != nil {
		t.Fatalf("List end_reason=cli_close: %v", err)
	}
	if got := names(gotClosed); len(got) != 1 || !got["end-closed"] {
		t.Errorf("EndReason=cli_close = %v, want only end-closed", got)
	}

	if _, err := svc.List(ctx, ListSessionsRequest{EndReason: "nonsense"}); err == nil {
		t.Fatal("List with an unknown end_reason returned nil error, want validation error")
	}
}

// TestForkSession_ViewerRefusal pins contract C2 (fork audit gap G3): the
// viewable fork entry point refuses a session the viewer cannot read with the
// same ErrNotFound a missing session produces (no existence oracle), while the
// owner and the legacy nil viewer fork normally. ForkSessionViewable must exist
// on SessionService (compile RED until 02-fork-auth).
func TestForkSession_ViewerRefusal(t *testing.T) {
	svc := NewSessionService(newOwnerServiceTestStore(t))
	ctx := context.Background()

	owned, err := svc.CreateSession(ctx, CreateSessionRequest{Name: "fork-viewer-owned", OwnerID: "user-a"})
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	if err := svc.store.SaveMessages(owned.ID, []session.Message{{
		Role:      "user",
		Content:   "fork me",
		Timestamp: time.Now().UTC(),
		EntryType: "message",
		BranchID:  "main",
	}}); err != nil {
		t.Fatalf("SaveMessages: %v", err)
	}
	msgs, err := svc.store.GetMessages(owned.ID, 0, 10)
	if err != nil || len(msgs) != 1 {
		t.Fatalf("GetMessages = (%d, %v), want 1, nil", len(msgs), err)
	}
	req := ForkSessionRequest{SessionID: owned.ID, FromMessageID: msgs[0].ID, Name: "viewer fork"}

	before, err := svc.store.List()
	if err != nil {
		t.Fatalf("List: %v", err)
	}

	// A viewer who does not own the session is refused with ErrNotFound.
	if got, err := svc.ForkSessionViewable(ctx, req, session.NewViewer("user-b")); err == nil {
		t.Fatalf("viewer B forked user A's session: %v", got)
	} else if !isServiceError(err, ErrNotFound) {
		t.Fatalf("refusal error = %v, want wrapped ErrNotFound", err)
	}
	after, err := svc.store.List()
	if err != nil {
		t.Fatalf("List(after refusal): %v", err)
	}
	if len(after) != len(before) {
		t.Errorf("refused fork created a session: before=%d after=%d", len(before), len(after))
	}

	// Owner forks normally.
	ownerFork, err := svc.ForkSessionViewable(ctx, req, session.NewViewer("user-a"))
	if err != nil || ownerFork == nil {
		t.Fatalf("owner ForkSessionViewable = (%v, %v), want a fork", ownerFork, err)
	}
	// Legacy nil viewer (single-user mode) stays allowed.
	legacyFork, err := svc.ForkSessionViewable(ctx, req, nil)
	if err != nil || legacyFork == nil {
		t.Fatalf("nil-viewer ForkSessionViewable = (%v, %v), want a fork", legacyFork, err)
	}
	// Unknown session is ErrNotFound for any viewer.
	missing := ForkSessionRequest{SessionID: "session-never-existed", FromMessageID: msgs[0].ID}
	if _, err := svc.ForkSessionViewable(ctx, missing, session.NewViewer("user-a")); err == nil {
		t.Error("ForkSessionViewable on a missing session returned nil error")
	} else if !isServiceError(err, ErrNotFound) {
		t.Errorf("missing-session error = %v, want wrapped ErrNotFound", err)
	}
}
