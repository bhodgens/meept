package rpc

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/tools/mcp"
)

// stubToolRefresher is a minimal MCPToolRefresher that counts SyncMCPTools
// invocations. Used to verify handleSetEnabled calls the refresher exactly
// once after a successful Reload.
type stubToolRefresher struct {
	calls int32
	err   error // returned from SyncMCPTools; nil by default
}

func (s *stubToolRefresher) SyncMCPTools() error {
	atomic.AddInt32(&s.calls, 1)
	return s.err
}

// writeMCPConfigTmp writes servers to a temp mcp_servers.json5 and returns
// the path. Used to give handleSetEnabled a real on-disk config to mutate.
func writeMCPConfigTmp(t *testing.T, servers []mcp.ServerConfig) string {
	t.Helper()
	cfg := &config.MCPServersConfig{Servers: servers}
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "mcp_servers.json5")
	if err := config.SaveMCPConfig(cfgPath, cfg); err != nil {
		t.Fatalf("SaveMCPConfig: %v", err)
	}
	return cfgPath
}

// stubMCPServerScript writes a tiny bash script that responds to MCP
// initialize + tools/list with a single canned tool. Returns the path.
// Used so handleSetEnabled's Manager.Reload can actually start the server.
func stubMCPServerScript(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "stub-mcp.sh")
	// The script reads JSON-RPC requests line by line and replies. The
	// transport waits for the initialize result, then sends tools/list.
	content := `#!/usr/bin/env bash
while IFS= read -r line; do
    if echo "$line" | grep -q '"method":"initialize"'; then
        echo '{"jsonrpc":"2.0","id":1,"result":{"serverInfo":{"name":"stub","version":"1.0.0"},"capabilities":{"tools":{}}}}'
    elif echo "$line" | grep -q '"method":"tools/list"'; then
        echo '{"jsonrpc":"2.0","id":2,"result":{"tools":[{"name":"ping","description":"stub","inputSchema":{"type":"object","properties":{}}}]}}'
    fi
done
`
	if err := os.WriteFile(path, []byte(content), 0o755); err != nil {
		t.Fatalf("write stub: %v", err)
	}
	return path
}

// TestMCPHandler_HandleSetEnabled_InvokesRefresher verifies the
// end-to-end handleSetEnabled path: load config → mutate → save →
// manager.Reload → toolRefresher.SyncMCPTools. This guards against
// regressions where the refresher call is dropped or skipped. The
// server is toggled on with a real stub MCP subprocess so Reload
// succeeds and the refresher runs.
func TestMCPHandler_HandleSetEnabled_InvokesRefresher(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns subprocess")
	}
	enabled := false
	stubPath := stubMCPServerScript(t)
	servers := []mcp.ServerConfig{
		{
			Name:    "test-srv",
			Enabled: &enabled,
			Type:    "stdio",
			Command: []string{stubPath},
		},
	}
	cfgPath := writeMCPConfigTmp(t, servers)

	manager := mcp.NewManager(nil)
	t.Cleanup(manager.StopAll)

	handler := NewMCPHandler(manager, cfgPath)
	refresher := &stubToolRefresher{}
	handler.SetToolRefresher(refresher)

	params := json.RawMessage(`{"name":"test-srv","enabled":true}`)
	result, err := handler.handleSetEnabled(context.Background(), params)
	if err != nil {
		t.Fatalf("handleSetEnabled: %v", err)
	}

	// Refresher must have been called exactly once after the reload.
	if got := atomic.LoadInt32(&refresher.calls); got != 1 {
		t.Errorf("expected 1 refresher call, got %d", got)
	}

	// Result must carry the updated config (enabled=true).
	entry, ok := result.(mcp.ServerStatusEntry)
	if !ok {
		t.Fatalf("expected mcp.ServerStatusEntry, got %T", result)
	}
	if !entry.Config.IsEnabled() {
		t.Error("expected config.IsEnabled()=true after toggle")
	}
	// RefreshWarning should be empty on a successful sync.
	if entry.RefreshWarning != "" {
		t.Errorf("expected empty RefreshWarning, got %q", entry.RefreshWarning)
	}

	// Disk must reflect the change.
	disk, err := config.LoadMCPConfig(cfgPath)
	if err != nil {
		t.Fatalf("reload from disk: %v", err)
	}
	if !disk.Servers[0].IsEnabled() {
		t.Error("expected persisted config to have enabled=true")
	}
}

// TestMCPHandler_HandleSetEnabled_RefresherFailureSoftWarns verifies
// that when SyncMCPTools returns an error, handleSetEnabled does NOT
// fail the whole RPC call (the toggle persisted and the manager reloaded)
// but surfaces a RefreshWarning on the returned entry.
func TestMCPHandler_HandleSetEnabled_RefresherFailureSoftWarns(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns subprocess")
	}
	enabled := false
	stubPath := stubMCPServerScript(t)
	servers := []mcp.ServerConfig{
		{
			Name:    "fail-sync-srv",
			Enabled: &enabled,
			Type:    "stdio",
			Command: []string{stubPath},
		},
	}
	cfgPath := writeMCPConfigTmp(t, servers)

	manager := mcp.NewManager(nil)
	t.Cleanup(manager.StopAll)

	handler := NewMCPHandler(manager, cfgPath)
	refresher := &stubToolRefresher{err: errors.New("synthetic sync failure")}
	handler.SetToolRefresher(refresher)

	params := json.RawMessage(`{"name":"fail-sync-srv","enabled":true}`)
	result, err := handler.handleSetEnabled(context.Background(), params)
	if err != nil {
		t.Fatalf("expected no error from handleSetEnabled when sync fails softly; got %v", err)
	}
	entry, ok := result.(mcp.ServerStatusEntry)
	if !ok {
		t.Fatalf("expected mcp.ServerStatusEntry, got %T", result)
	}
	if entry.RefreshWarning == "" {
		t.Error("expected non-empty RefreshWarning when sync failed")
	}
}

// TestMCPHandler_HandleSetEnabled_NoRefresherIsFine verifies the
// handler works without a refresher wired (minimal deployments that
// don't run a tool registry). The call should succeed with no warning.
// The server is toggled on using a stub MCP script so Reload succeeds.
func TestMCPHandler_HandleSetEnabled_NoRefresherIsFine(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns subprocess")
	}
	enabled := false
	stubPath := stubMCPServerScript(t)
	servers := []mcp.ServerConfig{
		{
			Name:    "no-refresh-srv",
			Enabled: &enabled,
			Type:    "stdio",
			Command: []string{stubPath},
		},
	}
	cfgPath := writeMCPConfigTmp(t, servers)

	manager := mcp.NewManager(nil)
	t.Cleanup(manager.StopAll)

	handler := NewMCPHandler(manager, cfgPath)
	// Deliberately do NOT call SetToolRefresher.

	params := json.RawMessage(`{"name":"no-refresh-srv","enabled":true}`)
	result, err := handler.handleSetEnabled(context.Background(), params)
	if err != nil {
		t.Fatalf("handleSetEnabled without refresher: %v", err)
	}
	entry, ok := result.(mcp.ServerStatusEntry)
	if !ok {
		t.Fatalf("expected mcp.ServerStatusEntry, got %T", result)
	}
	if entry.RefreshWarning != "" {
		t.Errorf("expected empty RefreshWarning with no refresher, got %q", entry.RefreshWarning)
	}
}

// TestMCPHandler_HandleSetEnabled_DisableSkipsSubprocess verifies that
// toggling a server from enabled→disabled persists + reloads without
// needing a real subprocess (Reload stops the server, doesn't start it).
// This also exercises the path with no refresher (nil toolRefresher is
// the default).
func TestMCPHandler_HandleSetEnabled_DisableSkipsSubprocess(t *testing.T) {
	enabled := true
	// Command points at a nonexistent binary; since the server is being
	// disabled, Reload never tries to spawn it, so the bogus command is
	// never invoked.
	servers := []mcp.ServerConfig{
		{
			Name:    "disable-srv",
			Enabled: &enabled,
			Type:    "stdio",
			Command: []string{"/nonexistent/binary"},
		},
	}
	cfgPath := writeMCPConfigTmp(t, servers)

	manager := mcp.NewManager(nil)
	t.Cleanup(manager.StopAll)
	// Mark the manager as having this server "running" so Reload has
	// something to stop. We don't actually start the subprocess.
	manager.SetConfigs(servers)

	handler := NewMCPHandler(manager, cfgPath)

	params := json.RawMessage(`{"name":"disable-srv","enabled":false}`)
	result, err := handler.handleSetEnabled(context.Background(), params)
	if err != nil {
		t.Fatalf("handleSetEnabled (disable): %v", err)
	}
	entry, ok := result.(mcp.ServerStatusEntry)
	if !ok {
		t.Fatalf("expected mcp.ServerStatusEntry, got %T", result)
	}
	if entry.Config.IsEnabled() {
		t.Error("expected config.IsEnabled()=false after disable")
	}
}

// TestMCPHandler_SetToolRefresher_NilGuard verifies the setter obeys
// the CLAUDE.md nil-guard requirement for setter methods on tool/service
// structs (typed-nil panic prevention).
func TestMCPHandler_SetToolRefresher_NilGuard(t *testing.T) {
	handler := NewMCPHandler(nil, "")
	// Passing nil must be a no-op, not a panic.
	handler.SetToolRefresher(nil)
	if handler.toolRefresher != nil {
		t.Error("expected nil toolRefresher after SetToolRefresher(nil)")
	}
}

// TestMCPHandler_HandleList_MasksSecrets pins delta-C C-06 on the RPC
// surface: mcp.list must not serve credential VALUES verbatim - header
// values, env values, URL userinfo, or a credential flag's value in a stdio
// command - and the manager's OWN config must survive unmasked (the masker
// copies; ServerStatusEntry.Config aliases the live manager config).
func TestMCPHandler_HandleList_MasksSecrets(t *testing.T) {
	manager := mcp.NewManager(nil)
	t.Cleanup(manager.StopAll)
	manager.SetConfigs([]mcp.ServerConfig{
		{
			Name:    "http-srv",
			Type:    "http",
			URL:     "https://user:credUserinfo@mcp.example.com/mcp?v=2",
			Headers: map[string]string{"Authorization": "Bearer credHeaderValue"},
			Env:     map[string]string{"SLACK_BOT_TOKEN": "credEnvValue"},
		},
		{
			Name:    "stdio-srv",
			Type:    "stdio",
			Command: []string{"npx", "-y", "some-server", "--api-key", "credFlagValue"},
		},
	})

	handler := NewMCPHandler(manager, "")
	result, err := handler.handleList(context.Background(), nil)
	if err != nil {
		t.Fatalf("handleList: %v", err)
	}
	envelope, ok := result.(map[string]any)
	if !ok {
		t.Fatalf("handleList result = %T, want the servers envelope", result)
	}
	servers, ok := envelope["servers"].([]mcp.ServerStatusEntry)
	if !ok || len(servers) != 2 {
		t.Fatalf("servers = %v (%T), want 2 typed entries", envelope["servers"], envelope["servers"])
	}

	wire, err := json.Marshal(result)
	if err != nil {
		t.Fatalf("marshal result: %v", err)
	}
	for _, secret := range []string{
		"credHeaderValue", "credEnvValue", "credUserinfo", "credFlagValue",
	} {
		if bytes.Contains(wire, []byte(secret)) {
			t.Errorf("mcp.list leaked %q: %s", secret, wire)
		}
	}
	if !bytes.Contains(wire, []byte(`"Authorization"`)) {
		t.Errorf("credential KEY names must stay visible: %s", wire)
	}

	// The masker must not have rewritten the manager's live config.
	live, _, ok := manager.ServerStatus("http-srv")
	if !ok {
		t.Fatal("http-srv vanished from the manager")
	}
	if live.Headers["Authorization"] != "Bearer credHeaderValue" {
		t.Errorf("manager header was masked in place: %v", live.Headers)
	}
	if live.Env["SLACK_BOT_TOKEN"] != "credEnvValue" {
		t.Errorf("manager env was masked in place: %v", live.Env)
	}
	if live.URL != "https://user:credUserinfo@mcp.example.com/mcp?v=2" {
		t.Errorf("manager url was rewritten: %s", live.URL)
	}
	liveStdio, _, ok := manager.ServerStatus("stdio-srv")
	if !ok {
		t.Fatal("stdio-srv vanished from the manager")
	}
	if len(liveStdio.Command) != 5 || liveStdio.Command[4] != "credFlagValue" {
		t.Errorf("manager argv was masked in place: %v", liveStdio.Command)
	}
}

// findMCPServer returns the named server from a loaded config, or nil.
func findMCPServer(cfg *config.MCPServersConfig, name string) *mcp.ServerConfig {
	for i := range cfg.Servers {
		if cfg.Servers[i].Name == name {
			return &cfg.Servers[i]
		}
	}
	return nil
}

// TestMCPHandler_HandleCreate_WritesAndReloads verifies mcp.create persists
// the new entry, reloads the manager so ServerStatus sees it, invokes the
// tool refresher once, and returns a masked ServerStatusEntry.
func TestMCPHandler_HandleCreate_WritesAndReloads(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns subprocess")
	}
	stubPath := stubMCPServerScript(t)
	cfgPath := writeMCPConfigTmp(t, nil)

	manager := mcp.NewManager(nil)
	t.Cleanup(manager.StopAll)
	handler := NewMCPHandler(manager, cfgPath)
	refresher := &stubToolRefresher{}
	handler.SetToolRefresher(refresher)

	params := json.RawMessage(fmt.Sprintf(
		`{"config":{"name":"created-srv","type":"stdio","command":[%q],"headers":{"Authorization":"Bearer create-secret-123"}}}`,
		stubPath))
	result, err := handler.handleCreate(context.Background(), params)
	if err != nil {
		t.Fatalf("handleCreate: %v", err)
	}
	entry, ok := result.(mcp.ServerStatusEntry)
	if !ok {
		t.Fatalf("expected mcp.ServerStatusEntry, got %T", result)
	}
	if entry.Config.Name != "created-srv" {
		t.Errorf("entry name = %q, want created-srv", entry.Config.Name)
	}
	if entry.RefreshWarning != "" {
		t.Errorf("expected empty RefreshWarning, got %q", entry.RefreshWarning)
	}
	if got := atomic.LoadInt32(&refresher.calls); got != 1 {
		t.Errorf("expected 1 refresher call, got %d", got)
	}

	// Reply must be masked.
	wire, err := json.Marshal(result)
	if err != nil {
		t.Fatalf("marshal result: %v", err)
	}
	if bytes.Contains(wire, []byte("create-secret-123")) {
		t.Errorf("mcp.create leaked secret in reply: %s", wire)
	}
	if !bytes.Contains(wire, []byte(mcp.SecretMask)) {
		t.Errorf("mcp.create reply not masked: %s", wire)
	}

	// Manager must have reloaded the new entry.
	if live, _, ok := manager.ServerStatus("created-srv"); !ok || live.Name != "created-srv" {
		t.Fatalf("manager did not reload created-srv (ok=%v, name=%q)", ok, live.Name)
	}

	// Disk must contain the new entry.
	disk, err := config.LoadMCPConfig(cfgPath)
	if err != nil {
		t.Fatalf("load disk: %v", err)
	}
	srv := findMCPServer(disk, "created-srv")
	if srv == nil {
		t.Fatalf("created-srv missing from disk config: %+v", disk.Servers)
	}
	if srv.Type != "stdio" || len(srv.Command) == 0 || srv.Command[0] != stubPath {
		t.Errorf("persisted config = %+v, want stdio command [%s]", srv, stubPath)
	}
}

// TestMCPHandler_HandleCreate_InfersType verifies an empty type is inferred
// as http when only a URL is present (and stdio when a command is present).
func TestMCPHandler_HandleCreate_InfersType(t *testing.T) {
	cfgPath := writeMCPConfigTmp(t, nil)
	manager := mcp.NewManager(nil)
	t.Cleanup(manager.StopAll)
	handler := NewMCPHandler(manager, cfgPath)

	params := json.RawMessage(`{"config":{"name":"http-inferred","enabled":false,"url":"https://example.com/mcp"}}`)
	result, err := handler.handleCreate(context.Background(), params)
	if err != nil {
		t.Fatalf("handleCreate: %v", err)
	}
	entry, ok := result.(mcp.ServerStatusEntry)
	if !ok {
		t.Fatalf("expected mcp.ServerStatusEntry, got %T", result)
	}
	if entry.Config.Type != "http" {
		t.Errorf("inferred type = %q, want http", entry.Config.Type)
	}
	disk, err := config.LoadMCPConfig(cfgPath)
	if err != nil {
		t.Fatalf("load disk: %v", err)
	}
	srv := findMCPServer(disk, "http-inferred")
	if srv == nil || srv.Type != "http" || srv.URL != "https://example.com/mcp" {
		t.Errorf("persisted inferred entry = %+v", srv)
	}
}

// TestMCPHandler_HandleCreate_DuplicateRejected verifies duplicate names are
// rejected with ErrMCPAlreadyExists and do not modify the file.
func TestMCPHandler_HandleCreate_DuplicateRejected(t *testing.T) {
	enabled := false
	cfgPath := writeMCPConfigTmp(t, []mcp.ServerConfig{
		{Name: "dup-srv", Enabled: &enabled, Type: "http", URL: "https://example.com/mcp"},
	})
	manager := mcp.NewManager(nil)
	t.Cleanup(manager.StopAll)
	handler := NewMCPHandler(manager, cfgPath)

	params := json.RawMessage(`{"config":{"name":"dup-srv","enabled":false,"type":"http","url":"https://other.example.com/mcp"}}`)
	_, err := handler.handleCreate(context.Background(), params)
	if !errors.Is(err, ErrMCPAlreadyExists) {
		t.Fatalf("error = %v, want ErrMCPAlreadyExists", err)
	}
	disk, err := config.LoadMCPConfig(cfgPath)
	if err != nil {
		t.Fatalf("load disk: %v", err)
	}
	if len(disk.Servers) != 1 || disk.Servers[0].URL != "https://example.com/mcp" {
		t.Errorf("duplicate create mutated config: %+v", disk.Servers)
	}
}

// TestMCPHandler_HandleUpdate_PreservesMaskedSecrets verifies a masked
// update payload restores the stored env/header values and argv tokens from
// disk while replacing non-masked fields, and returns a masked reply.
func TestMCPHandler_HandleUpdate_PreservesMaskedSecrets(t *testing.T) {
	enabled := false
	servers := []mcp.ServerConfig{
		{
			Name:        "upd-srv",
			Enabled:     &enabled,
			Type:        "stdio",
			Command:     []string{"/usr/bin/old-server", "--api-key", "old-argv-secret"},
			Env:         map[string]string{"GITHUB_TOKEN": "old-env-secret", "PLAIN_ENV": "old-plain"},
			Headers:     map[string]string{"Authorization": "Bearer old-header-secret"},
			Description: "old desc",
		},
	}
	cfgPath := writeMCPConfigTmp(t, servers)
	manager := mcp.NewManager(nil)
	t.Cleanup(manager.StopAll)
	handler := NewMCPHandler(manager, cfgPath)
	refresher := &stubToolRefresher{}
	handler.SetToolRefresher(refresher)

	params := json.RawMessage(`{
		"name":"upd-srv",
		"config":{
			"name":"upd-srv",
			"enabled":false,
			"command":["/usr/bin/new-server","--api-key","***"],
			"env":{"GITHUB_TOKEN":"***","PLAIN_ENV":"new-plain"},
			"headers":{"Authorization":"***","X-New":"new-header"},
			"description":"new desc",
			"category":"tools"
		}
	}`)
	result, err := handler.handleUpdate(context.Background(), params)
	if err != nil {
		t.Fatalf("handleUpdate: %v", err)
	}
	entry, ok := result.(mcp.ServerStatusEntry)
	if !ok {
		t.Fatalf("expected mcp.ServerStatusEntry, got %T", result)
	}
	if entry.Config.Type != "stdio" {
		t.Errorf("type = %q, want existing stdio preserved", entry.Config.Type)
	}
	if entry.Config.Description != "new desc" || entry.Config.Category != "tools" {
		t.Errorf("non-masked fields not updated: %+v", entry.Config)
	}
	if got := atomic.LoadInt32(&refresher.calls); got != 1 {
		t.Errorf("expected 1 refresher call, got %d", got)
	}

	wire, err := json.Marshal(result)
	if err != nil {
		t.Fatalf("marshal result: %v", err)
	}
	for _, secret := range []string{"old-env-secret", "old-header-secret", "old-argv-secret"} {
		if bytes.Contains(wire, []byte(secret)) {
			t.Errorf("mcp.update reply leaked %q: %s", secret, wire)
		}
	}
	if !bytes.Contains(wire, []byte(mcp.SecretMask)) {
		t.Errorf("mcp.update reply not masked: %s", wire)
	}

	disk, err := config.LoadMCPConfig(cfgPath)
	if err != nil {
		t.Fatalf("load disk: %v", err)
	}
	srv := findMCPServer(disk, "upd-srv")
	if srv == nil {
		t.Fatal("upd-srv missing from disk config")
	}
	if srv.Type != "stdio" {
		t.Errorf("disk type = %q, want stdio", srv.Type)
	}
	if len(srv.Command) != 3 || srv.Command[0] != "/usr/bin/new-server" || srv.Command[1] != "--api-key" || srv.Command[2] != "old-argv-secret" {
		t.Errorf("disk command = %v, want new argv head + restored masked token", srv.Command)
	}
	if srv.Env["GITHUB_TOKEN"] != "old-env-secret" || srv.Env["PLAIN_ENV"] != "new-plain" {
		t.Errorf("disk env = %v, want masked value restored and plain value replaced", srv.Env)
	}
	if srv.Headers["Authorization"] != "Bearer old-header-secret" || srv.Headers["X-New"] != "new-header" {
		t.Errorf("disk headers = %v, want masked value restored and new header kept", srv.Headers)
	}
	if srv.Description != "new desc" || srv.Category != "tools" {
		t.Errorf("disk description/category = %q/%q, want new desc/tools", srv.Description, srv.Category)
	}

	// Manager loaded the restored secret into runtime state.
	live, _, ok := manager.ServerStatus("upd-srv")
	if !ok || live.Env["GITHUB_TOKEN"] != "old-env-secret" {
		t.Errorf("manager runtime env = %v (ok=%v), want restored secret", live.Env, ok)
	}
}

// TestMCPHandler_HandleUpdate_RejectsBadPayloads verifies update sentinel
// mapping: unmatched masked argv token, mismatched config.name, and unknown
// target name.
func TestMCPHandler_HandleUpdate_RejectsBadPayloads(t *testing.T) {
	enabled := false
	servers := []mcp.ServerConfig{
		{
			Name:    "upd-srv",
			Enabled: &enabled,
			Type:    "stdio",
			Command: []string{"/usr/bin/server", "--api-key", "stored-secret"},
		},
	}
	cfgPath := writeMCPConfigTmp(t, servers)
	manager := mcp.NewManager(nil)
	t.Cleanup(manager.StopAll)
	handler := NewMCPHandler(manager, cfgPath)

	cases := []struct {
		name   string
		params string
		want   error
	}{
		{
			name:   "unmatched masked argv token",
			params: `{"name":"upd-srv","config":{"enabled":false,"command":["/usr/bin/server","--api-key","***","***"]}}`,
			want:   ErrMCPInvalidConfig,
		},
		{
			name:   "config name mismatch",
			params: `{"name":"upd-srv","config":{"name":"other","enabled":false,"command":["/usr/bin/server"]}}`,
			want:   ErrMCPInvalidConfig,
		},
		{
			name:   "unsupported type",
			params: `{"name":"upd-srv","config":{"type":"websocket","enabled":false,"url":"https://example.com/mcp"}}`,
			want:   ErrMCPInvalidConfig,
		},
		{
			name:   "unknown server",
			params: `{"name":"missing-srv","config":{"enabled":false,"command":["/usr/bin/server"]}}`,
			want:   ErrMCPNotFound,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := handler.handleUpdate(context.Background(), json.RawMessage(tc.params))
			if !errors.Is(err, tc.want) {
				t.Fatalf("error = %v, want %v", err, tc.want)
			}
		})
	}

	// None of the rejected updates may have mutated the file.
	disk, err := config.LoadMCPConfig(cfgPath)
	if err != nil {
		t.Fatalf("load disk: %v", err)
	}
	srv := findMCPServer(disk, "upd-srv")
	if srv == nil || len(srv.Command) != 3 || srv.Command[2] != "stored-secret" {
		t.Errorf("rejected updates mutated disk: %+v", srv)
	}
}

// TestMCPHandler_HandleDelete_RemovesEntry verifies delete removes the entry
// from disk and manager, invokes the refresher, returns {"deleted": name},
// and maps a second delete to ErrMCPNotFound.
func TestMCPHandler_HandleDelete_RemovesEntry(t *testing.T) {
	enabled := false
	servers := []mcp.ServerConfig{
		{Name: "keep-srv", Enabled: &enabled, Type: "http", URL: "https://keep.example.com/mcp"},
		{Name: "del-srv", Enabled: &enabled, Type: "http", URL: "https://del.example.com/mcp"},
	}
	cfgPath := writeMCPConfigTmp(t, servers)
	manager := mcp.NewManager(nil)
	t.Cleanup(manager.StopAll)
	manager.SetConfigs(servers)
	handler := NewMCPHandler(manager, cfgPath)
	refresher := &stubToolRefresher{}
	handler.SetToolRefresher(refresher)

	result, err := handler.handleDelete(context.Background(), json.RawMessage(`{"name":"del-srv"}`))
	if err != nil {
		t.Fatalf("handleDelete: %v", err)
	}
	deleted, ok := result.(map[string]string)
	if !ok || deleted["deleted"] != "del-srv" {
		t.Fatalf("result = %#v (%T), want {\"deleted\":\"del-srv\"}", result, result)
	}
	if got := atomic.LoadInt32(&refresher.calls); got != 1 {
		t.Errorf("expected 1 refresher call, got %d", got)
	}

	disk, err := config.LoadMCPConfig(cfgPath)
	if err != nil {
		t.Fatalf("load disk: %v", err)
	}
	if len(disk.Servers) != 1 || disk.Servers[0].Name != "keep-srv" {
		t.Errorf("disk servers = %+v, want only keep-srv", disk.Servers)
	}
	if _, _, ok := manager.ServerStatus("del-srv"); ok {
		t.Error("deleted server still present in manager")
	}
	if _, _, ok := manager.ServerStatus("keep-srv"); !ok {
		t.Error("keep-srv vanished from manager after delete")
	}

	_, err = handler.handleDelete(context.Background(), json.RawMessage(`{"name":"del-srv"}`))
	if !errors.Is(err, ErrMCPNotFound) {
		t.Fatalf("second delete error = %v, want ErrMCPNotFound", err)
	}
}

// TestMCPHandler_CreateUpdate_PreservesPlaceholders pins the
// placeholder-preserving save lane for the CRUD handlers: an existing
// ${VAR} env token must survive create and masked update as the literal
// token, never the expanded secret value.
func TestMCPHandler_CreateUpdate_PreservesPlaceholders(t *testing.T) {
	t.Setenv("GITHUB_TOKEN", "expanded-secret-value")
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "mcp_servers.json5")
	raw := `{
  "servers": [
    {
      "name": "ph-srv",
      "enabled": false,
      "type": "http",
      "url": "https://example.com/mcp",
      "env": {"GITHUB_TOKEN": "${GITHUB_TOKEN}"}
    }
  ]
}`
	if err := os.WriteFile(cfgPath, []byte(raw), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	manager := mcp.NewManager(nil)
	t.Cleanup(manager.StopAll)
	handler := NewMCPHandler(manager, cfgPath)

	// Create an unrelated disabled server; the placeholder must survive.
	createParams := json.RawMessage(`{"config":{"name":"second-srv","enabled":false,"type":"http","url":"https://second.example.com/mcp"}}`)
	if _, err := handler.handleCreate(context.Background(), createParams); err != nil {
		t.Fatalf("handleCreate: %v", err)
	}
	afterCreate, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatalf("read config: %v", err)
	}
	if !bytes.Contains(afterCreate, []byte("${GITHUB_TOKEN}")) {
		t.Errorf("placeholder lost after create: %s", afterCreate)
	}
	if bytes.Contains(afterCreate, []byte("expanded-secret-value")) {
		t.Errorf("create persisted expanded secret: %s", afterCreate)
	}

	// Masked update of the placeholder entry must also keep the placeholder.
	updateParams := json.RawMessage(`{"name":"ph-srv","config":{"enabled":false,"type":"http","url":"https://example.com/mcp","env":{"GITHUB_TOKEN":"***"},"description":"updated"}}`)
	if _, err := handler.handleUpdate(context.Background(), updateParams); err != nil {
		t.Fatalf("handleUpdate: %v", err)
	}
	afterUpdate, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatalf("read config: %v", err)
	}
	if !bytes.Contains(afterUpdate, []byte("${GITHUB_TOKEN}")) {
		t.Errorf("placeholder lost after masked update: %s", afterUpdate)
	}
	if bytes.Contains(afterUpdate, []byte("expanded-secret-value")) {
		t.Errorf("update persisted expanded secret: %s", afterUpdate)
	}
	if !bytes.Contains(afterUpdate, []byte(`"description": "updated"`)) && !bytes.Contains(afterUpdate, []byte(`"description":"updated"`)) {
		t.Errorf("update did not persist description: %s", afterUpdate)
	}
}

// TestMCPHandler_HandleCreate_RejectsInvalidConfig pins the validation rules
// for create (name shape, type inference/validation, command/url presence).
func TestMCPHandler_HandleCreate_RejectsInvalidConfig(t *testing.T) {
	cases := []struct {
		name   string
		config string
	}{
		{"empty name", `{"type":"http","url":"https://example.com/mcp"}`},
		{"whitespace name", `{"name":"bad name","type":"http","url":"https://example.com/mcp"}`},
		{"tab in name", `{"name":"bad	name","type":"http","url":"https://example.com/mcp"}`},
		{"slash in name", `{"name":"bad/name","type":"http","url":"https://example.com/mcp"}`},
		{"explicit bad type", `{"name":"bad-type","type":"websocket","url":"https://example.com/mcp"}`},
		{"stdio without command", `{"name":"no-cmd","type":"stdio"}`},
		{"http without url", `{"name":"no-url","type":"http"}`},
		{"no command or url", `{"name":"empty-srv"}`},
		{"blank command head", `{"name":"blank-cmd","type":"stdio","command":["   "]}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfgPath := writeMCPConfigTmp(t, nil)
			manager := mcp.NewManager(nil)
			t.Cleanup(manager.StopAll)
			handler := NewMCPHandler(manager, cfgPath)

			params := json.RawMessage(`{"config":` + tc.config + `}`)
			_, err := handler.handleCreate(context.Background(), params)
			if !errors.Is(err, ErrMCPInvalidConfig) {
				t.Fatalf("error = %v, want ErrMCPInvalidConfig", err)
			}
			disk, err := config.LoadMCPConfig(cfgPath)
			if err != nil {
				t.Fatalf("load disk: %v", err)
			}
			if len(disk.Servers) != 0 {
				t.Errorf("invalid create wrote servers to disk: %+v", disk.Servers)
			}
		})
	}
}
