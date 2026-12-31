# Meept Flutter GUI - UAC criteria catalog

Date: 2026-12-28
Scope: `ui/flutter_ui` at meept HEAD `01b73b4f7` (fix wave applied on top).
Sources: `.scratch/uac-2026-12-28-functional.md`,
`.scratch/uac-2026-12-28-security.md`,
`.scratch/uac-2026-12-28-theme-ux-a11y.md`,
`.scratch/uac-2026-12-28-test-health.md`,
`.scratch/fixwave-uac-2026-12-28-*.md`.

Status values:
- COVERED: a live test pins the criterion and the fix wave addressed it.
- PARTIAL: criterion pinned and main fix landed, with an explicit owner/residual note.
- MISSING: no test yet.

Issue map: GitHub issues #494-#538 (45 issues) closed this wave; each row
below names its issues and test anchor.

## Functional acceptance criteria

| ID | Criterion | Status / anchor |
|---|---|---|
| F-01 | Every palette page route target is registered in the tool route maps (`toolRoutePaths`, directory/menu/panel resolvers). | COVERED (FQ-5 #498; `test/qa/uac_static_criteria_test.dart`, `test/features/home/tools_directory_test.dart`) |
| F-02 | Toggling `include lineage` OFF removes ancestor task rows immediately; a failed lineage fetch never leaves a checked toggle over stale rows. | COVERED (FQ-1 #494; `test/features/tasks/tasks_section_test.dart`) |
| F-03 | One selection source of truth: tapping a session row leaves exactly one selection wash; keyboard cursor syncs with the active session. | COVERED (FQ-2 #495; `test/features/home/session_column_wave_a_test.dart`) |
| F-04 | Polling surfaces are visibility-gated, single-flight, and render an explicit error/unavailable state instead of "no calls"/"0 healthy". | COVERED (FQ-3 #496, FQ-4 #497, FQ-12 #505, FQ-13 #506; `agents_list_tab_test.dart`, `users_panel_test.dart`, `job_provider_test.dart`, `queue_tab_test.dart`) |
| F-05 | Lineage click-through activates the real session and preserves conversation id, origin, and metadata. | COVERED (FQ-6 #499; `test/features/home/session_detail_lineage_test.dart`) |
| F-06 | Usage and lineage errors name their stored cause; totals without cost render not reported, not `$0.00`. | COVERED (FQ-7 #500; `test/features/home/session_detail_dialog_test.dart`, `session_detail_lineage_test.dart`) |
| F-07 | Every route/mutation surface has a production caller; dead legacy surfaces are removed or explicitly gated. | COVERED (FQ-8 #501, FQ-9 #502, FQ-10 #503; `gui_legacy_removal_test.dart`, `settings_dead_surfaces_test.dart`, `tools_directory_test.dart`) |
| F-08 | GUI/TUI parity manifests agree with the GUI command and tool registries. | COVERED (FQ-11 #504, UX-8 #521; `internal/tui/testdata/gui_inventory.json`, `tools_directory_test.dart`, `command_palette_test.dart`) |

## UAC / security criteria

| ID | Criterion | Status / anchor |
|---|---|---|
| S-01 | Injected LLM/tool content never reaches an active render sink: no Html/WebView/url_launcher/Image.network/NetworkImage/Image.file, and every MarkdownBody carries an inert imageBuilder. | COVERED (regression guard; `test/qa/uac_static_criteria_test.dart`) |
| S-02 | Changing or clearing the API key clears per-session persisted state (input history, chat scroll offset) and live clients present only the new key or none. | COVERED (SEC-3 #512; `test/qa/uac_storage_criteria_test.dart`, `test/features/settings/storage_identity_scoping_test.dart`, `provider_key_rotation_test.dart`) |
| S-03 | Daemon certificate pinning has unit and pairing-client tests: matching fingerprint accepts, mismatch rejects, non-localhost always rejects, and missing fingerprint fails closed. | COVERED (SEC-2 #511; `test/services/daemon_cert_pinner_test.dart`, `test/services/pairing_http_native_test.dart`) |
| S-04 | Kanban transport never sends the installation dev key over cleartext; GUI uses a daemon-minted short-lived board-only token obtained over the pinned HTTPS daemon channel (or TLS). | COVERED (SEC-1 #510; `kanban.token.mint` RPC + `TokenStore` v2 expiry/grants, dev-key grant revoked, Flutter minter/cache/refresh; tests in `internal/kanbansvc/`, `internal/daemon/kanban_*`, `test/kanban/kanban_transport_token_test.dart`, `e2e/suites/kanban/kanban_test.go`) |
| S-05 | Distribution builds contain no embedded dev key; `make install` uses the clean distribution build; the hygiene guard scans `bin`, installed app, and `build/web`. | COVERED (SEC-4 #513; `Makefile` `build-gui-dist` + hardened `check-gui-install-hygiene`; local `build/web` rebuilt clean; installed app carries no dev key) |
| S-06 | Authenticated error logs never include the bearer token or Authorization header; settings token fields never echo/log the value. | COVERED (T5/T9; `test/features/settings/storage_identity_scoping_test.dart`) |
| S-07 | Multiuser identity switching yields a fresh client state (no cross-key history/scroll/draft residue). | COVERED (T3/T10; `test/features/settings/storage_identity_scoping_test.dart`, `test/qa/uac_storage_criteria_test.dart`) |

## Theme / UX / accessibility criteria

| ID | Criterion | Status / anchor |
|---|---|---|
| U-01 | Every mouse affordance has a keyboard path and a Semantics role/tap action; no hover-only controls (session detail `i`). | COVERED (UX-1 #514; `test/features/home/session_column_wave_a_test.dart`, `session_detail_dialog_test.dart`) |
| U-02 | Theme law across all of `lib/` (minus `lib/theme/`): no raw Material `Colors.<name>` or `Color.fromARGB/RGBO` values. | COVERED (UX-2 #515; `test/qa/uac_static_criteria_test.dart`, `test/e2e/overwatch_no_hex_test.dart`, `test/theme/typography_theme_test.dart`) |
| U-03 | Contrast floors are measured on the surface the text sits on (background, surface, surfaceAlt) for built-in and user theme variants. | COVERED (UX-3 #516; option 1 applied: 4.5:1 for textPrimary/textMuted/error/secondary/warning/primary and 3.0:1 UI marks accent/success/info across all three beds; all 10 built-in variants pass with no ledger, 41 failing pairs -> 0; Go/Dart token parity and `test/theme/` gates) |
| U-04 | Interactive hit targets meet the documented minimum floor, including dialog controls, row info buttons, toggle, and composer chips. | COVERED (UX-4 #517; `session_column_wave_a_test.dart`, `session_detail_dialog_test.dart`, `tasks_section_test.dart`, `chat_input_test.dart`, `find_bar_test.dart`, `chat_misc_fixes_test.dart`, `thread_selector_theme_test.dart`) |
| U-05 | Boolean choices use Switch or a documented control rule; `include lineage` is not a hand-rolled checkbox. | COVERED (UX-5 #518, FQ-15 #508; `test/features/tasks/tasks_section_test.dart`) |
| U-06 | User-authored titles and paths render verbatim, preserving case. | COVERED (UX-6 #519; `test/features/home/session_detail_dialog_test.dart`) |
| U-07 | Copy gate: lowercase UI strings, hyphens not em-dashes; help-dialog keys all dispatch. | COVERED (UX-9 #522, UX-10 #523; whole-lib copy gate in `test/qa/uac_chat_misc_fixes_test.dart`, `test/qa/shell_navigation_qa_test.dart`) |
| U-08 | Bare GestureDetector affordances carry Semantics and keyboard handlers; icon-only controls have labels. | COVERED (UX-11 #524, UX-14 #527; `test/qa/uac_chat_misc_fixes_test.dart`, `tasks_section_test.dart`, attachment-remove semantics/keyboard tests in `test/features/chat/chat_input_test.dart`; dead ClientPrefsEditor removed under FQ-9) |
| U-09 | Task/step status is included in semantics labels; typography and borders meet readability floors. | COVERED (UX-12 #525, UX-15 #528; `tasks_section_test.dart`, `session_column_wave_a_test.dart`, `session_detail_dialog_test.dart`) |
| U-10 | Dialog tab roles are valid (no Semantics header around tabs). | COVERED (UX-13 #526; `test/features/home/session_detail_dialog_test.dart`) |

## Test-health criteria

| ID | Criterion | Status / anchor |
|---|---|---|
| T-01 | `flutter analyze --no-pub` reports zero errors, warnings, and infos in `test/` (no ignore suppressions), and CI runs the gate. | COVERED (TH-1 #529, TH-10 #538; `make flutter-analyze` + `.github/workflows/code-quality.yml` e2e-gui step; No issues found!) |
| T-02 | Every `SdkApiClient` method signature change updates all test stub overrides; `flutter test` compiles every test file. | COVERED (TH-1 #529; five `String? mode` stub overrides; four formerly dead files run) |
| T-03 | Search `mode` has an explicit contract: GUI pins intentional omission or forwards `mode: 'substring'`. | COVERED (TH-2 #530; dated contract comment + `search_panel_test.dart`, `search_flow_test.dart`, `mock_dataset_contract_test.dart`; `SearchResultItem.sessionId` decodes `session_id`) |
| T-04 | The mock daemon's search routes match client model wire shapes (`type`, `mode`, `err`, `scope`). | COVERED (TH-3 #531; `tool/mock_daemon/server.mjs`, `test/qa/mock_dataset_contract_test.dart`) |
| T-05 | Search has effective unit and e2e coverage; stub daemon serves `/api/v1/search` and `/api/v1/search/semantic`. | COVERED (TH-5 #533; `test/e2e/search_flow_test.dart`, `test/e2e/stub_daemon.dart`, `test/features/search/search_panel_test.dart`) |
| T-06 | Projects/branches, calendar panel, and automations behavior have dedicated tests, not only a QA sweep. | COVERED (TH-6 #534; `test/features/home/context_drawer_branches_tab_test.dart` — the drawer's branches tab is the branches surface since the duplicate `/tools/branches` panel retired 2026-12-30 — `test/features/calendar/calendar_panel_test.dart`, `test/features/automations/automations_tab_test.dart`) |
| T-07 | Structural guards (route registry, tool directory, theme scan, mock-fixture completeness) live in dependency-light tests that do not import broken QA stubs. | COVERED (TH-7 #535; `test/qa/structural_guards_test.dart`, `test/qa/uac_static_criteria_test.dart`, `test/qa/mock_dataset_contract_test.dart`) |
| T-08 | Test fakes are consolidated and stale overrides (removed TTS `volume` getter) are removed. | COVERED (TH-4 #532; `test/mocks/fake_tts_notifier.dart`, `test/providers/tts_provider_test.dart`; all stale `volume` fakes removed) |
| T-09 | Per-identity storage scoping and no-key-in-logs tests exist. | COVERED (TH-9 #537; `test/features/settings/storage_identity_scoping_test.dart`) |
| T-10 | Mock dataset fixture-completeness contract is tested standalone. | COVERED (TH-8 #536; `test/qa/mock_dataset_contract_test.dart`) |

## Test files added or reshaped on 2026-12-28

- `test/qa/uac_static_criteria_test.dart` - theme-law scan, injected-render-sink guard, palette route registry completeness.
- `test/qa/uac_storage_criteria_test.dart` - API-key change clears per-session state.
- `test/qa/uac_chat_misc_fixes_test.dart` - copy gate, 44px targets, GestureDetector semantics/keyboard.
- `test/qa/structural_guards_test.dart` - route registration, tool directory, palette law, error-branch guards.
- `test/qa/mock_dataset_contract_test.dart` - mock dataset/server/model wire contract.
- `test/services/daemon_cert_pinner_test.dart`, `test/services/pairing_http_native_test.dart` - cert pinning and pairing TLS trust.
- `test/features/home/session_detail_dialog_test.dart`, `session_detail_lineage_test.dart` - dialog UX, lineage resolution, errors.
- `test/features/agents/agents_list_tab_test.dart` - visibility-gated single-flight polling and error states.
- `test/features/settings/storage_identity_scoping_test.dart`, `settings_dead_surfaces_test.dart` - identity scoping and dead-surface reachability.
- `test/features/home/context_drawer_branches_tab_test.dart`, `test/features/calendar/calendar_panel_test.dart`, `test/features/automations/automations_tab_test.dart` - dedicated surface coverage.
- `test/providers/tts_provider_test.dart`, `test/mocks/fake_tts_notifier.dart` - shared TTS fake and conformance.
- `test/theme/typography_theme_test.dart`, `test/theme/thread_selector_theme_test.dart`, `test/theme/user_tokens_contrast_test.dart` - theme-law and contrast gates.
- `test/e2e/search_flow_test.dart` - search end-to-end flow.
- Existing pins updated without weakening: `test/features/home/session_column_wave_a_test.dart`, `lineage_gate_test.dart`, `tasks_section_test.dart`, `variants_gate_test.dart`, `overwatch_no_hex_test.dart`, `gui_legacy_removal_test.dart`, `tools_*_test.dart`, `shell_navigation_qa_test.dart`.

## Theme surface parity (2026-12-29 review)

GUI and TUI both expose all 10 built-in variants plus valid `~/.meept/theme.json5`
user variants: GUI settings palette dropdown reads `paletteVariantNames` in
tokens-file order (widget test opens the menu and selects `sociopath` and a
user variant); TUI `/theme` picker reads `theme.Registry()` names with scrolling
reachability. Stale `build/web` (pre-registry fix, offering 3 valid + phantom
`paper`) was rebuilt with `make gui-web`; stale docs listing 3 variants/18 roles
were corrected. Installed app carries all 10 themes (no dev key bytes) but
predates later commits; an owner reinstall is a separate action.

Remaining owner notes: installed macOS app is older than HEAD (reinstall when
ready). No UAC code/test residuals remain open; #516 closed with option 1.
