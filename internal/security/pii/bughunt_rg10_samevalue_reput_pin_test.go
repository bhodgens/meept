// Bughunt 2026-11-27 regression review RG-10 (R2-4, LOW).
//
// The S-7 pin re-Puts with a DIFFERENT value ("SSN-999-88-7777"), which
// derives a DIFFERENT forwardKey — so the refreshed row's fwd entry is
// NOT in expFwd and the blind `for _, k := range expFwd { delete(st.fwd,
// k) }` never touches it. The blind-prune defect survives that pin.
//
// The defect this pin catches: a re-Put of the same (session, token)
// with the SAME value and class (the documented "idempotent update"
// shape) derives the IDENTICAL forwardKey, so the refreshed row's fwd
// entry IS in expFwd (collected because the row was expired at collect
// time). The blind prune deleted it while st.mem kept the row: Resolve
// still worked but TokenFor lost the mapping until restart.
//
// Revert the fwd prune's re-check in sweepDeleteAndPrune to a blind
// delete and the TokenFor assertion below fails.
package pii

import (
	"testing"
	"time"
)

func TestSwapStore_SameValueRePutKeepsForwardIndex_RG10(t *testing.T) {
	st, err := NewSwapStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewSwapStore: %v", err)
	}
	defer st.Close()

	st.SetRestoreWindow(5 * time.Second)

	// Row A expires (1s window). The sweep that catches it is driven
	// MANUALLY (collect-then-sweepDeleteAndPrune, same as the S-7 pin),
	// so the timing is fully deterministic: no concurrent Put sweep can
	// refresh the row between our collect and our re-Put.
	if err := st.Put("sess", "tok", "SSN-111-22-3333", "ssn"); err != nil {
		t.Fatalf("put A: %v", err)
	}
	time.Sleep(6 * time.Second) // A is past its (5s) window.

	st.mu.Lock()
	now := time.Now().UnixMilli()
	var expMem []string
	var expFwd []string
	var expDisk []expiredDiskRow
	for k, row := range st.mem {
		if expiredLocked(row, now) {
			expMem = append(expMem, k)
			if sid, _, ok := splitStoreKey(k); ok {
				expDisk = append(expDisk, expiredDiskRow{sessionID: sid, token: row.Token, expiry: row.Expiry})
			}
		}
	}
	for k, tok := range st.fwd {
		sid, _, ok := splitStoreKey(k)
		if !ok {
			continue
		}
		if row, has := st.mem[storeKey(sid, tok)]; !has || expiredLocked(row, now) {
			expFwd = append(expFwd, k)
		}
	}
	st.mu.Unlock()
	if len(expFwd) != 1 || len(expMem) != 1 {
		t.Fatalf("pin setup: sweep collected mem=%d fwd=%d, want exactly 1/1 (fixture broken)", len(expMem), len(expFwd))
	}

	// THE SHAPE THE S-7 PIN CANNOT CATCH: re-Put A with the SAME value
	// and class — the idempotent update. The forwardKey derived here is
	// IDENTICAL to the swept one, so the refreshed row's fwd entry sits
	// in expFwd.
	if err := st.Put("sess", "tok", "SSN-111-22-3333", "ssn"); err != nil {
		t.Fatalf("same-value re-put A: %v", err)
	}

	// Finish the sweep via the REAL production method.
	st.sweepDeleteAndPrune(expMem, expFwd, expDisk)

	// THE PIN: the refreshed row's forward mapping survived.
	if tok, ok := st.TokenFor("sess", "ssn", "SSN-111-22-3333"); !ok || tok != "tok" {
		t.Fatalf("RG-10: TokenFor after same-value re-Put = (%q, %v); the blind fwd prune deleted the refreshed row's identical forwardKey", tok, ok)
	}
	st.mu.RLock()
	_, memOK := st.mem[storeKey("sess", "tok")]
	fwdOK := false
	for _, tok := range st.fwd {
		if tok == "tok" {
			fwdOK = true
		}
	}
	st.mu.RUnlock()
	if !memOK || !fwdOK {
		t.Fatalf("RG-10: same-value re-Put lost mem=%v fwd=%v — the blind prune deleted refreshed mappings", memOK, fwdOK)
	}
	if got, ok := st.Resolve("sess", "tok"); !ok || got != "SSN-111-22-3333" {
		t.Errorf("RG-10: Resolve = (%q, %v), want the same-value re-Put value", got, ok)
	}

	// Still-expired rows did NOT survive: the guard keeps exactly the
	// refreshed rows, it must not turn the sweep into a no-op. A second
	// expired row driven through the guarded prune loses its forward
	// mapping (the re-check only saves REFRESHED rows). Order matters:
	// A is refreshed first (so it is live on the store), C is put and
	// expires, and the manual COLLECT happens BEFORE A's prune-time
	// refresh — then A is refreshed and the prune must keep A while
	// pruning C.
	if err := st.Put("sess", "tok", "SSN-111-22-3333", "ssn"); err != nil {
		t.Fatalf("re-refresh A: %v", err)
	}
	if err := st.Put("sess-c", "tok-c", "value-c", "ssn"); err != nil {
		t.Fatalf("put C: %v", err)
	}
	time.Sleep(6 * time.Second) // C past its (5s) window.

	st.mu.Lock()
	now2 := time.Now().UnixMilli()
	var expMem2, expFwd2 []string
	var expDisk2 []expiredDiskRow
	for k, row := range st.mem {
		if expiredLocked(row, now2) {
			expMem2 = append(expMem2, k)
			if sid, _, ok := splitStoreKey(k); ok {
				expDisk2 = append(expDisk2, expiredDiskRow{sessionID: sid, token: row.Token, expiry: row.Expiry})
			}
		}
	}
	for k, tok := range st.fwd {
		sid, _, ok := splitStoreKey(k)
		if !ok {
			continue
		}
		if row, has := st.mem[storeKey(sid, tok)]; !has || expiredLocked(row, now2) {
			expFwd2 = append(expFwd2, k)
		}
	}
	st.mu.Unlock()
	if len(expFwd2) == 0 {
		t.Fatal("pin setup 2: no expired fwd keys collected (fixture broken)")
	}
	// Refresh A (same value — third exercise of the guard) AFTER the
	// collect: A is live inside the prune, so the guarded prune must
	// keep A while pruning C.
	if err := st.Put("sess", "tok", "SSN-111-22-3333", "ssn"); err != nil {
		t.Fatalf("re-refresh A at prune time: %v", err)
	}
	st.sweepDeleteAndPrune(expMem2, expFwd2, expDisk2)

	if _, ok := st.TokenFor("sess-c", "ssn", "value-c"); ok {
		t.Errorf("RG-10: still-expired row C kept its forward mapping — the guard over-kept")
	}
	var countC int
	if err := st.db.QueryRow(`SELECT COUNT(*) FROM pii_swaps WHERE session_id = 'sess-c'`).Scan(&countC); err != nil {
		t.Fatalf("disk count C: %v", err)
	}
	if countC != 0 {
		t.Errorf("RG-10: still-expired row C survived the guarded sweep (%d rows), want 0", countC)
	}
	// And the REFRESHED row A was untouched by that second sweep.
	if tok, ok := st.TokenFor("sess", "ssn", "SSN-111-22-3333"); !ok || tok != "tok" {
		t.Errorf("RG-10: the second sweep destroyed A's forward mapping (guard must keep refreshed rows)")
	}
}
