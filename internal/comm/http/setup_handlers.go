// setup_handlers.go implements the C4 setup HTTP handlers (status, catalog,
// plan, apply, runs, verify). Every route authorizes through RequireSetupAdmin
// (C5) and delegates to services.SetupService; apply re-checks the stored
// plan's steps against the caller's plane via StepAllowed before executing.
// Every mutation (plan, apply, verify) emits one audit record through
// auditSetup; credential and pairing endpoints live in leaf 03.
package http

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/bhodgens/meept/internal/services"
	"github.com/bhodgens/meept/internal/setup"
)

// setupService returns the wired setup service, or nil when unavailable.
func (s *Server) setupService() *services.SetupService {
	if s == nil || s.services == nil {
		return nil
	}
	return s.services.Setup
}

// writeSetupServiceError maps SetupService sentinel errors onto the stable
// setup wire error codes.
func (s *Server) writeSetupServiceError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, services.ErrSetupInvalid):
		s.writeSetupError(w, http.StatusBadRequest, "setup.invalid", err.Error())
	case errors.Is(err, services.ErrSetupPlanUnknown):
		s.writeSetupError(w, http.StatusNotFound, "setup.plan_unknown", err.Error())
	case errors.Is(err, services.ErrSetupPlanExpired):
		s.writeSetupError(w, http.StatusGone, "setup.plan_expired", err.Error())
	case errors.Is(err, services.ErrSetupRunUnknown):
		s.writeSetupError(w, http.StatusNotFound, "setup.run_unknown", err.Error())
	case errors.Is(err, services.ErrSetupLocalOnly):
		s.writeSetupError(w, http.StatusForbidden, SetupCodeLocalOnly, err.Error())
	default:
		s.writeSetupError(w, http.StatusInternalServerError, "setup.error", err.Error())
	}
}

// handleSetupStatus handles GET /api/v1/setup/status.
func (s *Server) handleSetupStatus(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.RequireSetupAdmin(w, r); !ok {
		return
	}
	svc := s.setupService()
	if svc == nil {
		s.writeSetupError(w, http.StatusServiceUnavailable, "setup.unavailable", "setup service not available")
		return
	}
	resp, err := svc.Status(r.Context())
	if err != nil {
		s.writeSetupServiceError(w, err)
		return
	}
	s.writeJSON(w, http.StatusOK, resp)
}

// handleSetupCatalog handles GET /api/v1/setup/catalog.
func (s *Server) handleSetupCatalog(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.RequireSetupAdmin(w, r); !ok {
		return
	}
	svc := s.setupService()
	if svc == nil {
		s.writeSetupError(w, http.StatusServiceUnavailable, "setup.unavailable", "setup service not available")
		return
	}
	resp, err := svc.Catalog(r.Context())
	if err != nil {
		s.writeSetupServiceError(w, err)
		return
	}
	s.writeJSON(w, http.StatusOK, resp)
}

// handleSetupPlan handles POST /api/v1/setup/plan (body: setup.Options).
func (s *Server) handleSetupPlan(w http.ResponseWriter, r *http.Request) {
	admin, ok := s.RequireSetupAdmin(w, r)
	if !ok {
		return
	}
	svc := s.setupService()
	if svc == nil {
		s.writeSetupError(w, http.StatusServiceUnavailable, "setup.unavailable", "setup service not available")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxRequestBodySize)
	var opts setup.Options
	if err := json.NewDecoder(r.Body).Decode(&opts); err != nil {
		s.writeSetupError(w, http.StatusBadRequest, "setup.invalid", "invalid plan request body: "+err.Error())
		return
	}
	plan, err := svc.Plan(r.Context(), opts)
	if err != nil {
		s.writeSetupServiceError(w, err)
		return
	}
	s.auditSetup(r.Context(), admin, "plan", plan.ID, map[string]any{
		"plan_id":      plan.ID,
		"role":         string(plan.Options.Role),
		"exposure":     string(plan.Options.Exposure),
		"model_source": string(plan.Options.ModelSource),
		"model_id":     plan.Options.ModelID,
		"provider_id":  plan.Options.ProviderID,
		"steps":        len(plan.Steps),
	})
	s.writeJSON(w, http.StatusOK, plan)
}

// handleSetupApply handles POST /api/v1/setup/apply (body: {plan_id}).
// The client-supplied plan object is never trusted: only plan_id is read and
// the plan comes from the service's stored plans.
func (s *Server) handleSetupApply(w http.ResponseWriter, r *http.Request) {
	admin, ok := s.RequireSetupAdmin(w, r)
	if !ok {
		return
	}
	svc := s.setupService()
	if svc == nil {
		s.writeSetupError(w, http.StatusServiceUnavailable, "setup.unavailable", "setup service not available")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxRequestBodySize)
	var req struct {
		PlanID string `json:"plan_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		s.writeSetupError(w, http.StatusBadRequest, "setup.invalid", "invalid apply request body: "+err.Error())
		return
	}
	planID := strings.TrimSpace(req.PlanID)
	if planID == "" {
		s.writeSetupError(w, http.StatusBadRequest, "setup.invalid", "plan_id is required")
		return
	}

	plan, err := svc.StoredPlan(planID)
	if err != nil {
		if errors.Is(err, services.ErrSetupPlanUnknown) || errors.Is(err, services.ErrSetupPlanExpired) {
			s.auditSetup(r.Context(), admin, "apply", planID, map[string]any{
				"plan_id": planID,
				"denied":  "plan_unavailable",
			})
		}
		s.writeSetupServiceError(w, err)
		return
	}
	// Per-step plane allowlist (C5): every step must be allowed on the
	// caller's plane before anything executes.
	for _, step := range plan.Steps {
		if stepErr := StepAllowed(admin.Plane, step); stepErr != nil {
			s.auditSetup(r.Context(), admin, "apply", planID, map[string]any{
				"plan_id": planID,
				"denied":  "local_only",
				"step_id": step.ID,
			})
			s.writeSetupError(w, http.StatusForbidden, SetupCodeLocalOnly, stepErr.Error())
			return
		}
	}

	result, async, runID, err := svc.Apply(r.Context(), planID)
	if err != nil {
		s.auditSetup(r.Context(), admin, "apply", planID, map[string]any{
			"plan_id": planID,
			"ok":      false,
		})
		s.writeSetupServiceError(w, err)
		return
	}
	if async {
		s.auditSetup(r.Context(), admin, "apply", planID, map[string]any{
			"plan_id": planID,
			"run_id":  runID,
			"async":   true,
		})
		s.writeJSON(w, http.StatusAccepted, map[string]any{
			"run_id": runID,
			"status": "running",
		})
		return
	}
	okVal := false
	resultRunID := runID
	if result != nil {
		okVal = result.OK
		resultRunID = result.RunID
	}
	s.auditSetup(r.Context(), admin, "apply", planID, map[string]any{
		"plan_id": planID,
		"run_id":  resultRunID,
		"ok":      okVal,
		"async":   false,
	})
	s.writeJSON(w, http.StatusOK, result)
}

// handleSetupRun handles GET /api/v1/setup/runs/{id}.
func (s *Server) handleSetupRun(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.RequireSetupAdmin(w, r); !ok {
		return
	}
	svc := s.setupService()
	if svc == nil {
		s.writeSetupError(w, http.StatusServiceUnavailable, "setup.unavailable", "setup service not available")
		return
	}
	runID := strings.TrimSpace(r.PathValue("id"))
	if runID == "" {
		s.writeSetupError(w, http.StatusBadRequest, "setup.invalid", "run id is required")
		return
	}
	result, pending, err := svc.Run(r.Context(), runID)
	if err != nil {
		s.writeSetupServiceError(w, err)
		return
	}
	if pending {
		s.writeJSON(w, http.StatusAccepted, map[string]any{
			"run_id": runID,
			"status": "running",
		})
		return
	}
	s.writeJSON(w, http.StatusOK, result)
}

// handleSetupVerify handles POST /api/v1/setup/verify.
func (s *Server) handleSetupVerify(w http.ResponseWriter, r *http.Request) {
	admin, ok := s.RequireSetupAdmin(w, r)
	if !ok {
		return
	}
	svc := s.setupService()
	if svc == nil {
		s.writeSetupError(w, http.StatusServiceUnavailable, "setup.unavailable", "setup service not available")
		return
	}
	res, err := svc.Verify(r.Context())
	if err != nil {
		s.auditSetup(r.Context(), admin, "verify", "verify", map[string]any{"ok": false})
		s.writeSetupServiceError(w, err)
		return
	}
	probeOK := false
	if res != nil && res.ModelProbe != nil {
		probeOK = res.ModelProbe.OK
	}
	checkCount := 0
	if res != nil {
		checkCount = len(res.Checks)
	}
	s.auditSetup(r.Context(), admin, "verify", "verify", map[string]any{
		"ok":             true,
		"checks":         checkCount,
		"model_probe_ok": probeOK,
	})
	s.writeJSON(w, http.StatusOK, res)
}
