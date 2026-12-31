package archive_test

// Capability pin for the ArchivedStore facade (C-01 / C-02 class).
//
// The daemon wires Components.SessionStore to *archive.ArchivedStore whenever
// session aging is enabled, so every `store.(session.X)` probe made by the
// daemon, services, RPC and agent layers runs against the FACADE. The facade
// forwards a hand-written subset of the store's method set, so a capability
// only the hot store implements is invisible at runtime and the caller quietly
// degrades. This test PINS THE CLASS: it enumerates the capability interfaces
// production actually probes (with the call sites) and asserts, for each one,
// that
//
//	1. the REAL hot store (*session.SQLiteStore) satisfies it, and
//	2. the facade's satisfaction matches the intended status — satisfied for
//	   every capability production asserts without a fallback, deliberately
//	   NOT satisfied only where the exclusion is argued in capabilities.go.
//
// Rule (1) is the non-vacuity control: it proves the checker can answer true,
// so a broken forward shows up as "hot store yes, facade no" instead of the
// test passing because nothing was ever satisfied.
//
// Precedent: internal/queue/store_fail_attempt_test.go
// TestQueueExposesAttemptCapabilities pins the same defect shape for the job
// queue (a capability present on Store but hidden by the wrapper type).
//
// Adding a capability the daemon asserts on the session store: forward it on
// ArchivedStore, add the compile-time assertion in capabilities.go, and add a
// case here. Removing a forward fails the build (capabilities.go) and this
// test (case 2).

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/session"
	"github.com/bhodgens/meept/internal/session/archive"
)

// --- structural mirrors of production-local capability declarations --------
//
// These interfaces are declared in packages that import internal/session (and
// internal/session/archive), so this test cannot import their declarations
// without an import cycle. Each mirror below is a byte-for-byte copy of the
// authoritative declaration named in the case table; the pin's value is that
// it probes the SHAPE production probes, not where the shape lives.

// mirrors internal/daemon/goal_anchor_adapter.go sessionGetter
// (asserted at internal/daemon/components_lifecycle.go:1345).
type pinSessionGetter interface {
	Get(id string) *session.Session
	GetByConversationID(conversationID string) *session.Session
}

// mirrors internal/daemon/components_boot_session.go:45 sessionDBProvider
// (asserted at components_boot_session.go:156 for the projection cache).
type pinDBProvider interface {
	DB() *sql.DB
}

// mirrors internal/daemon/attention_rpc.go:61 sessionScopeLister
// (asserted at attention_rpc.go:72/75).
type pinScopeLister interface {
	ListProjectScopes(projectID string) ([]session.ProjectScope, error)
}

// mirrors internal/agent/handler.go:47 sessionEndReasonSetter
// (asserted at handler.go:59).
type pinEndReasonSetter interface {
	SetEndReason(ctx context.Context, sessionID, reason string) error
}

// mirrors internal/agent/handler.go:85 sessionLeaseStore
// (asserted at handler.go:1436) and internal/services/session_service.go:53
// (asserted at session_service.go:989).
type pinLeaseStore interface {
	AcquireLease(ctx context.Context, sessionID, kind, holder string, ttl time.Duration) (session.ReleaseFunc, error)
	LeaseHeldBy(ctx context.Context, sessionID, kind string) (holder string, expiresAt time.Time, ok bool, err error)
	RenewLease(ctx context.Context, sessionID, kind, holder string, ttl time.Duration) error
}

// mirrors internal/agent/handler.go:94 compactionLeaseStore
// (asserted at handler.go:319 on the agent loop's session store).
type pinCompactionLeaseStore interface {
	AcquireCompactionLease(ctx context.Context, sessionID, holder string, ttl time.Duration) (session.ReleaseFunc, error)
}

// mirrors internal/agent/handler.go:227 sessionToolCallSaver
// (asserted at handler.go:2405).
type pinToolCallSaver interface {
	SaveMessagesWithToolCalls(sessionID string, messages []session.Message, toolCalls map[int][]session.ToolCall) error
}

// mirrors internal/agent/handler.go:239 sessionRowEnsurer
// (asserted at handler.go:2314 on the message saver).
type pinRowEnsurer interface {
	EnsureSessionRow(conversationID string) (*session.Session, error)
}

// mirrors internal/agent/loop_types.go:41 sessionMessageReader
// (asserted at loop_wiring.go:179).
type pinMessageReader interface {
	GetMessages(sessionID string, offset, limit int) ([]session.Message, error)
}

// mirrors internal/agent/loop_wiring.go:205 sessionToolCallReader
// (asserted at loop_wiring.go:226).
type pinToolCallReader interface {
	GetToolCallsForMessages(messageIDs []int64) (map[int64][]session.ToolCall, error)
}

// mirrors internal/agent/loop_types.go:15 sessionStore
// (asserted at loop_wiring.go:166), which embeds the agent's
// SessionStoreReader (handler.go:34).
type pinAgentSessionStore interface {
	Get(id string) *session.Session
	GetByConversationID(conversationID string) *session.Session
	SaveMessages(sessionID string, messages []session.Message) error
	UpdateDesignation(sessionID string, status session.DesignationStatus, reason, priority string) error
	ClearDesignation(sessionID string) error
}

// pinListerControl is a shape-only implementor of session.ArchiveSessionLister,
// used as the pin's non-vacuity control for that facade-only capability.
type pinListerControl struct{}

func (pinListerControl) ListArchivedSessions(context.Context, []string, int) ([]*session.Session, error) {
	return nil, nil
}

// pinCapability is one capability interface production probes on the session
// store, the facade's intended status, and the sites that depend on it.
type pinCapability struct {
	name       string   // capability as production declares it
	declaredIn string   // authoritative declaration site
	probes     []string // production type assertions that depend on it
	want       bool     // should *archive.ArchivedStore satisfy it
	why        string   // for want=false: the argued exclusion + its resolution
	has        func(any) bool
	// control is a known implementor of the shape, used to prove the checker
	// can answer true. nil means the hot store (*session.SQLiteStore).
	control any
}

// TestArchivedStoreCapabilityPin enumerates the capability interfaces the
// production code asserts on the session store and pins the facade's status
// for each. A facade that silently drops a forward fails here with the call
// sites that break.
func TestArchivedStoreCapabilityPin(t *testing.T) {
	cases := []pinCapability{
		{
			name:       "session.Store",
			declaredIn: "internal/session/store.go:252",
			probes:     []string{"every Components.SessionStore consumer (baseline surface, C-H2)"},
			want:       true,
			has:        func(v any) bool { _, ok := v.(session.Store); return ok },
		},
		{
			// ProjectRefRebinder — the project-store git-identity merge replay
			// (finding M-6). Probed by ProjectManager.RepointMergedProjectSessions
			// at daemon boot (components_boot_session.go, after SetSessionStore).
			name:       "session.ProjectRefRebinder",
			declaredIn: "internal/session/store_project_git.go:131",
			probes: []string{
				"internal/project manager merge replay (RepointMergedProjectSessions, boot wiring)",
			},
			want: true,
			has:  func(v any) bool { _, ok := v.(session.ProjectRefRebinder); return ok },
		},
		{
			name:       "session.ProjectRefClearer",
			declaredIn: "internal/session/store_project_git.go:17",
			probes: []string{
				"internal/daemon/components_boot_session.go:672 (auto-project removed hook)",
				"internal/services/project_service.go:107 (project unregister)",
				"internal/rpc/projects.go:212 (project.unregister RPC)",
			},
			want: true,
			has:  func(v any) bool { _, ok := v.(session.ProjectRefClearer); return ok },
		},
		{
			name:       "session.SessionCreator",
			declaredIn: "internal/session/store.go:54",
			probes: []string{
				"internal/session/store.go CreateSession helper (st.(SessionCreator))",
				"internal/daemon/employee_chat_session.go:65 (standing employee session id)",
			},
			want: true,
			has:  func(v any) bool { _, ok := v.(session.SessionCreator); return ok },
		},
		{
			name:       "session.SessionGitContextWriter",
			declaredIn: "internal/session/store_project_git.go:28",
			probes:     []string{"internal/services/session_service.go:333 (boot git-context backfill)"},
			want:       true,
			has:        func(v any) bool { _, ok := v.(session.SessionGitContextWriter); return ok },
		},
		{
			name:       "session.SessionExporter",
			declaredIn: "internal/session/store_export.go:38",
			probes:     []string{"internal/session session export RPC (C-G5)"},
			want:       true,
			has:        func(v any) bool { _, ok := v.(session.SessionExporter); return ok },
		},
		{
			name:       "session.SessionImporter",
			declaredIn: "internal/session/store_import.go:55",
			probes:     []string{"internal/session session import RPC (C-G6)"},
			want:       true,
			has:        func(v any) bool { _, ok := v.(session.SessionImporter); return ok },
		},
		{
			name:       "session.ImportBindingWriter",
			declaredIn: "internal/session/store_import.go:689",
			probes:     []string{"internal/daemon/components_surfaces.go:2023 (wireSessionImportBindings, finding A-1)"},
			want:       true,
			has:        func(v any) bool { _, ok := v.(session.ImportBindingWriter); return ok },
		},
		{
			name:       "session.ArchiveSessionLister",
			declaredIn: "internal/session/session.go:2830",
			probes:     []string{"internal/session/session.go handleList (hot+archive list union)"},
			want:       true,
			has:        func(v any) bool { _, ok := v.(session.ArchiveSessionLister); return ok },
			// Facade-only capability: the hot store does NOT carry it (the
			// facade is the lister), so the control is a shape-compatible stub.
			control: pinListerControl{},
		},
		{
			name:       "session.EndReasonStore",
			declaredIn: "internal/session/lifecycle.go:248",
			probes:     []string{"internal/daemon/components_boot_session.go:230 (IdleReaper.SetEndReasonStore)"},
			want:       true,
			has:        func(v any) bool { _, ok := v.(session.EndReasonStore); return ok },
		},
		{
			name:       "sessionGetter (daemon)",
			declaredIn: "internal/daemon/goal_anchor_adapter.go:27",
			probes:     []string{"internal/daemon/components_lifecycle.go:1345"},
			want:       true,
			has:        func(v any) bool { _, ok := v.(pinSessionGetter); return ok },
		},
		{
			name:       "sessionDBProvider (daemon)",
			declaredIn: "internal/daemon/components_boot_session.go:45",
			probes:     []string{"internal/daemon/components_boot_session.go:156 (projection cache)"},
			want:       true,
			has:        func(v any) bool { _, ok := v.(pinDBProvider); return ok },
		},
		{
			name:       "sessionEndReasonSetter (agent)",
			declaredIn: "internal/agent/handler.go:47",
			probes:     []string{"internal/agent/handler.go:59 (markSessionEndReason)"},
			want:       true,
			has:        func(v any) bool { _, ok := v.(pinEndReasonSetter); return ok },
		},
		{
			name:       "sessionToolCallSaver (agent)",
			declaredIn: "internal/agent/handler.go:227",
			probes:     []string{"internal/agent/handler.go:2405"},
			want:       true,
			has:        func(v any) bool { _, ok := v.(pinToolCallSaver); return ok },
		},
		{
			name:       "sessionMessageReader (agent)",
			declaredIn: "internal/agent/loop_types.go:41",
			probes:     []string{"internal/agent/loop_wiring.go:179"},
			want:       true,
			has:        func(v any) bool { _, ok := v.(pinMessageReader); return ok },
		},
		{
			name:       "sessionToolCallReader (agent)",
			declaredIn: "internal/agent/loop_wiring.go:205",
			probes:     []string{"internal/agent/loop_wiring.go:226"},
			want:       true,
			has:        func(v any) bool { _, ok := v.(pinToolCallReader); return ok },
		},
		{
			name:       "sessionStore (agent loop)",
			declaredIn: "internal/agent/loop_types.go:15",
			probes:     []string{"internal/agent/loop_wiring.go:166"},
			want:       true,
			has:        func(v any) bool { _, ok := v.(pinAgentSessionStore); return ok },
		},

		// --- deliberately NOT satisfied on the facade ------------------------
		{
			name:       "session.OwnerStore",
			declaredIn: "internal/session/owner_store.go:81",
			probes: []string{
				"internal/services/session_service.go:46 (ownerStore(): two-value, nil-tolerant)",
				"internal/comm/http/server.go:3418 (two-value, falls back)",
			},
			want: false,
			why: "forwarding would move viewer filtering into ListForViewer/GetForViewer, " +
				"which carry no archive fan-out: an owner's archived sessions would vanish from " +
				"the scoped path while Get() still sees them. The in-process fallback is the " +
				"documented, consistent path. See capabilities.go.",
			has: func(v any) bool { _, ok := v.(session.OwnerStore); return ok },
		},
		{
			name:       "sessionLeaseStore (agent/services)",
			declaredIn: "internal/agent/handler.go:85 / internal/services/session_service.go:53",
			probes: []string{
				"internal/agent/handler.go:1436 (turn lease, C-G2)",
				"internal/services/session_service.go:989 (compaction lease)",
			},
			want: true,
			has:  func(v any) bool { _, ok := v.(pinLeaseStore); return ok },
		},
		{
			name:       "compactionLeaseStore (agent loop)",
			declaredIn: "internal/agent/handler.go:94",
			probes:     []string{"internal/agent/handler.go:319 (progressive compaction lock)"},
			want:       true,
			has:        func(v any) bool { _, ok := v.(pinCompactionLeaseStore); return ok },
		},
		{
			name:       "sessionRowEnsurer (agent)",
			declaredIn: "internal/agent/handler.go:239",
			probes:     []string{"internal/agent/handler.go:2314, on the message saver the daemon wires to the facade (components_boot_runtime2.go SetMessageSaver(c.SessionStore))"},
			want:       false,
			why: "EnsureSessionRow's mint branch keys on CONVERSATION id while the facade's locator " +
				"is SESSION-id keyed: a blind forward would mint a hot row for a conversation that " +
				"already lives in an archive and shadow the archived identity. Needs a " +
				"conversation-id -> archive lookup and a thaw-or-refuse policy. See capabilities.go.",
			has: func(v any) bool { _, ok := v.(pinRowEnsurer); return ok },
		},
		{
			name:       "sessionScopeLister (daemon)",
			declaredIn: "internal/daemon/attention_rpc.go:61",
			probes:     []string{"internal/daemon/attention_rpc.go:72/75"},
			want:       false,
			why: "resolved at the CALL SITE: Components.sessionScopeSource() falls back to " +
				"SessionHotStore when the facade is installed. Existing, documented fix for " +
				"this class; no facade forward needed.",
			has: func(v any) bool { _, ok := v.(pinScopeLister); return ok },
		},
	}

	// The real hot store the facade wraps, and the facade itself. Typed nils
	// are enough: interface satisfaction is a method-set question.
	var hot any = (*session.SQLiteStore)(nil)
	var facade any = (*archive.ArchivedStore)(nil)

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Control: the capability exists on a real implementor. Without this
			// a typo'd mirror would make both assertions false and the case
			// could never distinguish a working forward from a broken one.
			control := tc.control
			if control == nil {
				control = hot
			}
			if !tc.has(control) {
				t.Fatalf("the control implementor does not satisfy %s (declared %s): "+
					"the pin's mirror of the production shape is wrong, so the facade result "+
					"below would be meaningless", tc.name, tc.declaredIn)
			}
			if got := tc.has(facade); got != tc.want {
				if tc.want {
					t.Errorf("*archive.ArchivedStore does NOT satisfy %s (declared %s).\n"+
						"The hot store does, so every one of these production probes silently "+
						"fails and the caller degrades:\n  %v\n"+
						"Fix: forward the capability on ArchivedStore and keep the compile-time "+
						"assertion in internal/session/archive/capabilities.go.",
						tc.name, tc.declaredIn, tc.probes)
				} else {
					t.Errorf("*archive.ArchivedStore NOW satisfies %s, which this pin records as "+
						"deliberately excluded.\nWhy it was excluded: %s\n"+
						"If the forward is intentional, move the case to want=true and add the "+
						"compile-time assertion in capabilities.go.", tc.name, tc.why)
				}
			}
		})
	}
}
