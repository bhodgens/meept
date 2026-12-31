//go:build e2e

// Package setupapi covers the C4 setup HTTP API and C5 auth planes: the
// identity-scope matrix (401/403/200), remote-plane LocalOnly denials, the
// write-only credential endpoints, the plan/apply/run/verify lifecycle, and
// the unknown-plan error code.
package setupapi

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/bhodgens/meept/e2e/harness"
)

// Fixed raw keys seeded into the scratch users store (only their sha256 hashes
// persist, matching internal/auth's on-disk format).
const (
	humanRoleKey = "e2e-setup-human-key-0123456789abcdef0123456789abcdef"
	apiRoleKey   = "e2e-setup-api-key-0123456789abcdef0123456789abcdef"
)

const setupStatusPath = "/api/v1/setup/status"

// setupStack is a harness.Stack plus the raw keys of the seeded users.
type setupStack struct {
	*harness.Stack
	humanKey  string
	apiKey    string
	usersFile string
}

// sha256Hex returns the hex sha256 digest of raw (the auth store's format).
func sha256Hex(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

// seedUsersStore writes a users store with a human-role key and an api-role
// key at path (0600).
func seedUsersStore(path string) error {
	store := fmt.Sprintf(`{"users":[`+
		`{"id":"user-setup-human","name":"human","keys":[{"id":"key-setup-human","hash":%q,"label":"e2e","role":"human"}]},`+
		`{"id":"user-setup-api","name":"api","keys":[{"id":"key-setup-api","hash":%q,"label":"svc","role":"api"}]}`+
		`]}`, sha256Hex(humanRoleKey), sha256Hex(apiRoleKey))
	return os.WriteFile(path, []byte(store), 0o600)
}

// startSetupAPI boots a hermetic daemon with an auth store holding a human-role
// and an api-role key. require_auth is on with no flat keys, so the daemon
// also provisions $MEEPT_HOME/dev_key for the loopback dev-key path.
func startSetupAPI(t *testing.T, extra ...harness.StartOption) *setupStack {
	t.Helper()
	out := &setupStack{humanKey: humanRoleKey, apiKey: apiRoleKey}
	opts := []harness.StartOption{
		harness.WithPreBootHook(func(s *harness.Stack) error {
			out.usersFile = filepath.Join(s.MeeptHome, "users.json5")
			return seedUsersStore(out.usersFile)
		}),
		harness.WithConfigHook(func(cfg map[string]any) {
			cfg["multiuser"] = map[string]any{
				"enabled":    true,
				"users_file": out.usersFile,
			}
		}),
		harness.WithConfigOverlay(map[string]any{
			"transport.http.require_auth": true,
			"transport.http.websocket":    true,
		}),
	}
	opts = append(opts, extra...)
	out.Stack = harness.Start(t, opts...)
	return out
}

// bindAllInterfaces rewrites the harness-picked loopback listener address to
// 0.0.0.0 on the same port so the suite can dial the daemon through a
// non-loopback local address and present a genuine remote-plane peer.
func bindAllInterfaces(t *testing.T) harness.StartOption {
	t.Helper()
	return harness.WithConfigHook(func(cfg map[string]any) {
		tr, ok := cfg["transport"].(map[string]any)
		if !ok {
			t.Fatalf("setup-api: config has no transport map")
		}
		httpCfg, ok := tr["http"].(map[string]any)
		if !ok {
			t.Fatalf("setup-api: config has no transport.http map")
		}
		addr, ok := httpCfg["addr"].(string)
		if !ok {
			t.Fatalf("setup-api: config transport.http.addr is not a string")
		}
		_, port, err := net.SplitHostPort(addr)
		if err != nil {
			t.Fatalf("setup-api: split transport.http.addr %q: %v", addr, err)
		}
		httpCfg["addr"] = "0.0.0.0:" + port
	})
}

func newHTTPClient() *http.Client {
	return &http.Client{
		Timeout: 20 * time.Second,
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, //nolint:gosec // self-signed scratch cert
		},
	}
}

// doRequest sends one authenticated JSON request to base+path and returns the
// status code and raw response body.
func doRequest(t *testing.T, base, method, path, key string, payload any) (int, []byte) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	var rdr io.Reader
	if payload != nil {
		raw, err := json.Marshal(payload)
		if err != nil {
			t.Fatalf("setup-api: marshal %s %s body: %v", method, path, err)
		}
		rdr = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, base+path, rdr)
	if err != nil {
		t.Fatalf("setup-api: build %s %s: %v", method, path, err)
	}
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	resp, err := newHTTPClient().Do(req)
	if err != nil {
		t.Fatalf("setup-api: %s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("setup-api: read %s %s body: %v", method, path, err)
	}
	return resp.StatusCode, data
}

func decodeJSON(t *testing.T, what string, body []byte) map[string]json.RawMessage {
	t.Helper()
	var out map[string]json.RawMessage
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("setup-api: %s: decode JSON: %v (body: %s)", what, err, body)
	}
	return out
}

func mapKeys(obj map[string]json.RawMessage) []string {
	keys := make([]string, 0, len(obj))
	for k := range obj {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func stringField(t *testing.T, what string, obj map[string]json.RawMessage, key string) string {
	t.Helper()
	raw, ok := obj[key]
	if !ok {
		t.Fatalf("setup-api: %s: missing %q (keys: %v)", what, key, mapKeys(obj))
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		t.Fatalf("setup-api: %s: field %q is not a string: %v", what, key, err)
	}
	return s
}

func boolField(t *testing.T, what string, obj map[string]json.RawMessage, key string) bool {
	t.Helper()
	raw, ok := obj[key]
	if !ok {
		t.Fatalf("setup-api: %s: missing %q (keys: %v)", what, key, mapKeys(obj))
	}
	var b bool
	if err := json.Unmarshal(raw, &b); err != nil {
		t.Fatalf("setup-api: %s: field %q is not a bool: %v", what, key, err)
	}
	return b
}

// errorCode extracts the stable error `code` field from an error response.
func errorCode(body []byte) string {
	var out struct {
		Code string `json:"code"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return ""
	}
	return out.Code
}

// planIDFrom decodes a Plan response and returns its non-empty id.
func planIDFrom(t *testing.T, what string, body []byte) string {
	t.Helper()
	obj := decodeJSON(t, what, body)
	id := stringField(t, what, obj, "id")
	if strings.TrimSpace(id) == "" {
		t.Fatalf("setup-api: %s: empty plan id (body: %s)", what, body)
	}
	return id
}

// waitForDevKey waits for the daemon to provision $MEEPT_HOME/dev_key.
func waitForDevKey(t *testing.T, home string) string {
	t.Helper()
	path := filepath.Join(home, "dev_key")
	deadline := time.Now().Add(15 * time.Second)
	for {
		data, err := os.ReadFile(path)
		if err == nil && strings.TrimSpace(string(data)) != "" {
			return strings.TrimSpace(string(data))
		}
		if time.Now().After(deadline) {
			t.Fatalf("setup-api: %s not provisioned within 15s (last err: %v)", path, err)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// nonLoopbackIPv4 returns a local non-loopback IPv4 address suitable for
// dialing the scratch daemon through a real non-loopback peer, or "" when the
// host has none (offline sandbox).
func nonLoopbackIPv4() string {
	ifaces, err := net.Interfaces()
	if err != nil {
		return ""
	}
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			var ip net.IP
			switch v := a.(type) {
			case *net.IPNet:
				ip = v.IP
			case *net.IPAddr:
				ip = v.IP
			default:
				continue
			}
			ip4 := ip.To4()
			if ip4 == nil || ip4.IsLoopback() || ip4.IsLinkLocalUnicast() || ip4.IsUnspecified() {
				continue
			}
			return ip4.String()
		}
	}
	return ""
}

// ---------------------------------------------------------------------------
// setup-api-01 (M): identity-scope matrix.
// ---------------------------------------------------------------------------

func TestSetupAuthMatrix(t *testing.T) {
	s := startSetupAPI(t)
	base := s.HTTPBaseURL()

	// No key at all -> 401.
	status, body := doRequest(t, base, http.MethodGet, setupStatusPath, "", nil)
	if status != http.StatusUnauthorized {
		t.Fatalf("setup-auth: GET status without key = %d (%s), want 401", status, body)
	}

	// api-role service key never gets admin -> 403 on POST plan.
	planBody := map[string]any{
		"role":         "local",
		"model_source": "manual",
		"model_id":     "manual/example-model",
		"base_url":     "http://127.0.0.1:8080/v1",
		"exposure":     "loopback",
	}
	status, body = doRequest(t, base, http.MethodPost, "/api/v1/setup/plan", s.apiKey, planBody)
	if status != http.StatusForbidden {
		t.Fatalf("setup-auth: POST plan with api-role key = %d (%s), want 403", status, body)
	}

	// human-role key on loopback -> 200 with the status payload shape.
	status, body = doRequest(t, base, http.MethodGet, setupStatusPath, s.humanKey, nil)
	if status != http.StatusOK {
		t.Fatalf("setup-auth: GET status with human key = %d (%s), want 200", status, body)
	}
	obj := decodeJSON(t, "setup status", body)
	for _, key := range []string{"version", "instance_id", "daemon_running"} {
		if _, ok := obj[key]; !ok {
			t.Fatalf("setup-auth: status body missing %q (keys: %v)", key, mapKeys(obj))
		}
	}

	// dev key on loopback -> 200.
	devKey := waitForDevKey(t, s.MeeptHome)
	status, body = doRequest(t, base, http.MethodGet, setupStatusPath, devKey, nil)
	if status != http.StatusOK {
		t.Fatalf("setup-auth: GET status with dev key on loopback = %d (%s), want 200", status, body)
	}
	_ = decodeJSON(t, "setup status (dev key)", body)
}

// ---------------------------------------------------------------------------
// setup-api-02 (M): remote-plane LocalOnly allowlist.
// ---------------------------------------------------------------------------

func TestRemoteLocalOnlyDenied(t *testing.T) {
	s := startSetupAPI(t, bindAllInterfaces(t))

	parsed, err := url.Parse(s.HTTPBaseURL())
	if err != nil {
		t.Fatalf("setup-api remote: parse harness base URL: %v", err)
	}
	port := parsed.Port()
	lanIP := nonLoopbackIPv4()
	if lanIP == "" || port == "" {
		// Keep a deterministic failure on the missing API surface even on a
		// host without a non-loopback address.
		status, body := doRequest(t, s.HTTPBaseURL(), http.MethodGet, setupStatusPath, s.humanKey, nil)
		if status != http.StatusOK {
			t.Fatalf("setup-api remote: local control GET status = %d (%s), want 200", status, body)
		}
		t.Skip("setup-api remote: host has no non-loopback IPv4; cannot exercise the remote plane")
	}
	remoteBase := "https://" + net.JoinHostPort(lanIP, port)

	// Sanity: the daemon is reachable through the non-loopback address (this
	// proves the request peer is a real remote-plane peer, not 127.0.0.1).
	status, body := doRequest(t, remoteBase, http.MethodGet, "/health", "", nil)
	if status != http.StatusOK {
		t.Fatalf("setup-api remote: remote /health = %d (%s), want 200", status, body)
	}

	// Remote plane + human key can read status.
	status, body = doRequest(t, remoteBase, http.MethodGet, setupStatusPath, s.humanKey, nil)
	if status != http.StatusOK {
		t.Fatalf("setup-api remote: GET status with human key = %d (%s), want 200", status, body)
	}
	_ = decodeJSON(t, "remote setup status", body)

	// A plan containing LocalOnly steps (runtime install + service install):
	// planning is allowed, applying it on the remote plane is 403.
	localOnlyPlan := map[string]any{
		"role":            "local",
		"model_source":    "manual",
		"model_id":        "manual/example-model",
		"base_url":        "http://127.0.0.1:8080/v1",
		"exposure":        "lan",
		"install_runtime": true,
		"service":         map[string]any{"install": true, "scope": "user"},
	}
	status, body = doRequest(t, remoteBase, http.MethodPost, "/api/v1/setup/plan", s.humanKey, localOnlyPlan)
	if status != http.StatusOK {
		t.Fatalf("setup-api remote: POST plan with LocalOnly steps = %d (%s), want 200", status, body)
	}
	localOnlyPlanID := planIDFrom(t, "remote local-only plan", body)

	status, body = doRequest(t, remoteBase, http.MethodPost, "/api/v1/setup/apply", s.humanKey,
		map[string]any{"plan_id": localOnlyPlanID})
	if status != http.StatusForbidden {
		t.Fatalf("setup-api remote: POST apply on LocalOnly plan = %d (%s), want 403", status, body)
	}
	if code := errorCode(body); code != "setup.local_only" {
		t.Fatalf("setup-api remote: LocalOnly denial code = %q, want setup.local_only (body: %s)", code, body)
	}

	// A catalog default-model plan is remote-allowed: apply must not 403.
	catalogPlan := map[string]any{
		"role":         "local",
		"model_source": "manual",
		"model_id":     "manual/example-model",
		"base_url":     "http://127.0.0.1:8080/v1",
		"exposure":     "loopback",
	}
	status, body = doRequest(t, remoteBase, http.MethodPost, "/api/v1/setup/plan", s.humanKey, catalogPlan)
	if status != http.StatusOK {
		t.Fatalf("setup-api remote: POST catalog default-model plan = %d (%s), want 200", status, body)
	}
	catalogPlanID := planIDFrom(t, "remote catalog plan", body)

	status, body = doRequest(t, remoteBase, http.MethodPost, "/api/v1/setup/apply", s.humanKey,
		map[string]any{"plan_id": catalogPlanID})
	if status == http.StatusForbidden {
		t.Fatalf("setup-api remote: POST apply on catalog default-model plan = 403 (%s); default-model changes must be remote-allowed", body)
	}
	if status != http.StatusOK && status != http.StatusAccepted {
		t.Fatalf("setup-api remote: POST apply on catalog default-model plan = %d (%s), want 200 or 202", status, body)
	}
}

// ---------------------------------------------------------------------------
// setup-api-03 (M): credentials are write-only.
// ---------------------------------------------------------------------------

func TestSetupCredentialWriteOnly(t *testing.T) {
	s := startSetupAPI(t)
	base := s.HTTPBaseURL()

	const (
		provider = "fake"
		secret   = "sk-test-writeonly-1234"
		path     = "/api/v1/setup/credentials/" + provider
	)

	status, body := doRequest(t, base, http.MethodPut, path, s.humanKey, map[string]any{"api_key": secret})
	if status != http.StatusOK {
		t.Fatalf("setup-cred: PUT credential = %d (%s), want 200", status, body)
	}
	if strings.Contains(string(body), secret) {
		t.Fatalf("setup-cred: PUT response leaked the full key: %s", body)
	}
	obj := decodeJSON(t, "PUT credential", body)
	if !boolField(t, "PUT credential", obj, "present") {
		t.Fatalf("setup-cred: PUT credential present = false, want true (body: %s)", body)
	}
	if got := stringField(t, "PUT credential", obj, "last4"); got != "1234" {
		t.Fatalf("setup-cred: PUT credential last4 = %q, want %q", got, "1234")
	}

	status, body = doRequest(t, base, http.MethodGet, path, s.humanKey, nil)
	if status != http.StatusOK {
		t.Fatalf("setup-cred: GET credential = %d (%s), want 200", status, body)
	}
	if strings.Contains(string(body), secret) {
		t.Fatalf("setup-cred: GET response leaked the full key: %s", body)
	}
	obj = decodeJSON(t, "GET credential", body)
	if !boolField(t, "GET credential", obj, "present") {
		t.Fatalf("setup-cred: GET credential present = false, want true (body: %s)", body)
	}
	if got := stringField(t, "GET credential", obj, "last4"); got != "1234" {
		t.Fatalf("setup-cred: GET credential last4 = %q, want %q", got, "1234")
	}

	status, body = doRequest(t, base, http.MethodDelete, path, s.humanKey, nil)
	if status != http.StatusNoContent {
		t.Fatalf("setup-cred: DELETE credential = %d (%s), want 204", status, body)
	}

	status, body = doRequest(t, base, http.MethodGet, path, s.humanKey, nil)
	if status != http.StatusOK {
		t.Fatalf("setup-cred: GET credential after delete = %d (%s), want 200", status, body)
	}
	obj = decodeJSON(t, "GET credential after delete", body)
	if boolField(t, "GET credential after delete", obj, "present") {
		t.Fatalf("setup-cred: GET credential present = true after DELETE (body: %s)", body)
	}
}

// ---------------------------------------------------------------------------
// setup-api-04 (M): plan -> apply -> run poll -> verify lifecycle.
// ---------------------------------------------------------------------------

func TestSetupPlanApplyRun(t *testing.T) {
	s := startSetupAPI(t)
	base := s.HTTPBaseURL()

	planBody := map[string]any{
		"role":         "local",
		"model_source": "manual",
		"model_id":     "manual/example-model",
		"base_url":     "http://127.0.0.1:8080/v1",
		"exposure":     "loopback",
	}
	status, body := doRequest(t, base, http.MethodPost, "/api/v1/setup/plan", s.humanKey, planBody)
	if status != http.StatusOK {
		t.Fatalf("setup-lifecycle: POST plan = %d (%s), want 200", status, body)
	}
	planID := planIDFrom(t, "setup-lifecycle plan", body)

	status, body = doRequest(t, base, http.MethodPost, "/api/v1/setup/apply", s.humanKey,
		map[string]any{"plan_id": planID})
	switch status {
	case http.StatusOK:
		obj := decodeJSON(t, "apply result", body)
		if _, ok := obj["ok"]; !ok {
			t.Fatalf("setup-lifecycle: synchronous apply result missing ok field (keys: %v)", mapKeys(obj))
		}
	case http.StatusAccepted:
		obj := decodeJSON(t, "apply accepted", body)
		runID := stringField(t, "apply accepted", obj, "run_id")
		if strings.TrimSpace(runID) == "" {
			t.Fatalf("setup-lifecycle: apply 202 returned empty run_id (body: %s)", body)
		}
		waitForRunTerminal(t, base, s.humanKey, runID)
	default:
		t.Fatalf("setup-lifecycle: POST apply = %d (%s), want 200 or 202", status, body)
	}

	status, body = doRequest(t, base, http.MethodPost, "/api/v1/setup/verify", s.humanKey, nil)
	if status != http.StatusOK {
		t.Fatalf("setup-lifecycle: POST verify = %d (%s), want 200", status, body)
	}
	obj := decodeJSON(t, "verify result", body)
	raw, ok := obj["checks"]
	if !ok {
		t.Fatalf("setup-lifecycle: verify result missing checks (keys: %v)", mapKeys(obj))
	}
	var checks []json.RawMessage
	if err := json.Unmarshal(raw, &checks); err != nil {
		t.Fatalf("setup-lifecycle: verify checks is not an array: %v (body: %s)", err, body)
	}
	if len(checks) == 0 {
		t.Fatalf("setup-lifecycle: verify checks array is empty (body: %s)", body)
	}
}

// waitForRunTerminal polls GET /api/v1/setup/runs/{id} until the run reaches a
// terminal result.
func waitForRunTerminal(t *testing.T, base, key, runID string) {
	t.Helper()
	deadline := time.Now().Add(60 * time.Second)
	path := "/api/v1/setup/runs/" + url.PathEscape(runID)
	for {
		status, body := doRequest(t, base, http.MethodGet, path, key, nil)
		switch status {
		case http.StatusOK:
			obj := decodeJSON(t, "setup run", body)
			if _, ok := obj["ok"]; ok {
				return
			}
			if raw, ok := obj["status"]; ok {
				var runStatus string
				if err := json.Unmarshal(raw, &runStatus); err == nil {
					switch runStatus {
					case "done", "completed", "complete", "failed", "error":
						return
					}
				}
			}
		case http.StatusAccepted:
			// Still running.
		default:
			t.Fatalf("setup-lifecycle: GET %s = %d (%s), want 200 or 202", path, status, body)
		}
		if time.Now().After(deadline) {
			t.Fatalf("setup-lifecycle: run %s not terminal within 60s (last status %d)", runID, status)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// ---------------------------------------------------------------------------
// setup-api-05 (S): unknown plan id is rejected with a stable code.
// ---------------------------------------------------------------------------

func TestApplyRejectsUnknownPlan(t *testing.T) {
	s := startSetupAPI(t)
	base := s.HTTPBaseURL()

	status, body := doRequest(t, base, http.MethodPost, "/api/v1/setup/apply", s.humanKey,
		map[string]any{"plan_id": "nope"})
	if status != http.StatusNotFound && status != http.StatusGone {
		t.Fatalf("setup-unknown: POST apply unknown plan = %d (%s), want 404 or 410", status, body)
	}
	if code := errorCode(body); code != "setup.plan_unknown" {
		t.Fatalf("setup-unknown: POST apply unknown plan code = %q, want setup.plan_unknown (body: %s)", code, body)
	}
}
