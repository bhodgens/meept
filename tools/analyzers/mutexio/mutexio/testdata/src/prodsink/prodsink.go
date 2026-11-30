// Package prodsink pins the production-sink diagnostic SHAPE locally: an
// under-lock call to a mutexio sink flags, an outside-lock call stays
// silent. The production fully-qualified sink names are pinned separately
// (and exercised by analysistest) at testdata/src/github.com/bhodgens/meept/
// internal/rpc and by prod_sinks_pin_test.go.
//
// This fixture used to import github.com/bhodgens/meept/internal/rpc and
// call exported Probe symbols that exist ONLY in the analysistest fixture
// package under testdata/src/github.com/bhodgens/meept/internal/rpc — they
// are absent from the production package, so `gosec ./...` (which compiles
// testdata packages in module mode) failed with undefined-symbol errors on
// CI. Define the probe sinks locally instead so the package is
// self-contained and compiles on every platform. The `want` comments below
// are kept intact as the diagnostic-shape contract.
package prodsink

import (
	"os"
	"sync"
)

// SaveConfigAtomicProbe mirrors saveConfigAtomic's I/O body as a local sink.
// It deliberately has no return value: the fixture only exercises the
// mutexio diagnostic shape, so a bare call avoids ignored-error scaffolding.
func SaveConfigAtomicProbe(path string, data []byte) {
	f, err := os.Create(path)
	if err != nil {
		return
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return
	}
	f.Close()
}

// AtomicWriteProbe mirrors atomicWrite's body as a local sink.
func AtomicWriteProbe(path string, data []byte) {
	SaveConfigAtomicProbe(path, data)
}

// violationProdSaveUnderLock: the production FQN under a mutex — the
// exact defect class the M8/RG-9 table exists to catch.
func violationProdSaveUnderLock() {
	var mu sync.Mutex
	mu.Lock()
	SaveConfigAtomicProbe("/tmp/cfg", []byte("y")) // want `mutexio: SaveConfigAtomicProbe called while holding a mutex`
	mu.Unlock()
}

// violationProdAtomicUnderLock: second production FQN, same posture.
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
