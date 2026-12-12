# Neighbor Audit — unaudited-neighbor debt closure (2026-12-09, Auditor N)

Scope: commit groups that landed around the 2026-12-08 wave but were never read.
Audited branch state: `main`, HEAD = `3017ebe80` (the task named `ece8542d0`; two
commits have landed on main since: `6b92b131f`/`3017ebe80`, the jev-voice-supervisor
merge — see Finding 1). READ-ONLY audit; only committed trees read
(`git show <sha>:<path>` / `git diff <range>`), sibling WIP ignored except where a
check had to be attributed (noted inline).

---

## Verdicts

| Commit(s) | Verdict |
|---|---|
| 029f24c01 fix(daemon): multiuser fail-fast | **CLEAN** (1 LOW observation) |
| 7e5c5a5c9 merge voice-agent-visibility | **CLEAN** (1 LOW observation) |
| 1f9ca6c00 docs regen llms-readme | **CLEAN** |
| 3b69f867e docs regen topology/routes/handlers | **CLEAN** (fresh at its own tree; see Finding 1 for HEAD) |
| 99f7f314f docs(workflows): hosted-portal spec | **CLEAN** (1 LOW doc nit) |
| ece8542d0 gosec G202 nosec + selftest prefix | **CLEAN** — regression-checked |

Findings: 0 HIGH, 1 MEDIUM, 3 LOW.

---

## Group 1 — 029f24c01 multiuser fail-fast

Diff read in full (components.go +14/−6, daemon.go +9/−3, new pin test 113 lines).

**Wiring verified at HEAD (`git show HEAD:…`):**
- `internal/daemon/daemon.go` ~1743–1757: the HTTP-composition fallback branch
  (reachable only when `components.UsersSync == nil`, i.e. clustering off) now
  returns `fmt.Errorf("multiuser.enabled is set but the users store failed to load …")`
  after logging. `New()` propagates; caller fails startup.
- `internal/daemon/components.go` 3430–3444: the cluster-pooling construction
  (inside `cfg.Cluster.Enabled && c.DualStore != nil`) now fails component
  construction the same way; `NewComponents` error propagates via
  `daemon.go` ("failed to create components"). The commit message's claim
  ("same class fixed in both the HTTP wiring and cluster pooling construction")
  is accurate — both sites fixed, distinct log lines, same error text.
- Gap-free coverage: if clustering is ON but `DualStore` failed to build, the
  components block is skipped, `UsersSync` stays nil, and the daemon.go fallback
  branch still fires → no path boots with multiuser enabled + broken store.
- `auth.NewStore` (`internal/auth/store.go`) never returns `(nil, nil)` (error →
  `nil, err`; success → non-nil), so the `store == nil` guard in components.go is
  defensive only — harmless.
- Both sites reached and exercised: `go test ./internal/daemon/ -run TestNewMultiUser -v -count=1`
  → both PASS live on this machine.

**Pin quality:** `multiuser_failfast_test.go` is non-vacuous — the red-proof
comment documents both tests failing in the expected direction with the
`return nil, …` reverted; the broken-store arm asserts error text names both
"users store failed to load" and the offending file; the valid-store control
arm guards overcorrection. HTTP is enabled (`127.0.0.1:0`) so the wiring block
executes.

**Finding 3 (LOW) — cluster-pooling branch has no direct pin.** The pin only
exercises the `daemon.go` fallback path (test config has clustering off). The
`components.go` cluster-pooling fail-fast (`components.go:3436-3442`) is fixed
but unpinned; its red-proof is by reading, not execution. Evidence:
`internal/daemon/multiuser_failfast_test.go:44-52` (HTTP-only config). Suggested
next wave: one pin with `Cluster.Enabled=true` or a direct `NewComponents` call.

---

## Group 2 — 7e5c5a5c9 merge + 1f9ca6c00 + 3b69f867e regens

Merge diff read in full (`git diff 7e5c5a5c9^1 7e5c5a5c9`, 22 files). **All
claimed deliverables exist at HEAD with zero further drift** (`git diff 7e5c5a5c9 HEAD`
empty for every surface file):

- **C1 roster keys**: `internal/rpc/roster.go` — `RosterEntry.VoiceLegs`
  (`voice_legs,omitempty`) + `RosterVoiceLeg{leg, tts_voice,omitempty, haru *bool}`.
  `internal/daemon/roster_rpc.go` — snapshot builds `voiceLegs` from
  `c.Config.Voice.EmployeeLeg` (field verified in `internal/config/schema.go`,
  `type EmployeeLegConfig struct` carries `Employee/Leg/TTSVoice/Haru *bool`),
  ghost rule drops unhired ids, config order preserved. HTTP surface
  `GET /api/v1/agents/roster` (`server.go:1808` → `agents.roster` RPC) forwards
  the keys automatically; route pre-existed the merge (verified at `^1`).
- **C2 TUI**: conditional `voice` column (inserted between type/active, rune-safe
  truncation of the U+00B7 token), `voice:` detail line, refit-on-shape-change.
- **C3 GUI**: `VoiceLeg` freezed model + `Agent.voiceLegs`, mic badge with
  tooltip, roster-line voice segment — freezed/g.dart generated files consistent
  (`dart analyze` clean; `flutter test test/features/agents/voice_badge_test.dart`
  → 8/8 pass live).
- **C4 menubar roster parity**: `listAgents()` switched `GET /api/v1/agents` →
  `/api/v1/agents/roster` with forward-compatible `RosterWire` decode (every
  field but `id` optional), type label, speaker marker with shared C2 token,
  constitution merged from per-id detail fetch, pause/resume/trigger gated to
  `isEmployeeLike` rows. `getAgent(id:)` exists (`APIClient.swift:199`).
- **No half-landed leaf**: Go pins present and green
  (`roster_voice_test.go` ×2, `roster_voice_test.go` (rpc) ×3 incl. the R5
  wire-absent pin, `agents_panel_voice_test.go` ×3 — `go test` live ok;
  `go vet ./internal/{rpc,daemon,tui}` clean). Docs (voice.md/tui.md/
  flutter_gui.md/employees.md/menubar README) describe exactly the landed code
  (spot-checked each claim against source, incl. the documented GUI `(+haru)`
  space deviation, present in `agents_tab.dart`).

**Regen commits describe the committed tree:**
- `1f9ca6c00` (llms-readme-full +260): Hosted Portal + voice content present at
  HEAD; `make docs-check` → "All generated docs are up-to-date" (ran live).
- `3b69f867e` (topology/routes/handlers): spot-checked `agents.roster` handler
  line refs — `roster_rpc.go:236` and `rpc/roster.go:141` match committed source
  byte-exactly. Fresh at its own tree.

**Finding 1 (MEDIUM) — bus-topology.json/md stale at current main (CI hard gate
red); introduced AFTER the audited regen by the jev merge.** `make graphs-check`
fails live at HEAD `3017ebe80`: 7 stale line refs, all in
`bus-topology.json`/`.md` — `internal/daemon/components.go` 3129→3130,
1378→1379, 12518→12543 (import + decide-seam hunks from `bfcc0815c`, merged by
`3017ebe80` on 2026-12-09 03:58, i.e. after `3b69f867e` regenerated) and
`internal/agent/handler.go` 4135→4158, 4192→4215, 4218→4241, 4662→4685
(those four are the sibling WIP `+23`-line shift at `handler.go:2719`, NOT
committed — committed `handler.go` is byte-identical to the regen-time tree).
Net: the committed-tree staleness is only components.go (+1/+25 from the jev
merge, which regenerated llms-readme + reference docs but NOT bus-topology).
This is neighbor debt for the next wave, not a defect of the audited commits:
`3b69f867e` was fresh when landed. Fix: `make graphs` (a jev-merge follow-up regen).

**Finding 2 (LOW) — dead wire type in menubar.** `EmployeeListResponse`
(`menubar/MeeptMenuBar/Models/Agent.swift:20`) lost its only decode site when
`listAgents()` switched to `RosterListResponse` (`APIClient.swift:171` area);
now declared and never referenced. Harmless in Swift (unused types compile), but
it is dead code in a file the leaf otherwise kept clean.

---

## Group 3 — 99f7f314f hosted-portal design spec

254-line design doc read in full. It is overwhelmingly DESIGN prose (no
verification owed). Every line that describes EXISTING CODE was checked against
HEAD:

| Doc claim | Verified |
|---|---|
| `isLoopbackRequest` at `main_config_handlers.go:145` | exact line ✓ (`func isLoopbackRequest` at :145; guards config read :69 / write :100 with 403) |
| `identity.go` Bearer + WS subprotocol middleware | ✓ (identity.go:39; `bearer.<key>` subprotocol at server.go:3000/3102) |
| `sessions.owner_id` + `internal/session/owner_store.go` | ✓ (file exists; column in store_sqlite.go) |
| TUI hardcoded to unix RPC socket | substance ✓ (`internal/tui/rpc.go:70` `net.DialTimeout("unix", …)`; socket default `~/.meept/meept.sock`) — but see Finding 4 |
| Flutter endpoint via `--dart-define` (`lib/core/constants.dart`) | ✓ (`fromEnvironment`) |
| Flutter pins daemon TLS cert | ✓ (`daemon_cert_pinner.dart` pins `~/.meept/tls/cert.pem` with `certs/tls.crt` fallback; `DaemonCertPinner` exists) |
| Web build / `pairing_http_web.dart` | ✓ (file exists) |
| `/api/v1/health` | ✓ (server.go:1682; auth-exempt path) |
| `bannedPublicAPIKeys` blocks legacy public keys | ✓ (server.go:54–57, checked at :332) |
| TLS-always daemon, shipped config | ✓ (DefaultConfig `RequireAuth: true`, `TLSCertFile/KeyFile` seeded) |
| `human`-role keys pass ACP gates | consistent with auth store roles (`internal/auth/store.go:149`) |

**Finding 4 (LOW) — stale code pointer in the spec's non-goals.** The doc says
the TUI dials the socket via `internal/tui/app.go → net.DialTimeout`; the dial
actually lives in `internal/tui/rpc.go:70` (`app.go` contains neither
`DialTimeout` nor `meept.sock`). The architectural claim itself is true; only
the file pointer drifted. `docs/generated/llms-readme-full.txt` copies this text
verbatim, so a fix to the workflow doc needs a regen ride-along.

---

## ece8542d0 — regression-clean (read + live re-run)

- `internal/session/store_sqlite.go:958`: nosec widened `G201` → `G201,G202` on
  the `ListFiltered` placeholder join. Read: the line IS string-concat SQL whose
  placeholders are literal `"?"` and every value rides `args` — G202 is the
  correct additional rule; nothing over-suppressed (annotation is line-scoped).
  Live `gosec -quiet ./internal/session/...`: 0 G201/G202 findings; only the two
  pre-existing G104 (LOW) issues at :118/:549, untouched by this commit. The four
  sibling nosec sites (:807, :1963, :2708, :3051) remain G201-only and correct.
- `scripts/gates-speedup-selftest.sh:318`: expects `/tmp/meept2-` — matches the
  committed mint site `scripts/e2e-affected.sh:327`
  (`mktemp -d /tmp/meept2-XXXXXX`; retry wave :367 `/tmp/meept2r.XXXXX`, whose
  path also contains `/tmp/meept2`? — no: `meept2r` also matches the
  `/tmp/meept2` grep? it does not contain `/tmp/meept2-` (hyphen), and the
  selftest only pins PASS-1 dirs, which come from :327). Script syntax-checked;
  full selftest re-run live: **29/29 PASS** including `pass1_per_suite_fresh_tmpdir`.
  The b21792a18 claim (short /tmp names for the macOS ~104-byte socket-bind
  limit) is corroborated by that commit's message and the :366 comment.

---

## Files read

Commits (full diffs): 029f24c01, 7e5c5a5c9 (vs ^1, all 22 files), 99f7f314f,
1f9ca6c00, 3b69f867e, ece8542d0, b21792a18 (corroboration), 3017ebe80/bfcc0815c
(attribution only).
Source at HEAD: internal/daemon/{daemon.go,components.go,multiuser_failfast_test.go,
roster_rpc.go,roster_voice_test.go}, internal/rpc/{roster.go,roster_voice_test.go},
internal/tui/{agents_panel.go,agents_panel_voice_test.go,rpc.go},
internal/comm/http/{server.go,identity.go,auth.go,main_config_handlers.go,
execution_handlers.go}, internal/session/store_sqlite.go, internal/auth/store.go,
internal/config/schema.go (EmployeeLegConfig/Voice/HTTP config), menubar/
{Agent.swift,APIClient.swift,AgentsView.swift,ConfigService.swift,README.md},
ui/flutter_ui/{agents_tab.dart,api_models.dart(+freezed/g),constants.dart,
daemon_cert_pinner.dart,voice_badge_test.dart},
docs/workflows/hosted-portal.md (+ voice/tui/flutter_gui/employees diffs),
docs/generated/* (bus-topology.json/md, http-routes.json, rpc-handlers.json,
llms-readme-full.txt), scripts/{e2e-affected.sh,gates-speedup-selftest.sh},
Makefile, .gitignore n/a.

Live checks run: `go test` (daemon/rpc/tui voice + multiuser pins, -v),
`go vet` (rpc/daemon/tui), `flutter test` voice_badge (8/8), `dart analyze` (clean),
`make docs-check` (green), `make graphs-check` (RED — Finding 1),
`bash scripts/gates-speedup-selftest.sh` (29/29), `gosec ./internal/session/...`.

## What was NOT read

- The jev-voice-supervisor tree itself (bfcc0815c, 3017ebe80 merge content,
  0d2b6add9/f4894ac07/etc.) — outside this audit's scope; read only its
  components.go diff to attribute Finding 1. Its bus-topology staleness is
  flagged, its CODE is not audited — next wave should audit the jev merge.
- Sibling WIP files (handler.go +23, comm/http api_handlers, voicechild, guard,
  session.go, e2e manifest/suites) — uncommitted, explicitly out of scope; the
  handler.go WIP shifts 4 of the 7 graphs-check line refs (attributed above).
- Menubar SPM build not executed (no Xcode run in audit); leaf-04's "SPM build
  clean" claim accepted from plan tracking, decode logic verified by reading.
- gosec full-repo run (only ./internal/session, the touched package).
- `routes` spot-check limited to agents.roster + line refs; http-routes.json
  full freshness relies on graphs-check, which is red for topology only (http
  routes not among the stale set).
