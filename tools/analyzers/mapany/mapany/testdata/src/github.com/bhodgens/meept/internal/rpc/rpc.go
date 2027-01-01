// Package rpc is the analysistest GOPATH-loader fixture for the mapany
// analyzer gate. It mirrors the production import path
// (github.com/bhodgens/meept/internal/rpc) so -seampkgs selects it, and it
// pins the B2-1 owner keys and the baseline ratchet behavior:
//
//   - baselinedFn: 1 occurrence, baseline 1 -> silent (at baseline).
//   - grownFn: 2 occurrences, baseline 1 -> one finding at the second one.
//   - newFn: 1 occurrence, absent from baseline -> baseline 0, now 1.
//   - Holder.Extra: struct field type outside any FuncDecl -> owner "pkgvar".
//   - Holder.Method: method returning map[string]interface{} -> owner
//     "Holder.Method".
//
// Every // want comment quotes the C3 diagnostic text as a regular
// expression (analysistest unquotes the string before compiling).
package rpc

// baselinedFn has exactly one map[string]any type expression and a baseline
// entry of 1, so it must produce no finding.
func baselinedFn() map[string]any {
	return nil
}

// grownFn has two map[string]any type expressions and a baseline entry of 1,
// so only the excess (second) occurrence is reported with now 2.
func grownFn() map[string]any {
	var m map[string]any // want "new map\\[string\\]any in seam package github.com/bhodgens/meept/internal/rpc: grownFn baseline 1, now 2"
	return m
}

// newFn has one map[string]any occurrence and no baseline entry (baseline 0).
func newFn() map[string]any { // want "new map\\[string\\]any in seam package github.com/bhodgens/meept/internal/rpc: newFn baseline 0, now 1"
	return nil
}

// Holder carries a map[string]any struct field. A type expression outside
// any FuncDecl is owned by "pkgvar".
type Holder struct {
	Extra map[string]any // want "new map\\[string\\]any in seam package github.com/bhodgens/meept/internal/rpc: pkgvar baseline 0, now 1"
}

// Method returns map[string]interface{}, a zero-method interface counted the
// same as any per B2-1. A pointer-receiver method is owned by Type.Method.
func (h *Holder) Method() map[string]interface{} { // want "new map\\[string\\]any in seam package github.com/bhodgens/meept/internal/rpc: Holder.Method baseline 0, now 1"
	return nil
}
