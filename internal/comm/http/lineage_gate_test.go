package http

// Branch 05 test gate (00T-lineage-tests.md): lineage wire surfaces over
// HTTP (contract C-E2, F6b).
//
// RED intent: session.Session lacks parent_session_id/parent_kind/
// parent_message_id, the /api/v1/sessions/{id}/lineage route does not exist,
// and services.TaskListRequest lacks IncludeLineage. Fails RED on compile
// until leaves 01+02 land.

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/bhodgens/meept/internal/services"
	"github.com/bhodgens/meept/internal/session"
	"github.com/bhodgens/meept/internal/task"
)

func sfLineageHTTPHarness(t *testing.T) (*session.SQLiteStore, *task.Registry, *http.ServeMux) {
	t.Helper()
	quiet := slog.New(slog.DiscardHandler)
	dir := t.TempDir()

	sessStore, err := session.NewSQLiteStore(filepath.Join(dir, "sessions.db"), quiet)
	if err != nil {
		t.Fatalf("sfLineage: session store: %v", err)
	}
	t.Cleanup(func() {
		if cerr := sessStore.Close(); cerr != nil {
			t.Errorf("sfLineage: close session store: %v", cerr)
		}
	})

	taskReg, err := task.NewRegistry(filepath.Join(dir, "tasks.db"), nil, quiet)
	if err != nil {
		t.Fatalf("sfLineage: task registry: %v", err)
	}
	t.Cleanup(func() {
		if cerr := taskReg.Close(); cerr != nil {
			t.Errorf("sfLineage: close task registry: %v", cerr)
		}
	})

	reg, err := services.NewRegistry(services.Config{
		TaskRegistry: taskReg,
		SessionStore: sessStore,
	}, quiet)
	if err != nil {
		t.Fatalf("sfLineage: services.NewRegistry: %v", err)
	}
	srv := NewServer(ServerConfig{}, nil, nil, nil, reg, quiet)
	mux := http.NewServeMux()
	srv.setupRESTRoutes(mux)
	return sessStore, taskReg, mux
}

func sfLineageGET(t *testing.T, mux *http.ServeMux, path string) (int, map[string]any) {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, http.NoBody)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	var body map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("GET %s: decode body (%d) %q: %v", path, w.Code, w.Body.String(), err)
	}
	return w.Code, body
}

// TestGateLineageSessionParentFields pins the session wire fields on GET
// /api/v1/sessions/{id} and the list route.
func TestGateLineageSessionParentFields(t *testing.T) {
	ctx := context.Background()
	store, _, mux := sfLineageHTTPHarness(t)

	parent, err := store.Create("http-parent")
	if err != nil {
		t.Fatalf("Create parent: %v", err)
	}
	child, err := store.Create("http-child")
	if err != nil {
		t.Fatalf("Create child: %v", err)
	}
	if err := store.SetParent(ctx, child.ID, parent.ID, "fork", 11); err != nil {
		t.Fatalf("SetParent: %v", err)
	}

	code, body := sfLineageGET(t, mux, "/api/v1/sessions/"+child.ID)
	if code != http.StatusOK {
		t.Fatalf("GET session status = %d, want 200: %v", code, body)
	}
	if body["parent_session_id"] != parent.ID {
		t.Errorf("GET session parent_session_id = %v, want %s", body["parent_session_id"], parent.ID)
	}
	if body["parent_kind"] != "fork" {
		t.Errorf("GET session parent_kind = %v, want fork", body["parent_kind"])
	}
	if got, _ := body["parent_message_id"].(float64); got != 11 {
		t.Errorf("GET session parent_message_id = %v, want 11", body["parent_message_id"])
	}

	code, list := sfLineageGET(t, mux, "/api/v1/sessions")
	if code != http.StatusOK {
		t.Fatalf("GET sessions status = %d, want 200", code)
	}
	rows, ok := list["sessions"].([]any)
	if !ok {
		t.Fatalf("sessions list field = %T, want array", list["sessions"])
	}
	found := false
	for _, r := range rows {
		row, ok := r.(map[string]any)
		if !ok {
			continue
		}
		if row["id"] != child.ID {
			continue
		}
		found = true
		if row["parent_session_id"] != parent.ID || row["parent_kind"] != "fork" {
			t.Errorf("list row parent fields = (%v, %v), want (%s, fork)",
				row["parent_session_id"], row["parent_kind"], parent.ID)
		}
	}
	if !found {
		t.Errorf("GET sessions list missing child %s", child.ID)
	}
}

// TestGateLineageRoute pins GET /api/v1/sessions/{id}/lineage ->
// {ancestors:[SessionRef], children:[SessionRef]} for the GUI lineage section.
func TestGateLineageRoute(t *testing.T) {
	ctx := context.Background()
	store, _, mux := sfLineageHTTPHarness(t)

	root, err := store.Create("route-root")
	if err != nil {
		t.Fatalf("Create root: %v", err)
	}
	child, err := store.Create("route-child")
	if err != nil {
		t.Fatalf("Create child: %v", err)
	}
	if err := store.SetParent(ctx, child.ID, root.ID, "fork", 0); err != nil {
		t.Fatalf("SetParent: %v", err)
	}

	code, body := sfLineageGET(t, mux, "/api/v1/sessions/"+root.ID+"/lineage")
	if code != http.StatusOK {
		t.Fatalf("RED: GET lineage route status = %d, want 200: %v", code, body)
	}
	kids, ok := body["children"].([]any)
	if !ok || len(kids) != 1 {
		t.Fatalf("lineage children = %v, want 1 entry", body["children"])
	}
	ref, ok := kids[0].(map[string]any)
	if !ok {
		t.Fatalf("child ref is %T, want object", kids[0])
	}
	for _, key := range []string{
		"id", "name", "description", "origin", "parent_kind", "created_at", "last_activity",
	} {
		if _, ok := ref[key]; !ok {
			t.Errorf("SessionRef missing key %q: %v", key, ref)
		}
	}
	if ref["id"] != child.ID {
		t.Errorf("child ref id = %v, want %s", ref["id"], child.ID)
	}

	code, childBody := sfLineageGET(t, mux, "/api/v1/sessions/"+child.ID+"/lineage")
	if code != http.StatusOK {
		t.Fatalf("GET child lineage status = %d, want 200", code)
	}
	ancs, ok := childBody["ancestors"].([]any)
	if !ok || len(ancs) != 1 {
		t.Fatalf("child lineage ancestors = %v, want 1 entry", childBody["ancestors"])
	}
	ancRef, ok := ancs[0].(map[string]any)
	if !ok {
		t.Fatalf("ancestor ref is %T, want object", ancs[0])
	}
	if ancRef["id"] != root.ID {
		t.Errorf("ancestor ref id = %v, want %s", ancRef["id"], root.ID)
	}
}

func sfLineageTaskIDs(t *testing.T, body map[string]any) map[string]bool {
	t.Helper()
	rows, ok := body["tasks"].([]any)
	if !ok {
		t.Fatalf("tasks field = %T, want array (body %v)", body["tasks"], body)
	}
	out := map[string]bool{}
	for _, r := range rows {
		row, ok := r.(map[string]any)
		if !ok {
			continue
		}
		if id, _ := row["id"].(string); id != "" {
			out[id] = true
		}
	}
	return out
}

// TestGateLineageTasksIncludeLineage pins C-E2 include_lineage on the HTTP
// task list: default false returns only the session's own tasks; true unions
// ancestor-linked tasks (deduped).
func TestGateLineageTasksIncludeLineage(t *testing.T) {
	ctx := context.Background()
	store, taskReg, mux := sfLineageHTTPHarness(t)

	parent, err := store.Create("tasks-parent")
	if err != nil {
		t.Fatalf("Create parent: %v", err)
	}
	child, err := store.Create("tasks-child")
	if err != nil {
		t.Fatalf("Create child: %v", err)
	}
	other, err := store.Create("tasks-other")
	if err != nil {
		t.Fatalf("Create other: %v", err)
	}
	if err := store.SetParent(ctx, child.ID, parent.ID, "fork", 0); err != nil {
		t.Fatalf("SetParent: %v", err)
	}

	mkTask := func(name string) *task.Task {
		t.Helper()
		tk, cerr := taskReg.Create(ctx, name, "")
		if cerr != nil {
			t.Fatalf("Create task %s: %v", name, cerr)
		}
		return tk
	}
	tParent := mkTask("parent task")
	tChild := mkTask("child task")
	tOther := mkTask("other task")
	// Seed canonical links directly on the store so the test is independent
	// of any write-path normalization.
	if err := taskReg.Store().LinkSession(tParent.ID, parent.ID); err != nil {
		t.Fatalf("link parent task: %v", err)
	}
	if err := taskReg.Store().LinkSession(tChild.ID, child.ID); err != nil {
		t.Fatalf("link child task: %v", err)
	}
	if err := taskReg.Store().LinkSession(tOther.ID, other.ID); err != nil {
		t.Fatalf("link other task: %v", err)
	}

	// Default: include_lineage=false -> only the child's own task.
	_, ownBody := sfLineageGET(t, mux, "/api/v1/tasks?session_id="+child.ID)
	own := sfLineageTaskIDs(t, ownBody)
	if !own[tChild.ID] || own[tParent.ID] || own[tOther.ID] {
		t.Errorf("default list = %v, want only %s", own, tChild.ID)
	}

	// include_lineage=true -> child's task + ancestor (parent) task.
	_, unionBody := sfLineageGET(t, mux, "/api/v1/tasks?session_id="+child.ID+"&include_lineage=true")
	union := sfLineageTaskIDs(t, unionBody)
	if !union[tChild.ID] || !union[tParent.ID] {
		t.Errorf("RED: include_lineage=true list = %v, want both %s and %s", union, tChild.ID, tParent.ID)
	}
	if union[tOther.ID] {
		t.Errorf("include_lineage=true list leaked unrelated task %s", tOther.ID)
	}
	rows, _ := unionBody["tasks"].([]any)
	if len(rows) != 2 {
		t.Errorf("include_lineage=true returned %d rows, want 2 (deduped union)", len(rows))
	}
}

// TestGateLineageStepWireProvenance pins the task.steps wire provenance: each
// step carries session_id and conversation_id.
func TestGateLineageStepWireProvenance(t *testing.T) {
	ctx := context.Background()
	_, taskReg, mux := sfLineageHTTPHarness(t)

	tk, err := taskReg.Create(ctx, "provenance task", "")
	if err != nil {
		t.Fatalf("Create task: %v", err)
	}
	step := task.NewTaskStep(tk.ID, "provenance step", 0)
	step.SessionID = "session-prov-1"
	step.ConversationID = "conv-prov-1"
	if err := taskReg.StepStore().Create(step); err != nil {
		t.Fatalf("Create step: %v", err)
	}

	code, body := sfLineageGET(t, mux, "/api/v1/tasks/"+tk.ID+"/steps")
	if code != http.StatusOK {
		t.Fatalf("GET steps status = %d, want 200: %v", code, body)
	}
	steps, ok := body["steps"].([]any)
	if !ok || len(steps) != 1 {
		t.Fatalf("steps = %v, want 1 entry", body["steps"])
	}
	row, ok := steps[0].(map[string]any)
	if !ok {
		t.Fatalf("step row is %T, want object", steps[0])
	}
	if row["session_id"] != "session-prov-1" {
		t.Errorf("step wire session_id = %v, want session-prov-1", row["session_id"])
	}
	if row["conversation_id"] != "conv-prov-1" {
		t.Errorf("step wire conversation_id = %v, want conv-prov-1", row["conversation_id"])
	}
}
