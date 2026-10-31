package agent

import (
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/bhodgens/meept/internal/memory"
)

// rejectedCandidateRecord is one line of the rejected-candidate JSONL: an
// ambient candidate the confidence/category gate dropped. This is the
// calibration population — the model's own "I'm unsure" signal paired with
// the exact text it was unsure about. Raw conversation text: gitignored path
// only, never enters the repo.
type rejectedCandidateRecord struct {
	TS         string  `json:"ts"`
	Intent     string  `json:"intent"`
	Text       string  `json:"text"`
	Type       string  `json:"type"`
	Category   string  `json:"category,omitempty"`
	Confidence float64 `json:"confidence"`
	Reason     string  `json:"reason"` // "confidence" | "category" | "max_per_turn"
	Threshold  float64 `json:"threshold"`
}

// RejectedCandidateLogger appends filtered-out ambient candidates to a JSONL
// file under the memory data dir. Nil-safe: a nil logger (or an empty path)
// disables logging entirely. Writes are serialized; each line is flushed on
// write so a daemon crash loses at most the in-flight record.
type RejectedCandidateLogger struct {
	mu   sync.Mutex
	path string
	log  *slog.Logger
}


// LogRejected appends the given filtered-out candidates. Best-effort: an
// unwritable path logs a warning once per writer and stops attempting (a
// broken calibration log must never break extraction).
func (r *RejectedCandidateLogger) LogRejected(intent string, threshold float64, rejected []rejectedCandidateRecord) {
	if r == nil || len(rejected) == 0 {
		return
	}
	// Collect the path under the lock, then write outside it: the mutex
	// protects the disable-once state, and a dedicated write mutex serializes
	// concurrent appends so I/O never holds the state lock (mutexio rule).
	r.mu.Lock()
	path := r.path
	r.mu.Unlock()
	if path == "" {
		return
	}
	if err := r.appendAll(path, intent, threshold, rejected); err != nil {
		r.mu.Lock()
		r.path = ""
		r.mu.Unlock()
		r.log.Warn("rejected-candidates logging disabled", "error", err)
	}
}

func (r *RejectedCandidateLogger) appendAll(path, intent string, threshold float64, rejected []rejectedCandidateRecord) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	// Size-cap rotation: keep the newest data plus one prior generation so
	// the calibration log cannot grow unbounded (crash-safe rename, see
	// memory.RotateIfNeeded).
	if err := memory.RotateIfNeeded(path, memory.MaxCalibrationLogBytes); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	enc := json.NewEncoder(f)
	for _, rec := range rejected {
		rec.TS = time.Now().UTC().Format(time.RFC3339)
		rec.Intent = intent
		rec.Threshold = threshold
		if err := enc.Encode(rec); err != nil {
			_ = f.Close()
			return err
		}
	}
	return f.Close()
}

// splitFiltered separates gate-passing candidates from the rejected remainder,
// mirroring filterAmbientCandidates' gates. It returns the same passing slice
// the filter would, plus a rejection reason per dropped candidate so the
// calibration log records WHY each one was dropped.
// splitFiltered applies the three-band confidence disposal (corrected
// calibration design): below rejectBelow is hard-dropped (reason "reject_band"
// — overwhelmingly decoy activations); everything else is stored as status=auto
// for librarian review, regardless of the legacy ConfidenceThreshold (the
// threshold no longer drops — the calibration data showed the middle band is
// 33% correct, so hard-dropping it loses real memory). Category excludes and
// max_per_turn still gate.
func splitFiltered(in []memory.AmbientCandidate, threshold, rejectBelow float64, excludedCat map[string]struct{}, max int) (passed []memory.AmbientCandidate, rejected []rejectedCandidateRecord) {
	for _, c := range in {
		switch {
		case c.Confidence < rejectBelow:
			rejected = append(rejected, rejectRec(c, "reject_band"))
		case catExcluded(c.Category, excludedCat):
			rejected = append(rejected, rejectRec(c, "category"))
		case len(passed) >= max:
			rejected = append(rejected, rejectRec(c, "max_per_turn"))
		default:
			passed = append(passed, c)
		}
	}
	return passed, rejected
}

func rejectRec(c memory.AmbientCandidate, reason string) rejectedCandidateRecord {
	return rejectedCandidateRecord{
		Text:       c.Text,
		Type:       c.Type,
		Category:   c.Category,
		Confidence: c.Confidence,
		Reason:     reason,
	}
}

func catExcluded(cat string, excluded map[string]struct{}) bool {
	_, ok := excluded[cat]
	return ok
}

// NewRejectedCandidateLogger creates a logger writing to <dataDir>/rejected_candidates.jsonl.
// The directory is created on first write, not at construction, so a
// read-only environment stays construction-safe.
func NewRejectedCandidateLogger(dataDir string, log *slog.Logger) *RejectedCandidateLogger {
	if dataDir == "" {
		return nil
	}
	if log == nil {
		log = slog.Default()
	}
	return &RejectedCandidateLogger{
		path: filepath.Join(dataDir, "rejected_candidates.jsonl"),
		log:  log.With("component", "rejected-candidates"),
	}
}
