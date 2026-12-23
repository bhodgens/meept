//go:build gate_pending

package rpc

// 20261221-worktree-hygiene TEST-GATE 00T (C6 project scratch override, RPC
// half). RED by design: the `project.scratch.set` handler does not exist at
// HEAD (RegisterProjectMethods registers no such method; HandleScratchSet is
// undefined), so compiling under `-tags gate_pending` fails on undefined
// symbols, never on syntax. Excluded behind gate_pending; the implementing
// leaf (02-scratch-policy/03-project-scratch-override T2) lifts the tag.
//
// Pinned contract [C6], RPC half:
//   - method `project.scratch.set` with params {project_id, scratch_path}
//   - empty scratch_path CLEARS the override
//   - the store is updated (verified back through a fresh store read)
//   - the field rides existing project.get / project.list payloads
//   - the handler is REGISTERED by RegisterProjectMethods (a hand-built
//     handler map that never registers it passes nothing — registration is
//     part of the contract, daemon.go:1549 precedent)
//
// Driven through the in-package handler style (projects_test.go:
// newTestProjectHandler) and, for the registration + payload pins, through
// a real rpc.New server's CallMethod so the method-name wire contract is
// exercised exactly as the daemon serves it. Project rows are minted via
// ProjectManager.RegisterLocal (the manager's own public creation seam —
// the store field is unexported and carries no accessor).

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bhodgens/meept/internal/bus"
	"github.com/bhodgens/meept/internal/project"
)

// gateScratchHandler mints a real ProjectHandler over a real sqlite-backed
// store (the newTestProjectHandler fixture shape) plus a registered
// rpc.Server, mirroring the daemon wiring (daemon.go:1544-1549).
func gateScratchHandler(t *testing.T) (*ProjectHandler, *project.ProjectManager, *Server) {
	t.Helper()
	h, pm := newTestProjectHandler(t)
	srv := New(&Config{SocketPath: filepath.Join(t.TempDir(), "gate.sock")}, bus.New(nil, nil), nil)
	h.RegisterProjectMethods(srv)
	return h, pm, srv
}

// gateRegisterProject mints a backing local project row through the
// manager's public seam and returns its id.
func gateRegisterProject(t *testing.T, pm *project.ProjectManager, id string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "repo-"+id)
	p, err := pm.RegisterLocal(context.Background(), id, "scratch-rpc-"+id, path)
	if err != nil {
		t.Fatalf("RegisterLocal(%s): %v", id, err)
	}
	return p.ID
}

// gateScratchSet invokes project.scratch.set through the registered server.
func gateScratchSet(t *testing.T, srv *Server, projectID, scratchPath string) error {
	t.Helper()
	params, err := json.Marshal(map[string]string{
		"project_id":   projectID,
		"scratch_path": scratchPath,
	})
	if err != nil {
		t.Fatalf("marshal params: %v", err)
	}
	_, err = srv.CallMethod(context.Background(), "project.scratch.set", params)
	return err
}

// TestProjectScratchSetRPC pins the handler + registration contract.
func TestProjectScratchSetRPC(t *testing.T) {
	t.Run("registered by RegisterProjectMethods", func(t *testing.T) {
		_, _, srv := gateScratchHandler(t)
		if !srv.HasMethod("project.scratch.set") {
			t.Fatalf("project.scratch.set not registered by RegisterProjectMethods")
		}
	})

	t.Run("set updates the store", func(t *testing.T) {
		_, pm, srv := gateScratchHandler(t)
		id := gateRegisterProject(t, pm, "proj-rpc-1")
		override := filepath.Join(t.TempDir(), "repo-scratch")

		if err := gateScratchSet(t, srv, id, override); err != nil {
			t.Fatalf("project.scratch.set: %v", err)
		}

		// Verify through a FRESH project.get round-trip (the wire surface),
		// not through any handler-internal state.
		raw, err := srv.CallMethod(context.Background(), "project.get", gateMustJSON(t, map[string]string{"id": id}))
		if err != nil {
			t.Fatalf("project.get after set: %v", err)
		}
		blob, _ := json.Marshal(raw)
		if !gateJSONHas(blob, "scratch_path", override) {
			t.Errorf("project.get payload %s does not carry scratch_path=%q after set", blob, override)
		}
	})

	t.Run("empty scratch_path clears", func(t *testing.T) {
		_, pm, srv := gateScratchHandler(t)
		id := gateRegisterProject(t, pm, "proj-rpc-2")
		override := filepath.Join(t.TempDir(), "repo-scratch")

		if err := gateScratchSet(t, srv, id, override); err != nil {
			t.Fatalf("project.scratch.set: %v", err)
		}
		if err := gateScratchSet(t, srv, id, ""); err != nil {
			t.Fatalf("project.scratch.set(clear): %v", err)
		}

		raw, err := srv.CallMethod(context.Background(), "project.get", gateMustJSON(t, map[string]string{"id": id}))
		if err != nil {
			t.Fatalf("project.get after clear: %v", err)
		}
		blob, _ := json.Marshal(raw)
		if gateJSONHas(blob, "scratch_path", override) {
			t.Errorf("project.get payload %s still carries the override after clear", blob)
		}
	})

	t.Run("missing project_id errors", func(t *testing.T) {
		_, _, srv := gateScratchHandler(t)
		if err := gateScratchSet(t, srv, "", "/tmp/x"); err == nil {
			t.Errorf("project.scratch.set without project_id: want error, got nil")
		}
	})

	t.Run("unknown project_id errors", func(t *testing.T) {
		_, _, srv := gateScratchHandler(t)
		if err := gateScratchSet(t, srv, "proj-never-registered", "/tmp/x"); err == nil {
			t.Errorf("project.scratch.set with unknown project_id: want error, got nil")
		}
	})

	t.Run("override rides project.list payload", func(t *testing.T) {
		_, pm, srv := gateScratchHandler(t)
		id := gateRegisterProject(t, pm, "proj-rpc-3")
		override := filepath.Join(t.TempDir(), "repo-scratch")
		if err := gateScratchSet(t, srv, id, override); err != nil {
			t.Fatalf("project.scratch.set: %v", err)
		}

		raw, err := srv.CallMethod(context.Background(), "project.list", gateMustJSON(t, map[string]any{}))
		if err != nil {
			t.Fatalf("project.list: %v", err)
		}
		blob, _ := json.Marshal(raw)
		if !gateJSONHas(blob, "scratch_path", override) {
			t.Errorf("project.list payload %s does not surface scratch_path=%q", blob, override)
		}
	})
}

// gateMustJSON marshals m, failing the test on error. (Named with the gate
// prefix: mustJSON already exists in ledger_test.go, jsonContains in
// task_approval_test.go — same-package collisions are RED-for-the-wrong-
// reason.)
func gateMustJSON(t *testing.T, m any) json.RawMessage {
	t.Helper()
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return b
}

// gateJSONHas reports whether blob carries a JSON string value v somewhere
// under the key k.
func gateJSONHas(blob []byte, k, v string) bool {
	var m map[string]any
	if err := json.Unmarshal(blob, &m); err != nil {
		return false
	}
	return gateJSONFind(m, k, v)
}

func gateJSONFind(m map[string]any, k, v string) bool {
	for key, val := range m {
		if key == k {
			if s, ok := val.(string); ok && s == v {
				return true
			}
		}
		switch tv := val.(type) {
		case map[string]any:
			if gateJSONFind(tv, k, v) {
				return true
			}
		case []any:
			for _, el := range tv {
				if em, ok := el.(map[string]any); ok && gateJSONFind(em, k, v) {
					return true
				}
			}
		case string:
			// project.list embeds rows as JSON strings in some payloads;
			// a substring check keeps the pin honest across both shapes.
			if key == "projects" && strings.Contains(tv, v) {
				return true
			}
		}
	}
	return false
}
