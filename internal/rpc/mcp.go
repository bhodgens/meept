package rpc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"unicode"

	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/tools/mcp"
)

// Sentinel errors returned by the MCP CRUD handlers. HTTP handlers map them
// with errors.Is: ErrMCPNotFound -> 404, ErrMCPAlreadyExists -> 409,
// ErrMCPInvalidConfig -> 400.
var (
	// ErrMCPNotFound is returned when an update or delete targets a server
	// name that is not present in the on-disk config.
	ErrMCPNotFound = errors.New("mcp server not found")
	// ErrMCPAlreadyExists is returned when create targets a name that is
	// already present in the on-disk config.
	ErrMCPAlreadyExists = errors.New("mcp server already exists")
	// ErrMCPInvalidConfig is returned when a create or update payload fails
	// name, type, command/url, or mask-restoration validation.
	ErrMCPInvalidConfig = errors.New("invalid mcp server config")
)

// MCPToolRefresher re-syncs the daemon's ToolRegistry with the MCP
// manager's current tool set. The daemon wires a concrete implementation
// (in internal/daemon) that registers newly-available MCP tools and
// unregisters tools from servers that are no longer active. The rpc
// package depends only on this narrow interface to avoid an import
// cycle with internal/tools.
type MCPToolRefresher interface {
	SyncMCPTools() error
}

// MCPHandler provides native RPC methods for MCP server management.
// It calls Manager directly so that CLI, TUI, and HTTP clients can list
// configured MCP servers and toggle their enabled state with persistence
// and reload.
type MCPHandler struct {
	manager       *mcp.Manager
	configPath    string           // path to mcp_servers.json5 for save/load
	toolRefresher MCPToolRefresher // optional; if set, invoked after Reload
}

// NewMCPHandler creates a new handler. If manager is nil the registered
// methods return "mcp not enabled" errors. configPath is required for
// set_enabled; an empty configPath causes set_enabled to fail.
func NewMCPHandler(manager *mcp.Manager, configPath string) *MCPHandler {
	return &MCPHandler{
		manager:    manager,
		configPath: configPath,
	}
}

// SetToolRefresher installs the tool-registry sync callback invoked after
// a successful mcp.set_enabled reload. nil is accepted and clears any
// previously-installed refresher. Per CLAUDE.md, all setters on
// tool/service structs must nil-guard to avoid typed-nil panics at the
// call site.
func (h *MCPHandler) SetToolRefresher(r MCPToolRefresher) {
	if h == nil || r == nil {
		return
	}
	h.toolRefresher = r
}

// RegisterMCPMethods registers MCP management RPC methods on the server.
func (h *MCPHandler) RegisterMCPMethods(server *Server) {
	server.RegisterHandler("mcp.list", h.handleList)
	server.RegisterHandler("mcp.set_enabled", h.handleSetEnabled)
	server.RegisterHandler("mcp.create", h.handleCreate)
	server.RegisterHandler("mcp.update", h.handleUpdate)
	server.RegisterHandler("mcp.delete", h.handleDelete)
}

// managerOrErr returns the manager or an error if it is nil. Centralizes
// the nil-guard so every handler applies the same check consistently.
func (h *MCPHandler) managerOrErr() (*mcp.Manager, error) {
	if h.manager == nil {
		return nil, fmt.Errorf("mcp not enabled")
	}
	return h.manager, nil
}

// handleList handles mcp.list RPC calls.
// Params: {} (ignored).
// Result: {"servers": []ServerStatusEntry}.
//
// The payload is masked (delta-C C-06): the same credentials the HTTP read
// paths blank — header values, env values, URL userinfo, and credential
// flags in a stdio command — must not travel the RPC surface verbatim, even
// though that transport is a same-machine 0600 unix socket. One walker
// (mcp.MaskServerStatusSecrets) serves both transports; masking is
// best-effort and never turns a listing into an error.
func (h *MCPHandler) handleList(_ context.Context, _ json.RawMessage) (any, error) {
	mgr, err := h.managerOrErr()
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"servers": mcp.MaskServerStatusEntries(mgr.AllServerStatuses()),
	}, nil
}

// handleSetEnabled handles mcp.set_enabled RPC calls.
//
// Flow:
//  1. Load on-disk config fresh (avoids lost-update if user hand-edited).
//  2. Find entry by name; return error if not found.
//  3. Mutate entry.Enabled = &enabled.
//  4. SaveMCPConfig (atomic write).
//  5. manager.Reload (applies the new configuration to runtime).
//  6. Return the updated ServerStatusEntry.
//
// Params: {"name": string, "enabled": bool}.
// Result: ServerStatusEntry.
func (h *MCPHandler) handleSetEnabled(ctx context.Context, params json.RawMessage) (any, error) {
	mgr, err := h.managerOrErr()
	if err != nil {
		return nil, err
	}
	if h.configPath == "" {
		return nil, fmt.Errorf("mcp config path not configured")
	}

	var req struct {
		Name    string `json:"name"`
		Enabled bool   `json:"enabled"`
	}
	if err := json.Unmarshal(params, &req); err != nil {
		return nil, fmt.Errorf("invalid params: %w", err)
	}
	if req.Name == "" {
		return nil, fmt.Errorf("name is required")
	}

	// Step 1: read the on-disk config fresh to avoid lost-update. Issue
	// #332: load through the placeholder-preserving lane so ${VAR} env
	// references survive the save below as literal placeholders instead of
	// being re-persisted as their expanded secret values.
	cfg, err := config.LoadMCPConfigPlaceholderPreserving(h.configPath)
	if err != nil {
		return nil, fmt.Errorf("failed to load mcp config: %w", err)
	}

	// Step 2: find the entry by name.
	idx := -1
	for i, srv := range cfg.Servers {
		if srv.Name == req.Name {
			idx = i
			break
		}
	}
	if idx < 0 {
		return nil, fmt.Errorf("mcp server %q not found", req.Name)
	}

	// Step 3: mutate the Enabled field. Always assign a fresh pointer so
	// the marshaled output includes the field even when the previous value
	// was nil (absent).
	enabled := req.Enabled
	cfg.Servers[idx].Enabled = &enabled

	// Step 4: persist atomically through the placeholder-preserving lane
	// (#332): ${VAR} env references ride the round-trip as literal
	// placeholders, never as their expanded secret values.
	if err := config.SaveMCPConfigPlaceholderPreserving(h.configPath, cfg); err != nil {
		return nil, fmt.Errorf("failed to save mcp config: %w", err)
	}

	// Step 5: reload the manager so runtime state matches on-disk config.
	// Re-read through the NORMAL expanding loader: the manager needs
	// materialized env values in headers/env, not the save-lane
	// placeholders. Reload also calls SetConfigs, which refreshes the
	// configs map used by AllServerStatuses.
	runtimeCfg, err := config.LoadMCPConfig(h.configPath)
	if err != nil {
		return nil, fmt.Errorf("mcp reload failed: %w", err)
	}
	if err := mgr.Reload(ctx, runtimeCfg.Servers); err != nil {
		return nil, fmt.Errorf("mcp reload failed: %w", err)
	}

	// Step 5b: re-sync the daemon's ToolRegistry so agents see newly-enabled
	// server tools immediately and disabled-server tools are unregistered.
	// Failures here are best-effort: the toggle itself succeeded (config is
	// persisted, manager is reloaded), so we surface a warning rather than
	// rolling back. toolRefresher may be nil in deployments that don't wire
	// a tool registry (e.g., minimal CLI builds).
	var refreshWarning string
	if h.toolRefresher != nil {
		if err := h.toolRefresher.SyncMCPTools(); err != nil {
			refreshWarning = fmt.Sprintf("tool registry sync failed: %v", err)
		}
	}

	// Step 6: return the updated entry — masked like mcp.list (delta-C C-06),
	// since ServerStatusEntry.Config is the full ServerConfig.
	srvCfg, stats, ok := mgr.ServerStatus(req.Name)
	if !ok {
		return nil, fmt.Errorf("mcp server %q vanished after reload", req.Name)
	}
	return mcp.MaskServerStatusEntry(mcp.ServerStatusEntry{
		Config:         srvCfg,
		Stats:          stats,
		RefreshWarning: refreshWarning,
	}), nil
}

// ===== MCP server CRUD (create / update / delete) =====

// validateMCPName enforces the server-name rules: non-empty, no whitespace
// anywhere, and no path separator (the name is also a URL path segment in
// the HTTP surface).
func validateMCPName(name string) error {
	if name == "" {
		return fmt.Errorf("%w: name is required", ErrMCPInvalidConfig)
	}
	if strings.ContainsRune(name, '/') || strings.ContainsFunc(name, unicode.IsSpace) {
		return fmt.Errorf("%w: name %q must not contain whitespace or '/'", ErrMCPInvalidConfig, name)
	}
	return nil
}

// normalizeAndValidateMCPServerConfig infers an empty type (stdio when a
// command is present, else http when a url is present) and validates the
// resulting entry: stdio needs a command, http needs a url, and any other
// type is invalid.
func normalizeAndValidateMCPServerConfig(cfg mcp.ServerConfig) (mcp.ServerConfig, error) {
	if err := validateMCPName(cfg.Name); err != nil {
		return cfg, err
	}
	if cfg.Type == "" {
		switch {
		case len(cfg.Command) > 0:
			cfg.Type = "stdio"
		case strings.TrimSpace(cfg.URL) != "":
			cfg.Type = "http"
		}
	}
	switch cfg.Type {
	case "stdio":
		if len(cfg.Command) == 0 || strings.TrimSpace(cfg.Command[0]) == "" {
			return cfg, fmt.Errorf("%w: stdio server requires a non-empty command", ErrMCPInvalidConfig)
		}
	case "http":
		if strings.TrimSpace(cfg.URL) == "" {
			return cfg, fmt.Errorf("%w: http server requires a non-empty url", ErrMCPInvalidConfig)
		}
	case "":
		return cfg, fmt.Errorf("%w: cannot infer type (provide command for stdio or url for http)", ErrMCPInvalidConfig)
	default:
		return cfg, fmt.Errorf("%w: unsupported type %q (want stdio or http)", ErrMCPInvalidConfig, cfg.Type)
	}
	return cfg, nil
}

// restoreMaskedMap rebuilds an env/headers map from an update payload: a
// value equal to the daemon mask sentinel (mcp.SecretMask) restores the
// stored on-disk value for the same key. Non-nil incoming maps replace the
// stored map; nil replaces with nil.
func restoreMaskedMap(existing, incoming map[string]string) map[string]string {
	if incoming == nil {
		return nil
	}
	out := make(map[string]string, len(incoming))
	for k, v := range incoming {
		if v == mcp.SecretMask {
			if old, ok := existing[k]; ok {
				out[k] = old
				continue
			}
		}
		out[k] = v
	}
	return out
}

// isMaskedArgvToken reports whether an argv token is a masked credential value:
// the bare sentinel (separate `--flag ***` form) or a `--flag=***` token.
func isMaskedArgvToken(token string) bool {
	return token == mcp.SecretMask || strings.HasSuffix(token, "="+mcp.SecretMask)
}

// restoreMaskedCommand rebuilds argv from an update payload. A masked token
// restores the stored on-disk token at the SAME index; a masked token with no
// stored counterpart at that index is an invalid-config error.
func restoreMaskedCommand(existing, incoming []string) ([]string, error) {
	if incoming == nil {
		return nil, nil
	}
	out := make([]string, len(incoming))
	for i, tok := range incoming {
		if !isMaskedArgvToken(tok) {
			out[i] = tok
			continue
		}
		if i >= len(existing) {
			return nil, fmt.Errorf("%w: masked command token at index %d has no stored value to restore", ErrMCPInvalidConfig, i)
		}
		out[i] = existing[i]
	}
	return out, nil
}

// restoreMaskedURL restores the stored URL userinfo when the incoming URL
// carries the masked sentinel as its userinfo, so a masked round-trip does
// not overwrite embedded credentials with "***".
func restoreMaskedURL(existing, incoming string) string {
	if incoming == "" || existing == "" || !strings.Contains(incoming, "@") {
		return incoming
	}
	inU, err := url.Parse(incoming)
	if err != nil || inU.User == nil || inU.User.Username() != mcp.SecretMask {
		return incoming
	}
	exU, err := url.Parse(existing)
	if err != nil || exU.User == nil {
		return incoming
	}
	inU.User = exU.User
	return inU.String()
}

// mergeMCPUpdate builds the replacement entry for an update: incoming fields
// replace the stored entry's fields, except masked values restore the stored
// values (env/headers by key, command argv by index) and an empty type keeps
// the existing type.
func mergeMCPUpdate(existing, incoming mcp.ServerConfig) (mcp.ServerConfig, error) {
	if incoming.Name != "" && incoming.Name != existing.Name {
		return existing, fmt.Errorf("%w: config.name %q does not match target server %q", ErrMCPInvalidConfig, incoming.Name, existing.Name)
	}
	merged := incoming
	merged.Name = existing.Name
	if incoming.Type == "" {
		merged.Type = existing.Type
	}
	merged.Env = restoreMaskedMap(existing.Env, incoming.Env)
	merged.Headers = restoreMaskedMap(existing.Headers, incoming.Headers)
	cmd, err := restoreMaskedCommand(existing.Command, incoming.Command)
	if err != nil {
		return existing, err
	}
	merged.Command = cmd
	merged.URL = restoreMaskedURL(existing.URL, incoming.URL)
	return normalizeAndValidateMCPServerConfig(merged)
}

// reloadRuntime reloads the manager from the on-disk config (through the
// normal expanding loader so runtime gets materialized secrets) and runs the
// optional best-effort tool refresh. Returns a soft refresh warning.
func (h *MCPHandler) reloadRuntime(ctx context.Context, mgr *mcp.Manager) (string, error) {
	runtimeCfg, err := config.LoadMCPConfig(h.configPath)
	if err != nil {
		return "", fmt.Errorf("mcp reload failed: %w", err)
	}
	if err := mgr.Reload(ctx, runtimeCfg.Servers); err != nil {
		return "", fmt.Errorf("mcp reload failed: %w", err)
	}
	var refreshWarning string
	if h.toolRefresher != nil {
		if err := h.toolRefresher.SyncMCPTools(); err != nil {
			refreshWarning = fmt.Sprintf("tool registry sync failed: %v", err)
		}
	}
	return refreshWarning, nil
}

// reloadAndMaskedStatus reloads the runtime and returns the masked status
// entry for name.
func (h *MCPHandler) reloadAndMaskedStatus(ctx context.Context, mgr *mcp.Manager, name string) (any, error) {
	refreshWarning, err := h.reloadRuntime(ctx, mgr)
	if err != nil {
		return nil, err
	}
	srvCfg, stats, ok := mgr.ServerStatus(name)
	if !ok {
		return nil, fmt.Errorf("mcp server %q vanished after reload", name)
	}
	return mcp.MaskServerStatusEntry(mcp.ServerStatusEntry{
		Config:         srvCfg,
		Stats:          stats,
		RefreshWarning: refreshWarning,
	}), nil
}

// handleCreate handles mcp.create RPC calls.
//
// Params: {"config": ServerConfig}.
// Result: masked ServerStatusEntry (with stats).
func (h *MCPHandler) handleCreate(ctx context.Context, params json.RawMessage) (any, error) {
	mgr, err := h.managerOrErr()
	if err != nil {
		return nil, err
	}
	if h.configPath == "" {
		return nil, fmt.Errorf("mcp config path not configured")
	}

	var req struct {
		Config mcp.ServerConfig `json:"config"`
	}
	if err := json.Unmarshal(params, &req); err != nil {
		return nil, fmt.Errorf("%w: invalid params: %v", ErrMCPInvalidConfig, err)
	}
	if err := validateMCPName(req.Config.Name); err != nil {
		return nil, err
	}

	cfg, err := config.LoadMCPConfigPlaceholderPreserving(h.configPath)
	if err != nil {
		return nil, fmt.Errorf("failed to load mcp config: %w", err)
	}
	for _, srv := range cfg.Servers {
		if srv.Name == req.Config.Name {
			return nil, fmt.Errorf("%w: mcp server %q already exists", ErrMCPAlreadyExists, req.Config.Name)
		}
	}

	validated, err := normalizeAndValidateMCPServerConfig(req.Config)
	if err != nil {
		return nil, err
	}
	cfg.Servers = append(cfg.Servers, validated)
	if err := config.SaveMCPConfigPlaceholderPreserving(h.configPath, cfg); err != nil {
		return nil, fmt.Errorf("failed to save mcp config: %w", err)
	}
	return h.reloadAndMaskedStatus(ctx, mgr, validated.Name)
}

// handleUpdate handles mcp.update RPC calls.
//
// Params: {"name": string, "config": ServerConfig}.
// Result: masked ServerStatusEntry (with stats).
func (h *MCPHandler) handleUpdate(ctx context.Context, params json.RawMessage) (any, error) {
	mgr, err := h.managerOrErr()
	if err != nil {
		return nil, err
	}
	if h.configPath == "" {
		return nil, fmt.Errorf("mcp config path not configured")
	}

	var req struct {
		Name   string           `json:"name"`
		Config mcp.ServerConfig `json:"config"`
	}
	if err := json.Unmarshal(params, &req); err != nil {
		return nil, fmt.Errorf("%w: invalid params: %v", ErrMCPInvalidConfig, err)
	}
	if err := validateMCPName(req.Name); err != nil {
		return nil, err
	}

	cfg, err := config.LoadMCPConfigPlaceholderPreserving(h.configPath)
	if err != nil {
		return nil, fmt.Errorf("failed to load mcp config: %w", err)
	}
	idx := -1
	for i, srv := range cfg.Servers {
		if srv.Name == req.Name {
			idx = i
			break
		}
	}
	if idx < 0 {
		return nil, fmt.Errorf("%w: mcp server %q not found", ErrMCPNotFound, req.Name)
	}

	merged, err := mergeMCPUpdate(cfg.Servers[idx], req.Config)
	if err != nil {
		return nil, err
	}
	cfg.Servers[idx] = merged
	if err := config.SaveMCPConfigPlaceholderPreserving(h.configPath, cfg); err != nil {
		return nil, fmt.Errorf("failed to save mcp config: %w", err)
	}
	return h.reloadAndMaskedStatus(ctx, mgr, merged.Name)
}

// handleDelete handles mcp.delete RPC calls.
//
// Params: {"name": string}.
// Result: {"deleted": name}.
func (h *MCPHandler) handleDelete(ctx context.Context, params json.RawMessage) (any, error) {
	mgr, err := h.managerOrErr()
	if err != nil {
		return nil, err
	}
	if h.configPath == "" {
		return nil, fmt.Errorf("mcp config path not configured")
	}

	var req struct {
		Name string `json:"name"`
	}
	if err := json.Unmarshal(params, &req); err != nil {
		return nil, fmt.Errorf("%w: invalid params: %v", ErrMCPInvalidConfig, err)
	}
	if err := validateMCPName(req.Name); err != nil {
		return nil, err
	}

	cfg, err := config.LoadMCPConfigPlaceholderPreserving(h.configPath)
	if err != nil {
		return nil, fmt.Errorf("failed to load mcp config: %w", err)
	}
	idx := -1
	for i, srv := range cfg.Servers {
		if srv.Name == req.Name {
			idx = i
			break
		}
	}
	if idx < 0 {
		return nil, fmt.Errorf("%w: mcp server %q not found", ErrMCPNotFound, req.Name)
	}
	cfg.Servers = append(cfg.Servers[:idx], cfg.Servers[idx+1:]...)
	if err := config.SaveMCPConfigPlaceholderPreserving(h.configPath, cfg); err != nil {
		return nil, fmt.Errorf("failed to save mcp config: %w", err)
	}
	if _, err := h.reloadRuntime(ctx, mgr); err != nil {
		return nil, err
	}
	return map[string]string{"deleted": req.Name}, nil
}
