package main

// R3-07 pin: `meept task get` surfaces task.get's steps_error instead of
// rendering a failed step listing as an empty step list.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/bhodgens/meept/internal/transport"
)

const sfStepsErrorTaskFixture = `{
  "id": "task-steps-err",
  "name": "steps error fixture",
  "state": "executing",
  "total_jobs": 1,
  "completed_jobs": 0,
  "failed_jobs": 0,
  "created_at": "2026-12-31T00:00:00Z",
  "updated_at": "2026-12-31T00:05:00Z",
  "steps_error": "steps db locked"
}`

type sfStepsErrorTaskClient struct{ transport.Client }

func (f *sfStepsErrorTaskClient) Close() error { return nil }

func (f *sfStepsErrorTaskClient) Call(method string, _ any) (json.RawMessage, error) {
	switch method {
	case "task.get":
		return json.RawMessage(sfStepsErrorTaskFixture), nil
	default:
		return nil, fmt.Errorf("unexpected RPC method %q", method)
	}
}

func TestTaskGetSurfacesStepsError(t *testing.T) {
	orig := taskGetConnectDaemon
	taskGetConnectDaemon = func() (transport.Client, error) { return &sfStepsErrorTaskClient{}, nil }
	t.Cleanup(func() { taskGetConnectDaemon = orig })

	cmd := newTaskGetCmd()
	var buf bytes.Buffer
	cmd.SetOut(&buf)
	cmd.SetErr(&buf)
	cmd.SetArgs([]string{"task-steps-err"})

	oldStdout := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("os.Pipe: %v", err)
	}
	os.Stdout = w
	execErr := cmd.Execute()
	_ = w.Close()
	os.Stdout = oldStdout
	piped, _ := io.ReadAll(r)
	_ = r.Close()
	out := buf.String() + string(piped)
	if execErr != nil {
		t.Fatalf("task get task-steps-err: %v (output: %s)", execErr, out)
	}
	lower := strings.ToLower(out)
	if !strings.Contains(lower, "steps unavailable") || !strings.Contains(lower, "steps db locked") {
		t.Errorf("task get output does not surface the steps_error:\n%s", out)
	}
}
