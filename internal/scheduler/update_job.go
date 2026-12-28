package scheduler

// update_job.go implements contract C3 (leaf 02-manage-surface/01): the
// Scheduler.UpdateJob entry point — field-level patch semantics, optimistic
// concurrency against the per-job UpdatedAt revision (master A1 R1/R17),
// schedule/timing XOR normalization mirroring the create tool, live cron
// re-register ONLY on timing changes, dsh "equivalent edits keep the
// committed occurrence", and Enabled-false pause semantics.

import (
	"errors"
	"fmt"
	"time"
)

// ErrScheduleConflict is the optimistic-concurrency sentinel: the caller's
// expected_updated_at does not match the stored row revision. The tool layer
// surfaces its Error() token verbatim ("schedule_conflict") so the model can
// react (re-get + retry).
var ErrScheduleConflict = errors.New("schedule_conflict")

// JobPatch is the C3 field-level patch for UpdateJob. Nil fields keep the
// stored value; only non-nil fields are applied.
type JobPatch struct {
	Name         *string
	Schedule     *string
	Timing       *TimingSpec
	Enabled      *bool
	Prompt       *string
	Command      *string
	WorkingDir   *string
	Target       *ScheduleTarget // C1 (branch 01/01); agent-case only
	FloorSeconds *int            // C4 per-job floor (master A1 R3); 0 = default
	// Permission patches the C6 unattended posture (leaf 03/02 sanctioned
	// deviation: 02/01 landed without it; master C6 says the patch field
	// rides schedule_update here). Validated by ValidateJobConfig on the
	// patched row — an out-of-enum value refuses, never persists.
	Permission *string // C6 posture: ""|full|workspace-write|read-only
}

// UpdateJob applies a field-level patch to a persisted job under optimistic
// concurrency (C3). expectedUpdatedAt == nil opts out of the precondition
// ("nil matches absent" per the 05/02 contract); a non-nil expectation must
// equal the stored revision, and a revision-less (pre-edit) row with a
// non-nil expectation is a conflict — the row has no revision to match.
//
// The patch is applied onto the FRESH store row and persisted with ONE
// Store.Update call, so exactly one revision bump lands per edit (master A1
// R1 amendment 2026-12-24): Store.Update is the only UpdatedAt advance site
// and UpdateJob is its only bumping caller.
//
// Entry semantics (Q1 ruling, pinned by update_job_test.go):
//   - equivalent edits (name/prompt/command/target/floor only) neither
//     re-register the cron entry nor move the committed occurrence — the
//     live job object is mutated in place, mirroring the new_once
//     reservation mutation in ScheduleConfig;
//   - a timing/schedule change re-registers via the ResumeJob-style path
//     (RegisterTimingVia through registerJobEntry) when the job has a live
//     entry; a paused job (no entry) just persists the new timing;
//   - Enabled=false removes the entry (pause semantics, row kept);
//     Enabled=true re-registers when idle (resume semantics).
//
// Lock discipline mirrors PauseJob/ResumeJob: s.mu is held for the whole
// mutation, store I/O happens under it (the Schedule/ScheduleConfig
// precedent), and no network/LLM call is ever made here.
//
// Failure ordering (bughunt C-04): the durable write is the LAST step. The
// live mirror and the cron entry swap run first and are undone on failure, so
// a failed re-registration leaves the stored row and the cron entry exactly as
// they were — never "new timing stored, old entry gone, caller told error".
func (s *Scheduler) UpdateJob(id string, patch JobPatch, expectedUpdatedAt *time.Time) (JobConfig, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	// Compare before ANY mutation: the conflict path can never half-apply.
	cfg, ok := s.store.Get(id)
	if !ok {
		return JobConfig{}, fmt.Errorf("job not found: %s", id)
	}
	// orig is the PRE-EDIT row image. It is used only to undo this edit's
	// in-memory mutations when a later phase fails (bughunt C-04); every
	// nested struct the patch touches below is cloned before mutation, so the
	// image itself stays pristine and no store write depends on it.
	orig := cfg
	if expectedUpdatedAt != nil {
		if cfg.UpdatedAt == nil {
			return JobConfig{}, fmt.Errorf("%w: expected revision %s, stored row has no revision",
				ErrScheduleConflict, expectedUpdatedAt.Format(time.RFC3339))
		}
		if !cfg.UpdatedAt.Equal(*expectedUpdatedAt) {
			return JobConfig{}, fmt.Errorf("%w: expected revision %s, stored revision %s",
				ErrScheduleConflict, expectedUpdatedAt.Format(time.RFC3339),
				cfg.UpdatedAt.Format(time.RFC3339Nano))
		}
	}

	// Schedule XOR timing (copy of the create tool's exclusivity rule):
	// both patch fields at once is invalid; each alone normalizes the pair.
	if patch.Schedule != nil && patch.Timing != nil {
		return JobConfig{}, fmt.Errorf("%w: schedule and timing are mutually exclusive", ErrInvalidRule)
	}
	timingChanged := patch.Schedule != nil || patch.Timing != nil

	// Apply non-nil fields onto the (copied) fresh row. Nested config
	// pointers alias the stored row, so every touched struct is cloned
	// before mutation — the store row itself stays untouched until the
	// single Store.Update below commits the edit.
	if patch.Name != nil {
		cfg.Name = *patch.Name
	}
	if patch.Prompt != nil {
		if cfg.AgentConfig == nil {
			return JobConfig{}, fmt.Errorf("%w: prompt patch requires an agent job", ErrInvalidRule)
		}
		ac := *cfg.AgentConfig
		ac.Prompt = *patch.Prompt
		cfg.AgentConfig = &ac
	}
	if patch.Command != nil || patch.WorkingDir != nil {
		if cfg.ShellConfig == nil {
			return JobConfig{}, fmt.Errorf("%w: command/working_dir patch requires a shell job", ErrInvalidRule)
		}
		sc := *cfg.ShellConfig
		sc.GuardCommand = "" // legacy field; the source is always re-derived at construction
		if patch.Command != nil {
			// Keep the create-tool/job_start wrapper shape when present:
			// the patch replaces the shell LINE, not the binary. Any other
			// shape is replaced wholesale (command surface = the new value).
			if _, isWrapper := shellWrapperScript(sc.Command, sc.Args); isWrapper {
				sc.Command = "/bin/sh"
				sc.Args = []string{"-c", *patch.Command}
			} else {
				sc.Command = *patch.Command
				sc.Args = nil
			}
		}
		if patch.WorkingDir != nil {
			sc.WorkDir = *patch.WorkingDir
		}
		cfg.ShellConfig = &sc
	}
	if patch.Target != nil {
		tgt := *patch.Target // clone: never alias the caller's pointer into the row
		if tgt.Kind == "" && tgt.SessionID == "" && tgt.WorkspaceCwd == "" && tgt.AgentPreset == "" {
			cfg.Target = nil // explicit empty target = back to legacy fire-and-forget
		} else {
			cfg.Target = &tgt
		}
	}
	if patch.FloorSeconds != nil {
		if *patch.FloorSeconds <= 0 {
			cfg.FloorSeconds = 0 // 0 = default floor (knob/const resolution, leaf 03)
		} else {
			cfg.FloorSeconds = *patch.FloorSeconds
		}
	}
	if patch.Permission != nil {
		// C6 posture patch (leaf 03/02): stored verbatim; the
		// ValidateJobConfig below rejects out-of-enum values before the
		// write, so a bad posture never persists.
		cfg.Permission = *patch.Permission
	}
	if patch.Enabled != nil {
		cfg.Enabled = *patch.Enabled
	}

	// Timing pair normalization, exactly the create-tool posture: a Timing
	// patch validates the spec and (recurring kinds) lands the normalized
	// cron string in Schedule for the engine; a Schedule patch clears
	// Timing and validates the expression.
	if patch.Timing != nil {
		spec := *patch.Timing
		if len(spec.Weekdays) > 0 {
			w := make([]int, len(spec.Weekdays))
			copy(w, spec.Weekdays)
			spec.Weekdays = w
		}
		if err := spec.Validate(); err != nil {
			return JobConfig{}, fmt.Errorf("%w: invalid timing spec: %v", ErrInvalidRule, err)
		}
		cfg.Timing = &spec
		if !IsOneShotKind(spec.Kind) {
			expr, err := spec.CronExpr()
			if err != nil {
				return JobConfig{}, fmt.Errorf("%w: timing has no cron expression: %v", ErrInvalidRule, err)
			}
			cfg.Schedule = expr
		} else {
			cfg.Schedule = ""
			// Pre-validate the one-shot horizon BEFORE the write, so a
			// beyond-horizon spec never leaves a persisted row with no
			// entry (RegisterTimingVia enforces this again at register).
			if spec.At != nil {
				if err := validateOneShotHorizon(&spec, *spec.At, s.effectiveOneShotWindow()); err != nil {
					return JobConfig{}, err
				}
			}
		}
	} else if patch.Schedule != nil {
		cfg.Schedule = *patch.Schedule
		cfg.Timing = nil
	}

	if err := ValidateJobConfig(cfg); err != nil {
		return JobConfig{}, fmt.Errorf("%w: %v", ErrInvalidRule, err)
	}
	if cfg.Timing == nil {
		if err := s.ValidateSchedule(cfg.Schedule); err != nil {
			return JobConfig{}, fmt.Errorf("%w: invalid schedule expression: %v", ErrInvalidRule, err)
		}
	}

	// Ordering contract (bughunt C-04): every step that can FAIL runs before
	// the single durable write, and each failure undoes this edit's in-memory
	// mutations. The store row is therefore never advanced to a timing/cron
	// state that the engine could not commit — a failed register leaves the
	// row AND the cron entry exactly as they were.

	// Mirror the edit onto the live job object (in place, like ScheduleConfig
	// mirrors a new_once reservation), so a fire reads the patched row
	// without a store round-trip. Unknown live types refuse here, before any
	// durable or cron change.
	live, liveLoaded := s.jobs[id]
	if liveLoaded {
		if err := applyConfigToLiveJob(live, cfg); err != nil {
			return JobConfig{}, fmt.Errorf("%w: %v", ErrInvalidRule, err)
		}
	}
	_, hadEntry := s.entryIDs[id]

	// undo restores the PRE-EDIT in-memory state after a failure below: the
	// live job is re-mirrored from the pre-edit row image and the cron entry
	// set is rebuilt from it. Best effort by design — a restore failure is
	// logged and the caller still receives the ORIGINAL error, so a half
	// restored engine can never masquerade as a successful edit. The durable
	// row is untouched here (the store write is last).
	undo := func() {
		if liveLoaded {
			if rerr := applyConfigToLiveJob(live, orig); rerr != nil {
				s.logger.Warn("scheduler: update rollback re-mirror failed",
					"job_id", id, "error", rerr)
				return
			}
		}
		if cur, scheduled := s.entryIDs[id]; scheduled {
			s.cron.Remove(cur)
			delete(s.entryIDs, id)
		}
		if !hadEntry || !liveLoaded {
			return
		}
		entryID, rerr := s.registerJobEntry(live)
		if rerr != nil {
			s.logger.Warn("scheduler: update rollback re-register failed",
				"job_id", id, "error", rerr)
			return
		}
		s.entryIDs[id] = entryID
	}

	// Entry lanes. Equivalent edits never touch the entry (occurrence kept).
	if _, scheduled := s.entryIDs[id]; scheduled {
		if timingChanged || patch.Enabled != nil && !cfg.Enabled {
			s.cron.Remove(s.entryIDs[id])
			delete(s.entryIDs, id)
		}
	}
	if cfg.Enabled && !timingChanged && patch.Enabled != nil {
		// Resume-via-patch on a job that had no entry.
		if _, scheduled := s.entryIDs[id]; !scheduled && liveLoaded {
			entryID, err := s.registerJobEntry(live)
			if err != nil {
				undo()
				return JobConfig{}, fmt.Errorf("failed to add job to cron: %w", err)
			}
			s.entryIDs[id] = entryID
		}
	} else if cfg.Enabled && timingChanged && liveLoaded && !cfg.OneShotFailed {
		if _, scheduled := s.entryIDs[id]; !scheduled {
			// Entry removed above (timing change) or never present on the
			// enabled job — (re-)register so the committed schedule matches
			// the row about to be written.
			entryID, err := s.registerJobEntry(live)
			if err != nil {
				undo()
				return JobConfig{}, fmt.Errorf("failed to add job to cron: %w", err)
			}
			s.entryIDs[id] = entryID
		}
	}

	// Single write = single revision bump (A1 R1), and it lands LAST: a
	// registration failure above can no longer leave the new timing stored
	// with the old entry gone.
	if err := s.store.Update(cfg); err != nil {
		undo()
		return JobConfig{}, fmt.Errorf("failed to update job: %w", err)
	}

	updated, ok := s.store.Get(id)
	if !ok {
		return JobConfig{}, fmt.Errorf("job not found after update: %s", id)
	}
	s.logger.Info("scheduler: job updated", "job_id", id, "name", updated.Name)
	return updated, nil
}

// applyConfigToLiveJob mirrors a persisted JobConfig onto the live Job
// instance so cron closures and Execute read the patched values WITHOUT
// re-registering the entry (the occurrence-keeping lane). Every concrete
// job type CreateJobWithDeps can build is handled; an unknown live type is
// reported so the caller fails the edit visibly instead of leaving a stale
// in-memory config behind.
func applyConfigToLiveJob(job Job, cfg JobConfig) error {
	switch j := job.(type) {
	case *AgentJob:
		j.name = cfg.Name
		j.schedule = cfg.Schedule
		j.config = cfg
		if cfg.AgentConfig != nil {
			j.prompt = cfg.AgentConfig.Prompt
			j.context = cfg.AgentConfig.Context
			j.model = cfg.AgentConfig.Model
		}
	case *ShellJob:
		j.name = cfg.Name
		j.schedule = cfg.Schedule
		j.config = cfg
		if cfg.ShellConfig != nil {
			j.command = cfg.ShellConfig.Command
			j.args = cfg.ShellConfig.Args
			j.workDir = cfg.ShellConfig.WorkDir
			j.env = cfg.ShellConfig.Env
			j.timeout = cfg.ShellConfig.Timeout
			if j.timeout == 0 {
				j.timeout = 5 * time.Minute
			}
			j.capture = cfg.ShellConfig.CaptureOut
			// Re-derive the guard source (never trust a persisted
			// GuardCommand, jobs.go trust boundary).
			j.guardCommand = shellGuardSourceWithEnv(cfg.ShellConfig.Command, cfg.ShellConfig.Args, cfg.ShellConfig.Env)
		}
	case *ReminderJob:
		j.name = cfg.Name
		j.schedule = cfg.Schedule
		j.config = cfg
	case *OptimizationJob:
		j.name = cfg.Name
		j.schedule = cfg.Schedule
		j.config = cfg
	case *SecurityJob:
		j.name = cfg.Name
		j.schedule = cfg.Schedule
		j.config = cfg
	case *LearningJob:
		j.name = cfg.Name
		j.schedule = cfg.Schedule
		j.config = cfg
	case *IntervalJob:
		j.name = cfg.Name
		j.schedule = cfg.Schedule
		j.config = cfg
	default:
		return fmt.Errorf("live job type %T cannot be updated in place", job)
	}
	return nil
}
