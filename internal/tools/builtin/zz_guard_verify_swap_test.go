package builtin

// Test-side arm/disarm for the editGuardVerifyHook seam declared in
// editguard_verify_seam.go, plus the lsp_writethrough divergence-report
// interceptor. The returned restore func MUST be deferred so package-level
// state never leaks between tests.

import (
	"sync"
)

var (
	verifySwapMu sync.Mutex
)

// guardDefaultVerifySwap arms a BEFORE-hook on the guard verify seam for the
// duration of a test. fn receives the verifier's (path, want) arguments; the
// on-disk bytes are whatever the test has made them, so poisoning the file
// inside fn simulates on-disk divergence through the REAL hash-compare.
// Passing nil restores pass-through.
func guardDefaultVerifySwap(fn func(path string, want []byte) error) func() {
	verifySwapMu.Lock()
	prev := editGuardVerifyHook
	verifySwapMu.Unlock()
	editGuardVerifyHook = fn
	return func() {
		verifySwapMu.Lock()
		defer verifySwapMu.Unlock()
		editGuardVerifyHook = prev
	}
}

// swapNotifyVerifyDivergence swaps the lsp_writethrough divergence reporter
// for a scripted interceptor, returning the restore function.
func swapNotifyVerifyDivergence(fn func(site string, path string, err error)) func() {
	verifySwapMu.Lock()
	prev := notifyVerifyDivergence
	verifySwapMu.Unlock()
	notifyVerifyDivergence = fn
	return func() {
		verifySwapMu.Lock()
		defer verifySwapMu.Unlock()
		notifyVerifyDivergence = prev
	}
}
