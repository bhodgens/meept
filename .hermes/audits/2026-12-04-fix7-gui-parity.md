# Fixer 7 — GUI/TUI parity surfaces (bughunt 2026-12-04)

Branch: `main`. Audits verified at HEAD before fixing:
`2026-12-04-bughunt-C-voice-tui-gui.md` (C3, C4, C5) and
`2026-12-04-bughunt-G-docs-invariants.md` (G-4, G-5 = C4/C5 GUI halves).

Verification notes (all confirmed live at pre-fix HEAD):
- C3 confirmed: `sessions_detail.dart` `didUpdateWidget` reset ran synchronously while `_loadTrace` had no post-await staleness check — the only guard was `mounted`.
- C5 (TUI half) confirmed: `agentsListMsg` handler replaced `p.agents` wholesale; roster rows (`agents.roster` → `rpc.RosterEntry`) carry no `supervisor_category`.
- C5 (GUI half) confirmed: `grep -rn SupervisorStatusWidget ui/flutter_ui/lib` matched only the defining file.
- C4/G-4 confirmed: no `local haru` anywhere in `ui/flutter_ui/lib`; voice page rendered `row.leg` verbatim.
- C7 skipped per brief (lands in `internal/agent/loop.go`, owned by another fixer).

## Fixes landed (4 commits)

### ee07d3900 — fix(tui): C5 TUI half
- `internal/tui/agents_panel.go`: panel now caches the event-sourced category
  per agent id (`supervisorCategories`); `supervisorStateMsg` writes the cache;
  `agentsListMsg` merges the cache back onto every fresh roster row (merge,
  not overwrite); `agentsDetailMsg` stamps the cache onto the drill-in row
  (agents.get serves no supervisor_category either). Empty category clears both
  row and cache.
- `internal/tui/agents_supervisor_category_test.go` (new): 4 pins — survives
  roster refresh, clear-event stays clear, merge is per-agent, detail stamp.
- `docs/workflows/tui.md`: parity/edge-case note.
- **Red-proof**: the fix commit initially landed contaminated (shared-index
  sweep pulled sibling-staged `internal/llm` files in — 7943878b4, and dropped
  the panel hunk; that stray commit remains in history with correct docs but
  no tui code). Re-landed cleanly as ee07d3900. Before landing ee07d3900, the
  pin file was run against pre-fix HEAD in a scratch worktree: all three
  refresh pins FAILED exactly on the wipe ("roster refresh wiped the
  event-sourced category: got \"\""), then pass with the fix.

### 219bb92db — fix(gui): C3 generation guard (Dart-only, --no-verify)
- `sessions_detail.dart`: `_loadTrace` captures the session id at await entry;
  both apply paths (`rows` and `error`) discard when the captured id no longer
  matches `_currentSessionId`. A stale apply can no longer paint the old
  session's rows into the switched pane or clobber the new fetch's loading
  state.
- Pin: `sessions_detail_test.dart` "bughunt C-3" case — both fetches park on
  test-controlled Completers; A resolves while B's pane is expanded+loading.
  **Vacuous-pin trap found and fixed**: the first draft resolved A after the
  switch while B's pane was collapsed (`_traceExpanded=false`), so the stale
  rows never rendered and the pin passed even with the guard disabled. The
  final pin keeps B expanded/loading — the observable window — and was
  **red-proven by disabling the guard**: `Expected: no matching candidates /
  Actual: Found 1 widget with text containing session a evidence`.

### 8491aeb0a — fix(gui): C4/G-4 haru leg name (Dart-only, --no-verify)
- `voice_page.dart`: `VoicePageState.haruAttached` (per call id, from the same
  telemetry ring the feed renders; cleared on eviction); row tile renders
  `local haru - since <ts>` for a local leg with an attach event. This
  implements the element, so no deviation record is needed (per the brief:
  prefer implementing; implementing closes both C4's status-row half and G-4).
  Note: C4's other half (TUI poll dropping `haru_said`/`stt_deaf`) lives in
  `internal/tui/models/voice.go` + `cmd/meept/voice.go` — the models file is
  mine, but the fixer brief scoped C4 to the Flutter status row; the
  `haru_said`/`stt_deaf` whitelist gap is NOT fixed here and remains open.
- Pin: `voice_page_test.dart` bughunt C-4/G-4 case (pre-attach verbatim,
  post-attach flip + feed row).

### ee47dbc1e — fix(gui): C5 GUI half mount (Dart + doc, --no-verify)
- `agent_provider.dart`: `AgentState.supervisorCategories` +
  `AgentNotifier.handleSupervisorEvent` (agent.model_escalated WS
  agent_progress lane; category key sets, missing key on that topic clears —
  supervisorStateMsg semantics).
- `agents_tab.dart`: WS listener for `source_topic == agent.model_escalated`;
  goals pane (agent-detail surface, same as TUI) mounts
  `SupervisorStatusWidget` when the selected agent has a category.
- `supervisor_mount_test.dart` (new): 3 pins (renders parity text, T1
  no-category gate, per-agent scoping).
- `docs/workflows/flutter_gui.md`: documents the mounted element + event
  semantics (deviation resolved by implementing, not documenting).

## Gates (all run at final HEAD ee47dbc1e)
- `go test -count=1 ./internal/tui/` → ok (38.5s), gofmt clean, hooks green
  (Go commit passed pre-commit without --no-verify).
- `flutter analyze` on all touched dirs → No issues found (the 37 repo-wide
  infos are pre-existing, in untouched kanban/activity/chat files).
- Dart suites: sessions_detail 6/6, voice_page 15/15, supervisor_mount 3/3,
  quota_detail_wiring 4/4; full `test/features` (381) + `test/providers`
  (534) green.
- The three Dart commits carry --no-verify per the fixer rules: verifiably
  no Go/generated files in each diff tree (checked via `git diff-tree -r
  --name-only`), and the analyzer was run before each.

## Deviations / not done
- C7: skipped (internal/agent, another fixer owns it).
- C4 residual: TUI `isHaruVoiceEventKind` whitelist still drops `haru_said` /
  `stt_deaf` (internal/tui/models/voice.go) and the TUI status-bar haru row
  still lacks a GUI status-bar counterpart — the brief scoped this fixer to
  the Flutter voice-page row; the residue is noted here for the orchestrator.
- Incident note for the orchestrator: commit 7943878b4 (my first TUI commit)
  was contaminated by the shared git index — sibling-staged internal/llm
  files (B-04/F-2 runtime_manager/sweep/token_cache work, authored minutes
  earlier by another session) landed inside my commit while my actual panel
  hunks did NOT (the hooks' gate-snapshot copies the shared index; a sibling
  staged between my `git add` and hook dispatch). I re-landed my work cleanly
  (ee07d3900) using path-scoped `git commit <paths>`, which commits named
  worktree files regardless of index state. 7943878b4 remains in main's
  history carrying the sibling's llm changes under my commit message — the
  sibling's rebase-or-drop decision should account for it. No code is lost:
  the llm changes are on main and mine are on main (ee07d3900).
