//go:build e2e

// Backend test gate (plans/20261228-collections/01-backend/00T-backend-tests.md
// T1; master contract C1; matrix F1/F2): collections data model and store
// semantics pinned for both SQLiteStore and MemoryStore.
//
// RED intent: internal/session does not yet declare Collection,
// CollectionMember, CollectionCreateParams, CollectionUpdateParams,
// ErrCollectionNameTaken, ErrCollectionNotFound or the Store collection
// methods, so this file fails compile-RED until 01-collections-store lands.
// TESTS ONLY - no production code lives here.
package session_collections_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/migrate"
	"github.com/bhodgens/meept/internal/session"
)

func collectionsStoreLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func collectionsNewSQLite(t *testing.T) *session.SQLiteStore {
	t.Helper()
	st, err := session.NewSQLiteStore(filepath.Join(t.TempDir(), "sessions.db"), collectionsStoreLogger())
	if err != nil {
		t.Fatalf("session.NewSQLiteStore: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func collectionsNewMemory(t *testing.T) *session.MemoryStore {
	t.Helper()
	return session.NewMemoryStore(collectionsStoreLogger())
}

func collectionsSeedSession(t *testing.T, st session.Store, name string) string {
	t.Helper()
	sess, err := st.Create(name)
	if err != nil {
		t.Fatalf("Create(%s): %v", name, err)
	}
	return sess.ID
}

func collectionsSameSet(t *testing.T, what string, got []string, want ...string) {
	t.Helper()
	g := append([]string(nil), got...)
	sort.Strings(g)
	w := append([]string(nil), want...)
	sort.Strings(w)
	if strings.Join(g, ",") != strings.Join(w, ",") {
		t.Errorf("%s = %v, want %v", what, got, want)
	}
}

func collectionsJoinIDs(ids []string) string { return strings.Join(ids, ",") }

func collectionsSQLCount(t *testing.T, st *session.SQLiteStore, query string, args ...any) int {
	t.Helper()
	var n int
	if err := st.DB().QueryRow(query, args...).Scan(&n); err != nil {
		t.Fatalf("count query %q: %v", query, err)
	}
	return n
}

// TestCollectionsStore runs the C1 store matrix against SQLiteStore and
// MemoryStore (F1/F2).
func TestCollectionsStore(t *testing.T) {
	impls := []struct {
		name string
		make func(*testing.T) session.Store
	}{
		{name: "sqlite", make: func(t *testing.T) session.Store { return collectionsNewSQLite(t) }},
		{name: "memory", make: func(t *testing.T) session.Store { return collectionsNewMemory(t) }},
	}
	for _, impl := range impls {
		impl := impl
		t.Run(impl.name, func(t *testing.T) {
			t.Run("create_get_list", func(t *testing.T) { collectionsStoreCreateGetList(t, impl.make) })
			t.Run("update", func(t *testing.T) { collectionsStoreUpdate(t, impl.make) })
			t.Run("delete", func(t *testing.T) { collectionsStoreDelete(t, impl.make) })
			t.Run("members", func(t *testing.T) { collectionsStoreMembers(t, impl.make) })
			t.Run("automations", func(t *testing.T) { collectionsStoreAutomations(t, impl.make) })
			t.Run("delete_session_keeps_collection", func(t *testing.T) { collectionsStoreDeleteSession(t, impl.make) })
		})
	}
}

func collectionsStoreCreateGetList(t *testing.T, makeStore func(*testing.T) session.Store) {
	t.Helper()
	ctx := context.Background()
	st := makeStore(t)
	sidA := collectionsSeedSession(t, st, "seed-a")
	sidB := collectionsSeedSession(t, st, "seed-b")

	c, err := st.CreateCollection(ctx, session.CollectionCreateParams{
		OwnerID:     "owner-a",
		Name:        "  work  ",
		Description: "first collection",
		MemberIDs:   []string{sidA, sidB},
		AddedBy:     "alice",
	})
	if err != nil {
		t.Fatalf("CreateCollection: %v", err)
	}
	idPattern := regexp.MustCompile(`^coll-[0-9a-f]{16}$`)
	if !idPattern.MatchString(c.ID) {
		t.Errorf("minted collection id = %q, want coll-<16 hex>", c.ID)
	}
	if c.Name != "work" {
		t.Errorf("Name = %q, want trimmed %q", c.Name, "work")
	}
	if c.OwnerID != "owner-a" {
		t.Errorf("OwnerID = %q, want owner-a", c.OwnerID)
	}
	if c.Description != "first collection" {
		t.Errorf("Description = %q, want %q", c.Description, "first collection")
	}
	if collectionsJoinIDs(c.MemberIDs) != collectionsJoinIDs([]string{sidA, sidB}) {
		t.Errorf("MemberIDs = %v, want [%s %s]", c.MemberIDs, sidA, sidB)
	}
	if c.CreatedAt == "" || c.UpdatedAt == "" {
		t.Errorf("CreatedAt/UpdatedAt = %q/%q, want non-empty", c.CreatedAt, c.UpdatedAt)
	}
	if _, err := migrate.ParseIsoTime(c.CreatedAt); err != nil {
		t.Errorf("CreatedAt %q not migrate.IsoTime: %v", c.CreatedAt, err)
	}
	if _, err := migrate.ParseIsoTime(c.UpdatedAt); err != nil {
		t.Errorf("UpdatedAt %q not migrate.IsoTime: %v", c.UpdatedAt, err)
	}

	// A supplied ID is kept verbatim.
	custom, err := st.CreateCollection(ctx, session.CollectionCreateParams{
		ID:      "coll-supplied-0001",
		OwnerID: "owner-a",
		Name:    "custom",
	})
	if err != nil {
		t.Fatalf("CreateCollection(supplied id): %v", err)
	}
	if custom.ID != "coll-supplied-0001" {
		t.Errorf("supplied ID = %q, want coll-supplied-0001", custom.ID)
	}

	// Empty and whitespace-only names are rejected.
	for _, bad := range []string{"", "   ", "\t\n"} {
		if _, err := st.CreateCollection(ctx, session.CollectionCreateParams{Name: bad}); err == nil {
			t.Errorf("CreateCollection(name=%q) = nil error, want error", bad)
		}
	}

	// Duplicate (owner_id, name) -> ErrCollectionNameTaken (trimmed name collides).
	if _, err := st.CreateCollection(ctx, session.CollectionCreateParams{OwnerID: "owner-a", Name: " work "}); !errors.Is(err, session.ErrCollectionNameTaken) {
		t.Errorf("duplicate name error = %v, want ErrCollectionNameTaken", err)
	}
	// Same name under a different owner is allowed.
	other, err := st.CreateCollection(ctx, session.CollectionCreateParams{OwnerID: "owner-b", Name: "work"})
	if err != nil {
		t.Fatalf("CreateCollection(other owner): %v", err)
	}

	// GetCollection round-trip.
	got, err := st.GetCollection(ctx, c.ID)
	if err != nil {
		t.Fatalf("GetCollection(%s): %v", c.ID, err)
	}
	if got.ID != c.ID || got.Name != "work" || got.OwnerID != "owner-a" {
		t.Errorf("GetCollection = %+v, want id=%s name=work owner=owner-a", got, c.ID)
	}
	if collectionsJoinIDs(got.MemberIDs) != collectionsJoinIDs([]string{sidA, sidB}) {
		t.Errorf("GetCollection MemberIDs = %v, want [%s %s]", got.MemberIDs, sidA, sidB)
	}
	if _, err := st.GetCollection(ctx, "coll-missing"); !errors.Is(err, session.ErrCollectionNotFound) {
		t.Errorf("GetCollection(missing) error = %v, want ErrCollectionNotFound", err)
	}

	// ListCollections("") lists all owners; owner-scoped listing narrows.
	all, err := st.ListCollections(ctx, "")
	if err != nil {
		t.Fatalf("ListCollections(\"\"): %v", err)
	}
	allIDs := make([]string, 0, len(all))
	for _, row := range all {
		allIDs = append(allIDs, row.ID)
	}
	collectionsSameSet(t, "ListCollections(\"\")", allIDs, c.ID, custom.ID, other.ID)

	ownedA, err := st.ListCollections(ctx, "owner-a")
	if err != nil {
		t.Fatalf("ListCollections(owner-a): %v", err)
	}
	ownedAIDs := make([]string, 0, len(ownedA))
	for _, row := range ownedA {
		ownedAIDs = append(ownedAIDs, row.ID)
	}
	collectionsSameSet(t, "ListCollections(owner-a)", ownedAIDs, c.ID, custom.ID)

	ownedB, err := st.ListCollections(ctx, "owner-b")
	if err != nil {
		t.Fatalf("ListCollections(owner-b): %v", err)
	}
	if len(ownedB) != 1 || ownedB[0].ID != other.ID {
		t.Errorf("ListCollections(owner-b) = %+v, want only %s", ownedB, other.ID)
	}

	none, err := st.ListCollections(ctx, "owner-none")
	if err != nil {
		t.Fatalf("ListCollections(owner-none): %v", err)
	}
	if len(none) != 0 {
		t.Errorf("ListCollections(owner-none) = %+v, want empty", none)
	}
}

func collectionsStoreUpdate(t *testing.T, makeStore func(*testing.T) session.Store) {
	t.Helper()
	ctx := context.Background()
	st := makeStore(t)
	c, err := st.CreateCollection(ctx, session.CollectionCreateParams{
		OwnerID:     "owner-a",
		Name:        "alpha",
		Description: "desc-1",
	})
	if err != nil {
		t.Fatalf("CreateCollection: %v", err)
	}

	time.Sleep(2 * time.Millisecond)
	name := "beta"
	upd, err := st.UpdateCollection(ctx, c.ID, session.CollectionUpdateParams{Name: &name})
	if err != nil {
		t.Fatalf("UpdateCollection(name): %v", err)
	}
	if upd.Name != "beta" {
		t.Errorf("Name after update = %q, want beta", upd.Name)
	}
	if upd.Description != "desc-1" {
		t.Errorf("Description = %q, want nil field left unchanged (desc-1)", upd.Description)
	}
	if upd.CreatedAt != c.CreatedAt {
		t.Errorf("created_at changed on update: %q -> %q", c.CreatedAt, upd.CreatedAt)
	}
	createdAt, err := migrate.ParseIsoTime(c.CreatedAt)
	if err != nil {
		t.Fatalf("parse created_at: %v", err)
	}
	updatedAt, err := migrate.ParseIsoTime(upd.UpdatedAt)
	if err != nil {
		t.Fatalf("parse updated_at: %v", err)
	}
	if !updatedAt.After(createdAt) {
		t.Errorf("updated_at %q not refreshed after created_at %q", upd.UpdatedAt, c.CreatedAt)
	}

	desc := "desc-2"
	upd2, err := st.UpdateCollection(ctx, c.ID, session.CollectionUpdateParams{Description: &desc})
	if err != nil {
		t.Fatalf("UpdateCollection(description): %v", err)
	}
	if upd2.Name != "beta" {
		t.Errorf("Name = %q after description-only update, want beta left unchanged", upd2.Name)
	}
	if upd2.Description != "desc-2" {
		t.Errorf("Description = %q, want desc-2", upd2.Description)
	}
	persisted, err := st.GetCollection(ctx, c.ID)
	if err != nil {
		t.Fatalf("GetCollection after update: %v", err)
	}
	if persisted.Name != "beta" || persisted.Description != "desc-2" {
		t.Errorf("persisted = (%q, %q), want (beta, desc-2)", persisted.Name, persisted.Description)
	}

	// Empty name via update is rejected.
	empty := "   "
	if _, err := st.UpdateCollection(ctx, c.ID, session.CollectionUpdateParams{Name: &empty}); err == nil {
		t.Error("UpdateCollection(whitespace name) = nil error, want error")
	}

	// Unknown id -> ErrCollectionNotFound.
	if _, err := st.UpdateCollection(ctx, "coll-missing", session.CollectionUpdateParams{Name: &name}); !errors.Is(err, session.ErrCollectionNotFound) {
		t.Errorf("UpdateCollection(missing) error = %v, want ErrCollectionNotFound", err)
	}

	// Duplicate name via update -> ErrCollectionNameTaken.
	if _, err := st.CreateCollection(ctx, session.CollectionCreateParams{OwnerID: "owner-a", Name: "gamma"}); err != nil {
		t.Fatalf("CreateCollection(gamma): %v", err)
	}
	take := "gamma"
	if _, err := st.UpdateCollection(ctx, c.ID, session.CollectionUpdateParams{Name: &take}); !errors.Is(err, session.ErrCollectionNameTaken) {
		t.Errorf("UpdateCollection(duplicate name) error = %v, want ErrCollectionNameTaken", err)
	}
}

func collectionsStoreDelete(t *testing.T, makeStore func(*testing.T) session.Store) {
	t.Helper()
	ctx := context.Background()
	st := makeStore(t)
	sid := collectionsSeedSession(t, st, "keep-me")
	c, err := st.CreateCollection(ctx, session.CollectionCreateParams{Name: "to-delete", MemberIDs: []string{sid}})
	if err != nil {
		t.Fatalf("CreateCollection: %v", err)
	}

	if err := st.DeleteCollection(ctx, "coll-missing"); !errors.Is(err, session.ErrCollectionNotFound) {
		t.Errorf("DeleteCollection(missing) error = %v, want ErrCollectionNotFound", err)
	}
	if err := st.DeleteCollection(ctx, c.ID); err != nil {
		t.Fatalf("DeleteCollection: %v", err)
	}
	if _, err := st.GetCollection(ctx, c.ID); !errors.Is(err, session.ErrCollectionNotFound) {
		t.Errorf("GetCollection after delete = %v, want ErrCollectionNotFound", err)
	}
	if _, err := st.ListCollectionMembers(ctx, c.ID); !errors.Is(err, session.ErrCollectionNotFound) {
		t.Errorf("ListCollectionMembers after delete = %v, want ErrCollectionNotFound", err)
	}
	// Deleting a collection never touches sessions.
	if sess := st.Get(sid); sess == nil {
		t.Errorf("DeleteCollection removed member session %s", sid)
	}
	ids, err := st.CollectionIDsForSession(ctx, sid)
	if err != nil {
		t.Fatalf("CollectionIDsForSession: %v", err)
	}
	if len(ids) != 0 {
		t.Errorf("CollectionIDsForSession(%s) after delete = %v, want empty", sid, ids)
	}
}

func collectionsStoreMembers(t *testing.T, makeStore func(*testing.T) session.Store) {
	t.Helper()
	ctx := context.Background()
	st := makeStore(t)
	sid1 := collectionsSeedSession(t, st, "m1")
	sid2 := collectionsSeedSession(t, st, "m2")
	sid3 := collectionsSeedSession(t, st, "m3")

	c, err := st.CreateCollection(ctx, session.CollectionCreateParams{Name: "members"})
	if err != nil {
		t.Fatalf("CreateCollection: %v", err)
	}
	if len(c.MemberIDs) != 0 {
		t.Errorf("new collection MemberIDs = %v, want empty", c.MemberIDs)
	}

	first, err := st.AddCollectionMember(ctx, c.ID, sid1, "note-1", "alice")
	if err != nil {
		t.Fatalf("AddCollectionMember(%s): %v", sid1, err)
	}
	if collectionsJoinIDs(first.MemberIDs) != sid1 {
		t.Errorf("MemberIDs after first add = %v, want [%s]", first.MemberIDs, sid1)
	}
	second, err := st.AddCollectionMember(ctx, c.ID, sid2, "note-2", "bob")
	if err != nil {
		t.Fatalf("AddCollectionMember(%s): %v", sid2, err)
	}
	if collectionsJoinIDs(second.MemberIDs) != collectionsJoinIDs([]string{sid1, sid2}) {
		t.Errorf("MemberIDs after second add = %v, want [%s %s]", second.MemberIDs, sid1, sid2)
	}

	// Add is idempotent: existing pair -> no error, position unchanged, one row.
	dup, err := st.AddCollectionMember(ctx, c.ID, sid1, "another note", "carol")
	if err != nil {
		t.Fatalf("idempotent AddCollectionMember: %v", err)
	}
	if len(dup.MemberIDs) != 2 {
		t.Errorf("MemberIDs after duplicate add = %v, want 2 entries", dup.MemberIDs)
	}
	members, err := st.ListCollectionMembers(ctx, c.ID)
	if err != nil {
		t.Fatalf("ListCollectionMembers: %v", err)
	}
	if len(members) != 2 {
		t.Fatalf("ListCollectionMembers len = %d, want 2: %+v", len(members), members)
	}
	if members[0].SessionID != sid1 || members[0].Position != 0 {
		t.Errorf("member[0] = %+v, want session=%s position=0", members[0], sid1)
	}
	if members[1].SessionID != sid2 || members[1].Position != 1 {
		t.Errorf("member[1] = %+v, want session=%s position=1", members[1], sid2)
	}
	if members[0].Note != "note-1" || members[0].AddedBy != "alice" {
		t.Errorf("member[0] note/added_by = (%q,%q), want (note-1, alice)", members[0].Note, members[0].AddedBy)
	}
	if members[0].AddedAt == "" {
		t.Error("member[0].AddedAt is empty")
	} else if _, err := migrate.ParseIsoTime(members[0].AddedAt); err != nil {
		t.Errorf("member[0].AddedAt %q not migrate.IsoTime: %v", members[0].AddedAt, err)
	}

	ids1, err := st.CollectionIDsForSession(ctx, sid1)
	if err != nil {
		t.Fatalf("CollectionIDsForSession(%s): %v", sid1, err)
	}
	if len(ids1) != 1 || ids1[0] != c.ID {
		t.Errorf("CollectionIDsForSession(%s) = %v, want [%s]", sid1, ids1, c.ID)
	}
	ids3, err := st.CollectionIDsForSession(ctx, sid3)
	if err != nil {
		t.Fatalf("CollectionIDsForSession(%s): %v", sid3, err)
	}
	if len(ids3) != 0 {
		t.Errorf("CollectionIDsForSession(%s) = %v, want empty", sid3, ids3)
	}
	noneIDs, err := st.CollectionIDsForSession(ctx, "session-does-not-exist")
	if err != nil {
		t.Fatalf("CollectionIDsForSession(unknown): %v", err)
	}
	if len(noneIDs) != 0 {
		t.Errorf("CollectionIDsForSession(unknown) = %v, want empty", noneIDs)
	}

	// Remove member returns the updated collection; missing pair is idempotent.
	removed, err := st.RemoveCollectionMember(ctx, c.ID, sid1)
	if err != nil {
		t.Fatalf("RemoveCollectionMember(%s): %v", sid1, err)
	}
	if collectionsJoinIDs(removed.MemberIDs) != sid2 {
		t.Errorf("MemberIDs after remove = %v, want [%s]", removed.MemberIDs, sid2)
	}
	again, err := st.RemoveCollectionMember(ctx, c.ID, sid1)
	if err != nil {
		t.Fatalf("idempotent RemoveCollectionMember: %v", err)
	}
	if collectionsJoinIDs(again.MemberIDs) != sid2 {
		t.Errorf("MemberIDs after repeat remove = %v, want [%s]", again.MemberIDs, sid2)
	}

	// Unknown collection errors on member operations.
	if _, err := st.AddCollectionMember(ctx, "coll-missing", sid1, "", ""); !errors.Is(err, session.ErrCollectionNotFound) {
		t.Errorf("AddCollectionMember(missing) error = %v, want ErrCollectionNotFound", err)
	}
	if _, err := st.RemoveCollectionMember(ctx, "coll-missing", sid1); !errors.Is(err, session.ErrCollectionNotFound) {
		t.Errorf("RemoveCollectionMember(missing) error = %v, want ErrCollectionNotFound", err)
	}
	if _, err := st.ListCollectionMembers(ctx, "coll-missing"); !errors.Is(err, session.ErrCollectionNotFound) {
		t.Errorf("ListCollectionMembers(missing) error = %v, want ErrCollectionNotFound", err)
	}

	// Ordering: MemberIDs follows (position, added_at, session_id); adding a
	// new member uses position = max(position)+1.
	ord, err := st.CreateCollection(ctx, session.CollectionCreateParams{Name: "ordering", MemberIDs: []string{sid3, sid1}})
	if err != nil {
		t.Fatalf("CreateCollection(ordering): %v", err)
	}
	if collectionsJoinIDs(ord.MemberIDs) != collectionsJoinIDs([]string{sid3, sid1}) {
		t.Errorf("initial ordering MemberIDs = %v, want [%s %s]", ord.MemberIDs, sid3, sid1)
	}
	ord2, err := st.AddCollectionMember(ctx, ord.ID, sid2, "", "tester")
	if err != nil {
		t.Fatalf("AddCollectionMember(ordering %s): %v", sid2, err)
	}
	if collectionsJoinIDs(ord2.MemberIDs) != collectionsJoinIDs([]string{sid3, sid1, sid2}) {
		t.Errorf("MemberIDs after add = %v, want [%s %s %s]", ord2.MemberIDs, sid3, sid1, sid2)
	}
	if _, err := st.RemoveCollectionMember(ctx, ord.ID, sid1); err != nil {
		t.Fatalf("RemoveCollectionMember(ordering %s): %v", sid1, err)
	}
	ord4, err := st.AddCollectionMember(ctx, ord.ID, sid1, "", "tester")
	if err != nil {
		t.Fatalf("AddCollectionMember(ordering readd %s): %v", sid1, err)
	}
	if collectionsJoinIDs(ord4.MemberIDs) != collectionsJoinIDs([]string{sid3, sid2, sid1}) {
		t.Errorf("MemberIDs after remove+readd = %v, want [%s %s %s] (max(position)+1)", ord4.MemberIDs, sid3, sid2, sid1)
	}
	ordMembers, err := st.ListCollectionMembers(ctx, ord.ID)
	if err != nil {
		t.Fatalf("ListCollectionMembers(ordering): %v", err)
	}
	if len(ordMembers) != 3 {
		t.Fatalf("ordering members len = %d, want 3", len(ordMembers))
	}
	wantPositions := []int{0, 2, 3}
	for i, m := range ordMembers {
		if m.Position != wantPositions[i] {
			t.Errorf("ordering member[%d] position = %d, want %d (positions follow max+1)", i, m.Position, wantPositions[i])
		}
	}
}

func collectionsStoreAutomations(t *testing.T, makeStore func(*testing.T) session.Store) {
	t.Helper()
	ctx := context.Background()
	st := makeStore(t)

	// Fresh collection: AutomationIDs is non-nil empty.
	plain, err := st.CreateCollection(ctx, session.CollectionCreateParams{Name: "plain-automations"})
	if err != nil {
		t.Fatalf("CreateCollection(plain): %v", err)
	}
	if plain.AutomationIDs == nil || len(plain.AutomationIDs) != 0 {
		t.Errorf("fresh collection AutomationIDs = %#v, want non-nil empty slice", plain.AutomationIDs)
	}

	// Create-time automation ids are inserted in order with positions 0..n-1.
	c, err := st.CreateCollection(ctx, session.CollectionCreateParams{
		Name:          "automations",
		AutomationIDs: []string{"auto-a", "auto-b"},
		AddedBy:       "alice",
	})
	if err != nil {
		t.Fatalf("CreateCollection(automations): %v", err)
	}
	if collectionsJoinIDs(c.AutomationIDs) != "auto-a,auto-b" {
		t.Errorf("create AutomationIDs = %v, want [auto-a auto-b]", c.AutomationIDs)
	}
	list, err := st.ListCollectionAutomations(ctx, c.ID)
	if err != nil {
		t.Fatalf("ListCollectionAutomations: %v", err)
	}
	if len(list) != 2 {
		t.Fatalf("ListCollectionAutomations len = %d, want 2: %+v", len(list), list)
	}
	for i, want := range []string{"auto-a", "auto-b"} {
		if list[i].CollectionID != c.ID || list[i].AutomationID != want || list[i].Position != i {
			t.Errorf("automation[%d] = %+v, want collection=%s automation=%s position=%d", i, list[i], c.ID, want, i)
		}
		if list[i].AddedBy != "alice" {
			t.Errorf("automation[%d] AddedBy = %q, want alice", i, list[i].AddedBy)
		}
		if list[i].AddedAt == "" {
			t.Errorf("automation[%d] AddedAt is empty", i)
		} else if _, err := migrate.ParseIsoTime(list[i].AddedAt); err != nil {
			t.Errorf("automation[%d] AddedAt %q not migrate.IsoTime: %v", i, list[i].AddedAt, err)
		}
	}

	// Add is idempotent; new automation gets max(position)+1.
	added, err := st.AddCollectionAutomation(ctx, c.ID, "auto-c", "bob")
	if err != nil {
		t.Fatalf("AddCollectionAutomation(auto-c): %v", err)
	}
	if collectionsJoinIDs(added.AutomationIDs) != "auto-a,auto-b,auto-c" {
		t.Errorf("AutomationIDs after add = %v, want [auto-a auto-b auto-c]", added.AutomationIDs)
	}
	dup, err := st.AddCollectionAutomation(ctx, c.ID, "auto-a", "carol")
	if err != nil {
		t.Fatalf("idempotent AddCollectionAutomation(auto-a): %v", err)
	}
	if collectionsJoinIDs(dup.AutomationIDs) != "auto-a,auto-b,auto-c" {
		t.Errorf("AutomationIDs after duplicate add = %v, want unchanged", dup.AutomationIDs)
	}
	list, err = st.ListCollectionAutomations(ctx, c.ID)
	if err != nil {
		t.Fatalf("ListCollectionAutomations after add: %v", err)
	}
	if len(list) != 3 || list[2].AutomationID != "auto-c" || list[2].Position != 2 {
		t.Errorf("automations after add = %+v, want auto-c at position 2", list)
	}

	// AutomationIDs populated on Get/List and preserved by session member ops.
	got, err := st.GetCollection(ctx, c.ID)
	if err != nil {
		t.Fatalf("GetCollection: %v", err)
	}
	if collectionsJoinIDs(got.AutomationIDs) != "auto-a,auto-b,auto-c" {
		t.Errorf("GetCollection AutomationIDs = %v, want [auto-a auto-b auto-c]", got.AutomationIDs)
	}
	all, err := st.ListCollections(ctx, "")
	if err != nil {
		t.Fatalf("ListCollections: %v", err)
	}
	foundListed := false
	for _, row := range all {
		if row.ID != c.ID {
			continue
		}
		foundListed = true
		if collectionsJoinIDs(row.AutomationIDs) != "auto-a,auto-b,auto-c" {
			t.Errorf("ListCollections AutomationIDs = %v, want [auto-a auto-b auto-c]", row.AutomationIDs)
		}
	}
	if !foundListed {
		t.Errorf("ListCollections missing %s", c.ID)
	}
	sid := collectionsSeedSession(t, st, "auto-session")
	withSession, err := st.AddCollectionMember(ctx, c.ID, sid, "", "bob")
	if err != nil {
		t.Fatalf("AddCollectionMember: %v", err)
	}
	if collectionsJoinIDs(withSession.AutomationIDs) != "auto-a,auto-b,auto-c" {
		t.Errorf("AutomationIDs after AddCollectionMember = %v, want preserved", withSession.AutomationIDs)
	}
	renamed := "automations-renamed"
	updated, err := st.UpdateCollection(ctx, c.ID, session.CollectionUpdateParams{Name: &renamed})
	if err != nil {
		t.Fatalf("UpdateCollection: %v", err)
	}
	if collectionsJoinIDs(updated.AutomationIDs) != "auto-a,auto-b,auto-c" {
		t.Errorf("AutomationIDs after UpdateCollection = %v, want preserved", updated.AutomationIDs)
	}

	// Remove is idempotent; re-add moves to the end (max(position)+1).
	removed, err := st.RemoveCollectionAutomation(ctx, c.ID, "auto-a")
	if err != nil {
		t.Fatalf("RemoveCollectionAutomation(auto-a): %v", err)
	}
	if collectionsJoinIDs(removed.AutomationIDs) != "auto-b,auto-c" {
		t.Errorf("AutomationIDs after remove = %v, want [auto-b auto-c]", removed.AutomationIDs)
	}
	again, err := st.RemoveCollectionAutomation(ctx, c.ID, "auto-a")
	if err != nil {
		t.Fatalf("idempotent RemoveCollectionAutomation(auto-a): %v", err)
	}
	if collectionsJoinIDs(again.AutomationIDs) != "auto-b,auto-c" {
		t.Errorf("AutomationIDs after repeat remove = %v, want unchanged", again.AutomationIDs)
	}
	readded, err := st.AddCollectionAutomation(ctx, c.ID, "auto-a", "tester")
	if err != nil {
		t.Fatalf("AddCollectionAutomation(readd auto-a): %v", err)
	}
	if collectionsJoinIDs(readded.AutomationIDs) != "auto-b,auto-c,auto-a" {
		t.Errorf("AutomationIDs after remove+readd = %v, want [auto-b auto-c auto-a]", readded.AutomationIDs)
	}
	list, err = st.ListCollectionAutomations(ctx, c.ID)
	if err != nil {
		t.Fatalf("ListCollectionAutomations(ordering): %v", err)
	}
	wantPositions := []int{1, 2, 3}
	if len(list) != 3 {
		t.Fatalf("ordering automations len = %d, want 3", len(list))
	}
	for i, a := range list {
		if a.Position != wantPositions[i] {
			t.Errorf("ordering automation[%d] position = %d, want %d", i, a.Position, wantPositions[i])
		}
	}

	// Empty automation id and unknown collection errors.
	if _, err := st.AddCollectionAutomation(ctx, c.ID, "", "bob"); err == nil {
		t.Error("AddCollectionAutomation(empty) = nil error, want error")
	}
	if _, err := st.RemoveCollectionAutomation(ctx, c.ID, ""); err == nil {
		t.Error("RemoveCollectionAutomation(empty) = nil error, want error")
	}
	if _, err := st.AddCollectionAutomation(ctx, "coll-missing", "auto-x", ""); !errors.Is(err, session.ErrCollectionNotFound) {
		t.Errorf("AddCollectionAutomation(missing) error = %v, want ErrCollectionNotFound", err)
	}
	if _, err := st.RemoveCollectionAutomation(ctx, "coll-missing", "auto-x"); !errors.Is(err, session.ErrCollectionNotFound) {
		t.Errorf("RemoveCollectionAutomation(missing) error = %v, want ErrCollectionNotFound", err)
	}
	if _, err := st.ListCollectionAutomations(ctx, "coll-missing"); !errors.Is(err, session.ErrCollectionNotFound) {
		t.Errorf("ListCollectionAutomations(missing) error = %v, want ErrCollectionNotFound", err)
	}

	// DeleteCollection drops automation rows; unknown collection is idempotent error.
	if err := st.DeleteCollection(ctx, c.ID); err != nil {
		t.Fatalf("DeleteCollection: %v", err)
	}
	if _, err := st.ListCollectionAutomations(ctx, c.ID); !errors.Is(err, session.ErrCollectionNotFound) {
		t.Errorf("ListCollectionAutomations after delete = %v, want ErrCollectionNotFound", err)
	}
}

func collectionsStoreDeleteSession(t *testing.T, makeStore func(*testing.T) session.Store) {
	t.Helper()
	ctx := context.Background()
	st := makeStore(t)
	sid1 := collectionsSeedSession(t, st, "del-1")
	sid2 := collectionsSeedSession(t, st, "del-2")
	c, err := st.CreateCollection(ctx, session.CollectionCreateParams{Name: "survivor", MemberIDs: []string{sid1, sid2}})
	if err != nil {
		t.Fatalf("CreateCollection: %v", err)
	}

	if !st.Delete(sid1) {
		t.Fatalf("Delete(%s) returned false", sid1)
	}
	got, err := st.GetCollection(ctx, c.ID)
	if err != nil {
		t.Fatalf("collection disappeared after session delete: %v", err)
	}
	if collectionsJoinIDs(got.MemberIDs) != sid2 {
		t.Errorf("MemberIDs after session delete = %v, want [%s]", got.MemberIDs, sid2)
	}
	members, err := st.ListCollectionMembers(ctx, c.ID)
	if err != nil {
		t.Fatalf("ListCollectionMembers after session delete: %v", err)
	}
	if len(members) != 1 || members[0].SessionID != sid2 {
		t.Errorf("members after session delete = %+v, want only %s", members, sid2)
	}
	ids, err := st.CollectionIDsForSession(ctx, sid1)
	if err != nil {
		t.Fatalf("CollectionIDsForSession(%s): %v", sid1, err)
	}
	if len(ids) != 0 {
		t.Errorf("CollectionIDsForSession(%s) after delete = %v, want empty", sid1, ids)
	}
}

// TestCollectionsStoreSQLiteRows observes the membership rows directly in the
// SQLite database: DeleteSession removes only that session's membership rows
// (collection survives); DeleteCollection cascades its rows (sessions survive).
func TestCollectionsStoreSQLiteRows(t *testing.T) {
	ctx := context.Background()
	st := collectionsNewSQLite(t)
	sid1 := collectionsSeedSession(t, st, "row-1")
	sid2 := collectionsSeedSession(t, st, "row-2")

	keep, err := st.CreateCollection(ctx, session.CollectionCreateParams{Name: "keep", MemberIDs: []string{sid1, sid2}})
	if err != nil {
		t.Fatalf("CreateCollection(keep): %v", err)
	}
	victim, err := st.CreateCollection(ctx, session.CollectionCreateParams{Name: "victim", MemberIDs: []string{sid2}})
	if err != nil {
		t.Fatalf("CreateCollection(victim): %v", err)
	}

	if !st.Delete(sid1) {
		t.Fatalf("Delete(%s) returned false", sid1)
	}
	if n := collectionsSQLCount(t, st, `SELECT COUNT(*) FROM session_collection_members WHERE session_id = ?`, sid1); n != 0 {
		t.Errorf("session_collection_members rows for deleted session %s = %d, want 0", sid1, n)
	}
	if n := collectionsSQLCount(t, st, `SELECT COUNT(*) FROM session_collections WHERE id = ?`, keep.ID); n != 1 {
		t.Errorf("session_collections rows for %s = %d, want 1 (collection survives session delete)", keep.ID, n)
	}
	if n := collectionsSQLCount(t, st, `SELECT COUNT(*) FROM session_collection_members WHERE collection_id = ?`, keep.ID); n != 1 {
		t.Errorf("session_collection_members rows for %s = %d, want 1 (only %s remains)", keep.ID, n, sid2)
	}

	if err := st.DeleteCollection(ctx, victim.ID); err != nil {
		t.Fatalf("DeleteCollection(victim): %v", err)
	}
	if n := collectionsSQLCount(t, st, `SELECT COUNT(*) FROM session_collection_members WHERE collection_id = ?`, victim.ID); n != 0 {
		t.Errorf("session_collection_members rows for deleted collection %s = %d, want 0 (cascade)", victim.ID, n)
	}
	if n := collectionsSQLCount(t, st, `SELECT COUNT(*) FROM session_collections WHERE id = ?`, victim.ID); n != 0 {
		t.Errorf("session_collections rows for deleted collection %s = %d, want 0", victim.ID, n)
	}
	if st.Get(sid2) == nil {
		t.Errorf("DeleteCollection removed member session %s", sid2)
	}
}

// TestCollectionsStoreSQLiteAutomationRows observes automation membership rows
// directly in SQLite: DeleteCollection cascades them and the automation table is
// additive/independent of sessions.
func TestCollectionsStoreSQLiteAutomationRows(t *testing.T) {
	ctx := context.Background()
	st := collectionsNewSQLite(t)

	c, err := st.CreateCollection(ctx, session.CollectionCreateParams{
		Name:          "sqlite-automations",
		AutomationIDs: []string{"auto-row-1", "auto-row-2"},
	})
	if err != nil {
		t.Fatalf("CreateCollection: %v", err)
	}
	if n := collectionsSQLCount(t, st, `SELECT COUNT(*) FROM session_collection_automations WHERE collection_id = ?`, c.ID); n != 2 {
		t.Errorf("session_collection_automations rows for %s = %d, want 2", c.ID, n)
	}
	if _, err := st.AddCollectionAutomation(ctx, c.ID, "auto-row-3", "tester"); err != nil {
		t.Fatalf("AddCollectionAutomation: %v", err)
	}
	if n := collectionsSQLCount(t, st, `SELECT COUNT(*) FROM session_collection_automations WHERE automation_id = ?`, "auto-row-3"); n != 1 {
		t.Errorf("session_collection_automations rows for auto-row-3 = %d, want 1", n)
	}
	if err := st.DeleteCollection(ctx, c.ID); err != nil {
		t.Fatalf("DeleteCollection: %v", err)
	}
	if n := collectionsSQLCount(t, st, `SELECT COUNT(*) FROM session_collection_automations WHERE collection_id = ?`, c.ID); n != 0 {
		t.Errorf("session_collection_automations rows for deleted collection %s = %d, want 0 (cascade)", c.ID, n)
	}
}

// TestCollectionsStoreSQLiteMemberOrderingTieBreak pins the tuple ordering
// (position ASC, added_at ASC, session_id ASC) by rewriting every row to the
// same position and added_at and expecting session_id order.
func TestCollectionsStoreSQLiteMemberOrderingTieBreak(t *testing.T) {
	ctx := context.Background()
	st := collectionsNewSQLite(t)
	sidA := collectionsSeedSession(t, st, "tie-a")
	sidB := collectionsSeedSession(t, st, "tie-b")
	sidC := collectionsSeedSession(t, st, "tie-c")

	c, err := st.CreateCollection(ctx, session.CollectionCreateParams{
		Name:      "ties",
		MemberIDs: []string{sidC, sidA, sidB},
	})
	if err != nil {
		t.Fatalf("CreateCollection: %v", err)
	}
	stamp := migrate.IsoTime(time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC))
	if _, err := st.DB().Exec(
		`UPDATE session_collection_members SET position = 1, added_at = ? WHERE collection_id = ?`,
		stamp, c.ID,
	); err != nil {
		t.Fatalf("normalize member ordering columns: %v", err)
	}

	want := []string{sidA, sidB, sidC}
	sort.Strings(want)
	wantJoin := collectionsJoinIDs(want)

	members, err := st.ListCollectionMembers(ctx, c.ID)
	if err != nil {
		t.Fatalf("ListCollectionMembers: %v", err)
	}
	gotOrder := make([]string, 0, len(members))
	for _, m := range members {
		gotOrder = append(gotOrder, m.SessionID)
	}
	if collectionsJoinIDs(gotOrder) != wantJoin {
		t.Errorf("ListCollectionMembers tie-break order = %v, want %v (position, added_at, session_id)", gotOrder, want)
	}
	got, err := st.GetCollection(ctx, c.ID)
	if err != nil {
		t.Fatalf("GetCollection: %v", err)
	}
	if collectionsJoinIDs(got.MemberIDs) != wantJoin {
		t.Errorf("Collection.MemberIDs tie-break order = %v, want %v (same as ListCollectionMembers)", got.MemberIDs, want)
	}
}
