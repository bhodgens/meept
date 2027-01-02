# iOS Parity Waves 3+ - Plan Master

**Issue:** #592 (reopened for waves 3+).
**Branch/worktree:** `plan/ios-parity` in `.hermes/worktrees/ios-parity`, based on 985341586 (waves 1-2 shipped, CI green).

## Goal

Reach desktop parity on iPhone/iPad as required by `sketches/ios-app/REQUIREMENTS.md` decision 9 (every section, all tools, settings, voice; no feature cut):
1. Every rail section renders clean on iOS at 390x844 and 844x390 (no overflow, 44pt targets, master/detail collapses on phones).
2. Every non-rail desktop screen is reachable on iOS inside the iOS chrome (tools hub + 10 tool panels, kanban, activity, intake, automations detail, settings) with back navigation - no desktop GuiShell on iOS.
3. Paired off-host clients can use the users awareness panel and the raw config editor via an opt-in daemon flag (allow_remote_config) reusing existing auth.

Out of scope for this tree: APNs push (wave 4, owner-gated on Apple .p8/team id), TestFlight distribution (owner-gated), hosted meept.dev relay.

## Contracts

- C1 Sizes: portrait 390x844 (IosShell body width 340), landscape 844x390 (body 794). All gate assertions run under debugDefaultTargetPlatformOverride=iOS set inside the test body with addTearDown clearing it (see wave-2 gate fixture lesson).
- C2 Section parity: for each of plans, tasks, agents, overwatch (empty + drill states), queue, automations: mounting IosShell(section:) at both sizes throws no exception and reports no RenderFlex overflow. Below 760pt content width, master/detail splits collapse to list-first; selecting a row opens the detail as a pushed page or full-height sheet with back/close. No horizontal overflow at any tested size.
- C3 Non-rail reachability: routes /tools, /tools/<each kToolEntries panel>, /kanban, /activity, /intake, /automations/detail render inside iOS chrome (IosShell rail + a back affordance) on iOS, never the desktop GuiShell. Back returns to the rail section. Desktop routes keep GuiShell byte-identical on desktop platforms.
- C4 Touch: interactive controls on the above screens reach >=44x44 logical hit size on iOS (kIosTouchTarget); no keyboard-shortcut-only action is required for a core flow (hints may stay as text on desktop only).
- C5 Desktop unchanged: existing desktop tests stay green. Changes are either isIosPlatform-gated or responsive via LayoutBuilder with breakpoints below the fixed desktop widths (desktop 288pt column, 400pt plans detail, 250pt agents roster keep their current layout at desktop widths).
- C6 Surface kit: SurfaceFilterStrip/SurfaceTopbar responsive fixes use LayoutBuilder width checks (wrap/stack), never a platform check that would alter desktop rendering at desktop widths.
- C7 Off-host config (branch 04): new `transport.http.allow_remote_config` (default false). Admit requests when isLoopbackRequest(r) OR (allow_remote_config AND the request carries a validated credential context from existing auth middleware). With auth disabled there is no context -> remote stays 403/401 (fail closed). Loopback and flag-off behavior byte-identical. config/main payload stays verbatim (documented credential exposure when the flag is on); raw write path keeps existing JSON5 validation + .bak + atomic write + no content logging.
- C8 Tests: widget gate tests in test/features/ios/ per branch 03; Go unit tests + new hermetic e2e suite e2e/suites/remote-config for branch 04 (AGENTS.md: new feature tests in hermetic e2e tier).

## Branch tracking

| Branch | Status | Notes |
|--------|--------|-------|
| 03-screens | COMPLETE | gate 00T + 11 leaves; integration gate green (full flutter test 2398/2398) |
| 04-offhost | COMPLETE | gate 00T + 01-03; go unit/e2e/graphs/docs green |

## Integration test plan (this tree)

```
# in .hermes/worktrees/ios-parity
cd ui/flutter_ui && flutter analyze && flutter test
cd ui/flutter_ui && flutter build ios --no-codesign
go test ./internal/comm/http/... ./internal/config/...
go test -tags e2e -count=1 ./e2e/suites/remote-config/
make graphs-check && make docs-check
```

## Wave-3 Integration Gate (2027-01-02)

At tip c3a79fe87 + plan closeout:
- flutter analyze: 0 issues
- full flutter test: 2398/2398 passed (one load flake in surface_settings_misc metrics test passed solo 2/2 and in the quiet full rerun)
- flutter build ios --no-codesign: Runner.app 31.5MB
- go test ./internal/comm/http/... ./internal/config/...: ok
- go test -tags e2e ./e2e/suites/remote-config/: ok (scenarios 01-06 incl. multi-user pairing)
- go build ./...: 0; make graphs-check: 0; make docs-check: 0
- iOS suite test/features/ios/: 121/121 (waves-2 36 + wave-3 gate 85)
- Integration repairs commit c3a79fe87: palette-law const drops (plans/router), iOS-only tasks auto-load (desktop no-route e2e)

## Notes

- Audit evidence lives in the two wave-3 audit reports (2027-01-01): per-screen overflow/touch matrix and loopback-route/APNs tables. Leaf docs carry the key facts.
- Test harness gap found by the audit: HermeticSdkClient lacks missions/attention and voice overrides; gate tests must add stubs so probes do not hit real HTTP.
- Gate fixture law (wave 2): never set debugDefaultTargetPlatformOverride in file-level setUp/tearDown; set inside the test/pump helper and clear with addTearDown.
- Desktop board files are distinct: features/overwatch/board_view.dart vs features/kanban/board_view.dart.
