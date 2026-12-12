# Bughunt 2026-12-08 — Auditor G: docs-truth + invariants

Window: `3fb94a1b9..eec3656b2` (31 commits). Branch main @ `eec3656b2`. READ-ONLY audit; nothing fixed, nothing committed, no git state mutated.

## Context (not findings)

- Working tree carries sibling WIP: `docs/generated/bus-topology.json` and `docs/generated/bus-topology.md` are MODIFIED (43 insertions / 43 deletions — line-number-only hunks, matching the analysis in Finding 1). No uncommitted hunk is reported as a finding. `docs/workflows/hosted-portal.md` is untracked sibling WIP — treated as context per the brief.
- Audit of the COMMITTED tree was done via `git archive HEAD` extracted to `/Volumes/tmp/meept-audit-G-s0Le` (mktemp-created; nothing in the repo touched, nothing deleted).

## Findings

### 1. MEDIUM — committed bus/HTTP topology artifacts are stale at HEAD; the `graphs-check` CI gate exits 1 on the committed tree

- Evidence: `python3 scripts/gen-connectivity-graph.py --check` run in the `git archive HEAD` extraction (`/Volumes/tmp/meept-audit-G-s0Le`) exits **1**: `❌ Stale generated files: bus-topology.json, http-routes.json, bus-topology.md`. The same check in the DIRTY working tree also exits 1, but that conflates sibling WIP; the committed-tree exit code is the authoritative one and it is 1.
- Quantified: the staleness is **line-number drift only**. Comparing committed vs regenerated `bus-topology.json` and `http-routes.json` entry-by-entry: **0 added keys, 0 removed keys, 0 non-line-number content diffs** (28 changed bus entries and 236 changed route entries all differ solely in `"line": N`); `bus-topology.md` is structurally identical modulo digits. No bus topic or HTTP route added by the window is missing.
- Cause: the last generated-artifacts regen is `deaf95099`; 12 commits after it touched `internal/`/`cmd/` (the two plan trees, the MED fixes, the WS-auth fix) without a regen. `.github/workflows/code-quality.yml:95` runs `make graphs-check`, so the committed tree fails the CI gate.
- Exit codes: DIRTY tree = 1 (mixes sibling WIP + this drift); COMMITTED tree (`git archive HEAD`) = 1 (pure line-number drift). Regen was NOT run in the dirty repo — the committed tree's fresh outputs were produced only inside the tmp extraction.
- Severity rationale: MEDIUM not HIGH because zero structural surfaces are missing from the generated docs — it is gate-red noise and line-number debt, not docs lying about topology. But a red hard gate at HEAD is a real defect.

### 2. LOW — `internal/tools/guard` (editguard) has zero documentation outside its own plan tree

- Evidence: `grep -rn editguard docs/ --include=*.md` → **0 hits** (excluding `.hermes/audits/`). `docs/workflows/tool-routing.md`, `dynamic-tools.md`, `toolprov.md`, `change-review.md`, `change-journal.md` never mention the backup/verify net, even though `change-review.md:16` documents the exact write path ("file_edit, write_file, and stage_write register a…") the guard now wraps. `docs/reference/generated/tools.md` documents only `internal/tools` (the gomarkdoc package map at `magefiles/docs.go:62-72` lists 9 packages; `internal/tools/guard` is not among them), so the guard's exported surface is absent from generated refs too.
- Routing-table status: `AGENTS.md:56` routes `internal/tools` (row "Tools") — the subpackage is covered by the parent row and `make agents-check` passes ("coverage: 48 packages listed; no new omissions"), so this is NOT the MEDIUM no-routing-row case. Downgraded to LOW: a shipped, user-visible safety feature (the `[editguard backup: …]` marker appears in model-facing tool results) is discoverable only from `plans/edit-tool-safety-net/`.
- Note: `Guard.BackupsFor` (`internal/tools/guard/guard.go:93`) has no non-test consumer — consistent with the master's "leaf 02 wires no consumer" ruling (revert surfaces are future work), not a wiring gap.

### 3. LOW — `internal/voice/AGENTS.md` echo-guard invariant bullets not updated for a0d0050bd's playback-timing gate

- Evidence: the C1 frame-kind list (`internal/voice/AGENTS.md:56`) still reads "The child sends setup/prompt/interrupt/end/played/clip_ready" — the additive `echo_dropped` frame (`internal/voiceframe/frame.go:227 EventEchoDropped`, emitted by `internal/voicechild/keys.go:523` and decoded daemon-side at `internal/daemon/voice_wiring.go:1393`, rendered by `cmd/meept/voice.go:1671`) is not listed. The echo-guard bullet (`internal/voice/AGENTS.md:789-797`, `1168-1172`) describes the energy-ratio gate but not the new playback-timing precondition (`lastSelfAudioAt` / `echoPlaybackTail`, `internal/voicechild/pipeline.go:365,375,2080`), which a0d0050bd's commit message calls the required "playback timing evidence".
- Root rule: `AGENTS.md:8` "Update a rule and its pointer in the same commit." The code is pinned by tests, so this is doc drift, not a code defect. LOW.
- Related same-class note: `docs/workflows/voice-sidecar.md` / `voicechild.md` also carry no `echo_dropped` coverage.

### 4. LOW — `internal/session/AGENTS.md` carries no origin-contract bullet

- Evidence: `grep -n origin internal/session/AGENTS.md` → 0 relevant hits. The window added a durable store contract (additive `origin` column + backfill in `migrate()`, `SetOrigin` on both stores at `internal/session/store_sqlite.go:2160` / `internal/session/session.go:1018`, `ListFiltered` preserving the `ORDER BY s.archived ASC, s.last_activity DESC` invariant at `store_sqlite.go` ListFiltered) — the AGENTS.md file whose stated job is store invariants (recency layout, restore policy, rename guard) does not mention it. LOW: the contract is well-documented in `docs/workflows/session.md:84-105` and the plan tree; only the package invariant doc is silent.

### 5. NO FINDING (verified clean) — plan-tree COMPLETE claims

Spot-checked 8 deliverables across both trees (brief asked for 5); **every named symbol exists at HEAD**, no truth drift:

- editguard leaf 01: `Guard.Snapshot/Verify/BackupsFor/InitGuard`, nil-safe `DefaultSnapshot/DefaultVerify`, `maxBackups = 20` (`internal/tools/guard/guard.go:23,38,47,73,93,120-127`) — all present; `go test ./internal/tools/guard/ -count=1` → ok.
- editguard leaf 02: all six C2 sites wired — file_edit direct (`file_edit.go:445,449,475`), stale-anchor recovery (`:324,328,339`), session-chain (`:350,354,365`), file_write overwrite (`filesystem.go:690,710,766`), file_delete (`:875,905`), resolve AcceptChange (`resolve.go:267,275`); daemon wiring `guard.InitGuard(filepath.Join(cfg.Daemon.DataDir, "editguard"))` at `internal/daemon/components.go:4226`. 8 integration tests exist (`editguard_integration_test.go:135-486`).
- session-origin leaf 01: `OriginTUI…OriginDaemon` constants + `validOrigins` set (`internal/session/session.go:29-62`), `ListFiltered` on both stores (`session.go:499`, `store_sqlite.go`), `SetOrigin` both stores, backfill UPDATEs in `migrate()` (`store_sqlite.go:437`).
- session-origin leaf 02: stamps at every surveyed site — tui (`internal/tui/rpc.go:607`), cli (`cmd/meept/session.go:172`, `cmd/meept/chat.go:240,309`), gui (`internal/comm/http/api_handlers.go:847`), voice (`internal/voice/binding.go:521,547`), employee (`internal/daemon/employee_chat_session.go:34`), mcp (`internal/comm/http/server.go:3559`), telegram (`internal/comm/telegram/handler.go:111`). (`OriginDaemon` has no creation site — the leaf sanctions that as a "may" default, not a claim.)
- session-origin leaf 03: `handleList` `origin_any` param (`internal/session/session.go:2289-2298`), HTTP `parseSessionListQuery` `OriginAny` (`internal/comm/http/api_handlers.go:866-875,4164`), service `filterByOrigin` + `ListFiltered` (`internal/services/session_service.go:315-337`).
- session-origin leaves 04/05: TUI `originHuman`/`bucketKeysFor` (`internal/tui/models/sessions.go:143`, `sessions_tree.go:49`) + keybindings (`internal/tui/config.go:107-109`); GUI `bucketRowCap` (`session_tree.dart:14`), `originQueryParam` (`session_notifier.dart:42`), `Session.origin` parse (`api_models.dart:714,759`), server-side `?origin=` (`sdk_client.dart:580-590`).
- The `voice-agent-visibility` tree (d09b9b9c1) claims only PENDING in its tracking table (`plans/voice-agent-visibility/master.md:268-274`) — authentically un-started, no false COMPLETE claims to audit. `voice_legs` symbols correctly do not exist yet.

### 6. NO FINDING (verified clean) — commit-message wiring claims

Every wiring claim checked resolved to real code; no false "wired into / covers / registered" claims found:

- `1ee031b98` "wire safety net into six write sites + daemon" — verified (Finding 5, editguard leaf 02).
- `5d18c2ff2` `session list --origin` — `cmd/meept/session.go:44` flag + `origin_any` params (`:54-55`).
- `e28cdfa67` origin filter on session.list + HTTP — verified (Finding 5, leaf 03).
- `69b6e78cb` TUI keys + keybindings registered — `internal/tui/config.go:107-109` `origin_filter`/`group_mode`.
- `f8fb1d73e` GUI dropdown/group/cap — `session_notifier.dart` + `session_tree.dart` verified.
- `a0d0050bd` `echo_dropped` frame + CLI rendering — `voiceframe/frame.go:227`, `voicechild/keys.go:523`, `daemon/voice_wiring.go:1393`, `cmd/meept/voice.go:1665-1673`.
- `1cdc65360`/`d4d6167ba` pins — `internal/security/tls_floor_pin_test.go` exists; `deliverConstitutionToLiveLoop` at `internal/employee/manager.go:1174` (called from the hire seam `:1103`).
- `a7bf9468a` test-only claims — `listenWithRetry` confirmed test-only (`internal/tools/builtin/shell_test.go:838`), as claimed; `backchannel_softened` ordering comment present in `internal/voice/link_test.go:2604`.
- `57cb7aaba` "Manifest registered" — `e2e/manifest.json` carries `session-origin` at lines 22 and 135.

### 7. NO FINDING — generated CLI reference vs `--origin` flag

`docs/reference/generated/` is gomarkdoc output for 9 internal packages (`magefiles/docs.go`); no `cmd/meept` CLI reference is generated at all, so a CLI flag cannot be "missing" from it by design. The flag is documented in the hand-written docs the window updated: `docs/workflows/session.md:102`, `docs/reference/rpc.md:235`, `docs/reference/http-api-complete.md:117`, and `docs/generated/llms-readme-full.txt:37419` (refreshed in `7a9ffc1f1` + `4ae0545e9`). `make docs-check` in the committed-tree extraction exits **0** — the gomarkdoc/llms artifacts are fresh.

### 8. NO FINDING (context) — generator self-test is broken, but pre-existing

`python3 scripts/gen-connectivity-graph.py --selftest` fails PIN 6b/6c identically at window start (`3fb94a1b9` archive) and at HEAD — a broken self-test gate that predates and survives the window unchanged. Reported as context; not a window regression.

## Files read

- `AGENTS.md` (root; routing table, invariants), `internal/session/AGENTS.md`, `internal/comm/AGENTS.md`, `internal/voice/AGENTS.md` (truncated at ~22K+6K of 94K chars), `internal/daemon/AGENTS.md` (auto-injected)
- `plans/edit-tool-safety-net/master.md`, `plans/edit-tool-safety-net/01T-guard-and-tool-tests.md`
- `plans/session-origin-views/master.md` (+ leaf greps), `plans/voice-agent-visibility/master.md` (tracking table + contract lines)
- `scripts/gen-connectivity-graph.py` (check + selftest sections), `magefiles/docs.go` (package maps), `Makefile` (docs-generate/docs-check/graphs targets), `.github/workflows/code-quality.yml` (grep)
- `docs/workflows/session.md`, `tui.md`, `flutter_gui.md` (origin sections), `docs/reference/rpc.md:235`, `docs/reference/http-api-complete.md:117`, `docs/generated/llms-readme-full.txt:37419`; greps over all of `docs/workflows/`, `docs/agents/`, `docs/reference/generated/`, `docs/generated/`
- Code verified at HEAD: `internal/tools/guard/guard.go`, `internal/tools/builtin/editguard_wiring.go`, `file_edit.go`, `filesystem.go`, `resolve.go`, `internal/daemon/components.go:4226`, `internal/session/session.go` (constants, handleList, handleCreate), `store_sqlite.go` (SetOrigin/ListFiltered/backfill/agents projection), `internal/services/session_service.go`, `internal/comm/http/api_handlers.go`, `internal/comm/http/server.go` (handleWebSocket, MCP stamp), `internal/tui/rpc.go`, `config.go`, `models/sessions.go`, `models/sessions_tree.go`, `internal/voice/binding.go`, `internal/daemon/employee_chat_session.go`, `voice_employee.go`, `internal/comm/telegram/handler.go`, `internal/voiceframe/frame.go`, `internal/voicechild/keys.go`, `pipeline.go`, `cmd/meept/session.go`, `chat.go`, `voice.go`, `internal/employee/manager.go`, `internal/security/tls_floor_pin_test.go`, `internal/voice/link_test.go`, `e2e/manifest.json`, `ui/flutter_ui/lib/services/session_notifier.dart`, `sdk_client.dart`, `models/api_models.dart`, `features/sessions/session_tree.dart`, `sessions_list.dart`
- Executed: `gen-connectivity-graph.py --check` in dirty tree (exit 1) and in `git archive HEAD` extraction (exit 1, quantified to line-number-only drift); `make docs-check` in the extraction (exit 0); `--selftest` at both window boundaries (exit 1, pre-existing); `go build ./...` (ok); `go test ./internal/tools/guard/` (ok); `make agents-check` (ok).

## NOT read

- The omitted middle ~66K chars of `internal/voice/AGENTS.md` (haru/opening/prewarm sections beyond the echo/frame bullets)
- `internal/comm/` WS filter implementation beyond the `handleWebSocket` auth hunk; `internal/tui/` session view implementation beyond the grepped symbols
- `docs/reference/generated/agent.md` / `llm.md` / `daemon.md` bodies (only grepped)
- Full bodies of the session-origin leaf docs 00T/01–06 and editguard leaf 01/02 (read master + 01T in full, leaves via grep)
- `menubar/MeeMenuBar` Swift sources (tree claims PENDING; nothing to verify)
- Any test run beyond the two listed above (no full suite; read-only audit)
- The sibling-WIP diff hunks beyond `git diff --stat` (uncommitted = out of scope)
