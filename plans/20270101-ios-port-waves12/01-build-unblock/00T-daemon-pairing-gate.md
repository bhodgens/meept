# Daemon Remote Pairing Gate Tests - Test Gate Leaf

> **For the implementing agent:** You are the implementer for this leaf.
> Implement ALL tasks below using TDD. Do NOT commit. Do NOT run git add.
> Do not use read_file on existing source files - explore with search_files or
> terminal cat. After writing a file, do NOT read it back - write once and stop.
> Report what you built, files touched, verify output, and any deviations.

## Meta

- **Parent:** `../orchestrator.md` (branch 01, gate)
- **Scope:** Write failing Go tests for the remote pairing flag and cert_sha256 contract (C2, L1). Tests only, no implementation.
- **Dependencies:** none
- **Estimated Context:** 25K
- **Budget:** wall 20m | tool calls 70 | thinking full
- **Budget exceptions:** none
- **Concurrency Group:** GATE

## Goal

Pin the C2 pairing contract with tests that fail until leaf 03 lands: default loopback-only 403, flag-enabled off-host 200, cert_sha256 present and 64 hex chars, code single-use and expiry unchanged.

## Context

Go httptest tests beside `internal/comm/http/pairing.go`. Build a `PairingService` with `NewPairingService`; drive `ServeHTTPForPath` through a request whose RemoteAddr is non-loopback (for example `203.0.113.9:5555`) versus loopback (`127.0.0.1:5555`). The remote-allow switch comes from the pairing service option or config the implementing leaf adds; write tests against the intended exported API and document any name assumption in a comment at the top of the test file.

## Verified Anchors

- `internal/comm/http/pairing.go:213` handleStatus loopback gate - `internal/comm/http/pairing.go:231` handleExchange loopback gate - `internal/comm/http/pairing.go:262` exchange JSON response `{"api_key": key}` - `internal/comm/http/setup_pairing.go:256` setupTLSFingerprint (hex sha256 convention)

## Interface Contracts (From Parent)

### What This Leaf Exposes

## Addenda (dated)

2027-01-01: Go treats a `_ios_test.go` suffix as a GOOS=ios build constraint, so the
first path in the Tasks table (`pairing_gate_ios_test.go`) silently compiles on no
CI host (vet clean, zero tests). Implemented filename is
`internal/comm/http/pairing_gate_remote_test.go` (issue #610). Pinned API addendum:
`SetAllowRemotePairing(allow bool)` and `SetCertFingerprintFn(fn func() string)` on
`*PairingService`; `HTTPTransportConfig.AllowRemotePairing` (json/toml
`allow_remote_pairing`).

```
// new test file: internal/comm/http/pairing_gate_remote_test.go
// asserts C2 JSON keys: cert_sha256 (64 lowercase hex), api_key, pairing, code_outstanding, expires_in_s
```

### What This Leaf Consumes

- C2 pairing protocol (see `../master.md`)
- L1 `transport.http.allow_remote_pairing` (see `../orchestrator.md`)

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Remote status/exchange return 403 by default | Create: `internal/comm/http/pairing_gate_remote_test.go` | `go test ./internal/comm/http/ -run TestPairingRemote` | `AllowRemotePairing`/new option does not exist -> compile fail | tests compile and fail on missing 200/cert_sha256 behavior | Given flag false; When remote calls status/exchange; Then 403 "pairing is restricted to loopback clients" |
| T2 | Flag enabled allows off-host exchange and returns cert_sha256 | Modify: same test | `go test ./internal/comm/http/ -run TestPairingRemote` | status/exchange lack cert_sha256 key | 200 body has api_key + 64-hex cert_sha256; status has cert_sha256 | Given flag true and valid code; When remote exchanges; Then 200 with both fields |
| T3 | Loopback path unchanged and code single-use | same | `go test ./internal/comm/http/ -run TestPairing` | - | existing pairing tests pass; second exchange fails | Given loopback caller; When exchange runs twice; Then first 200, second 403 |

## Self-Verification Checklist

- [ ] All tasks implemented and the verify commands pass
- [ ] Interface contracts satisfied exactly
- [ ] All files at exact specified paths
- [ ] No deviations (or deviations documented in the report)
- [ ] No scope creep - only what the tasks specify
- [ ] Existing desktop tests still pass

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** every created/modified path
2. **Verify command + output:** last 20 lines of each verify command
3. **Deviations:** none or list with rationale
4. **Discovered issues:** any new problem found, with evidence

## Review Checklist (For Review Agent)

- [ ] Every task row implemented; tests passing; gate tests untouched
- [ ] Interface contracts match exactly (signatures, types, paths)
- [ ] Conventions followed; no bugs, no security issues, no secret logging
- [ ] No scope creep; no debug artifacts; no line-number corruption

Output: APPROVED or specific gaps with file + line references.

## Notes

Gate tests freeze at commit. Leaf 03 makes them pass without editing them. If the API name differs, the orchestrator applies the delta rule (pinned contract C2 wins).
