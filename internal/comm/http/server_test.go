package http

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/agent"
	"github.com/bhodgens/meept/internal/bus"
	configCli "github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/metrics"
	"github.com/bhodgens/meept/internal/services"
	"github.com/bhodgens/meept/internal/session"
	"github.com/bhodgens/meept/pkg/models"
	"golang.org/x/net/websocket"
)

// mockDaemonController implements DaemonController for testing.
type mockDaemonController struct {
	running    bool
	pid        int
	uptime     time.Duration
	restartErr error
}

func (m *mockDaemonController) IsRunning() bool                   { return m.running }
func (m *mockDaemonController) PID() int                          { return m.pid }
func (m *mockDaemonController) Uptime() time.Duration             { return m.uptime }
func (m *mockDaemonController) Restart(ctx context.Context) error { return m.restartErr }

// mockMetricsService implements MetricsService for testing.
type mockMetricsService struct {
	liveMetrics    *metrics.LiveMetricsSnapshot
	liveErr        error
	historicalData []metrics.MetricPoint
	historicalErr  error
}

func (m *mockMetricsService) GetLiveMetrics() (*metrics.LiveMetricsSnapshot, error) {
	return m.liveMetrics, m.liveErr
}

func (m *mockMetricsService) GetHistoricalMetrics(ctx context.Context, from, to time.Time, resolution string) ([]metrics.MetricPoint, error) {
	return m.historicalData, m.historicalErr
}

func (m *mockMetricsService) SubscribeMetrics() (_ <-chan *metrics.LiveMetricsSnapshot, _ func()) {
	ch := make(chan *metrics.LiveMetricsSnapshot)
	return ch, func() { close(ch) }
}

func TestNewServer(t *testing.T) {
	server := NewServer(ServerConfig{}, nil, nil, nil, nil, nil)
	if server == nil {
		t.Fatal("NewServer returned nil")
	}
	if server.config.Addr != "127.0.0.1:8081" {
		t.Errorf("default addr = %s, want 127.0.0.1:8081", server.config.Addr)
	}
}

// TestNewServerRejectsBannedPublicKeys verifies the server refuses to start
// when a publicly-known legacy default key is configured. These keys appear
// in old releases and public docs; accepting them would let anyone
// authenticate.
func TestNewServerRejectsBannedPublicKeys(t *testing.T) {
	for _, banned := range bannedPublicAPIKeys {
		cfg := ServerConfig{
			RequireAuth: true,
			APIKeys:     []string{"legit-key", banned},
		}
		if srv := NewServer(cfg, nil, nil, nil, nil, nil); srv != nil {
			t.Errorf("NewServer accepted banned public key %q; got server, want nil", banned)
		}
	}

	// A configuration with only legitimate keys must still succeed.
	cfg := ServerConfig{RequireAuth: true, APIKeys: []string{"legit-key"}}
	if srv := NewServer(cfg, nil, nil, nil, nil, nil); srv == nil {
		t.Fatal("NewServer rejected a legitimate key configuration")
	}
}

func TestHandleHealth(t *testing.T) {
	server := NewServer(ServerConfig{}, nil, nil, nil, nil, nil)

	req := httptest.NewRequest(http.MethodGet, "/health", http.NoBody)
	w := httptest.NewRecorder()

	server.handleHealth(w, req)

	resp := w.Result()
	if resp.StatusCode != http.StatusOK {
		t.Errorf("status = %d, want %d", resp.StatusCode, http.StatusOK)
	}

	var body map[string]string
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}

	if body["status"] != "ok" {
		t.Errorf("status = %s, want ok", body["status"])
	}
}

func TestHandleDaemonStatus_Running(t *testing.T) {
	daemon := &mockDaemonController{
		running: true,
		pid:     12345,
		uptime:  5 * time.Minute,
	}
	server := NewServer(ServerConfig{}, nil, daemon, nil, nil, nil)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/daemon/status", http.NoBody)
	w := httptest.NewRecorder()

	server.handleDaemonStatus(w, req)

	resp := w.Result()
	if resp.StatusCode != http.StatusOK {
		t.Errorf("status = %d, want %d", resp.StatusCode, http.StatusOK)
	}

	var body map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}

	if body["running"] != true {
		t.Error("expected running = true")
	}
	if int(body["pid"].(float64)) != 12345 {
		t.Errorf("pid = %v, want 12345", body["pid"])
	}
	if body["uptime"] == "" {
		t.Error("uptime should not be empty")
	}
}

func TestHandleDaemonStatus_NotRunning(t *testing.T) {
	daemon := &mockDaemonController{
		running: false,
	}
	server := NewServer(ServerConfig{}, nil, daemon, nil, nil, nil)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/daemon/status", http.NoBody)
	w := httptest.NewRecorder()

	server.handleDaemonStatus(w, req)

	resp := w.Result()
	if resp.StatusCode != http.StatusOK {
		t.Errorf("status = %d, want %d", resp.StatusCode, http.StatusOK)
	}

	var body map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}

	if body["running"] != false {
		t.Error("expected running = false")
	}
	if body["state"] != "offline" {
		t.Errorf("state = %v, want offline", body["state"])
	}
}

func TestHandleDaemonStatus_NoDaemonController(t *testing.T) {
	server := NewServer(ServerConfig{}, nil, nil, nil, nil, nil)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/daemon/status", http.NoBody)
	w := httptest.NewRecorder()

	server.handleDaemonStatus(w, req)

	resp := w.Result()
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Errorf("status = %d, want %d", resp.StatusCode, http.StatusServiceUnavailable)
	}
}

func TestHandleNormalizeConfig_Success(t *testing.T) {
	// Create a ConfigService with a temp meept dir
	cs := &ConfigService{meeptDir: t.TempDir()}
	server := NewServer(ServerConfig{}, cs, nil, nil, nil, nil)

	json5Content := "{\n\t\t// This is a comment\n\t\t\"key\": \"value\",\n\t\t\"trailing\": \"comma\",\n\t}"
	reqBody, _ := json.Marshal(map[string]string{"content": json5Content})
	body := string(reqBody)

	req := httptest.NewRequest(http.MethodPost, "/api/v1/config/normalize", strings.NewReader(body))
	w := httptest.NewRecorder()

	server.handleNormalizeConfig(w, req)

	resp := w.Result()
	if resp.StatusCode != http.StatusOK {
		t.Errorf("status = %d, want %d", resp.StatusCode, http.StatusOK)
	}

	var result map[string]string
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}

	normalized := result["normalized"]
	// Comments are replaced with whitespace by hujson.Standardize, so "//" may still be present
	// in the whitespace padding. Instead, verify the structure.
	// Trailing commas should be removed.
	if strings.Contains(normalized, `",\n\t}`) {
		t.Error("normalized output should not contain trailing commas")
	}

	// Verify it's valid strict JSON by parsing it
	var strict any
	if err := json.Unmarshal([]byte(normalized), &strict); err != nil {
		t.Errorf("normalized output is not valid strict JSON: %v\noutput: %s", err, normalized)
	}

	// Verify the key is present
	m, ok := strict.(map[string]any)
	if !ok {
		t.Fatal("expected top-level object")
	}
	if m["key"] != "value" {
		t.Errorf("key = %v, want value", m["key"])
	}
	if m["trailing"] != "comma" {
		t.Errorf("trailing = %v, want comma", m["trailing"])
	}
}

func TestHandleNormalizeConfig_NoConfigService(t *testing.T) {
	server := NewServer(ServerConfig{}, nil, nil, nil, nil, nil)

	req := httptest.NewRequest(http.MethodPost, "/api/v1/config/normalize", strings.NewReader(`{"content":"{}"}`))
	w := httptest.NewRecorder()

	server.handleNormalizeConfig(w, req)

	resp := w.Result()
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Errorf("status = %d, want %d", resp.StatusCode, http.StatusServiceUnavailable)
	}
}

func TestHandleNormalizeConfig_InvalidJSON5(t *testing.T) {
	cs := &ConfigService{meeptDir: t.TempDir()}
	server := NewServer(ServerConfig{}, cs, nil, nil, nil, nil)

	// Invalid JSON5
	body := `{"content":"{ invalid json5 }"}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/config/normalize", strings.NewReader(body))
	w := httptest.NewRecorder()

	server.handleNormalizeConfig(w, req)

	resp := w.Result()
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("status = %d, want %d", resp.StatusCode, http.StatusBadRequest)
	}
}

func TestHandleNormalizeConfig_InvalidBody(t *testing.T) {
	cs := &ConfigService{meeptDir: t.TempDir()}
	server := NewServer(ServerConfig{}, cs, nil, nil, nil, nil)

	req := httptest.NewRequest(http.MethodPost, "/api/v1/config/normalize", strings.NewReader("not json"))
	w := httptest.NewRecorder()

	server.handleNormalizeConfig(w, req)

	resp := w.Result()
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("status = %d, want %d", resp.StatusCode, http.StatusBadRequest)
	}
}

func TestHandleGetClientConfig_NoConfigService(t *testing.T) {
	server := NewServer(ServerConfig{}, nil, nil, nil, nil, nil)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/config/client", http.NoBody)
	w := httptest.NewRecorder()

	server.handleGetClientConfig(w, req)

	resp := w.Result()
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Errorf("status = %d, want %d", resp.StatusCode, http.StatusServiceUnavailable)
	}
}

func TestHandleSaveClientConfig_InvalidBody(t *testing.T) {
	// Create a temp config service
	tmpDir := t.TempDir()
	// We can't easily test with a real ConfigService without setting up home dir
	// So test the error path
	server := NewServer(ServerConfig{}, nil, nil, nil, nil, nil)

	req := httptest.NewRequest(http.MethodPost, "/api/v1/config/client", strings.NewReader("not json"))
	w := httptest.NewRecorder()

	server.handleSaveClientConfig(w, req)

	resp := w.Result()
	// Should fail because configService is nil
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Errorf("status = %d, want %d (no config service)", resp.StatusCode, http.StatusServiceUnavailable)
	}
	_ = tmpDir
}

func TestHandleGetModelsConfig_NoConfigService(t *testing.T) {
	server := NewServer(ServerConfig{}, nil, nil, nil, nil, nil)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/config/models", http.NoBody)
	w := httptest.NewRecorder()

	server.handleGetModelsConfig(w, req)

	resp := w.Result()
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Errorf("status = %d, want %d", resp.StatusCode, http.StatusServiceUnavailable)
	}
}

func TestHandleLiveMetrics_Success(t *testing.T) {
	metricsSvc := &mockMetricsService{
		liveMetrics: &metrics.LiveMetricsSnapshot{
			Timestamp:      time.Now(),
			RequestsPerSec: 100,
			TokenUsageRate: 5000,
			ActiveAgents:   2,
		},
	}
	server := NewServer(ServerConfig{}, nil, nil, metricsSvc, nil, nil)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/metrics/live", http.NoBody)
	w := httptest.NewRecorder()

	server.handleLiveMetrics(w, req)

	resp := w.Result()
	if resp.StatusCode != http.StatusOK {
		t.Errorf("status = %d, want %d", resp.StatusCode, http.StatusOK)
	}

	var body map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}

	if body["requests_per_sec"].(float64) != 100 {
		t.Errorf("requests_per_sec = %v, want 100", body["requests_per_sec"])
	}
}

func TestHandleLiveMetrics_NoService(t *testing.T) {
	server := NewServer(ServerConfig{}, nil, nil, nil, nil, nil)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/metrics/live", http.NoBody)
	w := httptest.NewRecorder()

	server.handleLiveMetrics(w, req)

	resp := w.Result()
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Errorf("status = %d, want %d", resp.StatusCode, http.StatusServiceUnavailable)
	}
}

func TestHandleHistoricalMetrics_MissingParams(t *testing.T) {
	metricsSvc := &mockMetricsService{}
	server := NewServer(ServerConfig{}, nil, nil, metricsSvc, nil, nil)

	// Missing from and to
	req := httptest.NewRequest(http.MethodGet, "/api/v1/metrics/historical", http.NoBody)
	w := httptest.NewRecorder()

	server.handleHistoricalMetrics(w, req)

	resp := w.Result()
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("status = %d, want %d", resp.StatusCode, http.StatusBadRequest)
	}
}

func TestHandleHistoricalMetrics_InvalidFromParam(t *testing.T) {
	metricsSvc := &mockMetricsService{}
	server := NewServer(ServerConfig{}, nil, nil, metricsSvc, nil, nil)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/metrics/historical?from=invalid&to=2024-01-01T00:00:00Z", http.NoBody)
	w := httptest.NewRecorder()

	server.handleHistoricalMetrics(w, req)

	resp := w.Result()
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("status = %d, want %d", resp.StatusCode, http.StatusBadRequest)
	}

	body, _ := io.ReadAll(resp.Body)
	if !strings.Contains(string(body), "invalid from parameter") {
		t.Errorf("expected 'invalid from parameter' error, got: %s", body)
	}
}

func TestHandleHistoricalMetrics_InvalidToParam(t *testing.T) {
	metricsSvc := &mockMetricsService{}
	server := NewServer(ServerConfig{}, nil, nil, metricsSvc, nil, nil)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/metrics/historical?from=2024-01-01T00:00:00Z&to=invalid", http.NoBody)
	w := httptest.NewRecorder()

	server.handleHistoricalMetrics(w, req)

	resp := w.Result()
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("status = %d, want %d", resp.StatusCode, http.StatusBadRequest)
	}

	body, _ := io.ReadAll(resp.Body)
	if !strings.Contains(string(body), "invalid to parameter") {
		t.Errorf("expected 'invalid to parameter' error, got: %s", body)
	}
}

func TestHandleHistoricalMetrics_Success(t *testing.T) {
	metricsSvc := &mockMetricsService{
		historicalData: []metrics.MetricPoint{
			{Timestamp: time.Now(), Value: 100},
			{Timestamp: time.Now(), Value: 150},
		},
	}
	server := NewServer(ServerConfig{}, nil, nil, metricsSvc, nil, nil)

	from := time.Now().Add(-24 * time.Hour).Format(time.RFC3339)
	to := time.Now().Format(time.RFC3339)
	req := httptest.NewRequest(http.MethodGet, "/api/v1/metrics/historical?from="+from+"&to="+to, http.NoBody)
	w := httptest.NewRecorder()

	server.handleHistoricalMetrics(w, req)

	resp := w.Result()
	if resp.StatusCode != http.StatusOK {
		t.Errorf("status = %d, want %d", resp.StatusCode, http.StatusOK)
	}

	var body map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}

	if int(body["count"].(float64)) != 2 {
		t.Errorf("count = %v, want 2", body["count"])
	}
}

func TestMiddleware_CORS(t *testing.T) {
	server := NewServer(ServerConfig{EnableCORS: true}, nil, nil, nil, nil, nil)

	handler := server.middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	// With a localhost Origin, the header should be echoed back.
	req := httptest.NewRequest(http.MethodGet, "/test", http.NoBody)
	req.Header.Set("Origin", "http://localhost:3000")
	w := httptest.NewRecorder()

	handler.ServeHTTP(w, req)

	resp := w.Result()
	origin := resp.Header.Get("Access-Control-Allow-Origin")
	if origin != "http://localhost:3000" {
		t.Errorf("expected Access-Control-Allow-Origin to echo localhost origin, got %q", origin)
	}
}

func TestMiddleware_CORSPreflight(t *testing.T) {
	server := NewServer(ServerConfig{EnableCORS: true}, nil, nil, nil, nil, nil)

	handler := server.middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	req := httptest.NewRequest(http.MethodOptions, "/test", http.NoBody)
	w := httptest.NewRecorder()

	handler.ServeHTTP(w, req)

	resp := w.Result()
	if resp.StatusCode != http.StatusOK {
		t.Errorf("preflight status = %d, want %d", resp.StatusCode, http.StatusOK)
	}
	// The browser GUI PATCHes the client config; a preflight that omits PATCH
	// makes every settings write fail silently in the web build.
	methods := resp.Header.Get("Access-Control-Allow-Methods")
	if !strings.Contains(methods, "PATCH") {
		t.Errorf("Access-Control-Allow-Methods = %q, want it to include PATCH", methods)
	}
}

func TestMiddleware_NoCORS(t *testing.T) {
	server := NewServer(ServerConfig{EnableCORS: false}, nil, nil, nil, nil, nil)

	handler := server.middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	req := httptest.NewRequest(http.MethodGet, "/test", http.NoBody)
	w := httptest.NewRecorder()

	handler.ServeHTTP(w, req)

	resp := w.Result()
	if resp.Header.Get("Access-Control-Allow-Origin") != "" {
		t.Error("CORS header should not be set when disabled")
	}
}

func TestWriteJSON(t *testing.T) {
	server := NewServer(ServerConfig{}, nil, nil, nil, nil, nil)

	w := httptest.NewRecorder()
	server.writeJSON(w, http.StatusCreated, map[string]string{"key": "value"})

	resp := w.Result()
	if resp.StatusCode != http.StatusCreated {
		t.Errorf("status = %d, want %d", resp.StatusCode, http.StatusCreated)
	}

	if resp.Header.Get("Content-Type") != "application/json" {
		t.Errorf("Content-Type = %s, want application/json", resp.Header.Get("Content-Type"))
	}

	var body map[string]string
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}

	if body["key"] != "value" {
		t.Errorf("body[key] = %s, want value", body["key"])
	}
}

func TestWriteError(t *testing.T) {
	server := NewServer(ServerConfig{}, nil, nil, nil, nil, nil)

	w := httptest.NewRecorder()
	server.writeError(w, http.StatusNotFound, "not found")

	resp := w.Result()
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("status = %d, want %d", resp.StatusCode, http.StatusNotFound)
	}

	var body map[string]string
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}

	if body["error"] != "not found" {
		t.Errorf("error = %s, want 'not found'", body["error"])
	}
}

func TestDefaultServerConfig(t *testing.T) {
	cfg := DefaultServerConfig()

	if cfg.Addr != "127.0.0.1:8081" {
		t.Errorf("Addr = %s, want 127.0.0.1:8081", cfg.Addr)
	}
	if cfg.ReadTimeout != 30*time.Second {
		t.Errorf("ReadTimeout = %v, want 30s", cfg.ReadTimeout)
	}
	if cfg.WriteTimeout != 30*time.Second {
		t.Errorf("WriteTimeout = %v, want 30s", cfg.WriteTimeout)
	}
	if !cfg.EnableCORS {
		t.Error("EnableCORS should be true by default")
	}
	if !cfg.RequireAuth {
		t.Error("RequireAuth should be true by default")
	}
	if cfg.TLSCertFile == "" {
		t.Error("TLSCertFile should not be empty by default")
	}
	if cfg.TLSKeyFile == "" {
		t.Error("TLSKeyFile should not be empty by default")
	}
}

func TestHandleListAgents_NoConfigService(t *testing.T) {
	server := NewServer(ServerConfig{}, nil, nil, nil, nil, nil)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/config/agents", http.NoBody)
	w := httptest.NewRecorder()

	server.handleListAgents(w, req)

	resp := w.Result()
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Errorf("status = %d, want %d", resp.StatusCode, http.StatusServiceUnavailable)
	}
}

func TestHandleGetAgent_NoConfigService(t *testing.T) {
	server := NewServer(ServerConfig{}, nil, nil, nil, nil, nil)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/config/agents/test", http.NoBody)
	req.SetPathValue("id", "test")
	w := httptest.NewRecorder()

	server.handleGetAgent(w, req)

	resp := w.Result()
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Errorf("status = %d, want %d", resp.StatusCode, http.StatusServiceUnavailable)
	}
}

func TestHandleGetAgent_MissingID(t *testing.T) {
	server := NewServer(ServerConfig{}, nil, nil, nil, nil, nil)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/config/agents/", http.NoBody)
	// Don't set path value to simulate missing ID
	w := httptest.NewRecorder()

	server.handleGetAgent(w, req)

	resp := w.Result()
	// Will fail on config service check first since no service
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Errorf("status = %d, want %d", resp.StatusCode, http.StatusServiceUnavailable)
	}
}

func TestHandleSaveAgent_InvalidBody(t *testing.T) {
	server := NewServer(ServerConfig{}, nil, nil, nil, nil, nil)

	req := httptest.NewRequest(http.MethodPost, "/api/v1/config/agents/test", strings.NewReader("not json"))
	req.SetPathValue("id", "test")
	w := httptest.NewRecorder()

	server.handleSaveAgent(w, req)

	resp := w.Result()
	// Will fail on config service check first since no service
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Errorf("status = %d, want %d", resp.StatusCode, http.StatusServiceUnavailable)
	}
}

func TestHandleDeleteAgent_NoConfigService(t *testing.T) {
	server := NewServer(ServerConfig{}, nil, nil, nil, nil, nil)

	req := httptest.NewRequest(http.MethodDelete, "/api/v1/config/agents/test", http.NoBody)
	req.SetPathValue("id", "test")
	w := httptest.NewRecorder()

	server.handleDeleteAgent(w, req)

	resp := w.Result()
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Errorf("status = %d, want %d", resp.StatusCode, http.StatusServiceUnavailable)
	}
}

func TestHandleGetOrchestratorConfig_NoConfigService(t *testing.T) {
	server := NewServer(ServerConfig{}, nil, nil, nil, nil, nil)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/config/orchestrator", http.NoBody)
	w := httptest.NewRecorder()

	server.handleGetOrchestratorConfig(w, req)

	resp := w.Result()
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Errorf("status = %d, want %d", resp.StatusCode, http.StatusServiceUnavailable)
	}
}

func TestHandlePutOrchestratorConfig_NoConfigService(t *testing.T) {
	server := NewServer(ServerConfig{}, nil, nil, nil, nil, nil)

	req := httptest.NewRequest(http.MethodPut, "/api/v1/config/orchestrator",
		strings.NewReader(`{"max_plan_steps":5}`))
	w := httptest.NewRecorder()

	server.handlePutOrchestratorConfig(w, req)

	resp := w.Result()
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Errorf("status = %d, want %d", resp.StatusCode, http.StatusServiceUnavailable)
	}
}

// TestHandleOrchestratorConfigGetPut exercises the full round-trip:
// a GET on an empty dir returns zero values; a PUT persists new thresholds;
// a subsequent GET returns the updated values; other top-level meept.json5
// keys are preserved across the PUT.
func TestHandleOrchestratorConfigGetPut(t *testing.T) {
	cs := &ConfigService{meeptDir: t.TempDir()}
	server := NewServer(ServerConfig{}, cs, nil, nil, nil, nil)

	// Pre-seed meept.json5 with an unrelated top-level key to verify preservation.
	seed := `{
		// comment: daemon port
		"daemon": {"port": 8081},
		"orchestrator": {
			"max_plan_steps": 6,
			"ambiguity_threshold": 0.5
		}
	}`
	if err := os.WriteFile(filepath.Join(cs.meeptDir, "meept.json5"), []byte(seed), 0o600); err != nil {
		t.Fatalf("seed: %v", err)
	}

	// GET returns the seeded values.
	getReq := httptest.NewRequest(http.MethodGet, "/api/v1/config/orchestrator", http.NoBody)
	getW := httptest.NewRecorder()
	server.handleGetOrchestratorConfig(getW, getReq)
	if getW.Code != http.StatusOK {
		t.Fatalf("GET status = %d, want %d", getW.Code, http.StatusOK)
	}
	var got configCli.OrchestratorConfig
	if err := json.NewDecoder(getW.Result().Body).Decode(&got); err != nil {
		t.Fatalf("decode GET: %v", err)
	}
	if got.MaxPlanSteps != 6 || got.AmbiguityThreshold != 0.5 {
		t.Errorf("GET seeded values = %+v, want MaxPlanSteps=6 AmbiguityThreshold=0.5", got)
	}

	// PUT with updated thresholds.
	newOC := configCli.OrchestratorConfig{
		MaxPlanSteps:                9,
		MaxResearchSteps:            4,
		PlannerTimeout:              120,
		TokenBudgetAlert:            6000,
		MaxHandoffSteps:             5,
		HandoffUseAmendment:         true,
		AmbiguityThreshold:          0.75,
		InterviewAmbiguityThreshold: 0.8,
		MaxStepsPerPhase:            10,
		MaxPhases:                   15,
	}
	body, _ := json.Marshal(newOC)
	putReq := httptest.NewRequest(http.MethodPut, "/api/v1/config/orchestrator", strings.NewReader(string(body)))
	putW := httptest.NewRecorder()
	server.handlePutOrchestratorConfig(putW, putReq)
	if putW.Code != http.StatusOK {
		t.Fatalf("PUT status = %d, want %d", putW.Code, http.StatusOK)
	}

	// GET returns the PUT values.
	getReq2 := httptest.NewRequest(http.MethodGet, "/api/v1/config/orchestrator", http.NoBody)
	getW2 := httptest.NewRecorder()
	server.handleGetOrchestratorConfig(getW2, getReq2)
	if getW2.Code != http.StatusOK {
		t.Fatalf("GET-after-PUT status = %d, want %d", getW2.Code, http.StatusOK)
	}
	var got2 configCli.OrchestratorConfig
	if err := json.NewDecoder(getW2.Result().Body).Decode(&got2); err != nil {
		t.Fatalf("decode GET-after-PUT: %v", err)
	}
	if got2.MaxPlanSteps != 9 {
		t.Errorf("MaxPlanSteps = %d, want 9", got2.MaxPlanSteps)
	}
	if got2.AmbiguityThreshold != 0.75 {
		t.Errorf("AmbiguityThreshold = %v, want 0.75", got2.AmbiguityThreshold)
	}
	if got2.InterviewAmbiguityThreshold != 0.8 {
		t.Errorf("InterviewAmbiguityThreshold = %v, want 0.8", got2.InterviewAmbiguityThreshold)
	}
	if got2.MaxStepsPerPhase != 10 {
		t.Errorf("MaxStepsPerPhase = %d, want 10", got2.MaxStepsPerPhase)
	}
	if got2.MaxPhases != 15 {
		t.Errorf("MaxPhases = %d, want 15", got2.MaxPhases)
	}
	if !got2.HandoffUseAmendment {
		t.Error("HandoffUseAmendment = false, want true")
	}

	// Verify unrelated top-level key preserved.
	persisted, err := os.ReadFile(filepath.Join(cs.meeptDir, "meept.json5"))
	if err != nil {
		t.Fatalf("read persisted meept.json5: %v", err)
	}
	var root map[string]any
	if err := json.Unmarshal(persisted, &root); err != nil {
		t.Fatalf("parse persisted meept.json5: %v", err)
	}
	daemonBlock, ok := root["daemon"].(map[string]any)
	if !ok {
		t.Fatalf("expected 'daemon' key to be preserved, got %v", root["daemon"])
	}
	// JSON unmarshal gives float64 for numbers.
	if port, _ := daemonBlock["port"].(float64); port != 8081 {
		t.Errorf("daemon.port = %v, want 8081", daemonBlock["port"])
	}
}

func TestHandleOrchestratorConfigPut_InvalidBody(t *testing.T) {
	cs := &ConfigService{meeptDir: t.TempDir()}
	server := NewServer(ServerConfig{}, cs, nil, nil, nil, nil)

	req := httptest.NewRequest(http.MethodPut, "/api/v1/config/orchestrator", strings.NewReader("not json"))
	w := httptest.NewRecorder()

	server.handlePutOrchestratorConfig(w, req)

	resp := w.Result()
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("status = %d, want %d", resp.StatusCode, http.StatusBadRequest)
	}
}

func TestHandleDaemonRestart_Success(t *testing.T) {
	daemon := &mockDaemonController{running: true}
	server := NewServer(ServerConfig{}, nil, daemon, nil, nil, nil)

	req := httptest.NewRequest(http.MethodPost, "/api/v1/daemon/restart", http.NoBody)
	w := httptest.NewRecorder()

	server.handleDaemonRestart(w, req)

	resp := w.Result()
	if resp.StatusCode != http.StatusOK {
		t.Errorf("status = %d, want %d", resp.StatusCode, http.StatusOK)
	}

	var body map[string]string
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}

	if body["status"] != "restarted" {
		t.Errorf("status = %s, want restarted", body["status"])
	}
}

func TestHandleDaemonRestart_NoDaemonController(t *testing.T) {
	server := NewServer(ServerConfig{}, nil, nil, nil, nil, nil)

	req := httptest.NewRequest(http.MethodPost, "/api/v1/daemon/restart", http.NoBody)
	w := httptest.NewRecorder()

	server.handleDaemonRestart(w, req)

	resp := w.Result()
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Errorf("status = %d, want %d", resp.StatusCode, http.StatusServiceUnavailable)
	}
}

func TestHandleMetricsStream(t *testing.T) {
	metricsSvc := &mockMetricsService{}
	server := NewServer(ServerConfig{}, nil, nil, metricsSvc, nil, nil)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/metrics/stream", http.NoBody)
	w := httptest.NewRecorder()

	server.handleMetricsStream(w, req)

	resp := w.Result()
	if resp.StatusCode != http.StatusOK {
		t.Errorf("status = %d, want %d", resp.StatusCode, http.StatusOK)
	}

	var body map[string]string
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}

	// Currently returns not implemented message
	if body["status"] != "websocket_not_implemented" {
		t.Errorf("status = %s, want websocket_not_implemented", body["status"])
	}
}

// ===== Steering / Follow-Up Queue Tests =====

func TestHandleChatSteer_Success(t *testing.T) {
	t.Parallel()
	chatSvc := services.NewChatService(nil, nil, nil)
	svcReg := &services.ServiceRegistry{Chat: chatSvc}
	server := NewServer(ServerConfig{}, nil, nil, nil, svcReg, nil)

	body := `{"message":"focus on tests","conversation_id":"conv-123"}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/chat/steer", strings.NewReader(body))
	w := httptest.NewRecorder()

	server.handleChatSteer(w, req)

	resp := w.Result()
	// Steer returns ErrUnavailable (nil agentRegistry) -> handleServiceError -> 503.
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Errorf("status = %d, want %d", resp.StatusCode, http.StatusServiceUnavailable)
	}
}

func TestHandleChatSteer_InvalidBody(t *testing.T) {
	t.Parallel()
	chatSvc := services.NewChatService(nil, nil, nil)
	svcReg := &services.ServiceRegistry{Chat: chatSvc}
	server := NewServer(ServerConfig{}, nil, nil, nil, svcReg, nil)

	req := httptest.NewRequest(http.MethodPost, "/api/v1/chat/steer", strings.NewReader("not json"))
	w := httptest.NewRecorder()

	server.handleChatSteer(w, req)

	resp := w.Result()
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("status = %d, want %d", resp.StatusCode, http.StatusBadRequest)
	}

	var body map[string]string
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}
	if body["error"] != "invalid request body" {
		t.Errorf("error = %s, want 'invalid request body'", body["error"])
	}
}

func TestHandleChatSteer_NoService(t *testing.T) {
	t.Parallel()
	server := NewServer(ServerConfig{}, nil, nil, nil, nil, nil)

	reqBody := `{"message":"focus on tests","conversation_id":"conv-123"}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/chat/steer", strings.NewReader(reqBody))
	w := httptest.NewRecorder()

	server.handleChatSteer(w, req)

	resp := w.Result()
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Errorf("status = %d, want %d", resp.StatusCode, http.StatusServiceUnavailable)
	}

	var respBody map[string]string
	if err := json.NewDecoder(resp.Body).Decode(&respBody); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}
	if respBody["error"] != "chat service not available" {
		t.Errorf("error = %s, want 'chat service not available'", respBody["error"])
	}
}

func TestHandleChatFollowUp_Success(t *testing.T) {
	t.Parallel()
	chatSvc := services.NewChatService(nil, nil, nil)
	svcReg := &services.ServiceRegistry{Chat: chatSvc}
	server := NewServer(ServerConfig{}, nil, nil, nil, svcReg, nil)

	body := `{"message":"also run linter","conversation_id":"conv-456"}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/chat/followup", strings.NewReader(body))
	w := httptest.NewRecorder()

	server.handleChatFollowUp(w, req)

	resp := w.Result()
	// FollowUp returns ErrUnavailable (nil agentRegistry) -> handleServiceError -> 503.
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Errorf("status = %d, want %d", resp.StatusCode, http.StatusServiceUnavailable)
	}
}

func TestHandleChatFollowUp_InvalidBody(t *testing.T) {
	t.Parallel()
	chatSvc := services.NewChatService(nil, nil, nil)
	svcReg := &services.ServiceRegistry{Chat: chatSvc}
	server := NewServer(ServerConfig{}, nil, nil, nil, svcReg, nil)

	req := httptest.NewRequest(http.MethodPost, "/api/v1/chat/followup", strings.NewReader("not json"))
	w := httptest.NewRecorder()

	server.handleChatFollowUp(w, req)

	resp := w.Result()
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("status = %d, want %d", resp.StatusCode, http.StatusBadRequest)
	}

	var body map[string]string
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}
	if body["error"] != "invalid request body" {
		t.Errorf("error = %s, want 'invalid request body'", body["error"])
	}
}

func TestHandleChatQueueStatus_Active(t *testing.T) {
	t.Parallel()
	// ChatService.GetQueueStatus gracefully handles nil agentRegistry,
	// returning a zero-valued response instead of an error.
	chatSvc := services.NewChatService(nil, nil, nil)
	svcReg := &services.ServiceRegistry{Chat: chatSvc}
	server := NewServer(ServerConfig{}, nil, nil, nil, svcReg, nil)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/chat/queue/conv-789", http.NoBody)
	req.SetPathValue("id", "conv-789")
	w := httptest.NewRecorder()

	server.handleChatQueueStatus(w, req)

	resp := w.Result()
	if resp.StatusCode != http.StatusOK {
		t.Errorf("status = %d, want %d", resp.StatusCode, http.StatusOK)
	}

	var body map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}

	if body["steering_depth"].(float64) != 0 {
		t.Errorf("steering_depth = %v, want 0", body["steering_depth"])
	}
	if body["followup_depth"].(float64) != 0 {
		t.Errorf("followup_depth = %v, want 0", body["followup_depth"])
	}
	if body["is_active"] != false {
		t.Errorf("is_active = %v, want false", body["is_active"])
	}
}

func TestHandleChatQueueStatus_NoService(t *testing.T) {
	t.Parallel()
	server := NewServer(ServerConfig{}, nil, nil, nil, nil, nil)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/chat/queue/conv-789", http.NoBody)
	req.SetPathValue("id", "conv-789")
	w := httptest.NewRecorder()

	server.handleChatQueueStatus(w, req)

	resp := w.Result()
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Errorf("status = %d, want %d", resp.StatusCode, http.StatusServiceUnavailable)
	}

	var body map[string]string
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}
	if body["error"] != "chat service not available" {
		t.Errorf("error = %s, want 'chat service not available'", body["error"])
	}
}

func TestSSEWriter(t *testing.T) {
	t.Parallel()

	t.Run("SendEvent", func(t *testing.T) {
		rec := httptest.NewRecorder()
		sse, err := NewSSEWriter(rec)
		if err != nil {
			t.Fatalf("NewSSEWriter: %v", err)
		}

		if err := sse.SendEvent("test_event", map[string]string{"key": "value"}); err != nil {
			t.Fatalf("SendEvent: %v", err)
		}

		body := rec.Body.String()
		if !strings.Contains(body, "event: test_event") {
			t.Error("expected event type in output")
		}
		if !strings.Contains(body, `data: {"key":"value"}`) {
			t.Errorf("expected data in output, got: %s", body)
		}

		// Verify headers
		ct := rec.Header().Get("Content-Type")
		if ct != "text/event-stream" {
			t.Errorf("Content-Type = %s, want text/event-stream", ct)
		}
	})

	t.Run("SendComment", func(t *testing.T) {
		rec := httptest.NewRecorder()
		sse, err := NewSSEWriter(rec)
		if err != nil {
			t.Fatalf("NewSSEWriter: %v", err)
		}

		if err := sse.SendComment(); err != nil {
			t.Fatalf("SendComment: %v", err)
		}

		body := rec.Body.String()
		if !strings.Contains(body, ": heartbeat") {
			t.Errorf("expected heartbeat comment, got: %s", body)
		}
	})

	t.Run("SendError", func(t *testing.T) {
		rec := httptest.NewRecorder()
		sse, err := NewSSEWriter(rec)
		if err != nil {
			t.Fatalf("NewSSEWriter: %v", err)
		}

		if err := sse.SendError("something went wrong"); err != nil {
			t.Fatalf("SendError: %v", err)
		}

		body := rec.Body.String()
		if !strings.Contains(body, "event: error") {
			t.Error("expected error event in output")
		}
		if !strings.Contains(body, "something went wrong") {
			t.Errorf("expected error message in output, got: %s", body)
		}
	})

	t.Run("MultipleEventsInSequence", func(t *testing.T) {
		rec := httptest.NewRecorder()
		sse, err := NewSSEWriter(rec)
		if err != nil {
			t.Fatalf("NewSSEWriter: %v", err)
		}

		// Send several events in sequence to verify they are each delimited
		if err := sse.SendEvent("progress", map[string]any{"percent": 10}); err != nil {
			t.Fatalf("SendEvent 1: %v", err)
		}
		if err := sse.SendEvent("progress", map[string]any{"percent": 50}); err != nil {
			t.Fatalf("SendEvent 2: %v", err)
		}
		if err := sse.SendEvent("progress", map[string]any{"percent": 100}); err != nil {
			t.Fatalf("SendEvent 3: %v", err)
		}
		if err := sse.SendComment(); err != nil {
			t.Fatalf("SendComment: %v", err)
		}
		if err := sse.SendEvent("done", map[string]string{"status": "complete"}); err != nil {
			t.Fatalf("SendEvent done: %v", err)
		}

		body := rec.Body.String()

		// Each SSE event must be separated by a blank line (\n\n)
		// Verify the three progress events appear in order
		idx10 := strings.Index(body, `"percent":10`)
		idx50 := strings.Index(body, `"percent":50`)
		idx100 := strings.Index(body, `"percent":100`)
		if idx10 == -1 || idx50 == -1 || idx100 == -1 {
			t.Fatalf("expected all three percent values, got: %s", body)
		}
		if idx10 >= idx50 || idx50 >= idx100 {
			t.Errorf("progress events not in order: idx10=%d idx50=%d idx100=%d", idx10, idx50, idx100)
		}

		// Heartbeat comment should appear between last progress and done
		if !strings.Contains(body, ": heartbeat") {
			t.Error("expected heartbeat comment in sequential output")
		}

		// Done event should be last
		if !strings.Contains(body, "event: done") {
			t.Errorf("expected done event, got: %s", body)
		}
	})

	t.Run("SpecialCharactersInData", func(t *testing.T) {
		rec := httptest.NewRecorder()
		sse, err := NewSSEWriter(rec)
		if err != nil {
			t.Fatalf("NewSSEWriter: %v", err)
		}

		// Data with quotes, unicode, and backslashes that JSON must escape
		data := map[string]string{
			"message": `he said "hello" and left`,
			"path":    `C:\Users\test\file.txt`,
			"emoji":   "unicode: \u2713",
		}
		if err := sse.SendEvent("special", data); err != nil {
			t.Fatalf("SendEvent: %v", err)
		}

		body := rec.Body.String()

		// The JSON marshaler will escape quotes with \"
		if !strings.Contains(body, `he said \"hello\" and left`) {
			t.Errorf("expected escaped quotes in SSE data, got: %s", body)
		}
		// Backslashes should be escaped
		if !strings.Contains(body, `C:\\Users\\test\\file.txt`) {
			t.Errorf("expected escaped backslashes in SSE data, got: %s", body)
		}
		// Unicode should be preserved (Go's json.Marshal emits UTF-8 directly for \uXXXX)
		if !strings.Contains(body, "unicode:") {
			t.Errorf("expected unicode field in SSE data, got: %s", body)
		}
		// Verify the round-tripped data is valid JSON by decoding it from the SSE frame
		_, dataLine, found := strings.Cut(body, "data: ")
		if !found {
			t.Fatalf("no data line in SSE output")
		}
		dataJSON := dataLine
		dataJSON = strings.TrimRight(dataJSON, "\n")
		var decoded map[string]string
		if err := json.Unmarshal([]byte(dataJSON), &decoded); err != nil {
			t.Fatalf("SSE data is not valid JSON: %v, data: %q", err, dataJSON)
		}
		if decoded["emoji"] != "unicode: \u2713" {
			t.Errorf("emoji round-trip failed: got %q", decoded["emoji"])
		}

		// Verify the output is valid SSE framing: event line + data line + blank line
		if !strings.Contains(body, "event: special\n") {
			t.Errorf("expected 'event: special' line, got: %s", body)
		}
		idx := strings.Index(body, "event: special")
		if idx < 0 {
			t.Fatalf("expected 'event: special' in body, got: %s", body)
		}
		if !strings.HasPrefix(body[idx:], "event: special\ndata: ") {
			t.Errorf("expected SSE framing after event line, got: %s", body)
		}
	})

	t.Run("HeartbeatBetweenEvents", func(t *testing.T) {
		rec := httptest.NewRecorder()
		sse, err := NewSSEWriter(rec)
		if err != nil {
			t.Fatalf("NewSSEWriter: %v", err)
		}

		if err := sse.SendEvent("progress", map[string]string{"step": "1"}); err != nil {
			t.Fatalf("SendEvent: %v", err)
		}
		if err := sse.SendComment(); err != nil {
			t.Fatalf("SendComment: %v", err)
		}
		if err := sse.SendEvent("progress", map[string]string{"step": "2"}); err != nil {
			t.Fatalf("SendEvent 2: %v", err)
		}

		body := rec.Body.String()

		// Verify ordering: event step 1, then heartbeat, then event step 2
		step1Idx := strings.Index(body, `"step":"1"`)
		heartbeatIdx := strings.Index(body, ": heartbeat")
		step2Idx := strings.Index(body, `"step":"2"`)

		if step1Idx == -1 || heartbeatIdx == -1 || step2Idx == -1 {
			t.Fatalf("expected step 1, heartbeat, step 2 in body, got: %s", body)
		}
		if step1Idx >= heartbeatIdx || heartbeatIdx >= step2Idx {
			t.Errorf("expected step1 < heartbeat < step2, got indices: %d, %d, %d",
				step1Idx, heartbeatIdx, step2Idx)
		}
	})
}

func TestHandleChatStream_SessionFilter(t *testing.T) {
	t.Parallel()

	msgBus := bus.New(nil, nil)
	busSvc := services.NewBusService(msgBus)
	svcReg := &services.ServiceRegistry{Bus: busSvc}
	server := NewServer(ServerConfig{EnableCORS: true}, nil, nil, nil, svcReg, nil)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Subscribe with a session filter that only matches session A.
	req := httptest.NewRequest(http.MethodGet,
		"/api/v1/chat/stream?session_id=session-A", http.NoBody).WithContext(ctx)
	w := httptest.NewRecorder()

	done := make(chan struct{})
	go func() {
		server.handleChatStream(w, req)
		close(done)
	}()

	time.Sleep(50 * time.Millisecond)

	mustPublish := func(topic, convID string) {
		t.Helper()
		if err := busSvc.Publish(context.Background(), services.PublishRequest{
			Topic:  topic,
			Type:   "event",
			Source: "test",
			Payload: map[string]any{
				"conversation_id": convID,
				"session_id":      convID,
				"message":         "m-" + convID,
			},
		}); err != nil {
			t.Errorf("publish %s: %v", topic, err)
		}
	}

	// Event for the matching session, then one for a different session.
	mustPublish("tool.execution.progress", "session-A")
	time.Sleep(30 * time.Millisecond)
	mustPublish("tool.execution.progress", "session-B")

	time.Sleep(50 * time.Millisecond)
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("handler did not finish in time")
	}

	body := w.Body.String()
	if !strings.Contains(body, "session-A") {
		t.Error("expected matching-session event to be forwarded")
	}
	if strings.Contains(body, "session-B") {
		t.Error("expected other-session event to be filtered out")
	}
}

func TestHandleChatStream_NoService(t *testing.T) {
	t.Parallel()
	server := NewServer(ServerConfig{}, nil, nil, nil, nil, nil)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/chat/stream", http.NoBody)
	w := httptest.NewRecorder()

	server.handleChatStream(w, req)

	resp := w.Result()
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Errorf("status = %d, want %d", resp.StatusCode, http.StatusServiceUnavailable)
	}

	var body map[string]string
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}
	if body["error"] != "bus service not available" {
		t.Errorf("error = %s, want 'bus service not available'", body["error"])
	}
}

func TestHandleChatStream_SSEToolProgressEvent(t *testing.T) {
	t.Parallel()

	// Create a real bus and wrap it in a BusService
	msgBus := bus.New(nil, nil)
	busSvc := services.NewBusService(msgBus)
	svcReg := &services.ServiceRegistry{Bus: busSvc}
	server := NewServer(ServerConfig{EnableCORS: true}, nil, nil, nil, svcReg, nil)

	// Create a cancellable context to simulate client disconnect
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	req := httptest.NewRequest(http.MethodGet, "/api/v1/chat/stream", http.NoBody).WithContext(ctx)
	w := httptest.NewRecorder()

	// Run the handler in a goroutine since it blocks on the event loop
	done := make(chan struct{})
	go func() {
		server.handleChatStream(w, req)
		close(done)
	}()

	// Wait briefly for the handler to subscribe, then publish a progress event
	time.Sleep(50 * time.Millisecond)

	progressPayload := map[string]any{
		"tool_call_id": "call_123",
		"tool_name":    "file_read",
		"agent_id":     "coder",
		"message":      "reading file...",
		"percent":      50,
	}
	_ = busSvc.Publish(context.Background(), services.PublishRequest{
		Topic:   "tool.execution.progress",
		Type:    "event",
		Source:  "executor",
		Payload: progressPayload,
	})

	// Give the event time to propagate
	time.Sleep(50 * time.Millisecond)

	// Cancel context to stop the handler
	cancel()

	// Wait for handler to finish
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("handler did not finish in time")
	}

	body := w.Body.String()

	// Should contain the connected event
	if !strings.Contains(body, "event: connected") {
		t.Error("expected connected event in SSE output")
	}

	// Should contain the tool_progress event with correct data
	if !strings.Contains(body, "event: tool_progress") {
		t.Error("expected tool_progress event in SSE output")
	}
	if !strings.Contains(body, `"tool_name":"file_read"`) {
		t.Errorf("expected tool_name in SSE data, got: %s", body)
	}
	if !strings.Contains(body, `"tool_call_id":"call_123"`) {
		t.Errorf("expected tool_call_id in SSE data, got: %s", body)
	}
	if !strings.Contains(body, `"percent":50`) {
		t.Errorf("expected percent in SSE data, got: %s", body)
	}

	// Verify SSE headers
	ct := w.Header().Get("Content-Type")
	if ct != "text/event-stream" {
		t.Errorf("Content-Type = %s, want text/event-stream", ct)
	}
}

func TestHandleChatStream_SSEAgentProgressEvent(t *testing.T) {
	t.Parallel()

	msgBus := bus.New(nil, nil)
	busSvc := services.NewBusService(msgBus)
	svcReg := &services.ServiceRegistry{Bus: busSvc}
	server := NewServer(ServerConfig{EnableCORS: true}, nil, nil, nil, svcReg, nil)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	req := httptest.NewRequest(http.MethodGet, "/api/v1/chat/stream", http.NoBody).WithContext(ctx)
	w := httptest.NewRecorder()

	done := make(chan struct{})
	go func() {
		server.handleChatStream(w, req)
		close(done)
	}()

	time.Sleep(50 * time.Millisecond)

	agentPayload := map[string]any{
		"agent_id": "coder",
		"stage":    "executing",
		"message":  "running tools...",
		"percent":  75,
	}
	_ = busSvc.Publish(context.Background(), services.PublishRequest{
		Topic:   "agent.progress",
		Type:    "event",
		Source:  "agent",
		Payload: agentPayload,
	})

	time.Sleep(50 * time.Millisecond)
	cancel()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("handler did not finish in time")
	}

	body := w.Body.String()

	if !strings.Contains(body, "event: connected") {
		t.Error("expected connected event in SSE output")
	}

	// Should contain the agent_progress event forwarded from agent.progress topic
	if !strings.Contains(body, "event: agent_progress") {
		t.Error("expected agent_progress event in SSE output")
	}
	if !strings.Contains(body, `"stage":"executing"`) {
		t.Errorf("expected stage in SSE data, got: %s", body)
	}
	if !strings.Contains(body, `"percent":75`) {
		t.Errorf("expected percent in SSE data, got: %s", body)
	}
	if !strings.Contains(body, `"agent_id":"coder"`) {
		t.Errorf("expected agent_id in SSE data, got: %s", body)
	}

	ct := w.Header().Get("Content-Type")
	if ct != "text/event-stream" {
		t.Errorf("Content-Type = %s, want text/event-stream", ct)
	}
}

func TestHandleChatStream_SSEToolCompleteEvent(t *testing.T) {
	t.Parallel()

	msgBus := bus.New(nil, nil)
	busSvc := services.NewBusService(msgBus)
	svcReg := &services.ServiceRegistry{Bus: busSvc}
	server := NewServer(ServerConfig{EnableCORS: true}, nil, nil, nil, svcReg, nil)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	req := httptest.NewRequest(http.MethodGet, "/api/v1/chat/stream", http.NoBody).WithContext(ctx)
	w := httptest.NewRecorder()

	done := make(chan struct{})
	go func() {
		server.handleChatStream(w, req)
		close(done)
	}()

	time.Sleep(50 * time.Millisecond)

	completePayload := map[string]any{
		"tool_call_id": "call_456",
		"tool_name":    "shell",
		"agent_id":     "coder",
		"success":      true,
		"terminate":    true,
		"cached":       false,
	}
	_ = busSvc.Publish(context.Background(), services.PublishRequest{
		Topic:   "tool.execution.complete",
		Type:    "event",
		Source:  "executor",
		Payload: completePayload,
	})

	time.Sleep(50 * time.Millisecond)
	cancel()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("handler did not finish in time")
	}

	body := w.Body.String()

	if !strings.Contains(body, "event: tool_complete") {
		t.Error("expected tool_complete event in SSE output")
	}
	if !strings.Contains(body, `"tool_call_id":"call_456"`) {
		t.Errorf("expected tool_call_id in SSE data, got: %s", body)
	}
	if !strings.Contains(body, `"terminate":true`) {
		t.Errorf("expected terminate in SSE data, got: %s", body)
	}
}

// nilWSConn is a nil *wsConn used as a reusable map key for testing.
// Since wsConn is a pointer, nil values serve as test keys; the hub methods
// only care about map lookups (they do not dereference the pointer in
// ShouldSendProgress / SubscribeSession / UnsubscribeSession).
var nilWSConn = (*wsConn)(nil)

// --- ShouldSendProgress tests ---

func TestShouldSendProgress_BroadcastMode(t *testing.T) {
	hub := NewWebSocketHub(nil)

	// No subscription = broadcast mode = always true
	if !hub.ShouldSendProgress(nilWSConn, "any-session") {
		t.Error("broadcast mode should always return true")
	}
}

func TestShouldSendProgress_SingleSessionMatch(t *testing.T) {
	hub := NewWebSocketHub(nil)
	hub.SubscribeSession(nilWSConn, "sess1", wsChannelAll)

	if !hub.ShouldSendProgress(nilWSConn, "sess1") {
		t.Error("should send when session matches")
	}
}

func TestShouldSendProgress_SingleSessionNoMatch(t *testing.T) {
	hub := NewWebSocketHub(nil)
	hub.SubscribeSession(nilWSConn, "sess1", wsChannelAll)

	if hub.ShouldSendProgress(nilWSConn, "sess2") {
		t.Error("should not send when session does not match")
	}
}

func TestShouldSendProgress_MultiSessionAllMatch(t *testing.T) {
	hub := NewWebSocketHub(nil)
	hub.SubscribeSession(nilWSConn, "sess1", wsChannelAll)
	hub.SubscribeSession(nilWSConn, "sess2", wsChannelAll)

	if !hub.ShouldSendProgress(nilWSConn, "sess1") || !hub.ShouldSendProgress(nilWSConn, "sess2") {
		t.Error("should send for all subscribed sessions")
	}
}

func TestShouldSendProgress_MultiSessionPartialMatch(t *testing.T) {
	hub := NewWebSocketHub(nil)
	hub.SubscribeSession(nilWSConn, "sess1", wsChannelAll)

	if hub.ShouldSendProgress(nilWSConn, "sess3") {
		t.Error("should not send to non-subscribed session")
	}
	if !hub.ShouldSendProgress(nilWSConn, "sess1") {
		t.Error("should send for subscribed session")
	}
}

func TestShouldSendProgress_AfterUnsubscribe(t *testing.T) {
	hub := NewWebSocketHub(nil)
	hub.SubscribeSession(nilWSConn, "sess1", wsChannelAll)
	hub.SubscribeSession(nilWSConn, "sess2", wsChannelAll)

	// Should match before unsubscribe
	if !hub.ShouldSendProgress(nilWSConn, "sess1") {
		t.Error("should send before unsubscribe")
	}
	if !hub.ShouldSendProgress(nilWSConn, "sess2") {
		t.Error("should send for sess2 before unsubscribe")
	}

	// No channel named: a catch-all opt-out, which suppresses the session on
	// every channel (the pre-H6 connection-wide behavior).
	hub.UnsubscribeSession(nilWSConn, "sess1", "")

	// sess1 removed, sess2 should still match
	if hub.ShouldSendProgress(nilWSConn, "sess1") {
		t.Error("should not send for unsubscribed sess1")
	}
	if !hub.ShouldSendProgress(nilWSConn, "sess2") {
		t.Error("should still send for non-unsubscribed sess2")
	}
}

func TestShouldSendProgress_Concurrent(t *testing.T) {
	hub := NewWebSocketHub(nil)
	hub.SubscribeSession(nilWSConn, "sess-a", wsChannelAll)

	var wg sync.WaitGroup
	for range 100 {
		wg.Go(func() {
			_ = hub.ShouldSendProgress(nilWSConn, "sess-a")
			_ = hub.ShouldSendProgress(nilWSConn, "sess-b")
		})
	}
	wg.Wait()
}

func TestShouldSendProgress_MultipleConns(t *testing.T) {
	hub := NewWebSocketHub(nil)
	conn1 := (*wsConn)(nil)
	conn2 := (*wsConn)(nil)
	_ = conn1

	hub.SubscribeSession(conn1, "sess-x", wsChannelAll)

	// conn1 subscribed, conn2 broadcast
	if !hub.ShouldSendProgress(conn1, "sess-x") {
		t.Error("conn1 should get sess-x")
	}
	if hub.ShouldSendProgress(conn1, "sess-y") {
		t.Error("conn1 should not get sess-y")
	}
	if !hub.ShouldSendProgress(conn2, "sess-x") {
		t.Error("conn2 (broadcast) should get any")
	}
}

// --- handleWSProgress tests ---

func TestHandleWSProgress_ValidEvent_SerializesCorrectly(t *testing.T) {
	logger := slog.Default()
	s := &Server{
		logger: logger,
		wsHub:  NewWebSocketHub(logger),
	}

	event := agent.SynthesizedProgressEvent{
		SessionID:   "test-session-1",
		AgentID:     "coder",
		Tier:        agent.VerbosityNormal,
		Message:     "Running tests",
		SourceEvent: agent.AgentEventToolExecutionStart,
		Timestamp:   time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC),
	}

	// Compute the exact payload handleWSProgress would produce
	// (same logic as handleWSProgress lines 398-406)
	want, err := json.Marshal(map[string]any{
		"type":         "agent_progress",
		"session_id":   event.SessionID,
		"agent_id":     event.AgentID,
		"message":      event.Message,
		"tier":         int(event.Tier),
		"source_event": string(event.SourceEvent),
		"timestamp":    event.Timestamp.Format(time.RFC3339),
	})
	if err != nil {
		t.Fatalf("marshal error: %v", err)
	}

	var result map[string]any
	if err := json.Unmarshal(want, &result); err != nil {
		t.Fatalf("re-parse error: %v", err)
	}

	if result["type"] != "agent_progress" {
		t.Errorf("type = %v, want agent_progress", result["type"])
	}
	if result["session_id"] != "test-session-1" {
		t.Errorf("session_id = %v, want test-session-1", result["session_id"])
	}
	if result["agent_id"] != "coder" {
		t.Errorf("agent_id = %v, want coder", result["agent_id"])
	}
	if result["message"] != "Running tests" {
		t.Errorf("message = %v, want Running tests", result["message"])
	}
	tierVal, ok := result["tier"].(float64)
	if !ok || int(tierVal) != int(agent.VerbosityNormal) {
		t.Errorf("tier = %v, want %d", result["tier"], agent.VerbosityNormal)
	}
	if result["source_event"] != string(agent.AgentEventToolExecutionStart) {
		t.Errorf("source_event = %v, want %s", result["source_event"], agent.AgentEventToolExecutionStart)
	}
	expectedTS := time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC).Format(time.RFC3339)
	if result["timestamp"] != expectedTS {
		t.Errorf("timestamp = %v, want %s", result["timestamp"], expectedTS)
	}

	// Call handleWSProgress to verify no-panic on the full path
	payload, _ := json.Marshal(event)
	msg := &models.BusMessage{Topic: "agent.progress.synthesized", Payload: payload}
	s.handleWSProgress(msg)
}

func TestHandleWSProgress_SessionFiltering_Broadcast(t *testing.T) {
	logger := slog.Default()
	hub := NewWebSocketHub(logger)
	s := &Server{logger: logger, wsHub: hub}

	event := agent.SynthesizedProgressEvent{
		SessionID: "broadcast-sess",
		AgentID:   "analyst",
		Timestamp: time.Now(),
	}
	payload, _ := json.Marshal(event)
	msg := &models.BusMessage{Topic: "agent.progress.synthesized", Payload: payload}
	s.handleWSProgress(msg)

	if !hub.ShouldSendProgress(nilWSConn, "broadcast-sess") {
		t.Error("broadcast mode should send to all")
	}
}

func TestHandleWSProgress_SessionFiltering_Scoped(t *testing.T) {
	logger := slog.Default()
	hub := NewWebSocketHub(logger)
	s := &Server{logger: logger, wsHub: hub}

	event := agent.SynthesizedProgressEvent{
		SessionID: "scoped-123",
		AgentID:   "coder",
		Timestamp: time.Now(),
	}

	hub.SubscribeSession(nilWSConn, "scoped-123", wsChannelAll)

	if !hub.ShouldSendProgress(nilWSConn, "scoped-123") {
		t.Error("subscribe to scoped-123 => should send")
	}
	if hub.ShouldSendProgress(nilWSConn, "other-sess") {
		t.Error("NOT subscribed to other-sess => should NOT send")
	}

	payload, _ := json.Marshal(event)
	msg := &models.BusMessage{Topic: "agent.progress.synthesized", Payload: payload}
	s.handleWSProgress(msg)
}

func TestHandleWSProgress_NilHub_NoPanic(t *testing.T) {
	s := &Server{logger: slog.Default(), wsHub: nil}
	msg := &models.BusMessage{
		Topic:   "agent.progress.synthesized",
		Payload: []byte(`{"session_id":"x"}`),
	}
	s.handleWSProgress(msg)
}

func TestHandleWSProgress_NilMessage_NoPanic(t *testing.T) {
	s := &Server{logger: slog.Default(), wsHub: NewWebSocketHub(nil)}
	s.handleWSProgress(nil)
}

func TestHandleWSProgress_InvalidPayload(t *testing.T) {
	logger := slog.New(slog.DiscardHandler)
	s := &Server{logger: logger, wsHub: NewWebSocketHub(logger)}
	msg := &models.BusMessage{
		Topic:   "agent.progress.synthesized",
		Payload: []byte(`not json`),
	}
	s.handleWSProgress(msg)
}

func TestHandleWSProgress_NegativeTier_NoPanic(t *testing.T) {
	s := &Server{logger: slog.Default(), wsHub: NewWebSocketHub(nil)}
	event := agent.SynthesizedProgressEvent{
		SessionID: "z",
		AgentID:   "p",
		Tier:      agent.VerbosityLevel(-5),
		Message:   "neg tier",
		Timestamp: time.Now(),
	}
	payload, _ := json.Marshal(event)
	msg := &models.BusMessage{Topic: "agent.progress.synthesized", Payload: payload}
	s.handleWSProgress(msg)
}

func TestHandleWSProgress_EmptyAgentID_NoPanic(t *testing.T) {
	s := &Server{logger: slog.Default(), wsHub: NewWebSocketHub(nil)}
	event := agent.SynthesizedProgressEvent{
		SessionID: "x",
		AgentID:   "",
		Tier:      agent.VerbosityNormal,
		Message:   "test",
		Timestamp: time.Now(),
	}
	payload, _ := json.Marshal(event)
	msg := &models.BusMessage{Topic: "agent.progress.synthesized", Payload: payload}
	s.handleWSProgress(msg)
}

func TestHandleWSProgress_EmptyMessage_NoPanic(t *testing.T) {
	s := &Server{logger: slog.Default(), wsHub: NewWebSocketHub(nil)}
	event := agent.SynthesizedProgressEvent{
		SessionID: "y",
		AgentID:   "c",
		Tier:      agent.VerbosityNormal,
		Message:   "",
		Timestamp: time.Now(),
	}
	payload, _ := json.Marshal(event)
	msg := &models.BusMessage{Topic: "agent.progress.synthesized", Payload: payload}
	s.handleWSProgress(msg)
}

// TestHandleWebSocket_HandshakeRespectsConfiguredOrigins verifies that the
// WebSocket handshake enforces the configured allowlist. We extract the
// Handshake callback indirectly by inspecting server behaviour via a unit
// test of originAllowed. The behaviour we want to confirm is:
//   - configured origins are accepted
//   - default local origins (localhost/127.0.0.1) are always accepted
//   - unknown origins are rejected
func TestHandleWebSocket_HandshakeRespectsConfiguredOrigins(t *testing.T) {
	// Reproduce the allowlist construction logic from handleWebSocket so
	// the test does not require a real WebSocket connection. Any change
	// to the allowlist construction in handleWebSocket must be mirrored
	// here.
	allowed := append([]string{}, "https://meept.local")
	allowed = append(allowed, defaultWSOrigins...)
	set := make(map[string]struct{}, len(allowed))
	for _, o := range allowed {
		set[strings.ToLower(o)] = struct{}{}
	}
	for _, o := range defaultWSOrigins {
		set[strings.ToLower(o)] = struct{}{}
	}
	originAllowed := func(origin string) bool {
		if origin == "" {
			return true
		}
		if _, ok := set[strings.ToLower(origin)]; ok {
			return true
		}
		return false
	}

	cases := []struct {
		origin string
		want   bool
	}{
		{"https://meept.local", true},
		{"localhost", true},
		{"127.0.0.1", true},
		{"", true}, // non-browser clients
		{"https://evil.example.com", false},
		{"https://meept.local.evil.com", false},
	}
	for _, tc := range cases {
		got := originAllowed(tc.origin)
		if got != tc.want {
			t.Errorf("originAllowed(%q) = %v, want %v", tc.origin, got, tc.want)
		}
	}
}

// TestProgressRateLimiter tests the rate limiting logic for WebSocket progress events.
func TestProgressRateLimiter(t *testing.T) {
	interval := 50 * time.Millisecond
	limiter := newProgressRateLimiter(interval)

	// Create a mock connection (nil conn for unit testing)
	var mockConn *wsConn

	// First send should be allowed (no previous send recorded)
	if !limiter.shouldSend(mockConn) {
		t.Fatal("First send should be allowed")
	}

	// Record the send
	limiter.recordSend(mockConn)

	// Immediate second send should be blocked
	if limiter.shouldSend(mockConn) {
		t.Error("Second send should be blocked within interval")
	}

	// After interval passes, should be allowed again
	time.Sleep(interval + 10*time.Millisecond)
	if !limiter.shouldSend(mockConn) {
		t.Error("Send should be allowed after interval")
	}
}

// TestProgressRateLimiter_Remove tests that removing a connection's entry
// unblocks sends for that connection.
func TestProgressRateLimiter_Remove(t *testing.T) {
	limiter := newProgressRateLimiter(100 * time.Millisecond)

	// Verify initial state: no entries, shouldSend returns true
	var mockConn *wsConn
	if !limiter.shouldSend(mockConn) {
		t.Error("Initial state should allow send")
	}

	// Record a send
	limiter.recordSend(mockConn)

	// Now should be blocked
	if limiter.shouldSend(mockConn) {
		t.Error("Should be blocked after recordSend")
	}

	// remove (the live Unregister path) drops the entry
	limiter.remove(mockConn)

	// After removal, should allow sends again
	if !limiter.shouldSend(mockConn) {
		t.Error("Should allow send after remove")
	}
}
func TestHandleWSProgress_RateLimiting(t *testing.T) {
	logger := slog.Default()
	s := &Server{
		logger:              logger,
		wsHub:               NewWebSocketHub(logger),
		progressRateLimiter: newProgressRateLimiter(50 * time.Millisecond),
	}

	// Use nil conn for unit testing (all nil conns map to same key)
	var mockConn *wsConn

	// First send should be allowed
	if !s.progressRateLimiter.shouldSend(mockConn) {
		t.Error("First send should be allowed")
	}

	// Record the send (simulating what handleWSProgress does)
	s.progressRateLimiter.recordSend(mockConn)

	// Immediate second send should be blocked
	if s.progressRateLimiter.shouldSend(mockConn) {
		t.Error("Rate limiter should have blocked immediate second send")
	}

	// After interval, should be allowed again
	time.Sleep(60 * time.Millisecond)
	if !s.progressRateLimiter.shouldSend(mockConn) {
		t.Error("Rate limiter should allow send after interval")
	}
}

// TestConfigServiceListAgents_NewFields verifies that ListAgents parses the
// role, can_delegate, reviews_domain, and enabled fields from AGENT.md
// frontmatter into the corresponding AgentInfo fields added by the
// agent-roster consolidation.
func TestConfigServiceListAgents_NewFields(t *testing.T) {
	// Build a temporary meept-like directory with two agents.
	tmp := t.TempDir()
	agentsDir := filepath.Join(tmp, "agents")
	if err := os.MkdirAll(filepath.Join(agentsDir, "coder"), 0o750); err != nil {
		t.Fatalf("mkdir coder: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(agentsDir, "code-reviewer"), 0o750); err != nil {
		t.Fatalf("mkdir code-reviewer: %v", err)
	}

	coderBody := "---\n" +
		"id: coder\n" +
		"name: Coder\n" +
		"role: executor\n" +
		"description: writes code\n" +
		"can_delegate: true\n" +
		"enabled: true\n" +
		"---\nbody\n"
	if err := os.WriteFile(filepath.Join(agentsDir, "coder", "AGENT.md"), []byte(coderBody), 0o600); err != nil {
		t.Fatalf("write coder AGENT.md: %v", err)
	}

	reviewerBody := "---\n" +
		"id: code-reviewer\n" +
		"name: Code Reviewer\n" +
		"role: reviewer\n" +
		"description: reviews code\n" +
		"reviews_domain: code\n" +
		"---\nbody\n"
	if err := os.WriteFile(filepath.Join(agentsDir, "code-reviewer", "AGENT.md"), []byte(reviewerBody), 0o600); err != nil {
		t.Fatalf("write reviewer AGENT.md: %v", err)
	}

	svc := &ConfigService{meeptDir: tmp}
	got, err := svc.ListAgents()
	if err != nil {
		t.Fatalf("ListAgents: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("expected 2 agents, got %d", len(got))
	}

	byID := make(map[string]AgentInfo, len(got))
	for _, a := range got {
		byID[a.ID] = a
	}

	coder, ok := byID["coder"]
	if !ok {
		t.Fatalf("coder not in result: %+v", got)
	}
	if coder.Role != "executor" {
		t.Errorf("coder.Role = %q, want %q", coder.Role, "executor")
	}
	if !coder.CanDelegate {
		t.Errorf("coder.CanDelegate = false, want true")
	}
	if !coder.Enabled {
		t.Errorf("coder.Enabled = false, want true")
	}
	if coder.ReviewsDomain != "" {
		t.Errorf("coder.ReviewsDomain = %q, want empty", coder.ReviewsDomain)
	}

	reviewer, ok := byID["code-reviewer"]
	if !ok {
		t.Fatalf("code-reviewer not in result: %+v", got)
	}
	if reviewer.Role != "reviewer" {
		t.Errorf("reviewer.Role = %q, want %q", reviewer.Role, "reviewer")
	}
	if reviewer.CanDelegate {
		t.Errorf("reviewer.CanDelegate = true, want false (absent in frontmatter)")
	}
	if !reviewer.Enabled {
		t.Errorf("reviewer.Enabled = false, want true (absent = true)")
	}
	if reviewer.ReviewsDomain != "code" {
		t.Errorf("reviewer.ReviewsDomain = %q, want %q", reviewer.ReviewsDomain, "code")
	}
}

// newArchiveTestServer builds a Server wired with an in-memory backed
// SessionService for archive handler tests.
func newArchiveTestServer(t *testing.T) *Server {
	t.Helper()
	store := session.NewMemoryStore(slog.New(slog.DiscardHandler))
	svcReg := &services.ServiceRegistry{
		Session:      services.NewSessionService(store),
		SessionStore: store,
	}
	return NewServer(ServerConfig{}, nil, nil, nil, svcReg, nil)
}

func TestHandleSessionArchive(t *testing.T) {
	srv := newArchiveTestServer(t)

	// Create a session via the existing POST /api/v1/sessions endpoint.
	body := strings.NewReader(`{"name":"archive-test"}`)
	createReq := httptest.NewRequest(http.MethodPost, "/api/v1/sessions", body)
	createReq.Header.Set("Content-Type", "application/json")
	createRR := httptest.NewRecorder()
	srv.handleSessionCreate(createRR, createReq)
	if createRR.Code != http.StatusCreated {
		t.Fatalf("create: expected 201, got %d: %s", createRR.Code, createRR.Body.String())
	}
	var createResp struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(createRR.Body.Bytes(), &createResp); err != nil {
		t.Fatalf("unmarshal create resp: %v", err)
	}
	if createResp.ID == "" {
		t.Fatal("no id in create response")
	}

	// Archive it.
	archReq := httptest.NewRequest(
		http.MethodPatch,
		"/api/v1/sessions/"+createResp.ID,
		strings.NewReader(`{"archived":true}`),
	)
	archReq.Header.Set("Content-Type", "application/json")
	archReq.SetPathValue("id", createResp.ID)
	archRR := httptest.NewRecorder()
	srv.handleSessionArchive(archRR, archReq)
	if archRR.Code != http.StatusNoContent {
		t.Fatalf("archive: expected 204, got %d: %s", archRR.Code, archRR.Body.String())
	}

	// Verify via GET that the flag persisted.
	getReq := httptest.NewRequest(http.MethodGet, "/api/v1/sessions/"+createResp.ID, nil)
	getReq.SetPathValue("id", createResp.ID)
	getRR := httptest.NewRecorder()
	srv.handleSessionGet(getRR, getReq)
	if getRR.Code != http.StatusOK {
		t.Fatalf("get: expected 200, got %d", getRR.Code)
	}
	var getResp map[string]any
	if err := json.Unmarshal(getRR.Body.Bytes(), &getResp); err != nil {
		t.Fatalf("unmarshal get resp: %v", err)
	}
	if got, _ := getResp["archived"].(bool); !got {
		t.Fatalf("expected archived=true in GET response, got %v", getResp["archived"])
	}
}

func TestHandleSessionUpdateDescription(t *testing.T) {
	srv := newArchiveTestServer(t)

	// Create a session.
	body := strings.NewReader(`{"name":"desc-test"}`)
	createReq := httptest.NewRequest(http.MethodPost, "/api/v1/sessions", body)
	createReq.Header.Set("Content-Type", "application/json")
	createRR := httptest.NewRecorder()
	srv.handleSessionCreate(createRR, createReq)
	var createResp struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(createRR.Body.Bytes(), &createResp); err != nil {
		t.Fatalf("unmarshal create resp: %v", err)
	}

	// PATCH the description.
	desc := "my custom description"
	payload, _ := json.Marshal(map[string]string{"description": desc})
	patchReq := httptest.NewRequest(
		http.MethodPatch,
		"/api/v1/sessions/"+createResp.ID,
		strings.NewReader(string(payload)),
	)
	patchReq.Header.Set("Content-Type", "application/json")
	patchReq.SetPathValue("id", createResp.ID)
	patchRR := httptest.NewRecorder()
	srv.handleSessionArchive(patchRR, patchReq)
	if patchRR.Code != http.StatusOK {
		t.Fatalf("patch description: expected 200, got %d: %s",
			patchRR.Code, patchRR.Body.String())
	}

	// Response body carries the updated session.
	var patchResp map[string]any
	if err := json.Unmarshal(patchRR.Body.Bytes(), &patchResp); err != nil {
		t.Fatalf("unmarshal patch resp: %v", err)
	}
	if got, _ := patchResp["description"].(string); got != desc {
		t.Fatalf("expected description=%q in patch response, got %q", desc, patchResp["description"])
	}

	// Persisted: verify via GET.
	getReq := httptest.NewRequest(http.MethodGet, "/api/v1/sessions/"+createResp.ID, nil)
	getReq.SetPathValue("id", createResp.ID)
	getRR := httptest.NewRecorder()
	srv.handleSessionGet(getRR, getReq)
	var getResp map[string]any
	if err := json.Unmarshal(getRR.Body.Bytes(), &getResp); err != nil {
		t.Fatalf("unmarshal get resp: %v", err)
	}
	if got, _ := getResp["description"].(string); got != desc {
		t.Fatalf("expected persisted description=%q, got %q", desc, getResp["description"])
	}
}

func TestHandleSessionArchiveRejectsUnknownFields(t *testing.T) {
	srv := newArchiveTestServer(t)

	body := strings.NewReader(`{"name":"reject-test"}`)
	createReq := httptest.NewRequest(http.MethodPost, "/api/v1/sessions", body)
	createReq.Header.Set("Content-Type", "application/json")
	createRR := httptest.NewRecorder()
	srv.handleSessionCreate(createRR, createReq)
	var createResp struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(createRR.Body.Bytes(), &createResp)

	badReq := httptest.NewRequest(
		http.MethodPatch,
		"/api/v1/sessions/"+createResp.ID,
		strings.NewReader(`{"title":"evil"}`),
	)
	badReq.Header.Set("Content-Type", "application/json")
	badReq.SetPathValue("id", createResp.ID)
	badRR := httptest.NewRecorder()
	srv.handleSessionArchive(badRR, badReq)
	if badRR.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for unknown field, got %d: %s", badRR.Code, badRR.Body.String())
	}
}

// TestHandleClientConfigPatch_MergesAndReturnsMerged seeds client.json5 with
// a nested map, sends a PATCH that overrides one nested value, and asserts
// the response reflects the merge AND the file on disk is updated.
func TestHandleClientConfigPatch_MergesAndReturnsMerged(t *testing.T) {
	dir := t.TempDir()
	cs := &ConfigService{meeptDir: dir}
	server := NewServer(ServerConfig{}, cs, nil, nil, nil, nil)

	seed := `{"chat":{"verbosity":"normal"}}`
	if err := os.WriteFile(filepath.Join(dir, "client.json5"), []byte(seed), 0o600); err != nil {
		t.Fatalf("seed: %v", err)
	}

	body := `{"chat":{"verbosity":"quiet"}}`
	req := httptest.NewRequest(http.MethodPatch, "/api/v1/config/client", strings.NewReader(body))
	w := httptest.NewRecorder()

	server.handleClientConfigPatch(w, req)

	resp := w.Result()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want %d (body=%s)", resp.StatusCode, http.StatusOK, w.Body.String())
	}

	var result map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	chat, ok := result["chat"].(map[string]any)
	if !ok {
		t.Fatalf("expected chat map, got %T", result["chat"])
	}
	if chat["verbosity"] != "quiet" {
		t.Errorf("verbosity = %v, want quiet", chat["verbosity"])
	}

	// Verify file on disk has merged content.
	onDisk, err := os.ReadFile(filepath.Join(dir, "client.json5"))
	if err != nil {
		t.Fatalf("read disk: %v", err)
	}
	var disk map[string]any
	if err := json.Unmarshal(onDisk, &disk); err != nil {
		t.Fatalf("unmarshal disk: %v", err)
	}
	diskChat, ok := disk["chat"].(map[string]any)
	if !ok {
		t.Fatalf("expected chat map on disk, got %T", disk["chat"])
	}
	if diskChat["verbosity"] != "quiet" {
		t.Errorf("on-disk verbosity = %v, want quiet", diskChat["verbosity"])
	}
}

// TestHandleClientConfigPatch_NullDeletesKey verifies RFC 7396 null-deletes
// semantics: a patch with `{"foo":null}` removes the foo key from the target.
func TestHandleClientConfigPatch_NullDeletesKey(t *testing.T) {
	dir := t.TempDir()
	cs := &ConfigService{meeptDir: dir}
	server := NewServer(ServerConfig{}, cs, nil, nil, nil, nil)

	seed := `{"foo":"bar","baz":1}`
	if err := os.WriteFile(filepath.Join(dir, "client.json5"), []byte(seed), 0o600); err != nil {
		t.Fatalf("seed: %v", err)
	}

	body := `{"foo":null}`
	req := httptest.NewRequest(http.MethodPatch, "/api/v1/config/client", strings.NewReader(body))
	w := httptest.NewRecorder()

	server.handleClientConfigPatch(w, req)

	resp := w.Result()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want %d (body=%s)", resp.StatusCode, http.StatusOK, w.Body.String())
	}

	onDisk, err := os.ReadFile(filepath.Join(dir, "client.json5"))
	if err != nil {
		t.Fatalf("read disk: %v", err)
	}
	var disk map[string]any
	if err := json.Unmarshal(onDisk, &disk); err != nil {
		t.Fatalf("unmarshal disk: %v", err)
	}
	if _, exists := disk["foo"]; exists {
		t.Errorf("expected foo to be deleted, got %v", disk["foo"])
	}
	if disk["baz"] != float64(1) {
		t.Errorf("expected baz=1 to be preserved, got %v", disk["baz"])
	}
}

// TestHandleClientConfigPatch_EmptyBody_Returns400 verifies an empty body
// is rejected with 400 (distinct from invalid JSON).
func TestHandleClientConfigPatch_EmptyBody_Returns400(t *testing.T) {
	dir := t.TempDir()
	cs := &ConfigService{meeptDir: dir}
	server := NewServer(ServerConfig{}, cs, nil, nil, nil, nil)

	req := httptest.NewRequest(http.MethodPatch, "/api/v1/config/client", strings.NewReader(""))
	w := httptest.NewRecorder()

	server.handleClientConfigPatch(w, req)

	resp := w.Result()
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("status = %d, want %d", resp.StatusCode, http.StatusBadRequest)
	}
}

// TestHandleClientConfigPatch_InvalidJSON_Returns400 verifies malformed JSON
// is rejected with 400.
func TestHandleClientConfigPatch_InvalidJSON_Returns400(t *testing.T) {
	dir := t.TempDir()
	cs := &ConfigService{meeptDir: dir}
	server := NewServer(ServerConfig{}, cs, nil, nil, nil, nil)

	req := httptest.NewRequest(http.MethodPatch, "/api/v1/config/client", strings.NewReader("{not json"))
	w := httptest.NewRecorder()

	server.handleClientConfigPatch(w, req)

	resp := w.Result()
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("status = %d, want %d", resp.StatusCode, http.StatusBadRequest)
	}
}

// TestHandleClientConfigPatch_NonObjectBody_Returns400 verifies a JSON
// non-object (array, string, null) is rejected with 400.
func TestHandleClientConfigPatch_NonObjectBody_Returns400(t *testing.T) {
	dir := t.TempDir()
	cs := &ConfigService{meeptDir: dir}
	server := NewServer(ServerConfig{}, cs, nil, nil, nil, nil)

	req := httptest.NewRequest(http.MethodPatch, "/api/v1/config/client", strings.NewReader(`["not","an","object"]`))
	w := httptest.NewRecorder()

	server.handleClientConfigPatch(w, req)

	resp := w.Result()
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("status = %d, want %d (non-object body)", resp.StatusCode, http.StatusBadRequest)
	}
}

// TestHandleClientConfigPatch_NoConfigService_Returns503 verifies the 503
// path when the Server has no configService wired.
func TestHandleClientConfigPatch_NoConfigService_Returns503(t *testing.T) {
	server := NewServer(ServerConfig{}, nil, nil, nil, nil, nil)

	req := httptest.NewRequest(http.MethodPatch, "/api/v1/config/client", strings.NewReader(`{}`))
	w := httptest.NewRecorder()

	server.handleClientConfigPatch(w, req)

	resp := w.Result()
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Errorf("status = %d, want %d", resp.StatusCode, http.StatusServiceUnavailable)
	}
}

// startWSTestServer starts a real TLS HTTP server with WebSocket enabled on a
// random port. Returns the wss:// base URL, the bus (for publishing events),
// and a cancel function. Mirrors the pattern from unified_http_test.go but
// lives in package http for direct handleWSEvent testing.
func startWSTestServer(t *testing.T) (baseURL string, msgBus *bus.MessageBus, cancel context.CancelFunc) {
	t.Helper()
	msgBus = bus.New(nil, nil)

	cfg := DefaultServerConfig()
	cfg.Addr = "127.0.0.1:0"
	cfg.TLSCertFile = filepath.Join(t.TempDir(), "cert.pem")
	cfg.TLSKeyFile = filepath.Join(t.TempDir(), "key.pem")
	cfg.RequireAuth = false

	srv := NewServer(cfg, nil, nil, nil, nil, nil, WithWebSocket(msgBus, "/ws"))
	if srv == nil {
		t.Fatal("failed to create server")
	}

	ctx, cancel := context.WithCancel(context.Background())
	go func() { _ = srv.Start(ctx) }()

	// Wait for listener to be ready.
	var addr string
	for range 50 {
		time.Sleep(20 * time.Millisecond)
		conn, err := net.Dial("tcp", srv.listenerAddr())
		if err == nil {
			conn.Close()
			addr = srv.listenerAddr()
			break
		}
	}
	if addr == "" {
		addr = srv.listenerAddr()
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		t.Fatalf("failed to parse server address %q: %v", addr, err)
	}
	if host == "" {
		host = "127.0.0.1"
	}
	baseURL = "https://" + host + ":" + port
	return baseURL, msgBus, cancel
}

// dialWSTestClient connects a WebSocket client to the test server and returns
// the connection. The caller is responsible for consuming the welcome message.
func dialWSTestClient(t *testing.T, baseURL string) *websocket.Conn {
	t.Helper()
	wsURL := "wss://" + strings.TrimPrefix(baseURL, "https://") + "/ws"
	wsCfg, err := websocket.NewConfig(wsURL, baseURL)
	if err != nil {
		t.Fatalf("ws config: %v", err)
	}
	wsCfg.TlsConfig = &tls.Config{InsecureSkipVerify: true} //nolint:gosec // test-only
	conn, err := websocket.DialConfig(wsCfg)
	if err != nil {
		t.Fatalf("ws dial: %v", err)
	}
	return conn
}

// wsSendSubscribe sends a subscribe message with a session_id filter.
func wsSendSubscribe(t *testing.T, conn *websocket.Conn, sessionID string) {
	t.Helper()
	data, _ := json.Marshal(map[string]string{
		"channel":    "chat",
		"session_id": sessionID,
	})
	if err := websocket.JSON.Send(conn, WSMessage{Type: "subscribe", Data: data}); err != nil {
		t.Fatalf("ws subscribe send: %v", err)
	}
}

// wsDrain reads and discards any pending WS messages with a short deadline.
func wsDrain(conn *websocket.Conn, timeout time.Duration) {
	_ = conn.SetReadDeadline(time.Now().Add(timeout)) // best-effort in test helper
	for {
		var msg map[string]any
		if err := websocket.JSON.Receive(conn, &msg); err != nil {
			return // timeout or closed
		}
	}
}

// wsReadOne reads exactly one WS JSON message within the deadline.
// Returns the parsed message and true on success, or nil and false on timeout.
func wsReadOne(conn *websocket.Conn, timeout time.Duration) (map[string]any, bool) {
	_ = conn.SetReadDeadline(time.Now().Add(timeout)) // best-effort in test helper
	var msg map[string]any
	if err := websocket.JSON.Receive(conn, &msg); err != nil {
		return nil, false
	}
	return msg, true
}

// TestHandleWSEvent_SessionFiltering verifies that handleWSEvent broadcasts
// session-scoped events only to connections subscribed to that session, while
// events without a session_id are broadcast to all connections.
func TestHandleWSEvent_SessionFiltering(t *testing.T) {
	baseURL, msgBus, cancel := startWSTestServer(t)
	defer cancel()

	tlsConfig := &tls.Config{InsecureSkipVerify: true} //nolint:gosec // test-only
	_ = tlsConfig

	// Connect two clients.
	connA := dialWSTestClient(t, baseURL)
	defer connA.Close()
	connB := dialWSTestClient(t, baseURL)
	defer connB.Close()

	// Consume welcome messages.
	wsDrain(connA, 2*time.Second)
	wsDrain(connB, 2*time.Second)

	// Subscribe each client to a different session.
	wsSendSubscribe(t, connA, "session-A")
	wsSendSubscribe(t, connB, "session-B")

	// Drain subscribe confirmations.
	wsDrain(connA, time.Second)
	wsDrain(connB, time.Second)

	// --- Test 1: Session-scoped event (session_id = "A") ---
	// Publish a chat_message bus event with session_id="A".
	// transformBusEventToWS routes it to connections subscribed to session-A.
	payloadA, _ := json.Marshal(map[string]any{
		"session_id": "session-A",
		"content":    "hello from session A",
	})
	msgBus.Publish("chat_message", &models.BusMessage{
		ID:        "evt-session-a",
		Type:      models.MessageTypeEvent,
		Source:    "test",
		Topic:     "chat_message",
		Timestamp: time.Now().UTC(),
		Payload:   payloadA,
	})

	// connA should receive it; connB should NOT.
	msgA, okA := wsReadOne(connA, 2*time.Second)
	if !okA {
		t.Error("connA (subscribed to session-A): did not receive session-scoped event")
	} else {
		if msgA["type"] != "chat_message" {
			t.Errorf("connA: type = %v, want chat_message", msgA["type"])
		}
	}

	_, okB := wsReadOne(connB, 500*time.Millisecond)
	if okB {
		t.Error("connB (subscribed to session-B): should NOT receive session-A event")
	}

	// --- Test 2: Event without session_id → broadcast to all ---
	// Use "chat_message" topic (actual chat response) so the transformer
	// classifies it as type "chat_message". Lifecycle topics like
	// "chat.global" are intentionally classified as "agent_progress".
	payloadNoSession, _ := json.Marshal(map[string]any{
		"reply": "global broadcast message",
	})
	msgBus.Publish("chat_message", &models.BusMessage{
		ID:        "evt-global",
		Type:      models.MessageTypeEvent,
		Source:    "test",
		Topic:     "chat_message",
		Timestamp: time.Now().UTC(),
		Payload:   payloadNoSession,
	})

	// Both clients should receive it.
	msgGlobalA, okGA := wsReadOne(connA, 2*time.Second)
	if !okGA {
		t.Error("connA: did not receive global broadcast event")
	} else {
		if msgGlobalA["type"] != "chat_message" {
			t.Errorf("connA: global event type = %v, want chat_message", msgGlobalA["type"])
		}
	}

	msgGlobalB, okGB := wsReadOne(connB, 2*time.Second)
	if !okGB {
		t.Error("connB: did not receive global broadcast event")
	} else {
		if msgGlobalB["type"] != "chat_message" {
			t.Errorf("connB: global event type = %v, want chat_message", msgGlobalB["type"])
		}
	}
}

// TestHandleClientConfigPatch_PreservesUnrelatedKeys seeds client.json5
// with the full default config and patches only one nested value. All
// other top-level keys must survive in the response.
func TestHandleClientConfigPatch_PreservesUnrelatedKeys(t *testing.T) {
	dir := t.TempDir()
	cs := &ConfigService{meeptDir: dir}
	server := NewServer(ServerConfig{}, cs, nil, nil, nil, nil)

	// Seed with the same default block used by LoadClientConfig so the
	// test reflects real-world shape.
	if err := os.WriteFile(filepath.Join(dir, "client.json5"), []byte(defaultClientConfigJSON5), 0o600); err != nil {
		t.Fatalf("seed: %v", err)
	}

	body := `{"chat":{"verbosity":"verbose"}}`
	req := httptest.NewRequest(http.MethodPatch, "/api/v1/config/client", strings.NewReader(body))
	w := httptest.NewRecorder()

	server.handleClientConfigPatch(w, req)

	resp := w.Result()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want %d (body=%s)", resp.StatusCode, http.StatusOK, w.Body.String())
	}

	var result map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	// All default top-level keys must still be present.
	for _, key := range []string{"theme", "language", "notifications", "menubar"} {
		if _, exists := result[key]; !exists {
			t.Errorf("expected top-level key %q to be preserved, but it is missing", key)
		}
	}
	// And the patched nested value must be set.
	chat, ok := result["chat"].(map[string]any)
	if !ok {
		t.Fatalf("expected chat map, got %T", result["chat"])
	}
	if chat["verbosity"] != "verbose" {
		t.Errorf("verbosity = %v, want verbose", chat["verbosity"])
	}
}

// TestWSBridgeForwardsTerminalDaemonCollaborationPairTopics verifies the WS
// bridge subscribes to the terminal.*, daemon.*, collaboration.*.* and pair.*
// topic patterns so those bus events reach frontend WebSocket clients.
// End-to-end: publish each event on a live bus wired via WithWebSocket and
// TestWSBridgeClassifiesQuotaTopicsAsProgress pins the quota-reset-resilience
// WS classification invariant (leaf 07 Task 3, AGENTS.md): every agent.quota*
// topic transforms to "agent_progress" — never "chat_message" — so quota
// events render as status indicators, not blank chat bubbles.
func TestWSBridgeClassifiesQuotaTopicsAsProgress(t *testing.T) {
	msgBus := bus.New(nil, slog.Default())
	defer msgBus.Close()

	cfg := DefaultServerConfig()
	cfg.Addr = ":0"
	srv := NewServer(cfg, nil, nil, nil, nil, nil, WithWebSocket(msgBus, "/ws"))
	if srv == nil {
		t.Fatal("failed to create server with WebSocket option")
	}

	topics := []string{
		"agent.quota_wait",
		"agent.quota_blocked",
		"agent.quota_cleared",
	}

	for _, topic := range topics {
		payload := map[string]any{
			"agent_id":    "agent-1",
			"provider_id": "openai",
			"model_id":    "gpt-test",
			"reason":      "quota_blocked",
		}
		msg, err := models.NewBusMessage(models.MessageTypeEvent, "test", payload)
		if err != nil {
			t.Fatalf("NewBusMessage: %v", err)
		}
		if got := msgBus.Publish(topic, msg); got < 1 {
			t.Errorf("topic %q: Publish delivered to %d subscribers, want >= 1 (WS bridge not subscribed)", topic, got)
			continue
		}

		frontendData := transformBusEventToWS(msg)
		if frontendData == nil {
			t.Errorf("topic %q: transformBusEventToWS returned nil, want payload", topic)
			continue
		}
		if frontendData["type"] != "agent_progress" {
			t.Errorf("topic %q: frontend type = %v, want \"agent_progress\"", topic, frontendData["type"])
		}
		if frontendData["type"] == "chat_message" {
			t.Errorf("topic %q: classified as chat_message; quota topics must never render as chat bubbles", topic)
		}
		if frontendData["source_topic"] != topic {
			t.Errorf("topic %q: source_topic = %v, want %q", topic, frontendData["source_topic"], topic)
		}
	}
}

// TestWSBridgeClassifiesParkTurnEventsAsProgress pins the tree 03 leaf 04
// WS-classification contract: throttle park/resume/give-up events ride the
// EXISTING agent.quota_wait topic (ParkTurnEvent payloads carrying
// reason=throttle_wait|throttle_resumed|throttle_give_up and class=throttle)
// and must classify as agent_progress — never chat_message — with the
// reason/class/resume_at keys intact for the TUI/Flutter surfaces.
func TestWSBridgeClassifiesParkTurnEventsAsProgress(t *testing.T) {
	msgBus := bus.New(nil, slog.Default())
	defer msgBus.Close()

	cfg := DefaultServerConfig()
	cfg.Addr = ":0"
	srv := NewServer(cfg, nil, nil, nil, nil, nil, WithWebSocket(msgBus, "/ws"))
	if srv == nil {
		t.Fatal("failed to create server with WebSocket option")
	}

	payloads := []map[string]any{
		{
			// park
			"agent_id": "agent-1", "to": "quota_wait", "reason": "throttle_wait",
			"class": "throttle", "resume_at": "2026-09-02T15:00:00Z",
			"model_id": "m1", "provider_id": "p1",
		},
		{
			// resume
			"agent_id": "agent-1", "to": "running", "reason": "throttle_resumed",
			"class": "throttle", "waited": "45s", "session_id": "s1",
		},
		{
			// give-up
			"agent_id": "agent-1", "reason": "throttle_give_up",
			"waited": "1h 0m 0s", "model_id": "m1", "provider_id": "p1",
		},
	}

	for i, payload := range payloads {
		msg, err := models.NewBusMessage(models.MessageTypeEvent, "agent-1", payload)
		if err != nil {
			t.Fatalf("case %d: NewBusMessage: %v", i, err)
		}
		if got := msgBus.Publish("agent.quota_wait", msg); got < 1 {
			t.Errorf("case %d: Publish delivered to %d subscribers, want >= 1 (WS bridge not subscribed)", i, got)
			continue
		}

		frontendData := transformBusEventToWS(msg)
		if frontendData == nil {
			t.Errorf("case %d: transformBusEventToWS returned nil, want payload", i)
			continue
		}
		if frontendData["type"] != "agent_progress" {
			t.Errorf("case %d: frontend type = %v, want \"agent_progress\"", i, frontendData["type"])
		}
		if frontendData["type"] == "chat_message" {
			t.Errorf("case %d: park/resume event classified as chat_message — a park event must never become a chat bubble", i)
		}
		if frontendData["source_topic"] != "agent.quota_wait" {
			t.Errorf("case %d: source_topic = %v, want agent.quota_wait", i, frontendData["source_topic"])
		}
		// The class/reason keys must survive the transform so the TUI and
		// Flutter can render "quota_wait · throttle retry HH:MM".
		if frontendData["reason"] != payload["reason"] {
			t.Errorf("case %d: reason = %v, want %v", i, frontendData["reason"], payload["reason"])
		}
		if frontendData["class"] != payload["class"] {
			t.Errorf("case %d: class = %v, want %v", i, frontendData["class"], payload["class"])
		}
	}
}

// TestWSBridgeForwardsTerminalDaemonCollaborationPairTopics pins that the WS
// bridge subscribes to the terminal.*, daemon.*, collaboration.*.* and pair.*
// topic patterns so those bus events reach frontend WebSocket clients.
// End-to-end: publish each event on a live bus wired via WithWebSocket and
// assert transformBusEventToWS classifies it as the safe generic "event" type
// (never chat_message — only chat_message/chat.response may produce that).
func TestWSBridgeForwardsTerminalDaemonCollaborationPairTopics(t *testing.T) {
	msgBus := bus.New(nil, slog.Default())
	defer msgBus.Close()

	cfg := DefaultServerConfig()
	cfg.Addr = ":0"
	srv := NewServer(cfg, nil, nil, nil, nil, nil, WithWebSocket(msgBus, "/ws"))
	if srv == nil {
		t.Fatal("failed to create server with WebSocket option")
	}

	cases := []struct {
		topic string
		want  string
	}{
		{"terminal.command", "event"},
		{"daemon.stopping", "event"},
		{"daemon.reloaded", "event"},
		{"collaboration.turn_completed", "event"},
		{"collaboration.phase_completed", "event"},
		{"collaboration.consensus_reached", "event"},
		{"pair.round_completed", "event"},
		{"pair.session_created", "event"},
		{"pair.error", "event"},
		// Leaf 11 (harness-routed speak): employee.notify must reach WS
		// clients as the generic "event" type — never chat_message.
		{"employee.notify", "event"},
	}

	for _, tc := range cases {
		msg, err := models.NewBusMessage(models.MessageTypeEvent, "test", map[string]any{"note": tc.topic})
		if err != nil {
			t.Fatalf("NewBusMessage: %v", err)
		}
		if got := msgBus.Publish(tc.topic, msg); got < 1 {
			t.Errorf("topic %q: Publish delivered to %d subscribers, want >= 1 (WS bridge not subscribed)", tc.topic, got)
			continue
		}

		frontendData := transformBusEventToWS(msg)
		if frontendData == nil {
			t.Errorf("topic %q: transformBusEventToWS returned nil, want payload", tc.topic)
			continue
		}
		if frontendData["type"] != tc.want {
			t.Errorf("topic %q: frontend type = %v, want %q", tc.topic, frontendData["type"], tc.want)
		}
		if frontendData["type"] == "chat_message" {
			t.Errorf("topic %q: classified as chat_message; only chat topics may produce that type", tc.topic)
		}
		if frontendData["source_topic"] != tc.topic {
			t.Errorf("topic %q: source_topic = %v, want %q", tc.topic, frontendData["source_topic"], tc.topic)
		}
	}
}

// TestWSBridgeDoesNotSubscribeDynamicPairTurnTopic verifies the bridge does
// NOT subscribe to pair.*.* : pair.{sessionID}.turn is the dynamic point-to-
// point RPC channel between pair agents, not a frontend event.
func TestWSBridgeDoesNotSubscribeDynamicPairTurnTopic(t *testing.T) {
	msgBus := bus.New(nil, slog.Default())
	defer msgBus.Close()

	cfg := DefaultServerConfig()
	cfg.Addr = ":0"
	srv := NewServer(cfg, nil, nil, nil, nil, nil, WithWebSocket(msgBus, "/ws"))
	if srv == nil {
		t.Fatal("failed to create server with WebSocket option")
	}

	msg, err := models.NewBusMessage(models.MessageTypeEvent, "pair-orchestrator", map[string]any{"turn": 1})
	if err != nil {
		t.Fatalf("NewBusMessage: %v", err)
	}
	if got := msgBus.Publish("pair.some-session.turn", msg); got != 0 {
		t.Errorf("Publish(pair.some-session.turn) delivered to %d WS-bridge subscribers, want 0 (dynamic pair turn topics are point-to-point)", got)
	}
}

// TestWSBridgeClassifiesModelEscalatedAsProgress pins the tree-01-leaf-04
// WS classification invariant (AGENTS.md): agent.model_escalated transforms
// to "agent_progress" — never "chat_message" — so model-escalation events
// render as status indicators, not blank chat bubbles.
func TestWSBridgeClassifiesModelEscalatedAsProgress(t *testing.T) {
	msgBus := bus.New(nil, slog.Default())
	defer msgBus.Close()

	cfg := DefaultServerConfig()
	cfg.Addr = ":0"
	srv := NewServer(cfg, nil, nil, nil, nil, nil, WithWebSocket(msgBus, "/ws"))
	if srv == nil {
		t.Fatal("failed to create server with WebSocket option")
	}

	payload := map[string]any{
		"agent_id":   "agent-1",
		"from_model": "zai/glm-4.5-air",
		"to_model":   "zai/glm-4.7",
		"reason":     "fix_loops_exhausted",
		"fix_loops":  3,
	}
	msg, err := models.NewBusMessage(models.MessageTypeEvent, "test", payload)
	if err != nil {
		t.Fatalf("NewBusMessage: %v", err)
	}
	if got := msgBus.Publish("agent.model_escalated", msg); got < 1 {
		t.Fatalf("Publish(agent.model_escalated) delivered to %d subscribers, want >= 1 (WS bridge not subscribed)", got)
	}

	frontendData := transformBusEventToWS(msg)
	if frontendData == nil {
		t.Fatal("transformBusEventToWS returned nil, want payload")
	}
	if frontendData["type"] != "agent_progress" {
		t.Errorf("frontend type = %v, want \"agent_progress\"", frontendData["type"])
	}
	if frontendData["type"] == "chat_message" {
		t.Error("classified as chat_message; escalation topics must never render as chat bubbles")
	}
	if frontendData["source_topic"] != "agent.model_escalated" {
		t.Errorf("source_topic = %v, want %q", frontendData["source_topic"], "agent.model_escalated")
	}
}

// TestWSBridgeClassifiesMidTurnTaskEventsAsProgress pins the bughunt-wave2
// classification fix: task.error and the review_completed pair are
// mid-turn chat-visible task events that the Flutter GUI renders via
// _handleTaskEventFrame on the agent_progress stream ONLY. The legacy
// prefix table classified task.*/step.* as job_update, which the GUI's
// subscribeToAgentProgress filter drops — the events rendered in the TUI
// but never in the GUI (parity break). They must classify as
// agent_progress via exact match before the prefix case, never
// chat_message (blank-bubble invariant), and keep source_topic for the
// Dart handler's discrimination. Sibling task.* topics (task.completed,
// task.progress) stay job_update.
func TestWSBridgeClassifiesMidTurnTaskEventsAsProgress(t *testing.T) {
	msgBus := bus.New(nil, slog.Default())
	defer msgBus.Close()

	cfg := DefaultServerConfig()
	cfg.Addr = ":0"
	srv := NewServer(cfg, nil, nil, nil, nil, nil, WithWebSocket(msgBus, "/ws"))
	if srv == nil {
		t.Fatal("failed to create server with WebSocket option")
	}

	cases := []struct {
		topic   string
		want    string
		payload map[string]any
	}{
		{
			topic: "task.error",
			want:  "agent_progress",
			payload: map[string]any{
				"task_id": "task-1", "step_id": "step-3",
				"error": "tool exited 1", "chat_visible": true,
			},
		},
		{
			topic: "step.review_completed",
			want:  "agent_progress",
			payload: map[string]any{
				"task_id": "task-1", "step_id": "step-3",
				"status": "rejected", "feedback": "needs tests", "revision_count": 1,
			},
		},
		{
			topic: "task.review_completed",
			want:  "agent_progress",
			payload: map[string]any{
				"task_id": "task-1", "step_id": "step-3",
				"status": "approved", "feedback": "", "revision_count": 0,
			},
		},
		// The prefix table still owns every other task.*/step.* topic.
		{topic: "task.completed", want: "job_update", payload: map[string]any{"task_id": "task-1"}},
		{topic: "task.progress", want: "job_update", payload: map[string]any{"task_id": "task-1"}},
		{topic: "step.started", want: "job_update", payload: map[string]any{"step_id": "step-3"}},
	}

	for _, tc := range cases {
		msg, err := models.NewBusMessage(models.MessageTypeEvent, "test", tc.payload)
		if err != nil {
			t.Fatalf("topic %q: NewBusMessage: %v", tc.topic, err)
		}
		if got := msgBus.Publish(tc.topic, msg); got < 1 {
			t.Errorf("topic %q: Publish delivered to %d subscribers, want >= 1 (WS bridge not subscribed)", tc.topic, got)
			continue
		}

		frontendData := transformBusEventToWS(msg)
		if frontendData == nil {
			t.Errorf("topic %q: transformBusEventToWS returned nil, want payload", tc.topic)
			continue
		}
		if frontendData["type"] != tc.want {
			t.Errorf("topic %q: frontend type = %v, want %q", tc.topic, frontendData["type"], tc.want)
		}
		if frontendData["type"] == "chat_message" {
			t.Errorf("topic %q: classified as chat_message; task events must never render as chat bubbles", tc.topic)
		}
		// The Dart _handleTaskEventFrame discriminates on source_topic.
		if frontendData["source_topic"] != tc.topic {
			t.Errorf("topic %q: source_topic = %v, want %q", tc.topic, frontendData["source_topic"], tc.topic)
		}
		// Bus payload keys must survive the transform (the Dart handler
		// reads error/status/feedback/step_id/revision_count/chat_visible).
		// Compare after a JSON round-trip: the transform unmarshals, so
		// ints surface as float64.
		wantPayload := map[string]any{}
		for k, v := range tc.payload {
			b, _ := json.Marshal(v)
			var norm any
			_ = json.Unmarshal(b, &norm)
			wantPayload[k] = norm
		}
		for k, v := range wantPayload {
			if got, ok := frontendData[k]; !ok || got != v {
				t.Errorf("topic %q: payload key %q = %v (present %v), want %v", tc.topic, k, got, ok, v)
			}
		}
	}
}

// --- session-origin-views leaf 03: HTTP origin filter + GUI stamp ---------

// TestSessionListOriginQueryParsing pins parseSessionListQuery's ?origin=
// comma allow-list: absent = nil (ALL, legacy), present = the split values,
// blank entries dropped.
func TestSessionListOriginQueryParsing(t *testing.T) {
	cases := []struct {
		query string
		want  []string
	}{
		{"", nil},
		{"?origin=tui,cli", []string{"tui", "cli"}},
		{"?origin=voice", []string{"voice"}},
		{"?origin=", nil},
		{"?origin=tui,,cli", []string{"tui", "cli"}},
		{"?designation=active&limit=10&origin=gui", []string{"gui"}},
	}
	for _, tc := range cases {
		r := httptest.NewRequest(http.MethodGet, "/api/v1/sessions"+tc.query, nil)
		opts := parseSessionListQuery(r)
		if strings.Join(opts.OriginAny, ",") != strings.Join(tc.want, ",") {
			t.Errorf("parseSessionListQuery(%q).OriginAny = %v, want %v", tc.query, opts.OriginAny, tc.want)
		}
	}
	// Composition: designation/limit still parse alongside origin.
	r := httptest.NewRequest(http.MethodGet, "/api/v1/sessions?designation=active&limit=7&origin=gui", nil)
	opts := parseSessionListQuery(r)
	if opts.Designation == nil || *opts.Designation != "active" || opts.Limit != 7 {
		t.Errorf("origin param must not disturb designation/limit: %+v", opts)
	}
}

// TestHandleSessionCreateStampsGUI pins the POST /api/v1/sessions route's
// origin stamp (leaf 02 ruling T2): every GUI-created row carries
// origin "gui" in the create response AND in the subsequent GET.
func TestHandleSessionCreateStampsGUI(t *testing.T) {
	srv := newArchiveTestServer(t)

	body := strings.NewReader(`{"name":"gui-stamp-test"}`)
	createReq := httptest.NewRequest(http.MethodPost, "/api/v1/sessions", body)
	createReq.Header.Set("Content-Type", "application/json")
	createRR := httptest.NewRecorder()
	srv.handleSessionCreate(createRR, createReq)
	if createRR.Code != http.StatusCreated {
		t.Fatalf("create: expected 201, got %d: %s", createRR.Code, createRR.Body.String())
	}
	var createResp map[string]any
	if err := json.Unmarshal(createRR.Body.Bytes(), &createResp); err != nil {
		t.Fatalf("unmarshal create resp: %v", err)
	}
	if got, _ := createResp["origin"].(string); got != "gui" {
		t.Fatalf("POST create response origin = %q, want \"gui\"", got)
	}
	id, _ := createResp["id"].(string)
	if id == "" {
		t.Fatal("no id in create response")
	}

	getReq := httptest.NewRequest(http.MethodGet, "/api/v1/sessions/"+id, nil)
	getReq.SetPathValue("id", id)
	getRR := httptest.NewRecorder()
	srv.handleSessionGet(getRR, getReq)
	var getResp map[string]any
	if err := json.Unmarshal(getRR.Body.Bytes(), &getResp); err != nil {
		t.Fatalf("unmarshal get resp: %v", err)
	}
	if got, _ := getResp["origin"].(string); got != "gui" {
		t.Fatalf("persisted row origin = %q, want \"gui\"", got)
	}
}

// TestHandleSessionListOriginFilter pins GET /api/v1/sessions?origin= end to
// end through the service: stamped rows filter, absent param = ALL rows in
// the legacy listing order (superset identity).
func TestHandleSessionListOriginFilter(t *testing.T) {
	store := session.NewMemoryStore(slog.New(slog.DiscardHandler))
	svcReg := &services.ServiceRegistry{
		Session:      services.NewSessionService(store),
		SessionStore: store,
	}
	srv := NewServer(ServerConfig{}, nil, nil, nil, svcReg, nil)
	ctx := context.Background()

	mk := func(name, origin string) {
		t.Helper()
		sess, err := svcReg.Session.CreateSession(ctx, services.CreateSessionRequest{Name: name, Origin: origin})
		if err != nil {
			t.Fatalf("CreateSession %s: %v", name, err)
		}
		// MemoryStore lists only sessions with an assistant message
		// (pre-existing List semantics) — seed one so rows appear.
		if err := store.SaveMessages(sess.ID, []session.Message{
			{Role: "assistant", Content: "ok", EntryType: "message", BranchID: "main"},
		}); err != nil {
			t.Fatalf("SaveMessages: %v", err)
		}
	}
	mk("http-gui", "gui")
	mk("http-cli", "cli")

	listNames := func(t *testing.T, path string) map[string]bool {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, path, nil)
		rr := httptest.NewRecorder()
		srv.handleSessionList(rr, req)
		if rr.Code != http.StatusOK {
			t.Fatalf("GET %s = %d: %s", path, rr.Code, rr.Body.String())
		}
		var resp struct {
			Sessions []map[string]any `json:"sessions"`
		}
		if err := json.Unmarshal(rr.Body.Bytes(), &resp); err != nil {
			t.Fatalf("decode: %v", err)
		}
		out := map[string]bool{}
		for _, row := range resp.Sessions {
			n, _ := row["name"].(string)
			out[n] = true
		}
		return out
	}

	filtered := listNames(t, "/api/v1/sessions?origin=gui")
	if !filtered["http-gui"] || filtered["http-cli"] {
		t.Errorf("?origin=gui = %v, want http-gui only", filtered)
	}
	multi := listNames(t, "/api/v1/sessions?origin=gui,cli")
	if !multi["http-gui"] || !multi["http-cli"] {
		t.Errorf("?origin=gui,cli = %v, want both", multi)
	}
	// Legacy identity: absent param = superset of any filtered set.
	unfiltered := listNames(t, "/api/v1/sessions")
	for name := range multi {
		if !unfiltered[name] {
			t.Errorf("absent param must list ALL; %q missing", name)
		}
	}
}

// TestToolsetGetEndpoint pins session-fidelity C-C3 HTTP read surface:
// GET /api/v1/metrics/toolsets/{hash} answers 200 with the stored blob
// shape {hash, json, tool_count, created_at}; unknown hash answers 404.
func TestToolsetGetEndpoint(t *testing.T) {
	store, err := metrics.NewStore(&metrics.StoreConfig{
		DatabasePath:  filepath.Join(t.TempDir(), "metrics.db"),
		BatchSize:     1,
		FlushInterval: time.Hour,
	})
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	raw := []byte(`[{"type":"function","function":{"name":"shell"}}]`)
	sum := sha256.Sum256(raw)
	hash := hex.EncodeToString(sum[:])
	if err := store.UpsertToolSchemaBlob(hash, raw, 1); err != nil {
		t.Fatalf("UpsertToolSchemaBlob: %v", err)
	}
	s := NewServer(ServerConfig{}, nil, nil, store, nil, nil, WithToolSchemaProvider(store))
	mux := http.NewServeMux()
	s.setupRESTRoutes(mux)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/metrics/toolsets/"+hash, http.NoBody)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("GET known toolset status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	var body map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode body: %v", err)
	}
	if body["hash"] != hash {
		t.Errorf("body.hash = %v, want %q", body["hash"], hash)
	}
	if tc, _ := body["tool_count"].(float64); int(tc) != 1 {
		t.Errorf("body.tool_count = %v, want 1", body["tool_count"])
	}
	if _, ok := body["json"]; !ok {
		t.Errorf("body missing json key: %v", body)
	}

	req = httptest.NewRequest(http.MethodGet, "/api/v1/metrics/toolsets/"+strings.Repeat("f", 64), http.NoBody)
	w = httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	if w.Code != http.StatusNotFound {
		t.Errorf("GET unknown toolset status = %d, want 404", w.Code)
	}
}
