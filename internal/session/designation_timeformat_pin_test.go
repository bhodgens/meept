package session

// F-5 pin (bughunt F report): UpdateDesignation stamps
// designation_created_at / designation_updated_at with nowRecency() — the
// fixed-width sessionRecencyLayout writer every other sessions-table stamp
// uses (issue #173) — never whole-second time.RFC3339, which wrote a second
// timestamp vocabulary into the sessions row.
//
// Red proof: reverting the writer to time.Now().UTC().Format(time.RFC3339)
// fails TestUpdateDesignationStampsFixedWidth (stored width 20, not 30).

import (
	"strings"
	"testing"
	"time"
)

func TestUpdateDesignationStampsFixedWidth(t *testing.T) {
	s := newTestStore(t)
	sess, err := s.Create("test-session")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := s.UpdateDesignation(sess.ID, DesignationWaitingHuman, "test", "high"); err != nil {
		t.Fatalf("UpdateDesignation: %v", err)
	}

	var createdAt, updatedAt string
	if err := s.db.QueryRow(`SELECT designation_created_at, designation_updated_at
		FROM sessions WHERE id = ?`, sess.ID).Scan(&createdAt, &updatedAt); err != nil {
		t.Fatalf("read designation stamps: %v", err)
	}
	for name, got := range map[string]string{"designation_created_at": createdAt, "designation_updated_at": updatedAt} {
		if len(got) != 30 || got[19] != '.' || !strings.HasSuffix(got, "Z") {
			t.Fatalf("%s = %q (%d chars), want the fixed 30-char sessionRecencyLayout shape", name, got, len(got))
		}
		if _, err := time.Parse(time.RFC3339Nano, got); err != nil {
			t.Fatalf("%s = %q must stay RFC3339Nano-parseable: %v", name, got, err)
		}
	}

	// Re-designation preserves the original created_at (existing-status
	// branch) and refreshes updated_at.
	if err := s.UpdateDesignation(sess.ID, DesignationRequiresApproval, "test2", "low"); err != nil {
		t.Fatalf("UpdateDesignation 2: %v", err)
	}
	var createdAt2, updatedAt2 string
	if err := s.db.QueryRow(`SELECT designation_created_at, designation_updated_at
		FROM sessions WHERE id = ?`, sess.ID).Scan(&createdAt2, &updatedAt2); err != nil {
		t.Fatalf("read designation stamps 2: %v", err)
	}
	if createdAt2 != createdAt {
		t.Fatalf("designation_created_at changed across re-designation: %q -> %q", createdAt, createdAt2)
	}
	if len(updatedAt2) != 30 {
		t.Fatalf("designation_updated_at after re-designation = %q (%d chars), want the fixed 30-char shape", updatedAt2, len(updatedAt2))
	}
}
