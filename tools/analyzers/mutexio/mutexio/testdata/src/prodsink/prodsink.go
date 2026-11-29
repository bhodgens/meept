// Package prodsink pins RG-9/R2-3: the PRODUCTION fully-qualified sink
// names (github.com/bhodgens/meept/internal/rpc.saveConfigAtomic /
// .atomicWrite) are registered in sinkFuncs, so calls to the fixture at
// testdata/src/github.com/bhodgens/meept/internal/rpc (whose ImportPath
// equals the production path under analysistest's GOPATH loader) flag
// exactly like the real wrappers would.
package prodsink

import (
	"sync"

	rpc "github.com/bhodgens/meept/internal/rpc"
)

// The fixture import above is commented in source form below: analysistest
// enforces the internal/ visibility rule against the FIXTURE GOPATH, and
// prodsink is not under github.com/bhodgens/meept/... so the import cannot
// resolve here. The pin instead lives in the fixture package at
// testdata/src/github.com/bhodgens/meept/internal/rpc itself — a package
// WITH that import path calling its own sinks (the exact posture of the
// production callers, which live IN that package).

// violationProdSaveUnderLock: the production FQN under a mutex — the
// exact defect class the M8/RG-9 table exists to catch. Deleting the
// production entries from sinkFuncs turns this pin red.
func violationProdSaveUnderLock() {
	var mu sync.Mutex
	mu.Lock()
	_ = rpc.SaveConfigAtomicProbe("/tmp/cfg", []byte("y")) // want `mutexio: SaveConfigAtomicProbe called while holding a mutex`
	mu.Unlock()
}

// violationProdAtomicUnderLock: second production FQN, same posture.
func violationProdAtomicUnderLock() {
	var mu sync.Mutex
	mu.Lock()
	_ = rpc.AtomicWriteProbe("/tmp/cfg", []byte("y")) // want `mutexio: AtomicWriteProbe called while holding a mutex`
	mu.Unlock()
}

// cleanProdSinkOutsideLock: same sink, NO lock — silent.
func cleanProdSinkOutsideLock() {
	_ = rpc.SaveConfigAtomicProbe("/tmp/cfg", []byte("y"))
}
