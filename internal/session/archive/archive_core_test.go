package archive_test

// Focused untagged tests for the archive core (C-H1): eligibility callbacks,
// rollover dry-run/real, and recovery idempotence. The branch gate tests
// (rollover_gate_test.go / recover_gate_test.go) are tagged sf_gate_pending;
// these tests keep the package's untagged suite green while the tagged gate
// awaits the leaf-02 facade.

import (
	"context"
	"database/sql"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	_ "modernc.org/sqlite"

	"github.com/bhodgens/meept/internal/migrate"
	"github.com/bhodgens/meept/internal/session"
	"github.com/bhodgens/meept/internal/session/archive"
)

const acDay = 24 * time.Hour

func acLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

type acFixture struct {
	t          *testing.T
	Hot        *session.SQLiteStore
	Dir        string
	ArchiveDir string
	Mgr        *archive.Manager
}

func acNewFixture(t *testing.T, opts ...archive.Options) *acFixture {
	t.Helper()
	dir := t.TempDir()
	archiveDir := filepath.Join(dir, "archive")
	hot, err := session.NewSQLiteStore(filepath.Join(dir, "sessions.db"), acLogger())
	if err != nil {
		t.Fatalf("NewSQLiteStore: %v", err)
	}
	t.Cleanup(func() {
		if err := hot.Close(); err != nil {
			t.Errorf("close hot: %v", err)
		}
	})
	var optsVal archive.Options
	if len(opts) > 0 {
		optsVal = opts[0]
	}
	mgr, err := archive.NewManagerWithOptions(hot, archiveDir, optsVal)
	if err != nil {
		t.Fatalf("NewManagerWithOptions: %v", err)
	}
	return &acFixture{t: t, Hot: hot, Dir: dir, ArchiveDir: archiveDir, Mgr: mgr}
}

func (f *acFixture) seed(name string, archived bool, at time.Time, contents ...string) string {
	f.t.Helper()
	sess, err := f.Hot.Create(name)
	if err != nil {
		f.t.Fatalf("Create(%s): %v", name, err)
	}
	if len(contents) > 0 {
		msgs := make([]session.Message, 0, len(contents))
		for i, c := range contents {
			role := "user"
			if i%2 == 1 {
				role = "assistant"
			}
			msgs = append(msgs, session.Message{Role: role, Content: c})
		}
		if err := f.Hot.SaveMessages(sess.ID, msgs); err != nil {
			f.t.Fatalf("SaveMessages(%s): %v", name, err)
		}
	}
	if archived {
		if err := f.Hot.Archive(sess.ID, true); err != nil {
			f.t.Fatalf("Archive(%s): %v", name, err)
		}
	}
	iso := migrate.IsoTime(at.UTC())
	if _, err := f.Hot.DB().Exec(`UPDATE sessions SET created_at = ?, last_activity = ? WHERE id = ?`, iso, iso, sess.ID); err != nil {
		f.t.Fatalf("stamp session: %v", err)
	}
	return sess.ID
}

func acContains(list []string, want string) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
}

func acCount(t *testing.T, db *sql.DB, query string, args ...any) int {
	t.Helper()
	var n int
	if err := db.QueryRow(query, args...).Scan(&n); err != nil {
		t.Fatalf("count %q: %v", query, err)
	}
	return n
}

func TestArchiveCoreEligibilityCallbacks(t *testing.T) {
	now := time.Now().UTC()
	leased := ""
	parked := ""
	f := acNewFixture(t, archive.Options{
		Now: func() time.Time { return now },
		LeaseActive: func(_ context.Context, id string) (bool, error) {
			return id == leased, nil
		},
		ParkedTurns: func(_ context.Context, id string) (bool, error) {
			return id == parked, nil
		},
	})
	ctx := context.Background()

	plain := f.seed("ac-plain-old", true, now.Add(-90*acDay), "hello")
	leased = f.seed("ac-leased-old", true, now.Add(-90*acDay), "hello")
	parked = f.seed("ac-parked-old", true, now.Add(-90*acDay), "hello")
	recent := f.seed("ac-recent", true, now.Add(-5*acDay), "hello")

	got, err := f.Mgr.Eligible(ctx, archive.RolloverOptions{})
	if err != nil {
		t.Fatalf("Eligible: %v", err)
	}
	if !acContains(got, plain) {
		t.Errorf("Eligible = %v, want plain %s", got, plain)
	}
	for _, excluded := range []string{leased, parked, recent} {
		if acContains(got, excluded) {
			t.Errorf("Eligible included excluded session %s (got %v)", excluded, got)
		}
	}
}

func TestArchiveCoreRolloverAndRecover(t *testing.T) {
	now := time.Now().UTC()
	old := now.Add(-200 * acDay)
	f := acNewFixture(t, archive.Options{Now: func() time.Time { return now }})
	ctx := context.Background()

	id := f.seed("ac-roll-old", true, old, "msg one", "msg two")
	recent := f.seed("ac-roll-recent", false, now, "stays hot")

	msgs, err := f.Hot.GetMessages(id, 0, 100)
	if err != nil || len(msgs) != 2 {
		t.Fatalf("GetMessages = %v, %v; want 2", msgs, err)
	}
	if err := f.Hot.SetLeafMessageID(id, msgs[1].ID); err != nil {
		t.Fatalf("SetLeafMessageID: %v", err)
	}
	emb := make([]float32, 768)
	emb[0] = 1
	if err := f.Hot.StoreEmbedding(ctx, msgs[0].ID, emb); err != nil {
		t.Fatalf("StoreEmbedding: %v", err)
	}
	if err := f.Hot.SetMessageEdges(id, []session.MessageEdge{{FromIdx: 0, ToIdx: 1}}); err != nil {
		t.Fatalf("SetMessageEdges: %v", err)
	}

	// Dry run writes nothing.
	dry, err := f.Mgr.Rollover(ctx, archive.RolloverOptions{DryRun: true})
	if err != nil {
		t.Fatalf("Rollover dry-run: %v", err)
	}
	if !acContains(dry.Rolled, id) || acContains(dry.Rolled, recent) {
		t.Fatalf("dry run rolled=%v, want only %s", dry.Rolled, id)
	}
	if f.Hot.Get(id) == nil {
		t.Fatal("dry run deleted hot session")
	}
	if files, gErr := filepath.Glob(filepath.Join(f.ArchiveDir, "*.db")); gErr != nil || len(files) != 0 {
		t.Fatalf("dry run created archive files: %v (err=%v)", files, gErr)
	}

	// Real run moves the aggregate into the month bucket.
	rep, err := f.Mgr.Rollover(ctx, archive.RolloverOptions{})
	if err != nil {
		t.Fatalf("Rollover: %v", err)
	}
	if !acContains(rep.Rolled, id) || acContains(rep.Rolled, recent) {
		t.Fatalf("Rollover rolled=%v, want only %s", rep.Rolled, id)
	}
	path := filepath.Join(f.ArchiveDir, "sessions-"+old.UTC().Format("200601")+".db")
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("archive file missing: %v", err)
	}
	if f.Hot.Get(id) != nil {
		t.Fatal("hot session row survived rollover")
	}
	if got := acCount(t, f.Hot.DB(), `SELECT COUNT(*) FROM session_messages WHERE session_id = ?`, id); got != 0 {
		t.Fatalf("hot messages after rollover = %d, want 0", got)
	}
	adb, err := sql.Open("sqlite", "file:"+path+"?mode=ro")
	if err != nil {
		t.Fatalf("open archive ro: %v", err)
	}
	defer func() {
		if cErr := adb.Close(); cErr != nil {
			t.Errorf("close archive: %v", cErr)
		}
	}()
	if got := acCount(t, adb, `SELECT COUNT(*) FROM session_messages WHERE session_id = ?`, id); got != 2 {
		t.Errorf("archive messages = %d, want 2", got)
	}
	if got := acCount(t, adb, `SELECT COUNT(*) FROM session_message_vectors`); got != 1 {
		t.Errorf("archive vectors = %d, want 1", got)
	}
	if got := acCount(t, adb, `SELECT COUNT(*) FROM session_message_edges WHERE session_id = ?`, id); got != 1 {
		t.Errorf("archive edges = %d, want 1", got)
	}
	var state string
	if err := f.Hot.DB().QueryRow(`SELECT state FROM session_rollover_ledger WHERE session_id = ?`, id).Scan(&state); err != nil {
		t.Fatalf("ledger state: %v", err)
	}
	if state != "done" {
		t.Errorf("ledger state = %q, want done", state)
	}

	// Recover is a no-op when only done rows exist.
	rr, err := f.Mgr.Recover(ctx)
	if err != nil {
		t.Fatalf("Recover: %v", err)
	}
	if len(rr.CompletedRollovers) != 0 || len(rr.CompletedThaws) != 0 || len(rr.OrphanArchiveSessions) != 0 {
		t.Errorf("unexpected Recover report: %+v", rr)
	}

	// Simulate an interrupted rollover: ledger committing + hot row restored.
	if _, err := f.Hot.DB().Exec(`UPDATE session_rollover_ledger SET state = 'committing' WHERE session_id = ?`, id); err != nil {
		t.Fatalf("set ledger committing: %v", err)
	}
	if _, err := f.Hot.DB().Exec(
		`INSERT INTO sessions (id, name, conversation_id, created_at, last_activity) VALUES (?, ?, ?, ?, ?)`,
		id, "ac-roll-old", "conv-"+id, migrate.IsoTime(old), migrate.IsoTime(old)); err != nil {
		t.Fatalf("restore hot session: %v", err)
	}
	rr, err = f.Mgr.Recover(ctx)
	if err != nil {
		t.Fatalf("Recover committing: %v", err)
	}
	if !acContains(rr.CompletedRollovers, id) {
		t.Errorf("CompletedRollovers = %v, want %s", rr.CompletedRollovers, id)
	}
	if f.Hot.Get(id) != nil {
		t.Error("Recover left hot session row")
	}
	if err := f.Hot.DB().QueryRow(`SELECT state FROM session_rollover_ledger WHERE session_id = ?`, id).Scan(&state); err != nil {
		t.Fatalf("ledger state after recover: %v", err)
	}
	if state != "done" {
		t.Errorf("ledger state after recover = %q, want done", state)
	}
	rr2, err := f.Mgr.Recover(ctx)
	if err != nil {
		t.Fatalf("Recover second: %v", err)
	}
	if len(rr2.CompletedRollovers) != 0 {
		t.Errorf("second Recover completed %v, want none", rr2.CompletedRollovers)
	}
	if err := f.Mgr.VacuumHot(ctx); err != nil {
		t.Fatalf("VacuumHot: %v", err)
	}
}
