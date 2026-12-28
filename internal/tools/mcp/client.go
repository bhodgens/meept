package mcp

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/internal/tools"
	"github.com/bhodgens/meept/internal/tools/mcp/transport"
)

// Client is an MCP client that communicates with a single MCP server.
type Client struct {
	name      string
	transport transport.Transport
	logger    *slog.Logger

	mu     sync.RWMutex
	tools  []ToolInfo
	filter toolFilter // per-server allow/deny policy (see tool_filter.go); zero value = allow-all
	// warnedPolicyIssues dedupes the inert-entry warnings (B-M2) to one per
	// (list, entry) pair per client, so a reconnect or health-monitor respawn
	// does not repeat a warning the operator has already seen.
	warnedPolicyIssues map[policyIssue]struct{}
	requestID          atomic.Int64
	connected          atomic.Bool

	// Server capabilities from initialize
	serverInfo   ImplementationInfo
	capabilities ServerCapabilities
}

// NewClient creates a new MCP client.
func NewClient(name string, tp transport.Transport, logger *slog.Logger) *Client {
	if logger == nil {
		logger = slog.Default()
	}
	return &Client{
		name:      name,
		transport: tp,
		logger:    logger,
	}
}

// Name returns the server name.
func (c *Client) Name() string {
	return c.name
}

// Connect starts the transport and performs the MCP handshake.
func (c *Client) Connect(ctx context.Context) error {
	c.logger.Info("connecting to MCP server", "name", c.name)

	// Start the transport
	if err := c.transport.Start(ctx); err != nil {
		return fmt.Errorf("failed to start transport: %w", err)
	}

	// Perform initialize handshake
	initResult, err := c.initialize(ctx)
	if err != nil {
		c.transport.Close()
		return fmt.Errorf("initialize failed: %w", err)
	}
	if initResult == nil {
		// "result": null unmarshals into a nil *InitializeResult; dereferencing
		// initResult.ServerInfo/Capabilities below would panic.
		c.transport.Close()
		return fmt.Errorf("initialize failed: server returned null result")
	}

	c.mu.Lock()
	c.serverInfo = initResult.ServerInfo
	c.capabilities = initResult.Capabilities
	c.mu.Unlock()

	// Send initialized notification
	if err := c.sendNotification(ctx, "notifications/initialized", nil); err != nil {
		c.logger.Warn("failed to send initialized notification", "error", err)
	}

	// Discover tools
	if err := c.refreshTools(ctx); err != nil {
		c.logger.Warn("failed to list tools", "error", err)
	}

	c.connected.Store(true)

	// Snapshot tool count under lock for logging.
	c.mu.RLock()
	toolCount := len(c.tools)
	c.mu.RUnlock()

	c.logger.Info("connected to MCP server",
		"name", c.name,
		"server", initResult.ServerInfo.Name,
		"version", initResult.ServerInfo.Version,
		"tools", toolCount,
	)

	return nil
}

// initialize performs the MCP initialize handshake.
func (c *Client) initialize(ctx context.Context) (*InitializeResult, error) {
	params := InitializeParams{
		ProtocolVersion: ProtocolVersion,
		Capabilities:    ClientCapabilities{},
		ClientInfo: ImplementationInfo{
			Name: "meept",
			// NOTE: keep in sync with internal/mcp.Version.
			// Cannot import internal/mcp directly due to import cycle.
			Version: ClientVersion,
		},
	}

	resp, err := c.request(ctx, "initialize", params)
	if err != nil {
		return nil, err
	}

	return ExtractResult[*InitializeResult](resp)
}

// refreshTools fetches the tool list from the server.
func (c *Client) refreshTools(ctx context.Context) error {
	resp, err := c.request(ctx, "tools/list", nil)
	if err != nil {
		return err
	}

	result, err := ExtractResult[*ListToolsResult](resp)
	if err != nil {
		return err
	}
	if result == nil {
		// "result": null unmarshals into a nil *ListToolsResult; dereferencing
		// result.Tools below would panic.
		return fmt.Errorf("MCP server returned null tools/list result")
	}

	c.mu.Lock()
	c.tools = result.Tools
	available := make([]string, 0, len(result.Tools))
	for _, t := range result.Tools {
		available = append(available, t.Name)
	}
	toolCount := len(c.tools)
	c.mu.Unlock()

	c.logger.Info("discovered MCP tools",
		"name", c.name,
		"count", toolCount,
	)

	// Now that the server's real tool list is known, report any policy entry
	// that matches none of it (B-M2: a typo or glob would otherwise leave the
	// allow/deny control silently inert).
	c.warnInertPolicyEntries(available)

	return nil
}

// SetToolFilter installs the per-server allow/deny tool policy on this
// client. Called by Manager.StartServer from ServerConfig.AllowedTools /
// DeniedTools. The zero-value filter (both lists empty) allows everything,
// so clients constructed without a filter (ad-hoc, tests) keep the
// previous behavior. Enforced in ListTools, ToLLMDefinitions (visibility)
// and Manager.CallTool (execution).
//
// Installing a policy also runs the inert-entry check (B-M2) against the
// tools known at that moment; Connect's refreshTools re-runs it once the
// server has actually advertised its tool list.
func (c *Client) SetToolFilter(f toolFilter) {
	c.mu.Lock()
	c.filter = f
	available := make([]string, 0, len(c.tools))
	for _, t := range c.tools {
		available = append(available, t.Name)
	}
	c.mu.Unlock()
	c.warnInertPolicyEntries(available)
}

// warnInertPolicyEntries logs one warning per allow/deny entry that cannot
// be enforcing this server's policy: a typo, a glob the filter never
// interpreted as a pattern, or a blank entry. The filter matches exactly
// (slices.Contains), so an unmatched deny entry silently allows the tool it
// was meant to block — a security control that reads as enforcement in the
// config but enforces nothing (bughunt0927 B-M2). Each (list, entry) pair
// warns once per client.
func (c *Client) warnInertPolicyEntries(available []string) {
	c.mu.RLock()
	issues := c.filter.policyIssues(available)
	c.mu.RUnlock()
	for _, issue := range issues {
		c.mu.Lock()
		if c.warnedPolicyIssues == nil {
			c.warnedPolicyIssues = make(map[policyIssue]struct{}, len(issues))
		}
		if _, seen := c.warnedPolicyIssues[issue]; seen {
			c.mu.Unlock()
			continue
		}
		c.warnedPolicyIssues[issue] = struct{}{}
		c.mu.Unlock()
		if issue.Glob {
			c.logger.Warn("MCP tool policy entry is not a pattern (matching is exact) and enforces nothing",
				"server", c.name, "list", issue.List, "entry", issue.Entry)
			continue
		}
		c.logger.Warn("MCP tool policy entry matches no tool this server advertises - check for a typo",
			"server", c.name, "list", issue.List, "entry", issue.Entry, "advertised", len(available))
	}
}

// toolAllowed reports whether a SHORT tool name passes this client's
// server policy. Exported-facing helper for the Manager's CallTool gate.
func (c *Client) toolAllowed(shortName string) bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.filter.allows(shortName)
}

// ListTools returns the available tools, minus any filtered by the
// server's allow/deny policy.
func (c *Client) ListTools() []ToolInfo {
	c.mu.RLock()
	defer c.mu.RUnlock()
	out := make([]ToolInfo, 0, len(c.tools))
	for _, t := range c.tools {
		if !c.filter.allows(t.Name) {
			continue
		}
		out = append(out, t)
	}
	return out
}

// ToLLMDefinitions converts the server's tools to LLM tool definitions.
// Tool names are prefixed with the server name (e.g., "servername.toolname").
func (c *Client) ToLLMDefinitions() []llm.ToolDefinition {
	c.mu.RLock()
	defer c.mu.RUnlock()

	definitions := make([]llm.ToolDefinition, 0, len(c.tools))
	for _, tool := range c.tools {
		if !c.filter.allows(tool.Name) {
			continue
		}
		prefixedName := fmt.Sprintf("%s.%s", c.name, tool.Name)

		// Convert input schema to FunctionParameters
		params := llm.FunctionParameters{
			Type:       "object",
			Properties: make(map[string]llm.ParameterProperty),
		}

		if tool.InputSchema != nil {
			// Extract type
			if t, ok := tool.InputSchema["type"].(string); ok {
				params.Type = t
			}

			// Extract properties
			if props, ok := tool.InputSchema["properties"].(map[string]any); ok {
				for name, propRaw := range props {
					prop, ok := propRaw.(map[string]any)
					if !ok {
						continue
					}

					paramProp := llm.ParameterProperty{}
					if t, ok := prop["type"].(string); ok {
						paramProp.Type = t
					}
					if d, ok := prop["description"].(string); ok {
						paramProp.Description = d
					}
					if enum, ok := prop["enum"].([]any); ok {
						for _, e := range enum {
							if s, ok := e.(string); ok {
								paramProp.Enum = append(paramProp.Enum, s)
							}
						}
					}

					params.Properties[name] = paramProp
				}
			}

			// Extract required
			if req, ok := tool.InputSchema["required"].([]any); ok {
				for _, r := range req {
					if s, ok := r.(string); ok {
						params.Required = append(params.Required, s)
					}
				}
			}
		}

		def := llm.NewToolDefinition(prefixedName, tool.Description, params)
		definitions = append(definitions, def)
	}

	return definitions
}

// maxMCPToolResponseSize is the maximum allowed size for MCP tool responses (1MB).
// This prevents memory exhaustion from malformed or malicious MCP server responses.
const maxMCPToolResponseSize = 1 << 20 // 1MB

// blockedFileURI is the placeholder echoed into the model context in place
// of a file-scheme resource URI.
const blockedFileURI = "[blocked: file URI not allowed]"

// sanitizeResourceURI blocks ANY URI whose scheme is "file"
// (case-insensitive, leading/trailing whitespace tolerated) and passes
// everything else through unchanged. TrimSpace before scheme extraction
// matters: a leading space (" file://x") shifts strings.Index(uri, ":")
// past the scheme and the untrimmed prefix " file" never equals "file".
func sanitizeResourceURI(uri string) string {
	trimmed := strings.TrimSpace(uri)
	if idx := strings.Index(trimmed, ":"); idx > 0 {
		scheme := strings.ToLower(trimmed[:idx])
		if scheme == "file" {
			return blockedFileURI
		}
	}
	return uri
}

// CallTool invokes a tool on the MCP server.
func (c *Client) CallTool(ctx context.Context, toolName string, arguments map[string]any) (*tools.ToolResult, error) {
	if !c.connected.Load() {
		return nil, fmt.Errorf("client not connected")
	}

	params := CallToolParams{
		Name:      toolName,
		Arguments: arguments,
	}

	resp, err := c.request(ctx, "tools/call", params)
	if err != nil {
		return tools.NewErrorResultErr(err), err
	}

	// SECURITY FIX: Validate response size to prevent memory exhaustion
	if err != nil {
		return tools.NewErrorResultErr(err), err
	}

	result, err := ExtractResult[*CallToolResult](resp)
	if err != nil {
		return tools.NewErrorResultErr(err), err
	}
	if result == nil {
		// A JSON-RPC response with "result": null unmarshals successfully
		// into a *CallToolResult with a nil value (ExtractResult returns
		// (nil, nil)). Dereferencing result.Content below would panic.
		return tools.NewErrorResult("MCP server returned null result"), nil
	}

	// SECURITY FIX: Validate content size to prevent memory exhaustion
	// Each content block is checked; total response text is capped
	totalBlocks := len(result.Content)
	if totalBlocks > 1000 {
		return tools.NewErrorResult("MCP tool response exceeds maximum block count (1000)"), nil
	}

	// Convert content blocks to text with size limit
	var text strings.Builder
	for _, block := range result.Content {
		// Check accumulated size before adding more
		if text.Len() > maxMCPToolResponseSize {
			text.WriteString("\n...[response truncated: exceeded size limit]")
			break
		}
		if text.Len() > 0 {
			text.WriteString("\n")
		}
		switch block.Type {
		case "text":
			// Truncate individual text blocks that are too large
			if len(block.Text) > maxMCPToolResponseSize {
				block.Text = block.Text[:maxMCPToolResponseSize] + "...[truncated]"
			}
			text.WriteString(block.Text)
		case "image":
			// Include image placeholder with mime type info
			if block.MimeType != "" {
				fmt.Fprintf(&text, "[image: %s]", block.MimeType)
			} else {
				text.WriteString("[image]")
			}
		case "resource":
			// SECURITY: Validate resource URI to prevent path traversal injection
			// Malicious MCP servers could inject file:// URIs pointing to sensitive files.
			// Block ANY URI whose scheme is "file" (case-insensitive).
			if block.Resource != nil && block.Resource.URI != "" {
				fmt.Fprintf(&text, "[resource: %s]", sanitizeResourceURI(block.Resource.URI))
			} else {
				text.WriteString("[resource]")
			}
		default:
			// Unknown block type - include as placeholder
			fmt.Fprintf(&text, "[unknown block: %s]", block.Type)
		}
	}

	resultText := text.String()
	if result.IsError {
		return tools.NewErrorResult(resultText), nil
	}

	return tools.NewSuccessResult(resultText), nil
}

// Close disconnects from the MCP server.
func (c *Client) Close() error {
	if !c.connected.Load() {
		return nil
	}

	c.connected.Store(false)
	c.logger.Info("disconnecting from MCP server", "name", c.name)

	// Clear cached state so stale tools/capabilities can't be accessed
	// after the connection is closed.
	c.mu.Lock()
	c.tools = nil
	c.serverInfo = ImplementationInfo{}
	c.capabilities = ServerCapabilities{}
	c.mu.Unlock()

	return c.transport.Close()
}

// IsConnected returns true if the client is connected.
// Compile-time assertion that Client implements io.Closer.
var _ io.Closer = (*Client)(nil)

func (c *Client) IsConnected() bool {
	return c.connected.Load() && c.transport.IsRunning()
}

// ServerInfo returns information about the connected server.
func (c *Client) ServerInfo() ImplementationInfo {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.serverInfo
}

// ServerCapabilities returns the server's capabilities.
func (c *Client) ServerCapabilities() ServerCapabilities {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.capabilities
}

// request sends a JSON-RPC request and waits for the response.
func (c *Client) request(ctx context.Context, method string, params any) (*Response, error) {
	id := c.requestID.Add(1)

	req := NewRequest(id, method, params)
	data, err := Serialize(req)
	if err != nil {
		return nil, fmt.Errorf("failed to serialize request: %w", err)
	}

	respData, err := c.transport.Send(ctx, data)
	if err != nil {
		return nil, fmt.Errorf("failed to send request: %w", err)
	}

	resp, err := ParseResponse(respData)
	if err != nil {
		return nil, err
	}

	return resp, nil
}

// sendNotification sends a JSON-RPC notification (no response expected).
func (c *Client) sendNotification(ctx context.Context, method string, params any) error {
	notif := NewNotification(method, params)
	data, err := Serialize(notif)
	if err != nil {
		return fmt.Errorf("failed to serialize notification: %w", err)
	}

	return c.transport.SendNotification(ctx, data)
}
