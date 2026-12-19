// Package builtin provides built-in tool implementations for meept.
package builtin

import (
	"context"
	"fmt"
	"strings"

	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/internal/task"
	"github.com/bhodgens/meept/internal/tools"
)

// TaskCreateTool creates a new task.
type TaskCreateTool struct {
	tools.ToolDefaults
	store *task.Store
}

// NewTaskCreateTool creates a new task creation tool.
func NewTaskCreateTool(store *task.Store) *TaskCreateTool {
	return &TaskCreateTool{store: store}
}

func (t *TaskCreateTool) Name() string { return "task_create" }

func (t *TaskCreateTool) Category() string { return "tasks" }

func (t *TaskCreateTool) Description() string {
	return "Create a new task for tracking work. Tasks are used for multi-step workflows, coordinating between agents, and maintaining context across conversations."
}

func (t *TaskCreateTool) Parameters() llm.FunctionParameters {
	return llm.FunctionParameters{
		Type: schemaTypeObject,
		Properties: map[string]llm.ParameterProperty{
			schemaPropName: {
				Type:        schemaTypeString,
				Description: "Short descriptive name for the task.",
			},
			schemaPropDescription: {
				Type:        schemaTypeString,
				Description: "Detailed description of what the task involves.",
			},
			"project_dir": {
				Type:        schemaTypeString,
				Description: "Optional project directory path for context.",
			},
			"context_query": {
				Type:        schemaTypeString,
				Description: "Optional query for auto-searching relevant memory context.",
			},
			"memory_refs": {
				Type:        "array",
				Description: "Optional array of memory IDs to attach as context.",
			},
		},
		Required: []string{schemaPropName},
	}
}

func (t *TaskCreateTool) Execute(ctx context.Context, args map[string]any) (any, error) {
	if t.store == nil {
		return nil, fmt.Errorf("task store not configured")
	}

	name, _ := args[schemaPropName].(string)
	// TrimSpace: a whitespace-only name previously PASSED this check and
	// created a task named "  " — a silent no-op the 2026-09-18 boundary
	// sweep caught (the registry gate rejects "  " as "empty", but the
	// hand-rolled check is defense-in-depth and must agree).
	if strings.TrimSpace(name) == "" {
		return nil, fmt.Errorf("name is required")
	}

	description, _ := args["description"].(string)

	newTask := task.NewTask(name, description)

	// Apply optional fields
	if projectDir, ok := args["project_dir"].(string); ok && projectDir != "" {
		newTask.WithProjectDir(projectDir)
	}

	if contextQuery, ok := args["context_query"].(string); ok && contextQuery != "" {
		newTask.WithContextQuery(contextQuery)
	}

	if memRefs, ok := args["memory_refs"].([]any); ok {
		refs := make([]string, 0, len(memRefs))
		for _, r := range memRefs {
			if ref, ok := r.(string); ok {
				refs = append(refs, ref)
			}
		}
		if len(refs) > 0 {
			newTask.WithMemoryRefs(refs)
		}
	}

	if err := t.store.Create(newTask); err != nil {
		return nil, fmt.Errorf("failed to create task: %w", err)
	}

	return map[string]any{
		"success":             true,
		"task_id":             newTask.ID,
		schemaPropName:        newTask.Name,
		schemaPropState:       string(newTask.State),
		schemaPropDescription: newTask.Description,
	}, nil
}

// TaskGetTool retrieves a task by ID.
type TaskGetTool struct {
	tools.ToolDefaults
	store *task.Store
}

// NewTaskGetTool creates a new task retrieval tool.
func NewTaskGetTool(store *task.Store) *TaskGetTool {
	return &TaskGetTool{store: store}
}

func (t *TaskGetTool) Name() string { return "task_get" }

func (t *TaskGetTool) Category() string { return "tasks" }

func (t *TaskGetTool) Description() string {
	return "Get detailed information about a specific task by its ID. task_id (required): the task identifier, e.g. from task_list output. Calling task_get with no arguments always fails."
}

func (t *TaskGetTool) Parameters() llm.FunctionParameters {
	return llm.FunctionParameters{
		Type: schemaTypeObject,
		Properties: map[string]llm.ParameterProperty{
			"task_id": {
				Type:        schemaTypeString,
				Description: "The task identifier to retrieve, e.g. from task_list output.",
			},
		},
		Required: []string{"task_id"},
	}
}

func (t *TaskGetTool) Execute(ctx context.Context, args map[string]any) (any, error) {
	if t.store == nil {
		return nil, fmt.Errorf("task store not configured")
	}

	id, _ := args["task_id"].(string)
	if id == "" {
		// Tolerate the legacy "id" argument name from callers predating the
		// task_id rename (the planner's no-arg calls were the F-C6 symptom).
		id, _ = args["id"].(string)
	}
	if id == "" {
		return nil, fmt.Errorf("task_id is required; pass the task identifier, e.g. from task_list output")
	}

	taskObj, err := t.store.GetByID(id)
	if err != nil {
		return nil, fmt.Errorf("failed to get task: %w", err)
	}
	if taskObj == nil {
		return nil, fmt.Errorf("task not found: %s", id)
	}

	return map[string]any{
		"id":                  taskObj.ID,
		schemaPropName:        taskObj.Name,
		schemaPropDescription: taskObj.Description,
		schemaPropState:       string(taskObj.State),
		"project_dir":         taskObj.ProjectDir,
		"total_jobs":          taskObj.TotalJobs,
		"completed_jobs":      taskObj.CompletedJobs,
		"failed_jobs":         taskObj.FailedJobs,
		"progress":            taskObj.Progress(),
		"linked_sessions":     taskObj.LinkedSessions,
		"memory_refs":         taskObj.MemoryRefs,
		"context_query":       taskObj.ContextQuery,
		"assigned_agent":      taskObj.AssignedAgent,
		"created_at":          taskObj.CreatedAt.Format("2006-01-02T15:04:05Z"),
		"updated_at":          taskObj.UpdatedAt.Format("2006-01-02T15:04:05Z"),
	}, nil
}

// TaskListTool lists tasks.
type TaskListTool struct {
	tools.ToolDefaults
	store *task.Store
}

// NewTaskListTool creates a new task list tool.
func NewTaskListTool(store *task.Store) *TaskListTool {
	return &TaskListTool{store: store}
}

func (t *TaskListTool) Name() string { return "task_list" }

func (t *TaskListTool) Category() string { return "tasks" }

func (t *TaskListTool) Description() string {
	return "List tasks, optionally filtered by state. Returns task summaries ordered by most recently updated."
}

func (t *TaskListTool) Parameters() llm.FunctionParameters {
	return llm.FunctionParameters{
		Type: schemaTypeObject,
		Properties: map[string]llm.ParameterProperty{
			schemaPropState: {
				Type:        schemaTypeString,
				Description: "Optional state filter: pending, planning, executing, testing, blocked, completed, failed, cancelled.",
				Enum:        []string{"pending", "planning", "executing", "testing", "blocked", "completed", "failed", "cancelled", ""},
			},
			schemaPropLimit: {
				Type:        schemaTypeInteger,
				Description: "Maximum number of tasks to return (default 20, max 100).",
			},
			"active_only": {
				Type:        schemaTypeBoolean,
				Description: "If true, only return active (non-terminal) tasks.",
			},
		},
		Required: []string{},
	}
}

func (t *TaskListTool) Execute(ctx context.Context, args map[string]any) (any, error) {
	if t.store == nil {
		return nil, fmt.Errorf("task store not configured")
	}

	limit := 20
	if l, ok := args["limit"].(float64); ok && l > 0 {
		limit = min(int(l), 100)
	}

	activeOnly, _ := args["active_only"].(bool)

	var tasks []*task.Task
	var err error

	if activeOnly {
		tasks, err = t.store.ListActive()
	} else if stateStr, ok := args["state"].(string); ok && stateStr != "" {
		state := task.TaskState(stateStr)
		tasks, err = t.store.List(&state, limit)
	} else {
		tasks, err = t.store.List(nil, limit)
	}

	if err != nil {
		return nil, fmt.Errorf("failed to list tasks: %w", err)
	}

	// Format results
	formatted := make([]map[string]any, 0, len(tasks))
	for _, taskObj := range tasks {
		formatted = append(formatted, map[string]any{
			"id":            taskObj.ID,
			schemaPropName:  taskObj.Name,
			schemaPropState: string(taskObj.State),
			"progress":      taskObj.Progress(),
			"updated_at":    taskObj.UpdatedAt.Format("2006-01-02T15:04:05Z"),
		})
	}

	return map[string]any{
		"tasks":         formatted,
		schemaPropCount: len(formatted),
	}, nil
}

// TaskUpdateTool updates an existing task.
type TaskUpdateTool struct {
	tools.ToolDefaults
	store *task.Store
}

// NewTaskUpdateTool creates a new task update tool.
func NewTaskUpdateTool(store *task.Store) *TaskUpdateTool {
	return &TaskUpdateTool{store: store}
}

func (t *TaskUpdateTool) Name() string { return "task_update" }

func (t *TaskUpdateTool) Category() string { return "tasks" }

func (t *TaskUpdateTool) Description() string {
	return "Update fields of an existing task. Use this to change task state, description, or add memory references."
}

func (t *TaskUpdateTool) Parameters() llm.FunctionParameters {
	return llm.FunctionParameters{
		Type: schemaTypeObject,
		Properties: map[string]llm.ParameterProperty{
			"id": {
				Type:        schemaTypeString,
				Description: "The task ID to update.",
			},
			schemaPropName: {
				Type:        schemaTypeString,
				Description: "New name for the task.",
			},
			schemaPropDescription: {
				Type:        schemaTypeString,
				Description: "New description for the task.",
			},
			schemaPropState: {
				Type:        schemaTypeString,
				Description: "New state: pending, planning, executing, testing, blocked, completed, failed, cancelled.",
				Enum:        []string{"pending", "planning", "executing", "testing", "blocked", "completed", "failed", "cancelled"},
			},
			"add_memory_ref": {
				Type:        schemaTypeString,
				Description: "Add a memory ID reference to the task.",
			},
			"context_query": {
				Type:        schemaTypeString,
				Description: "Set the context query for auto-search.",
			},
			"assigned_agent": {
				Type:        schemaTypeString,
				Description: "Assign the task to a specific agent.",
			},
		},
		Required: []string{"id"},
	}
}

func (t *TaskUpdateTool) Execute(ctx context.Context, args map[string]any) (any, error) {
	if t.store == nil {
		return nil, fmt.Errorf("task store not configured")
	}

	id, _ := args["id"].(string)
	if id == "" {
		return nil, fmt.Errorf("task id is required")
	}

	taskObj, err := t.store.GetByID(id)
	if err != nil {
		return nil, fmt.Errorf("failed to get task: %w", err)
	}
	if taskObj == nil {
		return nil, fmt.Errorf("task not found: %s", id)
	}

	// Apply updates
	if name, ok := args[schemaPropName].(string); ok && name != "" {
		taskObj.Name = name
	}

	if description, ok := args["description"].(string); ok {
		taskObj.Description = description
	}

	if stateStr, ok := args["state"].(string); ok && stateStr != "" {
		// M-1 (bughunt 2026-11-14 round 2): this was a raw
		// SetState(task.TaskState(stateStr)) — an agent-executed tool could
		// write ANY string as state with no validity or transition check.
		// Validate the enum value, then enforce the taskTransitions edge.
		if !task.ValidTaskState(task.TaskState(stateStr)) {
			return nil, fmt.Errorf("invalid task state %q: must be one of pending, planning, awaiting_approval, executing, testing, blocked, completed, failed, rejected, cancelled", stateStr)
		}
		if err := taskObj.SetStateChecked(task.TaskState(stateStr)); err != nil {
			return nil, fmt.Errorf("invalid task state transition: %w (allowed transitions: pending -> planning/awaiting_approval/executing/blocked/cancelled; planning -> awaiting_approval/executing/testing/blocked/cancelled/failed; awaiting_approval -> executing/testing/cancelled/failed/rejected; executing -> testing/completed/failed/rejected/cancelled/awaiting_approval; testing -> completed/failed/rejected/cancelled/executing; blocked -> executing/cancelled/failed; completed -> executing (evaluator reopen only))", err)
		}
	}

	if memRef, ok := args["add_memory_ref"].(string); ok && memRef != "" {
		taskObj.AddMemoryRef(memRef)
	}

	if contextQuery, ok := args["context_query"].(string); ok {
		taskObj.ContextQuery = contextQuery
	}

	if assignedAgent, ok := args["assigned_agent"].(string); ok {
		taskObj.AssignedAgent = assignedAgent
	}

	if err := t.store.Update(taskObj); err != nil {
		return nil, fmt.Errorf("failed to update task: %w", err)
	}

	return map[string]any{
		"success":       true,
		"task_id":       taskObj.ID,
		schemaPropName:  taskObj.Name,
		schemaPropState: string(taskObj.State),
	}, nil
}

// TaskSummarizeTool produces an LLM summary of a task's current state.
type TaskSummarizeTool struct {
	tools.ToolDefaults
	store   *task.Store
	chatter llm.Chatter
}

// NewTaskSummarizeTool creates a task summarize tool. Returns nil if chatter is nil.
func NewTaskSummarizeTool(chatter llm.Chatter) *TaskSummarizeTool {
	if chatter == nil {
		return nil
	}
	return &TaskSummarizeTool{chatter: chatter}
}

// SetStore injects the task store (optional; summarize needs a store to load tasks).
func (t *TaskSummarizeTool) SetStore(store *task.Store) {
	if store != nil {
		t.store = store
	}
}

func (t *TaskSummarizeTool) Name() string { return "task_summarize" }

func (t *TaskSummarizeTool) Category() string { return "tasks" }

func (t *TaskSummarizeTool) Description() string {
	return "Summarize a task's state, progress, and next steps using the configured LLM."
}

func (t *TaskSummarizeTool) Parameters() llm.FunctionParameters {
	return llm.FunctionParameters{
		Type: schemaTypeObject,
		Properties: map[string]llm.ParameterProperty{
			"id": {
				Type:        schemaTypeString,
				Description: "The task ID to summarize.",
			},
		},
		Required: []string{"id"},
	}
}

func (t *TaskSummarizeTool) Execute(ctx context.Context, args map[string]any) (any, error) {
	if t == nil || t.chatter == nil {
		return nil, fmt.Errorf("task summarizer not configured")
	}
	id, _ := args["id"].(string)
	if id == "" {
		return nil, fmt.Errorf("task id is required")
	}

	var taskObj *task.Task
	if t.store != nil {
		var err error
		taskObj, err = t.store.GetByID(id)
		if err != nil {
			return nil, fmt.Errorf("failed to get task: %w", err)
		}
		if taskObj == nil {
			return nil, fmt.Errorf("task not found: %s", id)
		}
	} else {
		// Store not wired: still produce a minimal summary request context.
		taskObj = &task.Task{ID: id, Name: id}
	}

	prompt := fmt.Sprintf(
		"Summarize this task briefly (status, progress, next steps):\n"+
			"id: %s\nname: %s\ndescription: %s\nstate: %s\njobs: %d/%d completed, %d failed\nagent: %s\n",
		taskObj.ID, taskObj.Name, taskObj.Description, taskObj.State,
		taskObj.CompletedJobs, taskObj.TotalJobs, taskObj.FailedJobs, taskObj.AssignedAgent,
	)
	resp, err := t.chatter.Chat(ctx, []llm.ChatMessage{
		{Role: llm.RoleUser, Content: prompt},
	})
	if err != nil {
		return nil, fmt.Errorf("summarize failed: %w", err)
	}
	summary := ""
	if resp != nil {
		summary = resp.Content
	}
	return map[string]any{
		"success": true,
		"task_id": taskObj.ID,
		"summary": summary,
		"state":   string(taskObj.State),
	}, nil
}

// Ensure tools implement the Tool interface
var (
	_ tools.Tool = (*TaskCreateTool)(nil)
	_ tools.Tool = (*TaskGetTool)(nil)
	_ tools.Tool = (*TaskListTool)(nil)
	_ tools.Tool = (*TaskUpdateTool)(nil)
	_ tools.Tool = (*TaskSummarizeTool)(nil)
)
