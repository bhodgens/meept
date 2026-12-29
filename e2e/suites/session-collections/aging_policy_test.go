//go:build e2e && collections_pending

// Backend test gate (plans/20261228-collections/01-backend/00T-backend-tests.md
// T2; master contracts C2/C3, requirements R5/R6/R7; matrix F3-F6): aging
// config defaults/validation plus archive eligibility, roll-together, and
// prune semantics with collections.
//
// RED intent: config.AgingConfig lacks KeepHotDays/NeverArchiveHot/
// RollTogether/PruneInsteadOfArchive and the Effective* helpers;
// archive.Options lacks the four new knobs; RolloverReport lacks Pruned; the
// session collection store API is missing. Fails compile-RED until leaves 01
// and 02 land. TESTS ONLY - no production code lives here.
package session_collections_test

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/migrate"
	"github.com/bhodgens/meept/internal/session"
	"github.com/bhodgens/meept/internal/session/archive"
)

const agingPolicyDay = 24 * time.Hour

// agingPolicyNow is the fixed clock for every policy subtest (never wall-clock).
var agingPolicyNow = time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)

func agingDiscardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func agingContains(list []string, want string) bool {
	for _, v := range list {
		if v == want {
			return true
		}
	}
	return false
}

func agingSameSet(t *testing.T, what string, got []string, want ...string) {
	t.Helper()
	g := append([]string(nil), got...)
	sort.Strings(g)
	w := append([]string(nil), want...)
	sort.Strings(w)
	if strings.Join(g, ",") != strings.Join(w, ",") {
		t.Errorf("%s = %v, want %v", what, got, want)
	}
}

type agingCollectionFixture struct {
	t          *testing.T
	hot        *session.SQLiteStore
	archiveDir string
	mgr        *archive.Manager
	now        time.Time
}

func newAgingCollectionFixture(t *testing.T, now time.Time, opts archive.Options) *agingCollectionFixture {
	t.Helper()
	dir := t.TempDir()
	archiveDir := filepath.Join(dir, "archive")
	if err := os.MkdirAll(archiveDir, 0o755); err != nil {
		t.Fatalf("mkdir archive dir: %v", err)
	}
	hot, err := session.NewSQLiteStore(filepath.Join(dir, "sessions.db"), agingDiscardLogger())
	if err != nil {
		t.Fatalf("session.NewSQLiteStore: %v", err)
	}
	t.Cleanup(func() { _ = hot.Close() })
	opts.Now = func() time.Time { return now }
	if opts.GraceDays == 0 {
		opts.GraceDays = 45
	}
	if opts.ColdGraceDays == 0 {
		opts.ColdGraceDays = 365
	}
	mgr, err := archive.NewManagerWithOptions(hot, archiveDir, opts)
	if err != nil {
		t.Fatalf("archive.NewManagerWithOptions: %v", err)
	}
	return &agingCollectionFixture{t: t, hot: hot, archiveDir: archiveDir, mgr: mgr, now: now}
}

// seed creates a session with one message, optional soft-archive, and stamps
// created_at/last_activity to lastActivity (fixed-width UTC via migrate.IsoTime).
func (f *agingCollectionFixture) seed(name string, archived bool, lastActivity time.Time) string {
	f.t.Helper()
	sess, err := f.hot.Create(name)
	if err != nil {
		f.t.Fatalf("Create(%s): %v", name, err)
	}
	if err := f.hot.SaveMessages(sess.ID, []session.Message{{Role: "user", Content: "content " + name}}); err != nil {
		f.t.Fatalf("SaveMessages(%s): %v", name, err)
	}
	if archived {
		if err := f.hot.Archive(sess.ID, true); err != nil {
			f.t.Fatalf("Archive(%s): %v", name, err)
		}
	}
	iso := migrate.IsoTime(lastActivity.UTC())
	if _, err := f.hot.DB().Exec(`UPDATE sessions SET created_at = ?, last_activity = ? WHERE id = ?`, iso, iso, sess.ID); err != nil {
		f.t.Fatalf("stamp session %s: %v", name, err)
	}
	return sess.ID
}

func (f *agingCollectionFixture) collection(name string, memberIDs ...string) *session.Collection {
	f.t.Helper()
	c, err := f.hot.CreateCollection(context.Background(), session.CollectionCreateParams{
		Name:      name,
		MemberIDs: memberIDs,
		AddedBy:   "gate",
	})
	if err != nil {
		f.t.Fatalf("CreateCollection(%s): %v", name, err)
	}
	return c
}

func (f *agingCollectionFixture) eligible() []string {
	f.t.Helper()
	got, err := f.mgr.Eligible(context.Background(), archive.RolloverOptions{})
	if err != nil {
		f.t.Fatalf("Eligible: %v", err)
	}
	sort.Strings(got)
	return got
}

func (f *agingCollectionFixture) roll() *archive.RolloverReport {
	f.t.Helper()
	rep, err := f.mgr.Rollover(context.Background(), archive.RolloverOptions{})
	if err != nil {
		f.t.Fatalf("Rollover: %v", err)
	}
	return rep
}

func agingArchiveBases(t *testing.T, dir string) []string {
	t.Helper()
	matches, err := filepath.Glob(filepath.Join(dir, "*.db"))
	if err != nil {
		t.Fatalf("glob archive dir %s: %v", dir, err)
	}
	out := make([]string, 0, len(matches))
	for _, m := range matches {
		out = append(out, filepath.Base(m))
	}
	sort.Strings(out)
	return out
}

// TestAgingPolicyConfig pins the C2 aging config additions (F3).
func TestAgingPolicyConfig(t *testing.T) {
	t.Run("zero_normalizes_to_defaults", func(t *testing.T) {
		var a config.AgingConfig
		config.NormalizeSessionAgingDefaults(&a)
		if a.KeepHotDays != 90 {
			t.Errorf("KeepHotDays = %d, want 90 default", a.KeepHotDays)
		}
		if !a.EffectiveNeverArchiveHot() {
			t.Error("EffectiveNeverArchiveHot() = false, want true (nil pointer default)")
		}
		if !a.EffectiveRollTogether() {
			t.Error("EffectiveRollTogether() = false, want true (nil pointer default)")
		}
		if a.PruneInsteadOfArchive {
			t.Error("PruneInsteadOfArchive = true, want false default")
		}
		if a.GraceDays != 45 {
			t.Errorf("GraceDays = %d, want 45 (existing default unchanged)", a.GraceDays)
		}
		if a.ColdGraceDays != 365 {
			t.Errorf("ColdGraceDays = %d, want 365 (existing default unchanged)", a.ColdGraceDays)
		}
		if a.IntervalHours != 24 {
			t.Errorf("IntervalHours = %d, want 24 (existing default unchanged)", a.IntervalHours)
		}
	})

	t.Run("explicit_false_pointers", func(t *testing.T) {
		no := false
		a := config.AgingConfig{KeepHotDays: 90, NeverArchiveHot: &no, RollTogether: &no}
		if a.EffectiveNeverArchiveHot() {
			t.Error("EffectiveNeverArchiveHot() = true with explicit false pointer, want false")
		}
		if a.EffectiveRollTogether() {
			t.Error("EffectiveRollTogether() = true with explicit false pointer, want false")
		}
	})

	t.Run("explicit_true_pointers", func(t *testing.T) {
		yes := true
		a := config.AgingConfig{NeverArchiveHot: &yes, RollTogether: &yes}
		if !a.EffectiveNeverArchiveHot() {
			t.Error("EffectiveNeverArchiveHot() = false with explicit true pointer, want true")
		}
		if !a.EffectiveRollTogether() {
			t.Error("EffectiveRollTogether() = false with explicit true pointer, want true")
		}
	})

	t.Run("normalize_preserves_explicit_keep_hot_days", func(t *testing.T) {
		a := config.AgingConfig{KeepHotDays: 30}
		config.NormalizeSessionAgingDefaults(&a)
		if a.KeepHotDays != 30 {
			t.Errorf("KeepHotDays = %d, want explicit 30 preserved", a.KeepHotDays)
		}
	})

	t.Run("validate_keep_hot_days", func(t *testing.T) {
		base := func(keep int) *config.SessionConfig {
			return &config.SessionConfig{Aging: config.AgingConfig{
				KeepHotDays:   keep,
				GraceDays:     45,
				ColdGraceDays: 365,
				IntervalHours: 24,
			}}
		}
		if err := config.ValidateSessionAging(base(0)); err != nil {
			t.Errorf("ValidateSessionAging(KeepHotDays=0) = %v, want nil", err)
		}
		if err := config.ValidateSessionAging(base(90)); err != nil {
			t.Errorf("ValidateSessionAging(KeepHotDays=90) = %v, want nil", err)
		}
		if err := config.ValidateSessionAging(base(-1)); err == nil {
			t.Error("ValidateSessionAging(KeepHotDays=-1) = nil, want error")
		}
	})
}

// TestAgingPolicyEligibility pins R5 eligibility semantics (F4).
func TestAgingPolicyEligibility(t *testing.T) {
	t.Run("never_archive_hot_blocks_members", func(t *testing.T) {
		f := newAgingCollectionFixture(t, agingPolicyNow, archive.Options{
			NeverArchiveHot: true,
			RollTogether:    true,
			KeepHotDays:     90,
		})
		memberArchived := f.seed("member-archived", true, agingPolicyNow.Add(-200*agingPolicyDay))
		memberOpenCold := f.seed("member-open-cold", false, agingPolicyNow.Add(-500*agingPolicyDay))
		nonMember := f.seed("non-member", true, agingPolicyNow.Add(-200*agingPolicyDay))
		f.collection("keeps-hot", memberArchived, memberOpenCold)

		got := f.eligible()
		if agingContains(got, memberArchived) || agingContains(got, memberOpenCold) {
			t.Errorf("Eligible() = %v, want collection members excluded under never_archive_hot", got)
		}
		if !agingContains(got, nonMember) {
			t.Errorf("Eligible() = %v, want non-member %s eligible", got, nonMember)
		}
	})

	t.Run("keep_hot_days_override_members_only", func(t *testing.T) {
		f := newAgingCollectionFixture(t, agingPolicyNow, archive.Options{
			NeverArchiveHot: false,
			RollTogether:    true,
			KeepHotDays:     90,
			GraceDays:       45,
			ColdGraceDays:   365,
		})
		mOldArchived := f.seed("m-old-archived", true, agingPolicyNow.Add(-100*agingPolicyDay))
		mOldOpen := f.seed("m-old-open", false, agingPolicyNow.Add(-100*agingPolicyDay))
		mWithin90Archived := f.seed("m-within-90-archived", true, agingPolicyNow.Add(-60*agingPolicyDay))
		mCurrentMonth := f.seed("m-current-month", true, agingPolicyNow)
		mAttached := f.seed("m-attached", true, agingPolicyNow.Add(-200*agingPolicyDay))
		if err := f.hot.Attach(mAttached, "client-a"); err != nil {
			t.Fatalf("Attach: %v", err)
		}
		mForeground := f.seed("m-foreground", true, agingPolicyNow.Add(-200*agingPolicyDay))
		if err := f.hot.SetForeground(mForeground, true); err != nil {
			t.Fatalf("SetForeground: %v", err)
		}
		nonMemberArchived := f.seed("non-member-archived", true, agingPolicyNow.Add(-60*agingPolicyDay))
		nonMemberOpen := f.seed("non-member-open", false, agingPolicyNow.Add(-60*agingPolicyDay))
		f.collection("override", mOldArchived, mOldOpen, mWithin90Archived, mCurrentMonth, mAttached, mForeground)

		got := f.eligible()
		agingSameSet(t, "Eligible()", got, mOldArchived, mOldOpen, nonMemberArchived)
		if agingContains(got, mWithin90Archived) {
			t.Errorf("Eligible() includes collection member %s within keep_hot_days (archived grace must not apply to members)", mWithin90Archived)
		}
		if agingContains(got, mCurrentMonth) {
			t.Errorf("Eligible() includes current-month member %s (current UTC month exclusion still applies)", mCurrentMonth)
		}
		if agingContains(got, mAttached) {
			t.Errorf("Eligible() includes attached member %s (attached-client exclusion still applies)", mAttached)
		}
		if agingContains(got, mForeground) {
			t.Errorf("Eligible() includes foreground member %s (foreground exclusion still applies)", mForeground)
		}
		if agingContains(got, nonMemberOpen) {
			t.Errorf("Eligible() includes non-member open session %s (non-members keep default rules)", nonMemberOpen)
		}
	})

	t.Run("lease_exclusion_wins_over_keep_hot", func(t *testing.T) {
		leased := ""
		f := newAgingCollectionFixture(t, agingPolicyNow, archive.Options{
			NeverArchiveHot: false,
			RollTogether:    true,
			KeepHotDays:     90,
			LeaseActive: func(ctx context.Context, sessionID string) (bool, error) {
				return sessionID == leased, nil
			},
		})
		member := f.seed("leased-member", true, agingPolicyNow.Add(-200*agingPolicyDay))
		leased = member
		f.collection("leased", member)

		if got := f.eligible(); len(got) != 0 {
			t.Errorf("Eligible() = %v, want empty (live lease exclusion beats keep-hot member)", got)
		}
	})
}

// TestAgingPolicyRollTogether pins R6 roll-together semantics (F5).
func TestAgingPolicyRollTogether(t *testing.T) {
	oldA := time.Date(2024, 1, 10, 8, 0, 0, 0, time.UTC)
	oldB := time.Date(2024, 6, 20, 8, 0, 0, 0, time.UTC)

	t.Run("on_single_file_newest_member_month", func(t *testing.T) {
		f := newAgingCollectionFixture(t, agingPolicyNow, archive.Options{
			NeverArchiveHot: false,
			RollTogether:    true,
			KeepHotDays:     90,
		})
		a := f.seed("rt-a", true, oldA)
		b := f.seed("rt-b", true, oldB)
		c := f.collection("unit", a, b)

		rep := f.roll()
		agingSameSet(t, "Rolled", rep.Rolled, a, b)
		if len(rep.Archives) != 1 {
			t.Fatalf("Archives = %v, want exactly 1 archive file (collection rolls as a unit)", rep.Archives)
		}
		for key, n := range rep.Archives {
			if base := filepath.Base(key); base != "sessions-202406.db" {
				t.Errorf("archive key %q base = %q, want sessions-202406.db (newest member UTC month)", key, base)
			}
			if n != 2 {
				t.Errorf("Archives[%s] = %d, want 2 sessions in the unit file", key, n)
			}
		}
		if files := agingArchiveBases(t, f.archiveDir); strings.Join(files, ",") != "sessions-202406.db" {
			t.Errorf("archive dir files = %v, want [sessions-202406.db]", files)
		}
		if f.hot.Get(a) != nil || f.hot.Get(b) != nil {
			t.Errorf("rolled collection members still present in hot store")
		}
		// Archive rollover KEEPS membership rows: the collection stays intact.
		ctx := context.Background()
		ids, err := f.hot.CollectionIDsForSession(ctx, a)
		if err != nil {
			t.Fatalf("CollectionIDsForSession(%s): %v", a, err)
		}
		if len(ids) != 1 || ids[0] != c.ID {
			t.Errorf("CollectionIDsForSession(%s) after rollover = %v, want [%s]", a, ids, c.ID)
		}
		members, err := f.hot.ListCollectionMembers(ctx, c.ID)
		if err != nil {
			t.Fatalf("ListCollectionMembers after rollover: %v", err)
		}
		if len(members) != 2 {
			t.Errorf("members after rollover = %d, want 2 (archive rollover keeps membership rows)", len(members))
		}
	})

	t.Run("on_skips_whole_collection_when_member_ineligible", func(t *testing.T) {
		f := newAgingCollectionFixture(t, agingPolicyNow, archive.Options{
			NeverArchiveHot: false,
			RollTogether:    true,
			KeepHotDays:     90,
		})
		a := f.seed("skip-a", true, oldA)
		b := f.seed("skip-b", true, oldB)
		if err := f.hot.Attach(b, "client-1"); err != nil {
			t.Fatalf("Attach: %v", err)
		}
		f.collection("blocked", a, b)

		rep := f.roll()
		if len(rep.Rolled) != 0 {
			t.Errorf("Rolled = %v, want empty when one member is ineligible", rep.Rolled)
		}
		if !agingContains(rep.Skipped, a) || !agingContains(rep.Skipped, b) {
			t.Errorf("Skipped = %v, want both members %s and %s skipped", rep.Skipped, a, b)
		}
		if f.hot.Get(a) == nil || f.hot.Get(b) == nil {
			t.Errorf("collection member removed from hot despite skipped unit roll")
		}
		if files := agingArchiveBases(t, f.archiveDir); len(files) != 0 {
			t.Errorf("archive files created for skipped collection: %v", files)
		}
	})

	t.Run("off_per_member_month", func(t *testing.T) {
		f := newAgingCollectionFixture(t, agingPolicyNow, archive.Options{
			NeverArchiveHot: false,
			RollTogether:    false,
			KeepHotDays:     90,
		})
		a := f.seed("split-a", true, oldA)
		b := f.seed("split-b", true, oldB)
		f.collection("split", a, b)

		rep := f.roll()
		agingSameSet(t, "Rolled", rep.Rolled, a, b)
		if len(rep.Archives) != 2 {
			t.Fatalf("Archives = %v, want 2 archive files (roll_together off rolls per member month)", rep.Archives)
		}
		want := []string{"sessions-202401.db", "sessions-202406.db"}
		sort.Strings(want)
		files := agingArchiveBases(t, f.archiveDir)
		if strings.Join(files, ",") != strings.Join(want, ",") {
			t.Errorf("archive dir files = %v, want %v", files, want)
		}
	})
}

// TestAgingPolicyPrune pins R7 prune_instead_of_archive semantics (F6).
func TestAgingPolicyPrune(t *testing.T) {
	old := time.Date(2024, 1, 10, 8, 0, 0, 0, time.UTC)

	t.Run("prune_deletes_without_archive_and_clears_membership", func(t *testing.T) {
		f := newAgingCollectionFixture(t, agingPolicyNow, archive.Options{
			NeverArchiveHot:       false,
			RollTogether:          false,
			KeepHotDays:           90,
			PruneInsteadOfArchive: true,
		})
		id := f.seed("prune-me", true, old)
		c := f.collection("pruned", id)

		rep := f.roll()
		if !agingContains(rep.Pruned, id) {
			t.Errorf("Pruned = %v, want session %s", rep.Pruned, id)
		}
		if agingContains(rep.Rolled, id) {
			t.Errorf("Rolled = %v, must not contain pruned session %s", rep.Rolled, id)
		}
		if f.hot.Get(id) != nil {
			t.Errorf("pruned session %s still present in hot store", id)
		}
		if files := agingArchiveBases(t, f.archiveDir); len(files) != 0 {
			t.Errorf("prune wrote archive files: %v", files)
		}
		ctx := context.Background()
		if _, err := f.hot.GetCollection(ctx, c.ID); err != nil {
			t.Errorf("collection disappeared after member prune: %v", err)
		}
		members, err := f.hot.ListCollectionMembers(ctx, c.ID)
		if err != nil {
			t.Fatalf("ListCollectionMembers after prune: %v", err)
		}
		if len(members) != 0 {
			t.Errorf("members after prune = %d, want 0 (prune removes the pruned session's membership rows)", len(members))
		}
	})

	t.Run("never_archive_hot_blocks_prune", func(t *testing.T) {
		f := newAgingCollectionFixture(t, agingPolicyNow, archive.Options{
			NeverArchiveHot:       true,
			RollTogether:          true,
			KeepHotDays:           90,
			PruneInsteadOfArchive: true,
		})
		id := f.seed("keep-member", true, old)
		f.collection("kept", id)

		rep := f.roll()
		if len(rep.Pruned) != 0 {
			t.Errorf("Pruned = %v, want empty (never_archive_hot blocks prune for collection members)", rep.Pruned)
		}
		if f.hot.Get(id) == nil {
			t.Errorf("collection member %s pruned despite never_archive_hot", id)
		}
	})
}
