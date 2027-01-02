package rpc

import (
	"context"
	"encoding/json"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/bhodgens/meept/internal/agent"
	"github.com/bhodgens/meept/internal/config"
)

// TestTypedPin_Reasoning pins the wire key set of reasoning.* RPC responses
// against the rpc.reasoning strict-seam conversion (leaf 01/02).
func TestTypedPin_Reasoning(t *testing.T) {
	ctx := context.Background()

	newPinRegistry := func(t *testing.T) *agent.AgentRegistry {
		t.Helper()
		registry := agent.NewAgentRegistry(agent.RegistryConfig{})
		if err := registry.RegisterSpec(&agent.AgentSpec{
			ID:   "pin-agent",
			Name: "Pin Agent",
			Role: agent.RoleExecutor,
		}); err != nil {
			t.Fatalf("RegisterSpec: %v", err)
		}
		return registry
	}

	t.Run("list_tiers", func(t *testing.T) {
		h := NewReasoningHandler(nil, nil, "", nil, "")
		res, err := h.handleListTiers(ctx, nil)
		if err != nil {
			t.Fatalf("handleListTiers: %v", err)
		}
		raw, err := json.Marshal(res)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		var env map[string]json.RawMessage
		if err := json.Unmarshal(raw, &env); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if got := sortedMapKeys(env); !reflect.DeepEqual(got, []string{"tiers"}) {
			t.Fatalf("envelope keys = %v, want [tiers]", got)
		}
		var tiers []map[string]json.RawMessage
		if err := json.Unmarshal(env["tiers"], &tiers); err != nil {
			t.Fatalf("unmarshal tiers: %v", err)
		}
		if len(tiers) == 0 {
			t.Fatal("no tiers returned")
		}
		want := []string{"default_budget", "description", "name"}
		if got := sortedMapKeys(tiers[0]); !reflect.DeepEqual(got, want) {
			t.Errorf("tier keys = %v, want %v", got, want)
		}
	})

	t.Run("get", func(t *testing.T) {
		h := NewReasoningHandler(newPinRegistry(t), nil, "", nil, "")
		res, err := h.handleGet(ctx, mustMarshal(t, map[string]any{"agent_id": "pin-agent"}))
		if err != nil {
			t.Fatalf("handleGet: %v", err)
		}
		want := []string{"agent_id", "effective_effort", "has_reasoning"}
		if got := pinKeys(t, res); !reflect.DeepEqual(got, want) {
			t.Errorf("keys = %v, want %v", got, want)
		}
	})

	t.Run("set", func(t *testing.T) {
		h := NewReasoningHandler(newPinRegistry(t), nil, "", nil, "")
		res, err := h.handleSet(ctx, mustMarshal(t, map[string]any{"agent_id": "pin-agent"}))
		if err != nil {
			t.Fatalf("handleSet: %v", err)
		}
		want := []string{"effective_effort", "ok"}
		if got := pinKeys(t, res); !reflect.DeepEqual(got, want) {
			t.Errorf("keys = %v, want %v", got, want)
		}
	})

	t.Run("list_agents", func(t *testing.T) {
		h := NewReasoningHandler(newPinRegistry(t), nil, "", nil, "")
		res, err := h.handleListAgents(ctx, nil)
		if err != nil {
			t.Fatalf("handleListAgents: %v", err)
		}
		raw, err := json.Marshal(res)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		var items []map[string]json.RawMessage
		if err := json.Unmarshal(raw, &items); err != nil {
			t.Fatalf("unmarshal list: %v", err)
		}
		if len(items) == 0 {
			t.Fatal("no agents returned")
		}
		want := []string{"agent_id", "effective_effort", "has_reasoning"}
		if got := sortedMapKeys(items[0]); !reflect.DeepEqual(got, want) {
			t.Errorf("agent keys = %v, want %v", got, want)
		}
	})

	t.Run("get_budgets_default", func(t *testing.T) {
		h := NewReasoningHandler(nil, nil, "", nil, "")
		res, err := h.handleGetBudgets(ctx, nil)
		if err != nil {
			t.Fatalf("handleGetBudgets: %v", err)
		}
		want := []string{"budgets", "source"}
		if got := pinKeys(t, res); !reflect.DeepEqual(got, want) {
			t.Errorf("keys = %v, want %v", got, want)
		}
		raw, _ := json.Marshal(res)
		var out struct {
			Source string `json:"source"`
		}
		_ = json.Unmarshal(raw, &out)
		if out.Source != "default" {
			t.Errorf("source = %q, want default", out.Source)
		}
	})

	t.Run("get_budgets_config", func(t *testing.T) {
		cfg := &config.Config{Reasoning: config.ReasoningGlobalConfig{Budgets: map[string]int{"low": 128}}}
		h := NewReasoningHandler(nil, cfg, "", nil, "")
		res, err := h.handleGetBudgets(ctx, nil)
		if err != nil {
			t.Fatalf("handleGetBudgets: %v", err)
		}
		want := []string{"budgets", "source"}
		if got := pinKeys(t, res); !reflect.DeepEqual(got, want) {
			t.Errorf("keys = %v, want %v", got, want)
		}
		raw, _ := json.Marshal(res)
		var out struct {
			Source string `json:"source"`
		}
		_ = json.Unmarshal(raw, &out)
		if out.Source != "config" {
			t.Errorf("source = %q, want config", out.Source)
		}
	})

	t.Run("set_budgets", func(t *testing.T) {
		cfg := &config.Config{}
		cfgPath := filepath.Join(t.TempDir(), "meept.json5")
		h := NewReasoningHandler(nil, cfg, cfgPath, nil, "")
		res, err := h.handleSetBudgets(ctx, json.RawMessage(`{"low":256}`))
		if err != nil {
			t.Fatalf("handleSetBudgets: %v", err)
		}
		want := []string{"budgets", "ok"}
		if got := pinKeys(t, res); !reflect.DeepEqual(got, want) {
			t.Errorf("keys = %v, want %v", got, want)
		}
	})

	modelsCfg := func() *config.ModelsConfig {
		return &config.ModelsConfig{
			Providers: map[string]config.Provider{
				"prov": {Models: map[string]config.Model{"m1": {}}},
			},
		}
	}

	t.Run("get_model_default", func(t *testing.T) {
		h := NewReasoningHandler(nil, nil, "", modelsCfg(), "")
		res, err := h.handleGetModelDefault(ctx, mustMarshal(t, map[string]any{"model_id": "prov/m1"}))
		if err != nil {
			t.Fatalf("handleGetModelDefault: %v", err)
		}
		want := []string{"default_reasoning", "model_id"}
		if got := pinKeys(t, res); !reflect.DeepEqual(got, want) {
			t.Errorf("keys = %v, want %v", got, want)
		}
		raw, _ := json.Marshal(res)
		var out map[string]json.RawMessage
		_ = json.Unmarshal(raw, &out)
		if string(out["default_reasoning"]) != "null" {
			t.Errorf("default_reasoning = %s, want null", out["default_reasoning"])
		}
	})

	t.Run("set_model_default", func(t *testing.T) {
		h := NewReasoningHandler(nil, nil, "", modelsCfg(), "")
		res, err := h.handleSetModelDefault(ctx, mustMarshal(t, map[string]any{"model_id": "prov/m1", "effort": "high"}))
		if err != nil {
			t.Fatalf("handleSetModelDefault: %v", err)
		}
		want := []string{"error", "ok"}
		if got := pinKeys(t, res); !reflect.DeepEqual(got, want) {
			t.Errorf("keys = %v, want %v", got, want)
		}
	})

	// session_set / session_clear need an instantiated agent loop to succeed;
	// both share reasoningSessionResult, whose wire keys are pinned directly.
	t.Run("session_result_shape", func(t *testing.T) {
		got := pinKeys(t, reasoningSessionResult{OK: true, SessionID: "s1", AgentID: "pin-agent"})
		want := []string{"agent_id", "ok", "session_id"}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("keys = %v, want %v", got, want)
		}
	})
}
