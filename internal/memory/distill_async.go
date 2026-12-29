package memory

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/bhodgens/meept/internal/memory/conflict"
	"github.com/bhodgens/meept/internal/queue"
)

// Async distillation (plan forest 20261012-memory-capability-forest, tree 01
// leaf L2): raw L0 conversation lines are distilled OFF the turn path into L1
// claims and L2 session-scene summaries via the PersistentQueue.
//
// NOTE: this file cannot import internal/memory/l0 — l0 imports this package
// for SanitizeForStore. The l0Record/readL0 helpers below mirror the frozen
// §2.1 JSONL schema and l0's tolerant scan (blank/torn lines skipped); the
// test file uses the real l0.Recorder for fixtures.

// Queue job types for the async distill pipeline (SHARED-CONVENTIONS §2.2).
const (
	// MemoryJobL1Extract distills raw L0 lines into auto-status claims.
	MemoryJobL1Extract queue.JobType = "memory.l1_extract"
	// MemoryJobL2Scene segments a session-day into scene summary files.
	MemoryJobL2Scene queue.JobType = "memory.l2_scene"
)

// markerCategory is the Category of the per-session L0 progress marker
// memory. Markers are plain episodic memories whose metadata carries
// session_id and l0_progress (the last fully-processed L0 message ID);
// append-only semantics: each advance stores a NEW marker row and readers
// take the newest (keyed rowid-desc lookup).
const markerCategory = "l0_progress"

// L1ExtractPayload is the memory.l1_extract payload (SHARED-CONVENTIONS §2.2).
//
// Two shapes ride this one payload (owner ruling D3, H7/A3-1):
//   - Day-file shape (the capture path, daemon memory_capture.go): L0Path
//     points at the session's L0 JSONL day file and SinceMsgID marks the
//     window start. This shape is byte-identical to the pre-D3 contract and
//     its per-session l0_progress marker semantics are unchanged.
//   - Row shape (tier-policy compression): MemoryIDs carries the EXACT
//     memory row ids the engine planned. When non-empty it takes precedence
//     over L0Path; the worker distills exactly those rows (no second
//     lookup, no day-file read) and idempotence lives on the rows
//     themselves (the compressed flag below), not on the marker.
type L1ExtractPayload struct {
	SessionID  string `json:"session_id"`
	L0Path     string `json:"l0_path"`
	SinceMsgID string `json:"since_msg_id,omitempty"`
	// MemoryIDs is the row-based compress selection (tierpolicy
	// planCompress Action.TargetIDs). Empty for the day-file shape, so
	// pre-D3 payloads marshal byte-identically (omitempty).
	MemoryIDs []string `json:"memory_ids,omitempty"`
}

// RowCompressedKey is the metadata flag stamped in place on a memory row
// once a row-shape compress job has distilled it (D3 idempotence: rows
// already distilled must not re-emit claims). Mirrors the day-file
// marker's "window already covered -> suppressed" semantics.
const RowCompressedKey = "l1_compressed"

// L2ScenePayload is the memory.l2_scene payload (SHARED-CONVENTIONS §2.2).
type L2ScenePayload struct {
	SessionID string `json:"session_id"`
	// SinceTS is RFC3339 bearing the offset of the LOCAL frame that names the
	// L0 day files (see the L0/L2 calendar convention below); its calendar
	// date selects the L0 day file and the scene file names. The scene pass
	// covers the full session-day.
	SinceTS string `json:"since_ts"`
}

// JobEnqueuer is the minimal queue surface the distill pipeline needs.
// Adapted to the real queue API: *queue.PersistentQueue satisfies it via
// Queue.Enqueue(ctx, *Job). No handler registry exists in internal/queue —
// dispatch is worker.JobProcessor.Process — so DistillWorker exposes a
// matching Process method for the wiring leaf (T01-L3) to hand to a worker.
type JobEnqueuer interface {
	Enqueue(ctx context.Context, job *queue.Job) error
}

// DistillLLM is the narrow LLM interface for distill jobs, mirroring the
// AmbientClassifierLLM precedent (defined locally to avoid an import cycle on
// internal/llm). The daemon adapts its resolved memory_model slot chatter
// (memory_model client > general provider > general client) to this.
type DistillLLM interface {
	// DistillComplete sends one distill prompt and returns the raw JSON body.
	DistillComplete(ctx context.Context, prompt string) ([]byte, error)
}

// DistillWorkerConfig holds construction parameters for DistillWorker.
type DistillWorkerConfig struct {
	// Manager stores L1 claims and the per-session L0 progress markers.
	Manager *Manager
	// LLM runs extraction and scene-segmentation prompts. Nil LLM: L1 fails
	// (queue retry/backoff applies); L2 degrades to the fallback scene.
	LLM DistillLLM
	// DataDir is the memory data dir (<dataDir>/l0, <dataDir>/l2).
	DataDir string
	// Enqueuer, when non-nil, is used to chain one L2 job after each L1
	// success. Nil = chaining disabled (L3 wiring decides).
	Enqueuer JobEnqueuer
	// Conflict, when non-nil with Enabled=true, runs LLM conflict detection
	// over each L1 extraction batch before storing (tree 02 leaf L2). Nil or
	// disabled: candidates are stored directly — no recall, no LLM call.
	Conflict *ConflictWiring
	// Compactor, when non-nil, compacts the L0 window (merge tool +
	// observation pairs, dedup observations, summary middle) before the L1
	// extraction prompt is assembled — HALO Phase 6 atomic compaction
	// (agent.atomic_compaction, default false). Nil = disabled.
	Compactor *Compactor
	// Now supplies the worker's wall clock in the LOCAL frame (the L0/L2
	// calendar convention above). Nil = time.Now. Test seam for the L2 day
	// derivation: without it the chained day is unassertable off the wall
	// clock.
	Now    func() time.Time
	Logger *slog.Logger
}

// DistillWorker consumes memory.l1_extract / memory.l2_scene queue jobs.
type DistillWorker struct {
	manager  *Manager
	llm      DistillLLM
	dataDir  string
	enqueuer JobEnqueuer
	conflict *ConflictWiring
	now      func() time.Time
	logger   *slog.Logger
	// compactor is the optional HALO Phase 6 atomic tool-turn compactor
	// (agent.atomic_compaction; internal/memory/consolidation_compact.go).
	// Nil = disabled: the L1 prompt sees the raw window, byte-identical to
	// the pre-wiring behavior.
	compactor *Compactor
	// noModelWarned dedups the models-less Warn (T4 of the memory-defaults
	// leaf): ONE Warn per worker lifetime, not one per retry cycle — a
	// models-less default-on daemon must not spam the log on every queued
	// distill job. Guarded by noModelMu.
	noModelMu     sync.Mutex
	noModelWarned bool
}

// AtomicCompactor returns the worker's optional atomic compactor (HALO
// Phase 6, agent.atomic_compaction). Nil when disabled. Read-only accessor:
// the daemon wiring test pins construction through it; compaction itself is
// transparent to job processing.
func (w *DistillWorker) AtomicCompactor() *Compactor {
	return w.compactor
}

// warnNoModelOnce logs the models-less skip warning at most once per worker.
// The queue layer owns retry/backoff, so the JOB stays queued and will be
// re-driven when a model becomes available (the L0 lines survive on disk;
// the progress marker never advances on a skip, so the retry re-reads the
// same window — no lost lines, no duplicated claims).
func (w *DistillWorker) warnNoModelOnce(stage string) {
	w.noModelMu.Lock()
	defer w.noModelMu.Unlock()
	if w.noModelWarned {
		return
	}
	w.noModelWarned = true
	w.logger.Warn("distill: no memory model available; distill jobs skip until a model resolves "+
		"(jobs stay queued; l0 lines preserved; set models.json5 memory_model or configure a provider)",
		"stage", stage)
}

// NewDistillWorker constructs a distill worker.
func NewDistillWorker(cfg DistillWorkerConfig) *DistillWorker {
	w := &DistillWorker{
		manager:   cfg.Manager,
		llm:       cfg.LLM,
		dataDir:   cfg.DataDir,
		enqueuer:  cfg.Enqueuer,
		conflict:  cfg.Conflict,
		now:       cfg.Now,
		logger:    cfg.Logger,
		compactor: cfg.Compactor,
	}
	if w.now == nil {
		w.now = time.Now
	}
	if w.logger == nil {
		w.logger = slog.Default()
	}
	return w
}

// jobProcessor is the internal/worker.JobProcessor shape, restated locally so
// internal/memory need not import internal/worker. Compile-time conformance.
type jobProcessor interface {
	Process(ctx context.Context, job *queue.Job) (any, error)
}

var _ jobProcessor = (*DistillWorker)(nil)

// Process dispatches one queue job by type. LLM and store failures return an
// error — the queue's retry/backoff/dead-letter path owns failure handling
// (no private retry loop).
func (w *DistillWorker) Process(ctx context.Context, job *queue.Job) (any, error) {
	if job == nil {
		return nil, errors.New("distill: nil job")
	}
	switch job.Type {
	case MemoryJobL1Extract:
		return w.handleL1Extract(ctx, job.Payload)
	case MemoryJobL2Scene:
		return w.handleL2Scene(ctx, job.Payload)
	default:
		return nil, fmt.Errorf("distill: unsupported job type %q", job.Type)
	}
}

// EnqueueL1 enqueues one memory.l1_extract job.
func EnqueueL1(ctx context.Context, q JobEnqueuer, p L1ExtractPayload) (string, error) {
	job, err := queue.NewJob(MemoryJobL1Extract, p)
	if err != nil {
		return "", fmt.Errorf("distill: build l1 job: %w", err)
	}
	if err := q.Enqueue(ctx, job); err != nil {
		return "", fmt.Errorf("distill: enqueue l1: %w", err)
	}
	return job.ID, nil
}

// EnqueueL2 enqueues one memory.l2_scene job.
func EnqueueL2(ctx context.Context, q JobEnqueuer, p L2ScenePayload) (string, error) {
	job, err := queue.NewJob(MemoryJobL2Scene, p)
	if err != nil {
		return "", fmt.Errorf("distill: build l2 job: %w", err)
	}
	if err := q.Enqueue(ctx, job); err != nil {
		return "", fmt.Errorf("distill: enqueue l2: %w", err)
	}
	return job.ID, nil
}

// handleL1Extract reads the session's L0 lines since the payload position,
// runs the ambient extraction prompt, stores each candidate as an auto claim,
// then advances the per-session marker. The marker advances ONLY on full
// success: an LLM or store error returns before any marker write, so the
// queue retry re-reads the same window. A duplicate enqueue (marker already
// at the payload position) suppresses the work — no LLM call, no claims.
func (w *DistillWorker) handleL1Extract(ctx context.Context, payload []byte) (any, error) {
	var p L1ExtractPayload
	if err := json.Unmarshal(payload, &p); err != nil {
		return nil, fmt.Errorf("distill: parse l1 payload: %w", err)
	}
	if p.SessionID == "" {
		return nil, errors.New("distill: l1 payload missing session_id")
	}
	if p.L0Path == "" && len(p.MemoryIDs) == 0 {
		return nil, errors.New("distill: l1 payload missing l0_path")
	}
	// Call attribution (session-fidelity C-D1): the distill worker's LLM
	// call carries the payload session's canonical id.
	ctx = withMemoryCallScope(ctx, Memory{SessionID: p.SessionID})
	if w.manager == nil {
		return nil, errors.New("distill: l1 worker has no memory manager")
	}
	if len(p.MemoryIDs) > 0 {
		// Row shape (owner ruling D3, H7/A3-1): tier-policy compression
		// carries the engine's EXACT target row ids and the worker
		// distills exactly those rows. The per-session l0 marker is the
		// day-file shape's idempotence device; this shape must not touch
		// it (a tierpolicy: pseudo-session marker would poison real
		// sessions' suppression). Idempotence lives on the rows
		// themselves (RowCompressedKey).
		return w.handleL1RowCompress(ctx, p)
	}
	if w.llm == nil {
		// Models-less host (memory-defaults leaf 02 T4): default-on L0
		// means jobs are enqueued on every daemon, but a host with NO
		// resolvable model must not error-loop the queue. Skip with ONE
		// Warn per cycle and leave the job queued (return no error) —
		// the marker never advances, so a later model-driven cycle
		// re-distills the same window from the surviving L0 lines.
		w.warnNoModelOnce("l1")
		return map[string]any{
			"status":     "skipped_no_model",
			"session_id": p.SessionID,
		}, nil
	}

	marker, err := w.l0ProgressMarker(ctx, p.SessionID)
	if err != nil {
		return nil, err
	}
	if marker != "" && (marker == p.SinceMsgID || markerPosCoversFileEnd(p.L0Path, p.SessionID, marker)) {
		// Duplicate enqueue: this window is already fully distilled.
		w.chainL2(ctx, p.SessionID)
		return map[string]any{"status": "suppressed", "session_id": p.SessionID}, nil
	}

	recs, err := readL0Records(p.L0Path, p.SessionID, p.SinceMsgID)
	if err != nil {
		return nil, err
	}

	lastID := p.SinceMsgID
	stored := 0
	merged := 0
	if len(recs) > 0 {
		// Atomic compaction (HALO Phase 6, agent.atomic_compaction): when
		// wired, the prompt sees the compacted turn list — tool + observation
		// pairs merged, adjacent observations deduped, a large middle
		// replaced by one summary turn. Nil compactor = raw window,
		// byte-identical to the pre-wiring prompt.
		window := formatL0Conversation(recs)
		if w.compactor != nil {
			compacted := w.compactor.CompactTurns(toTurnRecords(recs))
			window = formatCompactedTurns(compacted)
			w.logger.Debug("l1 window compacted",
				"records", len(recs),
				"compacted_turns", len(compacted),
			)
		}
		prompt := fmt.Sprintf(ambientExtractionPromptTemplate, strings.Join(window, "\n"))
		raw, err := w.llm.DistillComplete(ctx, prompt)
		if err != nil {
			return nil, fmt.Errorf("distill l1: llm extraction: %w", err)
		}
		candidates, err := ParseAmbientCandidates(raw)
		if err != nil {
			// A genuinely non-array ambient response is an expected degraded
			// shape (issue #237): the distill result reports success with zero
			// claims, the l0_progress marker still advances (the window was
			// READ, just unextractable) and NO queue retry is armed — the
			// same posture as the turn-terminal capture path.
			if errors.Is(err, ErrNoAmbientArray) {
				w.logger.Debug("distill l1: no JSON array in ambient response; skipping window",
					"session_id", p.SessionID)
				// The marker still advances to the window's last record:
				// the block tail below sets lastID = recs[last].ID for
				// every path, so the degraded (unextractable) window is
				// READ-advanced exactly like the extracted one (#237).
				candidates = nil
			} else {
				return nil, fmt.Errorf("distill l1: parse candidates: %w", err)
			}
		}
		stored, merged, err = w.storeCandidates(ctx, candidates)
		if err != nil {
			return nil, err
		}
		lastID = recs[len(recs)-1].ID
	}

	if err := w.advanceMarker(ctx, p.SessionID, lastID); err != nil {
		return nil, err
	}
	w.chainL2(ctx, p.SessionID)
	return map[string]any{
		"status":          "ok",
		"session_id":      p.SessionID,
		"claims_stored":   stored,
		"conflict_merged": merged,
		"l0_progress":     lastID,
	}, nil
}

// handleL1RowCompress distills the payload's EXACT memory rows into L1
// claims (owner ruling D3: "compress jobs must carry the engine's EXACT
// target row IDs; the worker compresses exactly those rows"). One
// extraction call is made over the selected row contents using the SAME
// ambientExtractionPromptTemplate as the day-file shape, so extraction
// quality is shape-independent.
//
// Shape differences from handleL1Extract are deliberate:
//   - No l0_progress marker read or write. The marker contract is for
//     day-file window reads; a tierpolicy:<tier> pseudo-session marker
//     must never join the marker namespace (real session suppression is
//     keyed by session_id; the prefix keeps them disjoint anyway, but
//     touching markers here would still be wrong for row semantics).
//   - Idempotence lives on the rows: each distilled row is flagged in
//     place with RowCompressedKey (the status-flag mirror of what the
//     marker does for windows — "rows already distilled must not
//     re-emit claims"). Rows already flagged are excluded from the
//     prompt; a retried job that failed before flagging re-reads the
//     same window (claims are content-deduped downstream, same posture
//     as the day-file retry).
//   - Missing rows (evicted between planning and processing) are
//     skipped, not fatal — the engine counts the enqueue, not the
//     landing; dead rows carrying a live claim are not a distill error.
func (w *DistillWorker) handleL1RowCompress(ctx context.Context, p L1ExtractPayload) (any, error) {
	// Call attribution (session-fidelity C-D1): the row-compress LLM call
	// carries the payload session's canonical id.
	ctx = withMemoryCallScope(ctx, Memory{SessionID: p.SessionID})
	if w.llm == nil {
		// Same models-less posture as the day-file shape: Warn once,
		// leave the job queued (rows are NOT flagged, so a later
		// model-driven cycle re-distills exactly the same rows).
		w.warnNoModelOnce("l1")
		return map[string]any{
			"status":     "skipped_no_model",
			"session_id": p.SessionID,
		}, nil
	}
	epi := w.manager.Episodic()
	if epi == nil {
		return nil, errors.New("distill: episodic store unavailable for row compress")
	}

	type pendingRow struct {
		id   string
		meta map[string]any
	}
	var (
		lines   []string
		pending []pendingRow
		flagged int
		missing int
	)
	for _, id := range p.MemoryIDs {
		if id == "" {
			continue
		}
		res, err := epi.GetByID(ctx, id)
		if err != nil {
			if errors.Is(err, ErrNotFound) {
				missing++
				continue
			}
			return nil, fmt.Errorf("distill l1 row %s: load: %w", id, err)
		}
		if res == nil {
			missing++
			continue
		}
		if metaStringFlag(res.Memory.Metadata, RowCompressedKey) {
			flagged++ // already compressed: must not re-emit claims
			continue
		}
		lines = append(lines, res.Memory.Content)
		pending = append(pending, pendingRow{id: id, meta: res.Memory.Metadata})
	}
	if len(pending) == 0 {
		// Nothing left to distill: every row is flagged or gone. The
		// row-shape analogue of the day-file "suppressed" duplicate.
		return map[string]any{
			"status":          "suppressed",
			"session_id":      p.SessionID,
			"rows_total":      len(p.MemoryIDs),
			"rows_compressed": flagged,
			"rows_missing":    missing,
		}, nil
	}

	prompt := fmt.Sprintf(ambientExtractionPromptTemplate, strings.Join(lines, "\n"))
	raw, err := w.llm.DistillComplete(ctx, prompt)
	if err != nil {
		return nil, fmt.Errorf("distill l1: llm extraction: %w", err)
	}
	candidates, err := ParseAmbientCandidates(raw)
	if err != nil && !errors.Is(err, ErrNoAmbientArray) {
		return nil, fmt.Errorf("distill l1: parse candidates: %w", err)
	}
	// A genuinely non-array ambient response is an expected degraded shape
	// (issue #237): extract nothing here; the rows still get flagged below
	// (the pass succeeded) so no queue retry ever re-runs the same prompt.
	if err != nil {
		w.logger.Debug("distill l1 row compress: no JSON array in ambient response; skipping",
			"session_id", p.SessionID)
		candidates = nil
	}
	stored, merged, err := w.storeCandidates(ctx, candidates)
	if err != nil {
		return nil, err
	}

	// Flag the source rows ONLY after a full successful pass (the
	// marker-advances-on-success contract, row form). Partial progress
	// from an error mid-loop is safe: flagging is idempotent and a
	// re-run of already-flagged rows suppresses (no duplicate claims).
	for _, r := range pending {
		if r.meta == nil {
			r.meta = map[string]any{}
		}
		meta := make(map[string]any, len(r.meta)+1)
		for k, v := range r.meta {
			meta[k] = v
		}
		meta[RowCompressedKey] = true
		meta[RowCompressedAtKey] = w.now().UTC().Format(time.RFC3339)
		// In-place metadata stamp (the DemoteClaim/MarkResolved
		// precedent): ID-stable, no new version row, no delete.
		if err := w.manager.stampMetadataInPlace(ctx, &Memory{ID: r.id, Metadata: meta}); err != nil {
			return nil, fmt.Errorf("distill l1: flag row %s: %w", r.id, err)
		}
	}
	return map[string]any{
		"status":          "ok",
		"session_id":      p.SessionID,
		"rows_total":      len(p.MemoryIDs),
		"rows_distilled":  len(pending),
		"rows_compressed": flagged + len(pending),
		"rows_missing":    missing,
		"claims_stored":   stored,
		"conflict_merged": merged,
	}, nil
}

// RowCompressedAtKey records the RFC3339 instant a row was compressed
// (observability; the suppression check reads only RowCompressedKey).
const RowCompressedAtKey = "l1_compressed_at"

// MetaStringFlag reads a boolean metadata flag in every shape a
// JSON-round-tripped SQLite map can carry (bool, "true", float64 1),
// mirroring demotedFromMeta's shape tolerance. Exported for cross-package
// flag readers (tierpolicy's L15 compressed-row selector); metaStringFlag
// remains the in-package alias.
func MetaStringFlag(meta map[string]any, key string) bool {
	return metaStringFlag(meta, key)
}

func metaStringFlag(meta map[string]any, key string) bool {
	if meta == nil {
		return false
	}
	switch v := meta[key].(type) {
	case bool:
		return v
	case string:
		return v == "true"
	case float64:
		return v != 0
	}
	return false
}

// storeCandidates stores the extraction candidates, applying the conflict
// consumer rule when conflict wiring is enabled (tree 02 leaf L2). It returns
// (stored, merged, err): stored counts claims written (store/merge/supersede
// decisions), merged counts merge decisions specifically.
//
// Fail-open contract (SHARED-CONVENTIONS §2.3): detection runs through
// detectConflicts, which degrades to all-store on any error — extraction
// never fails because of conflict detection. Store errors after a decision
// still fail the job (the queue retry re-runs the window; claims are
// content-deduped downstream).
func (w *DistillWorker) storeCandidates(ctx context.Context, candidates []AmbientCandidate) (int, int, error) {
	// Build the conflict candidate list once; nil wiring/disabled skips.
	var ccands []conflictCandidate
	if w.conflict != nil && w.conflict.Enabled && len(candidates) > 0 {
		ccands = make([]conflictCandidate, len(candidates))
		for i, c := range candidates {
			ccands[i] = conflictCandidate{
				Idx: i,
				Cand: conflict.Candidate{
					ID:      fmt.Sprintf("cand-%d", i),
					Content: c.Text,
					Metadata: map[string]string{
						"type":       c.Type,
						"confidence": fmt.Sprintf("%.2f", c.Confidence),
					},
				},
			}
		}
	}

	var decisions []conflict.Decision
	if len(ccands) > 0 {
		var recall conflict.RecallStore
		if w.manager != nil {
			recall = w.manager.NewRecallStore()
		}
		decisions = detectConflicts(ctx, w.conflict, recall, ccands)
	}

	stored := 0
	merged := 0
	for i, c := range candidates {
		claim := Claim{
			Text:       c.Text,
			Premises:   c.Premises,
			Source:     c.Source,
			Confidence: c.Confidence,
			Status:     ClaimStatusAuto,
		}
		if decisions != nil {
			id, err := w.applyConflictDecision(ctx, ccands[i], decisions[i], claim)
			if err != nil {
				return stored, merged, err
			}
			if id != "" {
				stored++
				if decisions[i].Action == conflict.ActionMerge {
					merged++
				}
			}
			continue
		}
		// Conflict detection disabled: plain store (pre-detector behavior).
		if _, err := w.manager.StoreClaim(ctx, claim); err != nil {
			return stored, merged, fmt.Errorf("distill l1: store claim: %w", err)
		}
		stored++
	}
	return stored, merged, nil
}

// l0ProgressMarker returns the newest l0_progress position for the session
// ("" when none). Keyed lookup on the metadata pair — never a bounded
// newest-N category scan, which silently lost suppression for any session
// whose newest marker fell outside the window (bughunt 2026-10-14).
func (w *DistillWorker) l0ProgressMarker(ctx context.Context, sessionID string) (string, error) {
	epi := w.manager.Episodic()
	if epi == nil {
		return "", errors.New("distill: episodic store unavailable for l0 marker")
	}
	res, ok, err := epi.GetNewestByCategoryAndMetadata(ctx, markerCategory, "session_id", sessionID)
	if err != nil {
		return "", fmt.Errorf("distill: read l0 marker: %w", err)
	}
	if !ok {
		return "", nil
	}
	return asString(res.Memory.Metadata["l0_progress"]), nil
}

// advanceMarker appends a new marker row for the session. Append-only: never
// mutates prior markers.
func (w *DistillWorker) advanceMarker(ctx context.Context, sessionID, lastID string) error {
	_, err := w.manager.Store(ctx, Memory{
		Type:     MemoryTypeEpisodic,
		Category: markerCategory,
		Content:  fmt.Sprintf("l0 distill progress marker for session %s", sessionID),
		Metadata: map[string]any{
			"session_id":  sessionID,
			"l0_progress": lastID,
			"advanced_at": time.Now().UTC().Format(time.RFC3339),
		},
	})
	if err != nil {
		return fmt.Errorf("distill: advance l0 marker: %w", err)
	}
	return nil
}

// chainL2 enqueues one follow-up L2 job for the session (best-effort: an L1
// success must not be retried — the marker already advanced — so a chain
// failure is logged, not returned).
func (w *DistillWorker) chainL2(ctx context.Context, sessionID string) {
	if w.enqueuer == nil {
		return
	}
	// Stamp the LOCAL frame, not UTC: the payload's calendar date selects the
	// L0 day file, and the recorder names those files by local date (see the
	// L0/L2 calendar convention above). RFC3339 keeps the offset, so
	// time.Parse + LocalDayKey in handleL2Scene yield the same local day the
	// recorder wrote — a UTC stamp resolved to tomorrow's file for every
	// evening session west of UTC (audit H4).
	payload := L2ScenePayload{
		SessionID: sessionID,
		SinceTS:   w.now().Format(time.RFC3339),
	}
	if _, err := EnqueueL2(ctx, w.enqueuer, payload); err != nil {
		w.logger.Warn("distill: chain l2 enqueue failed", "session_id", sessionID, "error", err)
	}
}

// sceneSegment is one LLM-proposed scene.
type sceneSegment struct {
	SceneName  string   `json:"scene_name"`
	MessageIDs []string `json:"message_ids"`
}

// sceneFile is the on-disk L2 scene document.
type sceneFile struct {
	SessionID        string   `json:"session_id"`
	Date             string   `json:"date"`
	SceneName        string   `json:"scene_name"`
	Summary          string   `json:"summary"`
	SourceMessageIDs []string `json:"source_message_ids"`
	SegmentMethod    string   `json:"segment_method"` // "llm" | "fallback"
}

// handleL2Scene segments the session-day's L0 lines into scene files under
// <dataDir>/l2/. ONE memory-model call proposes [{scene_name, message_ids}];
// a malformed (or fully-invalid) segmentation falls back to ONE whole-session
// scene file with segment_method "fallback" — an L2 job never dead-letters on
// a malformed segmentation response. LLM transport errors still return an
// error (queue retry owns them).
func (w *DistillWorker) handleL2Scene(ctx context.Context, payload []byte) (any, error) {
	var p L2ScenePayload
	if err := json.Unmarshal(payload, &p); err != nil {
		return nil, fmt.Errorf("distill: parse l2 payload: %w", err)
	}
	if p.SessionID == "" {
		return nil, errors.New("distill: l2 payload missing session_id")
	}
	// Call attribution (session-fidelity C-D1): the L2 scene segmentation
	// LLM call carries the payload session's canonical id.
	ctx = withMemoryCallScope(ctx, Memory{SessionID: p.SessionID})
	ts, err := time.Parse(time.RFC3339, p.SinceTS)
	if err != nil {
		return nil, fmt.Errorf("distill: l2 payload since_ts: %w", err)
	}
	// The payload carries an offset-bearing RFC3339 stamp, so the day it
	// resolves to is the same LOCAL day the recorder named the file with
	// (L0/L2 calendar convention above).
	date := LocalDayKey(ts)

	recs, err := readL0Records(w.l0DayPath(date), p.SessionID, "")
	if err != nil {
		return nil, err
	}
	if len(recs) == 0 {
		// Not an error (a session may genuinely have no lines that day), but
		// it must not be silent: a day-frame mismatch here is exactly how H4
		// lost whole evenings with a "scenes:0" ok.
		w.logger.Warn("distill: l2 scene pass found no l0 records for session-day",
			"session_id", p.SessionID, "date", date, "path", w.l0DayPath(date))
		return map[string]any{"status": "ok", "session_id": p.SessionID, "scenes": 0}, nil
	}

	var (
		segments      []sceneSegment
		segmentMethod string
	)
	if w.llm == nil {
		// Models-less host (memory-defaults leaf 02 T4): same posture as
		// the L1 skip — Warn once, degrade to the fallback whole-session
		// scene (which needs no LLM), never error-loop the queue.
		w.warnNoModelOnce("l2")
		segments = []sceneSegment{{SceneName: "session", MessageIDs: recordIDs(recs)}}
		segmentMethod = "fallback"
	} else {
		var segErr error
		segments, segErr = w.segmentScenes(ctx, recs)
		segmentMethod = "llm"
		if segErr != nil || len(segments) == 0 {
			if segErr != nil {
				w.logger.Warn("distill: scene segmentation unusable, falling back to whole-session scene",
					"session_id", p.SessionID, "error", segErr)
			}
			segments = []sceneSegment{{SceneName: "session", MessageIDs: recordIDs(recs)}}
			segmentMethod = "fallback"
		}
	}

	written := 0
	for _, seg := range segments {
		sf := sceneFile{
			SessionID:        p.SessionID,
			Date:             date,
			SceneName:        seg.SceneName,
			Summary:          deriveSceneSummary(recs, seg.MessageIDs),
			SourceMessageIDs: seg.MessageIDs,
			SegmentMethod:    segmentMethod,
		}
		path := filepath.Join(w.l2Dir(), fmt.Sprintf("%s-%s-%s.json", sceneSlug(p.SessionID), date, sceneSlug(seg.SceneName)))
		if err := writeSceneFile(path, sf); err != nil {
			return nil, err
		}
		written++
	}
	return map[string]any{
		"status":     "ok",
		"session_id": p.SessionID,
		"scenes":     written,
		"method":     segmentMethod,
	}, nil
}

// segmentScenes runs ONE memory-model call returning [{scene_name,
// message_ids}], drops unknown/duplicate message IDs and empty segments, and
// returns the validated segments. Any parse or validation failure is an
// error (the caller falls back).
func (w *DistillWorker) segmentScenes(ctx context.Context, recs []l0Record) ([]sceneSegment, error) {
	if w.llm == nil {
		return nil, errors.New("distill: l2 worker has no llm configured")
	}
	prompt := fmt.Sprintf(sceneSegmentationPromptTemplate, strings.Join(formatL0WithIDs(recs), "\n"))
	raw, err := w.llm.DistillComplete(ctx, prompt)
	if err != nil {
		return nil, fmt.Errorf("distill l2: llm segmentation: %w", err)
	}
	var segments []sceneSegment
	trimmed := stripCodeFences(strings.TrimSpace(string(raw)))
	if json.Valid([]byte(trimmed)) {
		if err := json.Unmarshal([]byte(trimmed), &segments); err != nil {
			return nil, fmt.Errorf("distill l2: unmarshal segmentation: %w", err)
		}
	} else if block := extractJSONArray(trimmed); block != "" {
		if err := json.Unmarshal([]byte(block), &segments); err != nil {
			return nil, fmt.Errorf("distill l2: unmarshal segmentation: %w", err)
		}
	} else {
		return nil, errors.New("distill l2: no JSON array in segmentation response")
	}

	known := make(map[string]bool, len(recs))
	for _, r := range recs {
		known[r.ID] = true
	}
	used := make(map[string]bool)
	valid := make([]sceneSegment, 0, len(segments))
	for _, seg := range segments {
		name := strings.TrimSpace(seg.SceneName)
		if name == "" {
			continue
		}
		ids := make([]string, 0, len(seg.MessageIDs))
		for _, id := range seg.MessageIDs {
			if known[id] && !used[id] {
				ids = append(ids, id)
				used[id] = true
			}
		}
		if len(ids) == 0 {
			continue
		}
		valid = append(valid, sceneSegment{SceneName: name, MessageIDs: ids})
	}
	return valid, nil
}

// --- L0/L2 calendar convention -------------------------------------------
//
// L0 day files are named by the LOCAL calendar date of the recorder's clock
// (internal/memory/l0/recorder.go NewRecorder; loc defaults to time.Local),
// and the L2 scene pass resolves the same day file from its payload
// timestamp. Every derivation of an L0/L2 day from a timestamp in this
// package or its l0 subpackage MUST use this frame. A UTC-stamped day — the
// pre-fix chainL2 behaviour — resolves to TOMORROW for every local time west
// of UTC between (24-offset) and midnight, so an evening L2 pass reads a day
// file that does not exist yet, finds no records, and silently reports
// {"status":"ok","scenes":0} with no error and no log (audit H4).

// LocalDayKey returns the LOCAL calendar day (YYYY-MM-DD) of t. It names L0
// day files, L2 scene files, and the L2 payload's date selection.
func LocalDayKey(t time.Time) string { return t.Format("2006-01-02") }

// LocalDayStart returns midnight of t's LOCAL calendar day, stamped in UTC so
// day keys compare as plain dates (retention cutoff arithmetic in the l0
// package).
func LocalDayStart(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
}

func (w *DistillWorker) l0Dir() string { return filepath.Join(w.dataDir, "l0") }
func (w *DistillWorker) l2Dir() string { return filepath.Join(w.dataDir, "l2") }
func (w *DistillWorker) l0DayPath(date string) string {
	return filepath.Join(w.l0Dir(), date+".jsonl")
}

// writeSceneFile writes one L2 scene document (mkdir -p, overwrite-safe so a
// retried L2 job replaces its own output).
func writeSceneFile(path string, sf sceneFile) error {
	line, err := json.Marshal(sf)
	if err != nil {
		return fmt.Errorf("distill: marshal scene file: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("distill: create l2 dir: %w", err)
	}
	if err := os.WriteFile(path, line, 0o644); err != nil {
		return fmt.Errorf("distill: write scene file %s: %w", path, err)
	}
	return nil
}

// sceneSegmentationPromptTemplate is the L2 scene-segmentation prompt
// (resolved Q2b: LLM scene segmentation, TAM SceneSegment shape).
const sceneSegmentationPromptTemplate = `You are a conversation segmenter. Split the following conversation into
coherent scenes (a scene is one topic or activity block).

Rules:
- Every message id MUST appear in exactly one segment.
- Do not invent ids; use only the ids shown.
- Give each scene a short lowercase name (1-4 words).

Return ONLY a JSON array:
[{"scene_name": "<short name>", "message_ids": ["<id>", ...]}, ...]

Conversation (one message per line, format: <id> | <role>: <content>):
%s`

// formatL0Conversation renders records for the extraction prompt.
func formatL0Conversation(recs []l0Record) []string {
	out := make([]string, 0, len(recs))
	for _, r := range recs {
		out = append(out, r.Role+": "+r.Content)
	}
	return out
}

// formatL0WithIDs renders records with their ids for the segmentation prompt.
func formatL0WithIDs(recs []l0Record) []string {
	out := make([]string, 0, len(recs))
	for _, r := range recs {
		out = append(out, r.ID+" | "+r.Role+": "+r.Content)
	}
	return out
}

func recordIDs(recs []l0Record) []string {
	out := make([]string, 0, len(recs))
	for _, r := range recs {
		out = append(out, r.ID)
	}
	return out
}

// deriveSceneSummary builds a short extracted-context summary (no extra LLM
// call): the first sentences of the segment's content, capped at 280 runes.
func deriveSceneSummary(recs []l0Record, ids []string) string {
	byID := make(map[string]string, len(recs))
	for _, r := range recs {
		byID[r.ID] = r.Content
	}
	var parts []string
	for _, id := range ids {
		if c, ok := byID[id]; ok && strings.TrimSpace(c) != "" {
			parts = append(parts, strings.TrimSpace(c))
		}
	}
	text := strings.Join(parts, " ")
	sentences := strings.Split(text, ". ")
	summary := strings.TrimSpace(strings.Join(sentences[:min(3, len(sentences))], ". "))
	if runes := []rune(summary); len(runes) > 280 {
		summary = string(runes[:277]) + "..."
	}
	return summary
}

// sceneSlug reduces a scene name (or session id) to a filesystem-safe ASCII
// slug: letters/digits kept, every other rune run collapses to one dash,
// capped at 48 runes. Empty input yields "scene".
func sceneSlug(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	var b strings.Builder
	lastDash := false
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			lastDash = false
			continue
		}
		if !lastDash && b.Len() > 0 {
			b.WriteRune('-')
			lastDash = true
		}
	}
	out := []rune(strings.Trim(b.String(), "-"))
	if len(out) > 48 {
		out = out[:48]
	}
	if len(out) == 0 {
		return "scene"
	}
	return string(out)
}

// l0Record mirrors the frozen §2.1 L0 line schema (see file comment: the l0
// package imports this one, so the shape is restated here).
type l0Record struct {
	ID        string         `json:"id"`
	TS        string         `json:"ts"`
	SessionID string         `json:"session_id"`
	Role      string         `json:"role"`
	Content   string         `json:"content"`
	Meta      map[string]any `json:"meta"`
}

// readL0Records streams one JSONL file, skips blank/torn lines, keeps only
// the given session (when non-empty), and returns records strictly after
// sinceID (empty sinceID reads from the start). A missing file is an empty
// slice, mirroring l0 reader semantics.
//
// Day-boundary fallback (tree 01 L3): a sinceID that does not appear in
// THIS day's file (the marker lives in a previous day's file) reads from
// the start instead of returning nothing — otherwise the first turn of
// every new day would silently distill zero lines and the marker would
// strand in yesterday's file forever. IDs are unique (pkg/id), so the
// fallback cannot re-read an already-distilled window within the day.
func readL0Records(path, sessionID, sinceID string) ([]l0Record, error) {
	f, err := os.Open(path) // #nosec G304 -- path is caller-supplied data-dir path
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("distill: open %s: %w", path, err)
	}
	defer func() { _ = f.Close() }()

	var out []l0Record
	seen := sinceID == ""
	sinceFound := sinceID == ""
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 8*1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var rec l0Record
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			continue // torn/corrupt line: skip, keep scanning
		}
		if !seen {
			if rec.ID == sinceID {
				seen = true
				sinceFound = true
			}
			continue
		}
		if sessionID != "" && rec.SessionID != sessionID {
			continue
		}
		out = append(out, rec)
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("distill: scan %s: %w", path, err)
	}
	if !sinceFound {
		// sinceID lives in another day's file (or was lost): restart the
		// window at the beginning of this file.
		return readL0RecordsFromStart(path, sessionID)
	}
	return out, nil
}

// readL0RecordsFromStart is readL0Records with an empty sinceID (used only
// by the day-boundary fallback above).
func readL0RecordsFromStart(path, sessionID string) ([]l0Record, error) {
	return readL0Records(path, sessionID, "")
}

// markerPosCoversFileEnd reports whether the session's l0_progress marker
// sits on the session's LAST record in the payload's day file — i.e. the
// requested window (anything after sinceID) contains no undistilled lines
// and the job is a duplicate no-op. Cheap single scan of an already-open
// file shape; used only for the suppression check (the window read itself
// happens after).
func markerPosCoversFileEnd(l0Path, sessionID, marker string) bool {
	recs, err := readL0RecordsFromStart(l0Path, sessionID)
	if err != nil || len(recs) == 0 {
		return false
	}
	return recs[len(recs)-1].ID == marker
}

// toTurnRecords converts L0 records into memory-level TurnRecords for the
// atomic compactor (HALO Phase 6). L0 roles map directly: "user" stays a
// user turn, "assistant" becomes a final turn, and meta-carried roles
// (tool/thinking/observation, as written by richer capture paths) pass
// through. Index mirrors slice position so compacted ordering is stable.
func toTurnRecords(recs []l0Record) []TurnRecord {
	out := make([]TurnRecord, 0, len(recs))
	for i, r := range recs {
		typ := r.Role
		switch typ {
		case "user", "tool", "thinking", "observation", "final", "summary":
			// known types pass through
		case "assistant":
			typ = "final"
		default:
			typ = "observation"
		}
		out = append(out, TurnRecord{
			Index:   i,
			Type:    typ,
			Content: r.Role + ": " + r.Content,
			Tokens:  len(r.Content),
		})
	}
	return out
}

// formatCompactedTurns renders a compacted turn list in the same
// "role: content" shape the raw L0 window uses, so the extraction prompt's
// format contract is unchanged — only the number of lines differs.
func formatCompactedTurns(turns []TurnRecord) []string {
	out := make([]string, 0, len(turns))
	for _, t := range turns {
		out = append(out, t.Content)
	}
	return out
}
