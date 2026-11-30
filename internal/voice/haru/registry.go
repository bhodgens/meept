// Package haru — adapter registry (CH3; omni/registry.go precedent).
package haru

import "sync"

// Registry of Haru engine adapters (master.md CH3; owner decision R1
// registry inversion, mirroring internal/voice/omni/registry.go).
// Registration is INIT-TIME ONLY — Register panics on a duplicate name
// so a wiring mistake fails at process start, never mid-call. This
// package owns no goroutines (leaf 02 scope note).
var (
	regMu   sync.Mutex
	regByID = map[string]Adapter{}
)

// Register adds a to the adapter registry under a.Name(). It panics on
// a duplicate name (init-time-only guard, CH3 — the omni registry
// precedent). Adapters register from package init / child construction
// per the A2 placement pin (doc.go).
func Register(a Adapter) {
	regMu.Lock()
	defer regMu.Unlock()
	name := a.Name()
	if _, dup := regByID[name]; dup {
		panic("haru: duplicate adapter registration: " + name)
	}
	regByID[name] = a
}

// Lookup resolves an engine adapter by name to its registered
// Adapter; ok is false when no adapter is registered under that name
// (CH3; consumed by leaf 04's leg switch).
func Lookup(name string) (Adapter, bool) {
	regMu.Lock()
	defer regMu.Unlock()
	a, ok := regByID[name]
	return a, ok
}
