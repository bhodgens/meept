package http

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/agent"
	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/internal/metrics"
	"github.com/bhodgens/meept/internal/services"
	"github.com/bhodgens/meept/pkg/models"
	"golang.org/x/net/websocket"
)

// serverTypedPinKeys returns the sorted top-level JSON object keys of v.
func serverTypedPinKeys(t *testing.T, v any) []string {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal for key pin: %v", err)
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil {
		t.Fatalf("unmarshal for key pin: %v", err)
	}
	keys := make([]string, 0, len(obj))
	for k := range obj {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func serverTypedPinAssertKeys(t *testing.T, label string, got []string, want ...string) {
	t.Helper()
	sort.Strings(want)
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("%s keys = %v, want %v", label, got, want)
	}
}

// TestTypedPin_WSFrames pins the wire keys of the http.server seam: the WS
// relay envelope, the synthesized agent_progress frame, the enveloped
// subscribe-frame parse, and the status response bodies. These are the JSON
// shapes the Flutter client consumes; they must stay byte-compatible across
// the strictjson/typed-struct conversion.
func TestTypedPin_WSFrames(t *testing.T) {
	t.Run("relay_envelope", func(t *testing.T) {
		baseURL, msgBus, cancel := startWSTestServer(t)
		defer cancel()

		conn := dialWSTestClient(t, baseURL)
		defer conn.Close()
		wsDrain(conn, 2*time.Second) // welcome

		wsSendSubscribe(t, conn, "pin-relay")
		if msg, ok := wsReadOne(conn, 2*time.Second); !ok || msg["type"] != "subscribed" {
			t.Fatalf("subscribe ack: ok=%v msg=%v", ok, msg)
		}

		payload, _ := json.Marshal(map[string]any{
			"session_id": "pin-relay",
			"content":    "hi",
		})
		msgBus.Publish("chat_message", &models.BusMessage{
			ID: "pin-relay-1", Type: models.MessageTypeEvent, Source: "test",
			Topic:     "chat_message",
			Timestamp: time.Now().UTC(), Payload: payload,
		})

		frame, ok := wsReadOne(conn, 2*time.Second)
		if !ok {
			t.Fatal("no relay frame delivered")
		}
		serverTypedPinAssertKeys(t, "relay envelope", serverTypedPinKeys(t, frame), "type", "data")
		if frame["type"] != "chat_message" {
			t.Errorf("relay type = %v, want chat_message", frame["type"])
		}
		if _, ok := frame["data"].(map[string]any); !ok {
			t.Errorf("relay data is not an object: %T", frame["data"])
		}
	})

	t.Run("progress_frame", func(t *testing.T) {
		baseURL, msgBus, cancel := startWSTestServer(t)
		defer cancel()

		conn := dialWSTestClient(t, baseURL)
		defer conn.Close()
		wsDrain(conn, 2*time.Second) // welcome

		wsSendSubscribe(t, conn, "pin-progress")
		if msg, ok := wsReadOne(conn, 2*time.Second); !ok || msg["type"] != "subscribed" {
			t.Fatalf("subscribe ack: ok=%v msg=%v", ok, msg)
		}

		payload, _ := json.Marshal(agent.SynthesizedProgressEvent{
			SessionID:   "pin-progress",
			AgentID:     "agent-pin",
			Tier:        agent.VerbosityNormal,
			Message:     "pinning",
			SourceEvent: agent.AgentEventToolExecutionStart,
			Timestamp:   time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC),
		})
		msgBus.Publish("agent.progress.synthesized", &models.BusMessage{
			ID: "pin-progress-1", Type: models.MessageTypeEvent, Source: "test",
			Topic:     "agent.progress.synthesized",
			Timestamp: time.Now().UTC(), Payload: payload,
		})

		frame, ok := wsReadOne(conn, 2*time.Second)
		if !ok {
			t.Fatal("no agent_progress frame delivered")
		}
		serverTypedPinAssertKeys(t, "agent_progress frame", serverTypedPinKeys(t, frame),
			"type", "session_id", "agent_id", "message", "tier", "source_event", "timestamp")
		if frame["type"] != "agent_progress" {
			t.Errorf("type = %v, want agent_progress", frame["type"])
		}
		if frame["session_id"] != "pin-progress" || frame["agent_id"] != "agent-pin" || frame["message"] != "pinning" {
			t.Errorf("progress frame = %v", frame)
		}
		if tierVal, ok := frame["tier"].(float64); !ok || int(tierVal) != int(agent.VerbosityNormal) {
			t.Errorf("tier = %v, want %d", frame["tier"], agent.VerbosityNormal)
		}
		if frame["source_event"] != string(agent.AgentEventToolExecutionStart) {
			t.Errorf("source_event = %v, want %s", frame["source_event"], agent.AgentEventToolExecutionStart)
		}
		if frame["timestamp"] != time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC).Format(time.RFC3339) {
			t.Errorf("timestamp = %v", frame["timestamp"])
		}
	})

	t.Run("subscribe_parse", func(t *testing.T) {
		baseURL, msgBus, cancel := startWSTestServer(t)
		defer cancel()

		conn := dialWSTestClient(t, baseURL)
		defer conn.Close()
		wsDrain(conn, 2*time.Second) // welcome

		// Enveloped frame carrying an unknown extra key: default (Warn)
		// policy accepts it and extracts channel + session_id.
		if err := websocket.JSON.Send(conn, WSMessage{
			Type: "subscribe",
			Data: json.RawMessage(`{"channel":"chat","session_id":"pin-env","extra_field":1}`),
		}); err != nil {
			t.Fatalf("send enveloped subscribe: %v", err)
		}
		ack, ok := wsReadOne(conn, 2*time.Second)
		if !ok || ack["type"] != "subscribed" {
			t.Fatalf("enveloped subscribe ack: ok=%v msg=%v", ok, ack)
		}
		if data, ok := ack["data"].(map[string]any); !ok || data["channel"] != "chat" {
			t.Errorf("enveloped ack data = %v, want channel chat", ack["data"])
		}
		time.Sleep(100 * time.Millisecond)

		payload, _ := json.Marshal(map[string]any{"session_id": "pin-env", "content": "hi"})
		msgBus.Publish("chat_message", &models.BusMessage{
			ID: "pin-parse-1", Type: models.MessageTypeEvent, Source: "test",
			Topic:     "chat_message",
			Timestamp: time.Now().UTC(), Payload: payload,
		})
		if frame, ok := wsReadOne(conn, 2*time.Second); !ok || frame["type"] != "chat_message" {
			t.Fatalf("enveloped parse did not arm session filter: ok=%v msg=%v", ok, frame)
		}

		// Malformed data (a JSON string, not an object) is ignored: channel
		// falls back to "all" and no session filter is armed.
		if err := websocket.JSON.Send(conn, WSMessage{
			Type: "subscribe",
			Data: json.RawMessage(`"not-an-object"`),
		}); err != nil {
			t.Fatalf("send malformed subscribe: %v", err)
		}
		ack, ok = wsReadOne(conn, 2*time.Second)
		if !ok || ack["type"] != "subscribed" {
			t.Fatalf("malformed subscribe ack: ok=%v msg=%v", ok, ack)
		}
		if data, ok := ack["data"].(map[string]any); !ok || data["channel"] != wsChannelAll {
			t.Errorf("malformed ack data = %v, want channel %s", ack["data"], wsChannelAll)
		}

		// Flat Flutter frame still arms the filter (unchanged shape).
		wsSendSubscribe(t, conn, "pin-flat")
		ack, ok = wsReadOne(conn, 2*time.Second)
		if !ok || ack["type"] != "subscribed" {
			t.Fatalf("flat subscribe ack: ok=%v msg=%v", ok, ack)
		}
		time.Sleep(100 * time.Millisecond)
		payload, _ = json.Marshal(map[string]any{"session_id": "pin-flat", "content": "hi"})
		msgBus.Publish("chat_message", &models.BusMessage{
			ID: "pin-parse-2", Type: models.MessageTypeEvent, Source: "test",
			Topic:     "chat_message",
			Timestamp: time.Now().UTC(), Payload: payload,
		})
		if frame, ok := wsReadOne(conn, 2*time.Second); !ok || frame["type"] != "chat_message" {
			t.Fatalf("flat/typed parse did not arm session filter: ok=%v msg=%v", ok, frame)
		}
	})

	t.Run("status_daemon", func(t *testing.T) {
		t.Setenv("MEEPT_HOME", t.TempDir())
		mgr := llm.NewRuntimeManager(slog.Default())
		if err := mgr.RegisterConfig("prov-a", &llm.RuntimeConfig{
			Type:       llm.RuntimeLlamaCpp,
			ModelPath:  "/tmp/pin.gguf",
			ModelPaths: map[string]string{"m1": "/tmp/pin.gguf"},
			ModelKeys:  []string{"m1"},
		}, "http://127.0.0.1:18099"); err != nil {
			t.Fatalf("RegisterConfig: %v", err)
		}
		reg := &services.ServiceRegistry{Runtime: services.NewRuntimeService(mgr)}

		srv := NewServer(ServerConfig{},
			nil,
			&mockDaemonController{running: true, pid: 4242, uptime: time.Minute},
			nil, reg, nil)
		srv.BudgetStatusSnapshotGetter = func() llm.BudgetStatusSnapshot {
			return llm.BudgetStatusSnapshot{HourlyUsed: 1, WithinBudget: true}
		}

		req := httptest.NewRequest(http.MethodGet, "/api/v1/daemon/status", http.NoBody)
		w := httptest.NewRecorder()
		srv.handleDaemonStatus(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("daemon status: HTTP %d, want 200", w.Code)
		}

		var body map[string]any
		if err := json.NewDecoder(w.Body).Decode(&body); err != nil {
			t.Fatalf("decode daemon status: %v", err)
		}
		serverTypedPinAssertKeys(t, "daemon status", serverTypedPinKeys(t, body),
			"running", "pid", "uptime", "state", "runtimes", "budget")

		runtimes, ok := body["runtimes"].(map[string]any)
		if !ok {
			t.Fatalf("runtimes is not an object: %T", body["runtimes"])
		}
		rt, ok := runtimes["prov-a"].(map[string]any)
		if !ok {
			t.Fatalf("runtimes[prov-a] missing: %v", runtimes)
		}
		serverTypedPinAssertKeys(t, "runtime entry", serverTypedPinKeys(t, rt),
			"running", "healthy", "pid", "runtime")
		if rt["runtime"] != string(llm.RuntimeLlamaCpp) {
			t.Errorf("runtime = %v, want %s", rt["runtime"], llm.RuntimeLlamaCpp)
		}

		budget, ok := body["budget"].(map[string]any)
		if !ok {
			t.Fatalf("budget is not an object: %T", body["budget"])
		}
		serverTypedPinAssertKeys(t, "budget", serverTypedPinKeys(t, budget),
			"hourly_used", "hourly_remaining", "daily_used", "daily_remaining",
			"rpm_current", "rpm_limit", "daily_cost_used", "daily_cost_limit",
			"hourly_cost_used", "hourly_cost_limit", "per_task_cost",
			"per_session_cost", "per_task_budget", "per_session_budget",
			"within_budget", "within_cost_budget")
	})

	t.Run("status_agents", func(t *testing.T) {
		t.Setenv("MEEPT_HOME", t.TempDir())
		cs := &ConfigService{meeptDir: t.TempDir()}
		srv := NewServer(ServerConfig{}, cs, nil, nil, nil, nil)

		req := httptest.NewRequest(http.MethodGet, "/api/v1/config/agents", http.NoBody)
		w := httptest.NewRecorder()
		srv.handleListAgents(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("list agents: HTTP %d, want 200", w.Code)
		}

		var body map[string]any
		if err := json.NewDecoder(w.Body).Decode(&body); err != nil {
			t.Fatalf("decode agents: %v", err)
		}
		serverTypedPinAssertKeys(t, "agents response", serverTypedPinKeys(t, body), "agents", "count")
		if body["count"] != float64(0) {
			t.Errorf("count = %v, want 0", body["count"])
		}
		if _, ok := body["agents"].([]any); !ok {
			t.Errorf("agents is not an array: %T", body["agents"])
		}
	})

	t.Run("status_historical", func(t *testing.T) {
		t.Setenv("MEEPT_HOME", t.TempDir())
		metricsSvc := &mockMetricsService{
			historicalData: []metrics.MetricPoint{
				{Timestamp: time.Now(), Value: 100},
				{Timestamp: time.Now(), Value: 150},
			},
		}
		srv := NewServer(ServerConfig{}, nil, nil, metricsSvc, nil, nil)

		from := time.Now().Add(-24 * time.Hour).Format(time.RFC3339)
		to := time.Now().Format(time.RFC3339)
		req := httptest.NewRequest(http.MethodGet, "/api/v1/metrics/historical?from="+from+"&to="+to, http.NoBody)
		w := httptest.NewRecorder()
		srv.handleHistoricalMetrics(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("historical metrics: HTTP %d, want 200", w.Code)
		}

		var body map[string]any
		if err := json.NewDecoder(w.Body).Decode(&body); err != nil {
			t.Fatalf("decode historical: %v", err)
		}
		serverTypedPinAssertKeys(t, "historical response", serverTypedPinKeys(t, body), "points", "count")
		if body["count"] != float64(2) {
			t.Errorf("count = %v, want 2", body["count"])
		}
	})

	t.Run("status_live_metrics", func(t *testing.T) {
		t.Setenv("MEEPT_HOME", t.TempDir())
		snap := &metrics.LiveMetricsSnapshot{
			Timestamp:      time.Now(),
			RequestsPerSec: 100,
			TokenUsageRate: 5000,
			ActiveAgents:   2,
		}
		srv := NewServer(ServerConfig{}, nil, nil, &mockMetricsService{liveMetrics: snap}, nil, nil)

		req := httptest.NewRequest(http.MethodGet, "/api/v1/metrics/live", http.NoBody)
		w := httptest.NewRecorder()
		srv.handleLiveMetrics(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("live metrics: HTTP %d, want 200", w.Code)
		}

		var body map[string]any
		if err := json.NewDecoder(w.Body).Decode(&body); err != nil {
			t.Fatalf("decode live metrics: %v", err)
		}
		want := append([]string{"models", "agents", "totals"}, serverTypedPinKeys(t, snap)...)
		serverTypedPinAssertKeys(t, "live metrics response", serverTypedPinKeys(t, body), want...)
		if _, hasCache := body["cache"]; hasCache {
			t.Error("cache block present without ?session=")
		}

		// With ?session= the optional "cache" block is appended; no metrics
		// store exists in the temp home, so it degrades to an empty object.
		req = httptest.NewRequest(http.MethodGet, "/api/v1/metrics/live?session=pin-session", http.NoBody)
		w = httptest.NewRecorder()
		srv.handleLiveMetrics(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("live metrics with session: HTTP %d, want 200", w.Code)
		}
		body = nil
		if err := json.NewDecoder(w.Body).Decode(&body); err != nil {
			t.Fatalf("decode live metrics with session: %v", err)
		}
		want = append(want, "cache")
		serverTypedPinAssertKeys(t, "live metrics response with session", serverTypedPinKeys(t, body), want...)
		if cache, ok := body["cache"].(map[string]any); !ok || len(cache) != 0 {
			t.Errorf("cache block = %v, want empty object", body["cache"])
		}
	})
}
