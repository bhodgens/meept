# Go-Live Levers (behavior changes now live on main)

Operator/auditor index of the four behavior-changing changes currently
live on main, each with what changed, its observable consequence, the
exact revert lever (symbol + file), and the commit that landed it. Use
this to find the lever without re-deriving it from commit archaeology.
Written 2026-12-09 (fixwave 2026-12-08); verify each symbol still
exists at the cited file before reverting.

## 1. Outbound TLS floor 1.3

- **Commit:** 3c1e8b344
- **What changed:** the LIVE outbound dial path
  (`internal/transport/http_client.go` `NewHTTPClient` ->
  `http.Transport.TLSClientConfig.MinVersion`) floors at TLS 1.3. The
  #230 floor had landed only in `internal/security`
  `ServerTLSConfig`/`ClientTLSConfig`, which had zero production
  callers; this closes the real path.
- **Observable consequence:** an outbound HTTPS peer that cannot
  negotiate TLS 1.3 fails the dial (`tls: protocol version not
  supported` class). Pre-change, peers down to TLS 1.2 connected.
- **Revert lever:** `DefaultTLSMinVersion` in
  `internal/transport/http_client.go` (const; set it back to
  `tls.VersionTLS12`). Per-caller override without touching the
  default: `WithTLSMinVersion` option on the client config.
- **Related pins:** `internal/security/tls_floor_pin_test.go`
  (constructor floors), `e2e/suites/security-tls/`
  (default-floor e2e contract).

## 2. WS subscribe ownership rejection

- **Commits:** 3705059aa (upgrade identity capture + auth-path pins),
  ead4fe1fc (rejection flip, owner decision 2026-12-08)
- **What changed:** `handleWSSubscribe` in
  `internal/comm/http/server.go` REJECTS (was log-only) when
  `wsSubscribeOwnershipViolation(sessionID, userID)` is true: an
  identified client cannot subscribe to a session it does not own.
  The decision function also treats an UNKNOWN session id (store
  wired, `GetForViewer` resolves nothing) as a violation, so
  foreign-owned and nonexistent probes are indistinguishable
  (byte-identical fixed error frame). Unowned legacy rows
  (`owner_id==""`) and deployments with no wired store stay
  unrestricted; connections without an identity (legacy key path)
  never reach the check.
- **Observable consequence:** an identified WS client subscribing to a
  foreign-owned (or unknown) session id receives
  `{"type":"error","data":{"message":"forbidden: session not owned by
  you"}}`, gains no grant, and gets no `subscribed` ack. Multi-user
  GUIs see foreign sessions' events stop arriving on their WS.
- **Revert lever:** the ownership check in `handleWSSubscribe` —
  `s.wsSubscribeOwnershipViolation(sessionID, userID)` gate in
  `internal/comm/http/server.go` (~:3210; helper at ~:3328). Removing
  the gate returns to log-only; narrowing `wsSubscribeOwnershipViolation`
  to drop the unknown-id branch restores distinguishability.

## 3. Origin stamps move sessions between TUI/GUI buckets

- **Commits:** 8140c1c58 (OriginDaemon mint stamp on the
  conversation-only backstop + fork inherits source origin),
  1e40d2e6c (delegate children mint OriginAgent rows)
- **What changed:** sessions minted by daemon-internal machinery (the
  `EnsureSessionRow` conversation-only backstop, `internal/session/store_upsert.go`)
  are stamped `origin="daemon"` (`OriginDaemon`, mint branch only —
  existing rows are never re-stamped), and every delegate child now
  mints a backing sessions row stamped `origin="agent"`
  (`DelegateManager.Spawn` -> `ensureChildSessionRow`,
  `internal/agent/delegate.go`, skipped for acp children). Forks
  inherit the source origin. Combined with the earlier surface stamps,
  the TUI/GUI origin filters (`session.list origin_any`,
  `?origin=`) now actually bucket these rows instead of leaving them
  in the legacy `""` bucket.
- **Observable consequence:** previously invisible sessions now appear
  under `origin_any=["agent"]` / `["daemon"]` filters (a spawn/fork
  delegate child shows up in the agent bucket); sessions created
  without a client identity show `origin="daemon"` in listings;
  forking a `cli` session yields a `cli` row. Anyone relying on those
  rows landing in the unfiltered legacy bucket sees them move.
- **Revert lever:** `Origin: OriginDaemon` in the mint branches of
  `internal/session/store_upsert.go` (remove to mint `""` again);
  `m.ensureChildSessionRow(conversationID, req.AgentID)` call in
  `internal/agent/delegate.go` `Spawn` (~:657; helper `ensureChildSessionRow`
  ~:377 — remove the call to stop minting agent rows);
  `Origin: source.Origin` in `ForkSession` (both stores,
  `internal/session/`) to restore `""` forks.
- **Related pins:** `TestEnsureSessionRow_MintsDaemonOrigin`,
  `TestDelegateSpawn_MintsAgentOriginRow` + neighbors
  (`internal/agent/delegate_origin_stamp_test.go`),
  `TestSQLiteStore_ForkSession_InheritsOrigin`.

## 4. Tier-3 escalation gate enforces the live constitution after rehire

- **Commit:** 1e40d2e6c (same commit as lever 3's agent half — the
  daemon-side fix is in its `internal/daemon/components.go` hunk)
- **What changed:** `escalationGateForTier` in
  `internal/daemon/components_lifecycle.go` now prefers the LIVE
  constitution `decideTier3` passes on every decision (the pointer
  `GoalLoop.SetConstitution` replaces on amend / rehire-over-live-loop);
  the hire-time snapshot is only a fallback when live is nil. Before,
  the closure always evaluated its construction-time copy — a rehire
  over a live tier-3 loop enforced the OLD charter at the escalation
  gate while Assess/Decide used the NEW one (split-brain charter,
  bughunt 2026-12-08 M8).
- **Observable consequence:** after amending a tier-3 employee's
  constitution (or rehiring over its live loop), a candidate that
  previously escalated to plan signoff can now execute directly under
  the relaxed new charter (or vice versa — tighten and the same
  candidate starts escalating). Escalation decisions track the charter
  currently in force, not the hire-time one.
- **Revert lever:** the `if live != nil { constitution = live }`
  preference inside `escalationGateForTier`'s returned closure in
  `internal/daemon/components_lifecycle.go` — delete it (leave
  `constitution := hireSnapshot`) to restore the snapshot-bound gate.
- **Related pins:** `TestEscalationGateUsesLiveConstitutionAfterRehire`
  + neighbors (`internal/daemon/escalation_gate_live_constitution_pins_test.go`;
  the pins document the revert-shaped red proof).
