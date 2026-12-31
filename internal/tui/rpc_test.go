package tui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/tui/types"
)

func TestNewRPCClient(t *testing.T) {
	client := NewRPCClient("/tmp/test.sock")
	if client == nil {
		t.Fatal("NewRPCClient returned nil")
	}
	if client.socketPath != "/tmp/test.sock" {
		t.Errorf("expected socket path /tmp/test.sock, got %s", client.socketPath)
	}
	if client.timeout != 120*time.Second {
		t.Errorf("expected timeout 120s, got %v", client.timeout)
	}
	// Verify atomic bool starts as false
	if client.connected.Load() {
		t.Error("expected connected atomic to be false initially")
	}
}

func TestRPCClientConnectError(t *testing.T) {
	client := NewRPCClient("/nonexistent/socket.sock")
	err := client.Connect()
	if err == nil {
		t.Error("expected error connecting to nonexistent socket")
	}
}

func TestRPCClientIsConnected(t *testing.T) {
	client := NewRPCClient("/tmp/test.sock")
	if client.IsConnected() {
		t.Error("expected IsConnected to return false before connect")
	}
}

func TestRPCClientIsConnectedLockFree(t *testing.T) {
	// Verify IsConnected doesn't block even when locks are held
	// Use the shared short-path helper: t.TempDir() with a long test name
	// can exceed macOS's 104-byte sun_path limit.
	sockPath := newMockSocketPath(t)
	listener, err := net.Listen("unix", sockPath)
	if err != nil {
		t.Fatalf("failed to create listener: %v", err)
	}
	defer listener.Close()

	// Start a simple accept loop
	go func() {
		conn, err := listener.Accept()
		if err == nil {
			conn.Close()
		}
	}()

	client := NewRPCClient(sockPath)
	if err := client.Connect(); err != nil {
		t.Fatalf("failed to connect: %v", err)
	}
	defer client.Close()

	// Hold the connMu lock (simulating connect/disconnect operation)
	client.connMu.Lock()

	// IsConnected should still work (lock-free)
	done := make(chan bool, 1)
	go func() {
		_ = client.IsConnected() // Should not block
		done <- true
	}()

	select {
	case <-done:
		// Good - didn't block
	case <-time.After(100 * time.Millisecond):
		t.Error("IsConnected blocked when connMu was held")
	}

	client.connMu.Unlock()
}

func TestRPCClientCallNotConnected(t *testing.T) {
	client := NewRPCClient("/tmp/test.sock")
	_, err := client.Call("test", nil)
	if err == nil {
		t.Error("expected error calling without connection")
	}
}

func TestRPCClientSetTimeout(t *testing.T) {
	client := NewRPCClient("/tmp/test.sock")
	client.SetTimeout(5 * time.Second)
	if client.timeout != 5*time.Second {
		t.Errorf("expected timeout 5s, got %v", client.timeout)
	}
}

// mockServer creates a mock JSON-RPC server for testing.
type mockServer struct {
	listener net.Listener
	sockPath string
	handler  func(method string, params json.RawMessage) (any, error)
}

// newMockSocketPath returns a short, unique unix socket path that is independent
// of the test name. macOS caps sun_path at 104 bytes; t.TempDir() embeds the full
// test name, so a long test name can push the joined path past that limit and
// make net.Listen("unix", ...) fail with EINVAL. Uniqueness comes from
// os.MkdirTemp's random suffix, never from the test name or a predictable clock.
func newMockSocketPath(t *testing.T) string {
	t.Helper()

	baseDir := "/tmp"
	if _, err := os.Stat(baseDir); err != nil {
		baseDir = os.TempDir()
	}

	dir, err := os.MkdirTemp(baseDir, "meept-tui-")
	if err != nil {
		t.Fatalf("failed to create temp dir for mock socket: %v", err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(dir); err != nil {
			t.Logf("cleanup: failed to remove temp dir %s: %v", dir, err)
		}
	})

	return filepath.Join(dir, "s.sock")
}

func newMockServer(t *testing.T) *mockServer {
	t.Helper()

	sockPath := newMockSocketPath(t)

	listener, err := net.Listen("unix", sockPath)
	if err != nil {
		t.Fatalf("failed to create mock server: %v", err)
	}

	server := &mockServer{
		listener: listener,
		sockPath: sockPath,
		handler: func(method string, params json.RawMessage) (any, error) {
			return map[string]string{"status": "ok"}, nil
		},
	}

	go server.serve()
	return server
}

func (s *mockServer) serve() {
	for {
		conn, err := s.listener.Accept()
		if err != nil {
			return
		}
		go s.handleConn(conn)
	}
}

func (s *mockServer) handleConn(conn net.Conn) {
	defer conn.Close()

	reader := NewFrameReader(conn)
	writer := NewFrameWriter(conn)

	for {
		req, err := reader.ReadRequest()
		if err != nil {
			return
		}

		result, handlerErr := s.handler(req.Method, req.Params)

		var resp Response
		if handlerErr != nil {
			resp = Response{
				JSONRPC: "2.0",
				ID:      req.ID,
				Error: &RPCError{
					Code:    -32603,
					Message: handlerErr.Error(),
				},
			}
		} else {
			resultData, _ := json.Marshal(result)
			resp = Response{
				JSONRPC: "2.0",
				ID:      req.ID,
				Result:  resultData,
			}
		}

		respData, _ := json.Marshal(resp)
		_ = writer.WriteFrame(respData)
	}
}

func (s *mockServer) Close() {
	s.listener.Close()
	os.Remove(s.sockPath)
}

// Helper types for mock server
type Request struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      any             `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type Response struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      any             `json:"id"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *RPCError       `json:"error,omitempty"`
}

type RPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// FrameReader/Writer helpers for testing
type FrameReader struct {
	conn net.Conn
}

func NewFrameReader(conn net.Conn) *FrameReader {
	return &FrameReader{conn: conn}
}

func (r *FrameReader) ReadRequest() (*Request, error) {
	// Read length line
	var lengthStr strings.Builder
	buf := make([]byte, 1)
	for {
		_, err := r.conn.Read(buf)
		if err != nil {
			return nil, err
		}
		if buf[0] == '\n' {
			break
		}
		lengthStr.WriteString(string(buf))
	}

	var length int
	_, _ = fmt.Sscanf(lengthStr.String(), "%d", &length)

	// Read payload
	payload := make([]byte, length)
	_, err := r.conn.Read(payload)
	if err != nil {
		return nil, err
	}

	var req Request
	if err := json.Unmarshal(payload, &req); err != nil {
		return nil, err
	}
	return &req, nil
}

type FrameWriter struct {
	conn net.Conn
}

func NewFrameWriter(conn net.Conn) *FrameWriter {
	return &FrameWriter{conn: conn}
}

func (w *FrameWriter) WriteFrame(payload []byte) error {
	header := fmt.Sprintf("%d\n", len(payload))
	if _, err := w.conn.Write([]byte(header)); err != nil {
		return err
	}
	_, err := w.conn.Write(payload)
	return err
}

// TestNewMockServer_WorksWithLongTestNameUnderMacOSSunPathLimit pin: the
// deliberately long name would push t.TempDir()-based socket paths past macOS's
// 104-byte sun_path limit, so the old helper failed here at net.Listen with EINVAL.
func TestNewMockServer_WorksWithLongTestNameUnderMacOSSunPathLimit(t *testing.T) {
	// Uniqueness: two calls must return different paths (MkdirTemp random suffix).
	pathA := newMockSocketPath(t)
	pathB := newMockSocketPath(t)
	if pathA == pathB {
		t.Fatalf("newMockSocketPath returned the same path twice: %s", pathA)
	}

	server := newMockServer(t)
	defer server.Close()

	// macOS sun_path limit is 104 bytes; the helper must stay well under it.
	if len(server.sockPath) >= 104 {
		t.Fatalf("mock socket path is %d bytes, want < 104: %s", len(server.sockPath), server.sockPath)
	}

	client := NewRPCClient(server.sockPath)
	if err := client.Connect(); err != nil {
		t.Fatalf("failed to connect to mock server: %v", err)
	}
	defer client.Close()

	if !client.IsConnected() {
		t.Error("expected client to be connected")
	}
}

func TestRPCClientWithMockServer(t *testing.T) {
	server := newMockServer(t)
	defer server.Close()

	client := NewRPCClient(server.sockPath)
	if err := client.Connect(); err != nil {
		t.Fatalf("failed to connect: %v", err)
	}
	defer client.Close()

	if !client.IsConnected() {
		t.Error("expected IsConnected to return true after connect")
	}

	result, err := client.Call("test", nil)
	if err != nil {
		t.Fatalf("failed to call: %v", err)
	}

	var resp map[string]string
	if err := json.Unmarshal(result, &resp); err != nil {
		t.Fatalf("failed to unmarshal result: %v", err)
	}

	if resp["status"] != "ok" {
		t.Errorf("expected status 'ok', got '%s'", resp["status"])
	}
}

// E-16: a JSON-RPC error envelope surfaces the daemon message alone — the
// numeric code is logged, never leaked into user-facing copy (the GUI/HTTP
// surfaces show the plain message).
func TestRPCClientErrorStripsJSONRPCCode(t *testing.T) {
	server := newMockServer(t)
	server.handler = func(method string, params json.RawMessage) (any, error) {
		return nil, errors.New("message 9 not found in session s1")
	}
	defer server.Close()

	client := NewRPCClient(server.sockPath)
	if err := client.Connect(); err != nil {
		t.Fatalf("failed to connect: %v", err)
	}
	defer client.Close()

	_, err := client.Call("session.fork", nil)
	if err == nil {
		t.Fatal("Call with an error envelope = nil error")
	}
	if got, want := err.Error(), "message 9 not found in session s1"; got != want {
		t.Errorf("Call error = %q, want %q (no [-32603] prefix)", got, want)
	}
}

func TestRPCClientChat(t *testing.T) {
	server := newMockServer(t)
	server.handler = func(method string, params json.RawMessage) (any, error) {
		if method != "chat" {
			return nil, fmt.Errorf("unexpected method: %s", method)
		}
		return map[string]string{"reply": "Hello!"}, nil
	}
	defer server.Close()

	client := NewRPCClient(server.sockPath)
	if err := client.Connect(); err != nil {
		t.Fatalf("failed to connect: %v", err)
	}
	defer client.Close()

	reply, err := client.Chat(context.Background(), "Hello", "test-conv")
	if err != nil {
		t.Fatalf("failed to chat: %v", err)
	}

	if reply != "Hello!" {
		t.Errorf("expected reply 'Hello!', got '%s'", reply)
	}
}

func TestRPCClientStatus(t *testing.T) {
	server := newMockServer(t)
	server.handler = func(method string, params json.RawMessage) (any, error) {
		if method != "status" {
			return nil, fmt.Errorf("unexpected method: %s", method)
		}
		return map[string]any{
			"status":         "running",
			"uptime_seconds": 3600.0,
		}, nil
	}
	defer server.Close()

	client := NewRPCClient(server.sockPath)
	if err := client.Connect(); err != nil {
		t.Fatalf("failed to connect: %v", err)
	}
	defer client.Close()

	status, err := client.Status()
	if err != nil {
		t.Fatalf("failed to get status: %v", err)
	}

	if status.Status != "running" {
		t.Errorf("expected status 'running', got '%s'", status.Status)
	}
	if status.UptimeSeconds != 3600.0 {
		t.Errorf("expected uptime 3600, got %f", status.UptimeSeconds)
	}
}

func TestMemoryQueryResponseGetItems(t *testing.T) {
	// Test Results field
	resp := &types.MemoryQueryResponse{
		Results: []types.MemoryItem{{ID: "1"}},
	}
	items := resp.GetItems()
	if len(items) != 1 || items[0].ID != "1" {
		t.Error("GetItems should return Results when populated")
	}

	// Test Items field
	resp = &types.MemoryQueryResponse{
		Items: []types.MemoryItem{{ID: "2"}},
	}
	items = resp.GetItems()
	if len(items) != 1 || items[0].ID != "2" {
		t.Error("GetItems should return Items when Results empty")
	}

	// Test Memories field
	resp = &types.MemoryQueryResponse{
		Memories: []types.MemoryItem{{ID: "3"}},
	}
	items = resp.GetItems()
	if len(items) != 1 || items[0].ID != "3" {
		t.Error("GetItems should return Memories when other fields empty")
	}
}

func TestMemoryItemGetType(t *testing.T) {
	// Test MemoryType field
	item := types.MemoryItem{MemoryType: "episodic"}
	if item.GetType() != "episodic" {
		t.Errorf("expected 'episodic', got '%s'", item.GetType())
	}

	// Test Type field fallback
	item = types.MemoryItem{Type: "task"}
	if item.GetType() != "task" {
		t.Errorf("expected 'task', got '%s'", item.GetType())
	}
}

// TestRPCClientIsConnectionError verifies that isConnectionError correctly
// detects network-level failures using structured error detection.
// Regression: wrapped io.EOF (from daemon crash) must still be detected.
func TestRPCClientIsConnectionError(t *testing.T) {
	client := NewRPCClient("/tmp/test.sock")

	tests := []struct {
		name string
		err  error
		want bool
	}{
		{"nil", nil, false},
		{"EOF", io.EOF, true},
		{"wrapped EOF", fmt.Errorf("read: %w", io.EOF), true},
		{"ECONNREFUSED", syscall.ECONNREFUSED, true},
		{"ECONNRESET", syscall.ECONNRESET, true},
		{"EPIPE", syscall.EPIPE, true},
		{"wrapped ECONNREFUSED", fmt.Errorf("dial: %w", syscall.ECONNREFUSED), true},
		{"net.ErrClosed", net.ErrClosed, true},
		{"not connected", errors.New(ErrNotConnected), true},
		{"plain error", errors.New("something else"), false},
		{"plain 'connection refused' string (not wrapped)", errors.New("connection refused text"), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := client.isConnectionError(tt.err); got != tt.want {
				t.Errorf("isConnectionError(%v) = %v, want %v", tt.err, got, tt.want)
			}
		})
	}
}

// TestMimeTypeForExt sanity-checks the extension-to-MIME mapping used by
// UploadFile when forwarding to the daemon's UploadService.
func TestMimeTypeForExt(t *testing.T) {
	cases := map[string]string{
		".png":  "image/png",
		".PNG":  "image/png",
		".jpg":  "image/jpeg",
		".jpeg": "image/jpeg",
		".gif":  "image/gif",
		".webp": "image/webp",
		// Unknown / missing extensions fall through to a safe image default.
		".txt": "image/png",
		"":     "image/png",
	}
	for ext, want := range cases {
		if got := mimeTypeForExt(ext); got != want {
			t.Errorf("mimeTypeForExt(%q) = %q; want %q", ext, got, want)
		}
	}
}
