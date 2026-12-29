// Package tui provides the terminal user interface for meept.
package tui

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/bhodgens/meept/internal/errcls"
	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/internal/tui/commands"
	tuimodels "github.com/bhodgens/meept/internal/tui/models"
	"github.com/bhodgens/meept/internal/tui/types"
	"github.com/bhodgens/meept/pkg/models"
)

// RPCClient is a JSON-RPC client for communicating with the meept daemon.
// It uses a split-lock design to prevent UI blocking:
// - connMu protects connection state changes (connect/disconnect)
// - callMu serializes RPC calls to prevent interleaving
// - connected is an atomic bool for lock-free status checks
type RPCClient struct {
	socketPath string
	conn       net.Conn
	reader     *bufio.Reader
	writer     io.Writer
	connMu     sync.Mutex  // Protects conn, reader, writer during connect/disconnect
	callMu     sync.Mutex  // Serializes RPC calls (prevents request/response interleaving)
	connected  atomic.Bool // Lock-free connection status for UI queries
	timeout    time.Duration
	nextID     atomic.Int64 // Thread-safe ID generation

	// Reconnection settings
	maxRetries    int
	retryInterval time.Duration
}

// NewRPCClient creates a new RPC client.
func NewRPCClient(socketPath string) *RPCClient {
	return &RPCClient{
		socketPath:    socketPath,
		timeout:       120 * time.Second, // Match server's chat timeout
		maxRetries:    3,
		retryInterval: 500 * time.Millisecond,
	}
}

// Connect establishes a connection to the daemon.
func (c *RPCClient) Connect() error {
	c.connMu.Lock()
	defer c.connMu.Unlock()

	if c.connected.Load() {
		return nil
	}

	conn, err := net.DialTimeout("unix", c.socketPath, 5*time.Second)
	if err != nil {
		return fmt.Errorf("failed to connect to daemon: %w", err)
	}

	c.conn = conn
	c.reader = bufio.NewReader(conn)
	c.writer = conn
	c.connected.Store(true)
	return nil
}

// Close closes the connection.
func (c *RPCClient) Close() error {
	c.connMu.Lock()
	defer c.connMu.Unlock()

	if !c.connected.Load() {
		return nil
	}

	c.connected.Store(false)
	if c.conn != nil {
		return c.conn.Close() //nolint:mutexio // one-time teardown guarded by connected flag
	}
	return nil
}

// IsConnected returns whether the client is connected.
// This is lock-free to allow UI rendering without blocking on RPC calls.
func (c *RPCClient) IsConnected() bool {
	return c.connected.Load()
}

// Call makes an RPC call and returns the result.
// It will attempt to reconnect on connection errors.
func (c *RPCClient) Call(method string, params any) (json.RawMessage, error) {
	var lastErr error

	for attempt := 0; attempt <= c.maxRetries; attempt++ {
		result, err := c.callOnce(method, params)
		if err == nil {
			return result, nil
		}

		lastErr = err

		// Check if this is a connection error that warrants retry
		if !c.isConnectionError(err) {
			return nil, err
		}

		// Try to reconnect
		if attempt < c.maxRetries {
			c.connMu.Lock()
			c.connected.Store(false)
			if c.conn != nil {
				c.conn.Close() //nolint:mutexio // reconnect teardown; brief hold during retry
			}
			c.connMu.Unlock()

			time.Sleep(c.retryInterval)

			if err := c.Connect(); err != nil {
				lastErr = fmt.Errorf("reconnect failed: %w", err)
				continue
			}
		}
	}

	return nil, fmt.Errorf("call failed after %d attempts: %w", c.maxRetries+1, lastErr)
}

// isConnectionError returns true if the error suggests connection issues.
// Uses errcls.IsNetworkError for structured detection (syscall.Errno,
// io.EOF, net.ErrClosed) and also checks for the local "not connected"
// sentinel string used when the client knows it has no active connection.
func (c *RPCClient) isConnectionError(err error) bool {
	if err == nil {
		return false
	}
	if errcls.IsNetworkError(err) {
		return true
	}
	// Check for the local ErrNotConnected string constant. This is a plain
	// errors.New("not connected to daemon") — no structured sentinel — so
	// errcls.IsNetworkError won't catch it. TODO: convert ErrNotConnected
	// to a sentinel error variable for fully structured detection.
	errStr := err.Error()
	return strings.Contains(errStr, ErrNotConnected)
}

// callOnce makes a single RPC call attempt.
// Uses split-lock design: connMu briefly to get conn references, callMu to serialize calls.
func (c *RPCClient) callOnce(method string, params any) (json.RawMessage, error) {
	// Fast path: check connection status without lock
	if !c.connected.Load() {
		return nil, errors.New(ErrNotConnected)
	}

	// Build request outside of any lock
	reqID := c.nextID.Add(1)
	req := models.JSONRPCRequest{
		JSONRPC: "2.0",
		ID:      reqID,
		Method:  method,
	}

	if params != nil {
		paramsData, err := json.Marshal(params)
		if err != nil {
			return nil, fmt.Errorf("failed to marshal params: %w", err)
		}
		req.Params = paramsData
	}

	// Marshal request outside of lock
	reqData, err := json.Marshal(req)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal request: %w", err)
	}

	// Serialize RPC calls to prevent request/response interleaving
	c.callMu.Lock()
	defer c.callMu.Unlock()

	// Re-check connection status after acquiring lock
	if !c.connected.Load() {
		return nil, errors.New(ErrNotConnected)
	}

	// Get connection references under connMu (brief hold)
	c.connMu.Lock()
	conn := c.conn
	reader := c.reader
	writer := c.writer
	c.connMu.Unlock()

	if conn == nil {
		c.connected.Store(false)
		return nil, errors.New(ErrNotConnected)
	}

	// Set deadline
	if err := conn.SetDeadline(time.Now().Add(c.timeout)); err != nil {
		return nil, fmt.Errorf("failed to set deadline: %w", err)
	}
	defer func() {
		// Best-effort deadline reset; connection may already be closed.
		// A non-nil error there is expected and safe to ignore.
		_ = conn.SetDeadline(time.Time{})
	}()

	// Write length-prefixed frame
	_, err = fmt.Fprintf(writer, "%d\n", len(reqData))
	if err != nil {
		c.connected.Store(false)
		return nil, fmt.Errorf("failed to write request: %w", err)
	}

	_, err = writer.Write(reqData)
	if err != nil {
		c.connected.Store(false)
		return nil, fmt.Errorf("failed to write request body: %w", err)
	}

	// Read response
	lengthLine, err := reader.ReadString('\n')
	if err != nil {
		c.connected.Store(false)
		return nil, fmt.Errorf("failed to read response (daemon may be busy or disconnected): %w", err)
	}

	length, err := strconv.Atoi(strings.TrimSpace(lengthLine))
	if err != nil {
		return nil, fmt.Errorf("invalid response format: %w", err)
	}

	if length <= 0 || length > 10*1024*1024 {
		return nil, fmt.Errorf("invalid response length: %d", length)
	}

	respData := make([]byte, length)
	_, err = io.ReadFull(reader, respData)
	if err != nil {
		c.connected.Store(false)
		return nil, fmt.Errorf("failed to read response body: %w", err)
	}

	// Parse response
	var resp models.JSONRPCResponse
	if err := json.Unmarshal(respData, &resp); err != nil { //nolint:mutexio // unmarshal of local respData under callMu serialize-RPC lock
		return nil, fmt.Errorf("failed to parse response: %w", err)
	}

	if resp.Error != nil {
		return nil, fmt.Errorf("[%d] %s", resp.Error.Code, resp.Error.Message)
	}

	return resp.Result, nil
}

// SetTimeout sets the RPC call timeout.
func (c *RPCClient) SetTimeout(d time.Duration) {
	c.connMu.Lock()
	defer c.connMu.Unlock()
	c.timeout = d
}

// Deprecated: blocking chat send — superseded by SubmitChat +
// awaitTurnCmd (async-turn-migration leaf 04). Kept for leaf 07's
// removal sweep; other callers, if any, keep working.
func (c *RPCClient) Chat(ctx context.Context, message, conversationID string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	params := map[string]string{
		ParamMessage:        message,
		ParamConversationID: conversationID,
	}

	result, err := c.Call("chat", params)
	if err != nil {
		return "", err
	}

	var resp struct {
		Reply string `json:"reply"`
		Error string `json:"error"`
	}
	if err := json.Unmarshal(result, &resp); err != nil {
		return "", fmt.Errorf("failed to parse chat response: %w", err)
	}

	if resp.Error != "" {
		return resp.Reply, fmt.Errorf("%s", resp.Error)
	}

	return resp.Reply, nil
}

// Deprecated: blocking chat send with parts — superseded by SubmitChat +
// awaitTurnCmd (async-turn-migration leaf 04). Kept for leaf 07's
// removal sweep; other callers, if any, keep working.
func (c *RPCClient) ChatWithParts(ctx context.Context, message, conversationID string, parts []llm.ContentPart) (string, error) {
	// Fast path: no parts, delegate to plain Chat to avoid touching params shape.
	if len(parts) == 0 {
		return c.Chat(ctx, message, conversationID)
	}

	if err := ctx.Err(); err != nil {
		return "", err
	}
	params := map[string]any{
		ParamMessage:        message,
		ParamConversationID: conversationID,
		"parts":             parts,
	}

	result, err := c.Call("chat", params)
	if err != nil {
		return "", err
	}

	var resp struct {
		Reply string `json:"reply"`
		Error string `json:"error"`
	}
	if err := json.Unmarshal(result, &resp); err != nil {
		return "", fmt.Errorf("failed to parse chat response: %w", err)
	}

	if resp.Error != "" {
		return resp.Reply, fmt.Errorf("%s", resp.Error)
	}

	return resp.Reply, nil
}

// UploadFile uploads a file to the daemon's UploadService and returns the
// resulting upload ID (SHA-256 of the file content). The ID can be embedded
// in ContentPart.ImageRef.URL as "file://<id>" for multimodal chat messages.
// The file is base64-encoded in transit; MIME is derived from the file
// extension (defaulting to image/png for unknown image extensions).
func (c *RPCClient) UploadFile(ctx context.Context, filePath string) (string, error) {
	data, err := os.ReadFile(filePath)
	if err != nil {
		return "", fmt.Errorf("failed to read file: %w", err)
	}

	mimeType := mimeTypeForExt(filepath.Ext(filePath))

	encoded := base64.StdEncoding.EncodeToString(data)
	result, err := c.Call("upload.upload", map[string]any{
		"data":      encoded,
		"filename":  filepath.Base(filePath),
		"mime_type": mimeType,
	})
	if err != nil {
		return "", err
	}

	// Response shape: {"status":"ok","upload":{...}}
	raw := struct {
		Status string         `json:"status"`
		Upload map[string]any `json:"upload"`
	}{}
	if err := json.Unmarshal(result, &raw); err != nil {
		return "", fmt.Errorf("failed to parse upload response: %w", err)
	}
	if raw.Upload == nil {
		return "", fmt.Errorf("upload response missing upload field")
	}
	id, _ := raw.Upload["id"].(string)
	if id == "" {
		return "", fmt.Errorf("upload response missing id")
	}
	return id, nil
}

// mimeTypeForExt maps a lowercase file extension (including the dot) to its
// MIME type. Returns "image/png" as a safe default for unknown image types.
func mimeTypeForExt(ext string) string {
	switch strings.ToLower(ext) {
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".gif":
		return "image/gif"
	case ".webp":
		return "image/webp"
	case ".png", "":
		fallthrough
	default:
		return "image/png"
	}
}

// Status gets the daemon status.
func (c *RPCClient) Status() (*types.DaemonStatusResponse, error) {
	result, err := c.Call("status", nil)
	if err != nil {
		return nil, err
	}

	var resp types.DaemonStatusResponse
	if err := json.Unmarshal(result, &resp); err != nil {
		return nil, fmt.Errorf("failed to parse status response: %w", err)
	}

	return &resp, nil
}

// UsageSession gets per-session token/cost usage (C-D4 usage.session RPC:
// {session_id} -> {session_id, totals{...}, by_model[...]}).
func (c *RPCClient) UsageSession(sessionID string) (*types.UsageSessionResponse, error) {
	result, err := c.Call("usage.session", map[string]any{"session_id": sessionID})
	if err != nil {
		return nil, err
	}

	var resp types.UsageSessionResponse
	if err := json.Unmarshal(result, &resp); err != nil {
		return nil, fmt.Errorf("failed to parse usage.session response: %w", err)
	}

	return &resp, nil
}

// ListJobs gets the list of scheduled jobs.
func (c *RPCClient) ListJobs() (*types.JobListResponse, error) {
	result, err := c.Call("scheduler.list_jobs", nil)
	if err != nil {
		return nil, err
	}

	var resp types.JobListResponse
	if err := json.Unmarshal(result, &resp); err != nil {
		return nil, fmt.Errorf("failed to parse jobs response: %w", err)
	}

	return &resp, nil
}

// QueryMemory queries the memory store.
func (c *RPCClient) QueryMemory(query string, limit int) (*types.MemoryQueryResponse, error) {
	params := map[string]any{
		"query":    query,
		ParamLimit: limit,
	}

	result, err := c.Call("memory.query", params)
	if err != nil {
		return nil, err
	}

	var resp types.MemoryQueryResponse
	if err := json.Unmarshal(result, &resp); err != nil {
		return nil, fmt.Errorf("failed to parse memory response: %w", err)
	}

	return &resp, nil
}

// ReviewQueue calls the daemon's memory.reviewQueue method (the same
// surface the `meept memory review` CLI uses; leaf T03-L2).
func (c *RPCClient) ReviewQueue(params *tuimodels.ReviewQueueParams) (*tuimodels.ReviewQueueResponse, error) {
	var p any
	if params != nil {
		p = params
	}
	result, err := c.Call("memory.reviewQueue", p)
	if err != nil {
		return nil, err
	}
	var resp tuimodels.ReviewQueueResponse
	if err := json.Unmarshal(result, &resp); err != nil {
		return nil, fmt.Errorf("failed to parse review queue response: %w", err)
	}
	return &resp, nil
}

// ActivityQuery calls the daemon's activity.query method (C2, activity-views
// leaf 02). Returns the decoded records plus the total count BEFORE
// limit/offset paging.
func (c *RPCClient) ActivityQuery(params tuimodels.ActivityQueryParams) ([]tuimodels.ActivityRecordJSON, int, error) {
	result, err := c.Call("activity.query", params)
	if err != nil {
		return nil, 0, err
	}
	var resp tuimodels.ActivityQueryResponse
	if err := json.Unmarshal(result, &resp); err != nil {
		return nil, 0, fmt.Errorf("failed to parse activity query response: %w", err)
	}
	return resp.Records, resp.Total, nil
}

// ActivityRecent calls the daemon's activity.recent method (C2 live tail
// from the ring buffer). Returns records in insertion order (oldest
// first, newest last - tail -f style; matches ring.Tail and the
// activity-views e2e order pin), the ring's dropped
// counter, and the total record count.
func (c *RPCClient) ActivityRecent(limit int) ([]tuimodels.ActivityRecordJSON, int, int, error) {
	params := map[string]int{ParamLimit: limit}
	result, err := c.Call("activity.recent", params)
	if err != nil {
		return nil, 0, 0, err
	}
	var resp struct {
		Records []tuimodels.ActivityRecordJSON `json:"records"`
		Dropped int                            `json:"dropped"`
	}
	if err := json.Unmarshal(result, &resp); err != nil {
		return nil, 0, 0, fmt.Errorf("failed to parse activity recent response: %w", err)
	}
	return resp.Records, resp.Dropped, len(resp.Records), nil
}

// ActivityFindings calls the daemon's activity.findings method (C2).
func (c *RPCClient) ActivityFindings(params tuimodels.FindingsParams) ([]tuimodels.FindingJSON, int, error) {
	result, err := c.Call("activity.findings", params)
	if err != nil {
		return nil, 0, err
	}
	var resp tuimodels.FindingsResponse
	if err := json.Unmarshal(result, &resp); err != nil {
		return nil, 0, fmt.Errorf("failed to parse activity findings response: %w", err)
	}
	return resp.Findings, resp.Total, nil
}

// AgentsReview calls the daemon's agents.review method (C4: drift score +
// recent findings for one employee).
func (c *RPCClient) AgentsReview(employeeID string) (tuimodels.DriftJSON, error) {
	params := map[string]string{"employee_id": employeeID}
	result, err := c.Call("agents.review", params)
	if err != nil {
		return tuimodels.DriftJSON{}, err
	}
	var resp tuimodels.DriftJSON
	if err := json.Unmarshal(result, &resp); err != nil {
		return tuimodels.DriftJSON{}, fmt.Errorf("failed to parse agents review response: %w", err)
	}
	if resp.EmployeeID == "" {
		resp.EmployeeID = employeeID
	}
	return resp, nil
}

// PromoteClaim promotes one auto claim via memory.promoteClaim (optional
// human verdict reason; enforced ≤512B daemon-side).
func (c *RPCClient) PromoteClaim(id, reason string) error {
	params := map[string]string{"id": id}
	if reason != "" {
		params["reason"] = reason
	}
	if _, err := c.Call("memory.promoteClaim", params); err != nil {
		return err
	}
	return nil
}

// RejectClaim rejects one auto claim via memory.rejectClaim.
func (c *RPCClient) RejectClaim(id, reason string) error {
	params := map[string]string{"id": id}
	if reason != "" {
		params["reason"] = reason
	}
	if _, err := c.Call("memory.rejectClaim", params); err != nil {
		return err
	}
	return nil
}

// GetRecentMemories retrieves the most recent memories.
func (c *RPCClient) GetRecentMemories(limit int) (*types.MemoryQueryResponse, error) {
	params := map[string]any{
		ParamLimit: limit,
	}

	result, err := c.Call("memory.recent", params)
	if err != nil {
		return nil, err
	}

	var resp types.MemoryQueryResponse
	if err := json.Unmarshal(result, &resp); err != nil {
		return nil, fmt.Errorf("failed to parse memory response: %w", err)
	}

	return &resp, nil
}

// ListWorkers gets the list of active agent workers.
func (c *RPCClient) ListWorkers() (*types.WorkerListResponse, error) {
	result, err := c.Call("agent.workers.list", nil)
	if err != nil {
		return nil, err
	}

	var resp types.WorkerListResponse
	if err := json.Unmarshal(result, &resp); err != nil {
		return nil, fmt.Errorf("failed to parse workers response: %w", err)
	}

	return &resp, nil
}

// CreateSession creates a new session.
func (c *RPCClient) CreateSession(name string, cwd string) (*types.Session, error) {
	params := map[string]any{ParamName: name}
	// Creation stamp (session-origin-views leaf 02): the TUI's create
	// call declares its C1 origin. An older daemon handler that ignores
	// unknown params is unaffected; leaf 03 consumes it in handleCreate.
	params["origin"] = "tui"
	if cwd != "" {
		params["detection_context"] = map[string]string{"cwd": cwd}
	}
	result, err := c.Call("session.create", params)
	if err != nil {
		return nil, err
	}

	var resp types.Session
	if err := json.Unmarshal(result, &resp); err != nil {
		return nil, fmt.Errorf("failed to parse session response: %w", err)
	}

	return &resp, nil
}

// ListSessions gets all sessions (no origin filter — the legacy C2 path,
// byte-identical to pre-session-origin-views behavior). Kept with its
// original signature because internal/transport and internal/sharedclient
// pin it; the sessions tab uses ListSessionsFiltered.
func (c *RPCClient) ListSessions() (*types.SessionListResponse, error) {
	return c.ListSessionsFiltered(nil)
}

// ListSessionsFiltered gets sessions whose origin is in originAny
// (session-origin-views C2: session.list {"origin_any": [...]}). A nil or
// empty originAny omits the param entirely and lists EVERYTHING — the
// absent-filter legacy contract (the sessions tab's "all" mode relies on
// this exact shape).
func (c *RPCClient) ListSessionsFiltered(originAny []string) (*types.SessionListResponse, error) {
	var params any
	if len(originAny) > 0 {
		params = map[string]any{"origin_any": originAny}
	}
	result, err := c.Call("session.list", params)
	if err != nil {
		return nil, err
	}

	var resp types.SessionListResponse
	if err := json.Unmarshal(result, &resp); err != nil {
		return nil, fmt.Errorf("failed to parse sessions response: %w", err)
	}

	// Debug: log session descriptions to verify they're being returned
	for _, s := range resp.Sessions {
		slog.Debug("ListSessions result", "id", s.ID, "name", s.Name, "description", s.Description)
	}

	return &resp, nil
}

// AttachSession attaches a client to a session.
func (c *RPCClient) AttachSession(sessionID, clientID string) error {
	params := map[string]string{
		ParamSessionID: sessionID,
		ParamClientID:  clientID,
	}
	_, err := c.Call("session.attach", params)
	return err
}

// DetachSession detaches a client from a session.
func (c *RPCClient) DetachSession(sessionID, clientID string) error {
	params := map[string]string{
		ParamSessionID: sessionID,
		ParamClientID:  clientID,
	}
	_, err := c.Call("session.detach", params)
	return err
}

// GetMostRecentSession gets the most recently active session.
func (c *RPCClient) GetMostRecentSession() (*types.Session, error) {
	result, err := c.Call("session.get_most_recent", nil)
	if err != nil {
		return nil, err
	}

	var resp types.Session
	if err := json.Unmarshal(result, &resp); err != nil {
		return nil, fmt.Errorf("failed to parse session response: %w", err)
	}

	return &resp, nil
}

// DeleteSession deletes a session by ID.
func (c *RPCClient) DeleteSession(sessionID string) error {
	params := map[string]string{"id": sessionID}
	_, err := c.Call("session.delete", params)
	return err
}

// GetSession retrieves a session by ID.
func (c *RPCClient) GetSession(sessionID string) (*types.Session, error) {
	params := map[string]string{"id": sessionID}
	result, err := c.Call("session.get", params)
	if err != nil {
		return nil, err
	}

	var resp types.Session
	if err := json.Unmarshal(result, &resp); err != nil {
		return nil, fmt.Errorf("failed to parse session response: %w", err)
	}

	return &resp, nil
}

// ArchiveSession sets or clears the archived flag on a session via the
// "sessions.archive" RPC method (registered in internal/daemon/session_rpc.go).
func (c *RPCClient) ArchiveSession(sessionID string, archived bool) error {
	params := map[string]any{"id": sessionID, "archived": archived}
	_, err := c.Call("sessions.archive", params)
	return err
}

// SaveSessionMessages saves messages for a session.
func (c *RPCClient) SaveSessionMessages(sessionID string, messages []types.SessionMessage) error {
	params := map[string]any{
		ParamSessionID: sessionID,
		"messages":     messages,
	}
	_, err := c.Call("session.messages.save", params)
	return err
}

// GetSessionMessages retrieves messages for a session with pagination.
func (c *RPCClient) GetSessionMessages(sessionID string, offset, limit int) (*types.SessionMessagesResponse, error) {
	params := map[string]any{
		ParamSessionID: sessionID,
		"offset":       offset,
		ParamLimit:     limit,
	}
	result, err := c.Call("session.messages.get", params)
	if err != nil {
		return nil, err
	}

	var resp types.SessionMessagesResponse
	if err := json.Unmarshal(result, &resp); err != nil {
		return nil, fmt.Errorf("failed to parse session messages response: %w", err)
	}

	return &resp, nil
}

// UpdateSessionDescription updates a session's description.
func (c *RPCClient) UpdateSessionDescription(sessionID, description string) error {
	params := map[string]string{
		ParamSessionID:   sessionID,
		ParamDescription: description,
	}
	_, err := c.Call("session.update_description", params)
	return err
}

// GenerateSessionDescription uses LLM to generate a session description.
func (c *RPCClient) GenerateSessionDescription(sessionID, firstMessage, projectName string) (*types.GenerateDescriptionResult, error) {
	params := map[string]string{
		ParamSessionID:  sessionID,
		"first_message": firstMessage,
		"project_name":  projectName,
	}
	result, err := c.Call("session.generate_description", params)
	if err != nil {
		return nil, err
	}

	var resp types.GenerateDescriptionResult
	if err := json.Unmarshal(result, &resp); err != nil {
		return nil, err
	}
	return &resp, nil
}

// ============================================================================
// Session Work Control Methods
// ============================================================================

// StopSession stops all work for a session.
func (c *RPCClient) StopSession(sessionID string) (*types.StopSessionResponse, error) {
	params := map[string]string{ParamSessionID: sessionID}
	result, err := c.Call("session.stop", params)
	if err != nil {
		return nil, err
	}

	var resp types.StopSessionResponse
	if err := json.Unmarshal(result, &resp); err != nil {
		return nil, fmt.Errorf("failed to parse stop session response: %w", err)
	}

	return &resp, nil
}

// SetEndReason records the C-G1 close-path end_reason on a session
// (session.set_end_reason RPC). Validated daemon-side against the enum.
func (c *RPCClient) SetEndReason(sessionID, reason string) error {
	params := map[string]string{
		ParamSessionID: sessionID,
		"end_reason":   reason,
	}
	_, err := c.Call("session.set_end_reason", params)
	return err
}

// GetSessionChildTasks gets tasks associated with a session.
func (c *RPCClient) GetSessionChildTasks(sessionID string) ([]string, error) {
	params := map[string]string{ParamSessionID: sessionID}
	result, err := c.Call("session.get_child_tasks", params)
	if err != nil {
		return nil, err
	}

	var resp struct {
		Tasks []string `json:"tasks"`
	}
	if err := json.Unmarshal(result, &resp); err != nil {
		return nil, fmt.Errorf("failed to parse child tasks response: %w", err)
	}

	return resp.Tasks, nil
}

// ============================================================================
// Task Methods
// ============================================================================

// CreateTask creates a new task.
func (c *RPCClient) CreateTask(name, description string) (*types.Task, error) {
	params := map[string]string{
		ParamName:        name,
		ParamDescription: description,
	}
	result, err := c.Call("task.create", params)
	if err != nil {
		return nil, err
	}

	var resp types.Task
	if err := json.Unmarshal(result, &resp); err != nil {
		return nil, fmt.Errorf("failed to parse task response: %w", err)
	}

	return &resp, nil
}

// GetTask retrieves a task by ID.
func (c *RPCClient) GetTask(taskID string) (*types.Task, error) {
	params := map[string]string{"id": taskID}
	result, err := c.Call("task.get", params)
	if err != nil {
		return nil, err
	}

	var resp types.Task
	if err := json.Unmarshal(result, &resp); err != nil {
		return nil, fmt.Errorf("failed to parse task response: %w", err)
	}

	return &resp, nil
}

// ListTasks gets all tasks.
func (c *RPCClient) ListTasks(state string, limit int) (*types.TaskListResponse, error) {
	params := map[string]any{
		ParamState: state,
		ParamLimit: limit,
	}
	result, err := c.Call("task.list", params)
	if err != nil {
		return nil, err
	}

	var resp types.TaskListResponse
	if err := json.Unmarshal(result, &resp); err != nil {
		return nil, fmt.Errorf("failed to parse tasks response: %w", err)
	}

	return &resp, nil
}

// ListTasksExtended gets all tasks with memory context fields.
func (c *RPCClient) ListTasksExtended() (*types.TaskExtendedListResponse, error) {
	result, err := c.Call("task.list_extended", nil)
	if err != nil {
		// Fallback to regular task list and convert
		regularResp, fallbackErr := c.ListTasks("", 100)
		if fallbackErr != nil {
			return nil, err // Return original error
		}
		// Convert Task to TaskExtended
		extended := make([]types.TaskExtended, len(regularResp.Tasks))
		for i, t := range regularResp.Tasks {
			extended[i] = types.TaskExtended{Task: t}
		}
		return &types.TaskExtendedListResponse{Tasks: extended}, nil
	}

	var resp types.TaskExtendedListResponse
	if err := json.Unmarshal(result, &resp); err != nil {
		return nil, fmt.Errorf("failed to parse tasks extended response: %w", err)
	}

	return &resp, nil
}

// ListTaskSteps returns the steps for a task.
func (c *RPCClient) ListTaskSteps(taskID string) (*types.TaskStepsResponse, error) {
	params := map[string]string{ParamTaskID: taskID}
	result, err := c.Call("task.steps", params)
	if err != nil {
		return nil, err
	}

	var resp types.TaskStepsResponse
	if err := json.Unmarshal(result, &resp); err != nil {
		return nil, fmt.Errorf("failed to parse task steps response: %w", err)
	}

	return &resp, nil
}

// DeleteTask deletes a task by ID.
func (c *RPCClient) DeleteTask(taskID string) error {
	params := map[string]string{"id": taskID}
	_, err := c.Call("task.delete", params)
	return err
}

// CancelTask transitions a task to StateCancelled. This is a state flip
// only; it does not interrupt any in-flight jobs.
func (c *RPCClient) CancelTask(taskID string) error {
	params := map[string]string{"id": taskID}
	_, err := c.Call("task.cancel", params)
	return err
}

// ApproveTask resumes a task paused at the approval gate via
// StrategicPlanner.ApprovePlan (persist pending steps + schedule).
func (c *RPCClient) ApproveTask(taskID string) error {
	params := map[string]string{"task_id": taskID}
	_, err := c.Call("task.approve", params)
	return err
}

// RejectTask cancels a task awaiting approval.
func (c *RPCClient) RejectTask(taskID, reason string) error {
	params := map[string]string{"task_id": taskID, "reason": reason}
	_, err := c.Call("task.reject", params)
	return err
}

// LinkTaskSession links a session to a task.
func (c *RPCClient) LinkTaskSession(taskID, sessionID string) error {
	params := map[string]string{
		ParamTaskID:    taskID,
		ParamSessionID: sessionID,
	}
	_, err := c.Call("task.link", params)
	return err
}

// UnlinkTaskSession removes a session-task link.
func (c *RPCClient) UnlinkTaskSession(taskID, sessionID string) error {
	params := map[string]string{
		ParamTaskID:    taskID,
		ParamSessionID: sessionID,
	}
	_, err := c.Call("task.unlink", params)
	return err
}

// ============================================================================
// Queue Methods
// ============================================================================

// GetQueueStats gets queue statistics.
func (c *RPCClient) GetQueueStats() (*types.QueueStatsResponse, error) {
	result, err := c.Call("queue.stats", nil)
	if err != nil {
		return nil, err
	}

	var resp types.QueueStatsResponse
	if err := json.Unmarshal(result, &resp); err != nil {
		return nil, fmt.Errorf("failed to parse queue stats response: %w", err)
	}

	return &resp, nil
}

// ListQueueJobs gets jobs in a given state.
func (c *RPCClient) ListQueueJobs(state string, limit int) (*types.QueueJobListResponse, error) {
	params := map[string]any{
		ParamState: state,
		ParamLimit: limit,
	}
	result, err := c.Call("queue.list", params)
	if err != nil {
		return nil, err
	}

	var resp types.QueueJobListResponse
	if err := json.Unmarshal(result, &resp); err != nil {
		return nil, fmt.Errorf("failed to parse queue jobs response: %w", err)
	}

	return &resp, nil
}

// RetryQueueJob retries a failed job.
func (c *RPCClient) RetryQueueJob(jobID string) error {
	params := map[string]string{"job_id": jobID}
	_, err := c.Call("queue.retry", params)
	return err
}

// ============================================================================
// Worker Pool Methods
// ============================================================================

// GetWorkerPoolStats gets worker pool statistics.
func (c *RPCClient) GetWorkerPoolStats() (*types.WorkerPoolStats, error) {
	result, err := c.Call("worker.stats", nil)
	if err != nil {
		return nil, err
	}

	var resp types.WorkerPoolStats
	if err := json.Unmarshal(result, &resp); err != nil {
		return nil, fmt.Errorf("failed to parse worker pool stats response: %w", err)
	}

	return &resp, nil
}

// ListPoolWorkers gets all workers in the pool.
func (c *RPCClient) ListPoolWorkers() (*types.WorkerPoolResponse, error) {
	result, err := c.Call("worker.list", nil)
	if err != nil {
		return nil, err
	}

	var resp types.WorkerPoolResponse
	if err := json.Unmarshal(result, &resp); err != nil {
		return nil, fmt.Errorf("failed to parse workers response: %w", err)
	}

	return &resp, nil
}

// ScaleWorkerPool adjusts the number of workers.
func (c *RPCClient) ScaleWorkerPool(targetCount int) error {
	params := map[string]int{"target_count": targetCount}
	_, err := c.Call("worker.scale", params)
	return err
}

// ============================================================================
// Cache Methods
// ============================================================================

// CacheStats gets token cache statistics.
func (c *RPCClient) CacheStats() (*types.CacheStatsResponse, error) {
	result, err := c.Call("cache.stats", nil)
	if err != nil {
		return nil, err
	}

	var resp types.CacheStatsResponse
	if err := json.Unmarshal(result, &resp); err != nil {
		return nil, fmt.Errorf("failed to parse cache stats response: %w", err)
	}

	return &resp, nil
}

// CacheClear clears all cache entries.
func (c *RPCClient) CacheClear() error {
	_, err := c.Call("cache.clear", nil)
	return err
}

// CacheInvalidate invalidates cache entries for a specific file.
func (c *RPCClient) CacheInvalidate(filePath string) error {
	params := map[string]string{"file_path": filePath}
	_, err := c.Call("cache.invalidate", params)
	return err
}

// CacheInspect inspects cache entries matching a prompt hash.
func (c *RPCClient) CacheInspect(promptHash string) (*types.CacheInspectResponse, error) {
	params := map[string]string{"prompt_hash": promptHash}
	result, err := c.Call("cache.inspect", params)
	if err != nil {
		return nil, err
	}

	var resp types.CacheInspectResponse
	if err := json.Unmarshal(result, &resp); err != nil {
		return nil, fmt.Errorf("failed to parse cache inspect response: %w", err)
	}

	return &resp, nil
}

// ============================================================================
// Steering and Follow-Up Queue Methods
// ============================================================================

// Steer sends a steering message to an active conversation.
func (c *RPCClient) Steer(message, conversationID string) error {
	req := map[string]string{
		ParamMessage:        message,
		ParamConversationID: conversationID,
		"source":            "tui",
	}
	_, err := c.Call("chat.steer", req)
	return err
}

// FollowUp sends a follow-up message to an active conversation.
func (c *RPCClient) FollowUp(message, conversationID string) error {
	req := map[string]string{
		ParamMessage:        message,
		ParamConversationID: conversationID,
		"source":            "tui",
	}
	_, err := c.Call("chat.followup", req)
	return err
}

// GetQueueStatus returns the current queue state for a conversation.
func (c *RPCClient) GetQueueStatus(conversationID string) (*types.QueueStatusResponse, error) {
	req := map[string]string{ParamConversationID: conversationID}
	result, err := c.Call("chat.queue_status", req)
	if err != nil {
		return nil, err
	}

	var resp types.QueueStatusResponse
	if err := json.Unmarshal(result, &resp); err != nil {
		return nil, fmt.Errorf("failed to parse queue status response: %w", err)
	}

	return &resp, nil
}

// RestorePendingFollowUps checks for persisted follow-ups for a conversation.
func (c *RPCClient) RestorePendingFollowUps(conversationID string) error {
	req := map[string]string{ParamConversationID: conversationID}
	_, err := c.Call("chat.queue.restore", req)
	return err
}

// ============================================================================
// Branch Methods
// ============================================================================

// NavigateBranch navigates to a prior message in a session, creating a new branch.
func (c *RPCClient) NavigateBranch(sessionID string, targetMessageID int64) error {
	params := map[string]any{
		ParamSessionID:      sessionID,
		"target_message_id": targetMessageID,
	}
	_, err := c.Call("session.branch.navigate", params)
	return err
}

// BranchInfo is an alias for the shared type.
type BranchInfo = types.BranchInfo

// ListBranches lists all branches in a session.
func (c *RPCClient) ListBranches(sessionID string) ([]BranchInfo, error) {
	params := map[string]string{ParamSessionID: sessionID}
	result, err := c.Call("session.branches.list", params)
	if err != nil {
		return nil, err
	}

	var resp struct {
		Branches []BranchInfo `json:"branches"`
	}
	if err := json.Unmarshal(result, &resp); err != nil {
		return nil, fmt.Errorf("failed to parse branches response: %w", err)
	}

	return resp.Branches, nil
}

// ForkSession forks a session from a specific message, returning the new session ID.
func (c *RPCClient) ForkSession(sessionID string, fromMessageID int64, name string) (string, error) {
	params := map[string]any{
		ParamSessionID:    sessionID,
		"from_message_id": fromMessageID,
		ParamName:         name,
	}
	result, err := c.Call("session.fork", params)
	if err != nil {
		return "", err
	}

	var resp struct {
		NewSessionID string `json:"new_session_id"`
	}
	if err := json.Unmarshal(result, &resp); err != nil {
		return "", fmt.Errorf("failed to parse fork response: %w", err)
	}

	return resp.NewSessionID, nil
}

// TreeNodeInfo is an alias for the shared type.
type TreeNodeInfo = types.TreeNodeInfo

// GetTree returns the conversation tree for a session.
func (c *RPCClient) GetTree(sessionID string) ([]TreeNodeInfo, error) {
	params := map[string]string{ParamSessionID: sessionID}
	result, err := c.Call("session.tree.get", params)
	if err != nil {
		return nil, err
	}

	var resp struct {
		Nodes []TreeNodeInfo `json:"nodes"`
	}
	if err := json.Unmarshal(result, &resp); err != nil {
		return nil, fmt.Errorf("failed to parse tree response: %w", err)
	}

	return resp.Nodes, nil
}

// ============================================================================
// Template Methods
// ============================================================================

// TemplateInfo holds basic info about a template returned by ListTemplates.
type TemplateInfo struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Scope       string `json:"scope"`
}

// ListTemplates fetches all available template names from the daemon.
// Returns template names suitable for autocomplete and invocation.
func (c *RPCClient) ListTemplates() ([]TemplateInfo, error) {
	result, err := c.Call("templates.list", nil)
	if err != nil {
		return nil, err
	}

	var resp struct {
		Templates []TemplateInfo `json:"templates"`
		Count     int            `json:"count"`
	}
	if err := json.Unmarshal(result, &resp); err != nil {
		return nil, fmt.Errorf("failed to parse templates list response: %w", err)
	}

	return resp.Templates, nil
}

// InvokeTemplate substitutes arguments into a template and executes it via the
// daemon. Returns the substituted prompt text. If the daemon has an executor
// configured, it also returns the LLM response content.
func (c *RPCClient) InvokeTemplate(name string, args []string) (string, error) {
	params := map[string]any{
		ParamName: name,
		"args":    args,
	}

	result, err := c.Call("templates.invoke", params)
	if err != nil {
		return "", err
	}

	var resp struct {
		Prompt  string `json:"prompt"`
		Content string `json:"content"`
		Success bool   `json:"success"`
	}
	if err := json.Unmarshal(result, &resp); err != nil {
		return "", fmt.Errorf("failed to parse template invoke response: %w", err)
	}

	// If the daemon executed the template and returned LLM content, use that.
	if resp.Content != "" {
		return resp.Content, nil
	}

	// Otherwise return the substituted prompt text.
	return resp.Prompt, nil
}

// ============================================================================
// Project Methods
// ============================================================================

// ListProjects fetches all registered projects from the daemon.
func (c *RPCClient) ListProjects() (*types.ProjectListResponse, error) {
	result, err := c.Call("project.list", nil)
	if err != nil {
		return nil, err
	}

	var resp types.ProjectListResponse
	if err := json.Unmarshal(result, &resp); err != nil {
		return nil, fmt.Errorf("failed to parse projects response: %w", err)
	}

	return &resp, nil
}

// GetProject fetches a single project by ID.
func (c *RPCClient) GetProject(id string) (*types.ProjectInfo, error) {
	params := map[string]string{"id": id}
	result, err := c.Call("project.get", params)
	if err != nil {
		return nil, err
	}

	var resp types.ProjectInfo
	if err := json.Unmarshal(result, &resp); err != nil {
		return nil, fmt.Errorf("failed to parse project response: %w", err)
	}

	return &resp, nil
}

// RegisterProject registers a new project with the daemon.
func (c *RPCClient) RegisterProject(name, gitURL, localPath string) (*types.ProjectInfo, error) {
	params := map[string]string{
		ParamName: name,
	}
	if gitURL != "" {
		params["git_url"] = gitURL
	}
	if localPath != "" {
		params["local_path"] = localPath
	}

	result, err := c.Call("project.register", params)
	if err != nil {
		return nil, err
	}

	var resp types.ProjectInfo
	if err := json.Unmarshal(result, &resp); err != nil {
		return nil, fmt.Errorf("failed to parse project register response: %w", err)
	}

	return &resp, nil
}

// UnregisterProject removes a project registration from the daemon.
func (c *RPCClient) UnregisterProject(id string) error {
	params := map[string]string{"id": id}
	_, err := c.Call("project.unregister", params)
	return err
}

// SetProject binds a project to a session.
func (c *RPCClient) SetProject(sessionID, projectID string) error {
	params := map[string]string{
		ParamSessionID: sessionID,
		"project_id":   projectID,
	}
	_, err := c.Call("project.set", params)
	return err
}

// SetProjectPath binds a session to a project resolved from an absolute
// path (project.set with the path param — the daemon CreateOrResolves the
// path, mirroring the Flutter SDK client's setProject(path:) accept flow).
func (c *RPCClient) SetProjectPath(sessionID, path string) error {
	params := map[string]string{
		ParamSessionID: sessionID,
		"path":         path,
	}
	_, err := c.Call("project.set", params)
	return err
}

// CreateWorktree creates a session-scoped git worktree.
func (c *RPCClient) CreateWorktree(sessionID, projectID string) (*types.WorktreeResponse, error) {
	params := map[string]string{
		ParamSessionID: sessionID,
	}
	if projectID != "" {
		params["project_id"] = projectID
	}
	result, err := c.Call("project.worktree.create", params)
	if err != nil {
		return nil, err
	}

	var resp types.WorktreeResponse
	if err := json.Unmarshal(result, &resp); err != nil {
		return nil, fmt.Errorf("failed to parse worktree create response: %w", err)
	}

	return &resp, nil
}

// RemoveWorktree releases the session's worktree and reverts to the project path.
func (c *RPCClient) RemoveWorktree(sessionID string) error {
	params := map[string]string{
		ParamSessionID: sessionID,
	}
	_, err := c.Call("project.worktree.remove", params)
	return err
}

// SyncProject synchronizes a project (pulls latest for git projects).
func (c *RPCClient) SyncProject(id string) error {
	params := map[string]string{"id": id}
	_, err := c.Call("project.sync", params)
	return err
}

// ProjectStatus gets the runtime status of a project (branch, dirty, etc.).
func (c *RPCClient) ProjectStatus(id string) (*types.ProjectStatusResponse, error) {
	params := map[string]string{"id": id}
	result, err := c.Call("project.status", params)
	if err != nil {
		return nil, err
	}

	var resp types.ProjectStatusResponse
	if err := json.Unmarshal(result, &resp); err != nil {
		return nil, fmt.Errorf("failed to parse project status response: %w", err)
	}

	return &resp, nil
}

// DetectProject attempts to detect a project from a filesystem path.
func (c *RPCClient) DetectProject(path string) (*types.ProjectInfo, error) {
	params := map[string]string{"path": path}
	result, err := c.Call("project.detect", params)
	if err != nil {
		return nil, err
	}

	var resp types.ProjectInfo
	if err := json.Unmarshal(result, &resp); err != nil {
		return nil, fmt.Errorf("failed to parse project detect response: %w", err)
	}

	return &resp, nil
}

// ReadDirProjects calls project.readdir RPC and returns recent paths plus filesystem matches.
func (c *RPCClient) ReadDirProjects(prefix string) ([]string, []string, error) {
	params := map[string]string{"prefix": prefix}
	result, err := c.Call("project.readdir", params)
	if err != nil {
		return nil, nil, err
	}

	var resp struct {
		Recents []string `json:"recents"`
		Matches []string `json:"matches"`
	}
	if err := json.Unmarshal(result, &resp); err != nil {
		return nil, nil, fmt.Errorf("failed to parse project readdir response: %w", err)
	}

	return resp.Recents, resp.Matches, nil
}

// ============================================================================

// ============================================================================
// Thread Methods
// ============================================================================

// ListThreadsBySession lists all threads for a session.
func (c *RPCClient) ListThreadsBySession(sessionID string) (*types.Session, error) {
	params := map[string]string{ParamSessionID: sessionID}
	result, err := c.Call("session.get", params)
	if err != nil {
		return nil, err
	}

	var resp types.Session
	if err := json.Unmarshal(result, &resp); err != nil {
		return nil, fmt.Errorf("failed to parse session response: %w", err)
	}

	return &resp, nil
}

// SetActiveThread sets the active thread for a session.
func (c *RPCClient) SetActiveThread(sessionID, threadID string) error {
	params := map[string]string{
		ParamSessionID: sessionID,
		"thread_id":    threadID,
	}
	_, err := c.Call("session.thread.set_active", params)
	return err
}

// CreateThread creates a new thread for a session.
func (c *RPCClient) CreateThread(sessionID, topicLabel string) (*types.Thread, error) {
	params := map[string]string{
		ParamSessionID: sessionID,
		"topic_label":  topicLabel,
	}
	result, err := c.Call("session.thread.create", params)
	if err != nil {
		return nil, err
	}

	var resp types.Thread
	if err := json.Unmarshal(result, &resp); err != nil {
		return nil, fmt.Errorf("failed to parse thread response: %w", err)
	}

	return &resp, nil
}

// Search Methods
// ============================================================================

// SearchSemantic performs a cross-scope semantic search via the daemon's
// search.semantic RPC handler. Returns results ranked by relevance. If the
// daemon has no embedding provider, the response Mode will be "keyword"
// (keyword fallback) instead of "semantic".
func (c *RPCClient) SearchSemantic(query, scope string, limit int) (*tuimodels.SemanticSearchRPCResponse, error) {
	params := map[string]any{
		"query": query,
		"scope": scope,
		"limit": limit,
	}
	result, err := c.Call("search.semantic", params)
	if err != nil {
		return nil, err
	}

	var resp tuimodels.SemanticSearchRPCResponse
	if err := json.Unmarshal(result, &resp); err != nil {
		return nil, fmt.Errorf("failed to parse semantic search response: %w", err)
	}

	return &resp, nil
}

// ============================================================================
// Skill Methods
// ============================================================================

// ListSkills fetches the skill list from the daemon via the skills.list RPC
// method. Implements commands.SkillLister so the TUI slash-command handler can
// call it without a direct dependency on the daemon's skills.Registry.
func (c *RPCClient) ListSkills(ctx context.Context) ([]commands.SkillInfo, error) {
	result, err := c.Call("skills.list", nil)
	if err != nil {
		return nil, err
	}

	// Response shape from skills.list: {"skills": [...], "count": N}
	var resp struct {
		Skills []commands.SkillInfo `json:"skills"`
		Count  int                  `json:"count"`
	}
	if err := json.Unmarshal(result, &resp); err != nil {
		return nil, fmt.Errorf("failed to parse skills list response: %w", err)
	}

	return resp.Skills, nil
}

// SubmitChat fires the fire-and-forget "chat.submit" RPC (async-turn-
// migration leaf 04) and parses the immediate ack. It NEVER waits for
// agent work — the reply arrives later via the turn.terminal bus event
// (leaf 01). Empty parts are omitted so the wire shape matches the
// plain-text path. This is the async replacement for the deprecated
// blocking Chat/ChatWithParts (which stay for the leaf 07 removal sweep).
func (c *RPCClient) SubmitChat(ctx context.Context, message, sessionID string, parts []llm.ContentPart) (tuimodels.TurnSubmitAck, error) {
	if err := ctx.Err(); err != nil {
		return tuimodels.TurnSubmitAck{}, err
	}

	params := map[string]any{
		ParamMessage:   message,
		ParamSessionID: sessionID,
	}
	if len(parts) > 0 {
		params["parts"] = parts
	}

	result, err := c.Call("chat.submit", params)
	if err != nil {
		return tuimodels.TurnSubmitAck{}, err
	}

	var ack tuimodels.TurnSubmitAck
	if err := json.Unmarshal(result, &ack); err != nil { //nolint:mutexio // unmarshal of local result under callMu serialize-RPC lock
		return tuimodels.TurnSubmitAck{}, fmt.Errorf("failed to parse chat.submit ack: %w", err)
	}
	// An accepted=false ack means the daemon did NOT take the turn
	// (e.g. empty message) — surface the note as an error so the chat
	// view can render the honest failure instead of awaiting forever.
	if !ack.Accepted {
		note := ack.Note
		if note == "" {
			note = "submission rejected"
		}
		return ack, fmt.Errorf("%s", note)
	}
	return ack, nil
}
