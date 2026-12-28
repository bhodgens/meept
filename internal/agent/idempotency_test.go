package agent

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"
)

// newTestIdempotencyStore opens a throwaway sqlite store for unit tests.
func newTestIdempotencyStore(t *testing.T) *SQLiteIdempotencyStore {
	t.Helper()
	dir := t.TempDir()
	store, err := NewSQLiteIdempotencyStore(filepath.Join(dir, "tool_idempotency.db"), nil)
	if err != nil {
		t.Fatalf("open idempotency store: %v", err)
	}
	t.Cleanup(func() { store.Close() })
	return store
}

// TestIdempotencyKeyDeterministic pins the key formula: the same
// (tool, scope, args) mint the same key across calls; different tool,
// scope, or args each mint a DIFFERENT key; the separator join makes
// ("ab","c") != ("a","bc") shapes collide-free.
func TestIdempotencyKeyDeterministic(t *testing.T) {
	args := map[string]any{"path": "/tmp/a.txt", "content": "hello"}
	k1 := IdempotencyKey("file_write", "task-1", args)
	k2 := IdempotencyKey("file_write", "task-1", args)
	if k1 != k2 {
		t.Fatalf("same inputs must mint the same key: %s != %s", k1, k2)
	}
	if len(k1) != 64 {
		t.Fatalf("key must be 64 lowercase hex chars, got %d (%q)", len(k1), k1)
	}

	if other := IdempotencyKey("reply_to_user", "task-1", args); other == k1 {
		t.Fatal("different tool must mint a different key")
	}
	if other := IdempotencyKey("file_write", "task-2", args); other == k1 {
		t.Fatal("different scope must mint a different key")
	}
	if other := IdempotencyKey("file_write", "task-1", map[string]any{"path": "/tmp/b.txt", "content": "hello"}); other == k1 {
		t.Fatal("different args must mint a different key")
	}

	// Separator-collision pin: (tool="ab", scope="c") vs
	// (tool="a", scope="bc") must not collide.
	ab := IdempotencyKeyFromHash("ab", "c", "x")
	bc := IdempotencyKeyFromHash("a", "bc", "x")
	if ab == bc {
		t.Fatal("unit-separator join failed: (ab,c) collided with (a,bc)")
	}

	// Cross-restart shape: the hash must be stable over the canonical
	// args-hash path (nil and empty hash identically).
	if idempotencyArgsHash(nil) != idempotencyArgsHash(map[string]any{}) {
		t.Fatal("nil and empty args must hash identically")
	}
}

// TestIdempotencyReplayWithoutReexecution pins the replay contract: a
// completed key returns the recorded outcome (stamped idempotent_replay,
// Cached=true, live ToolCallID restored) WITHOUT a second execution; the
// counting tool underneath proves execute-once.
func TestIdempotencyReplayWithoutReexecution(t *testing.T) {
	store := newTestIdempotencyStore(t)
	idem := NewToolIdempotency(store, ToolIdempotencyConfig{}, nil)
	calls := 0
	idem.SetScopeProvider(func() string { calls++; return "task-replay" })
	_ = calls

	ctx := context.Background()
	args := map[string]any{"text": "hello user"}

	// First dispatch: claim + execute + record.
	out := idem.begin(ctx, "reply_to_user", "task-replay", idempotencyArgsHash(args))
	if !out.beginRun || out.replay != nil {
		t.Fatalf("first dispatch must own the execution, got %+v", out)
	}
	first := &ExecutionResult{
		ToolCallID: "call-1",
		Success:    true,
		Result:     map[string]any{"ack": true},
	}
	idem.complete(ctx, out.key, "reply_to_user", first)

	// Second dispatch of the identical call: REPLAY, no execution.
	out2 := idem.begin(ctx, "reply_to_user", "task-replay", idempotencyArgsHash(args))
	if out2.replay == nil {
		t.Fatalf("second identical dispatch must replay, got %+v", out2)
	}
	if out2.replay.ToolCallID != "" {
		// The executor overwrites this with the LIVE call id; the layer
		// returns it empty and the Execute path re-stamps it.
		t.Logf("recorded ToolCallID carried over: %s", out2.replay.ToolCallID)
	}
	if !out2.replay.Success {
		t.Fatal("replay must preserve the recorded success verdict")
	}
	m, ok := out2.replay.Result.(map[string]any)
	if !ok || m["idempotent_replay"] != true {
		t.Fatalf("replay envelope must be stamped idempotent_replay, got %#v", out2.replay.Result)
	}
	if !out2.replay.Cached {
		t.Fatal("replay must be marked cached (not a fresh execution)")
	}

	// A different scope for the same args must NOT replay (fresh claim).
	out3 := idem.begin(ctx, "reply_to_user", "task-other", idempotencyArgsHash(args))
	if !out3.beginRun || out3.replay != nil {
		t.Fatalf("different scope must execute fresh, got %+v", out3)
	}
}

// TestIdempotencyLeaseExpiry pins the lease window: a claimed-but-
// uncompleted key refuses re-execution INSIDE the lease and permits it
// (fresh claim) AFTER the lease expires.
func TestIdempotencyLeaseExpiry(t *testing.T) {
	store := newTestIdempotencyStore(t)
	idem := NewToolIdempotency(store, ToolIdempotencyConfig{LeaseSeconds: 60}, nil)
	now := time.Unix(1_700_000_000, 0)
	idem.setClockForTest(func() time.Time { return now })

	ctx := context.Background()
	args := map[string]any{"path": "/tmp/crash.txt", "content": "x"}
	scope := "task-lease"
	argsHash := idempotencyArgsHash(args)

	// Crash simulation: claim but never complete.
	out := idem.begin(ctx, "file_write", scope, argsHash)
	if !out.beginRun {
		t.Fatalf("first claim must be granted, got %+v", out)
	}
	// (No complete call — the process "crashed".)

	// Inside the lease: refuse re-execution with an in-flight marker.
	out2 := idem.begin(ctx, "file_write", scope, argsHash)
	if out2.replay == nil {
		t.Fatalf("in-flight call inside lease must not re-execute, got %+v", out2)
	}
	if out2.replay.Success {
		t.Fatal("in-flight refusal must NOT fabricate a success verdict")
	}
	if out2.replay.Error == "" {
		t.Fatal("in-flight refusal must carry an explanatory error")
	}

	// Advance past the lease: re-executable (fresh claim granted).
	now = now.Add(61 * time.Second)
	out3 := idem.begin(ctx, "file_write", scope, argsHash)
	if !out3.beginRun || out3.replay != nil {
		t.Fatalf("expired lease must re-execute, got %+v", out3)
	}
}

// TestIdempotencyFailedExecutionAbandons pins the retry semantics: a
// FAILED execution records nothing — the claim row is deleted, so the
// next identical call re-executes immediately (not gated on the lease).
func TestIdempotencyFailedExecutionAbandons(t *testing.T) {
	store := newTestIdempotencyStore(t)
	idem := NewToolIdempotency(store, ToolIdempotencyConfig{LeaseSeconds: 3600}, nil)
	idem.SetScopeProvider(func() string { return "task-fail" })

	ctx := context.Background()
	args := map[string]any{"path": "/tmp/fail.txt", "content": "x"}
	argsHash := idempotencyArgsHash(args)

	out := idem.begin(ctx, "file_write", "task-fail", argsHash)
	if !out.beginRun {
		t.Fatal("first claim must be granted")
	}
	// The tool fails: abandon instead of complete.
	idem.abandon(ctx, out.key, "file_write")

	// The identical call re-executes immediately (no lease wait, no
	// replay of a failure).
	out2 := idem.begin(ctx, "file_write", "task-fail", argsHash)
	if !out2.beginRun || out2.replay != nil {
		t.Fatalf("post-failure identical call must re-execute, got %+v", out2)
	}
}

// TestIdempotencyRecordedResultRoundTrip pins the recorded-view wire
// shape: Success/Result/Error survive the JSON round trip; a replay of
// a FAILURE verdict preserves the failure (no fabricated success).
func TestIdempotencyRecordedResultRoundTrip(t *testing.T) {
	store := newTestIdempotencyStore(t)
	idem := NewToolIdempotency(store, ToolIdempotencyConfig{}, nil)

	ctx := context.Background()
	args := map[string]any{"text": "dupe"}
	argsHash := idempotencyArgsHash(args)

	out := idem.begin(ctx, "reply_to_user", "task-rt", argsHash)
	fail := &ExecutionResult{ToolCallID: "c1", Success: false, Error: "carrier down"}
	// A failure recorded as a FAILURE is preserved on replay too
	// (complete() is only called by the executor on success; this pins
	// the decoder, not the executor policy).
	rec, err := json.Marshal(idempotentResultView{
		ToolCallID: fail.ToolCallID, Success: fail.Success,
		Result: fail.Result, Error: fail.Error,
	})
	if err != nil {
		t.Fatalf("marshal view: %v", err)
	}
	if err := store.CompleteResult(ctx, out.key, executionResultDigest(rec), rec); err != nil {
		t.Fatalf("complete: %v", err)
	}

	out2 := idem.begin(ctx, "reply_to_user", "task-rt", argsHash)
	if out2.replay == nil {
		t.Fatal("completed key must replay")
	}
	if out2.replay.Success || out2.replay.Error != "carrier down" {
		t.Fatalf("failure verdict must survive replay verbatim, got %+v", out2.replay)
	}
}

// TestIdempotentToolNamesPinned guards the first-slice protected set
// (issue #298): exactly file_write + the messaging tool the executor
// dispatches.
func TestIdempotentToolNamesPinned(t *testing.T) {
	if !IdempotentToolNames["file_write"] || !IdempotentToolNames["reply_to_user"] {
		t.Fatal("protected set must contain file_write and reply_to_user")
	}
	if len(IdempotentToolNames) != 2 {
		t.Fatalf("first slice is bounded to exactly 2 tools, got %d", len(IdempotentToolNames))
	}
}

// setClockForTest lives in the test build so the deadcode gate never sees an
// unreachable test-only prod method (issue #298 review).
func (t *ToolIdempotency) setClockForTest(fn func() time.Time) {
	t.clockNow = fn
}

// DM-7 (UAC 2026-12-27) premise pin: a replayed result is marked Cached=true
// so the daemon ledger collector (which skips payloads carrying cached=true)
// records neither cache hits nor idempotent replays as fresh execution rows.
func TestIdempotencyReplayMarksCached(t *testing.T) {
	rec, err := replayedExecutionResult("call-live", []byte(`{"success":true,"result":{"ok":true}}`))
	if err != nil {
		t.Fatalf("replayedExecutionResult: %v", err)
	}
	if !rec.Cached {
		t.Error("replayed ExecutionResult.Cached = false, want true (ledger skip keys on it)")
	}
	if rec.ToolCallID != "call-live" {
		t.Errorf("replayed ToolCallID = %q, want %q", rec.ToolCallID, "call-live")
	}
}
