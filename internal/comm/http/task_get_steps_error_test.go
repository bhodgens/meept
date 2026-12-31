package http

// G-04 pin: the HTTP twin of task.get (GET /api/v1/tasks/{id}) surfaces a
// step-listing failure as steps_error on the JSON body, matching the RPC
// twin's setSteps, so the GUI can distinguish "no steps" from "read failed".

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/services"
	"github.com/bhodgens/meept/internal/task"
)

func TestHandleTaskGetStepListingFailureSetsStepsError(t *testing.T) {
	quiet := slog.New(slog.DiscardHandler)
	dir := t.TempDir()

	taskReg, err := task.NewRegistry(filepath.Join(dir, "tasks.db"), nil, quiet)
	if err != nil {
		t.Fatalf("task registry: %v", err)
	}
	t.Cleanup(func() {
		if cerr := taskReg.Close(); cerr != nil {
			t.Errorf("close task registry: %v", cerr)
		}
	})

	ctx := context.Background()
	tk, err := taskReg.Create(ctx, "steps-error-pin", "task get steps_error")
	if err != nil {
		t.Fatalf("Create task: %v", err)
	}

	reg, err := services.NewRegistry(services.Config{TaskRegistry: taskReg}, quiet)
	if err != nil {
		t.Fatalf("services.NewRegistry: %v", err)
	}
	srv := NewServer(ServerConfig{}, nil, nil, nil, reg, quiet)
	mux := http.NewServeMux()
	srv.setupRESTRoutes(mux)

	route := "/api/v1/tasks/" + tk.ID

	// Positive control: clean read has no steps_error.
	req := httptest.NewRequest(http.MethodGet, route, http.NoBody)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("clean GET status = %d, want 200: %s", w.Code, w.Body.String())
	}
	var clean map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &clean); err != nil {
		t.Fatalf("decode clean body: %v", err)
	}
	if v, has := clean["steps_error"]; has && v != "" && v != nil {
		t.Errorf("clean read steps_error = %v, want absent/empty", v)
	}

	// Break the step table so ListByTaskID fails while the task row loads.
	if _, err := taskReg.Store().DB().Exec(`ALTER TABLE task_steps RENAME TO task_steps_gone`); err != nil {
		t.Fatalf("rename task_steps: %v", err)
	}
	time.Sleep(1 * time.Millisecond) // keep the test linear if the store caches connections

	req = httptest.NewRequest(http.MethodGet, route, http.NoBody)
	w = httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("failed-steps GET status = %d, want 200 (task row still served): %s", w.Code, w.Body.String())
	}
	var degraded map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &degraded); err != nil {
		t.Fatalf("decode degraded body: %v", err)
	}
	stepsErr, _ := degraded["steps_error"].(string)
	if stepsErr == "" {
		t.Fatalf("degraded read steps_error is empty: %s", w.Body.String())
	}
	if _, hasSteps := degraded["steps"]; hasSteps {
		t.Errorf("degraded read carried steps alongside failure: %s", w.Body.String())
	}
	if degraded["id"] != tk.ID {
		t.Errorf("degraded read lost task id: %v, want %s", degraded["id"], tk.ID)
	}
}
