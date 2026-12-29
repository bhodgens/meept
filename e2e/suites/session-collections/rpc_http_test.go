//go:build e2e

// Backend test gate (plans/20261228-collections/01-backend/00T-backend-tests.md
// T3; master contract C4; matrix F7/F8): RPC session.collection.* topics and
// HTTP /api/v1/session-collections routes over a real harness daemon.
//
// RED intent: the RPC topics are unregistered (method not found) and every
// HTTP route answers 404 until 03-collections-surfaces lands. TESTS ONLY - no
// production code lives here.
package session_collections_test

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

var surfCollectionKeys = []string{
	"id", "name", "description", "owner_id", "created_at", "updated_at", "member_ids", "automation_ids",
}

var surfMemberKeys = []string{
	"collection_id", "session_id", "position", "note", "added_at", "added_by",
}

var surfAutomationKeys = []string{
	"collection_id", "automation_id", "position", "added_at", "added_by",
}

func surfHTTPClient() *http.Client {
	return &http.Client{
		Timeout: 15 * time.Second,
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, //nolint:gosec // self-signed scratch cert
		},
	}
}

// surfDo issues one HTTP request against the harness daemon and decodes an
// optional JSON object body.
func surfDo(t *testing.T, s *harness.Stack, method, path string, body any) (int, map[string]any, []byte) {
	t.Helper()
	var rdr io.Reader
	if body != nil {
		payload, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("%s %s: marshal body: %v", method, path, err)
		}
		rdr = bytes.NewReader(payload)
	}
	req, err := http.NewRequest(method, s.HTTPBaseURL()+path, rdr)
	if err != nil {
		t.Fatalf("%s %s: build request: %v", method, path, err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := surfHTTPClient().Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("%s %s: read body: %v", method, path, err)
	}
	var out map[string]any
	if len(bytes.TrimSpace(raw)) > 0 {
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatalf("%s %s = %d: decode %q: %v", method, path, resp.StatusCode, raw, err)
		}
	}
	return resp.StatusCode, out, raw
}

func surfAssertExactKeys(t *testing.T, what string, obj map[string]any, want ...string) {
	t.Helper()
	got := make([]string, 0, len(obj))
	for k := range obj {
		got = append(got, k)
	}
	sort.Strings(got)
	sortedWant := append([]string(nil), want...)
	sort.Strings(sortedWant)
	if strings.Join(got, ",") != strings.Join(sortedWant, ",") {
		t.Errorf("%s keys = %v, want exactly %v", what, got, sortedWant)
	}
}

func surfCreateSession(t *testing.T, rpc *harness.RPCClient, name string) string {
	t.Helper()
	res := rpc.CallResult("session.create", map[string]any{"name": name})
	id, _ := res["id"].(string)
	if id == "" {
		t.Fatalf("session.create(%q) returned no id: %v", name, res)
	}
	return id
}

func surfCollectIDs(rows []any) []string {
	out := make([]string, 0, len(rows))
	for _, rowAny := range rows {
		row, ok := rowAny.(map[string]any)
		if !ok {
			continue
		}
		if id, ok := row["id"].(string); ok {
			out = append(out, id)
		}
	}
	sort.Strings(out)
	return out
}

func surfJSONStrings(t *testing.T, what string, v any) []string {
	t.Helper()
	raw, ok := v.([]any)
	if !ok {
		t.Fatalf("%s is not a JSON array: %v (%T)", what, v, v)
	}
	out := make([]string, 0, len(raw))
	for _, item := range raw {
		str, ok := item.(string)
		if !ok {
			t.Fatalf("%s entry is not a string: %v (%T)", what, item, item)
		}
		out = append(out, str)
	}
	return out
}

func surfAssertCollection(t *testing.T, what string, obj map[string]any) {
	t.Helper()
	surfAssertExactKeys(t, what, obj, surfCollectionKeys...)
	if id, _ := obj["id"].(string); !strings.HasPrefix(id, "coll-") {
		t.Errorf("%s id = %v, want coll- prefix", what, obj["id"])
	}
	for _, key := range []string{"name", "description", "owner_id", "created_at", "updated_at"} {
		if _, ok := obj[key].(string); !ok {
			t.Errorf("%s %s is not a string: %v", what, key, obj[key])
		}
	}
	if _, ok := obj["member_ids"].([]any); !ok {
		t.Errorf("%s member_ids is not an array: %v", what, obj["member_ids"])
	}
	if _, ok := obj["automation_ids"].([]any); !ok {
		t.Errorf("%s automation_ids is not an array: %v", what, obj["automation_ids"])
	}
}

func surfAssertAutomation(t *testing.T, what string, obj map[string]any, collectionID string) {
	t.Helper()
	surfAssertExactKeys(t, what, obj, surfAutomationKeys...)
	if obj["collection_id"] != collectionID {
		t.Errorf("%s collection_id = %v, want %s", what, obj["collection_id"], collectionID)
	}
	if id, _ := obj["automation_id"].(string); id == "" {
		t.Errorf("%s automation_id is empty: %v", what, obj["automation_id"])
	}
	if _, ok := obj["position"].(float64); !ok {
		t.Errorf("%s position is not a number: %v", what, obj["position"])
	}
	if addedAt, _ := obj["added_at"].(string); addedAt == "" {
		t.Errorf("%s added_at is empty", what)
	}
	if _, ok := obj["added_by"].(string); !ok {
		t.Errorf("%s added_by is not a string: %v", what, obj["added_by"])
	}
}

func TestCollectionSurfaces(t *testing.T) {
	s := harness.Start(t)
	rpc := harness.DialRPC(t, s.SocketPath)
	sidA := surfCreateSession(t, rpc, "collection-a")
	sidB := surfCreateSession(t, rpc, "collection-b")
	sidC := surfCreateSession(t, rpc, "collection-c")

	// --- RPC arm (F7) ---

	createRes := rpc.CallResult("session.collection.create", map[string]any{
		"name":           "work",
		"description":    "work sessions",
		"session_ids":    []string{sidA, sidB},
		"automation_ids": []string{"auto-rpc-1"},
	})
	collectionAny, ok := createRes["collection"].(map[string]any)
	if !ok {
		t.Fatalf("session.collection.create result = %v, want {collection: Collection}", createRes)
	}
	surfAssertCollection(t, "Collection (rpc create)", collectionAny)
	collectionID, _ := collectionAny["id"].(string)
	if collectionAny["name"] != "work" {
		t.Errorf("create name = %v, want work", collectionAny["name"])
	}
	if collectionAny["description"] != "work sessions" {
		t.Errorf("create description = %v, want %q", collectionAny["description"], "work sessions")
	}
	memberIDs := surfJSONStrings(t, "create member_ids", collectionAny["member_ids"])
	if strings.Join(memberIDs, ",") != strings.Join([]string{sidA, sidB}, ",") {
		t.Errorf("create member_ids = %v, want [%s %s] (in order)", memberIDs, sidA, sidB)
	}
	if autoIDs := surfJSONStrings(t, "create automation_ids", collectionAny["automation_ids"]); strings.Join(autoIDs, ",") != "auto-rpc-1" {
		t.Errorf("create automation_ids = %v, want [auto-rpc-1]", autoIDs)
	}

	// Duplicate name over RPC returns an error envelope.
	dup := rpc.CallError("session.collection.create", map[string]any{"name": "work"})
	if dup["error"] == nil {
		t.Errorf("duplicate session.collection.create returned no error: %v", dup)
	}

	// list
	listRes := rpc.CallResult("session.collection.list", map[string]any{})
	rows, ok := listRes["collections"].([]any)
	if !ok {
		t.Fatalf("session.collection.list result = %v, want {collections: [...]}", listRes)
	}
	if len(rows) == 0 {
		t.Fatalf("session.collection.list = %v, want at least the created collection", listRes)
	}
	for _, rowAny := range rows {
		row, ok := rowAny.(map[string]any)
		if !ok {
			t.Fatalf("session.collection.list row is not an object: %v", rowAny)
		}
		surfAssertCollection(t, "Collection (rpc list)", row)
	}
	if ids := surfCollectIDs(rows); !surfContainsString(ids, collectionID) {
		t.Errorf("session.collection.list ids = %v, missing %s", ids, collectionID)
	}

	// get
	getRes := rpc.CallResult("session.collection.get", map[string]any{"collection_id": collectionID})
	surfAssertExactKeys(t, "session.collection.get result", getRes, "collection", "members", "automations")
	gotColl, ok := getRes["collection"].(map[string]any)
	if !ok {
		t.Fatalf("session.collection.get collection is not an object: %v", getRes)
	}
	surfAssertCollection(t, "Collection (rpc get)", gotColl)
	if gotColl["id"] != collectionID {
		t.Errorf("get collection id = %v, want %s", gotColl["id"], collectionID)
	}
	memberRows, ok := getRes["members"].([]any)
	if !ok {
		t.Fatalf("session.collection.get members is not an array: %v", getRes)
	}
	if len(memberRows) != 2 {
		t.Fatalf("session.collection.get members len = %d, want 2: %v", len(memberRows), memberRows)
	}
	for i, memberAny := range memberRows {
		row, ok := memberAny.(map[string]any)
		if !ok {
			t.Fatalf("member[%d] is not an object: %v", i, memberAny)
		}
		surfAssertExactKeys(t, "CollectionMember (rpc get)", row, surfMemberKeys...)
		if row["collection_id"] != collectionID {
			t.Errorf("member[%d] collection_id = %v, want %s", i, row["collection_id"], collectionID)
		}
		if row["note"] != "" {
			t.Errorf("member[%d] note = %v, want empty for create-time members", i, row["note"])
		}
		if row["added_by"] != "" {
			t.Errorf("member[%d] added_by = %v, want empty (no owner)", i, row["added_by"])
		}
		if pos, _ := row["position"].(float64); int(pos) != i {
			t.Errorf("member[%d] position = %v, want %d", i, row["position"], i)
		}
		if addedAt, _ := row["added_at"].(string); addedAt == "" {
			t.Errorf("member[%d] added_at is empty", i)
		}
	}
	if ids := surfJSONStrings(t, "get member_ids", gotColl["member_ids"]); strings.Join(ids, ",") != strings.Join([]string{sidA, sidB}, ",") {
		t.Errorf("get member_ids = %v, want [%s %s]", ids, sidA, sidB)
	}
	automationRows, ok := getRes["automations"].([]any)
	if !ok {
		t.Fatalf("session.collection.get automations is not an array: %v", getRes)
	}
	if len(automationRows) != 1 {
		t.Fatalf("session.collection.get automations len = %d, want 1: %v", len(automationRows), automationRows)
	}
	autoRow, ok := automationRows[0].(map[string]any)
	if !ok {
		t.Fatalf("automation[0] is not an object: %v", automationRows[0])
	}
	surfAssertAutomation(t, "CollectionAutomation (rpc get)", autoRow, collectionID)
	if autoRow["automation_id"] != "auto-rpc-1" {
		t.Errorf("automation[0] automation_id = %v, want auto-rpc-1", autoRow["automation_id"])
	}
	if autoIDs := surfJSONStrings(t, "get automation_ids", gotColl["automation_ids"]); strings.Join(autoIDs, ",") != "auto-rpc-1" {
		t.Errorf("get automation_ids = %v, want [auto-rpc-1]", autoIDs)
	}

	// Unknown id -> error mentioning not found.
	missing := rpc.CallError("session.collection.get", map[string]any{"collection_id": "coll-missing"})
	if missing["error"] == nil {
		t.Errorf("session.collection.get(coll-missing) returned no error: %v", missing)
	} else if msg := strings.ToLower(surfJSONString(missing["error"])); !strings.Contains(msg, "not found") {
		t.Errorf("session.collection.get(coll-missing) error = %v, want message mentioning not found", missing["error"])
	}

	// gh#539: pre-existing session.* proxies promote the session handler's
	// {"error": ...} envelope to a JSON-RPC error like session.collection.*.
	if pre := rpc.CallError("session.get", map[string]any{"session_id": "session-nope"}); pre["error"] == nil {
		t.Errorf("gh#539: session.get(unknown) returned no JSON-RPC error: %v", pre)
	}

	// update
	updRes := rpc.CallResult("session.collection.update", map[string]any{
		"collection_id": collectionID,
		"name":          "work-renamed",
	})
	updColl, ok := updRes["collection"].(map[string]any)
	if !ok {
		t.Fatalf("session.collection.update result = %v, want {collection: Collection}", updRes)
	}
	surfAssertCollection(t, "Collection (rpc update)", updColl)
	if updColl["name"] != "work-renamed" {
		t.Errorf("update name = %v, want work-renamed", updColl["name"])
	}
	if updColl["description"] != "work sessions" {
		t.Errorf("update description = %v, want nil field left unchanged (%q)", updColl["description"], "work sessions")
	}

	// add_member
	addRes := rpc.CallResult("session.collection.add_member", map[string]any{
		"collection_id": collectionID,
		"session_id":    sidC,
		"note":          "extra",
	})
	addColl, ok := addRes["collection"].(map[string]any)
	if !ok {
		t.Fatalf("session.collection.add_member result = %v, want {collection: Collection}", addRes)
	}
	surfAssertCollection(t, "Collection (rpc add_member)", addColl)
	if ids := surfJSONStrings(t, "add_member member_ids", addColl["member_ids"]); !surfContainsString(ids, sidC) {
		t.Errorf("add_member member_ids = %v, missing %s", ids, sidC)
	}

	// remove_member
	rmRes := rpc.CallResult("session.collection.remove_member", map[string]any{
		"collection_id": collectionID,
		"session_id":    sidC,
	})
	rmColl, ok := rmRes["collection"].(map[string]any)
	if !ok {
		t.Fatalf("session.collection.remove_member result = %v, want {collection: Collection}", rmRes)
	}
	surfAssertCollection(t, "Collection (rpc remove_member)", rmColl)
	if ids := surfJSONStrings(t, "remove_member member_ids", rmColl["member_ids"]); surfContainsString(ids, sidC) {
		t.Errorf("remove_member member_ids = %v, still contains %s", ids, sidC)
	}

	// add/remove automation member over RPC (gh#541).
	addAutoRes := rpc.CallResult("session.collection.add_member", map[string]any{
		"collection_id": collectionID,
		"automation_id": "auto-rpc-2",
	})
	addAutoColl, ok := addAutoRes["collection"].(map[string]any)
	if !ok {
		t.Fatalf("session.collection.add_member(automation) result = %v, want {collection: Collection}", addAutoRes)
	}
	surfAssertCollection(t, "Collection (rpc add automation)", addAutoColl)
	addAutoIDs := surfJSONStrings(t, "add_member automation_ids", addAutoColl["automation_ids"])
	if strings.Join(addAutoIDs, ",") != "auto-rpc-1,auto-rpc-2" {
		t.Errorf("add_member automation_ids = %v, want [auto-rpc-1 auto-rpc-2]", addAutoIDs)
	}
	// Both session_id and automation_id -> error.
	bothRes := rpc.CallError("session.collection.add_member", map[string]any{
		"collection_id": collectionID,
		"session_id":    sidC,
		"automation_id": "auto-rpc-both",
	})
	if bothRes["error"] == nil {
		t.Errorf("add_member with session_id+automation_id returned no error: %v", bothRes)
	}
	// Neither -> error.
	neitherRes := rpc.CallError("session.collection.add_member", map[string]any{
		"collection_id": collectionID,
	})
	if neitherRes["error"] == nil {
		t.Errorf("add_member with neither id returned no error: %v", neitherRes)
	}
	rmAutoRes := rpc.CallResult("session.collection.remove_member", map[string]any{
		"collection_id": collectionID,
		"automation_id": "auto-rpc-2",
	})
	rmAutoColl, ok := rmAutoRes["collection"].(map[string]any)
	if !ok {
		t.Fatalf("session.collection.remove_member(automation) result = %v, want {collection: Collection}", rmAutoRes)
	}
	surfAssertCollection(t, "Collection (rpc remove automation)", rmAutoColl)
	if ids := surfJSONStrings(t, "remove_member automation_ids", rmAutoColl["automation_ids"]); strings.Join(ids, ",") != "auto-rpc-1" {
		t.Errorf("remove_member automation_ids = %v, want [auto-rpc-1]", ids)
	}
	bothRmRes := rpc.CallError("session.collection.remove_member", map[string]any{
		"collection_id": collectionID,
		"session_id":    sidC,
		"automation_id": "auto-rpc-1",
	})
	if bothRmRes["error"] == nil {
		t.Errorf("remove_member with session_id+automation_id returned no error: %v", bothRmRes)
	}

	// delete (RPC) on a throwaway collection -> {}
	delTargetRes := rpc.CallResult("session.collection.create", map[string]any{"name": "rpc-delete-target"})
	delTarget, ok := delTargetRes["collection"].(map[string]any)
	if !ok {
		t.Fatalf("session.collection.create(delete target) = %v", delTargetRes)
	}
	delID, _ := delTarget["id"].(string)
	delRes := rpc.CallResult("session.collection.delete", map[string]any{"collection_id": delID})
	if len(delRes) != 0 {
		t.Errorf("session.collection.delete result = %v, want {}", delRes)
	}
	if after := rpc.CallError("session.collection.get", map[string]any{"collection_id": delID}); after["error"] == nil {
		t.Errorf("session.collection.get after delete returned no error: %v", after)
	}

	// Deleting a session over RPC removes it from the collection.
	rpc.CallResult("session.delete", map[string]any{"id": sidB})
	afterDelRes := rpc.CallResult("session.collection.get", map[string]any{"collection_id": collectionID})
	afterDelColl, ok := afterDelRes["collection"].(map[string]any)
	if !ok {
		t.Fatalf("session.collection.get after session.delete = %v", afterDelRes)
	}
	afterIDs := surfJSONStrings(t, "member_ids after session.delete", afterDelColl["member_ids"])
	if len(afterIDs) != 1 || afterIDs[0] != sidA {
		t.Errorf("member_ids after session.delete = %v, want [%s]", afterIDs, sidA)
	}
	afterMembers, ok := afterDelRes["members"].([]any)
	if !ok || len(afterMembers) != 1 {
		t.Errorf("members after session.delete = %v, want 1 member (%s)", afterDelRes["members"], sidA)
	}

	// --- HTTP arm (F8) ---

	status, created, raw := surfDo(t, s, http.MethodPost, "/api/v1/session-collections", map[string]any{
		"name":           "http-coll",
		"description":    "via http",
		"session_ids":    []string{sidA},
		"automation_ids": []string{"auto-http-1"},
	})
	if status != http.StatusCreated {
		t.Fatalf("POST /api/v1/session-collections = %d, want 201: %s", status, raw)
	}
	surfAssertCollection(t, "Collection (http create)", created)
	httpID, _ := created["id"].(string)
	if created["name"] != "http-coll" {
		t.Errorf("http create name = %v, want http-coll", created["name"])
	}
	if ids := surfJSONStrings(t, "http create member_ids", created["member_ids"]); !surfContainsString(ids, sidA) {
		t.Errorf("http create member_ids = %v, missing %s", ids, sidA)
	}
	if ids := surfJSONStrings(t, "http create automation_ids", created["automation_ids"]); strings.Join(ids, ",") != "auto-http-1" {
		t.Errorf("http create automation_ids = %v, want [auto-http-1]", ids)
	}

	// GET list
	status, listBody, raw := surfDo(t, s, http.MethodGet, "/api/v1/session-collections", nil)
	if status != http.StatusOK {
		t.Fatalf("GET /api/v1/session-collections = %d, want 200: %s", status, raw)
	}
	httpRows, ok := listBody["collections"].([]any)
	if !ok || len(httpRows) == 0 {
		t.Fatalf("GET /api/v1/session-collections body = %v, want {collections: [...]}", listBody)
	}
	for _, rowAny := range httpRows {
		row, ok := rowAny.(map[string]any)
		if !ok {
			t.Fatalf("http list row is not an object: %v", rowAny)
		}
		surfAssertCollection(t, "Collection (http list)", row)
	}
	if ids := surfCollectIDs(httpRows); !surfContainsString(ids, httpID) {
		t.Errorf("http list ids = %v, missing %s", ids, httpID)
	}

	// GET by id
	status, getBody, raw := surfDo(t, s, http.MethodGet, "/api/v1/session-collections/"+httpID, nil)
	if status != http.StatusOK {
		t.Fatalf("GET /api/v1/session-collections/%s = %d, want 200: %s", httpID, status, raw)
	}
	surfAssertExactKeys(t, "http get result", getBody, "collection", "members", "automations")
	httpColl, ok := getBody["collection"].(map[string]any)
	if !ok {
		t.Fatalf("http get collection is not an object: %v", getBody)
	}
	surfAssertCollection(t, "Collection (http get)", httpColl)
	httpMembers, ok := getBody["members"].([]any)
	if !ok || len(httpMembers) != 1 {
		t.Fatalf("http get members = %v, want 1 member (%s)", getBody["members"], sidA)
	}
	httpAutomations, ok := getBody["automations"].([]any)
	if !ok || len(httpAutomations) != 1 {
		t.Fatalf("http get automations = %v, want 1 automation (auto-http-1)", getBody["automations"])
	}
	httpAutoRow, ok := httpAutomations[0].(map[string]any)
	if !ok {
		t.Fatalf("http get automation is not an object: %v", httpAutomations[0])
	}
	surfAssertAutomation(t, "CollectionAutomation (http get)", httpAutoRow, httpID)
	if httpAutoRow["automation_id"] != "auto-http-1" {
		t.Errorf("http automation automation_id = %v, want auto-http-1", httpAutoRow["automation_id"])
	}
	memberRow, ok := httpMembers[0].(map[string]any)
	if !ok {
		t.Fatalf("http get member is not an object: %v", httpMembers[0])
	}
	surfAssertExactKeys(t, "CollectionMember (http get)", memberRow, surfMemberKeys...)
	if memberRow["collection_id"] != httpID {
		t.Errorf("http member collection_id = %v, want %s", memberRow["collection_id"], httpID)
	}
	if memberRow["session_id"] != sidA {
		t.Errorf("http member session_id = %v, want %s", memberRow["session_id"], sidA)
	}

	// PATCH rename (description omitted -> unchanged)
	status, patchBody, raw := surfDo(t, s, http.MethodPatch, "/api/v1/session-collections/"+httpID, map[string]any{
		"name": "http-renamed",
	})
	if status != http.StatusOK {
		t.Fatalf("PATCH /api/v1/session-collections/%s = %d, want 200: %s", httpID, status, raw)
	}
	surfAssertCollection(t, "Collection (http patch)", patchBody)
	if patchBody["name"] != "http-renamed" {
		t.Errorf("http patch name = %v, want http-renamed", patchBody["name"])
	}
	if patchBody["description"] != "via http" {
		t.Errorf("http patch description = %v, want unchanged %q", patchBody["description"], "via http")
	}

	// POST member
	status, addBody, raw := surfDo(t, s, http.MethodPost, "/api/v1/session-collections/"+httpID+"/members", map[string]any{
		"session_id": sidC,
		"note":       "http-note",
	})
	if status != http.StatusOK && status != http.StatusCreated {
		t.Fatalf("POST /api/v1/session-collections/%s/members = %d, want 200/201: %s", httpID, status, raw)
	}
	surfAssertCollection(t, "Collection (http add member)", addBody)
	if ids := surfJSONStrings(t, "http add member member_ids", addBody["member_ids"]); !surfContainsString(ids, sidC) {
		t.Errorf("http add member member_ids = %v, missing %s", ids, sidC)
	}

	// DELETE member
	status, rmBody, raw := surfDo(t, s, http.MethodDelete, "/api/v1/session-collections/"+httpID+"/members/"+sidC, nil)
	if status != http.StatusOK {
		t.Fatalf("DELETE /api/v1/session-collections/%s/members/%s = %d, want 200: %s", httpID, sidC, status, raw)
	}
	surfAssertCollection(t, "Collection (http remove member)", rmBody)
	if ids := surfJSONStrings(t, "http remove member member_ids", rmBody["member_ids"]); surfContainsString(ids, sidC) {
		t.Errorf("http remove member member_ids = %v, still contains %s", ids, sidC)
	}

	// Add automation member over HTTP (gh#541).
	status, addAutoBody, raw := surfDo(t, s, http.MethodPost, "/api/v1/session-collections/"+httpID+"/members", map[string]any{
		"automation_id": "auto-http-2",
	})
	if status != http.StatusOK && status != http.StatusCreated {
		t.Fatalf("POST /api/v1/session-collections/%s/members (automation) = %d, want 200/201: %s", httpID, status, raw)
	}
	surfAssertCollection(t, "Collection (http add automation)", addAutoBody)
	if ids := surfJSONStrings(t, "http add automation automation_ids", addAutoBody["automation_ids"]); strings.Join(ids, ",") != "auto-http-1,auto-http-2" {
		t.Errorf("http add automation automation_ids = %v, want [auto-http-1 auto-http-2]", ids)
	}
	// Both session_id and automation_id -> 400.
	status, _, raw = surfDo(t, s, http.MethodPost, "/api/v1/session-collections/"+httpID+"/members", map[string]any{
		"session_id":    sidC,
		"automation_id": "auto-http-both",
	})
	if status != http.StatusBadRequest {
		t.Errorf("POST member with session_id+automation_id = %d, want 400: %s", status, raw)
	}
	// Delete automation member with ?kind=automation.
	status, rmAutoBody, raw := surfDo(t, s, http.MethodDelete, "/api/v1/session-collections/"+httpID+"/members/auto-http-2?kind=automation", nil)
	if status != http.StatusOK {
		t.Fatalf("DELETE /api/v1/session-collections/%s/members/auto-http-2?kind=automation = %d, want 200: %s", httpID, status, raw)
	}
	surfAssertCollection(t, "Collection (http remove automation)", rmAutoBody)
	if ids := surfJSONStrings(t, "http remove automation automation_ids", rmAutoBody["automation_ids"]); strings.Join(ids, ",") != "auto-http-1" {
		t.Errorf("http remove automation automation_ids = %v, want [auto-http-1]", ids)
	}

	// DELETE collection -> 200, then GET -> 404.
	status, _, raw = surfDo(t, s, http.MethodDelete, "/api/v1/session-collections/"+httpID, nil)
	if status != http.StatusOK {
		t.Fatalf("DELETE /api/v1/session-collections/%s = %d, want 200: %s", httpID, status, raw)
	}
	status, _, raw = surfDo(t, s, http.MethodGet, "/api/v1/session-collections/"+httpID, nil)
	if status != http.StatusNotFound {
		t.Errorf("GET deleted collection = %d, want 404: %s", status, raw)
	}

	// Error mapping: duplicate name -> 409; unknown id -> 404; empty name -> 400.
	status, _, raw = surfDo(t, s, http.MethodPost, "/api/v1/session-collections", map[string]any{"name": "work-renamed"})
	if status != http.StatusConflict {
		t.Errorf("POST duplicate name = %d, want 409: %s", status, raw)
	}
	status, _, raw = surfDo(t, s, http.MethodPost, "/api/v1/session-collections", map[string]any{"name": "   "})
	if status != http.StatusBadRequest {
		t.Errorf("POST empty name = %d, want 400: %s", status, raw)
	}
	status, _, raw = surfDo(t, s, http.MethodGet, "/api/v1/session-collections/coll-missing", nil)
	if status != http.StatusNotFound {
		t.Errorf("GET unknown collection = %d, want 404: %s", status, raw)
	}
	status, _, raw = surfDo(t, s, http.MethodPatch, "/api/v1/session-collections/coll-missing", map[string]any{"name": "x"})
	if status != http.StatusNotFound {
		t.Errorf("PATCH unknown collection = %d, want 404: %s", status, raw)
	}
	status, _, raw = surfDo(t, s, http.MethodDelete, "/api/v1/session-collections/coll-missing", nil)
	if status != http.StatusNotFound {
		t.Errorf("DELETE unknown collection = %d, want 404: %s", status, raw)
	}
	status, _, raw = surfDo(t, s, http.MethodPost, "/api/v1/session-collections/coll-missing/members", map[string]any{"session_id": sidA})
	if status != http.StatusNotFound {
		t.Errorf("POST member on unknown collection = %d, want 404: %s", status, raw)
	}
	status, _, raw = surfDo(t, s, http.MethodDelete, "/api/v1/session-collections/coll-missing/members/"+sidA, nil)
	if status != http.StatusNotFound {
		t.Errorf("DELETE member on unknown collection = %d, want 404: %s", status, raw)
	}
}

func surfContainsString(list []string, want string) bool {
	for _, v := range list {
		if v == want {
			return true
		}
	}
	return false
}

func surfJSONString(v any) string {
	switch e := v.(type) {
	case string:
		return e
	case map[string]any:
		if msg, ok := e["message"].(string); ok {
			return msg
		}
	}
	b, _ := json.Marshal(v)
	return string(b)
}
