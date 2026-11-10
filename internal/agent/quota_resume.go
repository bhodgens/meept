package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

	"github.com/bhodgens/meept/internal/llm"
)

// QuotaParkedTurn captures a chat turn interrupted by a provider quota wall
// and is waiting for the quota window to lift before being retried. Mirrors
// ParkedTurn (budget_resume.go) with quota-specific resume metadata.
//
// Since tree 03 leaf 01 the scheduling machinery lives on the class-agnostic
// TurnParker (parked_turn.go); QuotaResumeWatcher is a thin delegating
// wrapper over one TurnParker, byte-identical for class=FailureQuota.
type QuotaParkedTurn struct {
	SessionID      string            // original session ID (for persistence + push)
	ConversationID string            // resolved conversation ID (for the agent loop)
	Message        string            // user message text
	Parts          []llm.ContentPart // multimodal parts, if any
	AgentID        string            // agent override, if any
	SourceClient   string            // originating client identifier
	ProviderID     string            // provider that hit the quota
	CredentialKey  string            // credential fingerprint of the blocked pool
	UnblockAt      time.Time         // earliest time the quota window lifts
	// Attempt/MaxAttempts carry the re-park generation and its cap
	// (M-4-park encode carrier, tree 04 leaf 04). The record columns
	// persist them across restarts; the drain-side give-up at the cap is
	// owned by leaf 04. Zero MaxAttempts encodes as DefaultQuotaMaxAttempts.
	Attempt     int
	MaxAttempts int
	// TurnID is the chat.submit turn identity (week bughunt 2026-09-17
	// F15): recorded at park time so the resume can emit the FINAL
	// turn.terminal event under the id the client's ack returned.
	// Empty on legacy parked turns, which stay silent on resume.
	TurnID   string
	ParkedAt time.Time // when the turn was parked
}

// DefaultQuotaMaxAttempts bounds the quota re-park generations (M-4-park).
// The encode side stamps it onto every quota record; the drain-side give-up
// lands with tree 04 leaf 04.
const DefaultQuotaMaxAttempts = 5

// DefaultQuotaResumePollInterval is the re-check cadence for parked turns.
// Mirrors config llm.quota_retry.defer_check_interval's 10m default; the
// field is exported on the watcher for tests and config wiring. It is an
// alias of the TurnParker default (parked_turn.go) — one source of truth.
const DefaultQuotaResumePollInterval = DefaultTurnParkerPollInterval

// quotaTurnPayload is the class=FailureQuota TurnPayload encoding stored on
// a ParkedTurnRecord (SHARED-CONVENTIONS §4.5: "JSON of the quota watcher's
// stored fields"). The keys the resume router reads are message, parts,
// conversation_id, provider_id, credential_key (provider_id/credential_key
// REQUIRED — the re-park path at handler.go reads them); source_client and
// parked_at ride along so a parked turn's full stored state round-trips
// byte-identically through the generalized queue. SessionID/AgentID/
// UnblockAt are record fields, not payload keys.
type quotaTurnPayload struct {
	Message        string            `json:"message"`
	Parts          []llm.ContentPart `json:"parts,omitempty"`
	ConversationID string            `json:"conversation_id"`
	ProviderID     string            `json:"provider_id"`
	CredentialKey  string            `json:"credential_key"`
	SourceClient   string            `json:"source_client,omitempty"`
	// TurnID carries the chat.submit turn identity (F15) so the resume
	// can emit the final turn.terminal under the acked id; it must
	// survive the persistence round-trip like the rest of the payload.
	TurnID   string    `json:"turn_id,omitempty"`
	ParkedAt time.Time `json:"parked_at,omitzero"`
}

// quotaTurnToRecord encodes a QuotaParkedTurn as a Class=quota
// ParkedTurnRecord for the generalized parker.
func quotaTurnToRecord(turn QuotaParkedTurn) (ParkedTurnRecord, error) {
	raw, err := json.Marshal(quotaTurnPayload{
		Message:        turn.Message,
		Parts:          turn.Parts,
		ConversationID: turn.ConversationID,
		ProviderID:     turn.ProviderID,
		CredentialKey:  turn.CredentialKey,
		SourceClient:   turn.SourceClient,
		TurnID:         turn.TurnID,
		ParkedAt:       turn.ParkedAt,
	})
	if err != nil {
		return ParkedTurnRecord{}, err
	}
	maxAttempts := turn.MaxAttempts
	if maxAttempts <= 0 {
		maxAttempts = DefaultQuotaMaxAttempts
	}
	return ParkedTurnRecord{
		ConversationID: turn.ConversationID,
		SessionID:      turn.SessionID,
		AgentID:        turn.AgentID,
		Class:          llm.FailureQuota,
		ResumeAt:       turn.UnblockAt,
		// M-4-park encode carrier (tree 04 leaf 04): the re-park generation
		// rides the record so the attempt grows across park generations and
		// every quota row carries its give-up cap. The drain-side enforcement
		// at the cap lands with leaf 04; this leaf carries the data.
		Attempt:     turn.Attempt,
		MaxAttempts: maxAttempts,
		TurnPayload: raw,
	}, nil
}

// recordToQuotaTurn decodes a Class=quota ParkedTurnRecord back into the
// QuotaParkedTurn the resume callback expects.
//
// STRICT decode (C-K1 defense in depth, tree 04 leaf 01): the tolerant
// json.Unmarshal was the second half of the C1 double-execution — throttle
// payloads share the message/conversation_id/provider_id/credential_key/
// source_client/parked_at keys, so a foreign row decoded "successfully"
// and the message re-executed through the quota router. Now: unknown keys
// (a foreign payload shape), trailing garbage, and missing REQUIRED fields
// all return an error, and the callback DROPs (never resumes) on error.
func recordToQuotaTurn(rec ParkedTurnRecord) (QuotaParkedTurn, error) {
	raw := []byte(rec.TurnPayload)
	if len(bytes.TrimSpace(raw)) == 0 {
		return QuotaParkedTurn{}, fmt.Errorf("quota payload empty")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var p quotaTurnPayload
	if err := dec.Decode(&p); err != nil {
		return QuotaParkedTurn{}, fmt.Errorf("quota payload strict decode: %w", err)
	}
	if dec.More() {
		return QuotaParkedTurn{}, fmt.Errorf("quota payload strict decode: trailing data after JSON object")
	}
	return QuotaParkedTurn{
		SessionID:      rec.SessionID,
		ConversationID: p.ConversationID,
		Message:        p.Message,
		Parts:          p.Parts,
		AgentID:        rec.AgentID,
		ProviderID:     p.ProviderID,
		CredentialKey:  p.CredentialKey,
		SourceClient:   p.SourceClient,
		TurnID:         p.TurnID,
		UnblockAt:      rec.ResumeAt,
		ParkedAt:       p.ParkedAt,
		Attempt:        rec.Attempt,
		// M-4-park (tree 04 leaf 04): the cap rides the decoded turn so a
		// re-park preserves the row's MaxAttempts (a restart re-armed row
		// keeps its give-up horizon instead of resetting to the default).
		MaxAttempts: rec.MaxAttempts,
	}, nil
}

// QuotaResumeWatcher parks chat turns interrupted by provider quota errors
// and retries them once the quota window lifts. It polls on a fixed
// interval; when the earliest unblock time for parked turns has passed, it
// drains the queue (oldest first) by invoking the resume callback supplied
// by the ChatHandler (quota-reset-resilience plan leaf 06: task deferral +
// auto-resume).
//
// MaxWait soft-stop: turns whose remaining wait exceeds MaxWait are NOT
// parked (the caller surfaces the error instead), matching contract 7's
// "schedule requeue at min(unblockAt, now+MaxWait)".
//
// The watcher is best-effort in memory: when the daemon wires parked-turn
// persistence (SetParkPersistence → the inner TurnParker), turns parked at
// shutdown survive in the store and auto-resume on the next start. Without
// it, turns parked when the daemon shuts down are dropped (logged at warn)
// and are not persisted across restarts; quota blocks are in-memory, so a
// restart re-probes providers anyway.
//
// Since tree 03 leaf 01 this is a delegating wrapper over a TurnParker:
// the watcher refuses over-MaxWait waits (quota contract) before the
// parker's generic min(ResumeAt, now+MaxWait) soft-stop can reschedule,
// and owns the quota-facing log lines. Persistence: rides the inner
// TurnParker's ParkPersistence when wired (chat kind); none otherwise.
type QuotaResumeWatcher struct {
	logger     *slog.Logger
	maxWait    time.Duration
	resumeFunc func(ctx context.Context, turn QuotaParkedTurn)

	turns *TurnParker // generalized machinery; quota decisions pre-checked here
}

// NewQuotaResumeWatcher creates a watcher. resumeFunc is invoked (in a
// background goroutine) for each parked turn once its unblock time passes;
// it is responsible for re-running the turn and pushing the result to the
// session. A nil resumeFunc disables auto-resume (Park becomes a no-op).
// maxWait <= 0 falls back to llm.DefaultQuotaMaxWait.
func NewQuotaResumeWatcher(logger *slog.Logger, resumeFunc func(ctx context.Context, turn QuotaParkedTurn), maxWait time.Duration) *QuotaResumeWatcher {
	if logger == nil {
		logger = slog.Default()
	}
	if maxWait <= 0 {
		maxWait = llm.DefaultQuotaMaxWait
	}
	w := &QuotaResumeWatcher{
		logger:     logger,
		maxWait:    maxWait,
		resumeFunc: resumeFunc,
	}
	// The inner parker runs silently: this wrapper owns the quota-facing
	// log lines so observable output stays byte-identical.
	var adapted func(context.Context, ParkedTurnRecord)
	if resumeFunc != nil {
		adapted = func(ctx context.Context, rec ParkedTurnRecord) {
			turn, err := recordToQuotaTurn(rec)
			if err != nil {
				w.logger.Error("parked quota turn payload undecodable — dropping",
					"session_id", rec.SessionID,
					"err", err,
				)
				return
			}
			resumeFunc(ctx, turn)
		}
	}
	w.turns = NewTurnParker(slog.New(slog.DiscardHandler), adapted, maxWait)
	return w
}

// SetPollInterval overrides the re-check cadence (config plumbing seam).
// Must be called before Start.
func (w *QuotaResumeWatcher) SetPollInterval(d time.Duration) {
	if w == nil || d <= 0 {
		return
	}
	w.turns.SetPollInterval(d)
}

// Start begins the background polling loop. Safe to call once; subsequent
// calls are no-ops.
func (w *QuotaResumeWatcher) Start(ctx context.Context) {
	if w == nil || w.resumeFunc == nil {
		return
	}
	w.turns.mu.Lock()
	already := w.turns.cancel != nil
	w.turns.mu.Unlock()
	if already {
		return // already started
	}
	w.turns.Start(ctx)
	w.logger.Info("quota resume watcher started",
		"poll_interval", w.turns.pollInterval,
		"max_wait", w.maxWait,
	)
}

// Stop halts the polling loop and waits for it to exit. Turns that have not
// yet resumed are logged and dropped.
func (w *QuotaResumeWatcher) Stop() {
	if w == nil {
		return
	}
	// Mirror the original watcher exactly: the dropped count is read under
	// the parker's mutex atomically with cancel, then the poller is joined.
	w.turns.mu.Lock()
	if w.turns.cancel != nil {
		w.turns.cancel()
		w.turns.cancel = nil
	}
	remaining := len(w.turns.parked)
	w.turns.mu.Unlock()

	w.turns.wg.Wait()
	if remaining > 0 {
		w.logger.Warn("quota resume watcher stopped with parked turns dropped", "dropped", remaining)
	}
}

// Park enqueues a turn for later retry once the quota window lifts.
// Returns false (and does nothing) when:
//   - auto-resume is not configured, or
//   - the wait exceeds MaxWait (soft-stop: caller surfaces the error), or
//   - the unblock time is unknown/zero (cannot schedule a resume).
func (w *QuotaResumeWatcher) Park(turn QuotaParkedTurn) bool {
	if w == nil || w.resumeFunc == nil {
		return false
	}
	if turn.UnblockAt.IsZero() {
		return false
	}
	wait := time.Until(turn.UnblockAt)
	if wait <= 0 {
		return false // already unblocked; caller should retry directly
	}
	if wait > w.maxWait {
		w.logger.Info("quota wait exceeds max_wait — not parking",
			"provider", turn.ProviderID,
			"wait", wait,
			"max_wait", w.maxWait,
		)
		return false
	}
	if turn.ParkedAt.IsZero() {
		turn.ParkedAt = time.Now()
	}
	rec, err := quotaTurnToRecord(turn)
	if err != nil {
		w.logger.Error("quota park payload encode failed — not parking",
			"session_id", turn.SessionID,
			"err", err,
		)
		return false
	}
	if !w.turns.Park(rec) {
		// Unreachable when the pre-checks above pass (the parker only
		// refuses zero/past resume times); stay safe regardless.
		return false
	}
	// Park event (tree 03 leaf 04): the chat-side quota park emits the same
	// ParkTurnEvent as the throttle/employee park sites — reason
	// "quota_wait", class "quota" — on the EXISTING agent.quota_wait topic.
	// No model ID rides the event: quota blocks are per provider/credential,
	// not per model. Resume visibility is owned by the episode tracker's
	// existing quota_cleared (to=running) lifecycle, so no quota resume
	// event is emitted here (throttle has no tracker episode, hence its own
	// throttle_resumed event).
	w.turns.emitParkEvent(rec, "", turn.ProviderID)
	w.logger.Info("parked turn pending quota reset",
		"session_id", turn.SessionID,
		"provider", turn.ProviderID,
		"unblock_at", turn.UnblockAt.Format(time.RFC3339),
		"queued", w.turns.Pending(),
	)
	return true
}

// Pending returns the number of currently parked turns.
func (w *QuotaResumeWatcher) Pending() int {
	if w == nil {
		return 0
	}
	return w.turns.Pending()
}

// SetParkEventBus forwards the park-event bus to the inner TurnParker so
// handler-side quota parks (ChatHandler's leaf 06 deferral path) emit the
// same ParkTurnEvent the loop's throttle parks emit — on the EXISTING
// agent.quota_wait topic with reason "quota_wait" + class "quota" (tree 03
// leaf 04 Task 1). Nil-guarded per repo setter convention: a nil bus or
// watcher is refused and parking stays silent (the default).
func (w *QuotaResumeWatcher) SetParkEventBus(b parkEventBus) {
	if w == nil || b == nil {
		return
	}
	w.turns.SetParkEventBus(b)
}

// SetParkPersistence forwards parked-turn persistence to the inner
// TurnParker (chat kind), so quota-parked chat turns survive daemon
// restarts and re-arm on the next start. Nil-guarded; wiring-time setter —
// call before Start (re-arm happens in Start).
func (w *QuotaResumeWatcher) SetParkPersistence(store ParkPersistence) {
	if w == nil || store == nil {
		return
	}
	w.turns.SetParkPersistence(store, ParkKindChat)
}

// SetParkBackend forwards the C-A1 backend seam (tree 20261110-parked-
// turns-as-jobs leaf 02) to the inner TurnParker: with parking.
// queue_backend enabled the daemon installs a queueParkBackend so quota
// parks persist as parked_turn queue jobs instead of parks.db rows.
// Nil-guarded per repo setter convention; wiring-time — call before
// Start (re-arm + Arm happen in Start).
func (w *QuotaResumeWatcher) SetParkBackend(b parkBackend) {
	if w == nil || b == nil {
		return
	}
	w.turns.SetBackend(b)
}

// SetPersistenceOwner forwards the C-K1 parker identity (tree 04 leaf 01)
// to the inner TurnParker: persisted quota rows are stamped with owner
// (default wiring: ParkOwnerQuotaWatcher = "quota-watcher") and the
// restart re-arm loads ONLY this watcher's rows — the partition that stops
// the throttle parker's rows from being re-executed through the quota
// router (C1). Wiring-time setter: call before Start.
func (w *QuotaResumeWatcher) SetPersistenceOwner(owner string) {
	if w == nil {
		return
	}
	w.turns.SetPersistenceOwner(owner)
}

// SetGiveUpFunc installs the attempt-cap give-up callback (M-4-park, tree
// 04 leaf 04) on the inner TurnParker: a quota record whose drain reaches
// MaxAttempts never reaches the resume callback (no LLM replay past the
// horizon) — it lands here instead, and the owner (the ChatHandler) marks
// the turn failed-terminal through the SAME give-up shape as the ordinary
// quota resume failure. A nil fn restores event-only give-ups.
func (w *QuotaResumeWatcher) SetGiveUpFunc(fn func(ctx context.Context, turn QuotaParkedTurn)) {
	if w == nil {
		return
	}
	if fn == nil {
		w.turns.SetGiveUpFunc(nil)
		return
	}
	w.turns.SetGiveUpFunc(func(ctx context.Context, rec ParkedTurnRecord) {
		turn, err := recordToQuotaTurn(rec)
		if err != nil {
			w.logger.Error("give-up quota turn payload undecodable — surfacing bare record failure",
				"session_id", rec.SessionID,
				"err", err,
			)
			fn(ctx, QuotaParkedTurn{
				SessionID:      rec.SessionID,
				ConversationID: rec.ConversationID,
				AgentID:        rec.AgentID,
				UnblockAt:      rec.ResumeAt,
				Attempt:        rec.Attempt,
				MaxAttempts:    rec.MaxAttempts,
			})
			return
		}
		fn(ctx, turn)
	})
}

// drainDue resumes every parked turn whose unblock time has passed,
// oldest-first, sequentially: a slow resume delays later resumes rather
// than reordering them. Called from the polling loop; its cadence bounds
// the delay. Turns whose window has not lifted stay parked.
func (w *QuotaResumeWatcher) drainDue(ctx context.Context) {
	if w == nil {
		return
	}
	w.turns.drainDue(ctx)
}
