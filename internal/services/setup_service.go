package services

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/bhodgens/meept/internal/setup"
	"github.com/bhodgens/meept/pkg/id"
)

// Setup service sentinel errors. Handlers map them to the stable setup wire
// error codes ("setup.invalid", "setup.plan_unknown", "setup.plan_expired",
// "setup.local_only", "setup.run_unknown").
var (
	// ErrSetupPlanUnknown means the plan id is not a stored plan.
	ErrSetupPlanUnknown = errors.New("setup: unknown plan id")
	// ErrSetupPlanExpired means the plan exceeded its five minute TTL.
	ErrSetupPlanExpired = errors.New("setup: plan expired")
	// ErrSetupLocalOnly means a LocalOnly step was attempted on the remote
	// plane.
	ErrSetupLocalOnly = errors.New("setup: step is local-only")
	// ErrSetupInvalid means the request body or options were invalid.
	ErrSetupInvalid = errors.New("setup: invalid request")
	// ErrSetupRunUnknown means the run id is not a known async apply run.
	ErrSetupRunUnknown = errors.New("setup: unknown run id")
)

const (
	// setupPlanTTL matches the engine's plan TTL (internal/setup.apply planTTL).
	setupPlanTTL = 5 * time.Minute
	// setupStatusVerifyTimeout caps the Verify checks run inside Status so a
	// slow/unreachable model probe never stalls a status poll.
	setupStatusVerifyTimeout = 10 * time.Second
	// setupApplyTimeout bounds one async apply run.
	setupApplyTimeout = 30 * time.Minute
)

// setupRunState tracks one Apply execution (sync or async) by run id.
type setupRunState struct {
	planID string
	done   bool
	result *setup.ApplyResult
	err    error
}

// SetupService owns the in-memory setup plan/run lifecycle for the setup HTTP
// API. Plans are produced by the engine (setup.BuildPlan) and stored by id so
// Apply only ever receives a plan_id from clients; runs track async applies
// that include provisioning steps (runtime/model/service/cloud).
type SetupService struct {
	env setup.Env
	now func() time.Time

	mu       sync.Mutex
	plans    map[string]*setup.Plan
	planRuns map[string]string // plan id -> run id
	runs     map[string]*setupRunState

	baseCtx context.Context
	cancel  context.CancelFunc
	wg      sync.WaitGroup
}

// NewSetupService builds a SetupService over env. A nil env falls back to the
// production RealEnv so the registry always yields a usable service.
func NewSetupService(env setup.Env) *SetupService {
	if env == nil {
		env = &setup.RealEnv{}
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &SetupService{
		env:      env,
		now:      time.Now,
		plans:    make(map[string]*setup.Plan),
		planRuns: make(map[string]string),
		runs:     make(map[string]*setupRunState),
		baseCtx:  ctx,
		cancel:   cancel,
	}
}

// Status returns the C4 status payload: persisted setup state plus Verify
// checks, with Complete derived from them.
func (s *SetupService) Status(ctx context.Context) (*setup.StatusResponse, error) {
	if s == nil || s.env == nil {
		return nil, fmt.Errorf("setup: status: service unavailable")
	}
	st, err := setup.Detect(ctx, s.env)
	if err != nil {
		return nil, err
	}

	// Bound the verify pass so a live model probe cannot stall status.
	vctx, cancel := context.WithTimeout(ctx, setupStatusVerifyTimeout)
	defer cancel()
	vr, verr := setup.Verify(vctx, s.env)
	if verr != nil {
		vr = &setup.VerifyResult{Checks: []setup.Check{{
			Name:   "verify",
			OK:     false,
			Detail: verr.Error(),
		}}}
	}
	checks := vr.Checks
	if checks == nil {
		checks = []setup.Check{}
	}

	version := st.Version
	if version == 0 {
		version = setup.StateVersion
	}
	role := st.Role
	if role == "" {
		role = setup.RoleLocal
	}
	exposure := st.Exposure
	if exposure == "" {
		exposure = setup.ExposureLoopback
	}
	service := s.env.ServiceStatus()
	complete := !st.UpdatedAt.IsZero() && setupChecksClean(vr)

	return &setup.StatusResponse{
		Version:       version,
		InstanceID:    st.InstanceID,
		Role:          role,
		Exposure:      exposure,
		Cloud:         st.Cloud,
		Complete:      complete,
		DaemonRunning: service.Running,
		Checks:        checks,
		Service:       service,
	}, nil
}

// setupChecksClean reports whether no non-warn check failed.
func setupChecksClean(vr *setup.VerifyResult) bool {
	if vr == nil {
		return false
	}
	for _, c := range vr.Checks {
		if !c.OK && !c.Warn {
			return false
		}
	}
	return true
}

// Catalog returns the shared C4 catalog response.
func (s *SetupService) Catalog(ctx context.Context) (*setup.CatalogResponse, error) {
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("setup: catalog: %w", err)
	}
	return setup.BuildCatalogResponse(), nil
}

// Plan validates opts and builds a stored plan via the engine. Invalid options
// wrap ErrSetupInvalid. The plan is registered in the engine and stored here
// under its id for later Apply.
func (s *SetupService) Plan(ctx context.Context, opts setup.Options) (*setup.Plan, error) {
	if s == nil || s.env == nil {
		return nil, fmt.Errorf("%w: setup service unavailable", ErrSetupInvalid)
	}
	plan, err := setup.BuildPlan(ctx, s.env, opts)
	if err != nil {
		if ctx.Err() != nil {
			return nil, err
		}
		return nil, fmt.Errorf("%w: %v", ErrSetupInvalid, err)
	}
	s.mu.Lock()
	s.prunePlansLocked()
	s.plans[plan.ID] = plan
	s.mu.Unlock()
	return plan, nil
}

// StoredPlan returns the stored plan for id so the HTTP layer can apply the
// per-step plane allowlist before calling Apply. Unknown ids return
// ErrSetupPlanUnknown; expired unused plans return ErrSetupPlanExpired.
func (s *SetupService) StoredPlan(planID string) (*setup.Plan, error) {
	planID = strings.TrimSpace(planID)
	if planID == "" {
		return nil, fmt.Errorf("%w: plan_id is required", ErrSetupInvalid)
	}
	if s == nil {
		return nil, fmt.Errorf("%w: setup service unavailable", ErrSetupInvalid)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	plan, ok := s.plans[planID]
	if !ok {
		return nil, ErrSetupPlanUnknown
	}
	if _, ran := s.planRuns[planID]; !ran && s.now().Sub(plan.CreatedAt) > setupPlanTTL {
		delete(s.plans, planID)
		return nil, ErrSetupPlanExpired
	}
	return plan, nil
}

// Apply executes the stored plan for planID. Fast plans (config/credential/
// verify steps only) run synchronously and return (result, false, "", nil).
// Plans with provisioning steps (runtime/model/service/cloud) start in the
// background and return (nil, true, runID, nil); poll Run for the result.
// Replaying an already-applied plan returns the stored result.
func (s *SetupService) Apply(ctx context.Context, planID string) (*setup.ApplyResult, bool, string, error) {
	planID = strings.TrimSpace(planID)
	if planID == "" {
		return nil, false, "", fmt.Errorf("%w: plan_id is required", ErrSetupInvalid)
	}
	if s == nil || s.env == nil {
		return nil, false, "", fmt.Errorf("%w: setup service unavailable", ErrSetupInvalid)
	}

	s.mu.Lock()
	plan, ok := s.plans[planID]
	if !ok {
		s.mu.Unlock()
		return nil, false, "", ErrSetupPlanUnknown
	}
	// Single-use: a plan that already has a run replays its stored result
	// (or reports the still-running run id).
	if runID, ran := s.planRuns[planID]; ran {
		run := s.runs[runID]
		if run != nil && run.done {
			res := cloneSetupApplyResult(run.result)
			err := run.err
			s.mu.Unlock()
			return res, false, "", err
		}
		s.mu.Unlock()
		return nil, true, runID, nil
	}
	if s.now().Sub(plan.CreatedAt) > setupPlanTTL {
		delete(s.plans, planID)
		s.mu.Unlock()
		return nil, false, "", ErrSetupPlanExpired
	}

	runID := id.Generate("setup-run-")
	s.runs[runID] = &setupRunState{planID: planID}
	s.planRuns[planID] = runID
	async := setupPlanHasProvisioning(plan)
	s.mu.Unlock()

	if async {
		s.startApply(runID, plan)
		return nil, true, runID, nil
	}

	result, err := setup.Apply(ctx, s.env, plan, nil)
	if result != nil {
		result.RunID = runID
	}
	s.mu.Lock()
	run := s.runs[runID]
	if run != nil {
		run.done = true
		run.result = cloneSetupApplyResult(result)
		run.err = err
	}
	s.mu.Unlock()
	return result, false, "", err
}

// setupPlanHasProvisioning reports whether plan contains a non-noop
// provisioning step (runtime/model/service/cloud), which runs async.
func setupPlanHasProvisioning(plan *setup.Plan) bool {
	if plan == nil {
		return false
	}
	for _, step := range plan.Steps {
		if step.Action == setup.ActionNoop {
			continue
		}
		switch step.Kind {
		case setup.StepKindRuntime, setup.StepKindModel, setup.StepKindService, setup.StepKindCloud:
			return true
		}
	}
	return false
}

// startApply runs setup.Apply in the background under the service context so
// Stop can cancel it. The result is stored under runID.
func (s *SetupService) startApply(runID string, plan *setup.Plan) {
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		actx, cancel := context.WithTimeout(s.baseCtx, setupApplyTimeout)
		defer cancel()
		result, err := setup.Apply(actx, s.env, plan, nil)
		if result != nil {
			result.RunID = runID
		}
		s.mu.Lock()
		run := s.runs[runID]
		if run != nil {
			run.done = true
			run.result = cloneSetupApplyResult(result)
			run.err = err
		}
		s.mu.Unlock()
	}()
}

// Run polls an async apply run. pending is true while the run is still
// executing; otherwise result carries the engine ApplyResult (nil on a fatal
// apply error, returned as err). Unknown ids return ErrSetupRunUnknown.
func (s *SetupService) Run(ctx context.Context, runID string) (*setup.ApplyResult, bool, error) {
	runID = strings.TrimSpace(runID)
	if runID == "" {
		return nil, false, fmt.Errorf("%w: run id is required", ErrSetupInvalid)
	}
	if s == nil {
		return nil, false, fmt.Errorf("%w: setup service unavailable", ErrSetupInvalid)
	}
	if err := ctx.Err(); err != nil {
		return nil, false, err
	}
	s.mu.Lock()
	run, ok := s.runs[runID]
	if !ok {
		s.mu.Unlock()
		return nil, false, ErrSetupRunUnknown
	}
	if !run.done {
		s.mu.Unlock()
		return nil, true, nil
	}
	res := cloneSetupApplyResult(run.result)
	err := run.err
	s.mu.Unlock()
	return res, false, err
}

// Verify runs the engine verification (checks plus one-token model probe).
func (s *SetupService) Verify(ctx context.Context) (*setup.VerifyResult, error) {
	if s == nil || s.env == nil {
		return nil, fmt.Errorf("setup: verify: service unavailable")
	}
	vr, err := setup.Verify(ctx, s.env)
	if err != nil {
		return nil, err
	}
	if vr.Checks == nil {
		vr.Checks = []setup.Check{}
	}
	return vr, nil
}

// Stop cancels in-flight async applies and waits for their goroutines to
// exit (bounded by ctx). Safe to call more than once.
func (s *SetupService) Stop(ctx context.Context) error {
	if s == nil {
		return nil
	}
	s.cancel()
	done := make(chan struct{})
	go func() {
		s.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// prunePlansLocked drops expired plan entries that have no run associated
// (used plans keep replays replayable). Caller holds s.mu.
func (s *SetupService) prunePlansLocked() {
	now := s.now()
	for id, plan := range s.plans {
		if _, ran := s.planRuns[id]; ran {
			continue
		}
		if now.Sub(plan.CreatedAt) > setupPlanTTL {
			delete(s.plans, id)
		}
	}
}

// cloneSetupApplyResult deep-copies an ApplyResult so callers cannot mutate
// the stored run record.
func cloneSetupApplyResult(in *setup.ApplyResult) *setup.ApplyResult {
	if in == nil {
		return nil
	}
	out := *in
	out.Results = append([]setup.StepResult(nil), in.Results...)
	if in.Verify != nil {
		verify := *in.Verify
		verify.Checks = append([]setup.Check(nil), in.Verify.Checks...)
		if in.Verify.ModelProbe != nil {
			probe := *in.Verify.ModelProbe
			verify.ModelProbe = &probe
		}
		out.Verify = &verify
	}
	return &out
}
