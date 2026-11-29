package omni

import "sync"

// Registry of omni vendor adapters (master.md C-O1; owner decision R1
// registry inversion). Registration is INIT-TIME ONLY — Register panics
// on a duplicate name so a wiring mistake fails at process start, never
// mid-call. This package owns no goroutines.
var (
	regMu   sync.Mutex
	regByID = map[string]Adapter{}
)

// Register adds a to the adapter registry under a.Name(). It panics on
// a duplicate name (init-time-only guard, C-O1). Adapters register from
// package init / child construction per the A2 placement pin (doc.go).
func Register(a Adapter) {
	regMu.Lock()
	defer regMu.Unlock()
	name := a.Name()
	if _, dup := regByID[name]; dup {
		panic("omni: duplicate adapter registration: " + name)
	}
	regByID[name] = a
}

// Lookup resolves a vendor name (the keysWire omni_vendor value) to its
// registered Adapter; ok is false when no adapter is registered under
// that name (C-O1).
func Lookup(vendor string) (Adapter, bool) {
	regMu.Lock()
	defer regMu.Unlock()
	a, ok := regByID[vendor]
	return a, ok
}
