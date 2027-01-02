package rpc

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/strictjson"
	"github.com/bhodgens/meept/internal/task"
)

// surfaceCallRaw marshals a handler result and returns its top-level wire
// object (wire key -> raw value) for value assertions beside pinKeys.
func surfaceCallRaw(t *testing.T, v any) map[string]json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal response: %v", err)
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil || obj == nil {
		t.Fatalf("response is not a JSON object: %v (%s)", err, raw)
	}
	return obj
}

// surfaceDevHandler builds a DevHandler directly (no config-file load) with
// two models and the first one current.
func surfaceDevHandler() *DevHandler {
	return &DevHandler{
		modelsConfig: &config.ModelsConfig{
			Model:      "prov-a/m1",
			SmallModel: "prov-a/m2",
			Providers: map[string]config.Provider{
				"prov-a": {
					API:     "openai",
					Options: config.ProviderOptions{BaseURL: "http://127.0.0.1:1/v1"},
					Models: map[string]config.Model{
						"m1": {Name: "m1", Capabilities: []string{"tools"}, ContextLimit: 1000, MaxOutput: 100},
						"m2": {Name: "m2", ContextLimit: 500, MaxOutput: 50},
					},
				},
			},
		},
		modelsList: []modelEntry{
			{
				Index: 0, Provider: "prov-a", Model: "m1", FullName: "prov-a/m1",
				BaseURL: "http://127.0.0.1:1/v1", ContextLimit: 1000, MaxOutput: 100,
				Capabilities: []string{"tools"},
			},
			{
				Index: 1, Provider: "prov-a", Model: "m2", FullName: "prov-a/m2",
				BaseURL: "http://127.0.0.1:1/v1", ContextLimit: 500, MaxOutput: 50,
			},
		},
		currentIdx: 0,
	}
}

// TestTypedPin_Surfaces pins the wire key sets of the rpc.dev, rpc.queue and
// rpc.attention seams against the typed-seam conversion (leaf 01/04): every
// response struct must reproduce exactly the keys the pre-conversion map
// literals emitted. Key sets only — the assertion is on wire keys, never Go
// types.
func TestTypedPin_Surfaces(t *testing.T) {
	ctx := context.Background()

	t.Run("dev", func(t *testing.T) {
		h := surfaceDevHandler()

		t.Run("list_models", func(t *testing.T) {
			res, err := h.handleListModels(ctx, nil)
			if err != nil {
				t.Fatalf("dev.list_models: %v", err)
			}
			want := []string{"count", "current_model", "models"}
			if got := pinKeys(t, res); !reflect.DeepEqual(got, want) {
				t.Errorf("dev.list_models keys = %v, want %v", got, want)
			}
			obj := surfaceCallRaw(t, res)
			var models []map[string]json.RawMessage
			if err := json.Unmarshal(obj["models"], &models); err != nil || len(models) != 2 {
				t.Fatalf("models = %s, want two rows (err=%v)", obj["models"], err)
			}
			wantItem := []string{
				"base_url", "capabilities", "context_limit", "current", "full_name",
				"index", "max_output", "model", "provider",
			}
			if got := sortedMapKeys(models[0]); !reflect.DeepEqual(got, wantItem) {
				t.Errorf("dev.list_models item keys = %v, want %v", got, wantItem)
			}
			if string(obj["current_model"]) != `"prov-a/m1"` || string(obj["count"]) != "2" {
				t.Errorf("current_model/count = %s/%s, want \"prov-a/m1\"/2", obj["current_model"], obj["count"])
			}
		})

		t.Run("current_model", func(t *testing.T) {
			res, err := h.handleCurrentModel(ctx, nil)
			if err != nil {
				t.Fatalf("dev.current_model: %v", err)
			}
			want := []string{
				"base_url", "capabilities", "context_limit", "full_name",
				"index", "max_output", "model", "provider",
			}
			if got := pinKeys(t, res); !reflect.DeepEqual(got, want) {
				t.Errorf("dev.current_model keys = %v, want %v", got, want)
			}
		})

		t.Run("switch_model_rejected", func(t *testing.T) {
			// Neither index nor name: the refusal shape.
			res, err := h.handleSwitchModel(ctx, json.RawMessage(`{}`))
			if err != nil {
				t.Fatalf("dev.switch_model rejected: %v", err)
			}
			want := []string{"message", "success"}
			if got := pinKeys(t, res); !reflect.DeepEqual(got, want) {
				t.Errorf("dev.switch_model rejected keys = %v, want %v", got, want)
			}
			// Out-of-range index: same refusal shape.
			res, err = h.handleSwitchModel(ctx, json.RawMessage(`{"index":9}`))
			if err != nil {
				t.Fatalf("dev.switch_model out of range: %v", err)
			}
			if got := pinKeys(t, res); !reflect.DeepEqual(got, want) {
				t.Errorf("dev.switch_model out-of-range keys = %v, want %v", got, want)
			}
		})

		t.Run("switch_model_success", func(t *testing.T) {
			res, err := h.handleSwitchModel(ctx, json.RawMessage(`{"name":"m2"}`))
			if err != nil {
				t.Fatalf("dev.switch_model success: %v", err)
			}
			want := []string{"message", "model", "provider", "success"}
			if got := pinKeys(t, res); !reflect.DeepEqual(got, want) {
				t.Errorf("dev.switch_model success keys = %v, want %v", got, want)
			}
			obj := surfaceCallRaw(t, res)
			if string(obj["model"]) != `"m2"` || string(obj["provider"]) != `"prov-a"` {
				t.Errorf("switch_model model/provider = %s/%s, want \"m2\"/\"prov-a\"", obj["model"], obj["provider"])
			}
		})

		t.Run("test_llm_dto", func(t *testing.T) {
			// dev.test_llm needs a live LLM call; the response DTO shape is
			// pinned directly.
			if got, want := pinKeys(t, devTestLLMResult{}), []string{"duration_ms", "model", "response", "tokens"}; !reflect.DeepEqual(got, want) {
				t.Errorf("dev.test_llm keys = %v, want %v", got, want)
			}
			if got, want := pinKeys(t, devTokenUsage{}), []string{"completion", "prompt", "total"}; !reflect.DeepEqual(got, want) {
				t.Errorf("dev.test_llm tokens keys = %v, want %v", got, want)
			}
		})

		t.Run("config", func(t *testing.T) {
			res, err := h.handleConfig(ctx, nil)
			if err != nil {
				t.Fatalf("dev.config: %v", err)
			}
			want := []string{"default_model", "providers", "small_model"}
			if got := pinKeys(t, res); !reflect.DeepEqual(got, want) {
				t.Errorf("dev.config keys = %v, want %v", got, want)
			}
			obj := surfaceCallRaw(t, res)
			var providers map[string]map[string]json.RawMessage
			if err := json.Unmarshal(obj["providers"], &providers); err != nil {
				t.Fatalf("providers: %v (%s)", err, obj["providers"])
			}
			prov, ok := providers["prov-a"]
			if !ok {
				t.Fatalf("providers missing prov-a: %s", obj["providers"])
			}
			if got, wantProv := sortedMapKeys(prov), []string{"api", "base_url", "models"}; !reflect.DeepEqual(got, wantProv) {
				t.Errorf("dev.config provider keys = %v, want %v", got, wantProv)
			}
			var models map[string]map[string]json.RawMessage
			if err := json.Unmarshal(prov["models"], &models); err != nil {
				t.Fatalf("provider models: %v (%s)", err, prov["models"])
			}
			m1, ok := models["m1"]
			if !ok {
				t.Fatalf("provider models missing m1: %s", prov["models"])
			}
			if got, wantModel := sortedMapKeys(m1), []string{"capabilities", "context_limit", "max_output", "name"}; !reflect.DeepEqual(got, wantModel) {
				t.Errorf("dev.config model keys = %v, want %v", got, wantModel)
			}
		})

		t.Run("config_nil", func(t *testing.T) {
			empty := &DevHandler{}
			res, err := empty.handleConfig(ctx, nil)
			if err != nil {
				t.Fatalf("dev.config nil: %v", err)
			}
			if got := pinKeys(t, res); len(got) != 0 {
				t.Errorf("dev.config nil keys = %v, want empty object", got)
			}
		})

		t.Run("reload_dto", func(t *testing.T) {
			// dev.reload re-reads config files from disk; the DTO shape is
			// pinned directly.
			if got, want := pinKeys(t, devReloadResult{}), []string{"models_count", "success"}; !reflect.DeepEqual(got, want) {
				t.Errorf("dev.reload keys = %v, want %v", got, want)
			}
		})
	})

	t.Run("queue", func(t *testing.T) {
		const convID = "conv-pin-surfaces"
		h, reg := newTestQueueHandler(t, convID)
		defer reg.Close()

		t.Run("steer", func(t *testing.T) {
			res, err := h.handleSteer(ctx, json.RawMessage(`{"message":"hi","conversation_id":"`+convID+`"}`))
			if err != nil {
				t.Fatalf("chat.steer: %v", err)
			}
			if got, want := pinKeys(t, res), []string{"queue", "status"}; !reflect.DeepEqual(got, want) {
				t.Errorf("chat.steer keys = %v, want %v", got, want)
			}
		})

		t.Run("followup", func(t *testing.T) {
			res, err := h.handleFollowUp(ctx, json.RawMessage(`{"message":"more","conversation_id":"`+convID+`"}`))
			if err != nil {
				t.Fatalf("chat.followup: %v", err)
			}
			if got, want := pinKeys(t, res), []string{"queue", "status"}; !reflect.DeepEqual(got, want) {
				t.Errorf("chat.followup keys = %v, want %v", got, want)
			}
		})

		t.Run("queue_status", func(t *testing.T) {
			res, err := h.handleStatus(ctx, json.RawMessage(`{"conversation_id":"`+convID+`"}`))
			if err != nil {
				t.Fatalf("chat.queue_status: %v", err)
			}
			want := []string{"followup_depth", "generation", "is_active", "steering_depth", "task_states"}
			if got := pinKeys(t, res); !reflect.DeepEqual(got, want) {
				t.Errorf("chat.queue_status keys = %v, want %v", got, want)
			}
			obj := surfaceCallRaw(t, res)
			if string(obj["task_states"]) != "[]" {
				t.Errorf("task_states = %s, want [] (non-null empty array)", obj["task_states"])
			}
			if got, wantRow := pinKeys(t, queueTaskState{}), []string{"name", "state", "task_id"}; !reflect.DeepEqual(got, wantRow) {
				t.Errorf("queue_status task row keys = %v, want %v", got, wantRow)
			}
			if string(obj["steering_depth"]) != "1" {
				t.Errorf("steering_depth = %s, want 1", obj["steering_depth"])
			}
		})

		t.Run("queue_status_no_queue", func(t *testing.T) {
			empty, emptyReg := newTestQueueHandler(t, "conv-pin-unused")
			defer emptyReg.Close()
			res, err := empty.handleStatus(ctx, json.RawMessage(`{"conversation_id":"missing"}`))
			if err != nil {
				t.Fatalf("chat.queue_status (no queue): %v", err)
			}
			want := []string{"followup_depth", "generation", "is_active", "steering_depth", "task_states"}
			if got := pinKeys(t, res); !reflect.DeepEqual(got, want) {
				t.Errorf("chat.queue_status (no queue) keys = %v, want %v", got, want)
			}
		})

		t.Run("queue_restore", func(t *testing.T) {
			res, err := h.handleRestore(ctx, json.RawMessage(`{"conversation_id":"`+convID+`"}`))
			if err != nil {
				t.Fatalf("chat.queue.restore: %v", err)
			}
			if got, want := pinKeys(t, res), []string{"active", "restored"}; !reflect.DeepEqual(got, want) {
				t.Errorf("chat.queue.restore keys = %v, want %v", got, want)
			}
			res, err = h.handleRestore(ctx, json.RawMessage(`{"conversation_id":"missing"}`))
			if err != nil {
				t.Fatalf("chat.queue.restore (no queue): %v", err)
			}
			if got, want := pinKeys(t, res), []string{"active", "restored"}; !reflect.DeepEqual(got, want) {
				t.Errorf("chat.queue.restore (no queue) keys = %v, want %v", got, want)
			}
		})
	})

	t.Run("attention", func(t *testing.T) {
		tasks, err := task.NewStore(filepath.Join(t.TempDir(), "tasks.db"), testLogger())
		if err != nil {
			t.Fatalf("task store: %v", err)
		}
		t.Cleanup(func() { _ = tasks.Close() })
		const seeded = "2026-12-18T00:00:00Z"
		if _, err := tasks.DB().Exec(
			`INSERT INTO tasks (id, name, state, created_at, updated_at, goal_id) VALUES ('t-pin', 'seed', 'executing', ?, ?, 'g-pin')`,
			seeded, seeded,
		); err != nil {
			t.Fatalf("seed task: %v", err)
		}
		h := NewAttentionHandler(AttentionDeps{
			TasksDB: func() *sql.DB { return tasks.DB() },
			TaskCosts: func(context.Context) (map[string]float64, float64) {
				return map[string]float64{"t-pin": 12.5}, 10.0
			},
		})

		res, err := h.handleAttentionList(ctx, []byte(`{}`))
		if err != nil {
			t.Fatalf("attention.list: %v", err)
		}
		if got, want := pinKeys(t, res), []string{"items"}; !reflect.DeepEqual(got, want) {
			t.Errorf("attention.list keys = %v, want %v", got, want)
		}
		obj := surfaceCallRaw(t, res)
		var items []map[string]json.RawMessage
		if err := json.Unmarshal(obj["items"], &items); err != nil {
			t.Fatalf("items: %v (%s)", err, obj["items"])
		}
		if len(items) != 1 {
			t.Fatalf("items len = %d, want 1 budget item", len(items))
		}
		wantItem := []string{
			"age_secs", "created_at", "evidence", "goal_id", "id", "kind",
			"options", "plan_id", "project_id", "question", "recommendation",
			"resolve", "step_id", "task_id", "why",
		}
		if got := sortedMapKeys(items[0]); !reflect.DeepEqual(got, wantItem) {
			t.Errorf("attention.list item keys = %v, want %v", got, wantItem)
		}

		// Empty feed: still {"items":[]} — never null.
		emptyTasks, err := task.NewStore(filepath.Join(t.TempDir(), "empty.db"), testLogger())
		if err != nil {
			t.Fatalf("empty task store: %v", err)
		}
		t.Cleanup(func() { _ = emptyTasks.Close() })
		empty := NewAttentionHandler(AttentionDeps{TasksDB: func() *sql.DB { return emptyTasks.DB() }})
		res, err = empty.handleAttentionList(ctx, []byte(`{}`))
		if err != nil {
			t.Fatalf("attention.list (empty): %v", err)
		}
		if raw, err := json.Marshal(res); err != nil || string(raw) != `{"items":[]}` {
			t.Errorf("attention.list empty payload = %s, want {\"items\":[]} (err=%v)", raw, err)
		}
	})
}

// TestStrictSeam_QueueSteerUnknownKey pins the rpc.queue C1/C2 strictjson
// contract: with MEEPT_STRICT_DECODE=strict, chat.steer must reject params
// carrying an unknown key with an error mentioning "unknown fields" inside
// the existing "invalid params:" wrap; the Warn default ignores the key.
func TestStrictSeam_QueueSteerUnknownKey(t *testing.T) {
	ctx := context.Background()
	const convID = "conv-strict-queue"
	params := json.RawMessage(`{"message":"m","conversation_id":"` + convID + `","future_lane_field":1}`)

	t.Run("strict", func(t *testing.T) {
		t.Setenv("MEEPT_STRICT_DECODE", "strict")
		h, reg := newTestQueueHandler(t, convID)
		defer reg.Close()
		res, err := h.handleSteer(ctx, params)
		if err == nil {
			t.Fatalf("unknown key under MEEPT_STRICT_DECODE=strict must be rejected, got result %v", res)
		}
		if _, ok := errors.AsType[*strictjson.UnknownFieldsError](err); !ok {
			t.Fatalf("error must carry *strictjson.UnknownFieldsError, got %v", err)
		}
		if !strings.Contains(err.Error(), "unknown fields") {
			t.Errorf("error text must name the unknown fields, got %v", err)
		}
		if !strings.Contains(err.Error(), "invalid params:") {
			t.Errorf("error text must keep the invalid params: prefix, got %v", err)
		}
	})

	t.Run("warn_default_ignores_unknown", func(t *testing.T) {
		t.Setenv("MEEPT_STRICT_DECODE", "")
		h, reg := newTestQueueHandler(t, convID)
		defer reg.Close()
		if _, err := h.handleSteer(ctx, params); err != nil {
			t.Fatalf("default Warn seam mode must ignore unknown keys, got %v", err)
		}
	})
}

// TestStrictSeam_DevAndAttentionUnknownKey pins the rpc.dev and rpc.attention
// unknown-key behavior: Strict rejects (error names the field, existing
// handler prefix kept) and the Warn default ignores the extra key.
func TestStrictSeam_DevAndAttentionUnknownKey(t *testing.T) {
	ctx := context.Background()

	t.Run("dev_switch_model", func(t *testing.T) {
		t.Run("strict", func(t *testing.T) {
			t.Setenv("MEEPT_STRICT_DECODE", "strict")
			h := surfaceDevHandler()
			if _, err := h.handleSwitchModel(ctx, json.RawMessage(`{"index":0,"future_lane_field":1}`)); err == nil {
				t.Fatal("unknown key under MEEPT_STRICT_DECODE=strict must be rejected, got nil")
			} else if !strings.Contains(err.Error(), "unknown fields") || !strings.Contains(err.Error(), "invalid params:") {
				t.Errorf("error = %v, want invalid params: unknown fields ...", err)
			}
		})
		t.Run("warn_default_ignores_unknown", func(t *testing.T) {
			t.Setenv("MEEPT_STRICT_DECODE", "")
			h := surfaceDevHandler()
			if _, err := h.handleSwitchModel(ctx, json.RawMessage(`{"index":0,"future_lane_field":1}`)); err != nil {
				t.Fatalf("default Warn seam mode must ignore unknown keys, got %v", err)
			}
		})
	})

	t.Run("attention_list", func(t *testing.T) {
		newHandler := func(t *testing.T) *AttentionHandler {
			t.Helper()
			tasks, err := task.NewStore(filepath.Join(t.TempDir(), "tasks.db"), testLogger())
			if err != nil {
				t.Fatalf("task store: %v", err)
			}
			t.Cleanup(func() { _ = tasks.Close() })
			return NewAttentionHandler(AttentionDeps{TasksDB: func() *sql.DB { return tasks.DB() }})
		}
		params := json.RawMessage(`{"project_id":"","future_lane_field":1}`)

		t.Run("strict", func(t *testing.T) {
			t.Setenv("MEEPT_STRICT_DECODE", "strict")
			h := newHandler(t)
			if _, err := h.handleAttentionList(ctx, params); err == nil {
				t.Fatal("unknown key under MEEPT_STRICT_DECODE=strict must be rejected, got nil")
			} else if !strings.Contains(err.Error(), "unknown fields") || !strings.Contains(err.Error(), "attention.list: bad params:") {
				t.Errorf("error = %v, want attention.list: bad params: unknown fields ...", err)
			}
		})
		t.Run("warn_default_ignores_unknown", func(t *testing.T) {
			t.Setenv("MEEPT_STRICT_DECODE", "")
			h := newHandler(t)
			if _, err := h.handleAttentionList(ctx, params); err != nil {
				t.Fatalf("default Warn seam mode must ignore unknown keys, got %v", err)
			}
		})
	})
}
