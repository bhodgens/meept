package daemon

// attention_park_parity_test.go — #262 gate-approval backend parity.
//
// The gate parker's persistence rides ONE of two shapes depending on
// [parking] queue_backend (the C-A1 seam is REPLACE, never mirror):
//
//	flag off (default): parks.db rows   (SQLiteParkStore, ReadOwned)
//	flag on:             parked_turn jobs rows (QueueParkBackend)
//
// registerAttentionRPC's ListParkedGates closure must therefore enumerate
// BOTH shapes (merging, dedup on the C5 identity gate_kind|gate_id), so the
// attention feed's gate_approval kind surfaces identically under both
// backends. Before #262 the closure read only the store: with the flag on
// the parker wrote jobs rows, the store stayed empty, and the kind
// silently degraded to absent.
//
// These tests drive the REAL wiring function (registerAttentionRPC) over
// REAL stores — the same parity contract the park seam's own gate
// (internal/agent/park_queue_gate_test.go) pins one layer down.

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/agent"
	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/internal/queue"
	"github.com/bhodgens/meept/internal/rpc"
	"github.com/bhodgens/meept/internal/task"
)

// parityGateRecord encodes a goal-kind GateParkData into a ParkedTurnRecord
// exactly the way gateTurnToRecord does (Class=FailureNone, agent "gate",
// far-future resume). Used to seed BOTH backends with the same logical row.
func parityGateRecord(t *testing.T, gateID string, requestedAt time.Time) agent.ParkedTurnRecord {
	t.Helper()
	raw, err := json.Marshal(agent.GateParkData{
		GateKind:    "goal",
		GateID:      gateID,
		SessionID:   "session-parity",
		TurnReentry: map[string]any{"goal_id": gateID},
		RequestedAt: requestedAt,
	})
	if err != nil {
		t.Fatalf("marshal gate park payload: %v", err)
	}
	return agent.ParkedTurnRecord{
		ConversationID: "session-parity",
		SessionID:      "session-parity",
		AgentID:        "gate",
		Class:          llm.FailureNone,
		ResumeAt:       requestedAt.Add(365 * 24 * time.Hour), // far future: never expired
		TurnPayload:    raw,
		Owner:          agent.ParkOwnerGate,
	}
}

// parityTestLogger silences wiring logs during the parity tests (the
// daemon package has no shared discard logger of its own).
func parityTestLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

// parityComponents assembles the minimal Components the attention wiring
// reads, mirroring the daemon's construction path: with queueMode the flag
// is on and a PersistentQueue is wired, so c.parkQueueBackend(...) inside
// registerAttentionRPC resolves the C-A2 backend exactly as in production.
func parityComponents(t *testing.T, queueMode bool) (*Components, func()) {
	t.Helper()

	store, err := agent.NewSQLiteParkStore(filepath.Join(t.TempDir(), "parks.db"), parityTestLogger())
	if err != nil {
		t.Fatalf("NewSQLiteParkStore: %v", err)
	}

	c := &Components{
		Logger:    parityTestLogger(),
		ParkStore: store,
		Config:    &config.Config{},
	}
	// The feed requires a task store (TasksDB nil answers a hard error);
	// an empty in-memory task DB is enough for the parity probes.
	tstore, err := task.NewStore(filepath.Join(t.TempDir(), "tasks.db"), parityTestLogger())
	if err != nil {
		t.Fatalf("task.NewStore: %v", err)
	}
	c.TaskStore = tstore
	if queueMode {
		c.Config.Parking.QueueBackend = true
		pq, err := queue.NewPersistentQueue(filepath.Join(t.TempDir(), "queue.db"), nil, parityTestLogger())
		if err != nil {
			t.Fatalf("NewPersistentQueue: %v", err)
		}
		c.Queue = pq
	}
	return c, func() { _ = store.Close() }
}

// parityAttentionItem is the JSON projection of one attention feed item the
// parity probes read. attention.list answers the typed rpc result envelope
// (unexported from rpc), so the probes decode its wire shape.
type parityAttentionItem struct {
	ID        string `json:"id"`
	Kind      string `json:"kind"`
	GoalID    string `json:"goal_id"`
	CreatedAt string `json:"created_at"`
}

// parityAttentionItems projects an attention.list handler result onto the
// feed's wire shape: {"items":[AttentionItem,...]}.
func parityAttentionItems(t *testing.T, res any) []parityAttentionItem {
	t.Helper()
	raw, err := json.Marshal(res)
	if err != nil {
		t.Fatalf("marshal attention.list result (%T): %v", res, err)
	}
	var env struct {
		Items []parityAttentionItem `json:"items"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		t.Fatalf("attention.list result = %T, want object with items: %v (%s)", res, err, raw)
	}
	if env.Items == nil {
		t.Fatalf("attention.list result has no items array: %s", raw)
	}
	return env.Items
}

// parkedGateIDs calls attention.list (project_id "" = all-scope) through
// the REAL rpc.Server dispatch and returns the goal ids of every
// gate_approval item in the feed.
func parkedGateIDs(t *testing.T, srv *rpc.Server) []string {
	t.Helper()
	res, err := srv.CallMethod(context.Background(), "attention.list", json.RawMessage(`{"project_id":""}`))
	if err != nil {
		t.Fatalf("attention.list: %v", err)
	}
	items := parityAttentionItems(t, res)
	var out []string
	for _, it := range items {
		if it.Kind != rpc.AttentionKindGateApproval {
			t.Errorf("unexpected non-gate kind %q in parity probe (id %s)", it.Kind, it.ID)
			continue
		}
		out = append(out, it.GoalID)
	}
	return out
}

func containsGateID(ids []string, id string) bool {
	for _, v := range ids {
		if v == id {
			return true
		}
	}
	return false
}

// TestAttentionGateParity_StoreBackend pins the INVERSE half (#262
// verification: store backend unchanged): flag off (parkQueueBackend
// returns nil, no Queue wired) — a gate row persisted through the sqlite
// store surfaces as gate_approval, byte-identically with the pre-#262
// posture.
func TestAttentionGateParity_StoreBackend(t *testing.T) {
	c, closeFn := parityComponents(t, false)
	defer closeFn()

	requestedAt := time.Now().UTC().Add(-time.Hour)
	rec := parityGateRecord(t, "goal-store-parity", requestedAt)
	if err := c.ParkStore.Save(context.Background(), agent.ParkKindGate, "goal|goal-store-parity", rec); err != nil {
		t.Fatalf("store Save: %v", err)
	}

	srv := rpc.New(&rpc.Config{SocketPath: ""}, nil, nil)
	registerAttentionRPC(c, srv, nil, parityTestLogger())

	ids := parkedGateIDs(t, srv)
	if !containsGateID(ids, "goal-store-parity") {
		t.Fatalf("store-backend gate row invisible in attention.list: got %v", ids)
	}
}

// TestAttentionGateParity_QueueBackend pins the #262 fix: flag on (the
// C-A2 QueueParkBackend live, the sqlite store EMPTY — the seam replaces,
// never mirrors) — a gate row persisted through the queue backend surfaces
// as gate_approval in attention.list, the same item identity the store
// backend produces.
func TestAttentionGateParity_QueueBackend(t *testing.T) {
	c, closeFn := parityComponents(t, true)
	defer closeFn()

	// The store MUST be empty in queue mode (the seam replaced it): this
	// is the exact #262 precondition that made the kind invisible.
	recs, _, err := c.ParkStore.ReadOwned(context.Background(), agent.ParkKindGate, agent.ParkOwnerGate)
	if err != nil {
		t.Fatalf("count store rows: %v", err)
	}
	if n := len(recs); n != 0 {
		t.Fatalf("precondition: store rows = %d, want 0 (queue mode replaces the store)", n)
	}

	requestedAt := time.Now().UTC().Add(-time.Hour)
	rec := parityGateRecord(t, "goal-queue-parity", requestedAt)
	be := c.parkQueueBackend(agent.ParkKindGate, agent.ParkOwnerGate)
	if be == nil {
		t.Fatal("parkQueueBackend returned nil with the flag on and a PersistentQueue wired")
	}
	if err := be.SaveKeyed(context.Background(), agent.ParkKindGate, "goal|goal-queue-parity", rec); err != nil {
		t.Fatalf("backend SaveKeyed: %v", err)
	}

	srv := rpc.New(&rpc.Config{SocketPath: ""}, nil, nil)
	registerAttentionRPC(c, srv, nil, parityTestLogger())

	ids := parkedGateIDs(t, srv)
	if !containsGateID(ids, "goal-queue-parity") {
		t.Fatalf("queue-backend gate row invisible in attention.list (#262): got %v", ids)
	}
}

// TestAttentionGateParity_IdenticalOutput pins the full parity contract:
// the SAME logical gate parked through EACH backend produces the SAME
// attention.list item identity (att:gate_approval:<goal_id>) — one run
// with the row in the store, one run with the row in the queue backend.
func TestAttentionGateParity_IdenticalOutput(t *testing.T) {
	const goalID = "goal-parity-identical"
	requestedAt := time.Now().UTC().Add(-2 * time.Hour)

	runOnce := func(t *testing.T, queueMode bool) []string {
		t.Helper()
		c, closeFn := parityComponents(t, queueMode)
		defer closeFn()
		rec := parityGateRecord(t, goalID, requestedAt)
		if queueMode {
			be := c.parkQueueBackend(agent.ParkKindGate, agent.ParkOwnerGate)
			if err := be.SaveKeyed(context.Background(), agent.ParkKindGate, "goal|"+goalID, rec); err != nil {
				t.Fatalf("backend SaveKeyed: %v", err)
			}
		} else {
			if err := c.ParkStore.Save(context.Background(), agent.ParkKindGate, "goal|"+goalID, rec); err != nil {
				t.Fatalf("store Save: %v", err)
			}
		}
		srv := rpc.New(&rpc.Config{SocketPath: ""}, nil, nil)
		registerAttentionRPC(c, srv, nil, parityTestLogger())
		return parkedGateIDs(t, srv)
	}

	storeIDs := runOnce(t, false)
	queueIDs := runOnce(t, true)

	if len(storeIDs) != 1 || storeIDs[0] != goalID {
		t.Fatalf("store run = %v, want [%s]", storeIDs, goalID)
	}
	if len(queueIDs) != 1 || queueIDs[0] != goalID {
		t.Fatalf("queue run = %v, want [%s] — backends must produce identical attention output (#262)", queueIDs, goalID)
	}
}

// TestAttentionGateParity_MergeDedup pins the BOTH-shapes case: a stale
// store row and a live queue row under DIFFERENT identities both surface
// (the merge), while the SAME identity surfaces exactly once with the
// queue row winning (the dedup — the backend is the live path under the
// flag; the store row is a stale pre-flip leftover).
func TestAttentionGateParity_MergeDedup(t *testing.T) {
	c, closeFn := parityComponents(t, true)
	defer closeFn()

	requestedAt := time.Now().UTC().Add(-time.Hour)
	stale := parityGateRecord(t, "goal-stale-store-row", requestedAt.Add(-30*time.Minute))
	live := parityGateRecord(t, "goal-live-queue-row", requestedAt)

	// Stale store row + live queue row under DIFFERENT identities.
	if err := c.ParkStore.Save(context.Background(), agent.ParkKindGate, "goal|goal-stale-store-row", stale); err != nil {
		t.Fatalf("store Save: %v", err)
	}
	be := c.parkQueueBackend(agent.ParkKindGate, agent.ParkOwnerGate)
	if err := be.SaveKeyed(context.Background(), agent.ParkKindGate, "goal|goal-live-queue-row", live); err != nil {
		t.Fatalf("backend SaveKeyed: %v", err)
	}

	srv := rpc.New(&rpc.Config{SocketPath: ""}, nil, nil)
	registerAttentionRPC(c, srv, nil, parityTestLogger())
	ids := parkedGateIDs(t, srv)
	if !containsGateID(ids, "goal-stale-store-row") || !containsGateID(ids, "goal-live-queue-row") {
		t.Fatalf("merge: both identities must surface, got %v", ids)
	}
	if len(ids) != 2 {
		t.Fatalf("merge: want exactly 2 gate items, got %d (%v)", len(ids), ids)
	}

	// SAME identity on both shapes: exactly one item, the queue row's
	// RequestedAt (the live path under the flag).
	same := parityGateRecord(t, "goal-dual-row", requestedAt)
	if err := c.ParkStore.Save(context.Background(), agent.ParkKindGate, "goal|goal-dual-row", same); err != nil {
		t.Fatalf("store Save (dual): %v", err)
	}
	queued := parityGateRecord(t, "goal-dual-row", requestedAt.Add(15*time.Minute))
	if err := be.SaveKeyed(context.Background(), agent.ParkKindGate, "goal|goal-dual-row", queued); err != nil {
		t.Fatalf("backend SaveKeyed (dual): %v", err)
	}

	dual, err := srv.CallMethod(context.Background(), "attention.list", json.RawMessage(`{"project_id":""}`))
	if err != nil {
		t.Fatalf("attention.list (dual): %v", err)
	}
	items := parityAttentionItems(t, dual)
	count := 0
	for _, it := range items {
		if it.GoalID == "goal-dual-row" {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("dedup: goal-dual-row surfaced %d times, want exactly 1 (items %v)", count, items)
	}
}
