// Package builtin provides built-in tool implementations for meept.
package builtin

import (
	"context"
	"time"

	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/internal/scheduler"
	"github.com/bhodgens/meept/internal/tools"
)

// ScheduleHistoryTool pages a job's persisted delivery receipts newest-
// first (dsh parity history read, leaf 02-manage-surface/02). STRICTLY
// read-only: it touches Scheduler.Store() only — never executes,
// activates, mints, or wakes a Session (dsh doctrine: reads never
// activate a Session). The Store (not GetJob) is the source of truth:
// GetJob returns a live JobInfo without delivery history and misses
// persisted-but-unloaded (paused) rows.
//
// Record order is pinned by receipts.go: DeliveryHistory.Records is stored
// CHRONOLOGICAL ASCENDING (Append at the tail, prune evicts from the
// head). Newest-first paging therefore walks the slice FROM THE TAIL
// backwards — the struct comment's "most-recent-first-kept" describes the
// retention policy, not the slice order.
type ScheduleHistoryTool struct {
	tools.ToolDefaults
	sched *scheduler.Scheduler
}

// NewScheduleHistoryTool creates a new schedule history tool.
func NewScheduleHistoryTool(sched *scheduler.Scheduler) *ScheduleHistoryTool {
	return &ScheduleHistoryTool{sched: sched}
}

func (t *ScheduleHistoryTool) Name() string { return "schedule_history" }

func (t *ScheduleHistoryTool) Category() string { return "scheduling" }

func (t *ScheduleHistoryTool) Description() string {
	return "Read a scheduled job's delivery history (newest first). Read-only: never triggers or activates anything. Pages via the optional before cursor (a message_id from the previous page); limit defaults to 20, max 100."
}

func (t *ScheduleHistoryTool) Parameters() llm.FunctionParameters {
	return llm.FunctionParameters{
		Type: schemaTypeObject,
		Properties: map[string]llm.ParameterProperty{
			schemaPropJobID: {
				Type:        schemaTypeString,
				Description: "The job ID whose delivery history to read.",
			},
			"limit": {
				Type:        schemaTypeNumber,
				Description: "Maximum deliveries to return (default 20, max 100; clamped silently).",
			},
			"before": {
				Type:        schemaTypeString,
				Description: "Exclusive cursor: a message_id from the previous page; this page starts at the record older than it. Unknown ids page from the newest.",
			},
		},
		Required: []string{schemaPropJobID},
	}
}

// ScheduleDeliveryInfo is one delivery receipt on the tool wire. The key
// names mirror the landed HTTP history route's ScheduleDeliveryReceipt
// tags (internal/services JobHistoryResponse) so GUI/CLI/tool agree, with
// times as RFC3339 strings — a zero time emits "" (the receipt's omitzero
// posture mapped onto the flat DTO).
type ScheduleDeliveryInfo struct {
	ScheduledAt     string `json:"scheduled_at"`
	OccurrenceAt    string `json:"occurrence_at"`
	DeliveredAt     string `json:"delivered_at"`
	MessageID       string `json:"message_id"`
	TargetSessionID string `json:"target_session_id"`
	Status          string `json:"status"`
	RecoveryNote    string `json:"recovery_note"`
	Prompt          string `json:"prompt"`
}

// ScheduleHistoryResult is the {success, job_id, deliveries, next_before,
// earlier_records_unavailable, error} envelope (parent contract C5 shape,
// mirroring the HTTP route's JobHistoryResponse fields).
type ScheduleHistoryResult struct {
	Success    bool                   `json:"success"`
	JobID      string                 `json:"job_id"`
	Deliveries []ScheduleDeliveryInfo `json:"deliveries"`
	// NextBefore is the cursor for the next (older) page: the message_id
	// of the oldest delivery in this page. Empty when nothing older
	// remains on this side of the cursor.
	NextBefore string `json:"next_before"`
	// EarlierRecordsUnavailable mirrors DeliveryHistory.EarlierRecordsPruned:
	// older receipts were dropped by the store's retention bound.
	EarlierRecordsUnavailable bool   `json:"earlier_records_unavailable"`
	Error                     string `json:"error,omitempty"`
}

// history page bounds — same defaults as the HTTP route (C5 amendment:
// default 20, max 100, below the store-side MaxDeliveryHistoryRecords).
const (
	scheduleHistoryDefaultLimit = 20
	scheduleHistoryMaxLimit     = 100
)

func (t *ScheduleHistoryTool) Execute(ctx context.Context, args map[string]any) (any, error) {
	if t.sched == nil {
		return ScheduleHistoryResult{
			Success: false,
			Error:   errSchedulerNotAvailable,
		}, nil
	}

	jobID, _ := args[schemaPropJobID].(string)
	if jobID == "" {
		return ScheduleHistoryResult{
			Success: false,
			Error:   errJobIDRequired,
		}, nil
	}

	// limit: default 20, clamped silently to [1,100] (float64 JSON
	// numbers; non-numeric/absent = default).
	limit := scheduleHistoryDefaultLimit
	if v, ok := args["limit"].(float64); ok {
		limit = int(v)
	}
	if limit <= 0 {
		limit = scheduleHistoryDefaultLimit
	}
	if limit > scheduleHistoryMaxLimit {
		limit = scheduleHistoryMaxLimit
	}
	before, _ := args["before"].(string)

	store := t.sched.Store()
	if store == nil {
		return ScheduleHistoryResult{
			Success: false,
			JobID:   jobID,
			Error:   errSchedulerNotAvailable,
		}, nil
	}
	cfg, ok := store.Get(jobID)
	if !ok {
		// Visible not-found; NO activation attempt (read-only posture).
		return ScheduleHistoryResult{
			Success: false,
			JobID:   jobID,
			Error:   "job not found: " + jobID,
		}, nil
	}

	out := ScheduleHistoryResult{
		Success:    true,
		JobID:      jobID,
		Deliveries: []ScheduleDeliveryInfo{},
	}
	h := cfg.DeliveryHistory
	if h == nil {
		return out, nil
	}
	out.EarlierRecordsUnavailable = h.EarlierRecordsPruned

	// Walk from the TAIL (newest-first). `before` is exclusive: the page
	// starts strictly older-side of the newest record carrying that
	// MessageID. An unknown cursor pages from the tail without error
	// (documented leaf choice: a stale cursor must not brick the read).
	start := len(h.Records) - 1
	if before != "" {
		for i := len(h.Records) - 1; i >= 0; i-- {
			if h.Records[i].MessageID == before {
				start = i - 1
				break
			}
		}
	}

	for i := start; i >= 0 && len(out.Deliveries) < limit; i-- {
		rec := h.Records[i]
		out.Deliveries = append(out.Deliveries, ScheduleDeliveryInfo{
			ScheduledAt:     formatHistoryTime(rec.ScheduledAt),
			OccurrenceAt:    formatHistoryTime(rec.OccurrenceAt),
			DeliveredAt:     formatHistoryTime(rec.DeliveredAt),
			MessageID:       rec.MessageID,
			TargetSessionID: rec.TargetSessionID,
			Status:          string(rec.Status),
			RecoveryNote:    rec.RecoveryNote,
			Prompt:          rec.Prompt,
		})
	}
	if len(out.Deliveries) > 0 && start-len(out.Deliveries) >= 0 {
		out.NextBefore = out.Deliveries[len(out.Deliveries)-1].MessageID
	}
	return out, nil
}

// formatHistoryTime renders an RFC3339 UTC stamp; a zero time emits ""
// (the DTO's flat-string posture for receipt omitzero fields).
func formatHistoryTime(ts time.Time) string {
	if ts.IsZero() {
		return ""
	}
	return ts.UTC().Format(time.RFC3339)
}

// TerminateHint implements tools.TerminatingTool: history is read-only
// data that needs no LLM follow-up.
func (t *ScheduleHistoryTool) TerminateHint(args map[string]any) bool { return true }

// IsReadOnly reports that history retrieval is always read-only.
func (t *ScheduleHistoryTool) IsReadOnly(map[string]any) bool { return true }

// IsConcurrencySafe reports that history retrieval is safe for concurrent
// execution (store read only).
func (t *ScheduleHistoryTool) IsConcurrencySafe(map[string]any) bool { return true }

// Ensure tools implements the Tool interface
var (
	_ tools.Tool            = (*ScheduleHistoryTool)(nil)
	_ tools.TerminatingTool = (*ScheduleHistoryTool)(nil)
)
