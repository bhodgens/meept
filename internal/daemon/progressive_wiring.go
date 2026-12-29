package daemon

import (
	"fmt"
	"log/slog"
	"runtime/debug"

	"github.com/bhodgens/meept/internal/agent"
	"github.com/bhodgens/meept/internal/bus"
	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/internal/session"
)

// WireProgressiveCompactor (context-engineering branch 04, contract C6)
// subscribes the background summarizer lane to turn.terminal: each
// completed turn snapshots the just-closed message-ID range and launches
// ONE background summarize (replace-discard, max in-flight 1). The
// foreground turn NEVER waits (F10): this subscriber only snapshots —
// the summarize runs in the compactor's goroutine.
//
// Nil store / nil compactor => nil subscriber (no lane), exactly the
// WireWorkingProducer posture. The compactor itself is nil unless the
// config enabled the lane, so wiring stays unconditional at the call site.
//
// Segment-range resolution: the store keys by PRIMARY session id (relayed
// turns carry the conversation id) — the same fallback idiom the
// working-producer and memory-capture subscribers use. The range bounds
// are the session's previous leaf -> current leaf (message IDs, stable
// across concurrent appends; never offsets).
func WireProgressiveCompactor(b *bus.MessageBus, store session.Store, pc *llm.ProgressiveCompactor, logger *slog.Logger) *bus.Subscriber {
	if b == nil || store == nil || pc == nil {
		return nil
	}
	if logger == nil {
		logger = slog.Default()
	}
	logger = logger.With("component", "progressive-wiring")
	sub := &progressiveSubscriber{
		store:  store,
		pc:     pc,
		logger: logger,
	}
	wireBlockSink(store, pc, logger)
	return bus.SubscribeT(b, "progressive-compactor", agent.TopicTurnTerminal, sub.handleEvent)
}

// compactionWriter is the narrow structural interface the block-persistence
// sink needs from the session store (context-engineering 04-04). Satisfied
// by session.SQLiteStore and session.MemoryStore; asserted OPTIONALLY so
// stores without the tree-compaction capability keep the lane in-memory
// only (no sink), exactly the nil-sink posture.
type compactionWriter interface {
	InsertCompaction(sessionID string, parentID int64, summary string, compressedIDs []int64) (int64, error)
	ReparentAfterCompaction(sessionID string, afterID, compactionID int64) error
}

// compactionContentWriter is the C-G4 telemetry-carrying insert seam
// (session-fidelity 07/04). Optional: stores that implement it get the full
// CompactionContent (attempt/fallback/tokens/model/failures); older stores
// fall back to the legacy 4-arg InsertCompaction.
type compactionContentWriter interface {
	InsertCompactionContent(sessionID string, parentID int64, content session.CompactionContent) (int64, error)
}

// wireBlockSink installs the compactor's persistence sink: each completed
// block inserts ONE compaction row (summary = the bare block text) and
// re-parents the messages newer than the summarized range onto it, so
// GetMessagePath walks through the block after a restart. Revives
// InsertCompaction/ReparentAfterCompaction (previously zero production
// callers). Best-effort: a sink error is returned to the compactor, which
// logs and drops — the in-memory READY block still applies. A store without
// the capability (or a nil compactor) arms nothing.
func wireBlockSink(store session.Store, pc *llm.ProgressiveCompactor, logger *slog.Logger) {
	if store == nil || pc == nil {
		return
	}
	cw, ok := store.(compactionWriter)
	if !ok {
		logger.Debug("progressive: store lacks tree-compaction capability; blocks stay in-memory only")
		return
	}
	contentWriter, hasContentWriter := store.(compactionContentWriter)
	pc.SetBlockSink(func(bp llm.BlockPersist) error {
		parentID := int64(0)
		if bp.FromMsgID > 0 {
			parentID = bp.FromMsgID
		}
		var compactionID int64
		var err error
		if hasContentWriter {
			compactionID, err = contentWriter.InsertCompactionContent(bp.SessionID, parentID, session.CompactionContent{
				Summary:       bp.BlockText,
				CompressedIDs: []int64{},
				Attempt:       bp.Attempt,
				FallbackUsed:  bp.FallbackUsed,
				TokensBefore:  bp.TokensBefore,
				TokensAfter:   bp.TokensAfter,
				SummaryModel:  bp.SummaryModel,
				Failures:      bp.Failures,
			})
		} else {
			compactionID, err = cw.InsertCompaction(bp.SessionID, parentID, bp.BlockText, []int64{})
		}
		if err != nil {
			return fmt.Errorf("insert compaction block: %w", err)
		}
		// Re-parent everything still parented to the range's LAST message
		// onto the block row so the tree path walks through the block.
		if bp.ToMsgID > 0 {
			if err := cw.ReparentAfterCompaction(bp.SessionID, bp.ToMsgID, compactionID); err != nil {
				return fmt.Errorf("reparent after compaction block: %w", err)
			}
		}
		return nil
	})
}

// progressiveSubscriber holds the wiring's dependencies.
type progressiveSubscriber struct {
	store  session.Store
	pc     *llm.ProgressiveCompactor
	logger *slog.Logger
}

// handleEvent is the typed-bus callback: synchronous, cheap (two store ID
// reads max), hands the snapshot to the compactor's own goroutine via
// StartSegment. Recovered: a wiring panic logs and never fails the bus pump.
func (ps *progressiveSubscriber) handleEvent(ev agent.TurnTerminalEvent) {
	if ps == nil || ps.pc == nil || ps.store == nil {
		return
	}
	defer func() {
		if r := recover(); r != nil {
			ps.logger.Error("progressive subscriber panicked",
				"conversation_id", ev.ConversationID, "panic", r,
				"stack", string(debug.Stack()))
		}
	}()
	if ev.Status != "completed" {
		return
	}

	// Same session-id fallback idiom as the working producer: the message
	// store keys by PRIMARY session id; relayed turns carry the
	// conversation id.
	sessionID := ev.SessionID
	if sessionID == "" {
		sessionID = ev.ConversationID
	}
	if sess := ps.store.GetByConversationID(sessionID); sess != nil && sess.ID != sessionID {
		sessionID = sess.ID
	}

	from, err := ps.prevLeafOrFirstMessageID(sessionID)
	if err != nil {
		ps.logger.Debug("progressive: no segment range resolved", "session_id", sessionID, "error", err)
		return
	}
	to, err := ps.store.GetLeafMessageID(sessionID)
	if err != nil || to <= 0 {
		ps.logger.Debug("progressive: no leaf for segment range", "session_id", sessionID)
		return
	}
	if to <= from {
		return // nothing new since the last snapshot
	}
	ps.pc.StartSegment(llm.SegmentSnapshot{
		SessionID: sessionID,
		FromMsgID: from,
		ToMsgID:   to,
	})
}

// prevLeafOrFirstMessageID resolves the segment's lower bound: the first
// message id after the previously-summarized point. Simple, cheap shape:
// the first persisted message id in the session (the summarizer's prior-
// summary context makes overlapping re-reads harmless; leaf 03's apply
// side tracks the consumed high-water mark). Pure reads.
func (ps *progressiveSubscriber) prevLeafOrFirstMessageID(sessionID string) (int64, error) {
	msgs, err := ps.store.GetMessages(sessionID, 0, 1)
	if err != nil {
		return 0, err
	}
	if len(msgs) == 0 {
		return 0, errNoSegmentMessages
	}
	return msgs[0].ID, nil
}

// errNoSegmentMessages marks a session with no persisted history.
var errNoSegmentMessages = fmtError("no segment messages")

// fmtError is a tiny local helper so the wiring file does not import
// errors solely for one sentinel.
func fmtError(s string) error { return &simpleError{s} }

type simpleError struct{ s string }

func (e *simpleError) Error() string { return e.s }

// progressiveSegmentStore adapts session.Store to llm.SegmentStore: it
// fetches the ID range and folds each message into the (id, role, content)
// shape the summarizer serializes. Pure reads — no writes, no side effects.
type progressiveSegmentStore struct {
	store session.Store
}

// GetMessageIDRange implements llm.SegmentStore over session.Store.
func (a progressiveSegmentStore) GetMessageIDRange(sessionID string, fromID, toID int64) ([]llm.SegmentMessage, error) {
	msgs, err := a.store.GetMessageIDRange(sessionID, fromID, toID)
	if err != nil {
		return nil, err
	}
	out := make([]llm.SegmentMessage, 0, len(msgs))
	for _, m := range msgs {
		out = append(out, llm.SegmentMessage{
			ID:      m.ID,
			Role:    m.Role,
			Content: m.Content,
		})
	}
	return out, nil
}
