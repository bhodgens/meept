package session

import (
	"context"
	"path/filepath"
	"testing"
)

// L5 pin: the message metadata side channel must survive the three SQLite
// paths that omit it in the original leaf-04 change: ForkSession's copy
// INSERT, GetMessagePath's recursive SELECT, and InsertCompaction's INSERT.
// The marker (e.g. planner_interview) is the only consumer today, so losing
// it silently turns a forked/compacted/path-read interview message into a
// normal one.
func TestSessionMetadataSurvivesPaths(t *testing.T) {
	s, err := NewSQLiteStore(filepath.Join(t.TempDir(), "sessions.db"), testLoggerOrNil())
	if err != nil {
		t.Fatalf("store: %v", err)
	}

	const convID = "conv-metadata-paths"
	if _, err := s.Ensure(convID, "metadata paths"); err != nil {
		t.Fatalf("ensure: %v", err)
	}

	// Two messages: a root carrying the marker and a child without one.
	rootMsg := Message{
		SessionID: convID,
		Role:      "assistant",
		Content:   "interview question",
		Metadata:  map[string]string{"planner_interview": "task-42"},
	}
	if err := s.SaveMessages(convID, []Message{rootMsg}); err != nil {
		t.Fatalf("save root: %v", err)
	}
	roots, err := s.GetMessages(convID, 0, 10)
	if err != nil {
		t.Fatalf("get root: %v", err)
	}
	if len(roots) != 1 {
		t.Fatalf("roots = %d, want 1", len(roots))
	}
	rootID := roots[0].ID
	if err := s.SaveMessages(convID, []Message{
		{SessionID: convID, Role: "user", Content: "my answers", ParentID: &rootID},
	}); err != nil {
		t.Fatalf("save child: %v", err)
	}

	all, err := s.GetMessages(convID, 0, 10)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if len(all) != 2 {
		t.Fatalf("got %d messages, want 2", len(all))
	}

	// (1) GetMessagePath must carry metadata for both root and child.
	path, err := s.GetMessagePath(convID, all[1].ID)
	if err != nil {
		t.Fatalf("get message path: %v", err)
	}
	if len(path) != 2 {
		t.Fatalf("path len = %d, want 2", len(path))
	}
	if path[0].Metadata["planner_interview"] != "task-42" {
		t.Errorf("GetMessagePath lost root metadata: %#v", path[0].Metadata)
	}

	// (2) ForkSession's copy INSERT must carry metadata onto the fork.
	forked, err := s.ForkSession(convID, all[1].ID, "metadata fork")
	if err != nil {
		t.Fatalf("fork: %v", err)
	}
	forkedMsgs, err := s.GetMessages(forked.ID, 0, 10)
	if err != nil {
		t.Fatalf("get forked: %v", err)
	}
	if len(forkedMsgs) != 2 {
		t.Fatalf("forked messages = %d, want 2", len(forkedMsgs))
	}
	if forkedMsgs[0].Metadata["planner_interview"] != "task-42" {
		t.Errorf("ForkSession lost root metadata: %#v", forkedMsgs[0].Metadata)
	}
	if len(forkedMsgs[1].Metadata) != 0 {
		t.Errorf("ForkSession invented metadata on child: %#v", forkedMsgs[1].Metadata)
	}

	// (3) A compaction row must be storable alongside a marked root without
	// disturbing it: the INSERT names the metadata column explicitly.
	if _, err := s.InsertCompaction(convID, rootID, "summary", []int64{rootID}); err != nil {
		t.Fatalf("insert compaction: %v", err)
	}
	compacted, err := s.GetMessages(convID, 0, 10)
	if err != nil {
		t.Fatalf("get after compaction: %v", err)
	}
	found := false
	for _, m := range compacted {
		if m.Metadata["planner_interview"] == "task-42" {
			found = true
		}
	}
	if !found {
		t.Error("marked message metadata lost after compaction insert")
	}
}

// TestMemoryStore_ForkSession_InheritsOrigin is the MemoryStore twin of
// TestSQLiteStore_ForkSession_InheritsOrigin (MED-2 pin): the in-memory
// fork inherits the source's C1 origin instead of dropping it.
func TestMemoryStore_ForkSession_InheritsOrigin(t *testing.T) {
	s := NewMemoryStore(testLoggerOrNil())

	src, err := s.Create("memory fork origin source")
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if err := s.SetOrigin(src.ID, OriginCLI); err != nil {
		t.Fatalf("SetOrigin: %v", err)
	}

	msg := Message{SessionID: src.ID, Role: "user", Content: "fork me", EntryType: "message", BranchID: "main"}
	if err := s.SaveMessages(src.ID, []Message{msg}); err != nil {
		t.Fatalf("SaveMessages: %v", err)
	}
	msgs, err := s.GetMessages(src.ID, 0, 10)
	if err != nil || len(msgs) == 0 {
		t.Fatalf("GetMessages: %v (%d msgs)", err, len(msgs))
	}

	forked, err := s.ForkSession(src.ID, msgs[0].ID, "memory fork origin pin")
	if err != nil {
		t.Fatalf("ForkSession: %v", err)
	}
	if forked.Origin != OriginCLI {
		t.Errorf("memory fork Origin = %q, want %q", forked.Origin, OriginCLI)
	}
}

// TestMemoryStore_ForkSession_InheritsBindings pin fork audit gap G2 (contract
// C1, ruling 2a) for the in-memory store: the fork copies all 8 source
// bindings — project_id, project_path, worktree_id, worktree_path, owner_id,
// employee_id, goal_id, no_fence. MemoryStore.ForkSession currently builds
// newSession without them.
func TestMemoryStore_ForkSession_InheritsBindings(t *testing.T) {
	s := NewMemoryStore(testLoggerOrNil())
	ctx := context.Background()

	src, err := s.CreateForOwner(ctx, CreateForOwnerRequest{Name: "memory-fork-bindings-source", OwnerID: "user-owner-a"})
	if err != nil {
		t.Fatalf("CreateForOwner: %v", err)
	}
	if err := s.SetProject(src.ID, "proj-1", "/work/proj-one"); err != nil {
		t.Fatalf("SetProject: %v", err)
	}
	if err := s.SetWorktree(src.ID, "wt-1", "/work/proj-one-wt"); err != nil {
		t.Fatalf("SetWorktree: %v", err)
	}
	if err := s.SetGoalID(src.ID, "goal-1"); err != nil {
		t.Fatalf("SetGoalID: %v", err)
	}
	if err := s.SetEmployeeID(src.ID, "employee-1"); err != nil {
		t.Fatalf("SetEmployeeID: %v", err)
	}
	if err := s.SetNoFence(src.ID, true); err != nil {
		t.Fatalf("SetNoFence: %v", err)
	}

	pre := s.Get(src.ID)
	if pre == nil {
		t.Fatalf("source session %s missing", src.ID)
	}
	if pre.ProjectID != "proj-1" || pre.ProjectPath != "/work/proj-one" ||
		pre.WorktreeID != "wt-1" || pre.WorktreePath != "/work/proj-one-wt" ||
		pre.OwnerID != "user-owner-a" || pre.EmployeeID != "employee-1" ||
		pre.GoalID != "goal-1" || !pre.NoFence {
		t.Fatalf("source bindings not set: %+v", pre)
	}

	if err := s.SaveMessages(src.ID, []Message{{
		SessionID: src.ID,
		Role:      "user",
		Content:   "fork me",
		EntryType: "message",
		BranchID:  "main",
	}}); err != nil {
		t.Fatalf("SaveMessages: %v", err)
	}
	msgs, err := s.GetMessages(src.ID, 0, 10)
	if err != nil || len(msgs) != 1 {
		t.Fatalf("GetMessages(source) = (%d, %v), want 1, nil", len(msgs), err)
	}

	forked, err := s.ForkSession(src.ID, msgs[0].ID, "memory fork bindings pin")
	if err != nil {
		t.Fatalf("ForkSession: %v", err)
	}
	got := s.Get(forked.ID)
	if got == nil {
		t.Fatalf("forked session %s missing", forked.ID)
	}
	if got.ProjectID != "proj-1" {
		t.Errorf("memory fork ProjectID = %q, want proj-1", got.ProjectID)
	}
	if got.ProjectPath != "/work/proj-one" {
		t.Errorf("memory fork ProjectPath = %q, want /work/proj-one", got.ProjectPath)
	}
	if got.WorktreeID != "wt-1" {
		t.Errorf("memory fork WorktreeID = %q, want wt-1", got.WorktreeID)
	}
	if got.WorktreePath != "/work/proj-one-wt" {
		t.Errorf("memory fork WorktreePath = %q, want /work/proj-one-wt", got.WorktreePath)
	}
	if got.OwnerID != "user-owner-a" {
		t.Errorf("memory fork OwnerID = %q, want user-owner-a", got.OwnerID)
	}
	if got.EmployeeID != "employee-1" {
		t.Errorf("memory fork EmployeeID = %q, want employee-1", got.EmployeeID)
	}
	if got.GoalID != "goal-1" {
		t.Errorf("memory fork GoalID = %q, want goal-1", got.GoalID)
	}
	if !got.NoFence {
		t.Error("memory fork NoFence = false, want true (inherited from source)")
	}
}
