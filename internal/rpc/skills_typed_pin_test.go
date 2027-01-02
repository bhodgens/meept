package rpc

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/bhodgens/meept/internal/skills"
	"github.com/bhodgens/meept/internal/strictjson"
)

// newSkillsPinServer builds a server with RegisterSkillsHandlers over a
// registry holding one skill and nil lifecycle deps (the archive/history/
// evolve DTO shapes are pinned directly below).
func newSkillsPinServer(t *testing.T) *Server {
	t.Helper()
	registry := skills.NewRegistry()
	registry.Register(&skills.Skill{
		Name:          "pin-skill",
		Description:   "pinned skill",
		Tags:          []string{"pin"},
		Requires:      []string{"code"},
		Examples:      []string{"example"},
		Body:          "body",
		Path:          "/tmp/pin-skill/SKILL.md",
		Priority:      1,
		AllowedTools:  []string{"bash"},
		RiskLevel:     "low",
		MaxIterations: 3,
	})
	srv := New(&Config{SocketPath: filepath.Join(t.TempDir(), "skills-pin.sock")}, nil, slog.Default())
	RegisterSkillsHandlers(srv, registry, nil, nil, nil, nil, nil)
	return srv
}

// TestTypedPin_Skills pins the wire key set of the rpc.skills seam against the
// typed-seam conversion (leaf 01/03): every skills.* response struct must
// reproduce exactly the keys the pre-conversion map literals emitted.
func TestTypedPin_Skills(t *testing.T) {
	ctx := context.Background()
	srv := newSkillsPinServer(t)

	t.Run("list", func(t *testing.T) {
		res, err := srv.CallMethod(ctx, "skills.list", nil)
		if err != nil {
			t.Fatalf("skills.list: %v", err)
		}
		want := []string{"count", "skills"}
		if got := pinKeys(t, res); !reflect.DeepEqual(got, want) {
			t.Errorf("skills.list keys = %v, want %v", got, want)
		}
		raw, err := json.Marshal(res)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		var env struct {
			Skills []map[string]json.RawMessage `json:"skills"`
			Count  int                          `json:"count"`
		}
		if err := json.Unmarshal(raw, &env); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if len(env.Skills) != 1 || env.Count != 1 {
			t.Fatalf("skills.list = %s, want one skill and count 1", raw)
		}
		wantItem := []string{"description", "name", "path", "priority", "requires", "risk_level", "tags"}
		if got := sortedMapKeys(env.Skills[0]); !reflect.DeepEqual(got, wantItem) {
			t.Errorf("skills.list item keys = %v, want %v", got, wantItem)
		}
	})

	t.Run("get", func(t *testing.T) {
		res, err := srv.CallMethod(ctx, "skills.get", json.RawMessage(`{"name":"pin-skill"}`))
		if err != nil {
			t.Fatalf("skills.get: %v", err)
		}
		want := []string{
			"allowed_tools", "body", "description", "examples", "max_iterations",
			"name", "path", "priority", "requires", "risk_level", "tags",
		}
		if got := pinKeys(t, res); !reflect.DeepEqual(got, want) {
			t.Errorf("skills.get keys = %v, want %v", got, want)
		}
	})

	// Response shapes behind the nil-wired lifecycle deps (archive, restore,
	// history, evolve, execute, stats-all, gaps) are pinned directly.
	t.Run("response_dto_shapes", func(t *testing.T) {
		cases := []struct {
			name string
			v    any
			want []string
		}{
			{"execute", skillsExecuteResult{}, []string{"completion_tokens", "content", "model", "prompt_tokens", "total_tokens"}},
			{"stats", skillsStatsResult{}, []string{"count", "stats"}},
			{"archive", skillsArchiveResult{}, []string{"archived", "name"}},
			{"restore_archive", skillsRestoreResult{Restored: true, Name: "s"}, []string{"name", "restored"}},
			{"restore_version", skillsRestoreResult{Restored: true, Name: "s", Version: 2}, []string{"name", "restored", "version"}},
			{"history", skillsHistoryResult{}, []string{"count", "entries", "name"}},
			{"evolve", skillsEvolveResult{}, []string{"details", "gaps", "planned", "promoted", "pruned", "refined", "rejected", "skipped"}},
			{"gaps", skillsGapsResult{}, []string{"count", "gaps"}},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				if got := pinKeys(t, tc.v); !reflect.DeepEqual(got, tc.want) {
					t.Errorf("%s keys = %v, want %v", tc.name, got, tc.want)
				}
			})
		}
	})

	t.Run("methods_registered", func(t *testing.T) {
		for _, m := range []string{
			"skills.list", "skills.get", "skills.execute", "skills.stats",
			"skills.archive", "skills.restore", "skills.history",
			"skills.evolve", "skills.gaps",
		} {
			if _, err := srv.CallMethod(ctx, m, json.RawMessage(`{"name":"pin-skill"}`)); err != nil && strings.Contains(err.Error(), "method not found") {
				t.Errorf("method %s not registered: %v", m, err)
			}
		}
	})
}

// TestSkills_UnknownKeyStrict pins the rpc.skills C1/C2 strictjson contract:
// the skills param decodes run under strictjson.Policy("rpc.skills"). Strict
// rejects an unknown key with *strictjson.UnknownFieldsError inside the
// existing "invalid parameters:" wrap; the Warn default ignores it.
func TestSkills_UnknownKeyStrict(t *testing.T) {
	ctx := context.Background()
	const payload = `{"name":"pin-skill","future_lane_field":1}`

	t.Run("strict", func(t *testing.T) {
		t.Setenv("MEEPT_STRICT_DECODE", "strict")
		srv := newSkillsPinServer(t)
		res, err := srv.CallMethod(ctx, "skills.get", json.RawMessage(payload))
		if err == nil {
			t.Fatalf("unknown key under MEEPT_STRICT_DECODE=strict must be rejected, got result %v", res)
		}
		if _, ok := errors.AsType[*strictjson.UnknownFieldsError](err); !ok {
			t.Fatalf("error must carry *strictjson.UnknownFieldsError, got %v", err)
		}
		if !strings.Contains(err.Error(), "unknown fields") {
			t.Errorf("error text must name the unknown fields, got %v", err)
		}
	})

	t.Run("warn_default_ignores_unknown", func(t *testing.T) {
		t.Setenv("MEEPT_STRICT_DECODE", "")
		srv := newSkillsPinServer(t)
		if _, err := srv.CallMethod(ctx, "skills.get", json.RawMessage(payload)); err != nil {
			t.Fatalf("default Warn seam mode must ignore unknown keys, got %v", err)
		}
	})
}
