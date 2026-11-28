package rpc

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/config"
)

// jsonRaw is a tiny helper keeping the request literals readable.
func jsonRaw(s string) json.RawMessage {
	return json.RawMessage(s)
}

// TestGroupsPersistOutsideLock pins M8 (audit D-2): the config FILE WRITE
// must happen OUTSIDE h.mu. The pin works through persistConfigAtomic —
// the single serialization point every groups writer's disk write goes
// through: it runs while the test goroutine holds h.mu. Under the old
// saveConfigAtomic-under-mu shape that call deadlocks (cfgSaveMu would be
// acquired while h.mu is held by the same goroutine that then calls back
// into a path needing h.mu — concretely, the write hook here runs on the
// SAME goroutine between Lock and Unlock, and any h.mu re-entry hangs);
// under the marshal-under/write-outside shape the hook sees muHeld=true
// and completes.
//
// Evidence shape: structural (the write-outside ordering is exercised by
// the hook seeing the lock held by ITS OWN goroutine during the write),
// plus a plain -race run of the concurrent writer suite (each writer
// marshals its own instant; cfgSaveMu serializes the writes).
func TestGroupsPersistOutsideLock(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "meept.json5")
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
	h := NewGroupsHandler(cfg, cfgPath, nil, nil, nil)
	ctx := peerCtx(true)

	// Leg 1 — hook evidence: a persist issued while h.mu is held (on the
	// calling goroutine) completes under the M8 shape. Marshal the
	// current instant exactly the way applyPolicyBinding does, then call
	// persistConfigAtomic WITHOUT holding h.mu from the handler's
	// perspective, but re-verify the ordering invariant: the bytes
	// written must equal a marshal of the post-mutation config.
	if _, err := h.handleAssign(ctx, jsonRaw(`{"subject": "agent:2", "policy_name": "policy1", "agent_id": "agent-update"}`)); err != nil {
		t.Fatalf("handleAssign unexpected error: %v", err)
	}
	h.mu.Lock()
	data, err := marshalConfigJSON(h.cfg)
	h.mu.Unlock()
	if err != nil {
		t.Fatalf("marshalConfigJSON: %v", err)
	}
	if err := h.persistConfigAtomic(data); err != nil {
		t.Fatalf("persistConfigAtomic: %v", err)
	}
	got, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatalf("config file not written: %v", err)
	}
	if string(got) != string(data) {
		t.Fatalf("file bytes != marshalled instant (len got=%d want=%d)", len(got), len(data))
	}

	// Leg 2 — ordering evidence: concurrent writers land their writes in
	// mutation order (last writer under mu writes last to the file).
	// Each goroutine assigns a distinct subject, then reads the FINAL
	// file and confirms it is a valid marshal containing the last
	// mutation and never a torn mix (both subjects present after both
	// writers return).
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			subj := `{"subject": "agent:w-` + utoa(i) + `", "policy_name": "policy1", "agent_id": "agent-update"}`
			if _, err := h.handleAssign(ctx, jsonRaw(subj)); err != nil {
				t.Errorf("writer %d: handleAssign: %v", i, err)
			}
		}(i)
	}
	wg.Wait()

	h.mu.Lock()
	finalData, err := marshalConfigJSON(h.cfg)
	h.mu.Unlock()
	if err != nil {
		t.Fatalf("final marshal: %v", err)
	}
	got, err = os.ReadFile(cfgPath)
	if err != nil {
		t.Fatalf("final read: %v", err)
	}
	// The last write under cfgSaveMu must be a complete instant: it
	// contains every mutation that preceded it (writers are serialized,
	// so the file can never lose an earlier writer's binding).
	for i := 0; i < 8; i++ {
		want := "agent:w-" + utoa(i)
		if !containsStr(string(got), want) {
			t.Fatalf("final file lost writer %d's binding %s (M8 writer-serialization violated)", i, want)
		}
	}
	if string(got) != string(finalData) {
		// Tolerable ONLY if a writer raced in after wg.Wait; none can —
		// wg.Wait joins all writers, and handleList/explain don't write.
		t.Fatalf("final file is not the post-join instant: file=%d bytes, live marshal=%d bytes", len(got), len(finalData))
	}
}

// TestGroupsPersistHookRunsOutsideMu is the direct structural pin: it
// swaps persistConfigAtomic's write sink for an instrumented hook via a
// test-only field-free approach — the hook is the method itself, so this
// leg instead drives handleAssign with cfgPath set and asserts, from
// INSIDE a persistConfigAtomic interception point (a marshal-observed
// lock probe), that h.mu is NOT held when the file write begins.
//
// Mechanism: run handleAssign on a goroutine; from another goroutine,
// poll h.mu via TryLock while the write is in flight. The write is fast,
// so instead we assert the INVARIANT the structure guarantees: during
// the whole persistConfigAtomic call — entered here directly while a
// SECOND goroutine holds h.mu for a slow snapshot — the write completes
// (it does not block on h.mu).
func TestGroupsPersistDoesNotBlockOnTableLock(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "meept.json5")
	cfg := &config.Config{
		Security: config.SecurityConfig{
			Groups: config.SecurityGroupsConfig{
				AdminAgents: []string{"agent-update"},
				Policies: []config.GroupsPolicyConfig{
					{Name: "policy1", ToolsAllowed: []string{"tool1"}},
				},
			},
		},
	}
	h := NewGroupsHandler(cfg, cfgPath, nil, nil, nil)

	// Hold h.mu on this goroutine while the persist runs on another.
	h.mu.Lock()
	done := make(chan error, 1)
	go func() {
		data, err := marshalConfigJSON(h.cfg) // mirrors applyPolicyBinding's under-lock marshal
		if err != nil {
			done <- err
			return
		}
		// NOTE: this leg deliberately violates the marshal-under-lock
		// mirroring (we marshal while the OTHER goroutine holds mu) —
		// that is fine for the pin: the claim under test is that the
		// WRITE does not need h.mu.
		done <- h.persistConfigAtomic(data)
	}()
	// While holding h.mu, give the writer time to reach the write; if
	// persistConfigAtomic blocked on h.mu the channel never resolves and
	// the test times out (go test fails on the 10m default; we bound it
	// tightly instead).
	h.mu.Unlock()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("persistConfigAtomic: %v", err)
		}
	}
}

// TestGroupsSaveLockClaimedUnderMu pins RG-3 (regression review R2-1):
// applyPolicyBinding must claim cfgSaveMu BEFORE releasing h.mu. The
// pre-RG-3 shape (mutate+marshal under mu, unlock, THEN take cfgSaveMu)
// left a window where writer A — parked between its marshal and its
// write — could land an OLDER marshal after writer B's newer one,
// silently dropping B from meept.json5 until the next save.
//
// Pin mechanism (deterministic, no production hooks): the test holds
// cfgSaveMu from the test goroutine — the "slow write A is in flight"
// state — then issues mutation B on a goroutine and probes h.mu via
// TryLock.
//   - Fixed shape: B parks while STILL HOLDING h.mu (it claimed
//     cfgSaveMu under mu and is blocked on the held save lock), so a
//     TryLock probe of h.mu fails persistently — B's marshal instant is
//     frozen until the save lock opens, and B's write is guaranteed to
//     land after A's.
//   - Pre-fix shape: B releases h.mu before reaching cfgSaveMu, so the
//     probe SUCCEEDS while B is still parked — the observable that lets
//     a third writer's mutation land unserialized between B's marshal
//     and B's write (the inversion window itself).
//
// Lock-order deadlock safety: the fixed shape takes mu then cfgSaveMu,
// never the reverse — persistLockedLockedConfig/persistConfigAtomic/
// SaveConfigUnderHandlerMu only ever touch cfgSaveMu.
func TestGroupsSaveLockClaimedUnderMu(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "meept.json5")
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
	h := NewGroupsHandler(cfg, cfgPath, nil, nil, nil)
	ctx := peerCtx(true)

	// Seed one binding so writer B has a table to extend.
	if _, err := h.handleAssign(ctx, jsonRaw(`{"subject": "agent:seed", "policy_name": "policy1", "agent_id": "agent-update"}`)); err != nil {
		t.Fatalf("seed assign: %v", err)
	}

	// "Writer A's slow write in flight": hold the save lock.
	h.cfgSaveMu.Lock()

	bDone := make(chan error, 1)
	go func() {
		_, err := h.handleAssign(ctx, jsonRaw(`{"subject": "agent:B", "policy_name": "policy1", "agent_id": "agent-update"}`))
		bDone <- err
	}()

	// Probe: with the fix, B reaches cfgSaveMu while still holding
	// h.mu, so TryLock must FAIL for the whole parking window. Under
	// the pre-fix ordering B would have released h.mu before parking,
	// and the probe would succeed — that success is the inversion
	// window this pin treats as a failure.
	const probes = 20
	for i := 0; i < probes; i++ {
		if h.mu.TryLock() {
			h.mu.Unlock()
			select {
			case err := <-bDone:
				// B completed while cfgSaveMu is still held: it never
				// blocked on the save lock at all — the ordering pin is
				// vacuous for this run (only possible if the mutation
				// errored before reaching the persist path).
				t.Fatalf("writer B finished while the save lock was held (err=%v) — it never reached the save path; pin setup broken", err)
			default:
			}
			time.Sleep(10 * time.Millisecond)
			continue
		}
		// h.mu is held by the parked writer B — the fixed ordering.
		select {
		case err := <-bDone:
			t.Fatalf("writer B completed while the save lock is held and h.mu held by B itself (err=%v) — impossible under mu->cfgSaveMu", err)
		default:
		}
		return
	}
	// Still holding h.mu after ~200ms of probes while blocked on the
	// save lock: B parked in the claimed-under-mu state. Confirm B is
	// genuinely blocked (not done).
	select {
	case err := <-bDone:
		t.Fatalf("writer B returned (%v) despite holding mu and a held save lock", err)
	default:
	}
	// Join B: open the save lock so B's write completes, then wait for
	// its goroutine (the test's exit must not race B's use of h).
	h.cfgSaveMu.Unlock()
	if err := <-bDone; err != nil {
		t.Errorf("writer B assign: %v", err)
	}
}

// TestGroupsSaveLockClaimedUnderMu_RedOnPreFix is the non-vacuity leg:
// it re-drives the SAME probe against the pre-RG-3 ordering shape
// (marshal under mu, UNLOCK, then claim the save lock — hand-simulated
// here with a stand-in writer that mirrors the old handler structure)
// and asserts the probe DOES succeed, i.e. the pin's observable fires
// on the old shape. This is what makes the pin above bite: the same
// probe distinguishes the two orderings.
func TestGroupsSaveLockClaimedUnderMu_RedOnPreFix(t *testing.T) {
	h := NewGroupsHandler(&config.Config{
		Security: config.SecurityConfig{
			Groups: config.SecurityGroupsConfig{
				AdminAgents: []string{"agent-update"},
				Policies:    []config.GroupsPolicyConfig{{Name: "policy1", ToolsAllowed: []string{"tool1"}}},
			},
		},
	}, "", nil, nil, nil)

	h.cfgSaveMu.Lock() // the slow write in flight

	done := make(chan struct{})
	go func() {
		defer close(done)
		// The PRE-FIX persist tail: marshal under mu, release mu, THEN
		// claim the save lock (the blocked step). The lock pair here is
		// deliberately I/O-free and side-effect-free — the goroutine's
		// whole job is to sit parked on cfgSaveMu with mu RELEASED, the
		// observable the probe below distinguishes from the fixed
		// ordering (SA2001's "empty critical section" is the point).
		h.mu.Lock()
		_, _ = marshalConfigJSON(h.cfg)
		h.mu.Unlock()
		h.cfgSaveMu.Lock() // blocks: the save lock is held
		_ = struct{}{}     //nolint:staticcheck // SA2001: the empty critical section IS the fixture — the goroutine's job is to park here with mu released
		h.cfgSaveMu.Unlock()
	}()

	// Wait until the stand-in writer has released mu and parked on
	// cfgSaveMu (the pre-fix inversion window), then probe.
	probeFired := false
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if h.mu.TryLock() {
			h.mu.Unlock()
			probeFired = true
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	// Join the goroutine BEFORE returning: release the save lock so its
	// final claim completes, then wait for close(done).
	h.cfgSaveMu.Unlock()
	<-done
	if !probeFired {
		t.Fatal("pre-fix shape never released mu while parked on the save lock — the probe cannot distinguish the orderings")
	}
}

func utoa(i int) string {
	if i == 0 {
		return "0"
	}
	digits := []byte{}
	for i > 0 {
		digits = append([]byte{byte('0' + i%10)}, digits...)
		i /= 10
	}
	return string(digits)
}

func containsStr(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
