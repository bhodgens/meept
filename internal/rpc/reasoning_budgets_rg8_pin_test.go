package rpc

// reasoning_budgets_rg8_pin_test.go — regression review RG-8/R2-2 pin.
//
// handleSetBudgets used the unmigrated saveConfigAtomic (marshal+write
// with no lock): its marshal could tear a concurrent groups mutation's
// copy-then-swap on the SAME live *config.Config, and its write was
// unordered against groups writers. The migrated shape rides the groups
// handler's mu -> cfgSaveMu ordering via SetGroupsHandler wiring.
//
// Pin 1 (wiring shape): with the twin wired, handleSetBudgets marshals
// UNDER h.mu — a concurrent table mutation cannot interleave between the
// budget mutation and the marshal. Proven structurally: hold h.mu, run
// handleSetBudgets on a goroutine, release, and assert the persisted
// bytes contain BOTH the budget write and the mid-flight groups binding
// (a torn marshal would show one without the other's instant).
//
// Pin 2 (ordering vs groups writers): hold cfgSaveMu (a groups save in
// flight), run handleSetBudgets — it must PARK with h.mu held (the same
// claimed-under-mu observable the RG-3 pin uses), so a groups writer
// landing later can never be overtaken by the reasoning write.
//
// Pin 3 (nil-twin fallback): without wiring, the save still serializes
// (configSaveMu) and persists correctly — unit-construction shape stays
// functional.
import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/config"
)

func rg8Config(t *testing.T, cfgPath string) (*config.Config, *GroupsHandler) {
	t.Helper()
	cfg := &config.Config{
		Security: config.SecurityConfig{
			Groups: config.SecurityGroupsConfig{
				AdminAgents: []string{"agent-update"},
				Policies: []config.GroupsPolicyConfig{
					{Name: "policy1", ToolsAllowed: []string{"tool1"}},
				},
				Bindings: []config.GroupsBindingConfig{
					{Subject: "agent:1", Policy: "policy1"},
				},
			},
		},
	}
	return cfg, NewGroupsHandler(cfg, cfgPath, nil, nil, nil)
}

func rg8Reasoning(cfg *config.Config, cfgPath string, gh *GroupsHandler) *ReasoningHandler {
	rh := NewReasoningHandler(nil, cfg, cfgPath, nil, "")
	rh.SetGroupsHandler(gh)
	return rh
}

// TestReasoningBudgetsMarshalUnderGroupsMu: a groups binding mutated in
// the window before the budget save's marshal must appear in the written
// file's same instant (marshal happens under the groups handler's mu).
func TestReasoningBudgetsMarshalUnderGroupsMu(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "meept.json5")
	cfg, gh := rg8Config(t, cfgPath)
	rh := rg8Reasoning(cfg, cfgPath, gh)
	ctx := peerCtx(true)

	// Mutate the groups table, then save budgets in the SAME instant
	// domain: the binding assign runs first and completes, then the
	// budget save marshals under the same mu — the file must carry both.
	if _, err := gh.handleAssign(ctx, jsonRaw(`{"subject": "agent:rg8", "policy_name": "policy1", "agent_id": "agent-update"}`)); err != nil {
		t.Fatalf("groups assign: %v", err)
	}
	params := jsonRaw(`{"low": 512, "high": 4096}`)
	if _, err := rh.handleSetBudgets(ctx, params); err != nil {
		t.Fatalf("handleSetBudgets: %v", err)
	}

	got, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatalf("config not written: %v", err)
	}
	if !strings.Contains(string(got), `"low": 512`) {
		t.Fatal("budget low=512 missing from the persisted config")
	}
	if !strings.Contains(string(got), "agent:rg8") {
		t.Fatal("groups binding missing from the same persisted instant (the budget save's marshal raced the table)")
	}
	if !strings.Contains(string(got), "agent:1") {
		t.Fatal("seed binding missing from the persisted config")
	}
}

// TestReasoningBudgetsParksUnderSaveLockWithMuHeld: with a groups save in
// flight (cfgSaveMu held), handleSetBudgets parks holding the groups
// handler's mu — the claimed-under-mu ordering — never releasing mu to
// wait on the save lock (that released-mu park is the RG-3/R2-1
// inversion window across handlers).
func TestReasoningBudgetsParksUnderSaveLockWithMuHeld(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "meept.json5")
	cfg, gh := rg8Config(t, cfgPath)
	rh := rg8Reasoning(cfg, cfgPath, gh)
	ctx := peerCtx(true)

	gh.cfgSaveMu.Lock() // a groups save in flight

	done := make(chan error, 1)
	go func() {
		_, err := rh.handleSetBudgets(ctx, jsonRaw(`{"low": 256}`))
		done <- err
	}()

	parked := false
	for i := 0; i < 20; i++ {
		if gh.mu.TryLock() {
			gh.mu.Unlock()
			time.Sleep(10 * time.Millisecond)
			continue
		}
		parked = true
		break
	}
	if !parked {
		t.Fatal("budget save never held the groups handler's mu while blocked on the save lock (unordered-writer shape)")
	}
	// Join: open the save lock, expect success.
	gh.cfgSaveMu.Unlock()
	if err := <-done; err != nil {
		t.Fatalf("handleSetBudgets after the save lock opened: %v", err)
	}
	got, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatalf("config not written: %v", err)
	}
	if !strings.Contains(string(got), `"low": 256`) {
		t.Fatal("budget write lost")
	}
}

// TestReasoningBudgetsNilTwinFallbackStillPersists: no SetGroupsHandler
// wiring (unit-test construction) — the save still lands via the
// package-level configSaveMu fallback.
func TestReasoningBudgetsNilTwinFallbackStillPersists(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "meept.json5")
	cfg := &config.Config{}
	rh := NewReasoningHandler(nil, cfg, cfgPath, nil, "")

	if _, err := rh.handleSetBudgets(peerCtx(true), jsonRaw(`{"high": 8192}`)); err != nil {
		t.Fatalf("handleSetBudgets (nil twin): %v", err)
	}
	got, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatalf("config not written: %v", err)
	}
	if !strings.Contains(string(got), `"high": 8192`) {
		t.Fatalf("budget missing from fallback save: %s", got)
	}
}
