// Package tui provides the terminal user interface for meept.
package tui

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/bhodgens/meept/internal/tui/types"
	"github.com/bhodgens/meept/pkg/models"
)

// RPCClient is a JSON-RPC client for communicating with the meept daemon.
type RPCClient struct {
	socketPath string
	conn       net.Conn
	reader     *bufio.Reader
	writer     io.Writer
	mu         sync.Mutex
	connected  bool
	timeout    time.Duration
	nextID     int64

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
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.connected {
		return nil
	}

	conn, err := net.DialTimeout("unix", c.socketPath, 5*time.Second)
	if err != nil {
		return fmt.Errorf("failed to connect to daemon: %w", err)
	}

	c.conn = conn
	c.reader = bufio.NewReader(conn)
	c.writer = conn
	c.connected = true
	return nil
}

// Close closes the connection.
func (c *RPCClient) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if !c.connected {
		return nil
	}

	c.connected = false
	if c.conn != nil {
		return c.conn.Close()
	}
	return nil
}

// IsConnected returns whether the client is connected.
func (c *RPCClient) IsConnected() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.connected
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
			c.mu.Lock()
			c.connected = false
			if c.conn != nil {
				c.conn.Close()
			}
			c.mu.Unlock()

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
func (c *RPCClient) isConnectionError(err error) bool {
	if err == nil {
		return false
	}
	errStr := err.Error()
	return strings.Contains(errStr, "failed to write") ||
		strings.Contains(errStr, "failed to read") ||
		strings.Contains(errStr, "connection reset") ||
		strings.Contains(errStr, "broken pipe") ||
		strings.Contains(errStr, "not connected")
}

// callOnce makes a single RPC call attempt.
func (c *RPCClient) callOnce(method string, params any) (json.RawMessage, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if !c.connected {
		return nil, fmt.Errorf("not connected to daemon")
	}

	// Build request
	c.nextID++
	req := models.JSONRPCRequest{
		JSONRPC: "2.0",
		ID:      c.nextID,
		Method:  method,
	}

	if params != nil {
		paramsData, err := json.Marshal(params)
		if err != nil {
			return nil, fmt.Errorf("failed to marshal params: %w", err)
		}
		req.Params = paramsData
	}

	// Marshal request
	reqData, err := json.Marshal(req)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal request: %w", err)
	}

	// Set deadline
	if err := c.conn.SetDeadline(time.Now().Add(c.timeout)); err != nil {
		return nil, fmt.Errorf("failed to set deadline: %w", err)
	}

	// Write length-prefixed frame
	_, err = fmt.Fprintf(c.writer, "%d\n", len(reqData))
	if err != nil {
		c.connected = false
		return nil, fmt.Errorf("failed to write request: %w", err)
	}

	_, err = c.writer.Write(reqData)
	if err != nil {
		c.connected = false
		return nil, fmt.Errorf("failed to write request body: %w", err)
	}

	// Read response
	lengthLine, err := c.reader.ReadString('\n')
	if err != nil {
		c.connected = false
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
	_, err = io.ReadFull(c.reader, respData)
	if err != nil {
		c.connected = false
		return nil, fmt.Errorf("failed to read response body: %w", err)
	}

	// Parse response
	var resp models.JSONRPCResponse
	if err := json.Unmarshal(respData, &resp); err != nil {
		return nil, fmt.Errorf("failed to parse response: %w", err)
	}

	if resp.Error != nil {
		return nil, fmt.Errorf("[%d] %s", resp.Error.Code, resp.Error.Message)
	}

	return resp.Result, nil
}

// SetTimeout sets the RPC call timeout.
func (c *RPCClient) SetTimeout(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.timeout = d
}

// Chat sends a chat message and returns the response.
func (c *RPCClient) Chat(message, conversationID string) (string, error) {
	params := map[string]string{
		"message":         message,
		"conversation_id": conversationID,
	}

	result, err := c.Call("chat", params)
	if err != nil {
		return "", err
	}

	var resp struct {
		Reply string `json:"reply"`
	}
	if err := json.Unmarshal(result, &resp); err != nil {
		return "", fmt.Errorf("failed to parse chat response: %w", err)
	}

	return resp.Reply, nil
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
		"query": query,
		"limit": limit,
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
func (c *RPCClient) CreateSession(name string) (*types.Session, error) {
	params := map[string]string{"name": name}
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

// ListSessions gets all sessions.
func (c *RPCClient) ListSessions() (*types.SessionListResponse, error) {
	result, err := c.Call("session.list", nil)
	if err != nil {
		return nil, err
	}

	var resp types.SessionListResponse
	if err := json.Unmarshal(result, &resp); err != nil {
		return nil, fmt.Errorf("failed to parse sessions response: %w", err)
	}

	return &resp, nil
}

// AttachSession attaches a client to a session.
func (c *RPCClient) AttachSession(sessionID, clientID string) error {
	params := map[string]string{
		"session_id": sessionID,
		"client_id":  clientID,
	}
	_, err := c.Call("session.attach", params)
	return err
}

// DetachSession detaches a client from a session.
func (c *RPCClient) DetachSession(sessionID, clientID string) error {
	params := map[string]string{
		"session_id": sessionID,
		"client_id":  clientID,
	}
	_, err := c.Call("session.detach", params)
	return err
}
