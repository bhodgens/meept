package main

// Branch 06 test gate (00T-verify-tests.md): task evidence display in
// `meept task get` (contract C-F3 / feature F7c).
//
// RED intent: cmd/meept/task.go has no `taskGetConnectDaemon` dial seam and
// prints none of the persisted step evidence/claims/verdict/validation/
// unreviewed state or the strict-completion block reason; the task wire
// (types.Task / types.TaskStepView) carries none of these step fields yet.
// Fails RED on compile until leaf 03-task-evidence-surface lands (it adds the
// `taskGetConnectDaemon = connectDaemon` seam following the
// sessionListConnectDaemon pattern).
//
// Contract pinned here (C-F3):
//   meept task get <id> prints per-step Evidence[] (type/subject/value/
//   timestamp/source), Claims[], ReviewVerdict/ReviewReason/ReviewAt,
//   Validated/ValidationError, Unreviewed/unreviewed+waived state, and the
//   STRICT gate block reason when the task is blocked (strictCompletionBlock
//   equivalents). `--json` passes the task through with those step fields.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/bhodgens/meept/internal/transport"
	"github.com/bhodgens/meept/internal/tui/types"
)

// sfVerifyTaskStepsArr is the steps payload shared by the task.get fixture
// and the task.steps fixture. Step 1 is a reviewed-with-evidence step; step 2
// is an unreviewed, evidence-less completed step (HI-1 D1 strict block);
// step 3 is unreviewed+waived with evidence (audit stamp, not a block).
const sfVerifyTaskStepsArr = `[
  {
    "id": "step-1",
    "task_id": "task-ev",
    "description": "do the thing",
    "state": "completed",
    "sequence": 1,
    "evidence": [{
      "type": "file_exists",
      "subject": "/tmp/sf-verify/out.txt",
      "value": "sha256:deadbeef",
      "timestamp": "2026-12-28T10:00:00Z",
      "source": "write_file"
    }],
    "claims": ["wrote the output file"],
    "validated": false,
    "validation_error": "evidence hash mismatch: expected abc, got deadbeef",
    "review_verdict": "rejected",
    "review_reason": "missing test coverage for the new branch",
    "review_at": "2026-12-28T10:05:00Z"
  },
  {
    "id": "step-2",
    "task_id": "task-ev",
    "description": "second step",
    "state": "completed",
    "sequence": 2,
    "unreviewed": true
  },
  {
    "id": "step-3",
    "task_id": "task-ev",
    "description": "waived step",
    "state": "completed",
    "sequence": 3,
    "unreviewed": true,
    "review_waived": true,
    "evidence": [{
      "type": "file_hash",
      "subject": "/tmp/sf-verify/waived.go",
      "value": "sha256:1111",
      "timestamp": "2026-12-28T10:00:00Z",
      "source": "edit_file"
    }]
  }
]`

const sfVerifyTaskStepsJSON = `{"steps": ` + sfVerifyTaskStepsArr + `}`

const sfVerifyTaskFixtureJSON = `{
  "id": "task-ev",
  "name": "evidence fixture",
  "description": "task evidence display fixture",
  "state": "awaiting_approval",
  "total_jobs": 3,
  "completed_jobs": 3,
  "failed_jobs": 0,
  "created_at": "2026-12-28T10:00:00Z",
  "updated_at": "2026-12-28T10:06:00Z",
  "steps": ` + sfVerifyTaskStepsArr + `
}`

// sfVerifyTaskClient is a fake transport.Client that answers GetTask / Call /
// ListTaskSteps from the JSON fixture, so the CLI decodes the same wire shape
// a live daemon would send.
type sfVerifyTaskClient struct {
	transport.Client
}

func (f *sfVerifyTaskClient) Close() error { return nil }

func (f *sfVerifyTaskClient) GetTask(taskID string) (*types.Task, error) {
	if taskID != "task-ev" {
		return nil, fmt.Errorf("unexpected task id %q", taskID)
	}
	var task types.Task
	if err := json.Unmarshal([]byte(sfVerifyTaskFixtureJSON), &task); err != nil {
		return nil, fmt.Errorf("decode task fixture: %w", err)
	}
	return &task, nil
}

func (f *sfVerifyTaskClient) Call(method string, _ any) (json.RawMessage, error) {
	switch method {
	case "task.get":
		return json.RawMessage(sfVerifyTaskFixtureJSON), nil
	case "task.steps":
		return json.RawMessage(sfVerifyTaskStepsJSON), nil
	default:
		return nil, fmt.Errorf("unexpected RPC method %q", method)
	}
}

func (f *sfVerifyTaskClient) ListTaskSteps(taskID string) (*types.TaskStepsResponse, error) {
	if taskID != "task-ev" {
		return nil, fmt.Errorf("unexpected task id %q", taskID)
	}
	var resp types.TaskStepsResponse
	if err := json.Unmarshal([]byte(sfVerifyTaskStepsJSON), &resp); err != nil {
		return nil, fmt.Errorf("decode steps fixture: %w", err)
	}
	return &resp, nil
}

// sfVerifyExecTaskGet runs a fresh `task get` command over the fake client,
// capturing both cobra's output writer and raw os.Stdout (task.go prints via
// fmt.Printf).
func sfVerifyExecTaskGet(t *testing.T, args ...string) (string, error) {
	t.Helper()
	orig := taskGetConnectDaemon
	taskGetConnectDaemon = func() (transport.Client, error) { return &sfVerifyTaskClient{}, nil }
	t.Cleanup(func() { taskGetConnectDaemon = orig })

	cmd := newTaskGetCmd()
	var buf bytes.Buffer
	cmd.SetOut(&buf)
	cmd.SetErr(&buf)
	cmd.SetArgs(args)

	oldStdout := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("sfVerify: os.Pipe: %v", err)
	}
	os.Stdout = w
	execErr := cmd.Execute()
	_ = w.Close()
	os.Stdout = oldStdout
	piped, _ := io.ReadAll(r)
	_ = r.Close()
	return buf.String() + string(piped), execErr
}

func sfVerifyMustContain(t *testing.T, label, out string, wants ...string) {
	t.Helper()
	lower := strings.ToLower(out)
	for _, want := range wants {
		if !strings.Contains(lower, strings.ToLower(want)) {
			t.Errorf("%s output missing %q\noutput:\n%s", label, want, out)
		}
	}
}

// TestGateTaskEvidenceDisplay pins the C-F3 human display: evidence rows
// (type/subject/value/timestamp/source), claims, review verdict/reason/at,
// validation error, unreviewed and waived markers, and the strict block
// reason for the unreviewed evidence-less step.
func TestGateTaskEvidenceDisplay(t *testing.T) {
	out, err := sfVerifyExecTaskGet(t, "task-ev")
	if err != nil {
		t.Fatalf("task get task-ev: %v (output: %s)", err, out)
	}
	sfVerifyMustContain(t, "task get",
		out,
		// steps
		"step-1", "step-2", "step-3",
		// evidence type/subject/value/source
		"file_exists", "/tmp/sf-verify/out.txt", "sha256:deadbeef", "write_file",
		// claims
		"wrote the output file",
		// review verdict/reason
		"rejected", "missing test coverage for the new branch",
		// validation error
		"evidence hash mismatch: expected abc, got deadbeef",
		// unreviewed + waived state
		"unreviewed", "waived",
	)
	// Block reason (strictCompletionBlock D1: step-2 is unreviewed,
	// successfully terminal, and carries zero evidence rows). Wording is not
	// pinned, but the line must surface the block/strict condition and name
	// the evidence-less unreviewed cause.
	lower := strings.ToLower(out)
	if !strings.Contains(lower, "block") && !strings.Contains(lower, "strict") {
		t.Errorf("task get output has no block/strict reason for parked task:\n%s", out)
	}
	if !strings.Contains(lower, "evidence") {
		t.Errorf("task get output does not mention evidence in the block reason:\n%s", out)
	}
}

// TestGateTaskEvidenceJSON pins the C-F3 wire fields on `task get --json`:
// steps carry evidence, claims, review_verdict/review_reason, validated,
// validation_error, unreviewed, review_waived.
func TestGateTaskEvidenceJSON(t *testing.T) {
	cmd := newTaskGetCmd()
	if cmd.Flags().Lookup("json") == nil && cmd.InheritedFlags().Lookup("json") == nil {
		t.Fatalf("RED: `task get` has no --json flag (C-F3)")
	}

	out, err := sfVerifyExecTaskGet(t, "task-ev", "--json")
	if err != nil {
		t.Fatalf("task get task-ev --json: %v (output: %s)", err, out)
	}
	var top map[string]any
	if uerr := json.Unmarshal([]byte(out), &top); uerr != nil {
		t.Fatalf("task get --json output is not JSON: %v\noutput:\n%s", uerr, out)
	}
	// Accept either the raw task object or a {task: {...}} envelope.
	taskObj := top
	if _, ok := top["steps"]; !ok {
		if inner, ok := top["task"].(map[string]any); ok {
			taskObj = inner
		}
	}
	stepsRaw, ok := taskObj["steps"].([]any)
	if !ok || len(stepsRaw) < 3 {
		t.Fatalf("task get --json missing steps array (len>=3): %s", out)
	}
	stepOf := func(id string) map[string]any {
		for _, s := range stepsRaw {
			m, ok := s.(map[string]any)
			if ok && m["id"] == id {
				return m
			}
		}
		t.Fatalf("task get --json missing step %s: %s", id, out)
		return nil
	}

	s1 := stepOf("step-1")
	ev, ok := s1["evidence"].([]any)
	if !ok || len(ev) != 1 {
		t.Errorf("step-1 evidence not on wire: %v", s1["evidence"])
	} else if ev0, ok := ev[0].(map[string]any); !ok {
		t.Errorf("step-1 evidence[0] not an object: %v", ev[0])
	} else {
		for _, key := range []string{"type", "subject", "value", "timestamp", "source"} {
			if _, ok := ev0[key]; !ok {
				t.Errorf("step-1 evidence[0] missing %q: %v", key, ev0)
			}
		}
	}
	claims, ok := s1["claims"].([]any)
	if !ok || len(claims) != 1 || claims[0] != "wrote the output file" {
		t.Errorf("step-1 claims not on wire: %v", s1["claims"])
	}
	if s1["review_verdict"] != "rejected" {
		t.Errorf("step-1 review_verdict = %v, want rejected", s1["review_verdict"])
	}
	if s1["review_reason"] != "missing test coverage for the new branch" {
		t.Errorf("step-1 review_reason = %v", s1["review_reason"])
	}
	if s1["validation_error"] != "evidence hash mismatch: expected abc, got deadbeef" {
		t.Errorf("step-1 validation_error = %v", s1["validation_error"])
	}
	if _, ok := s1["validated"]; !ok {
		t.Errorf("step-1 validated missing from wire: %v", s1)
	}

	s2 := stepOf("step-2")
	if unrev, _ := s2["unreviewed"].(bool); !unrev {
		t.Errorf("step-2 unreviewed = %v, want true", s2["unreviewed"])
	}
	s3 := stepOf("step-3")
	if waived, _ := s3["review_waived"].(bool); !waived {
		t.Errorf("step-3 review_waived = %v, want true", s3["review_waived"])
	}
}

// Compile-time guard that the fake still satisfies the transport Client
// contract used by the command's dial seam.
var _ transport.Client = (*sfVerifyTaskClient)(nil)
