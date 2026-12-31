# Setup Credentials and Device Pairing Endpoints - Implementation Leaf

> **For the implementing agent:** You are the implementer for this leaf.
> Implement ALL tasks below. Do NOT commit. Do NOT run git add. Do NOT use
> read_file on existing source files - explore with search_files or
> terminal cat. After writing a file, do NOT read it back. Report files
> touched, verify output, and deviations.

## Meta

- **Parent:** orchestrator.md
- **Scope:** Credential endpoints (write-only) and device pairing/roster
  endpoints for the setup API.
- **Dependencies:** 02-setup-handlers.md
- **Estimated Context:** 80K
- **Budget:** wall [20m] | tool calls [100] | thinking [full]
- **Budget exceptions:** none
- **Concurrency Group:** D

## Goal

Deliver C4 credential routes plus the local-plane pairing flow and device
roster that desktop and (later) mobile clients use.

## Context

- Credential store: `internal/llm/credentials.go` (`Get`, `Set`, `Delete`,
  0600).
- Existing masked read shape: `internal/comm/http/api_handlers.go:1793-1830`.
- Existing first-run pairing service: `internal/comm/http/pairing.go:73`
  (`NewPairingService`), `:230` (`handleExchange`), loopback-only.
- Auth key store: `internal/auth/users.go` (users, keys with Label/Role,
  hashed at rest, raw returned once).
- TLS cert: `$MEEPT_HOME/tls/cert.pem` (self-signed on first run;
  `docs/configuration/production-security.md:39`).

## Verified Anchors

- `internal/llm/credentials.go:44-75` - store methods.
- `internal/comm/http/pairing.go:73-281` - code mint, exchange, loopback guard.
- `internal/comm/http/server.go:1660` - pairing routes registration pattern.
- `internal/auth/users.go` - user/key creation and revocation.
- `cmd/meept/users_cmd.go` - how keys are minted today (CLI reference).

## Interface Contracts (From Parent)

### What This Leaf Exposes

Routes (all under `RequireSetupAdmin` except the pairing exchange):

- `GET  /api/v1/setup/credentials/{provider}` -> `{provider, present, last4, source}`
- `PUT  /api/v1/setup/credentials/{provider}` body `{api_key}` -> same shape
- `DELETE /api/v1/setup/credentials/{provider}` -> 204
- `POST /api/v1/setup/pair/code` (local plane) -> `{code, expires_at, tls_fingerprint, url}`
- `POST /api/v1/setup/pair/exchange` (local plane, unauthenticated, rate
  limited) body `{code, device_name}` -> `{api_key, device_id, instance: {id, url, tls_fingerprint}}`
- `GET  /api/v1/setup/devices` -> `{devices: [{id, name, created_at, last_used_at?}]}`
- `DELETE /api/v1/setup/devices/{id}` -> 204

### What This Leaf Consumes

- C4, C5, C6; `internal/llm.CredentialStore`; `internal/auth`.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Credential endpoints | Create `internal/comm/http/setup_credentials.go`; modify `server.go` routes | `go build ./...` | 404 | builds | PUT stores via `CredentialStore.Set`; GET returns `{present, last4, source}` and never the key; `source` is `credential-store`, `env`, or `none`; DELETE clears; every mutation audited (key redacted) |
| T2 | Pairing code + exchange | Create `internal/comm/http/setup_pairing.go`; modify `server.go` | `go build ./...` | 404 | builds | Code is 8 chars from crypto/rand, 5 minute TTL, single use, never logged; exchange requires a loopback peer, rejects wrong/expired code with 403, mints a human-role key with label = device_name, returns the raw key once |
| T3 | Device roster | Modify `setup_pairing.go` | `make e2e-fast-area AREA=setup-api` | gate RED | GREEN | List returns minted device keys with labels; delete revokes the key and a later request with it returns 401 |

## Self-Verification Checklist

- [ ] `go build ./...` passes
- [ ] `make e2e-fast-area AREA=setup-api` passes
- [ ] No credential value or pairing code appears in logs or audit payloads
- [ ] Exchange is loopback-only and rate limited
- [ ] Gate tests untouched

**DO NOT commit.** The orchestrator handles git.

## Completion Report Format

1. Files touched
2. Verify commands + last 20 lines
3. Deviations

## Review Checklist (For Review Agent)

- [ ] Credential responses match the write-only contract
- [ ] Pairing code entropy, TTL, single use, no logging
- [ ] Revoked device key fails auth afterwards
- [ ] No new unauthenticated route except loopback exchange

Output: APPROVED or gaps with file:line.

## Notes

- Reuse the existing `PairingService` loopback guard and rate limit rather
  than writing new code.
- If the auth store is not configured (single-user install), the exchange
  may mint the dev-key-backed device entry and `devices` returns a single
  entry; keep behavior explicit in the response.
