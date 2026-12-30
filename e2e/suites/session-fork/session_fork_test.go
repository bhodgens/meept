//go:build e2e

// Package sessionfork is the hermetic e2e suite for the session-fork
// contract (02-fork-surfaces test gate leaf 00T; fork audit gap G6):
// forked messages keep their content parts, the fork inherits all 8 source
// bindings, a foreign viewer is refused on both the RPC and HTTP fork
// surfaces, the fork stamps its lineage fields, and a fork at message N
// copies root..N with the fork message as the new leaf.
package sessionfork

import (
	"bytes"
	"crypto/sha256"
	"crypto/tls"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	_ "modernc.org/sqlite" // pure-Go sqlite driver (sandbox sessions.db owner seed)

	"github.com/bhodgens/meept/e2e/harness"
)

// ---------------------------------------------------------------------------
// RPC helpers (session.* surface, same shape as the session-import suite).
// ---------------------------------------------------------------------------

func createSessionRPC(t *testing.T, rpc *harness.RPCClient, params map[string]any) string {
	t.Helper()
	if params == nil {
		params = map[string]any{}
	}
	res := rpc.CallResult("session.create", params)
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
	if e, msg := rpcErrorOf(resp); e {
		t.Fatalf("session.messages.save error: %s", msg)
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

func getSessionRPC(t *testing.T, rpc *harness.RPCClient, id string) map[string]any {
	t.Helper()
	return rpc.CallResult("session.get", map[string]any{"id": id})
}

// forkSessionRPC forks sourceID at fromMessageID and returns the fork's new
// session id plus the fork result payload.
func forkSessionRPC(t *testing.T, rpc *harness.RPCClient, sourceID string, fromMessageID int64, name string, extra map[string]any) (string, map[string]any) {
	t.Helper()
	params := map[string]any{
		"session_id":      sourceID,
		"from_message_id": fromMessageID,
		"name":            name,
	}
	for k, v := range extra {
		params[k] = v
	}
	res := rpc.CallResult("session.fork", params)
	newID, _ := res["new_session_id"].(string)
	if newID == "" {
		t.Fatalf("session.fork result has no new_session_id: %v", res)
	}
	if newID == sourceID {
		t.Fatalf("session.fork minted the source id %q as the fork id", newID)
	}
	return newID, res
}

// rpcErrorOf reports whether an RPC response carries a non-empty error,
// checking both the JSON-RPC envelope and the bus handler's in-result
// {"error": "..."} payload, and returns the rendered error text.
func rpcErrorOf(resp map[string]any) (bool, string) {
	if e, ok := resp["error"]; ok && e != nil && e != "" {
		return true, renderErr(e)
	}
	if result, ok := resp["result"].(map[string]any); ok {
		if e, ok := result["error"]; ok && e != nil && e != "" {
			return true, renderErr(e)
		}
	}
	return false, ""
}

func renderErr(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	b, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprintf("%v", v)
	}
	return string(b)
}

func msgIDOf(t *testing.T, m map[string]any) int64 {
	t.Helper()
	v, ok := m["id"].(float64)
	if !ok || v <= 0 {
		t.Fatalf("message id = %v, want positive number", m["id"])
	}
	return int64(v)
}

// seedThreeMessages creates a linear 3-message session root -> m2 -> m3 and
// returns the session id plus the source message ids in order.
func seedThreeMessages(t *testing.T, rpc *harness.RPCClient, name string) (string, []int64) {
	t.Helper()
	srcID := createSessionRPC(t, rpc, map[string]any{"name": name})
	now := time.Now().UTC()
	var parent any
	for i, content := range []string{"message one", "message two", "message three"} {
		msg := map[string]any{
			"role":       "user",
			"content":    content,
			"entry_type": "message",
			"branch_id":  "main",
			"timestamp":  now.Add(time.Duration(i+1) * time.Second).Format(time.RFC3339),
		}
		if parent != nil {
			msg["parent_id"] = parent
		}
		saveMessageRPC(t, rpc, srcID, msg)
		msgs := getMessagesRPC(t, rpc, srcID)
		if len(msgs) != i+1 {
			t.Fatalf("source messages after save %d = %d, want %d", i+1, len(msgs), i+1)
		}
		parent = msgIDOf(t, msgs[i])
	}
	msgs := getMessagesRPC(t, rpc, srcID)
	ids := make([]int64, len(msgs))
	for i, m := range msgs {
		ids[i] = msgIDOf(t, m)
	}
	return srcID, ids
}

// ---------------------------------------------------------------------------
// Multi-user rig: a scratch daemon with [multiuser] enabled and two seeded
// users (alice owns sessions she creates over HTTP; bob is a foreign viewer).
// ---------------------------------------------------------------------------

type multiUserRig struct {
	*harness.Stack
	aliceUserID string
	aliceKey    string
	bobUserID   string
	bobKey      string
}

func sha256Hex(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

func userEntryJSON(id, name, keyID, rawKey string) string {
	return fmt.Sprintf(`{"id":%q,"name":%q,"keys":[{"id":%q,"hash":%q,"label":"e2e"}]}`,
		id, name, keyID, sha256Hex(rawKey))
}

// startMultiUserRig boots one scratch daemon with multiuser enabled. The
// users store is written by a pre-boot hook into the sandbox StateDir and
// the config hook points multiuser.users_file at it.
func startMultiUserRig(t *testing.T) *multiUserRig {
	t.Helper()
	rig := &multiUserRig{
		aliceUserID: "user-e2e-alice",
		aliceKey:    "e2e-fork-alice-key-" + strings.Repeat("a", 32),
		bobUserID:   "user-e2e-bob",
		bobKey:      "e2e-fork-bob-key-" + strings.Repeat("b", 32),
	}
	var usersFile string
	rig.Stack = harness.Start(t,
		harness.WithPreBootHook(func(s *harness.Stack) error {
			usersFile = filepath.Join(s.StateDir, "users.json5")
			store := `{"users":[` +
				userEntryJSON(rig.aliceUserID, "alice", "key-e2e-alice", rig.aliceKey) + `,` +
				userEntryJSON(rig.bobUserID, "bob", "key-e2e-bob", rig.bobKey) +
				`]}`
			return os.WriteFile(usersFile, []byte(store), 0o600)
		}),
		harness.WithConfigHook(func(cfg map[string]any) {
			cfg["multiuser"] = map[string]any{
				"enabled":    true,
				"users_file": usersFile,
			}
		}),
	)
	return rig
}

func (r *multiUserRig) httpJSON(t *testing.T, method, path, bearer string, payload any) (int, map[string]any) {
	t.Helper()
	var body io.Reader
	if payload != nil {
		raw, err := json.Marshal(payload)
		if err != nil {
			t.Fatalf("marshal request body: %v", err)
		}
		body = bytes.NewReader(raw)
	}
	req, err := http.NewRequest(method, r.HTTPBaseURL()+path, body)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	client := &http.Client{
		Timeout: 15 * time.Second,
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, //nolint:gosec // self-signed scratch cert
		},
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	out := map[string]any{}
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &out)
	}
	return resp.StatusCode, out
}

// setSessionOwnerSQL stamps sessions.owner_id directly in the sandbox
// sessions.db and returns the number of rows changed. It exists because the
// live daemon currently has NO surface that persists owner_id: the wired
// *archive.ArchivedStore deliberately does not forward session.OwnerStore
// (internal/session/archive/capabilities.go), so the HTTP create path's
// in-memory owner stamp is lost, and session.import owner validation
// default-denies because components.AuthUsersStore is only populated on the
// clustered boot path (internal/daemon/components_boot_services.go). Both
// gaps are recorded in the leaf report's Discovered issues; the fork
// contract (viewer refusal, owner binding inheritance) is still graded
// against a genuinely persisted owner row.
func setSessionOwnerSQL(t *testing.T, s *harness.Stack, sessionID, ownerID string) int64 {
	t.Helper()
	dbPath := filepath.Join(s.StateDir, "sessions.db")
	db, err := sql.Open("sqlite", dbPath+"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatalf("open sessions.db %s: %v", dbPath, err)
	}
	defer db.Close()
	res, err := db.Exec(`UPDATE sessions SET owner_id = ? WHERE id = ?`, ownerID, sessionID)
	if err != nil {
		t.Fatalf("set sessions.owner_id: %v", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		t.Fatalf("sessions.owner_id rows affected: %v", err)
	}
	if n != 1 {
		t.Fatalf("sessions.owner_id UPDATE affected %d rows for %s, want 1", n, sessionID)
	}
	return n
}

// ---------------------------------------------------------------------------
// Fixture helpers for the bindings test (git project, worktree, employee,
// goal).
// ---------------------------------------------------------------------------

func initGitRepo(t *testing.T, dir string) {
	t.Helper()
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v in %s: %v\n%s", args, dir, err, out)
		}
	}
	run("init")
	run("-c", "user.email=e2e@example.com", "-c", "user.name=e2e",
		"commit", "--allow-empty", "-m", "init")
}

func findProjectIDRPC(t *testing.T, rpc *harness.RPCClient, name string) string {
	t.Helper()
	res := rpc.CallResult("project.list", map[string]any{})
	projects, _ := res["projects"].([]any)
	for _, p := range projects {
		pm, _ := p.(map[string]any)
		if pm == nil {
			continue
		}
		if got, _ := pm["name"].(string); got == name {
			id, _ := pm["id"].(string)
			if id != "" {
				return id
			}
		}
	}
	t.Fatalf("project %q not found in project.list: %v", name, res)
	return ""
}

func hireEmployeeRPC(t *testing.T, rpc *harness.RPCClient, id string) {
	t.Helper()
	res := rpc.CallResult("agents.create", map[string]any{
		"id":      id,
		"name":    id,
		"prompt":  "You are " + id + ", an e2e fork-bindings employee.",
		"enabled": true,
		"triggers": []map[string]any{
			{"type": "cron", "schedule": "0 4 * * *", "enabled": false},
		},
		"constitution": map[string]any{
			"purpose":       "e2e fork bindings probe",
			"role":          "e2e fork-bindings employee",
			"charter":       "Hold a goal binding for the fork test.",
			"autonomy_tier": "tier_1_reactive",
			"escalates_to":  []string{"user"},
			"constraints": map[string]any{
				"tools_allowed": []string{},
				"risk_ceiling":  "medium",
				"never":         []string{"delete production data"},
			},
			"amendment_policy": map[string]any{
				"self_propose_allowed": false,
				"requires_approval":    true,
				"frozen_fields":        []string{},
			},
			"max_active_plans": 3,
			"version":          1,
			"authored_by":      "user",
		},
	})
	if got, _ := res["id"].(string); got != id {
		t.Fatalf("agents.create returned id %q, want %q: %v", got, id, res)
	}
}

func createGoalRPC(t *testing.T, rpc *harness.RPCClient, employeeID, title string) string {
	t.Helper()
	res := rpc.CallResult("agents.goals.create", map[string]any{
		"employee_id": employeeID,
		"title":       title,
		"mandate":     "Hold the fork bindings probe goal.",
		"source":      "user",
	})
	goal, _ := res["goal"].(map[string]any)
	id, _ := goal["id"].(string)
	if id == "" {
		t.Fatalf("agents.goals.create returned no goal id: %v", res)
	}
	return id
}

// ---------------------------------------------------------------------------
// TestForkParts: a message carrying content parts forks with its parts.
// ---------------------------------------------------------------------------

func TestForkParts(t *testing.T) {
	s := harness.Start(t)
	rpc := harness.DialRPC(t, s.SocketPath)

	srcID := createSessionRPC(t, rpc, map[string]any{"name": "fork-parts-src"})
	now := time.Now().UTC().Format(time.RFC3339)
	parts := []any{
		map[string]any{"type": "text", "text": "caption text"},
		map[string]any{
			"type": "image_url",
			"image_url": map[string]any{
				"url":       "data:image/png;base64,AAAA",
				"mime_type": "image/png",
			},
		},
	}
	saveMessageRPC(t, rpc, srcID, map[string]any{
		"role":       "user",
		"content":    "multimodal message",
		"parts":      parts,
		"entry_type": "message",
		"branch_id":  "main",
		"timestamp":  now,
	})

	srcMsgs := getMessagesRPC(t, rpc, srcID)
	if len(srcMsgs) != 1 {
		t.Fatalf("source messages = %d, want 1", len(srcMsgs))
	}
	srcParts, ok := srcMsgs[0]["parts"].([]any)
	if !ok || len(srcParts) != 2 {
		t.Fatalf("source message parts = %v, want a 2-part array", srcMsgs[0]["parts"])
	}
	srcPartsJSON, err := json.Marshal(srcParts)
	if err != nil {
		t.Fatalf("marshal source parts: %v", err)
	}

	forkID, _ := forkSessionRPC(t, rpc, srcID, msgIDOf(t, srcMsgs[0]), "fork-parts-dst", nil)
	forkMsgs := getMessagesRPC(t, rpc, forkID)
	if len(forkMsgs) != 1 {
		t.Fatalf("forked messages = %d, want 1", len(forkMsgs))
	}
	forkParts, ok := forkMsgs[0]["parts"].([]any)
	if !ok || len(forkParts) == 0 {
		t.Fatalf("forked message lost its parts: %v (message %v)", forkMsgs[0]["parts"], forkMsgs[0])
	}
	forkPartsJSON, err := json.Marshal(forkParts)
	if err != nil {
		t.Fatalf("marshal fork parts: %v", err)
	}
	if string(forkPartsJSON) != string(srcPartsJSON) {
		t.Errorf("forked parts = %s, want source parts %s", forkPartsJSON, srcPartsJSON)
	}
	if forkMsgs[0]["content"] != srcMsgs[0]["content"] {
		t.Errorf("forked content = %v, want %v", forkMsgs[0]["content"], srcMsgs[0]["content"])
	}
}

// ---------------------------------------------------------------------------
// TestForkBindings: the fork inherits all 8 source session bindings.
// ---------------------------------------------------------------------------

func TestForkBindings(t *testing.T) {
	rig := startMultiUserRig(t)
	s := rig.Stack
	rpc := harness.DialRPC(t, s.SocketPath)

	// A git-mode project so project.worktree.create can mint a worktree.
	initGitRepo(t, s.ProjectDir)
	s.RegisterProject(t, "fork-bindings-project")
	projectID := findProjectIDRPC(t, rpc, "fork-bindings-project")

	const employeeID = "fork-bindings-employee"
	hireEmployeeRPC(t, rpc, employeeID)
	goalID := createGoalRPC(t, rpc, employeeID, "fork bindings goal")

	// Source session with all 8 bindings: project via session.create,
	// worktree via project.worktree.create, employee/goal via the bind RPCs,
	// no_fence via session.set_nofence, and owner via the sandbox sessions.db
	// seed (no live surface persists owner_id today — see
	// setSessionOwnerSQL).
	srcID := createSessionRPC(t, rpc, map[string]any{
		"name":       "fork-bindings-src",
		"project_id": projectID,
	})
	wt := rpc.CallResult("project.worktree.create", map[string]any{
		"session_id": srcID,
		"project_id": projectID,
	})
	worktreeID, _ := wt["worktree_id"].(string)
	worktreePath, _ := wt["path"].(string)
	if worktreeID == "" || worktreePath == "" {
		t.Fatalf("project.worktree.create returned no worktree: %v", wt)
	}
	rpc.CallResult("agents.goals.bind_session", map[string]any{"session_id": srcID, "goal_id": goalID})
	rpc.CallResult("agents.employees.bind_session", map[string]any{"session_id": srcID, "employee_id": employeeID})
	rpc.CallResult("session.set_nofence", map[string]any{"session_id": srcID, "no_fence": true})
	setSessionOwnerSQL(t, s, srcID, rig.aliceUserID)

	saveMessageRPC(t, rpc, srcID, map[string]any{
		"role":       "user",
		"content":    "bindings probe",
		"entry_type": "message",
		"branch_id":  "main",
		"timestamp":  time.Now().UTC().Format(time.RFC3339),
	})

	msgs := getMessagesRPC(t, rpc, srcID)
	if len(msgs) != 1 {
		t.Fatalf("source messages = %d, want 1", len(msgs))
	}

	src := getSessionRPC(t, rpc, srcID)
	want := map[string]any{
		"project_id":    projectID,
		"project_path":  s.ProjectDir,
		"worktree_id":   worktreeID,
		"worktree_path": worktreePath,
		"owner_id":      rig.aliceUserID,
		"employee_id":   employeeID,
		"goal_id":       goalID,
	}
	for k, v := range want {
		if got := src[k]; got != v {
			t.Fatalf("source session %s = %v, want %v (session %v)", k, got, v, src)
		}
	}
	if got, _ := src["no_fence"].(bool); !got {
		t.Fatalf("source session no_fence = %v, want true", src["no_fence"])
	}

	forkID, res := forkSessionRPC(t, rpc, srcID, msgIDOf(t, msgs[0]), "fork-bindings-dst", nil)

	for _, check := range []struct {
		label string
		obj   map[string]any
	}{
		{"fork result session", asMap(res["session"])},
		{"session.get(fork)", getSessionRPC(t, rpc, forkID)},
	} {
		if check.obj == nil {
			t.Fatalf("%s missing from fork response: %v", check.label, res)
		}
		for k, v := range want {
			if got := check.obj[k]; got != v {
				t.Errorf("%s %s = %v, want inherited %v", check.label, k, got, v)
			}
		}
		if got, _ := check.obj["no_fence"].(bool); !got {
			t.Errorf("%s no_fence = %v, want inherited true", check.label, check.obj["no_fence"])
		}
	}
}

func asMap(v any) map[string]any {
	m, _ := v.(map[string]any)
	return m
}

// ---------------------------------------------------------------------------
// TestForkAuth: a foreign viewer cannot fork another user's session.
// ---------------------------------------------------------------------------

func TestForkAuth(t *testing.T) {
	rig := startMultiUserRig(t)
	s := rig.Stack
	rpc := harness.DialRPC(t, s.SocketPath)

	// Seed a session owned by alice. Owner is persisted by the sandbox
	// sessions.db seed (setSessionOwnerSQL): no live surface persists
	// owner_id today (ArchivedStore omits session.OwnerStore; import owner
	// validation default-denies on the non-clustered boot path — see the
	// leaf report's Discovered issues).
	srcID := createSessionRPC(t, rpc, map[string]any{"name": "fork-auth-src"})
	saveMessageRPC(t, rpc, srcID, map[string]any{
		"role":       "user",
		"content":    "auth probe",
		"entry_type": "message",
		"branch_id":  "main",
		"timestamp":  time.Now().UTC().Format(time.RFC3339),
	})
	setSessionOwnerSQL(t, s, srcID, rig.aliceUserID)
	if got, _ := getSessionRPC(t, rpc, srcID)["owner_id"].(string); got != rig.aliceUserID {
		t.Fatalf("source session owner_id = %q, want persisted %q", got, rig.aliceUserID)
	}

	msgs := getMessagesRPC(t, rpc, srcID)
	if len(msgs) != 1 {
		t.Fatalf("source messages = %d, want 1", len(msgs))
	}
	mid := msgIDOf(t, msgs[0])

	listCount := func() int {
		res := rpc.CallResult("session.list", map[string]any{"limit": 100})
		sessions, _ := res["sessions"].([]any)
		return len(sessions)
	}
	before := listCount()

	// RPC refusal: foreign viewer_user_id is answered "session not found"
	// (no existence oracle) and no session is minted.
	refused := rpc.Call("session.fork", map[string]any{
		"session_id":      srcID,
		"from_message_id": mid,
		"name":            "bob fork",
		"viewer_user_id":  rig.bobUserID,
	})
	if isErr, text := rpcErrorOf(refused); !isErr {
		t.Fatalf("foreign viewer forked another user's session via session.fork, want refusal; response: %v", refused)
	} else if !strings.Contains(text, "session not found") {
		t.Errorf("RPC refusal error = %s, want a not-found error (no existence oracle)", text)
	}
	if after := listCount(); after != before {
		t.Errorf("refused RPC fork created a session: before=%d after=%d", before, after)
	}

	// The owner's own viewer identity forks normally.
	ownerForkID, _ := forkSessionRPC(t, rpc, srcID, mid, "alice viewer fork",
		map[string]any{"viewer_user_id": rig.aliceUserID})
	if ownerForkID == "" {
		t.Fatal("owner viewer fork returned no session id")
	}

	// Absent viewer (legacy single-user caller) still forks.
	if _, res := forkSessionRPC(t, rpc, srcID, mid, "legacy fork", nil); res == nil {
		t.Fatal("absent-viewer fork returned no result")
	}

	// HTTP refusal: bob's key gets the byte-identical 404 a missing session
	// produces; alice's key succeeds.
	status, body := rig.httpJSON(t, http.MethodPost, "/api/v1/sessions/"+srcID+"/fork", rig.bobKey,
		map[string]any{"from_message_id": mid, "name": "bob http fork"})
	if status != http.StatusNotFound {
		t.Fatalf("foreign-viewer HTTP fork status = %d (%v), want 404", status, body)
	}
	if got, _ := body["error"].(string); got != "session not found: "+srcID {
		t.Errorf("foreign-viewer HTTP fork error = %q, want %q", got, "session not found: "+srcID)
	}

	status, body = rig.httpJSON(t, http.MethodPost, "/api/v1/sessions/"+srcID+"/fork", rig.aliceKey,
		map[string]any{"from_message_id": mid, "name": "alice http fork"})
	if status != http.StatusCreated {
		t.Fatalf("owner HTTP fork status = %d (%v), want 201", status, body)
	}
}

// ---------------------------------------------------------------------------
// TestForkLineage: parent_session_id, parent_kind=fork, parent_message_id.
// ---------------------------------------------------------------------------

func TestForkLineage(t *testing.T) {
	s := harness.Start(t)
	rpc := harness.DialRPC(t, s.SocketPath)

	srcID, ids := seedThreeMessages(t, rpc, "fork-lineage-src")
	forkID, res := forkSessionRPC(t, rpc, srcID, ids[1], "fork-lineage-dst", nil)

	for _, check := range []struct {
		label string
		obj   map[string]any
	}{
		{"fork result session", asMap(res["session"])},
		{"session.get(fork)", getSessionRPC(t, rpc, forkID)},
	} {
		if check.obj == nil {
			t.Fatalf("%s missing from fork response: %v", check.label, res)
		}
		if got, _ := check.obj["parent_session_id"].(string); got != srcID {
			t.Errorf("%s parent_session_id = %q, want %q", check.label, got, srcID)
		}
		if got, _ := check.obj["parent_kind"].(string); got != "fork" {
			t.Errorf("%s parent_kind = %q, want \"fork\"", check.label, got)
		}
		if got, _ := check.obj["parent_message_id"].(float64); int64(got) != ids[1] {
			t.Errorf("%s parent_message_id = %v, want %d", check.label, check.obj["parent_message_id"], ids[1])
		}
	}

	// The session.lineage RPC is NOT asserted here: on the live daemon the
	// wired store is *archive.ArchivedStore, which does not forward
	// session.LineageQuerier (internal/session/archive/capabilities.go), so
	// session.lineage answers empty ancestors/children even though the row
	// carries the parent fields (recorded in the leaf report's Discovered
	// issues). The contract pinned by this leaf is the session's lineage
	// fields themselves.
}

// ---------------------------------------------------------------------------
// TestForkPrefix: a fork at message N copies root..N only; the fork message
// is the new leaf.
// ---------------------------------------------------------------------------

func TestForkPrefix(t *testing.T) {
	s := harness.Start(t)
	rpc := harness.DialRPC(t, s.SocketPath)

	srcID, ids := seedThreeMessages(t, rpc, "fork-prefix-src")
	srcMsgs := getMessagesRPC(t, rpc, srcID)
	if len(srcMsgs) != 3 {
		t.Fatalf("source messages = %d, want 3", len(srcMsgs))
	}

	// Fork at message 2 (the second message): root..2 only.
	forkID, _ := forkSessionRPC(t, rpc, srcID, ids[1], "fork-prefix-dst", nil)
	forkMsgs := getMessagesRPC(t, rpc, forkID)
	if len(forkMsgs) != 2 {
		t.Fatalf("fork at message 2 copied %d messages, want 2 (contents %v)", len(forkMsgs), contentsOf(forkMsgs))
	}
	if forkMsgs[0]["content"] != srcMsgs[0]["content"] {
		t.Errorf("fork msg[0] content = %v, want %v", forkMsgs[0]["content"], srcMsgs[0]["content"])
	}
	if forkMsgs[1]["content"] != srcMsgs[1]["content"] {
		t.Errorf("fork msg[1] content = %v, want %v", forkMsgs[1]["content"], srcMsgs[1]["content"])
	}
	for _, m := range forkMsgs {
		if m["content"] == srcMsgs[2]["content"] {
			t.Errorf("fork copied message past the fork point: %v", m)
		}
	}
	// Parent chain is remapped onto the fork's own message ids.
	if forkMsgs[0]["parent_id"] != nil {
		t.Errorf("fork root parent_id = %v, want nil", forkMsgs[0]["parent_id"])
	}
	forkMsg2ID := msgIDOf(t, forkMsgs[1])
	if got, _ := forkMsgs[1]["parent_id"].(float64); int64(got) != msgIDOf(t, forkMsgs[0]) {
		t.Errorf("fork msg[1] parent_id = %v, want %d", forkMsgs[1]["parent_id"], msgIDOf(t, forkMsgs[0]))
	}

	// leaf_message_id points at the fork message.
	forkSess := getSessionRPC(t, rpc, forkID)
	leaf, ok := forkSess["leaf_message_id"].(float64)
	if !ok {
		t.Fatalf("fork leaf_message_id = %v, want a number", forkSess["leaf_message_id"])
	}
	if int64(leaf) != forkMsg2ID {
		t.Errorf("fork leaf_message_id = %d, want fork message id %d", int64(leaf), forkMsg2ID)
	}
}

func contentsOf(msgs []map[string]any) []any {
	out := make([]any, 0, len(msgs))
	for _, m := range msgs {
		out = append(out, m["content"])
	}
	return out
}
