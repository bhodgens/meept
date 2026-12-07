//go:build e2e

// Package sessionorigin is the 00T gate suite for the session-origin-views
// tree (plans/session-origin-views/master.md). It pins contracts C1-C3 on
// the contract surface reachable from the hermetic harness:
//
//	C1  origin value set ("tui"|"cli"|"gui"|"voice"|"employee"|"agent"|
//	    "mcp"|"telegram"|"daemon"|"" = legacy)
//	C2  session.list {"origin_any":[...],"limit":N} (absent = ALL) and
//	    GET /api/v1/sessions?origin=a,b (absent = ALL)
//	C3  list rows gain "origin" (string) and "agents" (array of strings)
//
// Scenario ids (manifest + gate matrix): session-origin-01 .. -05.
//
// COVERAGE GAP (reported, not faked): the voice, employee, mcp and telegram
// creation stamps are NOT reachable from a hermetic e2e boot — the voice
// child needs telephony credentials, the employee ensure path fires only
// inside an ACP dispatch executor, the harness config disables the MCP
// transport, and telegram needs the network. C1 stamps for those origins
// are covered unit-side by leaf 02's own tests; this suite pins the two
// surfaces the harness CAN drive: CLI `session create` -> "cli" and
// POST /api/v1/sessions -> "gui" (leaf 02 ruling T2).
package sessionorigin

import (
	"bytes"
	"crypto/tls"
	"encoding/json"
	"io"
	"net/http"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/bhodgens/meept/e2e/harness"
)

// --- helpers -------------------------------------------------------------

// rpcList calls session.list over the sandbox socket and returns the rows.
func rpcList(t *testing.T, s *harness.Stack, params map[string]any) []map[string]any {
	t.Helper()
	rpc := harness.DialRPC(t, s.SocketPath)
	result := rpc.CallResult("session.list", params)
	return rowsOf(t, "session.list", result)
}

// rowsOf extracts result["sessions"] as row objects.
func rowsOf(t *testing.T, what string, result map[string]any) []map[string]any {
	t.Helper()
	raw, ok := result["sessions"].([]any)
	if !ok {
		t.Fatalf("%s: result has no \"sessions\" array: %v", what, result)
	}
	rows := make([]map[string]any, 0, len(raw))
	for _, e := range raw {
		row, ok := e.(map[string]any)
		if !ok {
			t.Fatalf("%s: session entry is not an object: %v", what, e)
		}
		rows = append(rows, row)
	}
	return rows
}

// namesOf returns the sorted set of row names.
func namesOf(rows []map[string]any) []string {
	out := make([]string, 0, len(rows))
	for _, r := range rows {
		if n, ok := r["name"].(string); ok {
			out = append(out, n)
		}
	}
	sort.Strings(out)
	return out
}

// rowByName returns the row with the given name (fails if absent/ambiguous).
func rowByName(t *testing.T, rows []map[string]any, name string) map[string]any {
	t.Helper()
	var found map[string]any
	n := 0
	for _, r := range rows {
		if r["name"] == name {
			found = r
			n++
		}
	}
	if n != 1 {
		t.Fatalf("want exactly 1 row named %q, got %d (rows: %v)", name, n, namesOf(rows))
	}
	return found
}

// stringList reads row[key] as a string slice, reporting presence.
func stringList(row map[string]any, key string) ([]string, bool) {
	v, ok := row[key]
	if !ok || v == nil {
		return nil, false
	}
	switch t := v.(type) {
	case []string:
		return t, true
	case []any:
		out := make([]string, 0, len(t))
		for _, e := range t {
			str, isStr := e.(string)
			if !isStr {
				return nil, false
			}
			out = append(out, str)
		}
		return out, true
	}
	return nil, false
}

// httpClient talks to the scratch daemon's self-signed TLS listener
// (require_auth=false in the harness config).
func httpClient() *http.Client {
	return &http.Client{
		Timeout: 15 * time.Second,
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, //nolint:gosec // self-signed scratch cert
		},
	}
}

// httpGetJSON GETs a path on the sandbox daemon and decodes the body.
func httpGetJSON(t *testing.T, s *harness.Stack, path string) map[string]any {
	t.Helper()
	resp, err := httpClient().Get(s.HTTPBaseURL() + path) //nolint:noctx // bounded test call
	if err != nil {
		t.Fatalf("GET %s: %v", path, err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET %s = %d: %s", path, resp.StatusCode, body)
	}
	var out map[string]any
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("GET %s: decode %q: %v", path, body, err)
	}
	return out
}

// httpCreateSession POSTs /api/v1/sessions (the GUI's create path per leaf
// 02 ruling T2) and returns the created row's id.
func httpCreateSession(t *testing.T, s *harness.Stack, name string) string {
	t.Helper()
	payload, _ := json.Marshal(map[string]any{"name": name})
	resp, err := httpClient().Post(s.HTTPBaseURL()+"/api/v1/sessions", "application/json", bytes.NewReader(payload)) //nolint:noctx // bounded test call
	if err != nil {
		t.Fatalf("POST /api/v1/sessions: %v", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("POST /api/v1/sessions = %d: %s", resp.StatusCode, body)
	}
	var out map[string]any
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("POST /api/v1/sessions: decode %q: %v", body, err)
	}
	id, _ := out["id"].(string)
	if id == "" {
		t.Fatalf("POST /api/v1/sessions returned no id: %s", body)
	}
	return id
}

// --- session-origin-01: origin column present on rows --------------------

// TestSessionOrigin01OriginColumnPresent pins C3's origin key: every row in
// a session.list result carries "origin" as a string (C1 value set).
// RED reason: today no row carries an "origin" key — the column and the
// row field do not exist yet.
func TestSessionOrigin01OriginColumnPresent(t *testing.T) {
	s := harness.Start(t)

	// Two rows via the RPC surface, one via CLI — every list row must
	// carry the key, whatever created it.
	s.CreateSession(t, "gate-01-cli", s.ProjectDir)
	rpc := harness.DialRPC(t, s.SocketPath)
	rpc.CallResult("session.create", map[string]any{"name": "gate-01-rpc"})

	rows := rpcList(t, s, map[string]any{"limit": 200})
	if len(rows) < 2 {
		t.Fatalf("session-origin-01: want >=2 rows, got %v", namesOf(rows))
	}
	var missing []string
	for _, row := range rows {
		origin, ok := row["origin"]
		if !ok {
			name, _ := row["name"].(string)
			missing = append(missing, name)
			continue
		}
		if _, isStr := origin.(string); !isStr {
			t.Errorf("session-origin-01: row %v has non-string origin %T (C1: origin is a string; \"\" = legacy)", row["id"], origin)
		}
	}
	if len(missing) > 0 {
		t.Errorf("session-origin-01: %d row(s) have NO \"origin\" key: %v — "+
			"contract C3 requires origin on every list row (RED until leaf 01)",
			len(missing), missing)
	}
}

// --- session-origin-02: creation stamps ----------------------------------

// TestSessionOrigin02CreationStamps pins C1 stamps on the creation paths
// reachable from the harness: the CLI (`meept session create` -> "cli",
// cmd/meept/session.go anchor) and the GUI's HTTP route
// (POST /api/v1/sessions -> "gui", leaf 02 ruling T2). Voice/employee/mcp/
// telegram are unreachable hermetically — see the package comment.
// RED reason: rows arrive without an "origin" key at all.
func TestSessionOrigin02CreationStamps(t *testing.T) {
	s := harness.Start(t)

	cliID := s.CreateSession(t, "gate-02-cli", s.ProjectDir)
	guiID := httpCreateSession(t, s, "gate-02-gui")

	rows := rpcList(t, s, map[string]any{"limit": 200})
	byID := map[string]map[string]any{}
	for _, r := range rows {
		if id, ok := r["id"].(string); ok {
			byID[id] = r
		}
	}

	for _, tc := range []struct{ id, name, want string }{
		{cliID, "gate-02-cli", "cli"},
		{guiID, "gate-02-gui", "gui"},
	} {
		row, ok := byID[tc.id]
		if !ok {
			t.Errorf("session-origin-02: created session %q (%s) missing from session.list", tc.name, tc.id)
			continue
		}
		origin, has := row["origin"]
		if !has {
			t.Errorf("session-origin-02: %q row has no \"origin\" key, want %q — "+
				"creation sites stamp no origin yet (RED until leaf 02)", tc.name, tc.want)
			continue
		}
		if got, _ := origin.(string); got != tc.want {
			t.Errorf("session-origin-02: %q row origin = %q, want %q (C1 stamp for this creation site)",
				tc.name, got, tc.want)
		}
	}
}

// --- session-origin-03: origin_any filter via bus RPC --------------------

// TestSessionOrigin03OriginAnyFilterRPC pins C2 on the bus RPC surface:
// session.list {"origin_any":[...]} keeps exactly the matching rows; absent
// origin_any lists everything (legacy identity).
// RED reason: today the param is ignored, so an {"gui"}-only filter still
// returns the "cli" row — a behavior assertion failure, not a decode error.
func TestSessionOrigin03OriginAnyFilterRPC(t *testing.T) {
	s := harness.Start(t)

	s.CreateSession(t, "gate-03-cli", s.ProjectDir) // stamped cli (C1, leaf 02 anchor)
	httpCreateSession(t, s, "gate-03-gui")          // stamped gui (leaf 02 ruling T2)

	// A1: origin_any=["gui"] -> only the gui row among our gate rows.
	filtered := namesOf(rpcList(t, s, map[string]any{"origin_any": []string{"gui"}, "limit": 200}))
	if !contains(filtered, "gate-03-gui") {
		t.Errorf("session-origin-03: origin_any=[\"gui\"] dropped the gui row: %v", filtered)
	}
	if contains(filtered, "gate-03-cli") {
		t.Errorf("session-origin-03: origin_any=[\"gui\"] still returned the cli row "+
			"(filter ignored — RED until leaf 03): %v", filtered)
	}

	// A2: multi-value filter keeps both stamped rows.
	multi := namesOf(rpcList(t, s, map[string]any{"origin_any": []string{"gui", "cli"}, "limit": 200}))
	for _, want := range []string{"gate-03-gui", "gate-03-cli"} {
		if !contains(multi, want) {
			t.Errorf("session-origin-03: origin_any=[\"gui\",\"cli\"] missing row %q: %v", want, multi)
		}
	}

	// A3: absent origin_any = ALL — must be a superset of any filtered set
	// (legacy listing identity, no narrowing, no weakening).
	all := namesOf(rpcList(t, s, map[string]any{"limit": 200}))
	for _, name := range filtered {
		if !contains(all, name) {
			t.Errorf("session-origin-03: unfiltered list lost row %q present under filter: all=%v filtered=%v", name, all, filtered)
		}
	}
	for _, want := range []string{"gate-03-gui", "gate-03-cli"} {
		if !contains(all, want) {
			t.Errorf("session-origin-03: absent origin_any must list ALL; %q missing: %v", want, all)
		}
	}
}

// --- session-origin-04: HTTP ?origin= filter + legacy identity -----------

// TestSessionOrigin04OriginFilterHTTP pins C2 on the HTTP surface:
// GET /api/v1/sessions?origin=a,b filters; absent param = the exact same
// set as the unfiltered listing (legacy byte-identity of the default view).
// RED reason: today the query param is ignored, so ?origin=cli returns the
// gui row too.
func TestSessionOrigin04OriginFilterHTTP(t *testing.T) {
	s := harness.Start(t)

	s.CreateSession(t, "gate-04-cli", s.ProjectDir)
	httpCreateSession(t, s, "gate-04-gui")

	unfiltered := namesOf(rowsOf(t, "GET /api/v1/sessions", httpGetJSON(t, s, "/api/v1/sessions")))
	for _, want := range []string{"gate-04-cli", "gate-04-gui"} {
		if !contains(unfiltered, want) {
			t.Fatalf("session-origin-04: unfiltered GET /api/v1/sessions missing %q: %v", want, unfiltered)
		}
	}

	filtered := namesOf(rowsOf(t, "GET /api/v1/sessions?origin=cli", httpGetJSON(t, s, "/api/v1/sessions?origin=cli")))
	if !contains(filtered, "gate-04-cli") {
		t.Errorf("session-origin-04: ?origin=cli dropped the cli row: %v", filtered)
	}
	if contains(filtered, "gate-04-gui") {
		t.Errorf("session-origin-04: ?origin=cli still returned the gui row "+
			"(param ignored — RED until leaf 03): %v", filtered)
	}

	multi := namesOf(rowsOf(t, "GET /api/v1/sessions?origin=cli,gui", httpGetJSON(t, s, "/api/v1/sessions?origin=cli,gui")))
	for _, want := range []string{"gate-04-cli", "gate-04-gui"} {
		if !contains(multi, want) {
			t.Errorf("session-origin-04: ?origin=cli,gui missing row %q: %v", want, multi)
		}
	}

	// Legacy identity: the filtered set must be a SUBSET of the absent-
	// param set (absent = ALL; a filter can never surface rows the
	// unfiltered list hides).
	for _, name := range multi {
		if !contains(unfiltered, name) {
			t.Errorf("session-origin-04: ?origin= surfaced %q, absent param did not — absent must be the superset", name)
		}
	}
}

// --- session-origin-05: rows carry the agents array -----------------------

// TestSessionOrigin05AgentsArray pins C3's agents key: a session whose
// messages were saved with differing agent_id values lists the DISTINCT
// agents on its session.list row. The agents array rides the RPC create +
// session.messages.save surface the store already supports (Message.AgentID
// is persisted today — the row PROJECTION is what's missing).
// RED reason: today the row has no "agents" key.
func TestSessionOrigin05AgentsArray(t *testing.T) {
	s := harness.Start(t)
	rpc := harness.DialRPC(t, s.SocketPath)

	created := rpc.CallResult("session.create", map[string]any{"name": "gate-05-agents"})
	sessionID, _ := created["id"].(string)
	if sessionID == "" {
		t.Fatalf("session-origin-05: session.create returned no id: %v", created)
	}

	now := time.Now()
	messages := []map[string]any{
		{"id": 1, "session_id": sessionID, "role": "user", "content": "ask atlas",
			"timestamp": now.Format(time.RFC3339Nano), "entry_type": "message",
			"branch_id": "main", "agent_id": "atlas"},
		{"id": 2, "session_id": sessionID, "role": "assistant", "content": "borg replies",
			"timestamp": now.Add(time.Second).Format(time.RFC3339Nano), "entry_type": "message",
			"branch_id": "main", "agent_id": "borg"},
	}
	save := rpc.Call("session.messages.save", map[string]any{
		"session_id": sessionID,
		"messages":   messages,
	})
	if e, ok := save["error"]; ok && e != nil {
		t.Fatalf("session-origin-05: session.messages.save error: %v", e)
	}
	// The save must actually persist (the store supports agent_id today);
	// if this fails, the fixture itself is broken, not the gate.
	msgs := rpc.CallResult("session.messages.get", map[string]any{"session_id": sessionID, "limit": 10})
	if got, _ := msgs["messages"].([]any); len(got) != 2 {
		t.Fatalf("session-origin-05: fixture save did not persist 2 messages: %v", msgs)
	}

	row := rowByName(t, rpcList(t, s, map[string]any{"limit": 200}), "gate-05-agents")
	agents, has := stringList(row, "agents")
	if !has {
		t.Errorf("session-origin-05: row has no \"agents\" array (C3) — "+
			"list rows project no agent set yet (RED until leaf 01/03): %v", keysOf(row))
	} else {
		sort.Strings(agents)
		if strings.Join(agents, ",") != "atlas,borg" {
			t.Errorf("session-origin-05: row agents = %v, want [atlas borg] (DISTINCT non-empty message agent_ids)", agents)
		}
	}

	// C3 is additive-never-absent: EVERY row carries the key (a session
	// with no agent-tagged messages gets an empty list, not a missing key).
	for _, r := range rpcList(t, s, map[string]any{"limit": 200}) {
		if _, ok := stringList(r, "agents"); !ok {
			t.Errorf("session-origin-05: row %q has no \"agents\" array (C3: every row carries agents, empty allowed)", r["name"])
			break // one report per run is enough — every row fails today
		}
	}
}

// --- small utils ----------------------------------------------------------

func contains(xs []string, x string) bool {
	for _, v := range xs {
		if v == x {
			return true
		}
	}
	return false
}

func keysOf(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
