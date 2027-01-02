# Branch 01 - Build Unblock (Wave 1)

> **For the executing agent:** You are the branch orchestrator for wave 1.
> Read `../master.md` first. Dispatch the gate test leaf, validate in-session,
> then dispatch the implementation leaves below, review in-session, commit.

## Meta

- **Role:** Branch
- **Parent:** `../master.md`
- **Children:** 6 documents (1 test-gate leaf + 5 implementation leaves)
- **Scope:** Make the Flutter client build and boot for iOS; make the daemon able to pair a remote phone and report its certificate fingerprint; make the client pin it; add CI.

## Goal

After this branch: `flutter build ios --no-codesign` succeeds, the iOS app does not crash on desktop-only plugins, a phone on the LAN can pair when `transport.http.allow_remote_pairing` is set and the client stores/verifies the daemon cert SHA-256, and CI builds the iOS app unsigned.

## Architecture

Four independent surfaces: the new `ios/` runner (leaf 01), Dart platform gating plus an iOS URL opener (leaf 02), the Go pairing handlers plus config flag (leaf 03), and the Dart trust store plus pairing UI (leaf 04). Leaf 05 wires CI. Leaves 01-04 are file-disjoint and run in one wave after the gate leaf.

## Interface Contracts

Master contracts C1-C3 apply (see `../master.md`). Local contract L1:

```
// internal/config/schema_daemon.go HTTPTransportConfig
AllowRemotePairing bool `json:"allow_remote_pairing" toml:"allow_remote_pairing"` // default false
// Owner: 03-daemon-offhost-pairing.md. When false the pairing routes stay loopback-only (today's behaviour).
// When true, non-loopback callers may call /api/v1/pair/status and /api/v1/pair/exchange.
```

## Child Index

| # | Document | Type | Dependencies | Est. Context | Concurrency |
|---|----------|------|-------------|-------------|-------------|
| 00T | `00T-daemon-pairing-gate.md` | leaf (gate) | none | 25K | GATE |
| 01 | `01-ios-runner.md` | leaf | gate | 35K | A |
| 02 | `02-flutter-platform-gates.md` | leaf | gate | 40K | A |
| 03 | `03-daemon-offhost-pairing.md` | leaf | gate | 35K | A |
| 04 | `04-client-remote-trust.md` | leaf | gate (contract C2 frozen) | 40K | A |
| 05 | `05-ci-ios-build.md` | leaf | 01 (needs ios/ to exist) | 15K | B |

## Dispatch Protocol

Dated addendum (2027-01-01): the four group-A leaves are file-disjoint but share
Flutter tool state (`ui/flutter_ui/pubspec.lock`, `.dart_tool/`, `build/`). Serialize:
A1 = 01-ios-runner + 03-daemon-offhost-pairing (Flutter + Go, no shared files);
A2 = 02-flutter-platform-gates (owns pubspec + C1); A3 = 04-client-remote-trust
(imports C1) + 05-ci-ios-build (needs 01+02).

1. Phase 0: dispatch `00T-daemon-pairing-gate.md`. Validate the returned Go tests in-session against the Test Gate matrix (F1, F2 rows). Commit the gate tests. Set status TESTS_VALIDATED.
2. Phase 1 (group A): dispatch 01, 02, 03, 04 in one `delegate_task` call. Their write sets are disjoint: 01 = `ui/flutter_ui/ios/**`, `macos/Runner/DeepLinkChannel.swift` reference only (no edits outside ios/); 02 = `lib/core/platform/platform_target.dart`, `lib/main.dart`, `lib/services/window_geometry_service.dart`, `lib/core/platform/platform_open_native.dart`, `lib/theme/user_tokens.dart`, `lib/services/storage_service.dart`, `pubspec.yaml`, `pubspec.lock`; 03 = `internal/comm/http/pairing.go`, pairing tests, `internal/config/schema_daemon.go`, server config wiring; 04 = `lib/services/daemon_cert_pinner.dart`, `lib/services/pairing_service.dart`, `lib/features/pairing/pairing_gate.dart`, `lib/services/sdk_client.dart`.
3. Review each leaf in-session (read the diff, run the leaf's verify commands).
4. Phase 2: after 01 and 02 are committed, dispatch 05 (CI). Then run the integration commands in `../master.md`.
5. Commit per leaf with `feat(ios): <leaf summary> (01-build-unblock/NN)`.
6. Discovered issues: file every new issue with `gh issue create --repo bhodgens/meept`; fix-in-wave and close, or record deferred on #592. Nothing discovered stays unrecorded.

## Review Checklist

The orchestrator verifies each child in-session:

- [ ] All leaf tasks implemented; tests pass; gate tests unmodified
- [ ] Desktop behaviour unchanged (existing Go/Dart tests pass)
- [ ] No secrets in logs or responses beyond the existing api_key exchange
- [ ] `flutter analyze` clean; `gofmt` clean
- [ ] No scope creep; no debug artifacts; no CJK text

## Coding Conventions

- Go: gofmt, `%w` error wrapping, table-driven httptest tests, no secret logging.
- Dart: const constructors, providers for state, lowercase UI text, theme roles only.
- Never widen a loopback-only route without the explicit `allow_remote_pairing` flag.
- Do not add dependencies beyond `url_launcher` (leaf 02 owns pubspec).

## Requirement Traceability

| Req | Source | Plan element | Verified by |
|-----|--------|--------------|-------------|
| R1 | B1 | 01-ios-runner | `ls ui/flutter_ui/ios`; `flutter build ios --no-codesign` |
| R2 | B2 | 02-flutter-platform-gates | platform_target_test.dart; main.dart diff |
| R3 | B6 | 02-flutter-platform-gates | opener/chmod/dev-key unit tests |
| R4 | B3/B4/B5 | 03-daemon-offhost-pairing | Go pairing tests (remote 403 default; 200 with flag; cert_sha256) |
| R5 | Decision 2 (fingerprint confirm) | 04-client-remote-trust | Dart pinner tests + pairing gate widget test |
| R6 | B7/B8 | 01-ios-runner | Info.plist keys; AppDelegate channel; analyze |
| R7 | B10 | 05-ci-ios-build | .github/workflows ios job; local flutter build |

## Completion Tracking Table

| Child | Status | Iterations | Review Notes |
|-------|--------|------------|-------------|
| 00T-daemon-pairing-gate | COMPLETE | 1 | 4 tests committed; RED only on pinned setters; #610 renamed file |
| 01-ios-runner | COMPLETE | 1 | analyze clean; build ios --no-codesign exit 0; issues #611 #612 filed |
| 02-flutter-platform-gates | COMPLETE | 1 | analyze clean; core+close-guard tests 73 pass; url_launcher 6.3.3 added |
| 03-daemon-offhost-pairing | COMPLETE | 1 | gate tests pass; http+config tests pass; daemon vet clean |
| 04-client-remote-trust | COMPLETE | 1 | C3 pinner + gate confirm; analyze clean; 86 tests pass |
| 05-ci-ios-build | COMPLETE | 1 | .github/workflows/ios.yml; yaml parses; flutter pin 3.50.1 |

## Execution Budgets

| Leaf | Wall | Tool calls | Thinking | Gate exceptions |
|------|------|-----------|----------|-----------------|
| 00T-daemon-pairing-gate | 20m | 70 | full | none |
| 01-ios-runner | 25m | 90 | full | `flutter build ios --no-codesign` (10-20m first run, pod install) |
| 02-flutter-platform-gates | 25m | 90 | full | none |
| 03-daemon-offhost-pairing | 25m | 100 | full | none |
| 04-client-remote-trust | 25m | 100 | full | none |
| 05-ci-ios-build | 10m | 40 | low | none |

Dispatch policy: one `delegate_task` call per wave over file-disjoint leaves; low-thinking briefs open with "MECHANICAL LEAF: minimal deliberation; do not re-derive pinned contracts."

## Integration Test Plan

```
cd ui/flutter_ui && flutter analyze && flutter test
cd ui/flutter_ui && flutter build ios --no-codesign
go test ./internal/comm/http/... ./internal/config/...
```

Cross-boundary proof: a Go httptest server with the flag on returns `cert_sha256`; a Dart test verifies the pinner accepts that hex for a non-loopback host and rejects a mismatch.

## Test Gate

Test leaf: `00T-daemon-pairing-gate.md` (Go tests only; C2 contract). Dart pinner tests live in leaf 04's own task list because they compile only once C3 lands; the orchestrator adds them to the matrix at review (delta rule: the lesser artifact converges upward).

| # | Feature | Source | Unit tests | E2E tests | Status |
|---|---------|--------|-----------|-----------|--------|
| F1 | remote pairing + cert_sha256 | 03 | internal/comm/http pairing tests | n/a | PENDING |
| F2 | loopback-only preserved by default | 03 | existing pairing tests unchanged | n/a | PENDING |
| F3 | platform predicates | 02 | test/core/platform_target_test.dart | n/a | PENDING |
| F4 | pinner paired fingerprint | 04 | test/services/daemon_cert_pinner_ios_test.dart | n/a | PENDING |

## Open Questions

None.

## Integration Gate (2027-01-01)

Run after all leaves committed (commit 38d1c71c2):
- `flutter analyze` -> exit 0 (No issues found)
- `flutter test` (full suite) -> exit 0
- `flutter build ios --no-codesign` -> exit 0 (Runner.app built)
- `go test ./internal/comm/http/... ./internal/config/...` -> exit 0
- Issues filed and closed during branch: #610 (Go _ios_test.go name), #611 (Xcode iOS platform runtime), #612 (SPM plugin gap), #614 (url_launcher vs UAC pin; replaced with native MethodChannel)

## Notes

- Issues filed from this branch: #610 (fixed, Go `_ios_test.go` name), #611 (Xcode iOS platform component precondition, documented in docs/workflows/flutter_gui.md), #612 (SPM plugin gap, documented, revisit at next Flutter major).
- Issue #610 (fixed in this tree): Go test filenames must not end in `_test.go` preceded by a GOOS name (`_ios_test.go`, `_linux_test.go`); the gate test is `internal/comm/http/pairing_gate_remote_test.go`. Leaf 03 must implement `SetAllowRemotePairing(bool)` and `SetCertFingerprintFn(func() string)` and make the committed gate tests pass without editing them.
- Server config wiring: grep `FingerprintFile` and `WithPairing` to find where ServerConfig is assembled from `HTTPTransportConfig`; add `AllowRemotePairing` there.
- `setupTLSFingerprint` (internal/comm/http/setup_pairing.go:256) already computes the lowercase hex SHA-256 of the cert DER; reuse `LoadCertFingerprint`.
- Pairing response shape change is additive; existing clients ignore unknown fields.
- Info.plist keys needed by leaf 01: NSMicrophoneUsageDescription, NSSpeechRecognitionUsageDescription, CFBundleURLTypes (meept), CFBundleDisplayName meept.
