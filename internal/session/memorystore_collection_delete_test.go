package session

// G-11 regression pin (finding already fixed at audit HEAD): MemoryStore.Delete
// strips the deleted session id from every collection's membership rows,
// matching SQLiteStore's delete-session cleanup.

import (
	"context"
	"log/slog"
	"testing"
)

func TestMemoryStoreDeleteStripsCollectionMembers(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore(slog.New(slog.DiscardHandler))

	sess, err := store.Create("collection-delete-victim")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	control, err := store.Create("collection-delete-control")
	if err != nil {
		t.Fatalf("Create(control): %v", err)
	}

	col, err := store.CreateCollection(ctx, CollectionCreateParams{
		Name:      "mixed",
		MemberIDs: []string{sess.ID, control.ID},
	})
	if err != nil {
		t.Fatalf("CreateCollection: %v", err)
	}

	if !store.Delete(sess.ID) {
		t.Fatalf("Delete(%s) = false, want true", sess.ID)
	}

	got, err := store.GetCollection(ctx, col.ID)
	if err != nil {
		t.Fatalf("GetCollection: %v", err)
	}
	if len(got.MemberIDs) != 1 || got.MemberIDs[0] != control.ID {
		t.Errorf("MemberIDs after delete = %v, want [%s]", got.MemberIDs, control.ID)
	}
	members, err := store.ListCollectionMembers(ctx, col.ID)
	if err != nil {
		t.Fatalf("ListCollectionMembers: %v", err)
	}
	if len(members) != 1 || members[0].SessionID != control.ID {
		t.Errorf("collection members after delete = %+v, want only the control", members)
	}
	ids, err := store.CollectionIDsForSession(ctx, sess.ID)
	if err != nil {
		t.Fatalf("CollectionIDsForSession: %v", err)
	}
	if len(ids) != 0 {
		t.Errorf("deleted session still named in collections %v", ids)
	}
	ids, err = store.CollectionIDsForSession(ctx, control.ID)
	if err != nil {
		t.Fatalf("CollectionIDsForSession(control): %v", err)
	}
	if len(ids) != 1 || ids[0] != col.ID {
		t.Errorf("control session collections = %v, want [%s]", ids, col.ID)
	}
}
