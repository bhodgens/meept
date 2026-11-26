package agent

// TurnParker is the class-agnostic generalization of QuotaResumeWatcher
// (tree 03 leaf 01, master Contract 1 / SHARED-CONVENTIONS §4.5): it parks
// ParkedTurnRecords of any llm.FailureClass and resumes them (oldest-first,
// sequentially) once their resume time passes, via the caller-supplied
// callback. QuotaResumeWatcher (quota_resume.go) is a thin delegating
// wrapper over one TurnParker, byte-identical for class=FailureQuota.
//
// Scheduling mirrors the quota watcher exactly:
//   - Park refuses zero/past resume times and over-MaxWait waits return
//     false at the wrapper layer; the general Park soft-stops a record
//     whose ResumeAt is beyond MaxWait by scheduling it at now+MaxWait
//     (min(ResumeAt, now+MaxWait), §4.5) and returning true. Consumers
//     that must refuse instead (quota) pre-check before delegating.
//   - maxWait <= 0 falls back to llm.DefaultQuotaMaxWait (same default
//     source as the quota watcher, now per-parker).
//
// Persistence (park_store_sqlite.go): when a ParkPersistence is wired via
// SetParkPersistence, every accepted Park mirrors its record to the store
// under a kind-scoped persistence key, every resumed record's row is
// deleted before its resume callback runs (at-most-once: a crash mid-resume
// cannot double-deliver a reply), and Start re-arms surviving rows from the
// last run — expired rows are pruned at load. Without a wired store the
// parker stays memory-only: records parked when Stop runs are dropped
// (logged at warn) and are not persisted across restarts — mirroring the
// pre-persistence QuotaResumeWatcher (quota blocks were in-memory, so a
// restart re-probed providers anyway).

import (
	"context"
	"encoding/json"
	"log/slog"
	"sort"
	"sync"
	"time"

	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/pkg/models"
)

// DefaultTurnParkerPollInterval is the re-check cadence for parked turn
// records. It is the canonical source for DefaultQuotaResumePollInterval
// (quota_resume.go), which remains the exported quota-facing alias.
const DefaultTurnParkerPollInterval = 10 * time.Minute

// parkPersistTimeout bounds each persistence round-trip (save/delete)
// issued by the parker. Park runs on the caller's request path, so the
// bound must stay small; a timed-out write is logged and the record
// continues memory-only.
const parkPersistTimeout = 5 * time.Second

// ParkedTurnRecord is the class-agnostic parked-turn record (frozen;
// SHARED-CONVENTIONS §4.5 / master Contract 1). NAME GUARD: the type is
// ParkedTurnRecord, NOT ParkedTurn — package agent already declares
// ParkedTurn in budget_resume.go (budget watcher); a second ParkedTurn
// would be a duplicate-type compile error.
//
// EXTENSION (bughunt 2026-09-12 wave, F14 follow-up): Autonomous is an
// ADDITIVE field appended to the frozen shape — the freeze protects the
// meaning and order of the existing fields, which are unchanged; the new
// field is zero-value (false = interactive) for every record built before it
// existed and for every non-autonomous turn. It is the carrier that lets a
// park/resume keep a step job headless; see its own doc below.
//
// TurnPayload carries the class-specific original request as JSON so the
// resume router (tree 03 leaves 02/03) can re-run the turn without
// reconstructing history. For class=FailureQuota the encoding is the
// quota watcher's stored fields (see quota_resume.go quotaTurnPayload);
// class=FailureThrottle's encoding is frozen by tree 03 leaf 02.
type ParkedTurnRecord struct {
	ConversationID string
	SessionID      string
	AgentID        string
	Class          llm.FailureClass // quota | throttle (server classes only)
	ResumeAt       time.Time
	Attempt        int
	MaxAttempts    int
	TurnPayload    json.RawMessage // class-specific original request
	// Autonomous records that the parked turn executed with the AUTONOMOUS
	// marker on its context (tools.ContextWithAutonomous — daemon step jobs,
	// stepJobTurnContext) so the RESUME can re-apply it. A resume callback runs
	// on the parker's own context, which carries no turn markers: without this
	// flag a parked-then-resumed step turn re-enters the loop interactive,
	// file_write/file_edit STAGE a pending change no human can accept, the step
	// reports success, and the file never exists (e2e run 8, 2026-09-11 —
	// re-created by the F14 fix, which moved the marker off the loop but left
	// the park/resume path dropping it).
	//
	// Class payloads carry the same bit (throttledTurnPayload.Autonomous)
	// because the SQLite park store persists ONLY turn_payload: the payload
	// copy is what survives a restart, this field is the in-process copy. A
	// resume path re-applies the marker when EITHER is set (parkedAutonomous),
	// so the two can never disagree in a way that matters.
	Autonomous bool
	// Owner is the C-K1 parker identity (statemachine-remediation tree 04
	// leaf 01): the ONE parker allowed to Load/resume this record's persisted
	// row. The TurnParker stamps it at Save from SetPersistenceOwner; the
	// store's owner-scoped Load returns only rows whose owner matches. Additive
	// to the frozen record shape (same regime as Autonomous above); zero value
	// "" = unowned (memory-only records and legacy rows pre-backfill — the
	// parker treats an empty owner as "no filter" so an unwired store stays
	// byte-identical). See ParkOwner* constants in park_store_sqlite.go.
	Owner string
}

// TurnParker parks ParkedTurnRecords and retries them once their resume
// time passes. It polls on a fixed interval; when the earliest resume time
// among parked records has passed, it drains the queue (oldest first,
// sequentially — a slow resume delays later resumes rather than reordering
// them) by invoking the resume callback.
//
// MaxWait soft-stop: records whose remaining wait exceeds MaxWait are
// parked anyway but scheduled at now+MaxWait (min(ResumeAt, now+MaxWait)).
// Consumers that must refuse instead of rescheduling (chat quota) check
// the wait before calling Park.
//
// A panicking resume callback is recovered, logged, and its record
// dropped — the watcher keeps serving later records. The parker is
// best-effort in memory: with persistence wired, records parked when Stop
// runs survive in the store and re-arm on the next Start (Stop only logs
// the count); without persistence they are dropped (logged at warn).
type TurnParker struct {
	logger       *slog.Logger
	pollInterval time.Duration
	maxWait      time.Duration

	// parkEventBus, when set, receives the park/resume/give-up lifecycle
	// events (leaf 04 Task 1) on the EXISTING agent.quota_wait topic —
	// D9 observability without a new topic or WS prefix. Bus is published
	// to outside the mutex; installed once at wiring time.
	parkEventBus parkEventBus

	// parkPersistence, when set, mirrors parked records to durable
	// storage (park_store_sqlite.go). Like parkEventBus it is installed
	// once at wiring time, before Start, and read without the mutex.
	// Nil = memory-only behaviour (unchanged legacy semantics).
	parkPersistence ParkPersistence
	// parkKind scopes this parker's persisted rows (chat vs episode);
	// meaningful only when parkPersistence is set.
	parkKind ParkKind
	// persistenceOwner is the C-K1 parker identity (tree 04 leaf 01):
	// stamped onto every Save (via ParkedTurnRecord.Owner) and used to
	// load ONLY this parker's rows at re-arm. Empty = unfiltered
	// (legacy kind-only contract preserved for unwired/test parkers).
	// Installed at wiring time like the fields above.
	persistenceOwner string
	// backend, when set via SetBackend, REPLACES the store path for all
	// persistence traffic (C-A1 seam, tree 20261110-parked-turns-as-jobs
	// leaf 01): Park saves, drain deletes, re-arm loads and the Start Arm
	// hook all go to the backend ONLY — the parkPersistence store then
	// merely derives park keys and stays byte-identical empty. Nil (the
	// default, and after SetBackend(nil)) keeps the pre-seam store path
	// byte-identically. Wiring-time setter like the fields above.
	//
	// Backend mode also switches drainDue's due-check to the REAL clock:
	// a backend prunes/wakes on its own clock (C-A1's LoadOwned carries no
	// now param, TestParkBackendSeamWrapped pins it), so the parker's
	// injected test clock cannot gate backend-mode drains. The no-backend
	// path keeps reading nowFunc (existing frozen gates depend on it).
	// MaxAttempts give-up logic stays in the parker either way — a backend
	// only stores rows (gate pin M-4-park, leaf 02).
	backend parkBackend
	// parkKeyOverride, when set, derives a record's persistence key
	// (dedup identity) instead of the chat-side default. Episode wiring
	// uses it so a re-parked episode overwrites its own row (the
	// table-level twin of the employee parker's H4 dedup map). Installed
	// at wiring time like the fields above.
	parkKeyOverride func(rec ParkedTurnRecord) string

	mu     sync.Mutex
	parked []ParkedTurnRecord
	// parkKeys parallel-parks persistence keys (index-aligned while the
	// record is queued; "" for records parked without persistence).
	parkKeys   []string
	resumeFunc func(ctx context.Context, turn ParkedTurnRecord)
	// giveUpFunc, when set, receives every record the drain abandons at the
	// attempt cap (M-4-park, tree 04 leaf 04): rec.MaxAttempts > 0 &&
	// rec.Attempt >= rec.MaxAttempts. Cap records NEVER reach resumeFunc
	// (no LLM replay past the horizon); they get the give-up event plus
	// this callback, through which the owner (the quota watcher's handler)
	// marks the turn failed-terminal. Nil = give up silently (event only).
	// Installed via SetGiveUpFunc under the mutex, read under it in
	// drainDue.
	giveUpFunc func(ctx context.Context, turn ParkedTurnRecord)

	cancel   context.CancelFunc
	wg       sync.WaitGroup // polling + resume goroutines (Stop barrier)
	resumeWG sync.WaitGroup // resume goroutines only (drainDue barrier)

	// nowFunc overrides time.Now for scheduling decisions (test seam;
	// nil means time.Now). Set before Start, read without the mutex —
	// same regime as pollInterval/maxWait on the original watcher.
	nowFunc func() time.Time
	// testDrainGate, when non-nil, is consulted at the top of each
	// drainDue pass so tests can step the injected clock between drains
	// deterministically. It must not block indefinitely. Production code
	// never sets it (nil = always proceed).
	testDrainGate func() bool
}

// NewTurnParker creates a parker. resume is invoked (in a background
// goroutine) for each parked record once its resume time passes; it is
// responsible for re-running the turn and routing the result. A nil resume
// disables auto-resume (Park becomes a no-op). maxWait <= 0 falls back to
// llm.DefaultQuotaMaxWait.
func NewTurnParker(logger *slog.Logger, resume func(context.Context, ParkedTurnRecord), maxWait time.Duration) *TurnParker {
	if logger == nil {
		logger = slog.Default()
	}
	if maxWait <= 0 {
		maxWait = llm.DefaultQuotaMaxWait
	}
	return &TurnParker{
		logger:       logger,
		pollInterval: DefaultTurnParkerPollInterval,
		maxWait:      maxWait,
		resumeFunc:   resume,
	}
}

// now resolves the injected (or real) clock.
func (p *TurnParker) now() time.Time {
	if p.nowFunc != nil {
		return p.nowFunc()
	}
	return time.Now()
}

// SetPollInterval overrides the re-check cadence (config plumbing seam).
// Must be called before Start.
func (p *TurnParker) SetPollInterval(d time.Duration) {
	if p == nil || d <= 0 {
		return
	}
	p.pollInterval = d
}

// SetResumeFunc swaps the resume callback. Only intended for wiring setups
// that build a parker before the resume router exists (tree 03 leaf 02: the
// loop-installed class dispatcher replaces the constructor callback). Safe
// before Start; after Start it takes effect from the next drainDue pass.
func (p *TurnParker) SetResumeFunc(resume func(context.Context, ParkedTurnRecord)) {
	if p == nil || resume == nil {
		return
	}
	p.mu.Lock()
	p.resumeFunc = resume
	p.mu.Unlock()
}

// SetGiveUpFunc installs the attempt-cap give-up callback (M-4-park, tree
// 04 leaf 04). Called once per record the drain abandons at the cap, right
// after its give-up event is published and its persisted row is deleted.
// A nil fn clears it (give-ups go back to event-only). Takes effect from
// the next drainDue pass.
func (p *TurnParker) SetGiveUpFunc(fn func(ctx context.Context, turn ParkedTurnRecord)) {
	if p == nil {
		return
	}
	p.mu.Lock()
	p.giveUpFunc = fn
	p.mu.Unlock()
}

// Start begins the background polling loop. Safe to call once; subsequent
// calls are no-ops. With persistence wired (SetParkPersistence), the first
// Start also re-arms records persisted by the previous run: survivors are
// queued, expired rows are pruned by the store, and already-due records
// drain immediately.
func (p *TurnParker) Start(ctx context.Context) {
	if p == nil || p.resumeFunc == nil {
		return
	}
	p.mu.Lock()
	if p.cancel != nil {
		p.mu.Unlock()
		return // already started
	}
	runCtx, cancel := context.WithCancel(ctx)
	p.cancel = cancel
	p.mu.Unlock()

	p.reArm(ctx)
	if p.backend != nil {
		// C-A1: the backend starts its own drain/claim loop at Start
		// (no-op for the sqlite wrapper — the parker's poller owns the
		// drain there; a queue backend launches its claim loop here).
		p.backend.Arm(ctx)
	}

	p.wg.Go(func() {
		ticker := time.NewTicker(p.pollInterval)
		defer ticker.Stop()
		for {
			select {
			case <-runCtx.Done():
				return
			case <-ticker.C:
				p.drainDue(runCtx)
			}
		}
	})
	p.logger.Info("turn parker started",
		"poll_interval", p.pollInterval,
		"max_wait", p.maxWait,
	)
}

// Stop halts the polling loop and waits for it to exit. Records that have
// not yet resumed stay in the persistence store (if wired) and re-arm on
// the next Start; without persistence they are logged and dropped.
func (p *TurnParker) Stop() {
	if p == nil {
		return
	}
	p.mu.Lock()
	if p.cancel != nil {
		p.cancel()
		p.cancel = nil
	}
	remaining := len(p.parked)
	p.mu.Unlock()

	p.wg.Wait()
	if remaining > 0 {
		if p.backend != nil || p.parkPersistence != nil {
			p.logger.Info("turn parker stopped — parked records persisted for next start",
				"parked", remaining,
				"kind", string(p.parkKind),
			)
		} else {
			p.logger.Warn("turn parker stopped with parked records dropped", "dropped", remaining)
		}
	}
}

// parkKeyForNewRecord derives the persistence key for a freshly parked
// record. Chat turns are intentionally NOT deduped (two different user
// messages are two turns), so the key gets a wall-clock nanosecond
// component; episode parkers override per-record keys via SetParkKey
// (their H4 dedup identity lives in the payload, not the record). Called
// with the parker mutex HELD (pure computation, no I/O).
func (p *TurnParker) parkKeyForNewRecord(rec ParkedTurnRecord) string {
	if p.parkPersistence == nil {
		return ""
	}
	if p.parkKeyOverride != nil {
		if key := p.parkKeyOverride(rec); key != "" {
			return key
		}
	}
	return parkClassString(rec.Class) + "|" + rec.SessionID + "|" + p.now().UTC().Format(chatPersistenceKeyTimeFormat)
}

// Park enqueues a record for later retry once its resume time passes.
// Returns false (and does nothing) when:
//   - auto-resume is not configured, or
//   - the resume time is unknown/zero (cannot schedule), or
//   - the resume time has already passed (already due; caller should
//     retry directly).
//
// A record whose wait exceeds MaxWait is soft-stopped rather than
// refused: it is parked, scheduled at now+MaxWait
// (min(ResumeAt, now+MaxWait), SHARED-CONVENTIONS §4.5), and Park returns
// true. Consumers that must refuse over-MaxWait waits (chat quota)
// pre-check before delegating.
func (p *TurnParker) Park(turn ParkedTurnRecord) bool {
	if p == nil || p.resumeFunc == nil {
		return false
	}
	if turn.ResumeAt.IsZero() {
		return false
	}
	now := p.now()
	wait := turn.ResumeAt.Sub(now)
	if wait <= 0 {
		return false // already due; caller should retry directly
	}
	scheduledAt := turn.ResumeAt
	if wait > p.maxWait {
		// MaxWait soft-stop: cap the wait at now+maxWait.
		scheduledAt = now.Add(p.maxWait)
		p.logger.Info("park wait exceeds max_wait — scheduling at max_wait",
			"class", turn.Class,
			"wait", wait,
			"max_wait", p.maxWait,
		)
	}
	turn.ResumeAt = scheduledAt
	if p.persistenceOwner != "" {
		// C-K1: every persisted row carries exactly its owning parker.
		// Stamped before the queue append so the re-armed in-memory copy
		// and the persistence row agree.
		turn.Owner = p.persistenceOwner
	}
	p.mu.Lock()
	p.parked = append(p.parked, turn)
	// Persistence key: chat parkers (no payload context here) use the
	// class + session + park-time-nanoseconds key so distinct turns stay
	// distinct; re-armed records keep the key they were stored under.
	parkKey := p.parkKeyForNewRecord(turn)
	p.parkKeys = append(p.parkKeys, parkKey)
	n := len(p.parked)
	// Keep the queue ordered by resume time so drainDue can pop from the
	// front without scanning (typical case: homogeneous resume times).
	for i := n - 1; i > 0; i-- {
		if p.parked[i].ResumeAt.Before(p.parked[i-1].ResumeAt) {
			p.parked[i], p.parked[i-1] = p.parked[i-1], p.parked[i]
			p.parkKeys[i], p.parkKeys[i-1] = p.parkKeys[i-1], p.parkKeys[i]
		} else {
			break
		}
	}
	p.mu.Unlock()
	p.persistPark(parkKey, turn)
	p.logger.Info("parked turn pending resume",
		"class", turn.Class,
		"session_id", turn.SessionID,
		"resume_at", turn.ResumeAt.Format(time.RFC3339),
		"queued", n,
	)
	return true
}

// Pending returns the number of currently parked records.
func (p *TurnParker) Pending() int {
	if p == nil {
		return 0
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.parked)
}

// HasPendingForConversation reports whether any parked record targets the
// given conversation (ParkedTurnRecord.ConversationID). This is the parked-
// presence probe the C3 resume guards consult (regression-review R2,
// 2026-11-11): the parked shape ("", nil) from RunOnceWithParts is ambiguous
// between a genuine mid-flight re-park (a record for THIS conversation now
// sits on the parker) and a state layer that silently ABSORBED an LLM
// failure (no park row at all). Only the former may defer delivery; the
// latter must terminalize or the awaiting client hangs forever.
func (p *TurnParker) HasPendingForConversation(conversationID string) bool {
	if p == nil || conversationID == "" {
		return false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, turn := range p.parked {
		if turn.ConversationID == conversationID {
			return true
		}
	}
	return false
}

// HasPendingForTurn is the TURN-scoped form of the parked-presence probe
// the C3 resume guards consult (bughunt 11-25 A5-5). The conversation
// probe over-matches: park rows for OTHER turns of the same conversation
// (an unrelated throttle park that outlived this resume) make an
// absorbed-failure (”, nil) resume look like a genuine re-park, and the
// guard defers forever with no turn.terminal — the exact R2-2 hang it was
// written to prevent, resurrected across turns. Matching the resumed
// turn's own identity closes that: a record counts only when it carries
// THIS turnID.
//
// Legacy rows (no TurnID — parked before C-K2, or re-armed from
// pre-C-K2 persistence) cannot prove turn identity, so they fall back to
// the conversation test: a legacy park row for this conversation still
// defers delivery (the pre-A5-5 behavior), never a hang.
func (p *TurnParker) HasPendingForTurn(turnID, conversationID string) bool {
	if p == nil {
		return false
	}
	if turnID == "" {
		// The guard's own turn is legacy (no identity to match): keep the
		// conversation-scoped posture byte-identically.
		return p.HasPendingForConversation(conversationID)
	}
	if conversationID == "" {
		// No conversation to fall back on for legacy rows: match the
		// turn id only.
		p.mu.Lock()
		defer p.mu.Unlock()
		for _, turn := range p.parked {
			if parkRecordTurnID(turn) == turnID {
				return true
			}
		}
		return false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, turn := range p.parked {
		recTurn := parkRecordTurnID(turn)
		if recTurn == turnID {
			return true
		}
		if recTurn == "" && turn.ConversationID == conversationID {
			// Legacy row: conversation-scoped fallback (see above).
			return true
		}
	}
	return false
}

// parkRecordTurnID extracts the chat.submit turn identity a park record
// carries. The generalized ParkedTurnRecord has no TurnID column (the
// park store's frozen schema persists turn_payload byte-for-byte), so the
// id rides the class payload: decode it tolerantly (a malformed payload
// simply contributes no turn id). Records whose class carries no TurnID
// key (gate, episode) or fail to decode return "" and keep the legacy
// conversation-fallback posture.
func parkRecordTurnID(rec ParkedTurnRecord) string {
	if len(rec.TurnPayload) == 0 {
		return ""
	}
	var probe struct {
		TurnID string `json:"turn_id,omitempty"`
	}
	if err := json.Unmarshal(rec.TurnPayload, &probe); err != nil {
		return ""
	}
	return probe.TurnID
}

// Next returns the earliest resume time among parked records of the given
// failure class (leaf 04's per-class surface), and whether any exist.
func (p *TurnParker) Next(class llm.FailureClass) (time.Time, bool) {
	if p == nil {
		return time.Time{}, false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	var earliest time.Time
	for _, turn := range p.parked {
		if turn.Class != class {
			continue
		}
		if earliest.IsZero() || turn.ResumeAt.Before(earliest) {
			earliest = turn.ResumeAt
		}
	}
	return earliest, !earliest.IsZero()
}

// ParkWaitInfo is one failure class's parked-turn summary for the status
// surfaces (tree 03 leaf 04 Task 1): Next is the earliest scheduled resume
// among that class's parked records and Pending is how many are parked.
type ParkWaitInfo struct {
	Class   llm.FailureClass
	Next    time.Time
	Pending int
}

// WaitInfo returns one ParkWaitInfo per failure class that currently has
// parked records, sorted by Next (earliest resume first) so surfaces render
// deterministically. An empty/nil parker returns nil. Collected under the
// parker mutex; callers operate on the returned slice after release
// (mutexio convention). Mirrors Next/Pending (leaf 01) — this is the ONE
// query the TUI/GUI quota_wait labels consume.
func (p *TurnParker) WaitInfo() []ParkWaitInfo {
	if p == nil {
		return nil
	}
	p.mu.Lock()
	byClass := make(map[llm.FailureClass]ParkWaitInfo)
	for _, turn := range p.parked {
		info, ok := byClass[turn.Class]
		if !ok {
			byClass[turn.Class] = ParkWaitInfo{Class: turn.Class, Next: turn.ResumeAt, Pending: 1}
			continue
		}
		if turn.ResumeAt.Before(info.Next) {
			info.Next = turn.ResumeAt
		}
		info.Pending++
		byClass[turn.Class] = info
	}
	p.mu.Unlock()

	if len(byClass) == 0 {
		return nil
	}
	infos := make([]ParkWaitInfo, 0, len(byClass))
	for _, info := range byClass {
		infos = append(infos, info)
	}
	sort.Slice(infos, func(i, j int) bool {
		return infos[i].Next.Before(infos[j].Next)
	})
	return infos
}

// drainDue resumes every parked record whose resume time has passed,
// oldest-first, sequentially: a slow resume delays later resumes rather
// than reordering them. Called from the polling loop; its cadence bounds
// the delay. Records whose time has not passed stay parked.
func (p *TurnParker) drainDue(ctx context.Context) {
	if gate := p.testDrainGate; gate != nil && !gate() {
		return
	}
	p.mu.Lock()
	resume := p.resumeFunc
	now := p.now()
	if p.backend != nil {
		// Backend mode drains on the REAL clock: the C-A1 seam gives
		// backends no now param (LoadOwned prunes on the backend's own
		// clock), so the parker's injected test clock cannot gate
		// backend-mode due-checks without desynchronising the two
		// (TestParkBackendSeamWrapped pins this by awaiting drain+Delete
		// before advancing its fake clock). The no-backend path keeps
		// reading nowFunc — frozen 20261109 gates depend on it.
		now = time.Now()
	}
	dueIdx := 0
	for dueIdx < len(p.parked) && !p.parked[dueIdx].ResumeAt.After(now) {
		dueIdx++
	}
	if dueIdx == 0 {
		p.mu.Unlock()
		return
	}
	due := p.parked[:dueIdx]
	dueKeys := p.parkKeys[:dueIdx]
	remaining := make([]ParkedTurnRecord, len(p.parked)-dueIdx)
	copy(remaining, p.parked[dueIdx:])
	remainingKeys := make([]string, len(p.parkKeys)-dueIdx)
	copy(remainingKeys, p.parkKeys[dueIdx:])
	p.parked = remaining
	p.parkKeys = remainingKeys
	giveUp := p.giveUpFunc
	p.mu.Unlock()

	// Attempt-cap split (M-4-park, tree 04 leaf 04): a record with
	// MaxAttempts > 0 that has reached its cap gives up instead of
	// resuming — NO resume callback (no LLM replay past the horizon).
	// The row is still deleted below (at-most-once), the give-up event is
	// published, and the give-up callback (owner handler) marks the turn
	// failed-terminal. MaxAttempts <= 0 stays unlimited (legacy rows and
	// parkers that never stamp a cap keep byte-identical behaviour).
	// C4 (bughunt 2026-11-10): the split is UNCONDITIONAL — gating it on
	// giveUp/parkEventBus wiring let a bare parker (no bus, no give-up
	// callback) replay capped records forever. Without callbacks the cap
	// still stops the resume: the row is deleted and the give-up event
	// publish is a nil-safe no-op.
	var capped []ParkedTurnRecord
	var live []ParkedTurnRecord
	for _, turn := range due {
		if turn.MaxAttempts > 0 && turn.Attempt >= turn.MaxAttempts {
			capped = append(capped, turn)
		} else {
			live = append(live, turn)
		}
	}
	// Persistence delete happens BEFORE each resume callback: if the
	// daemon dies mid-resume the row is already gone, so the record
	// re-arms on the next boot exactly zero times (at-most-once resume —
	// a surviving row could never double-deliver a reply). Delete
	// failures are logged, not fatal: the drain continues.
	for _, key := range dueKeys {
		p.unpersistPark(key)
	}
	for _, turn := range capped {
		p.logger.Info("parked record at attempt cap — giving up (no resume)",
			"class", turn.Class,
			"session_id", turn.SessionID,
			"attempt", turn.Attempt,
			"max_attempts", turn.MaxAttempts,
		)
		p.emitCapGiveUpEvent(turn)
		if giveUp != nil {
			func() {
				defer func() {
					if r := recover(); r != nil {
						p.logger.Error("give-up callback panicked — record dropped",
							"class", turn.Class,
							"session_id", turn.SessionID,
							"panic", r,
						)
					}
				}()
				giveUp(ctx, turn)
			}()
		}
	}
	if len(live) == 0 {
		return
	}
	p.logger.Info("resume window passed — resuming parked records",
		"class", live[0].Class,
		"count", len(live),
	)
	// Resume sequentially: the doc contract (and the ordering test) is
	// oldest-first, which parallel goroutine launches cannot guarantee.
	// Each resume runs synchronously; a slow resume delays later resumes
	// rather than reordering them. resumeWG is retained for Stop()'s
	// barrier and is already complete when this returns. A panicking
	// callback is recovered and its record dropped so one bad resume
	// cannot take down the watcher (or the daemon).
	for _, turn := range live {
		p.wg.Add(1)
		p.resumeWG.Add(1)
		func() {
			defer p.wg.Done()
			defer p.resumeWG.Done()
			defer func() {
				if r := recover(); r != nil {
					p.logger.Error("resume callback panicked — record dropped",
						"class", turn.Class,
						"session_id", turn.SessionID,
						"panic", r,
					)
				}
			}()
			resume(ctx, turn)
		}()
	}
	// Wait for the resumed records so tests can observe the resume
	// synchronously. resumeWG is disjoint from the polling goroutine's wg
	// (waiting on wg here would deadlock with Stop).
	p.resumeWG.Wait()
}

// --- Park/resume/give-up lifecycle events (tree 03 leaf 04 Task 1, D9) ------

// ParkTurnEvent is the bus payload for parked-turn lifecycle events. It
// rides the EXISTING "agent.quota_wait" topic — the episode tracker's topic
// — with a class-carrying payload, per the leaf contract: zero new topics,
// so the WS "agent.quota" prefix match keeps classifying every park event
// as agent_progress (AGENTS.md WS classification invariant). Fields mirror
// QuotaEvent (quota_episode.go) where they overlap so the TUI/Flutter quota
// handlers consume both event shapes through one code path: agent_id, to,
// reason, model_id, provider_id. The class key is the wire vocabulary of
// parkClassString ("quota"|"throttle"); resume_at is RFC3339; waited is a
// Go duration string (a display-input value, never formatted client-side
// into wall-clock claims).
type ParkTurnEvent struct {
	AgentID string `json:"agent_id"`
	To      string `json:"to,omitempty"`
	Reason  string `json:"reason"`
	Class   string `json:"class,omitempty"`
	// UnblockAt is the wire key BOTH surfaces already read
	// (tui/app.go "unblock_at", flutter api_models.dart "unblock_at") —
	// H10 (bughunt 2026-09-03): the old `resume_at` key was invisible to
	// both, so the "throttle retry HH:MM" badge never rendered from a park
	// event. UnblockAt is the canonical field; ResumeAt (below) is kept as
	// a duplicate for any consumer of the original leaf-04 vocabulary.
	UnblockAt  string    `json:"unblock_at,omitempty"` // RFC3339
	ResumeAt   string    `json:"resume_at,omitempty"`  // RFC3339 (legacy alias)
	Waited     string    `json:"waited,omitempty"`     // Go duration string
	SessionID  string    `json:"session_id,omitempty"`
	ModelID    string    `json:"model_id,omitempty"`
	ProviderID string    `json:"provider_id,omitempty"`
	Timestamp  time.Time `json:"timestamp"`
}

// parkEventBus is the published-to interface subset of *bus.MessageBus the
// parker needs (bus.Publish(topic, msg)). A concrete field would import
// internal/bus here; the tests install a real *bus.MessageBus.
type parkEventBus interface {
	Publish(topic string, msg *models.BusMessage) int
}

// Park lifecycle reason strings (leaf contract): parked on a provider wait
// (reason follows the class — "quota_wait" | "throttle_wait"), resumed into
// the loop, or abandoned past MaxWait.
const (
	ReasonQuotaWait       = "quota_wait"       // park (class=quota)
	ReasonThrottleWait    = "throttle_wait"    // park (class=throttle)
	ReasonThrottleResumed = "throttle_resumed" // resume (class=throttle)
	ReasonThrottleGiveUp  = "throttle_give_up" // give-up past MaxWait
	// ReasonQuotaGiveUp is the attempt-cap give-up for quota records
	// (M-4-park, tree 04 leaf 04): the re-park generation reached
	// MaxAttempts, so the drain abandons instead of replaying the turn.
	ReasonQuotaGiveUp = "quota_give_up"
	// Budget park class + reasons (F5, tree 04 leaf 04). The budget watcher
	// is not a provider-failure parker, so it has no llm.FailureClass: its
	// wire class is the literal "budget", riding the SAME agent.quota_wait
	// topic and ParkTurnEvent schema (no new topic, no payload reshape).
	// The TUI/GUI wait label renders from to=quota_wait + unblock_at.
)

// ParkClassBudget is the agent.quota_wait wire class for budget-parked
// turns (F5). parkClassString only maps provider-failure classes; budget
// waits are a distinct wire class with no FailureClass equivalent.
const ParkClassBudget = "budget"

const (
	ReasonBudgetWait    = "budget_wait"    // park (class=budget)
	ReasonBudgetResumed = "budget_resumed" // resume (class=budget)
)

// parkClassString is the wire vocabulary for a FailureClass on park events
// (the lowercase class names used across the resilience forest). FailureNone
// and server_error/fatal records are never parked, so only the two parkable
// classes are mapped; anything else is "" (key omitted on the wire).
func parkClassString(class llm.FailureClass) string {
	switch class {
	case llm.FailureQuota:
		return "quota"
	case llm.FailureThrottle:
		return "throttle"
	case llm.FailureNone:
		// Gate parks (gate_park.go) carry no provider-failure class; the
		// explicit "none" wire value keeps their persistence rows
		// round-tripping without falling into the legacy quota fallback.
		return "none"
	default:
		return ""
	}
}

// SetParkEventBus installs the bus park/resume/give-up events publish to on
// the EXISTING agent.quota_wait topic (leaf 04 Task 1). Nil disables
// publishing (the default; parking stays silent). Daemon wiring calls this
// once at construction, before Start, so no lock is needed afterwards
// (same regime as pollInterval/maxWait).
func (p *TurnParker) SetParkEventBus(b parkEventBus) {
	if p == nil || b == nil {
		return
	}
	p.parkEventBus = b
}

// SetParkPersistence wires durable parked-turn storage
// (park_store_sqlite.go) and the ParkKind scoping its rows. Nil store
// restores memory-only behaviour. Like SetParkEventBus this is a
// wiring-time setter: call it once, before Start (re-arm happens in
// Start), so no lock is needed afterwards.
func (p *TurnParker) SetParkPersistence(store ParkPersistence, kind ParkKind) {
	if p == nil || store == nil {
		return
	}
	p.parkPersistence = store
	p.parkKind = kind
}

// OwnerScopedPersistence is the OPTIONAL capability seam (C-K1, tree 04
// leaf 01) a ParkPersistence may implement to load only one owner's rows:
// LoadOwned returns exactly the records Save stamped with that owner.
// SQLiteParkStore implements it; fakes that don't degrade to the
// kind-only Load (the parker's owner stamp still persists, it just cannot
// be filtered at load). Interface-at-consumer, like ParkPersistence
// itself.
type OwnerScopedPersistence interface {
	LoadOwned(ctx context.Context, kind ParkKind, owner string, now time.Time) ([]ParkedTurnRecord, []string, error)
}

// SetPersistenceOwner installs the parker's C-K1 identity (e.g.
// "quota-watcher", "throttle", "gate", "episode"). When set:
//   - every Park stamps rec.Owner before persisting, so each row carries
//     exactly one owning parker, and
//   - re-arm loads ONLY this parker's rows (when the store implements
//     OwnerScopedPersistence), closing the C1 cross-feed: two parkers
//     sharing one kind (the daemon's quota watcher + throttle parker on
//     ParkKindChat) can never re-arm each other's rows.
//
// Empty owner (the default) preserves the legacy kind-only contract
// byte-identically: no stamp, unfiltered Load. Wiring-time setter — call
// once before Start, like SetParkPersistence.
func (p *TurnParker) SetPersistenceOwner(owner string) {
	if p == nil {
		return
	}
	p.persistenceOwner = owner
}

// SetBackend installs the C-A1 parkBackend seam (tree 20261110-parked-
// turns-as-jobs leaf 01). NON-NIL: every persistence call site routes to
// the backend ONLY — Park's save (via keyedParkBackend.SaveKeyed when the
// backend implements it, else plain Save), drain's delete, re-arm's load,
// and an Arm(ctx) at Start. The store wired by SetParkPersistence is then
// consulted only to derive park keys (parkKeyForNewRecord) and stays
// byte-identical empty (TestParkBackendSeamWrapped pins "backend REPLACES
// the store path, not mirrors"). NIL: nil-safe no-op — the current default
// sqlite store path keeps running byte-identically (the baseline pins in
// the gate: no SetBackend call AND SetBackend(nil) both leave the store
// traffic unchanged). Wiring-time setter, like SetParkPersistence.
func (p *TurnParker) SetBackend(b parkBackend) {
	if p == nil || b == nil {
		return
	}
	p.backend = b
}

// SetParkKey installs a per-record persistence-key override (episode
// wiring: the H4 employee+phase+trigger identity derived from
// goalTurnPayload). Nil disables the override (chat-side default keys).
// Wiring-time setter, like SetParkPersistence.
func (p *TurnParker) SetParkKey(keyFn func(rec ParkedTurnRecord) string) {
	if p == nil {
		return
	}
	p.parkKeyOverride = keyFn
}

// DefaultLegacyThrottleMaxAttempts is the L14 migration-at-load cap: the
// attempt ceiling stamped onto class=throttle records re-armed from
// persistence with MaxAttempts==0 (rows written before the encode-side
// DefaultThrottleMaxAttempts stamp existed). It mirrors the park-site cap
// (loop_park.go) so a legacy row terminalizes exactly like a modern one.
// Deliberately a separate constant: the reArm migration lives in the
// parker (this file, the load seam shared by the store path and the C-A1
// backend path), not at any one encode site, and it must stay wired even
// if the encode-side constant moves.
const DefaultLegacyThrottleMaxAttempts = 5

// reArm loads this parker's kind from the persistence store and queues
// every surviving record (expired rows are pruned by Load itself). Called
// from Start before the polling goroutine spawns, so records whose resume
// time already passed while the daemon was down are drained by the
// immediate drainDue below — within one poll interval of boot instead of
// one poll interval late.
//
// EXPIRED-WHILE-DOWN SEMANTICS (C-K1 backend contract): records whose
// resume time expired while the daemon was down are NOT resumed — both
// persistence backends DELETE such rows outright at Load (the sqlite
// store's expired-bucket prune and the queue backend's
// LoadOwnedKeyed expired bucket). Catch-up resume is NOT implemented:
// an expired-during-downtime park is dropped silently, never re-armed.
//
// Persistence is load-best-effort: a store failure logs and leaves the
// in-memory queue empty (the daemon still runs; the records are retried on
// the next boot).
func (p *TurnParker) reArm(ctx context.Context) {
	if p.backend == nil && p.parkPersistence == nil {
		return
	}
	now := p.now()
	var records []ParkedTurnRecord
	var keys []string
	var err error
	switch {
	case p.backend != nil:
		// C-A1 seam: re-arm loads through the backend ONLY. A keyed
		// backend keeps the parker's persistence keys (byte-identical
		// delete/re-arm identity with the store path); a plain backend
		// returns records without keys — drain then cannot Delete them
		// (empty keys skip), so such backends must be idempotent on
		// resurrection themselves (leaf 02's queue backend owns that).
		if kb, ok := p.backend.(keyedParkBackend); ok {
			records, keys, err = kb.LoadOwnedKeyed(ctx, p.parkKind, p.persistenceOwner, now)
		} else {
			records, err = p.backend.LoadOwned(ctx, p.parkKind, p.persistenceOwner)
		}
	case p.persistenceOwner != "":
		if osp, ok := p.parkPersistence.(OwnerScopedPersistence); ok {
			records, keys, err = osp.LoadOwned(ctx, p.parkKind, p.persistenceOwner, now)
		} else {
			// Store cannot filter by owner: fall back to the kind-only
			// load (legacy semantics). The owner stamp still persists, so
			// a later store upgrade re-partitions correctly.
			records, keys, err = p.parkPersistence.Load(ctx, p.parkKind, now)
		}
	default:
		records, keys, err = p.parkPersistence.Load(ctx, p.parkKind, now)
	}
	if err != nil {
		p.logger.Warn("park persistence: re-arm load failed — records left for next boot",
			"kind", string(p.parkKind),
			"error", err,
		)
		return
	}
	if len(records) == 0 {
		return
	}
	// L14 (bughunt 2026-11-24): migration-at-load for pre-cap throttle
	// rows. The encode-side stamp of the throttle cap only covers parks
	// made AFTER it landed; rows persisted before it carry MaxAttempts=0,
	// so the drain-side give-up split (drainDue: MaxAttempts > 0 &&
	// Attempt >= MaxAttempts) never fires and an always-blocked endpoint
	// replays the turn forever — the exact silent-forever shape the cap
	// exists to kill. Stamping at re-arm feeds those legacy rows into the
	// EXISTING M-4-park machinery (give-up event + SetGiveUpFunc callback,
	// the lane handler.go's giveUpThrottleParkedTurn subscribes to)
	// instead of replaying. CLASS-GATED to FailureThrottle: quota rows
	// keep their own lane semantics (giveUpQuotaParkedTurn + the quota
	// park-site cap) byte-identically, and none/unknown rows are never
	// reinterpreted (C-K1 strict-class discipline). Log once per stamped
	// row at Debug: this is a boot-time migration, not a steady-state
	// signal.
	stamped := 0
	for i := range records {
		if records[i].Class == llm.FailureThrottle && records[i].MaxAttempts == 0 {
			records[i].MaxAttempts = DefaultLegacyThrottleMaxAttempts
			stamped++
			p.logger.Debug("park persistence: legacy throttle row stamped with the attempt cap",
				"kind", string(p.parkKind),
				"session_id", records[i].SessionID,
				"attempt", records[i].Attempt,
				"max_attempts", records[i].MaxAttempts,
			)
		}
	}
	if stamped > 0 {
		p.logger.Info("park persistence: stamped the attempt cap on legacy throttle rows",
			"kind", string(p.parkKind),
			"rows", stamped,
		)
	}
	p.mu.Lock()
	for i, rec := range records {
		p.parked = append(p.parked, rec)
		p.parkKeys = append(p.parkKeys, keys[i])
	}
	sort.SliceStable(p.parked, func(i, j int) bool {
		return p.parked[i].ResumeAt.Before(p.parked[j].ResumeAt)
	})
	n := len(p.parked)
	p.mu.Unlock()
	p.logger.Info("park persistence: re-armed records from previous run",
		"kind", string(p.parkKind),
		"count", n,
	)
	// Records whose wait expired while the daemon was down resume
	// immediately (persistence extends MaxWait past shutdown; the
	// pre-persistence contract dropped them entirely).
	p.drainDue(ctx)
}

// persistPark mirrors an accepted park to the store or, with the C-A1 seam
// wired (SetBackend), to the backend ONLY — the store is never touched in
// backend mode. Best-effort: a failure is logged and the turn stays parked
// in memory only (matching the legacy no-persistence behaviour for that
// record).
func (p *TurnParker) persistPark(key string, rec ParkedTurnRecord) {
	if p.backend != nil {
		ctx, cancel := context.WithTimeout(context.Background(), parkPersistTimeout)
		defer cancel()
		var err error
		if kb, ok := p.backend.(keyedParkBackend); ok && key != "" {
			err = kb.SaveKeyed(ctx, p.parkKind, key, rec)
		} else {
			// Plain C-A1 Save carries no key: the backend derives its own
			// row identity (sqlite wrapper: the chat-style default key).
			err = p.backend.Save(ctx, rec)
		}
		if err != nil {
			p.logger.Warn("park backend: save failed — record parked in memory only",
				"kind", string(p.parkKind),
				"session_id", rec.SessionID,
				"error", err,
			)
		}
		return
	}
	if p.parkPersistence == nil || key == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), parkPersistTimeout)
	defer cancel()
	if err := p.parkPersistence.Save(ctx, p.parkKind, key, rec); err != nil {
		p.logger.Warn("park persistence: save failed — record parked in memory only",
			"kind", string(p.parkKind),
			"session_id", rec.SessionID,
			"error", err,
		)
	}
}

// unpersistPark removes a record's row. Called on resume (delete happens
// BEFORE the callback: at-most-once resume, no resurrection) and on
// post-restart drops. Best-effort: a failure is logged and never blocks
// the drain loop.
func (p *TurnParker) unpersistPark(key string) {
	if p.backend != nil {
		if key == "" {
			return // no identity to delete (memory-only park, no store wired)
		}
		ctx, cancel := context.WithTimeout(context.Background(), parkPersistTimeout)
		defer cancel()
		if err := p.backend.Delete(ctx, p.parkKind, key); err != nil {
			p.logger.Warn("park backend: delete failed — record may re-arm on next boot",
				"kind", string(p.parkKind),
				"error", err,
			)
		}
		return
	}
	if p.parkPersistence == nil || key == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), parkPersistTimeout)
	defer cancel()
	if err := p.parkPersistence.Delete(ctx, p.parkKind, key); err != nil {
		p.logger.Warn("park persistence: delete failed — record may re-arm on next boot",
			"kind", string(p.parkKind),
			"error", err,
		)
	}
}

// publishParkEvent marshals ev and publishes it on the agent.quota_wait
// topic when a park event bus is wired. Best-effort like every parker side
// channel: a marshal failure is logged at warn and never affects parking.
// Nil-receiver safe: the emit* callers run at park/resume/give-up sites that
// may run with an unwired parker.
func (p *TurnParker) publishParkEvent(ev ParkTurnEvent) {
	if p == nil || p.parkEventBus == nil {
		return
	}
	msg, err := models.NewBusMessage(models.MessageTypeEvent, ev.AgentID, ev)
	if err != nil {
		p.logger.Warn("park event marshal failed — event dropped",
			"reason", ev.Reason,
			"error", err,
		)
		return
	}
	msg.Topic = "agent.quota_wait"
	p.parkEventBus.Publish("agent.quota_wait", msg)
}

// emitParkEvent publishes the parked event for rec; the reason follows the
// class ("quota_wait" | "throttle_wait" per the leaf contract). modelID/
// providerID ride from the park call site (they live in the class payload,
// not the frozen ParkedTurnRecord) so surfaces can show which model is
// waiting (D9).
func (p *TurnParker) emitParkEvent(rec ParkedTurnRecord, modelID, providerID string) {
	reason := ReasonQuotaWait
	if rec.Class == llm.FailureThrottle {
		reason = ReasonThrottleWait
	}
	p.publishParkEvent(ParkTurnEvent{
		AgentID:    rec.AgentID,
		To:         "quota_wait",
		Reason:     reason,
		Class:      parkClassString(rec.Class),
		UnblockAt:  rec.ResumeAt.Format(time.RFC3339), // H10: key surfaces read
		ResumeAt:   rec.ResumeAt.Format(time.RFC3339), // legacy leaf-04 alias
		SessionID:  rec.SessionID,
		ModelID:    modelID,
		ProviderID: providerID,
		Timestamp:  p.now(),
	})
}

// emitResumeEvent publishes the resumed event for rec with the time it
// actually waited.
//
// D-M3 (bughunt 2026-09-04): rec.ResumeAt is the SCHEDULED resume time,
// which the parker's MaxWait soft-stop rewrites to now+MaxWait (parked_turn.go
// Park). ParkedAt is not on the frozen ParkedTurnRecord, but the throttle
// TurnPayload carries it — pass the true park time through trueParkAt when
// the caller has it so Waited reflects the real wait (park -> resume),
// otherwise the computation falls back to now - ResumeAt, which UNDERSTATES
// the wait whenever a soft-stop fired.
func (p *TurnParker) emitResumeEvent(rec ParkedTurnRecord, trueParkAt time.Time) {
	waitedFrom := rec.ResumeAt
	if !trueParkAt.IsZero() {
		waitedFrom = trueParkAt
	}
	p.publishParkEvent(ParkTurnEvent{
		AgentID:   rec.AgentID,
		To:        "running",
		Reason:    ReasonThrottleResumed,
		Class:     parkClassString(rec.Class),
		Waited:    p.now().Sub(waitedFrom).String(),
		SessionID: rec.SessionID,
		Timestamp: p.now(),
	})
}

// emitGiveUpEvent publishes the give-up event for an abandoned wait (the D8
// ThrottleGiveUpError surface). To stays empty: a give-up is a failure
// surface, not a parked-state change.
func (p *TurnParker) emitGiveUpEvent(agentID, modelID, providerID string, waited time.Duration) {
	p.publishParkEvent(ParkTurnEvent{
		AgentID:    agentID,
		Reason:     ReasonThrottleGiveUp,
		Class:      parkClassString(llm.FailureThrottle),
		Waited:     waited.String(),
		ModelID:    modelID,
		ProviderID: providerID,
		Timestamp:  p.now(),
	})
}

// emitCapGiveUpEvent publishes the attempt-cap give-up for a record the
// drain abandoned past MaxAttempts (M-4-park). The class rides the record's
// own wire class (quota rows → "quota") so surfaces attribute the give-up;
// reason is quota_give_up for class=quota records and throttle_give_up for
// class=throttle records (the established give-up vocabulary — the gate
// asserts a reason containing "give_up" either way).
func (p *TurnParker) emitCapGiveUpEvent(rec ParkedTurnRecord) {
	reason := ReasonQuotaGiveUp
	if rec.Class == llm.FailureThrottle {
		reason = ReasonThrottleGiveUp
	}
	p.publishParkEvent(ParkTurnEvent{
		AgentID:   rec.AgentID,
		Reason:    reason,
		Class:     parkClassString(rec.Class),
		SessionID: rec.SessionID,
		Waited:    p.now().Sub(rec.ResumeAt).String(),
		Timestamp: p.now(),
	})
}

// EmitParkEvent is the exported park-event hook for park sites outside the
// agent package (the employee goal-loop parker shares this TurnParker; leaf
// 04 wires its emission through the same agent.quota_wait topic, D9).
// modelID/providerID may be empty when the park site has no model context.
func (p *TurnParker) EmitParkEvent(rec ParkedTurnRecord, modelID, providerID string) {
	p.emitParkEvent(rec, modelID, providerID)
}

// EmitResumeEvent is the exported resume-event hook, symmetric to
// EmitParkEvent: call it from external resume sites right before the turn
// re-enters its loop. trueParkAt may be zero when the caller has no park
// timestamp (Waited then measures from the scheduled ResumeAt — see
// emitResumeEvent for the D-M3 accuracy note).
func (p *TurnParker) EmitResumeEvent(rec ParkedTurnRecord, trueParkAt time.Time) {
	p.emitResumeEvent(rec, trueParkAt)
}
