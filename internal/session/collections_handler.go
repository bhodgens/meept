package session

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/bhodgens/meept/pkg/models"
)

// Session collections RPC surface (session-collections C4): the seven
// session.collection.* topics registered in NewHandler and dispatched from
// handleMessage. Errors wrap the store sentinels with %w so callers can
// errors.Is against ErrCollectionNotFound / ErrCollectionNameTaken.
//
// The bus BusMessage carries no identity, so owner scoping here is EXPLICIT
// only: list with owner_id "" returns every owner's collections, and create
// stamps added_by from the explicit owner_id ("" when absent).

// Bus subscription adapters: the handler map holds bus.MessageCallback
// values, so each topic adapts to the shared handleMessage dispatch switch.
func (h *Handler) onCollectionList(ctx context.Context, topic string, msg any) {
	h.handleMessage(topic, msg.(*models.BusMessage))
}

func (h *Handler) onCollectionGet(ctx context.Context, topic string, msg any) {
	h.handleMessage(topic, msg.(*models.BusMessage))
}

func (h *Handler) onCollectionCreate(ctx context.Context, topic string, msg any) {
	h.handleMessage(topic, msg.(*models.BusMessage))
}

func (h *Handler) onCollectionUpdate(ctx context.Context, topic string, msg any) {
	h.handleMessage(topic, msg.(*models.BusMessage))
}

func (h *Handler) onCollectionDelete(ctx context.Context, topic string, msg any) {
	h.handleMessage(topic, msg.(*models.BusMessage))
}

func (h *Handler) onCollectionAddMember(ctx context.Context, topic string, msg any) {
	h.handleMessage(topic, msg.(*models.BusMessage))
}

func (h *Handler) onCollectionRemoveMember(ctx context.Context, topic string, msg any) {
	h.handleMessage(topic, msg.(*models.BusMessage))
}

// handleCollectionList handles session.collection.list.
func (h *Handler) handleCollectionList(msg *models.BusMessage) (any, error) {
	var params struct {
		OwnerID string `json:"owner_id"`
	}
	if len(msg.Payload) > 0 {
		if err := json.Unmarshal(msg.Payload, &params); err != nil {
			return nil, fmt.Errorf("session.collection.list: %w", err)
		}
	}
	collections, err := h.store.ListCollections(context.Background(), params.OwnerID)
	if err != nil {
		return nil, fmt.Errorf("session.collection.list: %w", err)
	}
	if collections == nil {
		collections = []*Collection{}
	}
	return map[string]any{"collections": collections}, nil
}

// handleCollectionGet handles session.collection.get.
func (h *Handler) handleCollectionGet(msg *models.BusMessage) (any, error) {
	var params struct {
		CollectionID string `json:"collection_id"`
	}
	if err := json.Unmarshal(msg.Payload, &params); err != nil {
		return nil, fmt.Errorf("session.collection.get: %w", err)
	}
	collection, err := h.store.GetCollection(context.Background(), params.CollectionID)
	if err != nil {
		return nil, fmt.Errorf("session.collection.get: %w", err)
	}
	members, err := h.store.ListCollectionMembers(context.Background(), params.CollectionID)
	if err != nil {
		return nil, fmt.Errorf("session.collection.get: %w", err)
	}
	if members == nil {
		members = []CollectionMember{}
	}
	return map[string]any{"collection": collection, "members": members}, nil
}

// handleCollectionCreate handles session.collection.create.
func (h *Handler) handleCollectionCreate(msg *models.BusMessage) (any, error) {
	var params struct {
		Name        string   `json:"name"`
		Description string   `json:"description"`
		OwnerID     string   `json:"owner_id"`
		SessionIDs  []string `json:"session_ids"`
	}
	if err := json.Unmarshal(msg.Payload, &params); err != nil {
		return nil, fmt.Errorf("session.collection.create: %w", err)
	}
	collection, err := h.store.CreateCollection(context.Background(), CollectionCreateParams{
		OwnerID:     params.OwnerID,
		Name:        params.Name,
		Description: params.Description,
		MemberIDs:   params.SessionIDs,
		AddedBy:     params.OwnerID,
	})
	if err != nil {
		return nil, fmt.Errorf("session.collection.create: %w", err)
	}
	return map[string]any{"collection": collection}, nil
}

// handleCollectionUpdate handles session.collection.update.
func (h *Handler) handleCollectionUpdate(msg *models.BusMessage) (any, error) {
	var params struct {
		CollectionID string  `json:"collection_id"`
		Name         *string `json:"name"`
		Description  *string `json:"description"`
	}
	if err := json.Unmarshal(msg.Payload, &params); err != nil {
		return nil, fmt.Errorf("session.collection.update: %w", err)
	}
	collection, err := h.store.UpdateCollection(context.Background(), params.CollectionID, CollectionUpdateParams{
		Name:        params.Name,
		Description: params.Description,
	})
	if err != nil {
		return nil, fmt.Errorf("session.collection.update: %w", err)
	}
	return map[string]any{"collection": collection}, nil
}

// handleCollectionDelete handles session.collection.delete.
func (h *Handler) handleCollectionDelete(msg *models.BusMessage) (any, error) {
	var params struct {
		CollectionID string `json:"collection_id"`
	}
	if err := json.Unmarshal(msg.Payload, &params); err != nil {
		return nil, fmt.Errorf("session.collection.delete: %w", err)
	}
	if err := h.store.DeleteCollection(context.Background(), params.CollectionID); err != nil {
		return nil, fmt.Errorf("session.collection.delete: %w", err)
	}
	return map[string]any{}, nil
}

// handleCollectionAddMember handles session.collection.add_member.
func (h *Handler) handleCollectionAddMember(msg *models.BusMessage) (any, error) {
	var params struct {
		CollectionID string `json:"collection_id"`
		SessionID    string `json:"session_id"`
		Note         string `json:"note"`
	}
	if err := json.Unmarshal(msg.Payload, &params); err != nil {
		return nil, fmt.Errorf("session.collection.add_member: %w", err)
	}
	collection, err := h.store.AddCollectionMember(context.Background(), params.CollectionID, params.SessionID, params.Note, "")
	if err != nil {
		return nil, fmt.Errorf("session.collection.add_member: %w", err)
	}
	return map[string]any{"collection": collection}, nil
}

// handleCollectionRemoveMember handles session.collection.remove_member.
func (h *Handler) handleCollectionRemoveMember(msg *models.BusMessage) (any, error) {
	var params struct {
		CollectionID string `json:"collection_id"`
		SessionID    string `json:"session_id"`
	}
	if err := json.Unmarshal(msg.Payload, &params); err != nil {
		return nil, fmt.Errorf("session.collection.remove_member: %w", err)
	}
	collection, err := h.store.RemoveCollectionMember(context.Background(), params.CollectionID, params.SessionID)
	if err != nil {
		return nil, fmt.Errorf("session.collection.remove_member: %w", err)
	}
	return map[string]any{"collection": collection}, nil
}
