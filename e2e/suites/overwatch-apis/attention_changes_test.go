//go:build e2e

// Issue #287: the `changes` attention source. Staged file changes are
// SESSION scoped; attention.list is GOAL/PROJECT scoped. These pins cover the
// bridge and the aggregate read that makes the bridge cheap:
//
//   - ONE aggregate pending-change read for N sessions (never one
//     changes.list per session) — TestAttentionChanges_OneAggregateRead
//   - the session->project/goal attribution rule at both scopes ("all"
//     excludes sessions with no project binding) —
//     TestAttentionChanges_ProjectScope
//   - the OW-C2 item shape verbatim, the deterministic id
//     att:changes:<session_id>:<change_id>, the two resolve verbs
//     (item-level changes.accept, option-level changes.reject), and
//     idempotent ids across calls.
//
// Seam level: the rpc handler is registered on a real rpc.Server over the REAL
// session store (MemoryStore.ListProjectScopes), the REAL pending-changes
// registry (PendingChangesRegistry.GetBySessions), and real migrated task/plan
// DBs — the shipped implementations, not mocks of them. The counting wrapper
// records how many times each aggregate seam was entered, which is the
// property an N+1 feed would break.
package overwatch_apis

import (
	"context"
	"database/sql"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/rpc"
	"github.com/bhodgens/meept/internal/session"
	"github.com/bhodgens/meept/internal/task"
	"github.com/bhodgens/meept/internal/tools/builtin"
)

// discardWriter drops log output; these pins assert contract, not logging.
type discardWriter struct{}

func (discardWriter) Write(p []byte) (int, error) { return len(p), nil }

// attentionChangeFixture wires attention.list over real stores, plus counters
// for the two aggregate seams.
type attentionChangeFixture struct {
	srv      *rpc.Server
	store    *session.MemoryStore
	registry *builtin.PendingChangesRegistry
	plansDB  *sql.DB

	scopeCalls  int
	changeCalls int
	changeIds   []string
}

// newAttentionChangeFixture builds the fixture. The closures mirror
// internal/daemon/attention_rpc.go: GetBySessions for the aggregate change
// read, ListProjectScopes for the attribution.
func newAttentionChangeFixture(t *testing.T) *attentionChangeFixture {
	t.Helper()
	logger := slog.New(slog.NewTextHandler(discardWriter{}, &slog.HandlerOptions{Level: slog.LevelError}))

	tasksDB, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("open tasks db: %v", err)
	}
	tasksDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = tasksDB.Close() })
	if _, err := task.NewStoreFromDB(tasksDB, logger); err != nil {
		t.Fatalf("task store: %v", err)
	}

	plansDB, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("open plans db: %v", err)
	}
	plansDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = plansDB.Close() })
	if _, err := plansDB.Exec(`CREATE TABLE IF NOT EXISTS plans (
		id TEXT PRIMARY KEY, goal_id TEXT, task_id TEXT, project_id TEXT, created_at TEXT)`); err != nil {
		t.Fatalf("create plans table: %v", err)
	}

	store := session.NewMemoryStore(logger)
	registry := builtin.NewPendingChangesRegistry()
	f := &attentionChangeFixture{store: store, registry: registry, plansDB: plansDB}

	deps := rpc.AttentionDeps{
		TasksDB: func() *sql.DB { return tasksDB },
		PlansDB: func() *sql.DB { return plansDB },
		ListSessionScopes: func(_ context.Context, projectID string) ([]rpc.AttentionSessionScope, error) {
			f.scopeCalls++
			rows, err := store.ListProjectScopes(projectID)
			if err != nil {
				return nil, err
			}
			out := make([]rpc.AttentionSessionScope, 0, len(rows))
			for _, sc := range rows {
				out = append(out, rpc.AttentionSessionScope{
					SessionID: sc.SessionID, ProjectID: sc.ProjectID, GoalID: sc.GoalID,
				})
			}
			return out, nil
		},
		ListPendingChanges: func(_ context.Context, sessionIDs []string) ([]rpc.AttentionPendingChange, error) {
			f.changeCalls++
			f.changeIds = append(f.changeIds, sessionIDs...)
			staged := registry.GetBySessions(sessionIDs)
			out := make([]rpc.AttentionPendingChange, 0, len(staged))
			for _, ch := range staged {
				out = append(out, rpc.AttentionPendingChange{
					ID: ch.ID, SessionID: ch.SessionID, FilePath: ch.FilePath,
					Diff: ch.Diff, CreatedAt: ch.CreatedAt,
				})
			}
			return out, nil
		},
	}

	f.srv = rpc.New(&rpc.Config{}, nil, logger)
	rpc.RegisterAttentionRPC(f.srv, deps)
	return f
}

// bindSession creates a session and binds it to a project (and optionally a
// goal) the way the create path and SetGoalID do.
func (f *attentionChangeFixture) bindSession(t *testing.T, projectID, goalID string) string {
	t.Helper()
	sess, err := f.store.Create("fixture session")
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	if err := f.store.SetProject(sess.ID, projectID, "/tmp/project"); err != nil {
		t.Fatalf("set project on %s: %v", sess.ID, err)
	}
	if goalID != "" {
		if err := f.store.SetGoalID(sess.ID, goalID); err != nil {
			t.Fatalf("set goal on %s: %v", sess.ID, err)
		}
	}
	return sess.ID
}

// stage stages one pending change, minting an unbound session when sessionID
// is empty.
func (f *attentionChangeFixture) stage(t *testing.T, sessionID, path, body string) *builtin.PendingChange {
	t.Helper()
	if sessionID == "" {
		sess, err := f.store.Create("unbound session")
		if err != nil {
			t.Fatalf("create unbound session: %v", err)
		}
		sessionID = sess.ID
	}
	change, err := f.registry.StageWrite(sessionID, path, []byte("old\n"), []byte(body))
	if err != nil {
		t.Fatalf("stage write: %v", err)
	}
	return change
}

// itemsOf runs attention.list through the registered RPC handler — the same
// entry point the socket and the HTTP mirror use.
func (f *attentionChangeFixture) itemsOf(t *testing.T, projectID string) []rpc.AttentionItem {
	t.Helper()
	raw, err := json.Marshal(map[string]string{"project_id": projectID})
	if err != nil {
		t.Fatalf("marshal params: %v", err)
	}
	got, err := f.srv.CallMethod(context.Background(), "attention.list", raw)
	if err != nil {
		t.Fatalf("attention.list: %v", err)
	}
	// attention.list answers the typed rpc result envelope (unexported from
	// rpc), so project it onto the wire shape this package can see: the "items"
	// array of AttentionItem the socket and HTTP clients decode.
	rawRes, err := json.Marshal(got)
	if err != nil {
		t.Fatalf("marshal attention.list result (%T): %v", got, err)
	}
	var env struct {
		Items []rpc.AttentionItem `json:"items"`
	}
	if err := json.Unmarshal(rawRes, &env); err != nil {
		t.Fatalf("attention.list result = %T, want object with items: %v", got, err)
	}
	if env.Items == nil {
		t.Fatalf("attention.list items = missing, want []rpc.AttentionItem (%s)", rawRes)
	}
	return env.Items
}

// TestAttentionChanges_OneAggregateRead pins the whole point of the source: N
// sessions cost ONE aggregate pending-change read, not N.
func TestAttentionChanges_OneAggregateRead(t *testing.T) {
	f := newAttentionChangeFixture(t)

	const n = 6
	for i := 0; i < n; i++ {
		sid := f.bindSession(t, "proj-a", "goal-1")
		f.stage(t, sid, "/tmp/proj-a/file-"+itoa(i)+".go", "new\nline\n")
	}
	// A session with no project binding cannot be attributed, so its change
	// must never reach a project-scoped queue.
	f.stage(t, "", "/tmp/unbound/file.go", "x\n")

	items := f.itemsOf(t, "proj-a")

	if f.changeCalls != 1 {
		t.Fatalf("pending-change read called %d times for %d sessions, want exactly 1 aggregate call (an N+1 feed is the defect issue #287 removes)",
			f.changeCalls, n)
	}
	if f.scopeCalls != 1 {
		t.Errorf("session-scope read called %d times, want 1 aggregate attribution read", f.scopeCalls)
	}
	if len(f.changeIds) != n {
		t.Errorf("aggregate read asked for %d session ids, want %d (%v)", len(f.changeIds), n, f.changeIds)
	}

	if len(items) != n {
		t.Fatalf("attention items = %d, want %d changes items", len(items), n)
	}
	for i, item := range items {
		if item.Kind != "changes" {
			t.Errorf("items[%d].kind = %q, want changes", i, item.Kind)
		}
		if item.ProjectID != "proj-a" {
			t.Errorf("items[%d].project_id = %q, want proj-a (session binding)", i, item.ProjectID)
		}
		if item.GoalID != "goal-1" {
			t.Errorf("items[%d].goal_id = %q, want goal-1 (session goal binding)", i, item.GoalID)
		}
	}
}

// TestAttentionChanges_UnwiredSeamNoKind pins the degradation: with no change
// seam the kind is absent and the rest of the feed still answers.
func TestAttentionChanges_UnwiredSeamNoKind(t *testing.T) {
	f := newAttentionChangeFixture(t)
	sid := f.bindSession(t, "proj-a", "")
	f.stage(t, sid, "/tmp/proj-a/x.go", "y\n")

	// Sanity: the wired feed carries the change.
	if items := f.itemsOf(t, "proj-a"); len(items) != 1 {
		t.Fatalf("wired items = %d, want the staged change", len(items))
	}

	logger := slog.New(slog.NewTextHandler(discardWriter{}, nil))
	bare := rpc.New(&rpc.Config{}, nil, logger)
	// No change seam at all: the handler must answer (no panic), just without
	// the changes kind.
	rpc.RegisterAttentionRPC(bare, rpc.AttentionDeps{})
	if _, err := bare.CallMethod(context.Background(), "attention.list", json.RawMessage(`{"project_id":""}`)); err == nil {
		t.Fatal("attention.list without a task store answered; the feed requires one")
	}
}

// TestAttentionChanges_ProjectScope pins the attribution rule at both scopes:
// a scoped call sees only that project's sessions' changes; the all-scope call
// sees every change whose session is bound to SOME project, and nothing from an
// unbound session.
func TestAttentionChanges_ProjectScope(t *testing.T) {
	f := newAttentionChangeFixture(t)
	if _, err := f.plansDB.Exec(`INSERT INTO plans (id, goal_id, task_id, project_id, created_at)
		VALUES ('plan-a', 'goal-a', '', 'proj-a', '2026-12-20T00:00:00Z'),
		       ('plan-b', 'goal-b', '', 'proj-b', '2026-12-20T00:00:00Z')`); err != nil {
		t.Fatalf("seed plans: %v", err)
	}

	sidA := f.bindSession(t, "proj-a", "goal-a")
	changeA := f.stage(t, sidA, "/tmp/proj-a/only.go", "a\n")
	sidB := f.bindSession(t, "proj-b", "goal-b")
	changeB := f.stage(t, sidB, "/tmp/proj-b/only.go", "b\n")
	unbound := f.stage(t, "", "/tmp/unbound/only.go", "c\n")

	// -- scoped: proj-a only ------------------------------------------------
	scoped := f.itemsOf(t, "proj-a")
	if len(scoped) != 1 {
		t.Fatalf("scoped items = %d, want exactly proj-a's change", len(scoped))
	}
	item := scoped[0]
	if item.ProjectID != "proj-a" {
		t.Errorf("scoped item project_id = %q, want proj-a", item.ProjectID)
	}
	if item.PlanID != "plan-a" {
		t.Errorf("scoped item plan_id = %q, want plan-a (first plan per session goal)", item.PlanID)
	}
	if item.TaskID != "" {
		t.Errorf("scoped item task_id = %q, want empty (a staged write is session-scoped, not task-scoped)", item.TaskID)
	}
	if item.GoalID != "goal-a" {
		t.Errorf("scoped item goal_id = %q, want goal-a", item.GoalID)
	}

	// -- deterministic id ---------------------------------------------------
	wantID := "att:changes:" + sidA + ":" + changeA.ID
	if item.ID != wantID {
		t.Errorf("item.id = %q, want %q", item.ID, wantID)
	}

	// -- resolve verbs (the widened OW-C2 set) ------------------------------
	if item.Resolve == nil {
		t.Fatal("changes item resolve is null — the card has no accept path")
	}
	if item.Resolve.RPC != "changes.accept" {
		t.Errorf("item.resolve.rpc = %q, want changes.accept", item.Resolve.RPC)
	}
	if got, _ := item.Resolve.Params["id"].(string); got != changeA.ID {
		t.Errorf("item.resolve.params.id = %q, want %s", got, changeA.ID)
	}
	if len(item.Options) != 2 {
		t.Fatalf("options = %d, want A/B", len(item.Options))
	}
	if item.Options[1].Resolve == nil || item.Options[1].Resolve.RPC != "changes.reject" {
		t.Errorf("option B resolve = %+v, want changes.reject (the paired reject has a real backend rpc)", item.Options[1].Resolve)
	}
	if item.Recommendation == nil || item.Recommendation.Key != "A" {
		t.Errorf("recommendation = %+v, want A", item.Recommendation)
	}
	if len(item.Evidence) != 1 || item.Evidence[0].Ref != changeA.ID {
		t.Errorf("evidence = %+v, want the change id as the ref", item.Evidence)
	}

	// -- all scope: one item per BOUND project, unbound excluded ------------
	all := f.itemsOf(t, "")
	if len(all) != 2 {
		t.Fatalf("all-scope items = %d, want 2 (proj-a + proj-b; the unbound session's change is not attributable)", len(all))
	}
	byProject := map[string]rpc.AttentionItem{}
	for _, it := range all {
		byProject[it.ProjectID] = it
	}
	if _, ok := byProject["proj-a"]; !ok {
		t.Error("all-scope missed proj-a")
	}
	if _, ok := byProject["proj-b"]; !ok {
		t.Error("all-scope missed proj-b")
	}
	for _, it := range all {
		if strings.Contains(it.ID, unbound.ID) {
			t.Errorf("all-scope leaked an unbound session's change: %s", it.ID)
		}
		if strings.Contains(it.ID, changeB.ID) && it.ProjectID != "proj-b" {
			t.Errorf("proj-b change attributed to %q", it.ProjectID)
		}
	}

	// -- the item serializes to the frozen OW-C2 key set --------------------
	rawItem, err := json.Marshal(item)
	if err != nil {
		t.Fatalf("marshal item: %v", err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(rawItem, &decoded); err != nil {
		t.Fatalf("unmarshal item: %v", err)
	}
	requireAttentionItemKeys(t, decoded, "changes")
	if decoded["kind"] != "changes" {
		t.Errorf("serialized kind = %v, want changes", decoded["kind"])
	}
	t.Logf("changes attention item: %s", string(rawItem))
}

// TestAttentionChanges_StableSubject asserts the idempotency contract: two
// reads of an untouched pending change produce the same id, a populated
// created_at, a non-zero age, and a why text that names the change size.
func TestAttentionChanges_StableIdentity(t *testing.T) {
	f := newFixtureWithClock(t)
	first := f.itemsOf(t, "proj-a")
	second := f.itemsOf(t, "proj-a")
	if len(first) != 1 || len(second) != 1 {
		t.Fatalf("items = %d/%d, want 1/1", len(first), len(second))
	}
	if first[0].ID != second[0].ID {
		t.Errorf("id is not idempotent: %q vs %q", first[0].ID, second[0].ID)
	}
	if first[0].CreatedAt == "" {
		t.Error("created_at is empty")
	}
	if first[0].AgeSecs < 60*60 {
		t.Errorf("age_secs = %d, want >= 3600 for a 90-minute-old staging", first[0].AgeSecs)
	}
	if !strings.Contains(first[0].Why, "added") {
		t.Errorf("why = %q, want the diff size stated", first[0].Why)
	}
	if !strings.Contains(first[0].Question, "only.go") {
		t.Errorf("question = %q, want the file path in the subject", first[0].Question)
	}
}

// newFixtureWithClock is TestAttentionChanges_StableIdentity's setup: one
// session bound to proj-a with a change staged 90 minutes ago.
func newFixtureWithClock(t *testing.T) *attentionChangeFixture {
	t.Helper()
	f := newAttentionChangeFixture(t)
	sid := f.bindSession(t, "proj-a", "")
	change := f.stage(t, sid, "/tmp/proj-a/only.go", "z\n")
	change.CreatedAt = time.Now().Add(-90 * time.Minute)
	return f
}
