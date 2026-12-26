// Package promotion implements the n8n skill-to-workflow promotion engine:
// the structural policy scanner (contract C6), the promoted-workflow
// registry (C5), and the preview/publish stage machine (C4).
//
// Pure logic only at this layer: the scanner is a deterministic, I/O-free
// function over a workflow graph; state transitions live in plan-file Meta.
package promotion
