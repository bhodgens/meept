// Package strictjson provides mode-aware JSON decoding for typed seams (C1).
//
// It decodes JSON into typed structs in one of three modes — Lenient, Warn, or
// Strict — and reports unknown JSON object keys. Policy resolves the active
// mode per seam id (C2) from the MEEPT_STRICT_DECODE environment override
// (off|warn|strict, empty => seam default Warn). The package imports the Go
// standard library only.
package strictjson
