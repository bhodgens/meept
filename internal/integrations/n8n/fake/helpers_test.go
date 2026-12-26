package fake

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// rpcClient is a raw JSON-RPC-over-HTTP client for driving the fake in
// its own conformance tests, independent of package n8n (which must not
// be a compile dependency of this package).
type rpcClient struct {
	t    *testing.T
	http *http.Client
	url  string
	next int
}

func newClient(t *testing.T, s *Server) *rpcClient {
	t.Helper()
	c := &rpcClient{t: t, http: &http.Client{Timeout: 5 * time.Second}, url: s.URL() + MCPPath}
	c.initialize()
	return c
}

func (c *rpcClient) initialize() {
	c.t.Helper()
	res, rpcErr := c.raw("initialize", map[string]any{
		"protocolVersion": ProtocolVersion,
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]any{"name": "fake-conformance", "version": "0"},
	})
	if rpcErr != nil || res == nil {
		c.t.Fatalf("initialize returned RPC error %+v", rpcErr)
	}
	if got := res["protocolVersion"]; got != ProtocolVersion {
		c.t.Fatalf("initialize protocolVersion = %v, want %v", got, ProtocolVersion)
	}
	// notifications/initialized: notification => 202, no response body.
	code := c.postRaw(`{"jsonrpc":"2.0","method":"notifications/initialized"}`)
	if code != http.StatusAccepted {
		c.t.Fatalf("notifications/initialized status = %d, want 202", code)
	}
}

// postRaw sends a pre-encoded request body and returns the HTTP status.
func (c *rpcClient) postRaw(body string) int {
	c.t.Helper()
	resp, err := c.http.Post(c.url, "application/json", bytes.NewReader([]byte(body)))
	if err != nil {
		c.t.Fatalf("post: %v", err)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	return resp.StatusCode
}

// call performs tools/call and returns (resultEnvelope, rpcError).
// resultEnvelope is the raw MCP result object; rpcErr non-nil means a
// JSON-RPC protocol-level error.
func (c *rpcClient) call(tool string, args map[string]any) (map[string]any, *rpcError) {
	c.t.Helper()
	return c.raw("tools/call", map[string]any{"name": tool, "arguments": args})
}

func (c *rpcClient) raw(method string, params map[string]any) (map[string]any, *rpcError) {
	c.t.Helper()
	c.next++
	body, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0", "id": c.next, "method": method, "params": params,
	})
	if err != nil {
		c.t.Fatalf("marshal %s: %v", method, err)
	}
	req, err := http.NewRequest(http.MethodPost, c.url, bytes.NewReader(body))
	if err != nil {
		c.t.Fatalf("new request: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("MCP-Protocol-Version", ProtocolVersion)
	resp, err := c.http.Do(req)
	if err != nil {
		c.t.Fatalf("%s transport error: %v", method, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		c.t.Fatalf("%s read body: %v", method, err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, &rpcError{Code: resp.StatusCode, Message: "HTTP " + resp.Status + ": " + truncate(string(raw), 200)}
	}
	var out struct {
		Result map[string]any `json:"result"`
		Error  *rpcError      `json:"error"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		c.t.Fatalf("%s decode response %q: %v", method, truncate(string(raw), 200), err)
	}
	return out.Result, out.Error
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}

// payload decodes content[0].text JSON of a successful tool result.
func (c *rpcClient) payload(tool string, args map[string]any) map[string]any {
	c.t.Helper()
	res, rpcErr := c.call(tool, args)
	if rpcErr != nil {
		c.t.Fatalf("%s: rpc error %+v", tool, rpcErr)
	}
	if isError, _ := res["isError"].(bool); isError {
		c.t.Fatalf("%s: unexpected tool error: %s", tool, ToolText(res))
	}
	var out map[string]any
	if err := json.Unmarshal([]byte(ToolText(res)), &out); err != nil {
		c.t.Fatalf("%s: content[0].text not JSON: %v", tool, err)
	}
	// Envelope must carry structuredContent too (C2 fallback path).
	if res["structuredContent"] == nil {
		c.t.Errorf("%s: result missing structuredContent", tool)
	}
	return out
}

// toolError decodes content[0].text JSON of a FAILED tool result,
// asserting isError=true.
func (c *rpcClient) toolError(tool string, args map[string]any) map[string]any {
	c.t.Helper()
	res, rpcErr := c.call(tool, args)
	if rpcErr != nil {
		c.t.Fatalf("%s: rpc error %+v (wanted tool-level error)", tool, rpcErr)
	}
	if isError, _ := res["isError"].(bool); !isError {
		c.t.Fatalf("%s: expected isError result, got success: %v", tool, res)
	}
	if sc, ok := res["structuredContent"]; ok && sc != nil {
		c.t.Errorf("%s: error result should not carry structuredContent (n8n >= 3.6 style)", tool)
	}
	var out map[string]any
	if err := json.Unmarshal([]byte(ToolText(res)), &out); err != nil {
		c.t.Fatalf("%s: error text not JSON: %v", tool, err)
	}
	return out
}

// pollUntil evaluates cond every 5ms until it passes or the deadline hits.
// Never time.Sleep-as-synchronization (leaf review checklist).
func pollUntil(t *testing.T, d time.Duration, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("condition not met within %v", d)
}

// getJSON GETs url and returns the HTTP status code.
func getJSON(t *testing.T, url string) int {
	t.Helper()
	resp, err := http.Get(url)
	if err != nil {
		t.Fatalf("GET %s: %v", url, err)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	return resp.StatusCode
}

func getString(t *testing.T, url string) string {
	t.Helper()
	resp, err := http.Get(url)
	if err != nil {
		t.Fatalf("GET %s: %v", url, err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return string(b)
}

// specRefLine7 reads line 7 of the pinned spec reference (protected-mode
// message source of truth) relative to the module root.
func specRefLine7(t *testing.T) (string, error) {
	data, err := os.ReadFile(filepath.Join(moduleRoot(t), "docs/plans/n8n-spec-refs/mcp-tools-reference.md"))
	if err != nil {
		return "", err
	}
	lines := strings.Split(string(data), "\n")
	if len(lines) < 7 {
		return "", fmt.Errorf("spec ref has %d lines", len(lines))
	}
	return lines[6], nil
}

func moduleRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		return "."
	}
	for i := 0; i < 10; i++ {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return "."
}

const sampleSDKCode = `import { workflow, trigger, node } from "@n8n/workflow-sdk";

export default workflow("Daily Report", {
  plan: "manual",
})
  .add(trigger("schedule", "Schedule Trigger"))
  .add(node("httpRequest", "Fetch Data").credentials("httpHeaderAuth", "ReportHeader"))
  .add(node("set", "Shape Output"))
  .to("Shape Output");`
