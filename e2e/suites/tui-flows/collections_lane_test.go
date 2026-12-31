//go:build e2e

// TUI UI test gate — plans/20261228-collections/02-ui/00T-ui-tests.md (T3;
// master contract C5 TUI keys; matrix F9).
//
// Pins the TUI collections lane against a real harness daemon: `c` toggles
// the sessions | collections lane in the sessions view, the lane renders the
// collection name and the derived `hot · never archived` state (C2 default
// never_archive_hot), picking a collection filters the feed to its members,
// and `+` opens the `new collection` dialog. The removed aging policy line
// (`keep hot`, F-07) must stay absent from the lane.
//
// RED intent today: the TUI has no collections lane, no `c` lane toggle and
// no `+` dialog, so the lane assertions fail RED until 02-ui/01-tui-collections
// lands. The collection itself is seeded through the C4 RPC
// `session.collection.create`, so this file is also RED (seed fails) until
// 01-backend/03-collections-surfaces registers that topic. TESTS ONLY - no
// production code lives here.
//
// Gate-pinned seams (recorded assumptions; C5 pins `c` and `+` only):
//   - picking a collection is `enter` on the lane's highlighted row.
package tuiflows

import (
	"strings"
	"testing"

	"github.com/bhodgens/meept/e2e/harness"
	"github.com/bhodgens/meept/internal/tui"
)

// collLaneSeedCollection creates one collection over the C4 RPC
// `session.collection.create` and returns its id.
func collLaneSeedCollection(t *testing.T, rpc *harness.RPCClient, name, description string, sessionIDs []string) string {
	t.Helper()
	res := rpc.CallResult("session.collection.create", map[string]any{
		"name":        name,
		"description": description,
		"session_ids": sessionIDs,
	})
	col, ok := res["collection"].(map[string]any)
	if !ok {
		t.Fatalf("session.collection.create result = %v, want {collection: Collection} (C4 RPC surface missing)", res)
	}
	id, _ := col["id"].(string)
	if id == "" {
		t.Fatalf("session.collection.create returned a collection without an id: %v", col)
	}
	return id
}

// openSessionsViewWithKeys boots the TUI against stack, opens the sessions
// view through the palette (ctrl+x then s — tui_flows_test.go:60-84), sends
// keys in order with an async settle after each, and returns the finished
// model (all model reads happen on the finished app).
func openSessionsViewWithKeys(t *testing.T, stack *harness.Stack, keys ...string) *tui.App {
	t.Helper()
	hp := startTUIAgainst(t, stack)
	settleAsync()
	hp.sendKey("ctrl+x")
	hp.settle()
	hp.sendKey("s")
	settleAsync()
	hp.settle()
	for _, key := range keys {
		hp.sendKey(key)
		settleAsync()
		hp.settle()
	}
	return hp.finish()
}

// TestCollectionsLane covers tui-collections-01: `c` toggles the
// collections lane, the lane renders the collection row + derived state
// (the removed policy line must stay absent), picking the collection filters
// the feed, and `+` opens the new-collection dialog.
func TestCollectionsLane(t *testing.T) {
	stack := harness.Start(t)
	sidAlpha := stack.CreateSession(t, "collections-alpha", stack.MeeptHome)
	sidBeta := stack.CreateSession(t, "collections-beta", stack.MeeptHome)
	rpc := harness.DialRPC(t, stack.SocketPath)
	collLaneSeedCollection(t, rpc, "work", "sessions about work", []string{sidAlpha})

	// Lane render: `c` switches the sessions view to the collections lane;
	// the row carries the name and the derived state with never_archive_hot
	// at its C2 default (true). The read-only policy row was removed (F-07 /
	// owner ruling 2026-12-29), so the lane no longer prints `keep hot`.
	t.Run("lane renders collection row", func(t *testing.T) {
		view := openSessionsViewWithKeys(t, stack, "c").View().Content
		lower := strings.ToLower(view)
		if !strings.Contains(lower, "collections") {
			t.Errorf("C5: sessions view after `c` shows no collections lane:\n%s", view)
		}
		if !strings.Contains(lower, "work") {
			t.Errorf("C5: collections lane does not render the collection name `work`:\n%s", view)
		}
		if !strings.Contains(lower, "hot · never archived") {
			t.Errorf("C5: collection row lacks the derived state `hot · never archived` (never_archive_hot default true):\n%s", view)
		}
		if strings.Contains(lower, "keep hot") {
			t.Errorf("C5: collections lane still renders the removed aging policy line (`keep hot`):\n%s", view)
		}
	})

	// Picking the collection filters the session feed to its members.
	t.Run("picking a collection filters the feed", func(t *testing.T) {
		view := openSessionsViewWithKeys(t, stack, "c", "enter").View().Content
		if !strings.Contains(view, "collections-alpha") {
			t.Errorf("C5: picked collection `work` hides its member session %s:\n%s", sidAlpha, view)
		}
		if strings.Contains(view, "collections-beta") {
			t.Errorf("C5: picked collection `work` still lists non-member session %s:\n%s", sidBeta, view)
		}
	})

	// `+` opens the new-collection dialog (lowercase title).
	t.Run("plus opens the new-collection dialog", func(t *testing.T) {
		view := openSessionsViewWithKeys(t, stack, "c", "+").View().Content
		if !strings.Contains(strings.ToLower(view), "new collection") {
			t.Errorf("C5: `+` in the collections lane opened no `new collection` dialog:\n%s", view)
		}
	})

	// gh#540: esc cancels the open dialog before the app shell's global
	// non-chat esc handler leaves the sessions view. The dialog's unique
	// marker is its search field placeholder "(filter sessions)".
	t.Run("esc closes the new-collection dialog", func(t *testing.T) {
		view := openSessionsViewWithKeys(t, stack, "c", "+", "esc").View().Content
		lower := strings.ToLower(view)
		if strings.Contains(lower, "(filter sessions)") {
			t.Errorf("gh#540: esc left the new-collection dialog open:\n%s", view)
		}
		if !strings.Contains(lower, "collections") {
			t.Errorf("gh#540: esc left the sessions/collections view:\n%s", view)
		}
	})

	// gh#541: the new-collection dialog's automations tab lists scheduler
	// jobs (scheduler.list_jobs), `space` selects one, and submit carries
	// automation_ids on session.collection.create.
	t.Run("automations tab selects a job and submits automation_ids", func(t *testing.T) {
		// Seed one scheduler job over the RPC surface.
		addRes := rpc.CallResult("scheduler.add_job", map[string]any{
			"id":           "job-coll-automations",
			"name":         "nightly digest",
			"type":         "shell",
			"schedule":     "* * * * *",
			"enabled":      true,
			"shell_config": map[string]any{"command": "true"},
		})
		jobID, _ := addRes["job_id"].(string)
		if jobID == "" {
			t.Fatalf("scheduler.add_job returned no job_id: %v", addRes)
		}

		// First pass: open the dialog, focus the picker tabs row (name ->
		// description -> search -> tabs via tab), toggle to automations with
		// space, and assert the job name renders.
		hp := startTUIAgainst(t, stack)
		settleAsync()
		hp.sendKey("ctrl+x")
		hp.settle()
		hp.sendKey("s")
		settleAsync()
		hp.settle()
		hp.sendKey("c")
		settleAsync()
		hp.settle()
		hp.sendKey("+")
		settleAsync()
		hp.settle()
		hp.sendKey("tab")
		hp.settle()
		hp.sendKey("tab")
		hp.settle()
		hp.sendKey("tab")
		hp.settle()
		hp.sendKey(" ")
		hp.settle()
		view := hp.finish().View().Content
		lower := strings.ToLower(view)
		if !strings.Contains(lower, "automations") {
			t.Errorf("gh#541: dialog does not render the automations tab:\n%s", view)
		}
		if !strings.Contains(lower, "nightly digest") {
			t.Errorf("gh#541: automations tab does not render scheduler job `nightly digest`:\n%s", view)
		}

		// Second pass: select the job with space and submit; the created
		// collection carries the job id in automation_ids.
		hp = startTUIAgainst(t, stack)
		settleAsync()
		hp.sendKey("ctrl+x")
		hp.settle()
		hp.sendKey("s")
		settleAsync()
		hp.settle()
		hp.sendKey("c")
		settleAsync()
		hp.settle()
		hp.sendKey("+")
		settleAsync()
		hp.settle()
		hp.typeText("automations work")
		hp.settle()
		hp.sendKey("tab")
		hp.settle()
		hp.sendKey("tab")
		hp.settle()
		hp.sendKey("tab")
		hp.settle()
		hp.sendKey(" ")
		hp.settle()
		hp.sendKey("tab")
		hp.settle()
		// Narrow the active source to the seeded job, then select it.
		hp.typeText("nightly")
		hp.settle()
		hp.sendKey(" ")
		hp.settle()
		hp.sendKey("enter")
		settleAsync()
		hp.settle()
		hp.finish()

		listRes := rpc.CallResult("session.collection.list", map[string]any{})
		cols, _ := listRes["collections"].([]any)
		var found map[string]any
		for _, raw := range cols {
			col, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			if name, _ := col["name"].(string); name == "automations work" {
				found = col
				break
			}
		}
		if found == nil {
			t.Fatalf("gh#541: session.collection.create did not create `automations work`: %v", listRes)
		}
		ids, _ := found["automation_ids"].([]any)
		hasJob := false
		for _, raw := range ids {
			if id, _ := raw.(string); id == jobID {
				hasJob = true
				break
			}
		}
		if !hasJob {
			t.Fatalf("gh#541: created collection automation_ids = %v, want job id %s", found["automation_ids"], jobID)
		}
	})
}
