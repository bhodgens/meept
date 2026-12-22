package agent

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/internal/tools"
	security "github.com/bhodgens/meept/pkg/security"
)

// countingWriteTool is a file_write stand-in that counts real executions
// (the e2e "counting stub" at the executor seam).
type countingWriteTool struct {
	tools.ToolDefaults
	executions atomic.Int64
}

func (t *countingWriteTool) Name() string        { return "file_write" }
func (t *countingWriteTool) Category() string    { return "filesystem" }
func (t *countingWriteTool) Description() string { return "counting write stub" }
func (t *countingWriteTool) Parameters() llm.FunctionParameters {
	return llm.FunctionParameters{
		Type: "object",
		Properties: map[string]llm.ParameterProperty{
			"path":    {Type: "string"},
			"content": {Type: "string"},
		},
		Required: []string{"path", "content"},
	}
}
func (t *countingWriteTool) Execute(ctx context.Context, args map[string]any) (any, error) {
	t.executions.Add(1)
	// Actually write so the call is a REAL side effect.
	path, _ := args["path"].(string)
	content, _ := args["content"].(string)
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		return tools.NewErrorResult("write failed: " + err.Error()), nil
	}
	return tools.NewSuccessResult(map[string]any{"written": path}), nil
}

func (t *countingWriteTool) IsReadOnly(map[string]any) bool { return false }

// countingReplyTool is the messaging-shaped stand-in.
type countingReplyTool struct {
	tools.ToolDefaults
	executions atomic.Int64
}

func (t *countingReplyTool) Name() string        { return "reply_to_user" }
func (t *countingReplyTool) Category() string    { return "agent" }
func (t *countingReplyTool) Description() string { return "counting reply stub" }
func (t *countingReplyTool) Parameters() llm.FunctionParameters {
	return llm.FunctionParameters{
		Type: "object",
		Properties: map[string]llm.ParameterProperty{
			"text": {Type: "string"},
		},
		Required: []string{"text"},
	}
}
func (t *countingReplyTool) Execute(ctx context.Context, args map[string]any) (any, error) {
	t.executions.Add(1)
	return tools.NewSuccessResult(map[string]any{"ack": true}), nil
}

func (t *countingReplyTool) IsReadOnly(map[string]any) bool { return false }

// idemTestRegistry satisfies ToolRegistry for the executor.
type idemTestRegistry struct {
	tools map[string]tools.Tool
}

func (r *idemTestRegistry) Get(name string) tools.Tool { return r.tools[name] }
func (r *idemTestRegistry) List() []tools.Tool {
	out := make([]tools.Tool, 0, len(r.tools))
	for _, v := range r.tools {
		out = append(out, v)
	}
	return out
}
func (r *idemTestRegistry) GetDefinitions() []llm.ToolDefinition { return nil }

// newIdemExecutor builds an executor with the idempotency layer armed and
// the same permissive permission checker the executor tests use (the
// layer sits AFTER authorization; here we test the dedupe, not the deny
// path).
func newIdemExecutor(t *testing.T, reg *idemTestRegistry, idem *ToolIdempotency) *Executor {
	t.Helper()
	perm := security.NewPermissionChecker(security.Config{})
	if perm == nil {
		t.Skip("permissive permission checker unavailable in this build")
	}
	return NewExecutor(reg, perm, WithExecutorIdempotency(idem))
}

// TestExecuteIdempotentFileWriteReplaysOnce pins the full executor
// dispatch: two IDENTICAL file_write calls (same scope, same args) as a
// retried turn would re-deliver -> exactly ONE real execution; the
// second result replays the recorded outcome with idempotent_replay=true.
func TestExecuteIdempotentFileWriteReplaysOnce(t *testing.T) {
	store := newTestIdempotencyStore(t)
	idem := NewToolIdempotency(store, ToolIdempotencyConfig{}, nil)
	idem.SetScopeProvider(func() string { return "task-exec-1" })

	write := &countingWriteTool{}
	reg := &idemTestRegistry{tools: map[string]tools.Tool{"file_write": write}}
	exec := newIdemExecutor(t, reg, idem)

	target := filepath.Join(t.TempDir(), "out.txt")
	argsJSON := `{"path":"` + target + `","content":"payload"}`

	res1 := exec.Execute(context.Background(), llm.ToolCall{
		ID:       "call-a",
		Function: llm.ToolCallFunction{Name: "file_write", Arguments: argsJSON},
	})
	if res1 == nil || !res1.Success {
		t.Fatalf("first execution must succeed, got %+v (err=%q)", res1, resultErr(res1))
	}
	if res1.Cached {
		t.Fatal("first execution must not be marked cached")
	}
	if n := write.executions.Load(); n != 1 {
		t.Fatalf("first dispatch must execute exactly once, got %d", n)
	}

	// The retried turn re-delivers the identical call (new call ID).
	res2 := exec.Execute(context.Background(), llm.ToolCall{
		ID:       "call-b",
		Function: llm.ToolCallFunction{Name: "file_write", Arguments: argsJSON},
	})
	if res2 == nil || !res2.Success {
		t.Fatalf("replay must preserve success, got %+v (err=%q)", res2, resultErr(res2))
	}
	if n := write.executions.Load(); n != 1 {
		t.Fatalf("RE-EXECUTION DETECTED: counting stub ran %d times (want 1)", n)
	}
	if !res2.Cached {
		t.Fatal("replay must be marked cached")
	}
	m, ok := res2.Result.(map[string]any)
	if !ok || m["idempotent_replay"] != true {
		t.Fatalf("replay envelope must carry idempotent_replay=true, got %#v", res2.Result)
	}
	if res2.ToolCallID != "call-b" {
		t.Fatalf("replay must carry the LIVE call id, got %q", res2.ToolCallID)
	}
}

// TestExecuteIdempotentReplyToUserReplaysOnce pins the messaging-shaped
// tool end to end through the executor dispatch path.
func TestExecuteIdempotentReplyToUserReplaysOnce(t *testing.T) {
	store := newTestIdempotencyStore(t)
	idem := NewToolIdempotency(store, ToolIdempotencyConfig{}, nil)
	idem.SetScopeProvider(func() string { return "task-exec-2" })

	reply := &countingReplyTool{}
	reg := &idemTestRegistry{tools: map[string]tools.Tool{"reply_to_user": reply}}
	exec := newIdemExecutor(t, reg, idem)

	const argsJSON = `{"text":"status update"}`

	res1 := exec.Execute(context.Background(), llm.ToolCall{
		ID:       "call-r1",
		Function: llm.ToolCallFunction{Name: "reply_to_user", Arguments: argsJSON},
	})
	if res1 == nil || !res1.Success {
		t.Fatalf("first reply must succeed, got %+v (err=%q)", res1, resultErr(res1))
	}

	res2 := exec.Execute(context.Background(), llm.ToolCall{
		ID:       "call-r2",
		Function: llm.ToolCallFunction{Name: "reply_to_user", Arguments: argsJSON},
	})
	if res2 == nil || !res2.Success {
		t.Fatalf("replayed reply must succeed, got %+v (err=%q)", res2, resultErr(res2))
	}
	if n := reply.executions.Load(); n != 1 {
		t.Fatalf("RE-EXECUTION DETECTED: messaging stub ran %d times (want 1)", n)
	}
	if m, ok := res2.Result.(map[string]any); !ok || m["idempotent_replay"] != true {
		t.Fatalf("messaging replay must be stamped, got %#v", res2.Result)
	}
}

// TestExecuteIdempotencyFlagOffKeepsLegacy pins the opt-in rule: a nil
// layer (flag off) never dedupes — the identical second call re-executes
// (byte-identical legacy behavior).
func TestExecuteIdempotencyFlagOffKeepsLegacy(t *testing.T) {
	write := &countingWriteTool{}
	reg := &idemTestRegistry{tools: map[string]tools.Tool{"file_write": write}}
	exec := newIdemExecutor(t, reg, nil) // no idempotency layer

	target := filepath.Join(t.TempDir(), "out.txt")
	argsJSON := `{"path":"` + target + `","content":"payload"}`
	exec.Execute(context.Background(), llm.ToolCall{
		ID:       "call-a",
		Function: llm.ToolCallFunction{Name: "file_write", Arguments: argsJSON},
	})
	exec.Execute(context.Background(), llm.ToolCall{
		ID:       "call-b",
		Function: llm.ToolCallFunction{Name: "file_write", Arguments: argsJSON},
	})
	if n := write.executions.Load(); n != 2 {
		t.Fatalf("flag-off must keep legacy double execution, got %d runs", n)
	}
}

// TestExecuteIdempotencyDifferentArgsExecuteFresh guards over-dedup: the
// same scope with DIFFERENT args executes both times.
func TestExecuteIdempotencyDifferentArgsExecuteFresh(t *testing.T) {
	store := newTestIdempotencyStore(t)
	idem := NewToolIdempotency(store, ToolIdempotencyConfig{}, nil)
	idem.SetScopeProvider(func() string { return "task-exec-3" })

	write := &countingWriteTool{}
	reg := &idemTestRegistry{tools: map[string]tools.Tool{"file_write": write}}
	exec := newIdemExecutor(t, reg, idem)

	dir := t.TempDir()
	exec.Execute(context.Background(), llm.ToolCall{
		ID: "call-a",
		Function: llm.ToolCallFunction{Name: "file_write",
			Arguments: `{"path":"` + filepath.Join(dir, "a.txt") + `","content":"one"}`},
	})
	exec.Execute(context.Background(), llm.ToolCall{
		ID: "call-b",
		Function: llm.ToolCallFunction{Name: "file_write",
			Arguments: `{"path":"` + filepath.Join(dir, "b.txt") + `","content":"two"}`},
	})
	if n := write.executions.Load(); n != 2 {
		t.Fatalf("different args must each execute, got %d runs", n)
	}
}

func resultErr(r *ExecutionResult) string {
	if r == nil {
		return "<nil result>"
	}
	return r.Error
}

var _ = strings.TrimSpace // keep import if assertions evolve
