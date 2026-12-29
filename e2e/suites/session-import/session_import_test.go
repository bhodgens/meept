//go:build e2e

// Package sessionimport is the hermetic e2e suite for the session-fidelity
// C-G6 import contract (master GC9, leaf 07/06): export a live session over
// the CLI/RPC surfaces, import it back with --id-policy new, prove message
// fidelity and idempotent skip, and prove preserve conflicts error.
package sessionimport

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bhodgens/meept/e2e/harness"
)

func createSessionRPC(t *testing.T, rpc *harness.RPCClient, name string) string {
	t.Helper()
	res := rpc.CallResult("session.create", map[string]any{"name": name})
	id, _ := res["id"].(string)
	if id == "" {
		t.Fatalf("session.create returned no id: %v", res)
	}
	return id
}

func saveMessageRPC(t *testing.T, rpc *harness.RPCClient, sessionID string, msg map[string]any) {
	t.Helper()
	resp := rpc.Call("session.messages.save", map[string]any{
		"session_id": sessionID,
		"messages":   []map[string]any{msg},
	})
	if e, ok := resp["error"]; ok && e != nil {
		t.Fatalf("session.messages.save error: %v", e)
	}
}

func getMessagesRPC(t *testing.T, rpc *harness.RPCClient, sessionID string) []map[string]any {
	t.Helper()
	res := rpc.CallResult("session.messages.get", map[string]any{"session_id": sessionID, "limit": 100})
	raw, ok := res["messages"].([]any)
	if !ok {
		t.Fatalf("session.messages.get result has no messages array: %v", res)
	}
	out := make([]map[string]any, 0, len(raw))
	for _, e := range raw {
		m, ok := e.(map[string]any)
		if !ok {
			t.Fatalf("message entry is not an object: %v", e)
		}
		out = append(out, m)
	}
	return out
}

// TestSessionImportRoundTrip pins C-G6 end-to-end over the live harness:
// CLI export -> CLI import --id-policy new writes a new session with the
// same message content/reasoning/tree; re-import is a reported skip; an
// RPC preserve import over the existing source id errors; a malformed
// document errors.
func TestSessionImportRoundTrip(t *testing.T) {
	s := harness.Start(t)
	rpc := harness.DialRPC(t, s.SocketPath)

	srcID := createSessionRPC(t, rpc, "import-e2e-src")
	now := time.Now().UTC()

	saveMessageRPC(t, rpc, srcID, map[string]any{
		"role": "user", "content": "question one", "entry_type": "message",
		"branch_id": "main", "timestamp": now.Format(time.RFC3339),
	})
	srcMsgs := getMessagesRPC(t, rpc, srcID)
	if len(srcMsgs) != 1 {
		t.Fatalf("source messages after first save = %d, want 1", len(srcMsgs))
	}
	firstID, ok := srcMsgs[0]["id"].(float64)
	if !ok {
		t.Fatalf("source message id = %v, want number", srcMsgs[0]["id"])
	}
	saveMessageRPC(t, rpc, srcID, map[string]any{
		"role": "assistant", "content": "final answer", "reasoning": "final reasoning",
		"entry_type": "message", "branch_id": "main", "parent_id": int64(firstID),
		"timestamp": now.Add(time.Second).Format(time.RFC3339),
	})
	srcMsgs = getMessagesRPC(t, rpc, srcID)
	if len(srcMsgs) != 2 {
		t.Fatalf("source messages after second save = %d, want 2", len(srcMsgs))
	}

	// CLI export -> file.
	exportPath := filepath.Join(t.TempDir(), "session-export.json")
	if _, stderr := s.RunCLI(t, 0, false, "session", "export", srcID, "--out", exportPath); strings.TrimSpace(stderr) != "" {
		t.Logf("session export stderr: %s", stderr)
	}
	raw, err := os.ReadFile(exportPath)
	if err != nil {
		t.Fatalf("read exported file: %v", err)
	}
	if !json.Valid(raw) {
		t.Fatalf("exported file is not valid JSON: %s", raw)
	}

	// CLI import --id-policy new --json.
	out, stderr := s.RunCLI(t, 0, false, "session", "import", exportPath, "--id-policy", "new", "--json")
	var importRes map[string]any
	if err := json.Unmarshal([]byte(out), &importRes); err != nil {
		t.Fatalf("import --json output = %q (stderr %s): %v", out, stderr, err)
	}
	if imported, _ := importRes["imported"].(bool); !imported {
		t.Fatalf("CLI import result imported = %v, want true (result %v)", importRes["imported"], importRes)
	}
	if skipped, _ := importRes["skipped"].(bool); skipped {
		t.Errorf("CLI import result skipped = true, want false")
	}
	newID, _ := importRes["session_id"].(string)
	if newID == "" || newID == srcID {
		t.Fatalf("CLI import session_id = %q, want minted id distinct from source %q", newID, srcID)
	}

	// Imported messages preserve content, reasoning and the remapped tree.
	gotMsgs := getMessagesRPC(t, rpc, newID)
	if len(gotMsgs) != 2 {
		t.Fatalf("imported messages = %d, want 2", len(gotMsgs))
	}
	if gotMsgs[0]["content"] != "question one" || gotMsgs[1]["content"] != "final answer" {
		t.Errorf("imported content = %v / %v", gotMsgs[0]["content"], gotMsgs[1]["content"])
	}
	if gotMsgs[1]["reasoning"] != "final reasoning" {
		t.Errorf("imported reasoning = %v, want final reasoning", gotMsgs[1]["reasoning"])
	}
	if gotMsgs[0]["parent_id"] != nil {
		t.Errorf("imported root parent_id = %v, want nil", gotMsgs[0]["parent_id"])
	}
	parent, ok := gotMsgs[1]["parent_id"].(float64)
	if !ok || parent != gotMsgs[0]["id"].(float64) {
		t.Errorf("imported msg[1] parent_id = %v, want %v", gotMsgs[1]["parent_id"], gotMsgs[0]["id"])
	}

	// Re-import of the same source is a reported skip (CLI).
	skipOut, _ := s.RunCLI(t, 0, false, "session", "import", exportPath, "--id-policy", "new", "--json")
	var skipRes map[string]any
	if err := json.Unmarshal([]byte(skipOut), &skipRes); err != nil {
		t.Fatalf("second import --json output = %q: %v", skipOut, err)
	}
	if skipped, _ := skipRes["skipped"].(bool); !skipped {
		t.Errorf("second import skipped = %v, want true (result %v)", skipRes["skipped"], skipRes)
	}
	if reason, _ := skipRes["reason"].(string); reason == "" {
		t.Errorf("second import reason empty, want skip report")
	}

	// RPC preserve over the existing source session id errors (the bus
	// handler encodes errors inside the result payload as {"error": "..."}).
	preserveResp := rpc.Call("session.import", map[string]any{
		"json": string(raw), "id_policy": "preserve",
	})
	if e, msg := rpcErrorOf(preserveResp); !e {
		t.Errorf("preserve import over existing source id = %v, want error (%s)", preserveResp, msg)
	}

	// Malformed documents are rejected with an error.
	badResp := rpc.Call("session.import", map[string]any{
		"json": `{"schema_version":1,"format":"wrong","session":{"id":"x"},"messages":[]}`, "id_policy": "new",
	})
	if e, msg := rpcErrorOf(badResp); !e {
		t.Errorf("malformed import = %v, want error (%s)", badResp, msg)
	}
}

// rpcErrorOf reports whether an RPC response carries a non-empty error,
// checking both the JSON-RPC envelope and the bus handler's in-result
// {"error": "..."} payload.
func rpcErrorOf(resp map[string]any) (bool, string) {
	if e, ok := resp["error"]; ok && e != nil && e != "" {
		return true, "envelope"
	}
	if result, ok := resp["result"].(map[string]any); ok {
		if e, ok := result["error"].(string); ok && e != "" {
			return true, e
		}
	}
	return false, ""
}
