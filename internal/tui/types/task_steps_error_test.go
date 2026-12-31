package types

import (
	"encoding/json"
	"testing"
)

// R3-07 pin: task.get's explicit steps_error marker (G-04) is decoded into
// the TUI Task shape (both flat and embedded in TaskExtended) so a step
// listing failure is distinguishable from "no steps".
func TestTaskDecodesStepsError(t *testing.T) {
	payload := `{"id":"task-1","name":"t","state":"executing","created_at":"2026-12-31T00:00:00Z","updated_at":"2026-12-31T00:00:00Z","steps_error":"steps db locked"}`

	var flat Task
	if err := json.Unmarshal([]byte(payload), &flat); err != nil {
		t.Fatalf("decode Task: %v", err)
	}
	if flat.StepsError != "steps db locked" {
		t.Errorf("Task.StepsError = %q, want the listing failure text", flat.StepsError)
	}

	var ext TaskExtended
	if err := json.Unmarshal([]byte(payload), &ext); err != nil {
		t.Fatalf("decode TaskExtended: %v", err)
	}
	if ext.StepsError != "steps db locked" {
		t.Errorf("TaskExtended.StepsError = %q, want the listing failure text", ext.StepsError)
	}

	// A clean read carries no steps_error.
	var clean Task
	if err := json.Unmarshal([]byte(`{"id":"task-2","name":"t","state":"completed","created_at":"","updated_at":""}`), &clean); err != nil {
		t.Fatalf("decode clean Task: %v", err)
	}
	if clean.StepsError != "" {
		t.Errorf("clean Task.StepsError = %q, want empty", clean.StepsError)
	}
}
