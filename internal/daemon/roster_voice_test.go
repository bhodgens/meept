package daemon

// roster_voice_test.go — RED gate tests for contract C1 daemon wiring
// (plan tree voice-agent-visibility, leaf 00T-go T2). Pins that
// registerRosterRPC stamps voice_legs onto employee rows from
// c.Config.Voice.EmployeeLeg (config order), leaves the ghost (unhired
// employee id) row inert, never touches registry-agent rows, and stays
// panic-free with a nil/empty config voice block.
//
// rpc.RosterVoiceLeg / RosterEntry.VoiceLegs do NOT exist yet — this file
// is compile-RED by design; 01-daemon makes it pass. Harness mirrors
// TestRosterRPCSingleEmployeeSnapshot in daemon_test.go (real bot.Store +
// employee.Manager over throwaway SQLite, capture rpc.Server, no socket).

import (
	"context"
	"encoding/json"
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/bhodgens/meept/internal/agent"
	"github.com/bhodgens/meept/internal/bot"
	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/employee"
	"github.com/bhodgens/meept/internal/rpc"
)

func voiceTru() *bool { b := true; return &b }

// callVoiceRoster runs one agents.roster call through the REAL
// registerRosterRPC wiring and returns the rows keyed by id, plus the raw
// per-row JSON so key-presence assertions read the wire, not the struct.
func callVoiceRoster(t *testing.T, c *Components) (map[string]rpc.RosterEntry, map[string]map[string]json.RawMessage) {
	t.Helper()
	ctx := context.Background()
	srv := rpc.New(&rpc.Config{SocketPath: ""}, nil, slog.New(slog.DiscardHandler))
	registerRosterRPC(c, srv, slog.New(slog.DiscardHandler))
	res, err := srv.CallMethod(ctx, "agents.roster", json.RawMessage(`{}`))
	if err != nil {
		t.Fatalf("agents.roster: %v", err)
	}
	env, ok := res.(map[string]any)
	if !ok {
		t.Fatalf("roster envelope type %T", res)
	}
	rows, ok := env["agents"].([]rpc.RosterEntry)
	if !ok {
		t.Fatalf("agents rows type %T", env["agents"])
	}
	byID := make(map[string]rpc.RosterEntry, len(rows))
	wire := make(map[string]map[string]json.RawMessage, len(rows))
	for _, row := range rows {
		if _, dup := byID[row.ID]; dup {
			t.Fatalf("duplicate roster row for %q", row.ID)
		}
		byID[row.ID] = row
		raw, err := json.Marshal(row)
		if err != nil {
			t.Fatalf("marshal row %q: %v", row.ID, err)
		}
		var keys map[string]json.RawMessage
		if err := json.Unmarshal(raw, &keys); err != nil {
			t.Fatalf("unmarshal row %q: %v", row.ID, err)
		}
		wire[row.ID] = keys
	}
	return byID, wire
}

// TestRosterVoiceLegs_FromEmployeeLegConfig pins leaf 00T T2: the voice
// legs on employee rows come from Config.Voice.EmployeeLeg matched by
// employee id, in config order; a config row for an employee id that was
// never hired ("ghost") is inert — attached to NO roster row; registry
// agent rows never carry voice_legs (C1 rule: employee rows only).
func TestRosterVoiceLegs_FromEmployeeLegConfig(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	logger := slog.New(slog.DiscardHandler)

	botStore, err := bot.NewStore(filepath.Join(dir, "bots.db"))
	if err != nil {
		t.Fatalf("bot store: %v", err)
	}
	t.Cleanup(func() { _ = botStore.Close() })
	botMgr := bot.NewManager(botStore, nil)

	cs, err := employee.NewConstitutionStore(filepath.Join(dir, "constitutions.db"), logger)
	if err != nil {
		t.Fatalf("constitution store: %v", err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	empMgr := employee.NewManagerWithStores(botMgr, botStore, cs, nil, nil, logger)

	// Hire the two voice-bound employees (bot rows WITH a constitution);
	// "ghost" is deliberately NOT hired.
	for _, id := range []string{"companion", "secretary"} {
		if err := botMgr.CreateBot(ctx, bot.BotDefinition{
			ID: id, Name: id, Prompt: "p", Enabled: true,
			Triggers: []bot.BotTrigger{{Type: bot.TriggerTypeWebhook, Enabled: true}},
		}); err != nil {
			t.Fatalf("create employee bot row %q: %v", id, err)
		}
		if err := cs.Put(ctx, id, employee.Constitution{Purpose: "voice roster probe"}); err != nil {
			t.Fatalf("put constitution %q: %v", id, err)
		}
	}
	// Re-prime the manager's constitution cache so ListEmployees sees the
	// hires (the store was written after construction).
	empMgr.SetConstitutionStore(cs)

	// One registry agent (agent source) — must never carry voice_legs.
	reg := agent.NewAgentRegistry(agent.RegistryConfig{Logger: logger})
	if err := reg.RegisterSpec(&agent.AgentSpec{
		ID: "coder", Name: "coder", Role: agent.RoleExecutor,
		Purpose: "voice probe", Enabled: true, Constraints: agent.DefaultConstraints(),
	}); err != nil {
		t.Fatalf("RegisterSpec: %v", err)
	}

	cfg := &config.Config{Voice: config.VoiceConfig{EmployeeLeg: []config.EmployeeLegConfig{
		{Employee: "companion", Leg: "local", TTSVoice: "vc_nicodemus", Haru: voiceTru()},
		{Employee: "secretary", Leg: "phone", TTSVoice: "vc_secretary"},
		{Employee: "ghost", Leg: "local", TTSVoice: "vc_ghost"},
	}}}

	c := &Components{Config: cfg, BotManager: botMgr, EmployeeManager: empMgr, AgentRegistry: reg}
	byID, wire := callVoiceRoster(t, c)

	// Companion: exactly one leg, from the config row, wire-present.
	emp := byID["companion"]
	if emp.Type != rpc.RosterTypeEmployee {
		t.Fatalf("companion row Type = %q, want employee", emp.Type)
	}
	if len(emp.VoiceLegs) != 1 {
		t.Fatalf("companion VoiceLegs = %+v, want 1 leg", emp.VoiceLegs)
	}
	if emp.VoiceLegs[0].Leg != "local" || emp.VoiceLegs[0].TTSVoice != "vc_nicodemus" ||
		emp.VoiceLegs[0].Haru == nil || *emp.VoiceLegs[0].Haru != true {
		t.Errorf("companion leg = %+v, want {local vc_nicodemus *true}", emp.VoiceLegs[0])
	}
	if v, present := wire["companion"]["voice_legs"]; !present {
		t.Errorf("companion row missing voice_legs on the wire: %v", wire["companion"])
	} else if string(v) != `[{"leg":"local","tts_voice":"vc_nicodemus","haru":true}]` {
		t.Errorf("companion voice_legs wire = %s, want the frozen C1 shape", v)
	}

	// Secretary: one leg, haru wire-omitted (nil = inherit).
	sec := byID["secretary"]
	if len(sec.VoiceLegs) != 1 || sec.VoiceLegs[0].Leg != "phone" ||
		sec.VoiceLegs[0].TTSVoice != "vc_secretary" || sec.VoiceLegs[0].Haru != nil {
		t.Errorf("secretary VoiceLegs = %+v, want [{phone vc_secretary nil}]", sec.VoiceLegs)
	}
	if v, present := wire["secretary"]["voice_legs"]; !present {
		t.Errorf("secretary row missing voice_legs on the wire: %v", wire["secretary"])
	} else if string(v) != `[{"leg":"phone","tts_voice":"vc_secretary"}]` {
		t.Errorf("secretary voice_legs wire = %s, want haru omitted", v)
	}

	// Ghost rule: the unhired employee's config row is inert — no roster
	// row carries vc_ghost, and no row with id "ghost" appears.
	if _, exists := byID["ghost"]; exists {
		t.Errorf("ghost config row produced a roster row (unhired employee must be inert)")
	}
	for id, keys := range wire {
		if v, present := keys["voice_legs"]; present {
			if string(v) != `[{"leg":"local","tts_voice":"vc_nicodemus","haru":true}]` &&
				string(v) != `[{"leg":"phone","tts_voice":"vc_secretary"}]` {
				t.Errorf("row %q carries unexpected voice_legs %s (ghost leak?)", id, v)
			}
		}
	}

	// Registry agent rows never carry voice_legs.
	agentRow, ok := byID["coder"]
	if !ok {
		t.Fatalf("registry agent row missing from roster: %v", byID)
	}
	if len(agentRow.VoiceLegs) != 0 {
		t.Errorf("registry agent row carries VoiceLegs %+v (C1: employee rows only)", agentRow.VoiceLegs)
	}
	if _, present := wire["coder"]["voice_legs"]; present {
		t.Errorf("registry agent row carries voice_legs on the wire: %v", wire["coder"])
	}
}

// TestRosterVoiceLegs_NilConfigSafe pins the fail-soft half of leaf 00T
// T2: a Components with Config == nil, and one with an empty EmployeeLeg
// block, both answer a valid roster with ZERO voice_legs keys on any row
// and never panic.
func TestRosterVoiceLegs_NilConfigSafe(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()

	botStore, err := bot.NewStore(filepath.Join(dir, "bots.db"))
	if err != nil {
		t.Fatalf("bot store: %v", err)
	}
	t.Cleanup(func() { _ = botStore.Close() })
	botMgr := bot.NewManager(botStore, nil)
	if err := botMgr.CreateBot(ctx, bot.BotDefinition{
		ID: "plain-bot", Name: "plain bot", Prompt: "p", Enabled: true,
		Triggers: []bot.BotTrigger{{Type: bot.TriggerTypeWebhook, Enabled: true}},
	}); err != nil {
		t.Fatalf("create plain bot: %v", err)
	}

	cases := []struct {
		name string
		cfg  *config.Config
	}{
		{"nil config", nil},
		{"empty employee_leg", &config.Config{}},
		{"nil employee_leg slice", &config.Config{Voice: config.VoiceConfig{EmployeeLeg: nil}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := &Components{Config: tc.cfg, BotManager: botMgr}
			byID, wire := callVoiceRoster(t, c)
			if len(byID) == 0 {
				t.Fatalf("roster empty; plain-bot row expected")
			}
			for id, keys := range wire {
				if _, present := keys["voice_legs"]; present {
					t.Errorf("row %q carries voice_legs with no employee_leg config: %v", id, keys["voice_legs"])
				}
			}
		})
	}
}
