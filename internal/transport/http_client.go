package transport

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/bhodgens/meept/internal/tui/types"
)

// HTTPClientOption configures an HTTP transport client.
type HTTPClientOption func(*httpClient)

// WithInsecureSkipVerify disables TLS certificate verification.
func WithInsecureSkipVerify(skip bool) HTTPClientOption {
	return func(c *httpClient) {
		if transport, ok := c.client.Transport.(*http.Transport); ok {
			if transport.TLSClientConfig != nil {
				transport.TLSClientConfig.InsecureSkipVerify = skip
			}
		}
	}
}

// WithPinnedFingerprint pins a TLS certificate fingerprint.
func WithPinnedFingerprint(certFP, spkiFP string) HTTPClientOption {
	return func(c *httpClient) {
		c.certFingerprint = certFP
		c.spkiFingerprint = spkiFP
	}
}

// WithAPIKey sets the API key for authentication.
func WithAPIKey(key string) HTTPClientOption {
	return func(c *httpClient) {
		c.apiKey = key
	}
}

// httpClient implements transport.Client over HTTP REST.
// All RPC-style methods are proxied through the /api/v1/bus/call endpoint,
// which mirrors the JSON-RPC interface over HTTP.
// DefaultTLSMinVersion is the minimum TLS version used by the live HTTP
// client dial path (NewHTTPClient → http.Transport.TLSClientConfig) when
// no explicit version is configured. It carries the issue #230 posture:
// the floor is TLS 1.3. An explicit WithTLSMinVersion(tls.VersionTLS12)
// at a call site still overrides this constant, so a peer that cannot do
// TLS 1.3 can be opted back per-dial without weakening the global floor.
const DefaultTLSMinVersion = tls.VersionTLS13

type httpClient struct {
	baseURL         string
	client          *http.Client
	apiKey          string
	certFingerprint string
	spkiFingerprint string
	tlsMinVersion   uint16
}

// WithTLSMinVersion sets the minimum TLS version for the client's TLS config.
// If version is 0 the default (DefaultTLSMinVersion) is used.
func WithTLSMinVersion(version uint16) HTTPClientOption {
	return func(c *httpClient) {
		if version != 0 {
			c.tlsMinVersion = version
		}
	}
}

// NewHTTPClient creates an HTTP-backed transport client.
func NewHTTPClient(baseURL string, timeout time.Duration, opts ...HTTPClientOption) Client {
	if timeout == 0 {
		timeout = 120 * time.Second
	}
	c := &httpClient{
		baseURL: baseURL,
		client:  &http.Client{Timeout: timeout, Transport: &http.Transport{TLSClientConfig: &tls.Config{}}},
	}
	for _, opt := range opts {
		opt(c)
	}
	// Default to a sane minimum TLS version if no option was provided.
	if c.tlsMinVersion == 0 {
		c.tlsMinVersion = DefaultTLSMinVersion
	}
	if transport, ok := c.client.Transport.(*http.Transport); ok && transport.TLSClientConfig != nil {
		transport.TLSClientConfig.MinVersion = c.tlsMinVersion
	}
	// If a fingerprint pin was configured, install the verification callback
	// and force chain validation on. This overrides any InsecureSkipVerify
	// that may have been set earlier by another option.
	if c.certFingerprint != "" || c.spkiFingerprint != "" {
		c.applyPinning()
	}
	return c
}

// applyPinning wires the VerifyPeerCertificate callback into the underlying
// *http.Transport's TLSClientConfig. It is invoked once from NewHTTPClient
// when a fingerprint pin is configured.
//
// Security pairing (gosec G402/G123): InsecureSkipVerify is forced to FALSE
// here, so standard chain+hostname validation stays on and the pin is an
// ADDITIONAL check, not a replacement. ClientSessionCache is left nil, which
// disables TLS session resumption (session tickets require a cache); that
// guarantees VerifyPeerCertificate runs on every handshake, so a resumed
// session can never bypass the pin check (gosec G123 root-cause fix).
func (c *httpClient) applyPinning() {
	transport, ok := c.client.Transport.(*http.Transport)
	if !ok || transport.TLSClientConfig == nil {
		return
	}
	tlsCfg := transport.TLSClientConfig
	tlsCfg.InsecureSkipVerify = false
	tlsCfg.MinVersion = c.tlsMinVersion
	tlsCfg.VerifyPeerCertificate = c.verifyPinnedCert
	// G123: disable TLS session resumption so a resumed session cannot
	// bypass the VerifyPeerCertificate pin check — every full handshake
	// re-runs the callback. SessionTicketsDisabled + a nil ClientSessionCache
	// covers both server tickets and client-side caches.
	tlsCfg.SessionTicketsDisabled = true
	tlsCfg.ClientSessionCache = nil
}

// buildTLSConfig constructs the tls.Config that would be used by this client.
// Exposed primarily for tests so the pinning callback can be exercised in
// isolation.
//
// G402: InsecureSkipVerify=true is the deliberate default for loopback /
// self-signed deployments (see client.go InsecureSkipVerify); when a
// fingerprint pin is configured it is forced off and verifyPinnedCert takes
// over.
//
// G123: TLS session resumption is disabled (SessionTicketsDisabled +
// nil ClientSessionCache) so a resumed session can never bypass the
// verifyPinnedCert callback — every handshake runs the pin check.
func (c *httpClient) buildTLSConfig() *tls.Config {
	cfg := &tls.Config{
		InsecureSkipVerify:     true, //nolint:gosec // G402: intentional for loopback/self-signed; overridden when a pin is configured
		MinVersion:             c.tlsMinVersion,
		SessionTicketsDisabled: true,
		ClientSessionCache:     nil,
	}
	if c.certFingerprint != "" || c.spkiFingerprint != "" {
		// When a pin is configured, chain validation stays ON
		// (InsecureSkipVerify=false) and the pin is an additional check.
		cfg.InsecureSkipVerify = false
		// Resumption must stay disabled so the pin verifier runs on every
		// handshake (see applyPinning).
		cfg.ClientSessionCache = nil
		//nolint:gosec // G123 false positive: ClientSessionCache is explicitly nil one line above, so resumption is disabled and the pin verifier runs on every handshake
		cfg.VerifyPeerCertificate = c.verifyPinnedCert
	}
	return cfg
}

// verifyPinnedCert enforces certificate / SPKI fingerprint pinning. It is
// invoked by crypto/tls after the normal verification chain when
// InsecureSkipVerify=false. When a pin is configured we force
// InsecureSkipVerify=false so both the chain and the pin are validated.
func (c *httpClient) verifyPinnedCert(rawCerts [][]byte, _ [][]*x509.Certificate) error {
	if len(rawCerts) == 0 {
		return errors.New("pinning: no peer certificates")
	}
	cert := rawCerts[0]
	certSum := sha256.Sum256(cert)
	certHex := hex.EncodeToString(certSum[:])
	if c.certFingerprint != "" && !strings.EqualFold(certHex, c.certFingerprint) {
		return fmt.Errorf("pinning: cert fingerprint mismatch (got %s)", certHex)
	}
	if c.spkiFingerprint != "" {
		parsed, err := x509.ParseCertificate(cert)
		if err != nil {
			return fmt.Errorf("pinning: parse peer cert: %w", err)
		}
		spki, err := x509.MarshalPKIXPublicKey(parsed.PublicKey)
		if err != nil {
			return fmt.Errorf("pinning: marshal SPKI: %w", err)
		}
		spkiSum := sha256.Sum256(spki)
		spkiHex := hex.EncodeToString(spkiSum[:])
		if !strings.EqualFold(spkiHex, c.spkiFingerprint) {
			return fmt.Errorf("pinning: SPKI fingerprint mismatch (got %s)", spkiHex)
		}
	}
	return nil
}

// IsLoopbackBaseURL reports whether the host portion of baseURL resolves to
// loopback. Used by DefaultConfig in client.go to decide whether to set
// InsecureSkipVerify=true when no pin is configured.
func IsLoopbackBaseURL(baseURL string) bool {
	host := baseURL
	if u, err := url.Parse(baseURL); err == nil && u.Host != "" {
		host = u.Hostname()
	}
	if host == "" {
		return false
	}
	if ip := net.ParseIP(host); ip != nil {
		return ip.IsLoopback()
	}
	ips, err := net.LookupIP(host)
	if err != nil {
		return false
	}
	for _, ip := range ips {
		if ip.IsLoopback() {
			return true
		}
	}
	return false
}

func (c *httpClient) Connect() error {
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, c.baseURL+"/api/v1/health", http.NoBody)
	if err != nil {
		return fmt.Errorf("build health request: %w", err)
	}
	if c.apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.apiKey)
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return fmt.Errorf("daemon not reachable: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("daemon returned %d", resp.StatusCode)
	}
	return nil
}

func (c *httpClient) Close() error { return nil }

func (c *httpClient) IsConnected() bool {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/api/v1/health", http.NoBody)
	if err != nil {
		return false
	}
	if c.apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.apiKey)
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}

func (c *httpClient) SetTimeout(d time.Duration) {
	c.client.Timeout = d
}

// callAPI sends a JSON POST to the daemon bus proxy endpoint.
func (c *httpClient) callAPI(ctx context.Context, method string, params any) (json.RawMessage, error) {
	payload := map[string]any{
		"method": method,
		"params": params,
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		c.baseURL+"/api/v1/bus/call", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if c.apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.apiKey)
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d: %s", resp.StatusCode, string(data))
	}
	var result struct {
		Result json.RawMessage `json:"result"`
		Error  *struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(data, &result); err != nil {
		return nil, fmt.Errorf("malformed bus response: %w (body: %.200s)", err, string(data))
	}
	if result.Error != nil {
		return nil, fmt.Errorf("[%d] %s", result.Error.Code, result.Error.Message)
	}
	return result.Result, nil
}

// Call makes a generic API call via the bus proxy.
func (c *httpClient) Call(method string, params any) (json.RawMessage, error) {
	return c.callAPI(context.Background(), method, params)
}

// Chat sends a chat message via HTTP and returns the response.
func (c *httpClient) Chat(ctx context.Context, message, conversationID string) (string, error) {
	params := map[string]string{
		"message":         message,
		"conversation_id": conversationID,
	}
	body, err := json.Marshal(params)
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		c.baseURL+"/api/v1/chat", bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	if c.apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.apiKey)
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", err
	}
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("HTTP %d: %s", resp.StatusCode, string(data))
	}
	var result struct {
		Reply string `json:"reply"`
	}
	if err := json.Unmarshal(data, &result); err != nil {
		return "", err
	}
	return result.Reply, nil
}

// Status gets daemon status via the bus proxy.
func (c *httpClient) Status() (*types.DaemonStatusResponse, error) {
	result, err := c.callAPI(context.Background(), "status", nil)
	if err != nil {
		return nil, err
	}
	var resp types.DaemonStatusResponse
	if err := json.Unmarshal(result, &resp); err != nil {
		return nil, err
	}
	return &resp, nil
}

// ListJobs lists scheduled jobs.
func (c *httpClient) ListJobs() (*types.JobListResponse, error) {
	result, err := c.callAPI(context.Background(), "scheduler.list_jobs", nil)
	if err != nil {
		return nil, err
	}
	var resp types.JobListResponse
	if err := json.Unmarshal(result, &resp); err != nil {
		return nil, err
	}
	return &resp, nil
}

// QueryMemory queries the memory store.
func (c *httpClient) QueryMemory(query string, limit int) (*types.MemoryQueryResponse, error) {
	result, err := c.callAPI(context.Background(), "memory.query", map[string]any{"query": query, "limit": limit})
	if err != nil {
		return nil, err
	}
	var resp types.MemoryQueryResponse
	if err := json.Unmarshal(result, &resp); err != nil {
		return nil, err
	}
	return &resp, nil
}

// GetRecentMemories retrieves recent memories.
func (c *httpClient) GetRecentMemories(limit int) (*types.MemoryQueryResponse, error) {
	result, err := c.callAPI(context.Background(), "memory.recent", map[string]any{"limit": limit})
	if err != nil {
		return nil, err
	}
	var resp types.MemoryQueryResponse
	if err := json.Unmarshal(result, &resp); err != nil {
		return nil, err
	}
	return &resp, nil
}

// ListWorkers lists active workers.
func (c *httpClient) ListWorkers() (*types.WorkerListResponse, error) {
	result, err := c.callAPI(context.Background(), "agent.workers.list", nil)
	if err != nil {
		return nil, err
	}
	var resp types.WorkerListResponse
	if err := json.Unmarshal(result, &resp); err != nil {
		return nil, err
	}
	return &resp, nil
}

// GetQueueStats returns queue statistics.
func (c *httpClient) GetQueueStats() (*types.QueueStatsResponse, error) {
	result, err := c.callAPI(context.Background(), "queue.stats", nil)
	if err != nil {
		return nil, err
	}
	var resp types.QueueStatsResponse
	if err := json.Unmarshal(result, &resp); err != nil {
		return nil, err
	}
	return &resp, nil
}

// ListQueueJobs lists queue jobs.
func (c *httpClient) ListQueueJobs(state string, limit int) (*types.QueueJobListResponse, error) {
	result, err := c.callAPI(context.Background(), "queue.list", map[string]any{"state": state, "limit": limit})
	if err != nil {
		return nil, err
	}
	var resp types.QueueJobListResponse
	if err := json.Unmarshal(result, &resp); err != nil {
		return nil, err
	}
	return &resp, nil
}

// ListTasks lists tasks.
func (c *httpClient) ListTasks(state string, limit int) (*types.TaskListResponse, error) {
	result, err := c.callAPI(context.Background(), "task.list", map[string]any{"state": state, "limit": limit})
	if err != nil {
		return nil, err
	}
	var resp types.TaskListResponse
	if err := json.Unmarshal(result, &resp); err != nil {
		return nil, err
	}
	return &resp, nil
}

// CreateTask creates a new task.
func (c *httpClient) CreateTask(name, description string) (*types.Task, error) {
	result, err := c.callAPI(context.Background(), "task.create", map[string]string{"name": name, "description": description})
	if err != nil {
		return nil, err
	}
	var resp types.Task
	if err := json.Unmarshal(result, &resp); err != nil {
		return nil, err
	}
	return &resp, nil
}

// GetTask retrieves a task by ID.
func (c *httpClient) GetTask(taskID string) (*types.Task, error) {
	result, err := c.callAPI(context.Background(), "task.get", map[string]string{"id": taskID})
	if err != nil {
		return nil, err
	}
	var resp types.Task
	if err := json.Unmarshal(result, &resp); err != nil {
		return nil, err
	}
	return &resp, nil
}

// CacheStats returns cache statistics.
func (c *httpClient) CacheStats() (*types.CacheStatsResponse, error) {
	result, err := c.callAPI(context.Background(), "cache.stats", nil)
	if err != nil {
		return nil, err
	}
	var resp types.CacheStatsResponse
	if err := json.Unmarshal(result, &resp); err != nil {
		return nil, err
	}
	return &resp, nil
}

// CacheClear clears the token cache.
func (c *httpClient) CacheClear() error {
	_, err := c.callAPI(context.Background(), "cache.clear", nil)
	return err
}

// CacheInvalidate invalidates cache entries for a file.
func (c *httpClient) CacheInvalidate(filePath string) error {
	_, err := c.callAPI(context.Background(), "cache.invalidate", map[string]string{"file_path": filePath})
	return err
}

// CacheInspect inspects cache entries matching a prompt hash.
func (c *httpClient) CacheInspect(promptHash string) (*types.CacheInspectResponse, error) {
	result, err := c.callAPI(context.Background(), "cache.inspect", map[string]string{"prompt_hash": promptHash})
	if err != nil {
		return nil, err
	}
	var resp types.CacheInspectResponse
	if err := json.Unmarshal(result, &resp); err != nil {
		return nil, err
	}
	return &resp, nil
}

// Session methods

// ListSessions lists all sessions.
func (c *httpClient) ListSessions() (*types.SessionListResponse, error) {
	result, err := c.callAPI(context.Background(), "session.list", nil)
	if err != nil {
		return nil, err
	}
	var resp types.SessionListResponse
	if err := json.Unmarshal(result, &resp); err != nil {
		return nil, err
	}
	return &resp, nil
}

// CreateSession creates a new session.
func (c *httpClient) CreateSession(name string, cwd string) (*types.Session, error) {
	params := map[string]any{"name": name}
	if cwd != "" {
		params["detection_context"] = map[string]string{"cwd": cwd}
	}
	result, err := c.callAPI(context.Background(), "session.create", params)
	if err != nil {
		return nil, err
	}
	var resp types.Session
	if err := json.Unmarshal(result, &resp); err != nil {
		return nil, err
	}
	return &resp, nil
}

// AttachSession attaches a client to a session.
func (c *httpClient) AttachSession(sessionID, clientID string) error {
	_, err := c.callAPI(context.Background(), "session.attach", map[string]string{"session_id": sessionID, "client_id": clientID})
	return err
}

// DetachSession detaches a client from a session.
func (c *httpClient) DetachSession(sessionID, clientID string) error {
	_, err := c.callAPI(context.Background(), "session.detach", map[string]string{"session_id": sessionID, "client_id": clientID})
	return err
}

// GetMostRecentSession returns the most recent session.
func (c *httpClient) GetMostRecentSession() (*types.Session, error) {
	result, err := c.callAPI(context.Background(), "session.get_most_recent", nil)
	if err != nil {
		return nil, err
	}
	var resp types.Session
	if err := json.Unmarshal(result, &resp); err != nil {
		return nil, err
	}
	return &resp, nil
}

// GetSessionMessages retrieves session messages.
func (c *httpClient) GetSessionMessages(sessionID string, offset, limit int) (*types.SessionMessagesResponse, error) {
	result, err := c.callAPI(context.Background(), "session.messages.get", map[string]any{"session_id": sessionID, "offset": offset, "limit": limit})
	if err != nil {
		return nil, err
	}
	var resp types.SessionMessagesResponse
	if err := json.Unmarshal(result, &resp); err != nil {
		return nil, err
	}
	return &resp, nil
}

// SaveSessionMessages saves messages to a session.
func (c *httpClient) SaveSessionMessages(sessionID string, messages []types.SessionMessage) error {
	_, err := c.callAPI(context.Background(), "session.messages.save", map[string]any{"session_id": sessionID, "messages": messages})
	return err
}

// UpdateSessionDescription updates a session description.
func (c *httpClient) UpdateSessionDescription(sessionID, description string) error {
	_, err := c.callAPI(context.Background(), "session.update_description", map[string]string{"session_id": sessionID, "description": description})
	return err
}

// GenerateSessionDescription generates a session description.
func (c *httpClient) GenerateSessionDescription(sessionID, firstMessage, projectName string) (*types.GenerateDescriptionResult, error) {
	result, err := c.callAPI(context.Background(), "session.generate_description", map[string]string{
		"session_id":    sessionID,
		"first_message": firstMessage,
		"project_name":  projectName,
	})
	if err != nil {
		return nil, err
	}
	var resp types.GenerateDescriptionResult
	if err := json.Unmarshal(result, &resp); err != nil {
		return nil, err
	}
	return &resp, nil
}

// DeleteSession deletes a session.
func (c *httpClient) DeleteSession(sessionID string) error {
	_, err := c.callAPI(context.Background(), "session.delete", map[string]string{"id": sessionID})
	return err
}

// StopSession stops a session.
func (c *httpClient) StopSession(sessionID string) (*types.StopSessionResponse, error) {
	result, err := c.callAPI(context.Background(), "session.stop", map[string]string{"session_id": sessionID})
	if err != nil {
		return nil, err
	}
	var resp types.StopSessionResponse
	if err := json.Unmarshal(result, &resp); err != nil {
		return nil, err
	}
	return &resp, nil
}

// GetSessionChildTasks returns child task IDs for a session.
func (c *httpClient) GetSessionChildTasks(sessionID string) ([]string, error) {
	result, err := c.callAPI(context.Background(), "session.get_child_tasks", map[string]string{"session_id": sessionID})
	if err != nil {
		return nil, err
	}
	var resp struct {
		Tasks []string `json:"tasks"`
	}
	if err := json.Unmarshal(result, &resp); err != nil {
		return nil, err
	}
	return resp.Tasks, nil
}

// Task methods

// ListTasksExtended lists tasks with extended fields.
func (c *httpClient) ListTasksExtended() (*types.TaskExtendedListResponse, error) {
	result, err := c.callAPI(context.Background(), "task.list_extended", nil)
	if err != nil {
		return nil, err
	}
	var resp types.TaskExtendedListResponse
	if err := json.Unmarshal(result, &resp); err != nil {
		return nil, err
	}
	return &resp, nil
}

// ListTaskSteps returns steps for a task.
func (c *httpClient) ListTaskSteps(taskID string) (*types.TaskStepsResponse, error) {
	result, err := c.callAPI(context.Background(), "task.steps", map[string]string{"task_id": taskID})
	if err != nil {
		return nil, err
	}
	var resp types.TaskStepsResponse
	if err := json.Unmarshal(result, &resp); err != nil {
		return nil, err
	}
	return &resp, nil
}

// DeleteTask deletes a task.
func (c *httpClient) DeleteTask(taskID string) error {
	_, err := c.callAPI(context.Background(), "task.delete", map[string]string{"id": taskID})
	return err
}

// CancelTask cancels a task.
func (c *httpClient) CancelTask(taskID string) error {
	_, err := c.callAPI(context.Background(), "task.cancel", map[string]string{"id": taskID})
	return err
}

// ApproveTask resumes a task paused at the approval gate via
// StrategicPlanner.ApprovePlan (persist pending steps + schedule).
func (c *httpClient) ApproveTask(taskID string) error {
	_, err := c.callAPI(context.Background(), "task.approve", map[string]string{"task_id": taskID})
	return err
}

// RejectTask cancels a task awaiting approval.
func (c *httpClient) RejectTask(taskID, reason string) error {
	_, err := c.callAPI(context.Background(), "task.reject", map[string]string{"task_id": taskID, "reason": reason})
	return err
}

// LinkTaskSession links a session to a task.
func (c *httpClient) LinkTaskSession(taskID, sessionID string) error {
	_, err := c.callAPI(context.Background(), "task.link", map[string]string{"task_id": taskID, "session_id": sessionID})
	return err
}

// UnlinkTaskSession removes a session link from a task.
func (c *httpClient) UnlinkTaskSession(taskID, sessionID string) error {
	_, err := c.callAPI(context.Background(), "task.unlink", map[string]string{"task_id": taskID, "session_id": sessionID})
	return err
}

// Queue methods

// RetryQueueJob retries a failed job.
func (c *httpClient) RetryQueueJob(jobID string) error {
	_, err := c.callAPI(context.Background(), "queue.retry", map[string]string{"job_id": jobID})
	return err
}

// Worker methods

// ListPoolWorkers lists worker pool workers.
func (c *httpClient) ListPoolWorkers() (*types.WorkerPoolResponse, error) {
	result, err := c.callAPI(context.Background(), "worker.list", nil)
	if err != nil {
		return nil, err
	}
	var resp types.WorkerPoolResponse
	if err := json.Unmarshal(result, &resp); err != nil {
		return nil, err
	}
	return &resp, nil
}

// GetWorkerPoolStats returns worker pool statistics.
func (c *httpClient) GetWorkerPoolStats() (*types.WorkerPoolStats, error) {
	result, err := c.callAPI(context.Background(), "worker.stats", nil)
	if err != nil {
		return nil, err
	}
	var resp types.WorkerPoolStats
	if err := json.Unmarshal(result, &resp); err != nil {
		return nil, err
	}
	return &resp, nil
}

// ScaleWorkerPool scales the worker pool to the given size.
func (c *httpClient) ScaleWorkerPool(targetCount int) error {
	_, err := c.callAPI(context.Background(), "worker.scale", map[string]int{"target_count": targetCount})
	return err
}
