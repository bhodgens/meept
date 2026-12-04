package llm

// Bughunt F-2 pins: StartupOrphanSweep's CONFIG side must fold
// auto_stop_on_exit the SAME way StopAll folds (issue #216, OR over every
// merged provider's own config) instead of sparing on ANY single false
// config; when the fold flips a shared endpoint from spared to sweepable the
// same conflict WARN posture StopAll has fires. The record side keeps its
// own per-record semantics (F57/F58 untouched — pinned by the existing
// runtime_sweep_test.go / runtime_sweep_stale_test.go pins).
//
// Internal (package llm): the manager-side fold needs endpointProcess state
// that only RegisterConfig builds.

import (
	"context"
	"log/slog"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// f2CapturingHandler records full records (message + attrs) — local twin so
// the WARN payload (provider lists) can be asserted.
type f2CapturingHandler struct {
	records []string
}

func (h *f2CapturingHandler) Enabled(_ context.Context, _ slog.Level) bool { return true }
func (h *f2CapturingHandler) Handle(_ context.Context, r slog.Record) error {
	var b strings.Builder
	b.WriteString(r.Level.String() + " " + r.Message)
	r.Attrs(func(a slog.Attr) bool {
		b.WriteString(" " + a.Key + "=" + strings.NewReplacer("[", "", "]", "").Replace(a.Value.Resolve().String()))
		return true
	})
	h.records = append(h.records, b.String())
	return nil
}
func (h *f2CapturingHandler) WithAttrs([]slog.Attr) slog.Handler { return h }
func (h *f2CapturingHandler) WithGroup(string) slog.Handler      { return h }
func (h *f2CapturingHandler) contains(sub string) bool {
	for _, r := range h.records {
		if strings.Contains(r, sub) {
			return true
		}
	}
	return false
}

// TestSweepCandidates_FoldsSharedEndpointAutoStop pins the manager-side
// CONFIG fold through the real registration path: a shared endpoint whose
// first registrant set auto_stop_on_exit=false while a later merge set true
// contributes a sweepable config (folded true) and logs the conflict WARN;
// an all-false shared endpoint stays spared with no WARN; a single-provider
// endpoint keeps its own config untouched (the fold never widens it).
//
// RED-PROOF: reverting sweepCandidatesLocked to the seed-cfg snapshot makes
// case 1 RED — the endpoint contributes AutoStop=false (spared) and the
// WARN never fires.
func TestSweepCandidates_FoldsSharedEndpointAutoStop(t *testing.T) {
	handler := &f2CapturingHandler{}
	mgr := NewRuntimeManager(slog.New(handler))
	const ek = "mlx:127.0.0.1:8281"

	cfgFalse := &RuntimeConfig{
		Type:         RuntimeMLX,
		ModelPath:    tempModelFileInternal(t),
		ModelPaths:   map[string]string{"alpha": tempModelFileInternal(t)},
		EndpointKey:  ek,
		PIDFile:      filepath.Join(t.TempDir(), "f2-a.pid"),
		AutoStop:     false,
		SpawnCommand: []string{"mlx_lm", "server", "--model", "/m/x", "--port", "8281"},
	}
	cfgTrue := &RuntimeConfig{
		Type:         RuntimeMLX,
		ModelPath:    tempModelFileInternal(t),
		ModelPaths:   map[string]string{"beta": tempModelFileInternal(t)},
		EndpointKey:  ek,
		PIDFile:      filepath.Join(t.TempDir(), "f2-b.pid"),
		AutoStop:     true,
		SpawnCommand: []string{"mlx_lm", "server", "--model", "/m/x", "--port", "8281"},
	}
	if err := mgr.RegisterConfig("provider-a", cfgFalse, "http://127.0.0.1:8281/v1"); err != nil {
		t.Fatalf("RegisterConfig provider-a: %v", err)
	}
	if err := mgr.RegisterConfig("provider-b", cfgTrue, "http://127.0.0.1:8281/v1"); err != nil {
		t.Fatalf("RegisterConfig provider-b: %v", err)
	}

	got := mgr.SweepCandidates()
	if len(got) != 1 {
		t.Fatalf("SweepCandidates len = %d, want 1 (the shared endpoint once)", len(got))
	}
	if !got[0].AutoStop {
		t.Errorf("folded shared-endpoint config AutoStop = false, want true (F-2: sweep must fold like StopAll)")
	}
	if got[0].EndpointKey != ek {
		t.Errorf("folded config endpoint key = %q, want %q", got[0].EndpointKey, ek)
	}
	// The seed config must be untouched (the caller's struct is not mutated).
	if cfgFalse.AutoStop {
		t.Errorf("seed config AutoStop mutated in place; the fold must contribute a copy")
	}
	if !handler.contains("Conflicting auto_stop_on_exit for shared endpoint") {
		t.Errorf("conflict WARN missing; logs:\n%s", strings.Join(handler.records, "\n"))
	}
	for _, frag := range []string{"auto_stop_true_providers=provider-b", "auto_stop_false_providers=provider-a", ek} {
		if !handler.contains(frag) {
			t.Errorf("conflict WARN missing %q; logs:\n%s", frag, strings.Join(handler.records, "\n"))
		}
	}

	// Mirror case: an all-false shared endpoint stays spared, no WARN.
	handler2 := &f2CapturingHandler{}
	mgr2 := NewRuntimeManager(slog.New(handler2))
	const ek2 = "mlx:127.0.0.1:8282"
	bothFalse := *cfgFalse
	bothFalse.EndpointKey = ek2
	bothFalse.PIDFile = filepath.Join(t.TempDir(), "f2-c.pid")
	if err := mgr2.RegisterConfig("provider-a", &bothFalse, "http://127.0.0.1:8282/v1"); err != nil {
		t.Fatalf("RegisterConfig: %v", err)
	}
	bothFalse2 := bothFalse
	bothFalse2.PIDFile = filepath.Join(t.TempDir(), "f2-d.pid")
	if err := mgr2.RegisterConfig("provider-b", &bothFalse2, "http://127.0.0.1:8282/v1"); err != nil {
		t.Fatalf("RegisterConfig: %v", err)
	}
	got2 := mgr2.SweepCandidates()
	if len(got2) != 1 || got2[0].AutoStop {
		t.Errorf("all-false shared endpoint must stay spared, got %+v", got2)
	}
	if handler2.contains("Conflicting auto_stop_on_exit") {
		t.Errorf("all-false endpoint must not log a conflict WARN")
	}

	// Single-provider endpoint: the fold must not widen it (scope guard).
	handler3 := &f2CapturingHandler{}
	mgr3 := NewRuntimeManager(slog.New(handler3))
	const ek3 = "mlx:127.0.0.1:8283"
	loneFalse := *cfgFalse
	loneFalse.EndpointKey = ek3
	loneFalse.PIDFile = filepath.Join(t.TempDir(), "f2-e.pid")
	if err := mgr3.RegisterConfig("solo", &loneFalse, "http://127.0.0.1:8283/v1"); err != nil {
		t.Fatalf("RegisterConfig: %v", err)
	}
	got3 := mgr3.SweepCandidates()
	if len(got3) != 1 || got3[0].AutoStop {
		t.Errorf("single-provider auto_stop=false endpoint must stay spared, got %+v", got3)
	}
}

// TestFindOrphanRuntimesWithRecords_ConfigFoldFreesSharedEndpoint pins the
// raw-config-path CONFIG fold: two configs sharing one endpoint key, first
// false + second true → the endpoint is sweepable (the false config can no
// longer outvote a true sibling on the CONFIG side), while the F57 pin
// (single false config outvoting a stale record) and the F58 pins
// (record-side per-record semantics) stay byte-identical.
//
// RED-PROOF: reverting endpointSparedSet to per-config sparing makes case 1
// RED — the false config spares the endpoint key and pid 900 survives.
func TestFindOrphanRuntimesWithRecords_ConfigFoldFreesSharedEndpoint(t *testing.T) {
	argv := []string{"mlx_lm", "server", "--model", "/m/x", "--port", "8284"}
	cmd := "/usr/bin/python3 /opt/homebrew/bin/mlx_lm server --model /m/x --port 8284"
	pidFileA := "/tmp/f2-fold-a.pid"
	pidFileB := "/tmp/f2-fold-b.pid"

	// (1) THE DEFECT SHAPE: false + true configs on ONE endpoint key →
	// the OR-fold makes the endpoint sweepable; the leftover is reported.
	cfgs := []*RuntimeConfig{
		{EndpointKey: "mlx:127.0.0.1:8284", AutoStop: false, PIDFile: pidFileA, SpawnCommand: argv},
		{EndpointKey: "mlx:127.0.0.1:8284", AutoStop: true, PIDFile: pidFileB, SpawnCommand: argv},
	}
	lister := func() ([]RuntimeProcInfo, error) {
		return []RuntimeProcInfo{{PID: 900, PPID: 1, Command: cmd}}, nil
	}
	got, err := FindOrphanRuntimesWithRecords(cfgs, nil, lister)
	if err != nil {
		t.Fatalf("FindOrphanRuntimesWithRecords: %v", err)
	}
	if len(got) != 1 || got[0].PID != 900 {
		t.Fatalf("a shared endpoint with any auto_stop=true config must be sweepable (F-2 fold), got %+v", got)
	}

	// (2) All-false shared group stays spared (no widening beyond the fold).
	cfgsAllFalse := []*RuntimeConfig{
		{EndpointKey: "mlx:127.0.0.1:8284", AutoStop: false, PIDFile: pidFileA, SpawnCommand: argv},
		{EndpointKey: "mlx:127.0.0.1:8284", AutoStop: false, PIDFile: pidFileB, SpawnCommand: argv},
	}
	got, err = FindOrphanRuntimesWithRecords(cfgsAllFalse, nil, lister)
	if err != nil {
		t.Fatalf("FindOrphanRuntimesWithRecords: %v", err)
	}
	if len(got) != 0 {
		t.Errorf("an all-false shared endpoint must stay spared, got %+v", got)
	}

	// (3) F57 stays intact: a SINGLE false config outvotes a stale
	// auto_stop=true record on the same endpoint.
	cfgsF57 := []*RuntimeConfig{
		{EndpointKey: "mlx:127.0.0.1:8284", AutoStop: false, PIDFile: pidFileA, SpawnCommand: argv},
	}
	recordsF57 := []SpawnRecord{
		{EndpointKey: "mlx:127.0.0.1:8284", PIDFile: pidFileA, Argv: argv, AutoStop: true, PID: 900},
	}
	got, err = FindOrphanRuntimesWithRecords(cfgsF57, recordsF57, lister)
	if err != nil {
		t.Fatalf("FindOrphanRuntimesWithRecords: %v", err)
	}
	if len(got) != 0 {
		t.Errorf("F57 regressed: a stale record must not outvote a single auto_stop=false config, got %+v", got)
	}
}

// TestSweepOrphanRuntimes_FoldedEndpointReapsLeftover is the end-to-end F-2
// form through SweepOrphanRuntimes: the conflicted shared endpoint is folded
// sweepable and its leftover is reaped, and the conflict WARN fired with the
// same provider-list payload StopAll uses.
func TestSweepOrphanRuntimes_FoldedEndpointReapsLeftover(t *testing.T) {
	handler := &f2CapturingHandler{}
	mgr := NewRuntimeManager(slog.New(handler))
	const ek = "mlx:127.0.0.1:8285"
	pidFileA := filepath.Join(t.TempDir(), "f2-sweep-a.pid")
	pidFileB := filepath.Join(t.TempDir(), "f2-sweep-b.pid")

	cfgA := &RuntimeConfig{
		Type:         RuntimeMLX,
		ModelPath:    tempModelFileInternal(t),
		EndpointKey:  ek,
		PIDFile:      pidFileA,
		AutoStop:     false,
		SpawnCommand: []string{"mlx_lm", "server", "--model", "/m/x", "--port", "8285"},
	}
	cfgB := &RuntimeConfig{
		Type:         RuntimeMLX,
		ModelPath:    tempModelFileInternal(t),
		EndpointKey:  ek,
		PIDFile:      pidFileB,
		AutoStop:     true,
		SpawnCommand: []string{"mlx_lm", "server", "--model", "/m/x", "--port", "8285"},
	}
	if err := mgr.RegisterConfig("provider-a", cfgA, "http://127.0.0.1:8285/v1"); err != nil {
		t.Fatalf("RegisterConfig provider-a: %v", err)
	}
	if err := mgr.RegisterConfig("provider-b", cfgB, "http://127.0.0.1:8285/v1"); err != nil {
		t.Fatalf("RegisterConfig provider-b: %v", err)
	}

	const cmd = "/usr/bin/python3 /opt/homebrew/bin/mlx_lm server --model /m/x --port 8285"
	killed := false
	mgr.sweepLister = func() ([]RuntimeProcInfo, error) {
		if killed {
			return nil, nil
		}
		return []RuntimeProcInfo{{PID: 900, PPID: 1, Command: cmd}}, nil
	}
	signalled := 0
	mgr.sweepSignal = func(_ int, sig syscall.Signal) error {
		signalled++
		if sig == syscall.SIGKILL {
			killed = true
		}
		return nil
	}

	reaped := mgr.SweepOrphanRuntimes(0, nil)
	if len(reaped) != 1 || reaped[0] != 900 {
		t.Fatalf("folded shared endpoint must reap its leftover, got %v (F-2)", reaped)
	}
	if signalled == 0 {
		t.Errorf("no signal reached the leftover; the fold never took effect")
	}
	if !handler.contains("Conflicting auto_stop_on_exit for shared endpoint") {
		t.Errorf("fold-flip conflict WARN missing; logs:\n%s", strings.Join(handler.records, "\n"))
	}
}
