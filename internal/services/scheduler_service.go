package services

import (
	"context"
	"fmt"
	"time"

	"github.com/bhodgens/meept/internal/scheduler"
)

// SchedulerService handles scheduler operations.
type SchedulerService struct {
	scheduler *scheduler.Scheduler
}

// NewSchedulerService creates a scheduler service.
func NewSchedulerService(s *scheduler.Scheduler) *SchedulerService {
	return &SchedulerService{scheduler: s}
}

// ListJobsResponse contains job information for API responses.
//
// The C1/C4 fields (target, last_run_session_id, floor_ends_at,
// floor_seconds), the timing spec, and the whole stored JobConfig ride
// through as additive keys (C5 amendment 2026-12-24): the Config
// pass-through means fields JobConfig gains later (updated_at,
// permission) serialize without touching the HTTP surface at all —
// JobConfig.MarshalJSON flattens every declared field.
type ListJobsResponse struct {
	ID        string     `json:"id"`
	Name      string     `json:"name"`
	Schedule  string     `json:"schedule"`
	Enabled   bool       `json:"enabled"`
	LastRun   *time.Time `json:"last_run,omitempty"`
	NextRun   *time.Time `json:"next_run,omitempty"`
	LastError string     `json:"last_error,omitempty"`
	RunCount  int64      `json:"run_count"`
	IsRunning bool       `json:"is_running"`

	// Additive C5 fields (omitempty: legacy consumers see byte-identical
	// JSON whenever the new JobConfig fields are unset, D2).
	Type             string                    `json:"type,omitempty"` // restored (the old mapping dropped it)
	Timing           *scheduler.TimingSpec     `json:"timing,omitempty"`
	OneShotFailed    bool                      `json:"one_shot_failed,omitempty"`
	Target           *scheduler.ScheduleTarget `json:"target,omitempty"`
	LastRunSessionID string                    `json:"last_run_session_id,omitempty"`
	FloorEndsAt      *time.Time                `json:"floor_ends_at,omitempty"`
	FloorSeconds     int                       `json:"floor_seconds,omitempty"`
	Config           *scheduler.JobConfig      `json:"config,omitempty"`
}

// ListJobs returns all scheduled jobs. Runtime state (next_run,
// is_running) comes from the engine; the C1/C4/C5 config fields ride in
// from the merged store row (C5: list JSON gains type/timing/target/
// last_run_session_id/floor fields + full config pass-through, additive
// only — the original nine keys are still mapped from the same
// scheduler.JobInfo fields as before).
func (s *SchedulerService) ListJobs(ctx context.Context) ([]ListJobsResponse, error) {
	if s.scheduler == nil {
		return nil, wrapError("scheduler", "ListJobs", ErrUnavailable)
	}

	jobs := s.scheduler.ListJobs()
	store := s.scheduler.Store()
	result := make([]ListJobsResponse, len(jobs))
	for i, job := range jobs {
		var cfg *scheduler.JobConfig
		if store != nil {
			if c, ok := store.Get(job.ID); ok {
				cfgCopy := c
				cfg = &cfgCopy
			}
		}
		result[i] = jobResponse(job, cfg)
	}
	return result, nil
}

// AddJobRequest contains job creation parameters.
type AddJobRequest struct {
	ID          string          `json:"id"`
	Name        string          `json:"name"`
	Schedule    string          `json:"schedule"`
	Type        string          `json:"type"` // "agent" or "shell"
	AgentConfig *AgentJobConfig `json:"agent_config,omitempty"`
	ShellConfig *ShellJobConfig `json:"shell_config,omitempty"`
	Enabled     bool            `json:"enabled,omitempty"`
}

// AgentJobConfig contains agent job configuration.
type AgentJobConfig struct {
	Prompt      string            `json:"prompt"`
	Context     map[string]string `json:"context,omitempty"`
	Model       string            `json:"model,omitempty"`
	MaxTokens   int               `json:"max_tokens,omitempty"`
	Temperature float64           `json:"temperature,omitempty"`
}

// ShellJobConfig contains shell job configuration.
type ShellJobConfig struct {
	Command     string            `json:"command"`
	Args        []string          `json:"args,omitempty"`
	WorkDir     string            `json:"work_dir,omitempty"`
	Env         map[string]string `json:"env,omitempty"`
	TimeoutSecs int               `json:"timeout_secs,omitempty"`
	CaptureOut  bool              `json:"capture_output"`
}

// AddJobResponse contains job creation response.
type AddJobResponse struct {
	ID        string     `json:"id"`
	Name      string     `json:"name"`
	Schedule  string     `json:"schedule"`
	Enabled   bool       `json:"enabled"`
	LastRun   *time.Time `json:"last_run,omitempty"`
	NextRun   *time.Time `json:"next_run,omitempty"`
	LastError string     `json:"last_error,omitempty"`
	RunCount  int64      `json:"run_count"`
	IsRunning bool       `json:"is_running"`
}

// AddJob adds a new scheduled job.
func (s *SchedulerService) AddJob(ctx context.Context, req AddJobRequest) (*AddJobResponse, error) {
	if req.Name == "" {
		return nil, wrapError("scheduler", "AddJob", ErrInvalidInput)
	}
	if req.Schedule == "" {
		return nil, wrapError("scheduler", "AddJob", ErrInvalidInput)
	}
	if req.Type == "" {
		return nil, wrapError("scheduler", "AddJob", ErrInvalidInput)
	}
	if s.scheduler == nil {
		return nil, wrapError("scheduler", "AddJob", ErrUnavailable)
	}

	// Create job config
	cfg := scheduler.JobConfig{
		ID:       req.ID,
		Name:     req.Name,
		Schedule: req.Schedule,
		Type:     scheduler.JobType(req.Type),
		Enabled:  req.Enabled,
	}

	// Set type-specific config
	switch scheduler.JobType(req.Type) {
	case scheduler.JobTypeAgent:
		if req.AgentConfig == nil {
			return nil, wrapError("scheduler", "AddJob", ErrInvalidInput)
		}
		cfg.AgentConfig = &scheduler.AgentJobConfig{
			Prompt:      req.AgentConfig.Prompt,
			Context:     req.AgentConfig.Context,
			Model:       req.AgentConfig.Model,
			MaxTokens:   req.AgentConfig.MaxTokens,
			Temperature: req.AgentConfig.Temperature,
		}
	case scheduler.JobTypeShell:
		if req.ShellConfig == nil {
			return nil, wrapError("scheduler", "AddJob", ErrInvalidInput)
		}
		cfg.ShellConfig = &scheduler.ShellJobConfig{
			Command:    req.ShellConfig.Command,
			Args:       req.ShellConfig.Args,
			WorkDir:    req.ShellConfig.WorkDir,
			Env:        req.ShellConfig.Env,
			Timeout:    time.Duration(req.ShellConfig.TimeoutSecs) * time.Second,
			CaptureOut: req.ShellConfig.CaptureOut,
		}
	default:
		return nil, wrapError("scheduler", "AddJob", ErrInvalidInput)
	}

	// Schedule the job
	jobID, err := s.scheduler.ScheduleConfig(cfg)
	if err != nil {
		return nil, wrapError("scheduler", "AddJob", err)
	}

	// Get job info
	jobInfo, ok := s.scheduler.GetJob(jobID)
	if !ok {
		return nil, wrapError("scheduler", "AddJob", ErrNotFound)
	}

	return &AddJobResponse{
		ID:        jobID,
		Name:      jobInfo.Name,
		Schedule:  jobInfo.Schedule,
		Enabled:   jobInfo.Enabled,
		LastRun:   jobInfo.LastRun,
		NextRun:   jobInfo.NextRun,
		LastError: jobInfo.LastError,
		RunCount:  jobInfo.RunCount,
		IsRunning: jobInfo.IsRunning,
	}, nil
}

// RemoveJobRequest contains remove parameters.
type RemoveJobRequest struct {
	ID string `json:"id"`
}

// RemoveJob removes a scheduled job.
func (s *SchedulerService) RemoveJob(ctx context.Context, req RemoveJobRequest) error {
	if req.ID == "" {
		return wrapError("scheduler", "RemoveJob", ErrInvalidInput)
	}
	if s.scheduler == nil {
		return wrapError("scheduler", "RemoveJob", ErrUnavailable)
	}

	return s.scheduler.Unschedule(req.ID)
}

// EnableJobRequest contains enable parameters.
type EnableJobRequest struct {
	ID      string `json:"id"`
	Enabled bool   `json:"enabled"`
}

// EnableJob enables or disables a scheduled job.
func (s *SchedulerService) EnableJob(ctx context.Context, req EnableJobRequest) error {
	if req.ID == "" {
		return wrapError("scheduler", "EnableJob", ErrInvalidInput)
	}
	if s.scheduler == nil {
		return wrapError("scheduler", "EnableJob", ErrUnavailable)
	}

	if req.Enabled {
		return s.scheduler.ResumeJob(req.ID)
	}
	return s.scheduler.PauseJob(req.ID)
}

// PauseJobRequest contains pause parameters.
type PauseJobRequest struct {
	ID string `json:"id"`
}

// PauseJob pauses a scheduled job.
func (s *SchedulerService) PauseJob(ctx context.Context, req PauseJobRequest) error {
	if req.ID == "" {
		return wrapError("scheduler", "PauseJob", ErrInvalidInput)
	}
	if s.scheduler == nil {
		return wrapError("scheduler", "PauseJob", ErrUnavailable)
	}

	return s.scheduler.PauseJob(req.ID)
}

// ResumeJobRequest contains resume parameters.
type ResumeJobRequest struct {
	ID string `json:"id"`
}

// ResumeJob resumes a paused job.
func (s *SchedulerService) ResumeJob(ctx context.Context, req ResumeJobRequest) error {
	if req.ID == "" {
		return wrapError("scheduler", "ResumeJob", ErrInvalidInput)
	}
	if s.scheduler == nil {
		return wrapError("scheduler", "ResumeJob", ErrUnavailable)
	}

	return s.scheduler.ResumeJob(req.ID)
}

// RunJobRequest contains run-now parameters.
type RunJobRequest struct {
	ID string `json:"id"`
}

// RunJob triggers immediate execution of a scheduled job (C5
// POST /api/v1/scheduler/jobs/{id}/run). It delegates verbatim to
// Scheduler.RunNow: the overlap guard and the C4 delivery-floor refusal
// live there — the HTTP surface only forwards and maps the error text.
func (s *SchedulerService) RunJob(ctx context.Context, req RunJobRequest) error {
	if req.ID == "" {
		return wrapError("scheduler", "RunJob", ErrInvalidInput)
	}
	if s.scheduler == nil {
		return wrapError("scheduler", "RunJob", ErrUnavailable)
	}

	if err := s.scheduler.RunNow(req.ID); err != nil {
		return wrapError("scheduler", "RunJob", err)
	}
	return nil
}

// JobDetailResponse is the GET /api/v1/scheduler/jobs/{id} envelope:
// runtime info plus the full stored config (C5 — same {job, config}
// envelope as RPC scheduler.get_job, rpc.go GetJob).
type JobDetailResponse struct {
	Job    ListJobsResponse     `json:"job"`
	Config *scheduler.JobConfig `json:"config,omitempty"`
}

// GetJobDetail returns one job's runtime info merged with its stored
// config. Unknown id -> ErrNotFound so handleServiceError maps it to 404.
func (s *SchedulerService) GetJobDetail(ctx context.Context, id string) (*JobDetailResponse, error) {
	if id == "" {
		return nil, wrapError("scheduler", "GetJobDetail", ErrInvalidInput)
	}
	if s.scheduler == nil {
		return nil, wrapError("scheduler", "GetJobDetail", ErrUnavailable)
	}

	info, ok := s.scheduler.GetJob(id)
	if !ok {
		return nil, wrapError("scheduler", "GetJobDetail",
			fmt.Errorf("%w: job not found: %s", ErrNotFound, id))
	}

	detail := &JobDetailResponse{Job: jobResponse(info, nil)}
	if cfg, ok := s.scheduler.Store().Get(id); ok {
		cfgCopy := cfg
		detail.Job = jobResponse(info, &cfgCopy)
		detail.Config = &cfgCopy
	}
	return detail, nil
}

// JobHistoryResponse is the GET .../jobs/{id}/history payload. Deliveries
// are ScheduleDeliveryReceipt values verbatim (no key renaming — the Dart
// leaves parse these literally), newest-first, paged via the Before cursor.
type JobHistoryResponse struct {
	JobID      string                              `json:"job_id"`
	Deliveries []scheduler.ScheduleDeliveryReceipt `json:"deliveries"`
	// NextBefore is the cursor for the next (older) page: the message_id
	// of the oldest delivery in this page. Empty when no older records
	// remain on this side of the cursor.
	NextBefore string `json:"next_before"`
	// EarlierRecordsUnavailable reports that older receipts may have been
	// dropped by the store's retention bound (DeliveryHistory
	// EarlierRecordsPruned) while more history could exist before the
	// current page.
	EarlierRecordsUnavailable bool `json:"earlier_records_unavailable"`
}

// DefaultJobHistoryLimit / MaxJobHistoryLimit bound the history page size
// (C5 amendment 2026-12-24: default 20, max 100 — below
// scheduler.MaxDeliveryHistoryRecords, the store-side bound).
const (
	DefaultJobHistoryLimit = 20
	MaxJobHistoryLimit     = 100
)

// JobHistory returns one job's delivery receipts, newest-first, paged.
// before is an exclusive cursor: the page starts at the record older than
// the one whose message_id == before. Unknown job id -> ErrNotFound;
// unknown cursor -> ErrInvalidInput.
func (s *SchedulerService) JobHistory(ctx context.Context, id string, limit int, before string) (*JobHistoryResponse, error) {
	if id == "" {
		return nil, wrapError("scheduler", "JobHistory", ErrInvalidInput)
	}
	if s.scheduler == nil {
		return nil, wrapError("scheduler", "JobHistory", ErrUnavailable)
	}
	if limit <= 0 {
		limit = DefaultJobHistoryLimit
	}
	if limit > MaxJobHistoryLimit {
		limit = MaxJobHistoryLimit
	}

	if _, ok := s.scheduler.GetJob(id); !ok {
		if _, has := s.scheduler.Store().Get(id); !has {
			return nil, wrapError("scheduler", "JobHistory",
				fmt.Errorf("%w: job not found: %s", ErrNotFound, id))
		}
	}

	cfg, ok := s.scheduler.Store().Get(id)
	if !ok || cfg.DeliveryHistory == nil {
		return &JobHistoryResponse{JobID: id, Deliveries: []scheduler.ScheduleDeliveryReceipt{}}, nil
	}

	hist := cfg.DeliveryHistory
	// Records are stored chronologically ascending; the API pages
	// newest-first, so walk the slice from the tail.
	desc := make([]scheduler.ScheduleDeliveryReceipt, 0, len(hist.Records))
	for i := len(hist.Records) - 1; i >= 0; i-- {
		desc = append(desc, hist.Records[i])
	}

	start := 0
	if before != "" {
		cursor := -1
		for i, rec := range desc {
			if rec.MessageID == before {
				cursor = i
				break
			}
		}
		if cursor < 0 {
			return nil, wrapError("scheduler", "JobHistory",
				fmt.Errorf("%w: unknown before cursor: %s", ErrInvalidInput, before))
		}
		start = cursor + 1
	}

	end := start + limit
	if end > len(desc) {
		end = len(desc)
	}
	page := desc[start:end]
	if page == nil {
		page = []scheduler.ScheduleDeliveryReceipt{}
	}

	out := &JobHistoryResponse{
		JobID:      id,
		Deliveries: page,
		NextBefore: "",
	}
	if end < len(desc) && len(page) > 0 {
		out.NextBefore = page[len(page)-1].MessageID
	}
	// Forward the store's retention flag verbatim: pruned rows are gone
	// from this history no matter where the current page sits.
	out.EarlierRecordsUnavailable = hist.EarlierRecordsPruned
	return out, nil
}

// jobResponse maps runtime JobInfo (next_run/is_running come from the
// engine) merged with the stored JobConfig (everything persistent, incl.
// the C1/C4 fields and the full config pass-through). cfg may be nil for
// an engine-only row (transient registration without a persisted config).
func jobResponse(info scheduler.JobInfo, cfg *scheduler.JobConfig) ListJobsResponse {
	resp := ListJobsResponse{
		ID:        info.ID,
		Name:      info.Name,
		Schedule:  info.Schedule,
		Enabled:   info.Enabled,
		LastRun:   info.LastRun,
		NextRun:   info.NextRun,
		LastError: info.LastError,
		RunCount:  info.RunCount,
		IsRunning: info.IsRunning,
		Type:      string(info.Type),
	}
	if cfg == nil {
		return resp
	}
	resp.Type = string(cfg.Type)
	resp.Name = cfg.Name
	resp.Schedule = cfg.Schedule
	resp.Enabled = cfg.Enabled
	resp.LastRun = cfg.LastRunAt
	resp.LastError = cfg.LastError
	resp.RunCount = cfg.RunCount
	resp.Timing = cfg.Timing
	resp.OneShotFailed = cfg.OneShotFailed
	resp.Target = cfg.Target
	resp.LastRunSessionID = cfg.LastRunSessionID
	resp.FloorEndsAt = cfg.FloorEndsAt
	resp.FloorSeconds = cfg.FloorSeconds
	cfgCopy := *cfg
	resp.Config = &cfgCopy
	return resp
}
