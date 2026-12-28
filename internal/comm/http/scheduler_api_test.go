package http

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/bus"
	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/scheduler"
	"github.com/bhodgens/meept/internal/services"
)

// newSchedulerAPIFixture builds a hermetic HTTP handler fixture: a real
// Scheduler on a temp data dir (pattern: daemon intake_wiring_gate_test.go
// newWiringScheduler), wrapped in the real SchedulerService inside a
// ServiceRegistry, served by a bare Server (handler-direct calls, pattern:
// intake_handlers_test.go).
func newSchedulerAPIFixture(t *testing.T) (*Server, *scheduler.Scheduler) {
	t.Helper()
	sched, err := scheduler.NewScheduler(
		config.SchedulerConfig{Enabled: true},
		bus.New(bus.DefaultConfig(), slog.New(slog.DiscardHandler)),
		scheduler.WithDataDir(t.TempDir()),
		scheduler.WithLogger(slog.New(slog.DiscardHandler)),
	)
	if err != nil {
		t.Fatalf("NewScheduler: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	if err := sched.Start(ctx); err != nil {
		cancel()
		t.Fatalf("scheduler Start: %v", err)
	}
	t.Cleanup(func() {
		cancel()
		_ = sched.Stop(context.Background())
	})
	s := &Server{
		services: &services.ServiceRegistry{Scheduler: services.NewSchedulerService(sched)},
		logger:   discardLogger(),
	}
	return s, sched
}

// addShellJob registers a trivial echo shell job and returns its id.
func addShellJob(t *testing.T, sched *scheduler.Scheduler, id string) {
	t.Helper()
	_, err := sched.ScheduleConfig(scheduler.JobConfig{
		ID:       id,
		Name:     "shell " + id,
		Type:     scheduler.JobTypeShell,
		Schedule: "0 0 1 1 *", // effectively never cron-fires during the test
		Enabled:  true,
		ShellConfig: &scheduler.ShellJobConfig{
			Command: "/bin/echo",
			Args:    []string{"hi"},
		},
	})
	if err != nil {
		t.Fatalf("ScheduleConfig(%s): %v", id, err)
	}
}

// TestSchedulerHandlers_NilService pins the 503 posture on all three new
// routes when the service seam is absent (same shape as
// TestIntakeHandlers_NilRPCCall).
func TestSchedulerHandlers_NilService(t *testing.T) {
	s := &Server{logger: discardLogger()} // s.services nil

	cases := []struct {
		name string
		req  *http.Request
		call func(w http.ResponseWriter, r *http.Request)
	}{
		{"run", httptest.NewRequest(http.MethodPost, "/api/v1/scheduler/jobs/x/run", nil), s.handleSchedulerRunJob},
		{"get", httptest.NewRequest(http.MethodGet, "/api/v1/scheduler/jobs/x", nil), s.handleSchedulerGetJob},
		{"history", httptest.NewRequest(http.MethodGet, "/api/v1/scheduler/jobs/x/history", nil), s.handleSchedulerJobHistory},
	}
	for _, tc := range cases {
		w := httptest.NewRecorder()
		// PathValue is empty on a bare request; set it via the mux route so
		// the handler reaches the service-nil check first (the nil check
		// precedes the id check in all three handlers).
		tc.call(w, tc.req)
		if w.Code != http.StatusServiceUnavailable {
			t.Errorf("%s: nil services: status = %d, want 503", tc.name, w.Code)
		}
		if !strings.Contains(w.Body.String(), "scheduler service not available") {
			t.Errorf("%s: nil services: body = %q, want 'scheduler service not available'", tc.name, w.Body.String())
		}
	}
}

// TestSchedulerRunJobHTTP exercises the frozen POST run matrix: 200 with
// the success envelope (and proof RunNow was reached via the store's
// RunCount), 404 for unknown ids, 409 for the overlap-guard refusal.
func TestSchedulerRunJobHTTP(t *testing.T) {
	s, sched := newSchedulerAPIFixture(t)

	// 404: unknown id.
	req := httptest.NewRequest(http.MethodPost, "/api/v1/scheduler/jobs/nope/run", nil)
	req.SetPathValue("id", "nope")
	w := httptest.NewRecorder()
	s.handleSchedulerRunJob(w, req)
	if w.Code != http.StatusNotFound {
		t.Fatalf("unknown id: status = %d, want 404 (body %s)", w.Code, w.Body)
	}
	var miss struct {
		Success bool   `json:"success"`
		JobID   string `json:"job_id"`
		Error   string `json:"error"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &miss); err != nil {
		t.Fatalf("unknown id: decode: %v", err)
	}
	if miss.Success || miss.JobID != "nope" || miss.Error != "job not found: nope" {
		t.Fatalf("unknown id: envelope = %+v, want {false nope 'job not found: nope'}", miss)
	}

	// 200 + RunNow reached: echo shell job, then poll the store for the
	// execution's UpdateLastRun bookkeeping (RunCount>=1) with a bounded
	// deadline instead of a fixed sleep.
	addShellJob(t, sched, "run-echo")
	req = httptest.NewRequest(http.MethodPost, "/api/v1/scheduler/jobs/run-echo/run", nil)
	req.SetPathValue("id", "run-echo")
	w = httptest.NewRecorder()
	s.handleSchedulerRunJob(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("run: status = %d, want 200 (body %s)", w.Code, w.Body)
	}
	var ok struct {
		Success bool   `json:"success"`
		JobID   string `json:"job_id"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &ok); err != nil {
		t.Fatalf("run: decode: %v", err)
	}
	if !ok.Success || ok.JobID != "run-echo" {
		t.Fatalf("run: envelope = %+v, want success+job_id", ok)
	}

	deadline := time.Now().Add(5 * time.Second)
	for {
		cfg, has := sched.Store().Get("run-echo")
		if has && cfg.RunCount >= 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("run: RunNow never reached the executor (RunCount stayed 0 for 5s)")
		}
		time.Sleep(20 * time.Millisecond)
	}

	// 409: overlap guard — a sleeping job re-triggered while running.
	if _, err := sched.ScheduleConfig(scheduler.JobConfig{
		ID:       "run-sleep",
		Name:     "sleepy",
		Type:     scheduler.JobTypeShell,
		Schedule: "0 0 1 1 *",
		Enabled:  true,
		ShellConfig: &scheduler.ShellJobConfig{
			Command: "/bin/sleep",
			Args:    []string{"2"},
		},
	}); err != nil {
		t.Fatalf("ScheduleConfig(run-sleep): %v", err)
	}
	req = httptest.NewRequest(http.MethodPost, "/api/v1/scheduler/jobs/run-sleep/run", nil)
	req.SetPathValue("id", "run-sleep")
	w = httptest.NewRecorder()
	s.handleSchedulerRunJob(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("sleep run: status = %d, want 200 (body %s)", w.Code, w.Body)
	}
	req = httptest.NewRequest(http.MethodPost, "/api/v1/scheduler/jobs/run-sleep/run", nil)
	req.SetPathValue("id", "run-sleep")
	w = httptest.NewRecorder()
	s.handleSchedulerRunJob(w, req)
	if w.Code != http.StatusConflict {
		t.Fatalf("overlap: status = %d, want 409 (body %s)", w.Code, w.Body)
	}
	if !strings.Contains(w.Body.String(), "job already running: run-sleep") {
		t.Errorf("overlap: body = %q, want verbatim RunNow error text", w.Body.String())
	}
}

// seedHistory stores a job whose config carries an ascending delivery
// history of n receipts (message ids m1..mn, scheduled 1m apart).
func seedHistory(t *testing.T, sched *scheduler.Scheduler, id string, n int, pruned bool) {
	t.Helper()
	addShellJob(t, sched, id)
	cfg, ok := sched.Store().Get(id)
	if !ok {
		t.Fatalf("store get %s: not found", id)
	}
	hist := scheduler.NewDeliveryHistory()
	base := time.Now().UTC().Add(-time.Duration(n) * time.Minute)
	for i := 1; i <= n; i++ {
		hist.Records = append(hist.Records, scheduler.ScheduleDeliveryReceipt{
			ScheduleID:      id,
			ScheduledAt:     base.Add(time.Duration(i) * time.Minute),
			MessageID:       "m" + string(rune('0'+i)),
			TargetSessionID: "sess-1",
			Status:          scheduler.DeliveryDelivered,
		})
	}
	hist.EarlierRecordsPruned = pruned
	cfg.DeliveryHistory = hist
	if err := sched.Store().Update(cfg); err != nil {
		t.Fatalf("store update %s: %v", id, err)
	}
}

// TestSchedulerHistoryHTTP exercises the paging contract: newest-first
// order, limit clamping/default, the exclusive MessageID before-cursor,
// next_before, verbatim receipt keys, earlier_records_unavailable, and
// the 404 posture.
func TestSchedulerHistoryHTTP(t *testing.T) {
	s, sched := newSchedulerAPIFixture(t)
	seedHistory(t, sched, "hist-job", 5, false)

	historyGet := func(query string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/scheduler/jobs/hist-job/history"+query, nil)
		req.SetPathValue("id", "hist-job")
		w := httptest.NewRecorder()
		s.handleSchedulerJobHistory(w, req)
		return w
	}

	// limit=2 -> newest two first: m5, m4; cursor m4.
	w := historyGet("?limit=2")
	if w.Code != http.StatusOK {
		t.Fatalf("limit=2: status = %d, want 200 (body %s)", w.Code, w.Body)
	}
	var page struct {
		Success                   bool             `json:"success"`
		JobID                     string           `json:"job_id"`
		Deliveries                []map[string]any `json:"deliveries"`
		NextBefore                string           `json:"next_before"`
		EarlierRecordsUnavailable bool             `json:"earlier_records_unavailable"`
		Error                     string           `json:"error"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &page); err != nil {
		t.Fatalf("limit=2: decode: %v", err)
	}
	if !page.Success || page.JobID != "hist-job" || page.Error != "" {
		t.Fatalf("limit=2: envelope = %+v", page)
	}
	if len(page.Deliveries) != 2 {
		t.Fatalf("limit=2: len(deliveries) = %d, want 2", len(page.Deliveries))
	}
	if page.Deliveries[0]["message_id"] != "m5" || page.Deliveries[1]["message_id"] != "m4" {
		t.Fatalf("limit=2: order = %v, %v, want newest-first m5,m4",
			page.Deliveries[0]["message_id"], page.Deliveries[1]["message_id"])
	}
	// Verbatim receipt keys (04/03 parses these literally).
	if _, has := page.Deliveries[0]["scheduled_at"]; !has {
		t.Errorf("verbatim keys: scheduled_at missing: %v", page.Deliveries[0])
	}
	if _, has := page.Deliveries[0]["target_session_id"]; !has {
		t.Errorf("verbatim keys: target_session_id missing: %v", page.Deliveries[0])
	}
	if page.NextBefore != "m4" {
		t.Errorf("limit=2: next_before = %q, want m4", page.NextBefore)
	}
	if page.EarlierRecordsUnavailable {
		t.Errorf("limit=2: earlier_records_unavailable = true, want false (unpruned history)")
	}

	// before=m4 exclusive -> m3, m2; cursor m2.
	w = historyGet("?limit=2&before=m4")
	if err := json.Unmarshal(w.Body.Bytes(), &page); err != nil {
		t.Fatalf("page2: decode: %v", err)
	}
	if len(page.Deliveries) != 2 || page.Deliveries[0]["message_id"] != "m3" || page.Deliveries[1]["message_id"] != "m2" {
		t.Fatalf("page2: deliveries = %v, want m3,m2", page.Deliveries)
	}
	if page.NextBefore != "m2" {
		t.Errorf("page2: next_before = %q, want m2", page.NextBefore)
	}

	// tail page: before=m2 -> m1 only, no further cursor.
	w = historyGet("?limit=5&before=m2")
	if err := json.Unmarshal(w.Body.Bytes(), &page); err != nil {
		t.Fatalf("tail: decode: %v", err)
	}
	if len(page.Deliveries) != 1 || page.Deliveries[0]["message_id"] != "m1" {
		t.Fatalf("tail: deliveries = %v, want [m1]", page.Deliveries)
	}
	if page.NextBefore != "" {
		t.Errorf("tail: next_before = %q, want empty", page.NextBefore)
	}

	// limit default 20 + max clamp 100: 1000 must not error, returns all 5.
	w = historyGet("?limit=1000")
	if w.Code != http.StatusOK {
		t.Fatalf("limit=1000: status = %d (body %s)", w.Code, w.Body)
	}
	if err := json.Unmarshal(w.Body.Bytes(), &page); err != nil {
		t.Fatalf("limit=1000: decode: %v", err)
	}
	if len(page.Deliveries) != 5 {
		t.Errorf("limit=1000: len = %d, want 5 (clamped to 100, all records fit)", len(page.Deliveries))
	}

	// unknown cursor -> 400.
	w = historyGet("?before=nope")
	if w.Code != http.StatusBadRequest {
		t.Errorf("unknown cursor: status = %d, want 400 (body %s)", w.Code, w.Body)
	}

	// earlier_records_unavailable passes through from DeliveryHistory.
	seedHistory(t, sched, "hist-pruned", 3, true)
	req := httptest.NewRequest(http.MethodGet, "/api/v1/scheduler/jobs/hist-pruned/history", nil)
	req.SetPathValue("id", "hist-pruned")
	w = httptest.NewRecorder()
	s.handleSchedulerJobHistory(w, req)
	if err := json.Unmarshal(w.Body.Bytes(), &page); err != nil {
		t.Fatalf("pruned: decode: %v", err)
	}
	if !page.EarlierRecordsUnavailable {
		t.Errorf("pruned: earlier_records_unavailable = false, want true (DeliveryHistory.EarlierRecordsPruned)")
	}

	// unknown job -> 404 frozen envelope.
	req = httptest.NewRequest(http.MethodGet, "/api/v1/scheduler/jobs/ghost/history", nil)
	req.SetPathValue("id", "ghost")
	w = httptest.NewRecorder()
	s.handleSchedulerJobHistory(w, req)
	if w.Code != http.StatusNotFound {
		t.Fatalf("unknown job: status = %d, want 404", w.Code)
	}
	if !strings.Contains(w.Body.String(), "job not found: ghost") {
		t.Errorf("unknown job: body = %q, want 'job not found: ghost'", w.Body.String())
	}
}

// TestSchedulerGetJobHTTP pins the single-job {job, config} envelope, the
// C1/C4 forward-compat keys, and the 404 posture.
func TestSchedulerGetJobHTTP(t *testing.T) {
	s, sched := newSchedulerAPIFixture(t)

	// Agent job with C1/C4 fields set (target validation requires a
	// session id for kind=session).
	if _, err := sched.ScheduleConfig(scheduler.JobConfig{
		ID:       "detail-job",
		Name:     "detailed",
		Type:     scheduler.JobTypeAgent,
		Schedule: "0 0 1 1 *",
		Enabled:  true,
		AgentConfig: &scheduler.AgentJobConfig{
			Prompt:          "hello",
			TargetSessionID: "sess-9",
		},
		Target:           &scheduler.ScheduleTarget{Kind: scheduler.TargetKindSession, SessionID: "sess-9"},
		LastRunSessionID: "sess-9",
		FloorSeconds:     42,
	}); err != nil {
		t.Fatalf("ScheduleConfig(detail-job): %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/v1/scheduler/jobs/detail-job", nil)
	req.SetPathValue("id", "detail-job")
	w := httptest.NewRecorder()
	s.handleSchedulerGetJob(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("get: status = %d, want 200 (body %s)", w.Code, w.Body)
	}
	var body map[string]json.RawMessage
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("get: decode: %v", err)
	}
	if _, has := body["job"]; !has {
		t.Fatalf("get: envelope missing 'job': %s", w.Body)
	}
	cfgRaw, has := body["config"]
	if !has {
		t.Fatalf("get: envelope missing 'config': %s", w.Body)
	}
	// Forward-compat rule (C5 amendment): the whole JobConfig marshals —
	// C1/C4 fields present, plus delivery_history rides through even
	// though the HTTP layer never enumerates it.
	for _, key := range []string{`"target"`, `"last_run_session_id"`, `"floor_seconds"`} {
		if !strings.Contains(string(cfgRaw), key) {
			t.Errorf("config missing %s: %s", key, cfgRaw)
		}
	}
	if !strings.Contains(string(body["job"]), `"target"`) ||
		!strings.Contains(string(body["job"]), `"last_run_session_id"`) {
		t.Errorf("job view missing C1 keys: %s", body["job"])
	}

	// 404: unknown id.
	req = httptest.NewRequest(http.MethodGet, "/api/v1/scheduler/jobs/ghost", nil)
	req.SetPathValue("id", "ghost")
	w = httptest.NewRecorder()
	s.handleSchedulerGetJob(w, req)
	if w.Code != http.StatusNotFound {
		t.Fatalf("get unknown: status = %d, want 404", w.Code)
	}
	if !strings.Contains(w.Body.String(), "job not found: ghost") {
		t.Errorf("get unknown: body = %q, want 'job not found: ghost'", w.Body.String())
	}
}

// TestSchedulerListFields pins the list-route gains: additive C5 keys on
// items (type, target, config pass-through) while the original nine keys
// stay present; a legacy job without C1/C4 fields omits the new optional
// subkeys but still carries the full config pass-through.
func TestSchedulerListFields(t *testing.T) {
	s, sched := newSchedulerAPIFixture(t)
	seedHistory(t, sched, "list-shell", 2, false)
	if _, err := sched.ScheduleConfig(scheduler.JobConfig{
		ID:       "list-agent",
		Name:     "agenty",
		Type:     scheduler.JobTypeAgent,
		Schedule: "0 0 1 1 *",
		Enabled:  true,
		AgentConfig: &scheduler.AgentJobConfig{
			Prompt:          "hi",
			TargetSessionID: "sess-7",
		},
		Target:       &scheduler.ScheduleTarget{Kind: scheduler.TargetKindSession, SessionID: "sess-7"},
		FloorSeconds: 90,
	}); err != nil {
		t.Fatalf("ScheduleConfig(list-agent): %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/v1/scheduler/jobs", nil)
	w := httptest.NewRecorder()
	s.handleSchedulerListJobs(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("list: status = %d, want 200 (body %s)", w.Code, w.Body)
	}
	var out struct {
		Jobs  []map[string]json.RawMessage `json:"jobs"`
		Count int                          `json:"count"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatalf("list: decode: %v", err)
	}
	if len(out.Jobs) != 2 || out.Count != 2 {
		t.Fatalf("list: jobs = %d count = %d, want 2/2", len(out.Jobs), out.Count)
	}
	byID := map[string]map[string]json.RawMessage{}
	for _, j := range out.Jobs {
		var id string
		if err := json.Unmarshal(j["id"], &id); err != nil {
			t.Fatalf("list: decode id: %v", err)
		}
		byID[id] = j
	}
	for _, tc := range []struct{ id, wantType string }{
		{"list-shell", "shell"},
		{"list-agent", "agent"},
	} {
		id := tc.id
		item, has := byID[id]
		if !has {
			t.Fatalf("list: missing job %s", id)
		}
		// Original nine keys unchanged.
		for _, key := range []string{"id", "name", "schedule", "enabled", "run_count", "is_running"} {
			if _, has := item[key]; !has {
				t.Errorf("list[%s]: original key %q missing", id, key)
			}
		}
		// Additive keys.
		for _, key := range []string{"type", "config"} {
			if _, has := item[key]; !has {
				t.Errorf("list[%s]: additive key %q missing", id, key)
			}
		}
		if string(item["type"]) != `"`+tc.wantType+`"` {
			t.Errorf("list[%s]: type = %s, want %q (restored, not dropped)", id, item["type"], tc.wantType)
		}
	}
	agent := byID["list-agent"]
	if !strings.Contains(string(agent["target"]), `"kind":"session"`) {
		t.Errorf("list[list-agent]: target = %s, want kind=session", agent["target"])
	}
	if !strings.Contains(string(agent["config"]), `"floor_seconds":90`) {
		t.Errorf("list[list-agent]: config passthrough missing floor_seconds: %s", agent["config"])
	}
	shell := byID["list-shell"]
	// Legacy job: no C1/C4 values -> omitempty keys absent at the item
	// level (D2 byte-identity of the pre-existing keys).
	for _, key := range []string{"target", "floor_ends_at", "last_run_session_id"} {
		if _, has := shell[key]; has {
			t.Errorf("list[list-shell]: legacy job must omit %q, got %s", key, shell[key])
		}
	}
	if _, has := shell["config"]; !has {
		t.Errorf("list[list-shell]: config pass-through missing (forward-compat rule)")
	}
}

// TestSchedulerRoutesDispatch proves the three new mux registrations
// resolve through the real ServeMux (not just direct handler calls).
func TestSchedulerRoutesDispatch(t *testing.T) {
	s, sched := newSchedulerAPIFixture(t)
	addShellJob(t, sched, "mux-job")

	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/scheduler/jobs/{id}", s.handleSchedulerGetJob)
	mux.HandleFunc("POST /api/v1/scheduler/jobs/{id}/run", s.handleSchedulerRunJob)
	mux.HandleFunc("GET /api/v1/scheduler/jobs/{id}/history", s.handleSchedulerJobHistory)

	// A trailing-path route must not shadow the {id} route.
	req := httptest.NewRequest(http.MethodGet, "/api/v1/scheduler/jobs/mux-job", nil)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("GET single via mux: status = %d (body %s)", w.Code, w.Body)
	}
	if !strings.Contains(w.Body.String(), `"mux-job"`) {
		t.Fatalf("GET single via mux: body = %s", w.Body)
	}
	req = httptest.NewRequest(http.MethodGet, "/api/v1/scheduler/jobs/mux-job/history?limit=1", nil)
	w = httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("GET history via mux: status = %d (body %s)", w.Code, w.Body)
	}
	req = httptest.NewRequest(http.MethodPost, "/api/v1/scheduler/jobs/mux-job/run", nil)
	w = httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("POST run via mux: status = %d (body %s)", w.Code, w.Body)
	}
}

// TestSchedulerRunJobSchedulerNotRunningIs503 pins the A7 (bughunt
// 2026-12-27) status mapping: Scheduler.RunNow answers "scheduler not
// running" while the daemon is shutting down (or before Start), and the run
// route classified only "already running" / "delivery floor active" — so a
// retryable not-available condition surfaced as 500. It must map to 503.
//
// Non-vacuous by construction: before the fix this exact request answered 500
// (and logged an Error), so the == 503 assertion fails.
func TestSchedulerRunJobSchedulerNotRunningIs503(t *testing.T) {
	// A scheduler that was never started: RunNow's running gate refuses
	// every id before it ever consults the job table, exactly like the
	// shutdown path.
	sched, err := scheduler.NewScheduler(
		config.SchedulerConfig{Enabled: true},
		bus.New(bus.DefaultConfig(), slog.New(slog.DiscardHandler)),
		scheduler.WithDataDir(t.TempDir()),
		scheduler.WithLogger(slog.New(slog.DiscardHandler)),
	)
	if err != nil {
		t.Fatalf("NewScheduler: %v", err)
	}
	s := &Server{
		services: &services.ServiceRegistry{Scheduler: services.NewSchedulerService(sched)},
		logger:   discardLogger(),
	}

	req := httptest.NewRequest(http.MethodPost, "/api/v1/scheduler/jobs/any-job/run", nil)
	req.SetPathValue("id", "any-job")
	w := httptest.NewRecorder()
	s.handleSchedulerRunJob(w, req)

	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503 (body %s)", w.Code, w.Body)
	}
	if w.Code == http.StatusConflict {
		t.Fatalf("not-running must not be reported as a 409 state conflict")
	}
	var env struct {
		Success bool   `json:"success"`
		JobID   string `json:"job_id"`
		Error   string `json:"error"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode: %v (body %s)", err, w.Body)
	}
	if env.Success || env.JobID != "any-job" {
		t.Errorf("envelope = %+v, want success=false + job_id", env)
	}
	if !strings.Contains(env.Error, "scheduler not running") {
		t.Errorf("error = %q, want the verbatim RunNow text (inner message)", env.Error)
	}
}
