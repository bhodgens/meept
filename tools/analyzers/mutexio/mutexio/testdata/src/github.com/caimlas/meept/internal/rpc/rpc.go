// Package rpc mirrors the PRODUCTION package path
// (github.com/bhodgens/meept/internal/rpc) under analysistest's GOPATH
// loader, so this fixture's functions resolve to fully-qualified names
// sharing the production package path that the production sink table
// (RG-9/R2-3) keys on. The violation fixtures below call the sinks THE
// WAY THE PRODUCTION CALLERS DO — from inside the same package, by
// plain ident — which is the exact posture of rpc.applyPolicyBinding's
// persist tail.
//
// The exported Probe suffix keeps the fixtures unambiguous; the
// package-path half of the FQN match is what this pin exercises. The
// name half (the table keys the exact lower-case production names) is
// pinned by prod_sinks_pin_test.go's source-level cross-check.
package rpc

import (
	"os"
	"sync"
)

// SaveConfigAtomicProbe mirrors saveConfigAtomic's I/O body.
func SaveConfigAtomicProbe(path string, data []byte) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// AtomicWriteProbe mirrors atomicWrite's body.
func AtomicWriteProbe(path string, data []byte) error {
	return SaveConfigAtomicProbe(path, data)
}

// violationProdSaveUnderLock: the production package-path sink under a
// mutex — the exact defect class the M8/RG-9 table exists to catch.
// Deleting the production package-path entries from sinkFuncs turns
// this want red.
func violationProdSaveUnderLock() {
	var mu sync.Mutex
	mu.Lock()
	SaveConfigAtomicProbe("/tmp/cfg", []byte("y")) // want `mutexio: SaveConfigAtomicProbe called while holding a mutex`
	mu.Unlock()
}

// violationProdAtomicUnderLock: second production package-path sink,
// same posture.
func violationProdAtomicUnderLock() {
	var mu sync.Mutex
	mu.Lock()
	AtomicWriteProbe("/tmp/cfg", []byte("y")) // want `mutexio: AtomicWriteProbe called while holding a mutex`
	mu.Unlock()
}

// cleanProdSinkOutsideLock: same sink, NO lock — silent.
func cleanProdSinkOutsideLock() {
	SaveConfigAtomicProbe("/tmp/cfg", []byte("y"))
}

// exemptedByNolint: the legit serialized shape (production:
// persistLockedLockedConfig under cfgSaveMu) — nolint honored.
func exemptedByNolint() {
	var mu sync.Mutex
	mu.Lock()
	SaveConfigAtomicProbe("/tmp/cfg", []byte("y")) //nolint:mutexio // cfgSaveMu serializes this exact write
	mu.Unlock()
}
