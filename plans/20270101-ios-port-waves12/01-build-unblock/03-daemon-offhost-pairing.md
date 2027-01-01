# Daemon Off-Host Pairing and Cert Fingerprint - Implementation Leaf

> **For the implementing agent:** You are the implementer for this leaf.
> Implement ALL tasks below using TDD. Do NOT commit. Do NOT run git add.
> Do not use read_file on existing source files - explore with search_files or
> terminal cat. After writing a file, do NOT read it back - write once and stop.
> Report what you built, files touched, verify output, and any deviations.

## Meta

- **Parent:** `../orchestrator.md` (branch 01)
- **Scope:** Add transport.http.allow_remote_pairing (L1), allow non-loopback pairing only when set, and add cert_sha256 to pairing responses (C2). Make the gate tests pass.
- **Dependencies:** 00T gate
- **Estimated Context:** 35K
- **Budget:** wall 25m | tool calls 100 | thinking full
- **Budget exceptions:** none
- **Concurrency Group:** A

## Goal

Make the daemon able to pair a remote phone when the operator opts in, and hand out its TLS certificate SHA-256 so the phone can pin it. Default behaviour (loopback-only) must not change.

## Context

`internal/comm/http/pairing.go` gates handleStatus (:213) and handleExchange (:231) with isLoopbackRequest (:145 in main_config_handlers.go). The Server config carries `FingerprintFile` (server.go:80) and `setupTLSFingerprint` (setup_pairing.go:256) shows the hex SHA-256 convention via LoadCertFingerprint. Add flag `AllowRemotePairing` on the pairing service (set from `HTTPTransportConfig.AllowRemotePairing`, internal/config/schema_daemon.go:220 struct) and the fingerprint from the server cert. Find the ServerConfig assembly site with `grep -rn "WithPairing" internal cmd`.

## Verified Anchors

- `internal/comm/http/pairing.go:15,203-224,230-262` - `internal/comm/http/main_config_handlers.go:145` isLoopbackRequest - `internal/comm/http/setup_pairing.go:256` setupTLSFingerprint - `internal/comm/http/server.go:80,3166` FingerprintFile/ensureFingerprint - `internal/config/schema_daemon.go:220-243` HTTPTransportConfig

## Interface Contracts (From Parent)

### What This Leaf Exposes

```
// pairing JSON keys (C2): status adds cert_sha256; exchange adds cert_sha256 alongside api_key
// config: HTTPTransportConfig.AllowRemotePairing bool `json:"allow_remote_pairing" toml:"allow_remote_pairing"`
```

### What This Leaf Consumes

- C2 pairing protocol, L1 flag (see `../master.md`, `../orchestrator.md`)
- Gate tests from 00T (do not modify)

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Add AllowRemotePairing config field and wire it | Modify: `internal/config/schema_daemon.go`, server/pairing wiring site | `go test ./internal/config/...` | field missing | config decodes the flag; pairing service receives it | Given JSON5 with transport.http.allow_remote_pairing true; When config loads; Then field is true |
| T2 | Gate pairing handlers on loopback OR flag | Modify: `internal/comm/http/pairing.go` | `go test ./internal/comm/http/ -run TestPairing` | gate tests fail (remote 403 always) | remote 403 when flag false; allowed when flag true; loopback always allowed | Given flag true; When remote exchanges valid code; Then 200 api_key |
| T3 | Add cert_sha256 to status and exchange | Modify: `internal/comm/http/pairing.go` (+ fingerprint source) | `go test ./internal/comm/http/ -run TestPairing` | key missing | both responses carry 64-hex cert_sha256 (empty omitted only when cert unavailable) | Given a loaded cert; When status/exchange 200; Then cert_sha256 matches LoadCertFingerprint |
| T4 | Document the LAN dev setup and warn on startup | Modify comments in `config/meept.json5` (example only) + pairing startup log | `go test ./internal/comm/http/... ./internal/config/...`; `gofmt -l internal` | no operator guidance | startup logs a warning once when remote pairing is enabled; no secrets logged | Given flag true; When server starts; Then warning line names the exposure |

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

Do not relax `/api/v1/config/main` here (that is wave 3 parity work). Keep the 403 message text identical when the flag is false so existing tests and docs stay valid.
