package task

// B-09 pin: task.get must let a client tell "no steps" from "the step read
// failed". A degraded listing rides the explicit steps_error wire field; a
// clean read carries steps and no steps_error.

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestTaskGetResponse_StepsErrorSurfacesReadFailure(t *testing.T) {
	tk := NewTask("b09-task", "task.get steps error")

	resp := &TaskGetResponse{Task: tk}
	resp.setSteps(nil, errors.New("step listing blew up"))

	if resp.StepsError != "step listing blew up" {
		t.Fatalf("StepsError = %q, want the listing failure text", resp.StepsError)
	}
	if resp.Steps != nil {
		t.Fatalf("Steps = %v, want nil on a failed read", resp.Steps)
	}

	raw, err := json.Marshal(resp)
	if err != nil {
		t.Fatalf("marshal response: %v", err)
	}
	var wire map[string]any
	if err := json.Unmarshal(raw, &wire); err != nil {
		t.Fatalf("unmarshal wire shape: %v", err)
	}
	if got, _ := wire["steps_error"].(string); got != "step listing blew up" {
		t.Fatalf("wire steps_error = %v, want the listing failure text (B-09)", wire["steps_error"])
	}

	// A clean read with a genuine empty step set carries neither steps nor
	// steps_error; a clean read with steps carries the steps only.
	empty := &TaskGetResponse{Task: tk}
	empty.setSteps(nil, nil)
	emptyRaw, err := json.Marshal(empty)
	if err != nil {
		t.Fatalf("marshal empty response: %v", err)
	}
	if strings.Contains(string(emptyRaw), "steps_error") {
		t.Fatalf("clean read carried steps_error: %s", emptyRaw)
	}
	if strings.Contains(string(emptyRaw), `"steps"`) {
		t.Fatalf("zero-step read carried a steps key: %s", emptyRaw)
	}

	withSteps := &TaskGetResponse{Task: tk}
	withSteps.setSteps([]*TaskStep{{ID: "step-1", TaskID: tk.ID}}, nil)
	if withSteps.StepsError != "" || len(withSteps.Steps) != 1 {
		t.Fatalf("clean read steps=%v steps_error=%q, want 1 step / empty error", withSteps.Steps, withSteps.StepsError)
	}
}
