package agent

// Queue resolution seams for the steering queue lifecycle (C3, leaf
// 01-safety/02-queue-lifecycle). RunOnce registers a turn's queue under the
// conversation id, while chat.steer / the TUI may address the session-level
// id. Resolution order: exact key -> session-owned base+"-thread-*" keys.
// An ambiguous multi-key match is an EXPLICIT error, never a silent pick.

import (
	"errors"
	"fmt"
	"strings"

	"github.com/bhodgens/meept/internal/session"
)

// ErrAmbiguousQueue is returned when a session-level conversation id matches
// more than one live queue. Steering must then target the full conversation
// id; silently picking one would inject into the wrong work stream.
var ErrAmbiguousQueue = errors.New("ambiguous active queue: multiple live queues match; steer with the full conversation id")

// threadKeyMarker separates the session-level conversation base from an
// alternate registration suffix.
const threadKeyMarker = "-thread-"

// isThreadKeyFor reports whether key is a suffixed registration owned
// by the session-level base conversation id.
func isThreadKeyFor(base, key string) bool {
	return strings.HasPrefix(key, base+threadKeyMarker)
}

// ResolveActiveQueue resolves the live queue for a conversation id using the
// C3 resolution order: exact key -> session-owned base+"-thread-*" keys. A
// single match remaps; multiple live matches return ErrAmbiguousQueue (never
// a silent pick); no match returns ErrQueueNotFound (the HTTP layer maps it
// to 404).
//
// Identity canonicalization (leaf 01, 20261121-interactive-usability C-1):
// the registry cannot reach the session store (import direction - the
// session package does not know agent), so the SESSION->CONVERSATION half
// of the resolution lives in ResolveActiveQueueWithSession. The bare
// resolver keeps the queue-key-only order (exact -> suffixed keys).
func (r *AgentRegistry) ResolveActiveQueue(conversationID string) (*MessageQueue, error) {
	r.activeQueuesMu.RLock()
	defer r.activeQueuesMu.RUnlock()

	entry, err := r.resolveActiveQueueLocked(conversationID)
	if err != nil {
		return nil, err
	}
	return entry.Queue, nil
}

// ResolveActiveQueueWithSession resolves the live queue accepting ANY of
// the session's identity shapes: the primary session id (session-abc123 -
// the shape the Flutter GUI sends as conversation_id), the session's own
// conversation id, or a queue key already registered by the loop. Read-only:
// no registration or store mutation.
//
// Resolution order (matches the submit path's GetByConversationID-then-Get
// precedence, then the C3 keys):
//
//  1. exact queue key (a live registration under the id as given)
//  2. session->conversation resolution: GetByConversationID, then Get (the
//     session primary id), probing the session's OWN conversation id
//  3. session-owned base+"-thread-*" keys (C3)
//
// byConversationID/byID are the session store's GetByConversationID/Get.
// A nil store (either func nil) keeps the bare C3 behavior - test
// registries without a store are unaffected.
func (r *AgentRegistry) ResolveActiveQueueWithSession(
	conversationID string,
	byConversationID func(conversationID string) *session.Session,
	byID func(id string) *session.Session,
) (*MessageQueue, error) {
	r.activeQueuesMu.RLock()
	entry, err := r.resolveActiveQueueLocked(conversationID)
	r.activeQueuesMu.RUnlock()
	if err == nil {
		return entry.Queue, nil
	}

	// Session->conversation resolution: the id may be the session's
	// PRIMARY id or its conversation id; map it to the session's OWN
	// conversation id (the canonical submit identity) and re-probe the
	// queue map. Read-only.
	var sess *session.Session
	if byConversationID != nil {
		sess = byConversationID(conversationID)
	}
	if sess == nil && byID != nil {
		sess = byID(conversationID)
	}
	if sess != nil {
		if canonical := sess.ConversationID; canonical != "" {
			r.activeQueuesMu.RLock()
			entry, err = r.resolveActiveQueueLocked(canonical)
			r.activeQueuesMu.RUnlock()
			if err == nil {
				return entry.Queue, nil
			}
		}
	}

	return nil, err
}

// resolveActiveQueueLocked implements the C3 resolution order. Callers must
// hold activeQueuesMu (read or write).
func (r *AgentRegistry) resolveActiveQueueLocked(conversationID string) (*QueueEntry, error) {
	// Step 1: exact key.
	if entry, ok := r.activeQueues[conversationID]; ok {
		return entry, nil
	}

	// Step 2: session-owned suffixed keys. A session-level lookup must
	// find the single live suffixed queue registered under this base.
	var match *QueueEntry
	matches := 0
	for key, entry := range r.activeQueues {
		if isThreadKeyFor(conversationID, key) {
			matches++
			match = entry
		}
	}
	switch matches {
	case 0:
		return nil, fmt.Errorf("resolve active queue for %q: %w", conversationID, ErrQueueNotFound)
	case 1:
		return match, nil
	default:
		return nil, fmt.Errorf("resolve active queue for %q: %w", conversationID, ErrAmbiguousQueue)
	}
}
