package session

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/bhodgens/meept/internal/migrate"
	sid "github.com/bhodgens/meept/pkg/id"
)

// MemoryStore collection state lives in a side registry keyed by store
// pointer so MemoryStore's struct definition (owned by the sessions lane) is
// untouched. Each store gets its own mutex-guarded state; no store method is
// ever called while holding it, and the registry entry outlives the store.
var memoryCollectionsRegistry sync.Map // *MemoryStore -> *memoryCollectionsState

type memoryCollectionsState struct {
	mu          sync.RWMutex
	collections map[string]*memoryCollection
}

type memoryCollection struct {
	id          string
	ownerID     string
	name        string
	description string
	createdAt   string
	updatedAt   string
	members     []CollectionMember
	automations []CollectionAutomation
}

func (s *MemoryStore) collectionsState() *memoryCollectionsState {
	if v, ok := memoryCollectionsRegistry.Load(s); ok {
		if st, ok := v.(*memoryCollectionsState); ok {
			return st
		}
	}
	st := &memoryCollectionsState{collections: make(map[string]*memoryCollection)}
	actual, _ := memoryCollectionsRegistry.LoadOrStore(s, st)
	if existing, ok := actual.(*memoryCollectionsState); ok {
		return existing
	}
	return st
}

// sortedMembers returns a copy of the collection's members in canonical
// (position, added_at, session_id) order.
func (mc *memoryCollection) sortedMembers() []CollectionMember {
	out := append([]CollectionMember(nil), mc.members...)
	sort.SliceStable(out, func(i, j int) bool {
		return collectionMembersLess(out[i], out[j])
	})
	return out
}

// sortedAutomations returns a copy of the collection's automation members in
// canonical (position, added_at, automation_id) order.
func (mc *memoryCollection) sortedAutomations() []CollectionAutomation {
	out := append([]CollectionAutomation(nil), mc.automations...)
	sort.SliceStable(out, func(i, j int) bool {
		return collectionAutomationsLess(out[i], out[j])
	})
	return out
}

func (mc *memoryCollection) snapshot() *Collection {
	members := mc.sortedMembers()
	ids := make([]string, 0, len(members))
	for _, m := range members {
		ids = append(ids, m.SessionID)
	}
	automations := mc.sortedAutomations()
	automationIDs := make([]string, 0, len(automations))
	for _, a := range automations {
		automationIDs = append(automationIDs, a.AutomationID)
	}
	return &Collection{
		ID:            mc.id,
		OwnerID:       mc.ownerID,
		Name:          mc.name,
		Description:   mc.description,
		CreatedAt:     mc.createdAt,
		UpdatedAt:     mc.updatedAt,
		MemberIDs:     ids,
		AutomationIDs: automationIDs,
	}
}

func (mc *memoryCollection) hasMember(sessionID string) bool {
	for _, m := range mc.members {
		if m.SessionID == sessionID {
			return true
		}
	}
	return false
}

func (mc *memoryCollection) hasAutomation(automationID string) bool {
	for _, a := range mc.automations {
		if a.AutomationID == automationID {
			return true
		}
	}
	return false
}

// CreateCollection inserts a collection and any create-time members.
func (s *MemoryStore) CreateCollection(ctx context.Context, p CollectionCreateParams) (*Collection, error) {
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("create collection: %w", err)
	}
	name, err := normalizeCollectionName(p.Name)
	if err != nil {
		return nil, fmt.Errorf("create collection: %w", err)
	}
	id := p.ID
	if id == "" {
		id = sid.Generate("coll-")
	}
	now := migrate.IsoTime(time.Now())
	memberIDs := normalizeCollectionMemberIDs(p.MemberIDs)
	automationIDs := normalizeCollectionAutomationIDs(p.AutomationIDs)

	st := s.collectionsState()
	st.mu.Lock()
	defer st.mu.Unlock()

	for _, existing := range st.collections {
		if existing.ownerID == p.OwnerID && existing.name == name {
			return nil, ErrCollectionNameTaken
		}
	}
	if _, exists := st.collections[id]; exists {
		return nil, fmt.Errorf("create collection: id %q already exists", id)
	}

	members := make([]CollectionMember, 0, len(memberIDs))
	for i, sessionID := range memberIDs {
		members = append(members, CollectionMember{
			CollectionID: id,
			SessionID:    sessionID,
			Position:     i,
			AddedAt:      now,
			AddedBy:      p.AddedBy,
		})
	}
	automations := make([]CollectionAutomation, 0, len(automationIDs))
	for i, automationID := range automationIDs {
		automations = append(automations, CollectionAutomation{
			CollectionID: id,
			AutomationID: automationID,
			Position:     i,
			AddedAt:      now,
			AddedBy:      p.AddedBy,
		})
	}
	mc := &memoryCollection{
		id:          id,
		ownerID:     p.OwnerID,
		name:        name,
		description: p.Description,
		createdAt:   now,
		updatedAt:   now,
		members:     members,
		automations: automations,
	}
	st.collections[id] = mc
	return mc.snapshot(), nil
}

// UpdateCollection applies a partial update and refreshes updated_at.
func (s *MemoryStore) UpdateCollection(ctx context.Context, id string, p CollectionUpdateParams) (*Collection, error) {
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("update collection: %w", err)
	}

	st := s.collectionsState()
	st.mu.Lock()
	defer st.mu.Unlock()

	mc, exists := st.collections[id]
	if !exists {
		return nil, ErrCollectionNotFound
	}
	newName := mc.name
	if p.Name != nil {
		normalized, err := normalizeCollectionName(*p.Name)
		if err != nil {
			return nil, fmt.Errorf("update collection: %w", err)
		}
		for otherID, other := range st.collections {
			if otherID == id || other.ownerID != mc.ownerID {
				continue
			}
			if other.name == normalized {
				return nil, ErrCollectionNameTaken
			}
		}
		newName = normalized
	}
	newDescription := mc.description
	if p.Description != nil {
		newDescription = *p.Description
	}
	mc.name = newName
	mc.description = newDescription
	mc.updatedAt = migrate.IsoTime(time.Now())
	return mc.snapshot(), nil
}

// DeleteCollection removes a collection and its membership rows. Sessions are
// never touched.
func (s *MemoryStore) DeleteCollection(ctx context.Context, id string) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("delete collection: %w", err)
	}

	st := s.collectionsState()
	st.mu.Lock()
	defer st.mu.Unlock()

	if _, exists := st.collections[id]; !exists {
		return ErrCollectionNotFound
	}
	delete(st.collections, id)
	return nil
}

// GetCollection returns one collection with its ordered MemberIDs.
func (s *MemoryStore) GetCollection(ctx context.Context, id string) (*Collection, error) {
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("get collection: %w", err)
	}

	st := s.collectionsState()
	st.mu.RLock()
	defer st.mu.RUnlock()

	mc, exists := st.collections[id]
	if !exists {
		return nil, ErrCollectionNotFound
	}
	return mc.snapshot(), nil
}

// ListCollections returns collections ordered by created_at ASC, id ASC. An
// empty ownerID lists every owner's collections.
func (s *MemoryStore) ListCollections(ctx context.Context, ownerID string) ([]*Collection, error) {
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("list collections: %w", err)
	}

	st := s.collectionsState()
	st.mu.RLock()
	defer st.mu.RUnlock()

	matched := make([]*memoryCollection, 0, len(st.collections))
	for _, mc := range st.collections {
		if ownerID != "" && mc.ownerID != ownerID {
			continue
		}
		matched = append(matched, mc)
	}
	sort.SliceStable(matched, func(i, j int) bool {
		if matched[i].createdAt != matched[j].createdAt {
			return matched[i].createdAt < matched[j].createdAt
		}
		return matched[i].id < matched[j].id
	})
	out := make([]*Collection, 0, len(matched))
	for _, mc := range matched {
		out = append(out, mc.snapshot())
	}
	return out, nil
}

// AddCollectionMember adds a session to a collection. Idempotent: an existing
// pair is a no-op with its position unchanged.
func (s *MemoryStore) AddCollectionMember(ctx context.Context, collectionID, sessionID, note, addedBy string) (*Collection, error) {
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("add collection member: %w", err)
	}

	st := s.collectionsState()
	st.mu.Lock()
	defer st.mu.Unlock()

	mc, exists := st.collections[collectionID]
	if !exists {
		return nil, ErrCollectionNotFound
	}
	if !mc.hasMember(sessionID) {
		maxPosition := -1
		for _, m := range mc.members {
			if m.Position > maxPosition {
				maxPosition = m.Position
			}
		}
		mc.members = append(mc.members, CollectionMember{
			CollectionID: collectionID,
			SessionID:    sessionID,
			Position:     maxPosition + 1,
			Note:         note,
			AddedAt:      migrate.IsoTime(time.Now()),
			AddedBy:      addedBy,
		})
	}
	return mc.snapshot(), nil
}

// RemoveCollectionMember removes a session from a collection. Idempotent: a
// missing pair is a no-op returning the current collection.
func (s *MemoryStore) RemoveCollectionMember(ctx context.Context, collectionID, sessionID string) (*Collection, error) {
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("remove collection member: %w", err)
	}

	st := s.collectionsState()
	st.mu.Lock()
	defer st.mu.Unlock()

	mc, exists := st.collections[collectionID]
	if !exists {
		return nil, ErrCollectionNotFound
	}
	kept := mc.members[:0]
	for _, m := range mc.members {
		if m.SessionID == sessionID {
			continue
		}
		kept = append(kept, m)
	}
	mc.members = kept
	return mc.snapshot(), nil
}

// CollectionIDsForSession returns the ids of collections containing the
// session, ordered by created_at ASC, id ASC.
func (s *MemoryStore) CollectionIDsForSession(ctx context.Context, sessionID string) ([]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("collection ids for session: %w", err)
	}

	st := s.collectionsState()
	st.mu.RLock()
	defer st.mu.RUnlock()

	matched := make([]*memoryCollection, 0)
	for _, mc := range st.collections {
		if mc.hasMember(sessionID) {
			matched = append(matched, mc)
		}
	}
	sort.SliceStable(matched, func(i, j int) bool {
		if matched[i].createdAt != matched[j].createdAt {
			return matched[i].createdAt < matched[j].createdAt
		}
		return matched[i].id < matched[j].id
	})
	out := make([]string, 0, len(matched))
	for _, mc := range matched {
		out = append(out, mc.id)
	}
	return out, nil
}

// ListCollectionMembers returns one collection's members ordered by position
// ASC, added_at ASC, session_id ASC.
func (s *MemoryStore) ListCollectionMembers(ctx context.Context, collectionID string) ([]CollectionMember, error) {
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("list collection members: %w", err)
	}

	st := s.collectionsState()
	st.mu.RLock()
	defer st.mu.RUnlock()

	mc, exists := st.collections[collectionID]
	if !exists {
		return nil, ErrCollectionNotFound
	}
	return mc.sortedMembers(), nil
}

// AddCollectionAutomation adds an automation to a collection. Idempotent: an
// existing pair is a no-op with its position unchanged.
func (s *MemoryStore) AddCollectionAutomation(ctx context.Context, collectionID, automationID, addedBy string) (*Collection, error) {
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("add collection automation: %w", err)
	}
	if strings.TrimSpace(automationID) == "" {
		return nil, fmt.Errorf("add collection automation: automation id must not be empty")
	}

	st := s.collectionsState()
	st.mu.Lock()
	defer st.mu.Unlock()

	mc, exists := st.collections[collectionID]
	if !exists {
		return nil, ErrCollectionNotFound
	}
	if !mc.hasAutomation(automationID) {
		maxPosition := -1
		for _, a := range mc.automations {
			if a.Position > maxPosition {
				maxPosition = a.Position
			}
		}
		mc.automations = append(mc.automations, CollectionAutomation{
			CollectionID: collectionID,
			AutomationID: automationID,
			Position:     maxPosition + 1,
			AddedAt:      migrate.IsoTime(time.Now()),
			AddedBy:      addedBy,
		})
	}
	return mc.snapshot(), nil
}

// RemoveCollectionAutomation removes an automation from a collection.
// Idempotent: a missing pair is a no-op returning the current collection.
func (s *MemoryStore) RemoveCollectionAutomation(ctx context.Context, collectionID, automationID string) (*Collection, error) {
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("remove collection automation: %w", err)
	}
	if strings.TrimSpace(automationID) == "" {
		return nil, fmt.Errorf("remove collection automation: automation id must not be empty")
	}

	st := s.collectionsState()
	st.mu.Lock()
	defer st.mu.Unlock()

	mc, exists := st.collections[collectionID]
	if !exists {
		return nil, ErrCollectionNotFound
	}
	kept := mc.automations[:0]
	for _, a := range mc.automations {
		if a.AutomationID == automationID {
			continue
		}
		kept = append(kept, a)
	}
	mc.automations = kept
	return mc.snapshot(), nil
}

// ListCollectionAutomations returns one collection's automation members ordered
// by position ASC, added_at ASC, automation_id ASC.
func (s *MemoryStore) ListCollectionAutomations(ctx context.Context, collectionID string) ([]CollectionAutomation, error) {
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("list collection automations: %w", err)
	}

	st := s.collectionsState()
	st.mu.RLock()
	defer st.mu.RUnlock()

	mc, exists := st.collections[collectionID]
	if !exists {
		return nil, ErrCollectionNotFound
	}
	return mc.sortedAutomations(), nil
}

// removeSessionCollectionMembers drops membership rows for a deleted session
// across all collections. Called by MemoryStore.Delete while s.mu is held.
func (s *MemoryStore) removeSessionCollectionMembers(sessionID string) {
	st := s.collectionsState()
	st.mu.Lock()
	defer st.mu.Unlock()
	for _, mc := range st.collections {
		kept := mc.members[:0]
		for _, m := range mc.members {
			if m.SessionID == sessionID {
				continue
			}
			kept = append(kept, m)
		}
		mc.members = kept
	}
}
