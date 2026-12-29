package archive

import (
	"context"

	"github.com/bhodgens/meept/internal/session"
)

// --- session.Store: collections (session-collections C1) ---------------------

// Collection metadata lives in the hot store (session_collections /
// session_collection_members); archive-resident sessions keep their membership
// rows across the archive boundary, so the facade delegates directly to hot.

func (s *ArchivedStore) CreateCollection(ctx context.Context, p session.CollectionCreateParams) (*session.Collection, error) {
	return s.hot.CreateCollection(ctx, p)
}

func (s *ArchivedStore) UpdateCollection(ctx context.Context, id string, p session.CollectionUpdateParams) (*session.Collection, error) {
	return s.hot.UpdateCollection(ctx, id, p)
}

func (s *ArchivedStore) DeleteCollection(ctx context.Context, id string) error {
	return s.hot.DeleteCollection(ctx, id)
}

func (s *ArchivedStore) GetCollection(ctx context.Context, id string) (*session.Collection, error) {
	return s.hot.GetCollection(ctx, id)
}

func (s *ArchivedStore) ListCollections(ctx context.Context, ownerID string) ([]*session.Collection, error) {
	return s.hot.ListCollections(ctx, ownerID)
}

func (s *ArchivedStore) AddCollectionMember(ctx context.Context, collectionID, sessionID, note, addedBy string) (*session.Collection, error) {
	return s.hot.AddCollectionMember(ctx, collectionID, sessionID, note, addedBy)
}

func (s *ArchivedStore) RemoveCollectionMember(ctx context.Context, collectionID, sessionID string) (*session.Collection, error) {
	return s.hot.RemoveCollectionMember(ctx, collectionID, sessionID)
}

func (s *ArchivedStore) CollectionIDsForSession(ctx context.Context, sessionID string) ([]string, error) {
	return s.hot.CollectionIDsForSession(ctx, sessionID)
}

func (s *ArchivedStore) ListCollectionMembers(ctx context.Context, collectionID string) ([]session.CollectionMember, error) {
	return s.hot.ListCollectionMembers(ctx, collectionID)
}

func (s *ArchivedStore) AddCollectionAutomation(ctx context.Context, collectionID, automationID, addedBy string) (*session.Collection, error) {
	return s.hot.AddCollectionAutomation(ctx, collectionID, automationID, addedBy)
}

func (s *ArchivedStore) RemoveCollectionAutomation(ctx context.Context, collectionID, automationID string) (*session.Collection, error) {
	return s.hot.RemoveCollectionAutomation(ctx, collectionID, automationID)
}

func (s *ArchivedStore) ListCollectionAutomations(ctx context.Context, collectionID string) ([]session.CollectionAutomation, error) {
	return s.hot.ListCollectionAutomations(ctx, collectionID)
}
