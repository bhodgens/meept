//go:build e2e && mission_wiring_pending

package mission_wiring

// C5/leaf-09 gate: MCP health respawn (T1, TestMCPHealthRespawns).
//
// Pinned C5 semantics: "Manager.StartHealthMonitor ... calls RestartServer
// after StateError, bounded: max 3 restarts per server per hour, then
// give-up + slog.Warn".
//
// Seam + why: StartHealthMonitor hardcodes a 60s ticker, so a hermetic
// fast-tier test cannot drive four real monitor ticks, and the Manager's
// client map is unexported with no fake-transport injection seam on the
// exported API (StartServer builds the transport itself from ServerConfig).
// Booting a scratch daemon would inherit the same 60s floor. Chosen seam:
// reflection-probe the Manager for the exported restart knob C5 names
// (RestartServer or any exported Restart*/Respawn* entry point — leaf 09
// decides the exact name), then drive it against a real Manager whose
// fake MCP server is a crashing python3 stdio child that appends one line
// to a spawn-log on every launch. Spawn-count deltas make restart
// attempts observable and auditable with zero daemon and no unit-tier file
// in internal/. Today there is no such method -> RED.
//
// DOCUMENTED ASSUMPTION: the 3/hour cap must be enforced inside the
// restart entry point (the health monitor's only restart path). If leaf
// 09 gates the cap in the monitor loop but leaves the knob uncapped, this
// gate stays red — report as gate mismatch rather than weakening it.
// The rolling-window aging leg (3 fails 2h ago -> fresh budget) is NOT
// pinnable without a clock-injection seam; it is covered by leaf 09's own
// T2 and noted as a gate deviation.

import (
	"bytes"
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/tools/mcp"
)

const (
	// restartPollWindow is how long we wait after a knob call for a spawn
	// delta to appear (sync or async implementations both pass). Kept
	// small: 3s x 6 calls worst case = 18s, inside the 90s tier budget.
	restartPollWindow = 3 * time.Second
	// c5MaxRestartsPerHour is the C5-frozen cap.
	c5MaxRestartsPerHour = 3
)

// spawnCounter counts 's' bytes in the spawn log written by the fake
// crashing MCP server.
func spawnCounter(t *testing.T, logPath string) int {
	t.Helper()
	data, err := os.ReadFile(logPath)
	if err != nil {
		if os.IsNotExist(err) {
			return 0
		}
		t.Fatalf("read spawn log: %v", err)
	}
	return bytes.Count(data, []byte("s"))
}

// restartKnob is an exported Manager method discovered by reflection that
// can (re)start a dead MCP server.
type restartKnob struct {
	name reflect.Method
}

// findRestartKnob looks for the exported C5 restart entry point. Preferred
// exact name "RestartServer"; otherwise any exported Restart*/Respawn*
// method with an arg list we can synthesize (context and/or server name /
// ServerConfig). Takes any so the discovery logic itself is testable.
func findRestartKnob(m any) (restartKnob, bool) {
	mt := reflect.TypeOf(m)
	var fallback *reflect.Method
	for i := 0; i < mt.NumMethod(); i++ {
		meth := mt.Method(i)
		lower := strings.ToLower(meth.Name)
		if !strings.Contains(lower, "restart") && !strings.Contains(lower, "respawn") {
			continue
		}
		if meth.Name == "RestartServer" {
			return restartKnob{name: meth}, true
		}
		ft := meth.Type
		ok := true
		for a := 1; a < ft.NumIn(); a++ {
			at := ft.In(a)
			switch at.Kind() {
			case reflect.String, reflect.Struct, reflect.Ptr:
				// Struct/Ptr candidates must be ServerConfig or context
				// (ctx is Ptr kind via interface? no — interface). Accept
				// broadly; arg construction below rejects unknowns.
			case reflect.Interface:
			default:
				if at != reflect.TypeOf((*context.Context)(nil)).Elem() {
					ok = false
				}
			}
		}
		if ok && (ft.NumOut() == 0 || (ft.NumOut() == 1 && ft.Out(0) == reflect.TypeOf((*error)(nil)).Elem())) {
			if fallback == nil {
				fb := meth
				fallback = &fb
			}
		}
	}
	if fallback != nil {
		return restartKnob{name: *fallback}, true
	}
	return restartKnob{}, false
}

// call invokes the knob against name/cfg, synthesizing args by type.
// A returned error is EXPECTED here (the fake server crashes on launch);
// the observable under test is whether a respawn was ATTEMPTED (spawn log
// delta) and whether the cap holds.
func (k restartKnob) call(m any, name string, cfg mcp.ServerConfig) {
	mrv := reflect.ValueOf(m)
	ft := k.name.Type
	args := []reflect.Value{mrv}
	for a := 1; a < ft.NumIn(); a++ {
		at := ft.In(a)
		switch {
		case at == reflect.TypeOf((*context.Context)(nil)).Elem():
			args = append(args, reflect.ValueOf(context.Background()))
		case at.Kind() == reflect.String:
			args = append(args, reflect.ValueOf(name))
		case at == reflect.TypeOf(mcp.ServerConfig{}):
			args = append(args, reflect.ValueOf(cfg))
		case at.Kind() == reflect.Ptr && at.Elem() == reflect.TypeOf(mcp.ServerConfig{}):
			args = append(args, reflect.ValueOf(&cfg))
		default:
			panic("unsupported knob arg type " + at.String())
		}
	}
	_ = k.name.Func.Call(args)
}

func TestMCPHealthRespawns(t *testing.T) {
	// Buffer Warn+ records so the "give-up + slog.Warn" leg is observable
	// on the manager's own logger.
	var logs bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelWarn}))

	mgr := mcp.NewManager(logger)
	t.Cleanup(mgr.StopAll)

	spawnLog := filepath.Join(t.TempDir(), "spawns.log")
	// Crashing stdio fake: records one spawn, exits before the MCP
	// initialize handshake — StartServer's Connect fails fast (EOF), no
	// hang, and every (re)start attempt is auditable.
	script := "open(" + strconv.Quote(spawnLog) + ",'a').write('s\\n')"
	cfg := mcp.ServerConfig{
		Name:    "gate-crasher",
		Enabled: new(true),
		Type:    "stdio",
		Command: []string{"python3", "-c", script},
	}
	mgr.SetConfigs([]mcp.ServerConfig{cfg})

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	// Precondition: the audit-verified baseline — a dead server lands in
	// StateError (this passes today; it is the harness, not the pin).
	if err := mgr.StartServer(ctx, cfg); err == nil {
		t.Fatalf("expected crashing fake server to fail StartServer")
	}
	if spawns := spawnCounter(t, spawnLog); spawns != 1 {
		t.Fatalf("spawn log sanity: got %d spawns, want 1 (fake crashed?)", spawns)
	}
	if _, st, ok := mgr.ServerStatus(cfg.Name); !ok || st.State != mcp.StateError {
		t.Fatalf("precondition: dead server state = %+v (ok=%v), want %q", st, ok, mcp.StateError)
	}

	knob, found := findRestartKnob(mgr)
	if !found {
		t.Fatalf("C5 RED (leaf 09): mcp.Manager exposes no exported restart knob "+
			"(RestartServer / any exported Restart*/Respawn* method) — the health "+
			"monitor can only mark StateError today, it never respawns. Names seen: %s",
			strings.Join(exportedMethodNames(mgr), ","))
	}

	// Drive the knob 6x against the dead server. C5: at most
	// c5MaxRestartsPerHour respawn spawns may happen; after the cap,
	// further calls must be no-ops (give-up) with the state pinned to
	// error.
	var restartSpawns int
	var lastDeltaWindow []int
	for i := 0; i < 6; i++ {
		before := spawnCounter(t, spawnLog)
		knob.call(mgr, cfg.Name, cfg)
		deadline := time.Now().Add(restartPollWindow)
		for time.Now().Before(deadline) && spawnCounter(t, spawnLog) == before {
			time.Sleep(100 * time.Millisecond)
		}
		delta := spawnCounter(t, spawnLog) - before
		restartSpawns += delta
		lastDeltaWindow = append(lastDeltaWindow, delta)
	}

	if restartSpawns == 0 {
		t.Errorf("C5 RED (leaf 09): restart knob %q never spawned the fake server "+
			"in %d calls — respawn is wired to nothing", knob.name.Name, len(lastDeltaWindow))
	}
	if restartSpawns > c5MaxRestartsPerHour {
		t.Errorf("C5 cap violated: %d restart spawns > max %d/server/hour (per-call deltas %v)",
			restartSpawns, c5MaxRestartsPerHour, lastDeltaWindow)
	}
	// Give-up stickiness: the final call (past the cap) must not spawn.
	if lastDeltaWindow[len(lastDeltaWindow)-1] != 0 {
		t.Errorf("give-up not sticky: call #%d still spawned a new process (deltas %v)",
			len(lastDeltaWindow), lastDeltaWindow)
	}

	// Operator-visible aftermath: still StateError (not stuck active),
	// and C5's "give-up + slog.Warn" emitted at least one warn.
	if _, st, ok := mgr.ServerStatus(cfg.Name); !ok || st.State != mcp.StateError {
		t.Errorf("post-give-up state = %+v (ok=%v), want %q", st, ok, mcp.StateError)
	}
	warned := false
	for _, line := range strings.Split(logs.String(), "\n") {
		l := strings.ToLower(line)
		if strings.Contains(l, "level=WARN") &&
			(strings.Contains(l, "restart") || strings.Contains(l, "respawn") || strings.Contains(l, "give")) {
			warned = true
			break
		}
	}
	if !warned {
		t.Errorf("C5 give-up warn missing: no WARN log mentioning restart/respawn "+
			"after the cap. Captured logs:\n%s", logs.String())
	}
}

func exportedMethodNames(m *mcp.Manager) []string {
	mt := reflect.TypeOf(m)
	out := make([]string, 0, mt.NumMethod())
	for i := 0; i < mt.NumMethod(); i++ {
		out = append(out, mt.Method(i).Name)
	}
	return out
}
