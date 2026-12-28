package session

// Branch 01 test gate (00T-timestamp-name-tests.md): atomic session create
// contract C-A2 / master GC2.
//
// RED intent: session.CreateParams and (*session.SQLiteStore).CreateSession
// are planned symbols that do not exist yet (compile RED). The assertions
// below encode the exact C-A2 shape once the symbol lands.

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/migrate"
)

func gateIsHex16(s string) bool {
	if len(s) != 16 {
		return false
	}
	for _, r := range s {
		if (r < '0' || r > '9') && (r < 'a' || r > 'f') {
			return false
		}
	}
	return true
}

// TestGateCreateSessionAtomic pins C-A2: CreateSession performs ONE atomic
// INSERT (no follow-up UPDATE), validates/persists origin in that INSERT,
// honors CreatedAt (fixed-width UTC), sets last_activity = created_at,
// persists description_user_set, and stores project/detection/goal fields.
func TestGateCreateSessionAtomic(t *testing.T) {
	store := newTestStore(t)
	defer store.Close()

	// Audit trigger proves the row is complete after ONE INSERT with zero
	// UPDATEs on sessions during CreateSession.
	if _, err := store.db.Exec(`
		CREATE TABLE gate_create_audit (op TEXT NOT NULL);
		CREATE TRIGGER gate_create_audit_ins AFTER INSERT ON sessions
		BEGIN INSERT INTO gate_create_audit(op) VALUES ('insert'); END;
		CREATE TRIGGER gate_create_audit_upd AFTER UPDATE ON sessions
		BEGIN INSERT INTO gate_create_audit(op) VALUES ('update'); END;
	`); err != nil {
		t.Fatalf("install audit triggers: %v", err)
	}

	created := time.Date(2025, 6, 7, 8, 9, 10, 500000000, time.FixedZone("UTC+2", 2*3600))
	params := CreateParams{
		ID:                 "session-gateatomic01",
		Name:               "gate-label",
		Description:        "gate description",
		DescriptionUserSet: true,
		Origin:             OriginCLI,
		CreatedAt:          created,
		ProjectID:          "proj-gate",
		ProjectPath:        "/tmp/gate",
		DetectionContext:   DetectionContext{CWD: "/tmp/gate", DetectedProjectID: "proj-gate"},
		GoalID:             "goal-gate",
	}

	sess, err := store.CreateSession(context.Background(), params)
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	if sess.ID != params.ID {
		t.Errorf("sess.ID = %q, want %q", sess.ID, params.ID)
	}
	if sess.Name != "gate-label" {
		t.Errorf("sess.Name = %q, want %q", sess.Name, "gate-label")
	}
	if sess.Description != "gate description" {
		t.Errorf("sess.Description = %q, want %q", sess.Description, "gate description")
	}
	if !sess.DescriptionUserSet {
		t.Error("sess.DescriptionUserSet = false, want true")
	}
	if sess.Origin != OriginCLI {
		t.Errorf("sess.Origin = %q, want %q", sess.Origin, OriginCLI)
	}
	if !sess.CreatedAt.Equal(created) {
		t.Errorf("sess.CreatedAt = %v, want %v", sess.CreatedAt, created)
	}
	if !sess.LastActivity.Equal(created) {
		t.Errorf("sess.LastActivity = %v, want created_at %v", sess.LastActivity, created)
	}
	if sess.ProjectID != "proj-gate" || sess.ProjectPath != "/tmp/gate" {
		t.Errorf("project fields = (%q,%q), want (proj-gate,/tmp/gate)", sess.ProjectID, sess.ProjectPath)
	}
	if sess.DetectionContext == nil || sess.DetectionContext.CWD != "/tmp/gate" {
		t.Errorf("DetectionContext = %+v, want CWD /tmp/gate", sess.DetectionContext)
	}
	if sess.GoalID != "goal-gate" {
		t.Errorf("GoalID = %q, want goal-gate", sess.GoalID)
	}
	if sess.ConversationID == "" {
		t.Error("ConversationID is empty, want a conversation id")
	}

	// Raw row: fixed-width UTC timestamps + persisted columns.
	var (
		createdAt, lastActivity string
		name, description       string
		descUserSet             bool
		origin                  string
		projectID, projectPath  string
		goalID                  string
		detectionRaw            string
	)
	if err := store.db.QueryRow(`
		SELECT created_at, last_activity, name, description, description_user_set,
		       origin, project_id, project_path, goal_id, detection_context
		FROM sessions WHERE id = ?`, params.ID).Scan(
		&createdAt, &lastActivity, &name, &description, &descUserSet,
		&origin, &projectID, &projectPath, &goalID, &detectionRaw,
	); err != nil {
		t.Fatalf("read created row: %v", err)
	}
	wantTS := migrate.IsoTime(created)
	if createdAt != wantTS {
		t.Errorf("stored created_at = %q, want %q (fixed-width UTC from CreatedAt)", createdAt, wantTS)
	}
	if lastActivity != wantTS {
		t.Errorf("stored last_activity = %q, want created_at %q", lastActivity, wantTS)
	}
	if name != "gate-label" || description != "gate description" {
		t.Errorf("stored name/description = (%q,%q)", name, description)
	}
	if !descUserSet {
		t.Error("stored description_user_set = 0, want 1")
	}
	if origin != OriginCLI {
		t.Errorf("stored origin = %q, want %q", origin, OriginCLI)
	}
	if projectID != "proj-gate" || projectPath != "/tmp/gate" {
		t.Errorf("stored project = (%q,%q)", projectID, projectPath)
	}
	if goalID != "goal-gate" {
		t.Errorf("stored goal_id = %q, want goal-gate", goalID)
	}
	var dc DetectionContext
	if err := json.Unmarshal([]byte(detectionRaw), &dc); err != nil {
		t.Errorf("detection_context %q not JSON: %v", detectionRaw, err)
	} else if dc.CWD != "/tmp/gate" {
		t.Errorf("stored detection_context CWD = %q, want /tmp/gate", dc.CWD)
	}

	// Atomicity: exactly one INSERT, zero UPDATEs on sessions.
	rows, err := store.db.Query(`SELECT op FROM gate_create_audit`)
	if err != nil {
		t.Fatalf("read audit: %v", err)
	}
	defer rows.Close()
	inserts, updates := 0, 0
	for rows.Next() {
		var op string
		if err := rows.Scan(&op); err != nil {
			t.Fatalf("scan audit: %v", err)
		}
		switch op {
		case "insert":
			inserts++
		case "update":
			updates++
		}
	}
	if inserts != 1 || updates != 0 {
		t.Errorf("CreateSession wrote sessions with %d INSERTs and %d UPDATEs, want 1 INSERT and 0 UPDATEs (atomic single INSERT)", inserts, updates)
	}
}

// TestGateCreateSessionDefaults pins C-A2 defaults: empty ID mints
// session-<16hex>, empty Name -> "default" (never name=id), zero CreatedAt ->
// now in fixed-width UTC, last_activity == created_at, description_user_set
// defaults false, and an explicit ID with empty Name still gets "default".
func TestGateCreateSessionDefaults(t *testing.T) {
	store := newTestStore(t)
	defer store.Close()
	before := time.Now().UTC()

	sess, err := store.CreateSession(context.Background(), CreateParams{Origin: OriginGUI})
	if err != nil {
		t.Fatalf("CreateSession(defaults): %v", err)
	}
	if !strings.HasPrefix(sess.ID, "session-") || !gateIsHex16(strings.TrimPrefix(sess.ID, "session-")) {
		t.Errorf("minted ID = %q, want session-<16 hex>", sess.ID)
	}
	if sess.Name != "default" {
		t.Errorf("empty Name -> %q, want %q", sess.Name, "default")
	}
	if sess.Description != "" {
		t.Errorf("Description = %q, want empty", sess.Description)
	}
	if sess.DescriptionUserSet {
		t.Error("DescriptionUserSet = true, want false default")
	}
	if sess.Origin != OriginGUI {
		t.Errorf("Origin = %q, want %q", sess.Origin, OriginGUI)
	}
	if !strings.HasPrefix(sess.ConversationID, "conv-") || !gateIsHex16(strings.TrimPrefix(sess.ConversationID, "conv-")) {
		t.Errorf("ConversationID = %q, want minted conv-<16 hex>", sess.ConversationID)
	}
	if sess.CreatedAt.IsZero() || sess.CreatedAt.Before(before.Add(-2*time.Second)) || sess.CreatedAt.After(time.Now().UTC().Add(2*time.Second)) {
		t.Errorf("CreatedAt = %v, want ~now (%v)", sess.CreatedAt, before)
	}
	if !sess.LastActivity.Equal(sess.CreatedAt) {
		t.Errorf("LastActivity = %v, want created_at %v", sess.LastActivity, sess.CreatedAt)
	}

	var createdAt, lastActivity string
	if err := store.db.QueryRow(`SELECT created_at, last_activity FROM sessions WHERE id = ?`, sess.ID).Scan(&createdAt, &lastActivity); err != nil {
		t.Fatalf("read defaults row: %v", err)
	}
	wantTS := migrate.IsoTime(sess.CreatedAt)
	if createdAt != wantTS {
		t.Errorf("stored created_at = %q, want %q (fixed-width UTC)", createdAt, wantTS)
	}
	if lastActivity != wantTS {
		t.Errorf("stored last_activity = %q, want %q", lastActivity, wantTS)
	}

	// No name=id fallback: explicit ID + empty Name -> "default".
	explicit, err := store.CreateSession(context.Background(), CreateParams{
		ID:     "session-gateexplicit01",
		Origin: OriginCLI,
	})
	if err != nil {
		t.Fatalf("CreateSession(explicit id): %v", err)
	}
	if explicit.ID != "session-gateexplicit01" {
		t.Errorf("explicit ID = %q, want session-gateexplicit01", explicit.ID)
	}
	if explicit.Name != "default" {
		t.Errorf("explicit-ID empty Name -> %q, want %q (no name=id fallback)", explicit.Name, "default")
	}
	var storedName string
	if err := store.db.QueryRow(`SELECT name FROM sessions WHERE id = ?`, explicit.ID).Scan(&storedName); err != nil {
		t.Fatalf("read explicit row name: %v", err)
	}
	if storedName != "default" {
		t.Errorf("stored name = %q, want %q", storedName, "default")
	}
}

// TestGateCreateSessionInvalidOrigin pins C-A2 origin validation: an origin
// outside the enum must error and insert nothing.
func TestGateCreateSessionInvalidOrigin(t *testing.T) {
	store := newTestStore(t)
	defer store.Close()

	for _, bad := range []string{"bogus", "TUI", "unknown-surface"} {
		if _, err := store.CreateSession(context.Background(), CreateParams{
			Name:   "bad-origin-" + bad,
			Origin: bad,
		}); err == nil {
			t.Errorf("CreateSession(origin=%q) = nil error, want enum validation error", bad)
		}
	}

	var count int
	if err := store.db.QueryRow(`SELECT COUNT(*) FROM sessions WHERE name LIKE 'bad-origin-%'`).Scan(&count); err != nil {
		t.Fatalf("count rows: %v", err)
	}
	if count != 0 {
		t.Errorf("invalid-origin CreateSession inserted %d rows, want 0", count)
	}
}
