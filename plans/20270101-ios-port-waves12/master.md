# iOS Port (Waves 1-2) - Implementation Orchestrator

> **For the executing agent:** You are the root orchestrator for this tree.
> Dispatch implementation agents, review their work in-session (main model),
> re-dispatch on gaps, track completion, and commit only after review.
> Full operational detail: skill `hierarchical-plan-execution`.

## Meta

- **Role:** Root
- **Parent:** none
- **Children:** 2 branches (`01-build-unblock/`, `02-ios-shell/`)
- **Scope:** GitHub #592 waves 1 and 2 - unblock the iOS build, then build the picked compact-rail shell.
- **Source of truth:** issue #592 (decisions recorded 2027-01-01), `sketches/ios-app/REQUIREMENTS.md`, and the picked mockup `sketches/ios-app/variant-b-panels/index.html`.
- **Isolation worktree:** `.hermes/worktrees/ios-waves12`, branch `plan/ios-waves12` (create before dispatch; merge to main only at COMPLETE).

## Goal

Wave 1: the Flutter client builds for iOS, desktop-only code is gated off, the daemon can pair a remote phone and hand out its certificate fingerprint, the client pins that fingerprint, and CI runs an unsigned iOS build.
Wave 2: the shipped iOS shell matches the picked compact-rail mockup in portrait and landscape, with the refined composer (entry fills the row; docked/tray/peek), the slide-in session tray with edge-swipe gesture, the context sheet, and chat surface parity.

Out of scope for this tree: parity screens (plans, tasks, agents, overwatch, queue, automations, tools, settings, voice), APNs push, TestFlight distribution, hosted meept.dev relay. Those are waves 3+ on #592.

## Architecture

The Flutter app keeps its single codebase and existing widgets. A platform branch (`lib/core/platform/platform_target.dart`) chooses between the desktop rail shell (`GuiShell`) and a new iOS shell under `lib/features/ios/`. The iOS shell reuses `SessionColumn`, `ChatView`/`ChatMessageList`, `ContextDrawer` content, and the existing providers; it only replaces the outer chrome (rail width, split/push navigation, sidebar tray, composer variants, context sheet).
On the daemon side, pairing gains an opt-in remote path (`transport.http.allow_remote_pairing`) plus a `cert_sha256` field. The client detects the presented certificate during the pairing exchange, stores its SHA-256 in the pinner, and shows it for user confirmation.

## Interface Contracts

### C1: Platform predicate (Dart)

```
// lib/core/platform/platform_target.dart
bool get isIosPlatform;        // !kIsWeb && defaultTargetPlatform == TargetPlatform.iOS
bool get isDesktopPlatform;    // !kIsWeb && (macOS || windows || linux)
// Owner: 01-build-unblock/02-flutter-platform-gates.md
// Consumers: 02-ios-shell/*, 01-build-unblock/04-client-remote-trust.md
```

### C2: Pairing protocol (Go + Dart)

```
GET  /api/v1/pair/status
  -> 200 {"pairing":bool,"code_outstanding":bool,"expires_in_s":int,"cert_sha256":"<hex64>"}
POST /api/v1/pair/exchange  {"code":"..."}
  -> 200 {"api_key":"...","cert_sha256":"<hex64>"}
  -> 403 {"error":"pairing","message":"..."}  (invalid/expired/used/denied)
```
Rules: loopback callers are always allowed (behaviour unchanged). A non-loopback caller is allowed ONLY when `transport.http.allow_remote_pairing` is true; otherwise 403 text stays "pairing is restricted to loopback clients". `cert_sha256` is lowercase hex SHA-256 of the leaf certificate DER bytes (same convention as `setupTLSFingerprint`, internal/comm/http/setup_pairing.go:256).
// Owner: 01-build-unblock/03-daemon-offhost-pairing.md
// Consumers: 01-build-unblock/04-client-remote-trust.md

### C3: Client trust store (Dart)

```
// lib/services/daemon_cert_pinner.dart (extend, do not replace loopback policy)
class DaemonCertPinner {
  static Future<void> setPairedFingerprint(String host, String sha256Hex);
  static Future<String?> pairedFingerprint(String host);
  static bool verifyPaired(String host, Uint8List certDer);
  // existing loopback behaviour is preserved; paired fingerprints are consulted
  // only for non-loopback hosts and only when present (fail closed otherwise).
}
// Owner: 01-build-unblock/04-client-remote-trust.md
// Consumers: lib/services/sdk_client.dart, lib/features/pairing/pairing_gate.dart

class PairingResult {
  final bool success; final String? error;
  final String? certSha256;   // fingerprint of the cert presented during exchange
}
// Owner: 01-build-unblock/04-client-remote-trust.md
```

### C4: iOS shell entry (Dart)

```
// lib/features/ios/ios_shell.dart
class IosShell extends ConsumerStatefulWidget {
  const IosShell({super.key, required this.section});
  final GuiSection section;
}
// router.dart renders IosShell instead of GuiShell when isIosPlatform is true.
// Owner: 02-ios-shell/01-shell-scaffold.md
// Consumers: 02-ios-shell/02..06
```

### C5: Sidebar state (Dart)

```
// lib/features/ios/ios_shell_state.dart
enum IosSidebarMode { docked, strip, trayClosed, trayOpen }
final iosSidebarProvider = StateProvider<IosSidebarMode>((ref) => IosSidebarMode.docked);
// Edge-swipe thresholds: open zone 28 logical px from the left edge of .body,
// open drag >= 34 px right, close drag >= 40 px left.
// strip: 26px layout column that pushes content right (never overlays); no label in landscape.
// << toggles docked<->strip, or closes an open tray.
// Owner: 02-ios-shell/01-shell-scaffold.md
// Consumers: 02-ios-shell/03-sidebar-tray-gesture.md
```

### C6: Composer state + geometry (Dart)

```
// lib/features/ios/ios_composer.dart
enum IosComposerMode { docked, tray, peek }
final iosComposerProvider = StateProvider<IosComposerMode>((ref) => IosComposerMode.docked);
// Geometry contract (matches sketches/ios-app/shared/ios.css):
//  - icon rail column is 44 wide; 3 mode buttons (steer, verbosity, tts) stacked with 4 gap (portrait)
//  - portrait: buttons 44x44, visual 30x30; landscape: buttons 34 high, visual 26x26, gap 0
//  - entry box height == rail column height (fills the row; no dead whitespace)
//  - send/mic 44x44 portrait, 38x38 landscape, bottom aligned to the entry
//  - tray mode: collapsed bar 32 high (28 in landscape), tap restores
//  - peek mode: composer hidden, floating orange pill 38 high opens it
// Owner: 02-ios-shell/02-composer-landscape.md
// Consumers: 02-ios-shell/01, 02-ios-shell/05
```

### C7: Shell geometry constants (Dart)

```
const double kIosRailWidth = 50;            // compact rail (was 68 desktop)
const double kIosSessionColumnWidth = 280;  // landscape split column
const double kIosTrayWidth = 280;           // slide-in tray, capped at 80% width
const double kIosTouchTarget = 44;
// Owner: 02-ios-shell/01-shell-scaffold.md
// Consumers: 02-ios-shell/03, 04, 06
```

## Child Index

| # | Document | Type | Dependencies | Est. Context | Concurrency |
|---|----------|------|-------------|-------------|-------------|
| 01 | `01-build-unblock/orchestrator.md` | branch | none | 70K | A |
| 02 | `02-ios-shell/orchestrator.md` | branch | 01 (C1, C2/C3 build-gate green) | 90K | B |

## Dispatch Protocol

1. Create the isolation worktree: `git worktree add .hermes/worktrees/ios-waves12 -b plan/ios-waves12`. Dispatch every leaf against that absolute path.
2. Wave order: `01-build-unblock` first. `02-ios-shell` starts only when branch 01 is TESTS_VALIDATED/COMPLETE and `flutter build ios --no-codesign` is green (C1 exists; the runner exists).
3. Per branch: Phase 0 test gate (test leaves only, RED for missing implementation, orchestrator validates matrix in-session, commits tests) -> Phase 1 implementation waves -> Phase 2 review in-session + commit per leaf -> Phase 3 integration.
4. Every dispatch context carries: "Do NOT commit. Do NOT run git add. Write code, run tests, report results. Do not use read_file on existing source; explore with search_files or cat; write files once and stop."
5. Discovered issues (hard rule): every NEW problem found during implementation (flake, out-of-scope defect, contract mismatch) is reported by the leaf; the orchestrator files it immediately with `gh issue create --repo bhodgens/meept`, then EITHER fixes it in the same wave (and closes the issue with the fixing commit) OR records it on #592 as deferred. No issue stays open from this tree without a named wave.
6. Re-dispatch on review gaps, max 3 cycles per leaf; reset status each time.
7. Only orchestrators commit. Leaves never commit.

## Review Checklist

The orchestrator (main model) verifies each child in-session:

- [ ] All tasks from the leaf document implemented
- [ ] Interface contracts satisfied (signatures, types, paths)
- [ ] Files created/modified at exact paths
- [ ] Gate tests green; no gate-test modification in the diff
- [ ] Tests written and passing; `flutter analyze` / `go test` scoped green
- [ ] No scope creep, no debug artifacts, no TODO/placeholder leftovers
- [ ] No line-number corruption (`    N|` prefixes) in source files
- [ ] No CJK characters in staged text (pre-commit ascii gate)

Output: APPROVED or a specific gap list with file:line.

## Coding Conventions

- **Go 1.x:** gofmt; wrap errors `%w`; table-driven tests beside the code; never log secrets (api_key, pairing code, cert private material).
- **Dart/Flutter 3.50:** const constructors where possible; Riverpod providers in `lib/features/ios/` and `lib/services/`; lowercase UI text; theme roles via `CyberpunkColors` (never raw hex); no new global state outside providers.
- **File ownership:** one leaf per file in a wave; do not edit files owned by another leaf in the same wave.
- **Formatting:** `dart format` on changed Dart files; `gofmt -w` on changed Go files.
- **Tests:** Dart widget/unit tests under `ui/flutter_ui/test/` mirroring lib paths; Go tests beside the package.
- **No new dependencies** except `url_launcher` (owned by 01-build-unblock/02) and iOS platform files.

## Requirement Traceability

| Req | Source | Plan element | Verified by |
|-----|--------|--------------|-------------|
| R1 | B1 iOS runner exists, bundle id com.meept.ui | 01/01 | `ls ui/flutter_ui/ios`, `flutter build ios --no-codesign` |
| R2 | B2 window_manager not called on iOS | 01/02 | unit test on platform gate + analyze |
| R3 | B6 Process/chmod/dev-key guarded on iOS | 01/02 | unit tests |
| R4 | B3/B4/B5 remote pairing + cert fingerprint | 01/03 | Go httptest: remote 403 default, 200 with flag + cert_sha256 |
| R5 | D2 pairing code/QR carries fingerprint; phone confirms | 01/04 | Dart tests for pinner/verify + pairing gate widget test |
| R6 | B7 meept:// deep link on iOS; B8 Info.plist strings | 01/01 | ios/Runner/Info.plist + AppDelegate checks, analyze |
| R7 | B10 CI builds iOS unsigned | 01/05 | workflow file + local `flutter build ios --no-codesign` |
| R8 | Variant b shell, both orientations | 02/01 | widget tests orientation split/push |
| R9 | Composer entry fills row; docked/tray/peek | 02/02 | widget tests geometry + modes |
| R10 | Slide-in tray + edge swipe + strip | 02/03 | widget tests open/close/push |
| R11 | Context sheet 5 tabs | 02/04 | widget tests |
| R12 | Chat surface + session column touch parity | 02/05, 02/06 | widget tests |

## Completion Tracking Table

| Child | Status | Iterations | Review Notes |
|-------|--------|------------|-------------|
| 01-build-unblock | COMPLETE | 1 | gate green: analyze + full flutter test + ios build + go http/config |
| 02-ios-shell | COMPLETE | 1 | gate green: analyze + full flutter test 2308 + ios build + go http/config; 40 ios tests |

Status values: PENDING | TESTS_IN_PROGRESS | TESTS_VALIDATED | IN_PROGRESS | IMPLEMENTED | REVIEWED | COMPLETE | BLOCKED

## Execution Budgets

| Leaf | Wall | Tool calls | Thinking | Gate exceptions |
|------|------|-----------|----------|-----------------|
| 01/00T-daemon-pairing-gate | 20m | 70 | full | none |
| 01/01-ios-runner | 25m | 90 | full | `flutter build ios --no-codesign` first run 10-20m (pod install), declared gate exception |
| 01/02-flutter-platform-gates | 25m | 90 | full | none |
| 01/03-daemon-offhost-pairing | 25m | 100 | full | none |
| 01/04-client-remote-trust | 25m | 100 | full | none |
| 01/05-ci-ios-build | 10m | 40 | low | none |
| 02/00T-ios-shell-gate | 20m | 70 | full | none |
| 02/01-shell-scaffold | 25m | 110 | full | none |
| 02/02-composer-landscape | 25m | 110 | full | none |
| 02/03-sidebar-tray-gesture | 20m | 90 | full | none |
| 02/04-context-sheet | 20m | 90 | full | none |
| 02/05-chat-surface | 20m | 90 | full | none |
| 02/06-session-column-touch | 20m | 90 | full | none |

Dispatch policy: one `delegate_task` call per wave, tasks sized to the concurrency cap over file-disjoint leaves. `thinking=low` briefs open with "MECHANICAL LEAF: minimal deliberation; do not re-derive pinned contracts."

## Integration Test Plan

```
# Wave 1 (in the worktree)
cd ui/flutter_ui && flutter analyze && flutter test
cd ui/flutter_ui && flutter build ios --no-codesign
cd /Users/caimlas/git/meept/.hermes/worktrees/ios-waves12 && go test ./internal/comm/http/... ./internal/config/...
# Wave 2
cd ui/flutter_ui && flutter analyze && flutter test test/features/ios/ test/core/
cd ui/flutter_ui && flutter build ios --no-codesign
```

All commands exit 0; widget tests cover C4-C7 contracts; Go pairing tests cover C2.

## Test Gate

Test leaves: `01-build-unblock/00T-daemon-pairing-gate.md`, `02-ios-shell/00T-ios-shell-gate.md`.

| # | Feature | Source | Unit tests | E2E tests | Status |
|---|---------|--------|-----------|-----------|--------|
| F1 | remote pairing flag + cert_sha256 | 01/03 | internal/comm/http pairing tests | VALIDATED | PENDING |
| F2 | client pinner stores/verifies paired fp | 01/04 | test/services/daemon_cert_pinner_ios_test.dart | VALIDATED | PENDING |
| F3 | platform gate predicates | 01/02 | test/core/platform_target_test.dart | VALIDATED | PENDING |
| F4 | shell responsive layout (C4/C5/C7) | 02/01 | test/features/ios/ios_shell_test.dart | VALIDATED | PENDING |
| F5 | composer fill + modes (C6) | 02/02 | test/features/ios/ios_composer_test.dart | VALIDATED | PENDING |
| F6 | tray gesture + strip | 02/03 | test/features/ios/ios_sidebar_tray_test.dart | VALIDATED | PENDING |
| F7 | context sheet tabs | 02/04 | test/features/ios/ios_context_sheet_test.dart | VALIDATED | PENDING |
| F8 | session column touch + chat surface | 02/05, 02/06 | test/features/ios/ios_session_column_test.dart | VALIDATED | PENDING |

Statuses: PENDING | DELTA | VALIDATED. Delta log: gate fixtures re-scoped platform override to addTearDown (808664df1); context-sheet branches assertion + composer unused import + branches body verbatim (ed9bc8874); theme-law fixes for composer shadow and plans body const (commit N).

## Frozen Documents

Leaf documents freeze at dispatch. Corrections ride dispatch context as dated addenda. Never edit a dispatched leaf document mid-execution.

## Wave-2 Integration Gate (2027-01-01)

- flutter analyze: ANALYZE=0 (clean)
- full flutter test: 2308/2308 passed (TEST=0)
- flutter build ios --no-codesign: Runner.app 31.6MB built (BUILD=0)
- go test ./internal/comm/http/... ./internal/config/...: ok (GO_EXIT=0)
- Gate tests: ios_shell 6/6, ios_composer 6/6, ios_sidebar_tray 7/7, ios_context_sheet 3/3, ios_chat_surface 4/4, ios_session_column 10/10
- Issues: #610 #611 #612 #614 filed, mitigated, closed. #615 (desktop 288pt badge overflow, out of scope) open.

## Open Questions

None. All 9 decisions are recorded on #592 (2027-01-01).

## Notes

- Go file naming: never use GOOS suffixes (`_ios`, `_linux`) in Go test filenames — silent build constraint (issue #610).
- The primary checkout stays untouched during execution; merge `plan/ios-waves12` to main at top-level COMPLETE and then remove the worktree.
- Existing desktop code must keep working: every change is additive or platform-gated; desktop tests pin the old behaviour.
- iOS build gate uses `--no-codesign`; no Apple signing is needed in this tree.
- The interactive mockup is the visual spec: `sketches/ios-app/variant-b-panels/index.html` (composer + sidebar + orientation options); `sketches/ios-app/REQUIREMENTS.md` explains every blocker and decision.
