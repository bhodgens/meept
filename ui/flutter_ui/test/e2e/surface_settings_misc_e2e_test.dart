// E2E tier: settings, voice, metrics, calendar and pairing surfaces.
//
// Everything below pumps the REAL production widgets against a real loopback
// HTTP daemon (test/e2e/scenario_daemon.dart) or a fake service bound through
// the app's own Riverpod seams — no widget-tree shortcuts, no sleeps: every
// wait is bounded by an OBSERVED outcome (a rendered row, a stored value, a
// recorded request).
//
// What each group pins:
//
//   settings  the hub renders every REGISTERED section (enumerated from
//             clientSettingsSections() + daemonSettingsSections(), so a new
//             section is covered the day it appears); a bound write round-
//             trips (PATCH -> re-read) and the row shows the stored value;
//             a refused write names the failure AND leaves the attempted
//             value on screen — the 'silent revert' class this tier exists
//             to kill; the palette row offers EVERY registry variant.
//
//   voice     the page renders live status rows and the per-call telemetry
//             feed, and BOTH pollers are single-flight under the fake clock:
//             the 1s telemetry ring poll and the 2s status poll each drop a
//             tick that lands while the previous request is unresolved
//             (PollGuard) instead of stacking a second request.
//
//   metrics   the panel renders its six sections from daemon-shaped data; a
//             FAILED grades fetch renders a failure, never the factual claim
//             'no reviews recorded in this window' (the E-8 class), and the
//             breakdown tile keeps its own data while grades fail.
//
//   calendar  the CURRENT-BUG row, asserted against the error-honesty fix
//             (branch fix/error-honesty-503, merged here): a 503
//             {"error":"calendar service not available"} — the daemon booted
//             with calendar.enabled = false — renders the explicit not-
//             configured state, NOT a generic 'daemon is busy'/'unavailable'
//             banner, offers no retry that cannot succeed, and is attempted
//             exactly ONCE (a permanent service-unavailable 503 must not be
//             retried). A 200 renders events; a 500 keeps the error banner
//             with the daemon's own message.
//
//   pairing   the first-run gate renders its safe posture, a wrong code shows
//             the daemon's rejection and stays gated without storing a key,
//             and a right code stores the key and calls onPaired — driven
//             through a loopback HTTPS stub speaking POST /api/v1/pair/exchange
//             (test/features/pairing/pairing_harness.dart).
//
// DO NOT import from production code beyond the surfaces under test.
import 'dart:async';
import 'dart:io';
import 'dart:math' show Random;

import 'package:material_ui/material_ui.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';

import '../support/material_finders.dart';

import 'package:meept_ui/features/calendar/calendar_panel.dart';
import 'package:meept_ui/features/metrics/metrics_panel.dart';
import 'package:meept_ui/features/pairing/pairing_gate.dart';
import 'package:meept_ui/features/settings/settings_client_sections.dart';
import 'package:meept_ui/features/settings/settings_daemon_sections.dart';
import 'package:meept_ui/features/settings/settings_model.dart';
import 'package:meept_ui/features/settings/settings_page.dart';
import 'package:meept_ui/features/voice/voice_page.dart';
import 'package:meept_ui/providers/client_config_provider.dart';
import 'package:meept_ui/providers/metrics_provider.dart';
import 'package:meept_ui/providers/providers.dart' as app;
import 'package:meept_ui/services/daemon_cert_pinner.dart';
import 'package:meept_ui/services/sdk_client.dart';
import 'package:meept_ui/services/storage_service.dart';
import 'package:meept_ui/services/websocket_service.dart';
import 'package:meept_ui/services/voice_service.dart';
import 'package:meept_ui/theme/app_palette.dart';
import 'package:meept_ui/widgets/error_banner.dart';
import 'package:meept_ui/widgets/command_menu.dart';
import 'package:shared_preferences/shared_preferences.dart';

import '../features/pairing/pairing_harness.dart';
import '../mocks/fake_tts_notifier.dart';
import 'scenario_daemon.dart';
import 'stub_daemon.dart' show useRealHttp;

// ---------------------------------------------------------------------------
// Shared plumbing
// ---------------------------------------------------------------------------

/// Pump [child] inside the REAL provider graph, with the two client seams the
/// app itself wires (sdkClientProvider / websocketProvider) re-pointed at
/// [daemon]. The TTS platform-channel service is faked for the same reason
/// the mock suite fakes it: no plugin under the test binding.
ProviderContainer pumpSurface(
  WidgetTester tester, {
  required ScenarioDaemon daemon,
  required Widget child,
}) {
  final container = ProviderContainer(
    overrides: [
      app.sdkClientProvider.overrideWith(
        (ref) => SdkApiClient(
          host: '127.0.0.1',
          port: daemon.port,
          apiKey: 'e2e-scenario-key',
          scheme: 'http',
        ),
      ),
      app.websocketProvider.overrideWith(
        (ref) => WebSocketService(
          host: '127.0.0.1',
          port: daemon.port,
          apiKey: 'e2e-scenario-key',
          scheme: 'ws',
        ),
      ),
      app.ttsProvider.overrideWith((ref) => FakeTtsNotifier()),
    ],
  );
  tester.pumpWidget(
    MaterialApp(
      home: UncontrolledProviderScope(container: container, child: child),
    ),
  );
  return container;
}

/// Yield REAL time while pumping frames until [ready] holds, bounded. The
/// deterministic signal is an observable outcome, never a fixed delay: a sleep
/// is a race under load, and `pumpAndSettle` can legitimately stop one frame
/// before the outcome exists (spinners, poll tickers).
Future<void> waitForOutcome(
  WidgetTester tester,
  bool Function() ready, {
  String describe = 'outcome',
  Duration timeout = const Duration(seconds: 15),
}) async {
  final deadline = DateTime.now().add(timeout);
  while (DateTime.now().isBefore(deadline)) {
    await tester.pump();
    if (ready()) return;
    await Future<void>.delayed(const Duration(milliseconds: 20));
  }
  fail('surface e2e: $describe never rendered within $timeout');
}

/// Give the settings modal a surface tall enough for a whole section pane.
///
/// The hub mounts the selected section as one scrolling pane; at the default
/// 800x600 the appearance section's later rows sit below the fold, and a tap
/// on an off-screen row silently misses (the production behaviour — the row
/// IS reachable by scrolling). A taller viewport keeps the tap honest without
/// reaching into the widget's scroll state.
void useTallSurface(WidgetTester tester) {
  tester.view.physicalSize = const Size(1400, 1500);
  tester.view.devicePixelRatio = 1.0;
  addTearDown(tester.view.resetPhysicalSize);
  addTearDown(tester.view.resetDevicePixelRatio);
}

// ---------------------------------------------------------------------------
// Voice fakes (the page's own service contract)
// ---------------------------------------------------------------------------

/// A [VoiceServiceContract] whose status and events calls can each be held
/// open by a Completer, so a test can prove a poll TICK is dropped while the
/// previous request is unresolved.
class _FakeVoiceService implements VoiceServiceContract {
  _FakeVoiceService();

  /// Rows the status RPC answers with when it is not gated.
  List<VoiceSessionRow> sessions = const [];

  int statusCalls = 0;
  int eventsCalls = 0;

  /// When set, status() returns this future instead of completing at once.
  Completer<List<VoiceSessionRow>>? statusGate;

  /// When set, events() returns this future instead of completing at once.
  Completer<VoiceLocalEventsResult>? eventsGate;

  @override
  Future<List<VoiceSessionRow>> status() {
    statusCalls++;
    final gate = statusGate;
    if (gate != null) return gate.future;
    return Future.value(sessions);
  }

  @override
  Future<VoiceLocalEventsResult> events(
    String callId, {
    int? cursor,
    int? limit,
  }) {
    eventsCalls++;
    final gate = eventsGate;
    if (gate != null) return gate.future;
    return Future.value(
      VoiceLocalEventsResult(
        callId: callId,
        events: const <VoiceCallEvent>[],
        cursor: cursor ?? 0,
        found: true,
      ),
    );
  }

  @override
  Future<String> mainConfigRaw() async => '{}';

  @override
  Future<VoiceLocalOpenResult> open(String employeeId, String label) =>
      throw UnimplementedError('open is not exercised by this tier');

  @override
  Future<bool> end(String callId) =>
      throw UnimplementedError('end is not exercised by this tier');
}

VoiceSessionRow _liveSession() => const VoiceSessionRow(
  callId: 'call-1',
  employeeId: 'agent-1',
  targetName: 'alice',
  targetDisplay: 'local:alice',
  target: '',
  sinceRfc3339: '2026-12-29T09:00:00Z',
  leg: 'local',
);

/// Pump [VoicePage] on a container whose voiceProvider is backed by [fake].
Future<ProviderContainer> _pumpVoicePage(
  WidgetTester tester,
  _FakeVoiceService fake,
) async {
  final container = ProviderContainer(
    overrides: [
      // The page's ONLY service seam: the notifier the provider builds is the
      // one under test (poll cadence, PollGuard, telemetry reconcile) — only
      // its transport is faked.
      voiceProvider.overrideWith(
        (ref) => VoicePageNotifier(
          voiceService: fake,
          // Seeded jitter: every poll interval is `base ± 15%`, so a fixed
          // seed keeps each tick inside a window the test pumps past exactly.
          random: Random(7),
        ),
      ),
      app.ttsProvider.overrideWith((ref) => FakeTtsNotifier()),
    ],
  );
  await tester.pumpWidget(
    MaterialApp(
      home: UncontrolledProviderScope(
        container: container,
        child: const Scaffold(body: VoicePage()),
      ),
    ),
  );
  return container;
}

// ---------------------------------------------------------------------------

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();
  // Real loopback sockets under the flutter_test binding (the mock
  // HttpOverrides would answer every request with an empty 400).
  useRealHttp();

  // ------------------------------------------------------------------ settings
  group('settings hub', () {
    late ScenarioDaemon daemon;

    setUp(() async {
      daemon = await ScenarioDaemon.start();
    });

    tearDown(() async {
      await daemon.dispose();
    });

    testWidgets('renders every registered section in the left list', (
      tester,
    ) async {
      useTallSurface(tester);
      late ProviderContainer container;
      await tester.runAsync(() async {
        container = pumpSurface(
          tester,
          daemon: daemon,
          child: const SettingsPage(),
        );
      });
      addTearDown(container.dispose);
      await tester.pump();

      // Enumerated from the REGISTRY, not a hand-written list: a section
      // added to either source file is asserted here on arrival.
      final sections = <SettingsSection>[
        ...clientSettingsSections(),
        ...daemonSettingsSections(),
      ];
      expect(
        sections.length,
        greaterThanOrEqualTo(10),
        reason: 'the hub ships client + daemon sections at this HEAD',
      );
      for (final section in sections) {
        expect(
          find.byKey(ValueKey('settings-section-${section.id}')),
          findsOneWidget,
          reason: 'section "${section.id}" is registered but does not render',
        );
      }
      // The selected section's pane (index 0 = connection) is mounted and its
      // topics are on screen, so the hub is not just a list.
      expect(find.text('connection'), findsWidgets);
      expect(find.text('daemon host'), findsOneWidget);
    });

    testWidgets('a bound write persists through the daemon and the row shows '
        'the stored value', (tester) async {
      useTallSurface(tester);
      late ProviderContainer container;
      await tester.runAsync(() async {
        container = pumpSurface(
          tester,
          daemon: daemon,
          child: const SettingsPage(),
        );
      });
      addTearDown(container.dispose);
      await tester.pump();

      // Wait for the initial config load so the row renders the STORED value
      // (rendering.markdown = true) rather than the row default.
      await tester.runAsync(
        () => waitForOutcome(
          tester,
          () =>
              container.read(clientConfigProvider).read('rendering.markdown') ==
              true,
          describe: 'initial client config load',
        ),
      );
      await tester.pump();

      await tester.tap(
        find.byKey(const ValueKey('settings-section-appearance')),
      );
      await tester.pump();

      final switchFinder = find.descendant(
        of: find.byKey(const ValueKey('settings-row-rendering.markdown')),
        matching: find.byType(Switch),
      );
      expect(switchFinder, findsOneWidget);
      expect(
        tester.widget<Switch>(switchFinder).value,
        isTrue,
        reason: 'the row must start from the stored value',
      );

      await tester.runAsync(() async {
        await tester.tap(switchFinder);
        await tester.pump();
        await waitForOutcome(
          tester,
          () =>
              daemon.clientPatches.isNotEmpty &&
              container.read(clientConfigProvider).read('rendering.markdown') ==
                  false,
          describe: 'the markdown toggle write to round-trip',
        );
      });
      await tester.pump();

      // The write left as an RFC 7396 merge patch carrying the dotted key...
      expect(daemon.clientPatches, hasLength(1));
      expect(daemon.clientPatches.single, {
        'rendering': {'markdown': false},
      });
      // ...the daemon stored it (a re-read returns the new document)...
      expect(daemon.clientConfig['rendering']['markdown'], isFalse);
      // ...and the surface CONFIRMS it: the row renders the stored value and
      // no failure banner is on screen.
      expect(
        tester.widget<Switch>(switchFinder).value,
        isFalse,
        reason: 'the switch must render the value the daemon now stores',
      );
      expect(find.byKey(const ValueKey('settings-error-banner')), findsNothing);
    });

    testWidgets('a refused write names the failure and keeps the attempted '
        'value (no silent revert)', (tester) async {
      useTallSurface(tester);
      daemon.failClientPatch = true;
      late ProviderContainer container;
      await tester.runAsync(() async {
        container = pumpSurface(
          tester,
          daemon: daemon,
          child: const SettingsPage(),
        );
      });
      addTearDown(container.dispose);
      await tester.pump();

      await tester.runAsync(
        () => waitForOutcome(
          tester,
          () =>
              container.read(clientConfigProvider).read('rendering.markdown') ==
              true,
          describe: 'initial client config load',
        ),
      );
      await tester.pump();
      await tester.tap(
        find.byKey(const ValueKey('settings-section-appearance')),
      );
      await tester.pump();

      final switchFinder = find.descendant(
        of: find.byKey(const ValueKey('settings-row-rendering.markdown')),
        matching: find.byType(Switch),
      );

      await tester.runAsync(() async {
        await tester.tap(switchFinder);
        await tester.pump();
        await waitForOutcome(
          tester,
          () => find
              .byKey(const ValueKey('settings-error-banner'))
              .evaluate()
              .isNotEmpty,
          describe: 'the refused write to report itself',
        );
      });
      await tester.pump();

      // The daemon's own message is named, scoped to the row that failed.
      expect(
        find.textContaining('could not save markdown rendering'),
        findsOneWidget,
      );
      expect(
        find.textContaining('config file is read-only'),
        findsOneWidget,
        reason: 'the daemon message must reach the banner, not a generic one',
      );
      // NOT a silent revert: the row still shows the value the user chose
      // (so the save bar can retry/discard) instead of snapping back to the
      // stored one with no explanation.
      expect(
        tester.widget<Switch>(switchFinder).value,
        isFalse,
        reason: 'a refused write must not silently revert the row',
      );
      // And the daemon never accepted it.
      expect(daemon.clientConfig['rendering']['markdown'], isTrue);
      expect(daemon.clientPatches, hasLength(1));
    });

    testWidgets('the palette row offers every registry variant', (
      tester,
    ) async {
      useTallSurface(tester);
      late ProviderContainer container;
      await tester.runAsync(() async {
        container = pumpSurface(
          tester,
          daemon: daemon,
          child: const SettingsPage(),
        );
      });
      addTearDown(container.dispose);
      await tester.pump();
      await tester.runAsync(
        () => waitForOutcome(
          tester,
          () =>
              container.read(clientConfigProvider).read('rendering.ui_theme') ==
              'meept',
          describe: 'initial client config load',
        ),
      );
      await tester.pump();

      await tester.tap(
        find.byKey(const ValueKey('settings-section-appearance')),
      );
      await tester.pump();

      final dropdown = find.descendant(
        of: find.byKey(const ValueKey('settings-row-rendering.ui_theme')),
        matching: find.byType(MeeptSelect<String>),
      );
      expect(dropdown, findsOneWidget);
      await tester.tap(dropdown);
      await tester.pumpAndSettle();

      final variants = paletteVariantNames;
      expect(
        variants.length,
        greaterThan(1),
        reason: 'the registry must carry more than the house variant',
      );
      final missing = <String>[];
      for (final name in variants) {
        if (find.text(name).evaluate().isEmpty) missing.add(name);
      }
      expect(
        missing,
        isEmpty,
        reason:
            'the palette dropdown must list every registry variant; '
            'missing: $missing',
      );
      // Teeth: a name that is NOT a variant must not appear, so the finder
      // above cannot pass on a tree-wide coincidence.
      expect(find.text('not-a-variant'), findsNothing);
    });
  });

  // --------------------------------------------------------------------- voice
  group('voice page', () {
    testWidgets('renders live status rows and the per-call telemetry feed', (
      tester,
    ) async {
      final fake = _FakeVoiceService()..sessions = [_liveSession()];
      final container = await _pumpVoicePage(tester, fake);
      addTearDown(container.dispose);

      // First tick (1s after the page goes polling-active) bootstraps the
      // status list; the live row then renders.
      await tester.pump();
      await tester.pump(const Duration(seconds: 1));
      expect(fake.statusCalls, 1);
      expect(find.text('agent-1 -> local:alice'), findsOneWidget);
      expect(
        find.textContaining('local - since 2026-12-29T09:00:00Z'),
        findsOneWidget,
      );

      // One telemetry batch lands (the 1s ring poll) and renders verbatim.
      fake.eventsGate = Completer<VoiceLocalEventsResult>();
      await tester.pump(const Duration(milliseconds: 1150));
      expect(fake.eventsCalls, 1);
      fake.eventsGate!.complete(
        const VoiceLocalEventsResult(
          callId: 'call-1',
          events: [
            VoiceCallEvent(
              seq: 1,
              kind: 'heard',
              at: '2026-12-29T10:00:00Z',
              text: 'hi there',
            ),
            VoiceCallEvent(
              seq: 2,
              kind: 'turn_final',
              at: '2026-12-29T10:00:02Z',
              words: 4,
              ms: 900,
            ),
          ],
          cursor: 2,
          found: true,
        ),
      );
      // The batch resolves on a microtask, so one frame delivers it and the
      // next paints it.
      await tester.pump();
      await tester.pump();
      expect(
        container.read(voiceProvider).events['call-1'],
        hasLength(2),
        reason: 'the poll batch must land in the state the feed renders',
      );
      expect(find.text('10:00:00 heard: hi there'), findsOneWidget);
      expect(find.textContaining('4 words'), findsOneWidget);
    });

    testWidgets('the 1s telemetry poll is single-flight (fake clock)', (
      tester,
    ) async {
      final fake = _FakeVoiceService()..sessions = [_liveSession()];
      final container = await _pumpVoicePage(tester, fake);
      addTearDown(container.dispose);

      await tester.pump();
      await tester.pump(const Duration(seconds: 1));
      expect(fake.statusCalls, 1, reason: 'the bootstrap status refresh');

      // Hold the FIRST telemetry read open: every 1s tick that lands while it
      // is unresolved must be dropped, not stacked.
      fake.eventsGate = Completer<VoiceLocalEventsResult>();
      await tester.pump(const Duration(milliseconds: 1150));
      expect(fake.eventsCalls, 1, reason: 'first ring poll fired');

      // Three more cadence windows (1.15s each = the MAXIMUM jittered
      // interval, so exactly one tick lands per window; ~3.45s total stays
      // under the 5s ring-call timeout so the held future is still in
      // flight). A stacking poller would be at 4 by now.
      await tester.pump(const Duration(milliseconds: 1150));
      await tester.pump(const Duration(milliseconds: 1150));
      await tester.pump(const Duration(milliseconds: 1150));
      expect(
        fake.eventsCalls,
        1,
        reason:
            'a tick that lands on an unresolved ring read must be '
            'dropped (PollGuard single-flight), not stacked',
      );

      // Release the held read: the guard frees and the next cadence window
      // polls again — single-flight must not wedge the poller.
      fake.eventsGate!.complete(
        const VoiceLocalEventsResult(
          callId: 'call-1',
          events: [],
          cursor: 0,
          found: true,
        ),
      );
      fake.eventsGate = null;
      await tester.pump();
      // Pump bounded 100ms steps until the resumed poll lands. One 1150ms
      // pump is not exact: a tick pending near the window start plus the
      // shortest re-armed interval (850ms) can both land inside it, so the
      // count can pass 2 in one pump depending on timer phase.
      for (var i = 0; i < 25 && fake.eventsCalls < 2; i++) {
        await tester.pump(const Duration(milliseconds: 100));
      }
      expect(
        fake.eventsCalls,
        greaterThanOrEqualTo(2),
        reason: 'the poller resumes after release',
      );
    });

    testWidgets('the 2s status poll is single-flight (fake clock)', (
      tester,
    ) async {
      final fake = _FakeVoiceService();
      fake.statusGate = Completer<List<VoiceSessionRow>>();
      final container = await _pumpVoicePage(tester, fake);
      addTearDown(container.dispose);

      await tester.pump();
      await tester.pump(const Duration(seconds: 1));
      expect(fake.statusCalls, 1, reason: 'the bootstrap status refresh');

      // Two cadence windows with the first read unresolved: still one call.
      await tester.pump(const Duration(milliseconds: 2100));
      await tester.pump(const Duration(milliseconds: 2100));
      expect(
        fake.statusCalls,
        1,
        reason: 'status ticks must be dropped while a read is in flight',
      );

      fake.statusGate!.complete(const <VoiceSessionRow>[]);
      fake.statusGate = null;
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 2100));
      expect(fake.statusCalls, 2);
    });
  });

  // ------------------------------------------------------------------- metrics
  group('metrics panel', () {
    late ScenarioDaemon daemon;

    setUp(() async {
      daemon = await ScenarioDaemon.start();
    });

    tearDown(() async {
      await daemon.dispose();
    });

    testWidgets('renders every section from daemon-shaped data', (
      tester,
    ) async {
      late ProviderContainer container;
      await tester.runAsync(() async {
        container = pumpSurface(
          tester,
          daemon: daemon,
          child: const Scaffold(body: MetricsPanel()),
        );
      });
      addTearDown(container.dispose);
      await tester.pump();

      await tester.runAsync(
        () => waitForOutcome(
          tester,
          () =>
              container.read(metricsProvider).reviewGrades['model'] != null &&
              container.read(metricsProvider).reviewGrades['judge'] != null,
          describe: 'live metrics + both grades fetches',
        ),
      );
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 20));

      // Live tiles from the snapshot.
      expect(find.text('active agents'), findsOneWidget);
      expect(find.text('queue depth'), findsOneWidget);
      expect(find.text('req/sec'), findsOneWidget);
      // Every section heading renders, in order.
      for (final heading in const [
        'totals',
        'model usage',
        'agent usage',
        'grades by model',
        'grades by judge',
        'model x category breakdown',
      ]) {
        expect(
          find.text(heading),
          findsOneWidget,
          reason: 'metrics section "$heading" must render',
        );
      }
      // Grades tables render from the wire rows (label when present).
      expect(find.text('GLM X'), findsOneWidget);
      expect(find.text('code reviewer'), findsOneWidget);
      // The breakdown tile renders its rows.
      expect(find.textContaining('glm-x correctness'), findsOneWidget);
      // Sections the daemon does not report degrade to an honest note.
      expect(
        find.text('usage totals not reported by this daemon'),
        findsOneWidget,
      );
      expect(find.textContaining('grades unavailable'), findsNothing);
    });

    testWidgets('a failed grades fetch renders a failure, not "no reviews '
        'recorded"', (tester) async {
      daemon.failGrades = true;
      late ProviderContainer container;
      await tester.runAsync(() async {
        container = pumpSurface(
          tester,
          daemon: daemon,
          child: const Scaffold(body: MetricsPanel()),
        );
      });
      addTearDown(container.dispose);
      await tester.pump();

      await tester.runAsync(
        () => waitForOutcome(
          tester,
          () =>
              container
                  .read(metricsProvider)
                  .reviewGradeErrors
                  .containsKey('model') &&
              container
                  .read(metricsProvider)
                  .reviewGradeErrors
                  .containsKey('judge'),
          describe: 'both grades fetches to fail',
        ),
      );
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 20));

      // E-8: a failed fetch is a FAILURE, never a factual claim about data
      // that never arrived.
      expect(
        find.textContaining('grades unavailable:'),
        findsNWidgets(2),
        reason: 'one failure note per group_by',
      );
      expect(
        find.textContaining('reviews store offline'),
        findsWidgets,
        reason: 'the daemon cause must be named',
      );
      expect(
        find.text('no reviews recorded in this window'),
        findsNothing,
        reason: 'a failed fetch must never render as an empty result',
      );
      // The live tiles and the breakdown keep working (isolation).
      expect(find.text('active agents'), findsOneWidget);
      expect(find.textContaining('glm-x correctness'), findsOneWidget);
    });
  });

  // ------------------------------------------------------------------ calendar
  group('calendar panel', () {
    late ScenarioDaemon daemon;

    setUp(() async {
      daemon = await ScenarioDaemon.start();
    });

    tearDown(() async {
      await daemon.dispose();
    });

    testWidgets('a switched-off calendar service (503) renders the explicit '
        'not-configured state, once, with no busy banner', (tester) async {
      daemon.calendar = CalendarScenario.notConfigured;
      late ProviderContainer container;
      await tester.runAsync(() async {
        container = pumpSurface(
          tester,
          daemon: daemon,
          child: const Scaffold(body: CalendarPanel()),
        );
      });
      addTearDown(container.dispose);
      await tester.pump();

      await tester.runAsync(
        () => waitForOutcome(
          tester,
          () => find
              .byKey(const ValueKey('calendar-not-configured'))
              .evaluate()
              .isNotEmpty,
          describe: 'the calendar not-configured state',
        ),
      );
      await tester.pump();

      // The explicit state, in the daemon's own terms.
      expect(
        find.byKey(const ValueKey('calendar-not-configured')),
        findsOneWidget,
      );
      expect(
        find.textContaining(
          'calendar is not configured on this daemon '
          '(calendar.enabled = false)',
        ),
        findsOneWidget,
      );
      // NOT the generic transient banner the 503 used to collapse into.
      expect(find.byType(ErrorBanner), findsNothing);
      expect(find.textContaining('daemon is busy'), findsNothing);
      expect(find.textContaining('unavailable'), findsNothing);
      // And no affordance that could never succeed.
      expect(findByTooltip('refresh'), findsNothing);
      expect(findByTooltip('create event'), findsNothing);

      // Permanence: the switched-off 503 is not retried.
      expect(
        daemon.calendarRequests,
        1,
        reason: 'a permanent service-unavailable 503 must be attempted once',
      );
      await tester.pump(const Duration(seconds: 1));
      expect(daemon.calendarRequests, 1);
    });

    testWidgets('a 200 renders the day\'s events', (tester) async {
      late ProviderContainer container;
      await tester.runAsync(() async {
        container = pumpSurface(
          tester,
          daemon: daemon,
          child: const Scaffold(body: CalendarPanel()),
        );
      });
      addTearDown(container.dispose);
      await tester.pump();

      await tester.runAsync(
        () => waitForOutcome(
          tester,
          () => find.text('standup').evaluate().isNotEmpty,
          describe: 'the calendar event list',
        ),
      );
      await tester.pump();

      expect(find.text('standup'), findsOneWidget);
      expect(find.text('release freeze'), findsOneWidget);
      expect(find.text('09:30 - 09:45'), findsOneWidget);
      expect(find.text('all day'), findsOneWidget);
      expect(
        find.byKey(const ValueKey('calendar-not-configured')),
        findsNothing,
      );
      expect(find.byType(ErrorBanner), findsNothing);
    });

    testWidgets('a 500 keeps the error banner with the daemon\'s own message', (
      tester,
    ) async {
      daemon.calendar = CalendarScenario.broken;
      late ProviderContainer container;
      await tester.runAsync(() async {
        container = pumpSurface(
          tester,
          daemon: daemon,
          child: const Scaffold(body: CalendarPanel()),
        );
      });
      addTearDown(container.dispose);
      await tester.pump();

      await tester.runAsync(
        () => waitForOutcome(
          tester,
          () => find.byType(ErrorBanner).evaluate().isNotEmpty,
          describe: 'the calendar error banner',
        ),
      );
      await tester.pump();

      expect(find.byType(ErrorBanner), findsOneWidget);
      expect(
        find.textContaining('calendar backend crashed'),
        findsOneWidget,
        reason: 'a real failure keeps its own message, not a generic one',
      );
      expect(
        find.byKey(const ValueKey('calendar-not-configured')),
        findsNothing,
        reason: 'a 500 is a failure, not a configuration state',
      );
      expect(daemon.calendarRequests, 1);
    });
  });

  // ------------------------------------------------------------------- pairing
  group('pairing gate', () {
    const secureStorageChannel = MethodChannel(
      'plugins.it_nomads.com/flutter_secure_storage',
    );
    final keychain = <String, String>{};

    setUpAll(() async {
      // The gate's dev-key auto-pair reads $HOME/.meept/dev_key on desktop; a
      // developer machine that has one would pair before the code form ever
      // renders. This override resolves that ONE path to a nonexistent probe
      // (the same lever test/features/pairing/pairing_gate_test.dart uses).
      DaemonCertPinner.setFingerprintForTesting(
        pairingFixtureCertFingerprint(),
      );
      SharedPreferences.setMockInitialValues(<String, Object>{});
      TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger
          .setMockMethodCallHandler(secureStorageChannel, (call) async {
            switch (call.method) {
              case 'read':
                return keychain[call.arguments['key'] as String];
              case 'write':
                keychain[call.arguments['key'] as String] =
                    call.arguments['value'] as String;
                return null;
              case 'delete':
              case 'deleteAll':
                keychain.clear();
                return null;
              case 'readAll':
                return Map<String, String>.of(keychain);
              case 'containsKey':
                return keychain.containsKey(call.arguments['key'] as String);
              default:
                return null;
            }
          });
      await IOOverrides.runZoned(
        () => StorageService.instance.init(),
        createFile: _noDevKeyCreateFile,
      );
    });

    tearDownAll(DaemonCertPinner.invalidate);

    tearDown(() async {
      keychain.clear();
      await IOOverrides.runZoned(
        () => StorageService.instance.clearApiKey(),
        createFile: _noDevKeyCreateFile,
      );
    });

    Future<void> pumpGate(
      WidgetTester tester,
      VoidCallback onPaired,
      PairingStubDaemon daemon,
    ) async {
      await IOOverrides.runZoned(() async {
        await tester.runAsync(() async {
          await StorageService.instance.setApiHost('127.0.0.1');
          await StorageService.instance.setApiPort(daemon.port);
          await tester.pumpWidget(
            ProviderScope(
              child: MaterialApp(home: PairingGate(onPaired: onPaired)),
            ),
          );
          await waitForOutcome(
            tester,
            () => find
                .widgetWithText(TextFormField, 'pairing code')
                .evaluate()
                .isNotEmpty,
            describe: 'the pairing code form',
          );
        });
      }, createFile: _noDevKeyCreateFile);
      await tester.pump();
    }

    Future<void> submitCode(
      WidgetTester tester,
      String code, {
      required bool Function() ready,
      required String describe,
    }) async {
      await IOOverrides.runZoned(() async {
        await tester.runAsync(() async {
          await tester.enterText(
            find.widgetWithText(TextFormField, 'pairing code'),
            code,
          );
          await tester.pump();
          await tester.tap(find.text('pair'));
          await waitForOutcome(tester, ready, describe: describe);
        });
      }, createFile: _noDevKeyCreateFile);
      await tester.pump();
    }

    testWidgets('a wrong code shows the daemon\'s rejection and stays gated', (
      tester,
    ) async {
      final daemon =
          await tester.runAsync(PairingStubDaemon.start) ??
          (await PairingStubDaemon.start());
      addTearDown(daemon.dispose);
      daemon
        ..exchangeStatus = 401
        ..exchangeBody = {
          'error': 'invalid_code',
          'message': 'invalid or expired pairing code',
        };

      var pairedCalled = false;
      await pumpGate(tester, () => pairedCalled = true, daemon);

      // The gate's safe posture renders first.
      expect(find.text('pair with daemon'), findsOneWidget);
      expect(find.text('pairing code'), findsOneWidget);
      expect(find.text('pair'), findsOneWidget);

      await submitCode(
        tester,
        'WRONG-CODE-0000',
        ready: () => find
            .textContaining('invalid or expired pairing code')
            .evaluate()
            .isNotEmpty,
        describe: 'the daemon rejection to render',
      );

      // The wire call happened and carried the submitted code...
      expect(daemon.requestCount, 1);
      expect(daemon.requests.single['body'], {'code': 'WRONG-CODE-0000'});
      // ...the rejection is shown verbatim (lowercased), the gate stays up...
      expect(find.text('invalid or expired pairing code'), findsOneWidget);
      expect(pairedCalled, isFalse, reason: 'a rejected code must not pair');
      // ...and nothing was stored.
      expect(StorageService.instance.getApiKey(), isNull);
    });

    testWidgets('a right code stores the key and proceeds', (tester) async {
      final daemon =
          await tester.runAsync(PairingStubDaemon.start) ??
          (await PairingStubDaemon.start());
      addTearDown(daemon.dispose);
      daemon
        ..exchangeStatus = 200
        ..exchangeBody = {'api_key': 'devkey-5c1e7a9b0d3f'};

      var pairedCalled = false;
      await pumpGate(tester, () => pairedCalled = true, daemon);

      await submitCode(
        tester,
        'GOOD-CODE-1234',
        ready: () => pairedCalled,
        describe: 'onPaired to fire',
      );

      expect(daemon.requestCount, 1);
      expect(daemon.requests.single['body'], {'code': 'GOOD-CODE-1234'});
      expect(pairedCalled, isTrue);
      // The exchanged key is stored through the real storage seam, so the
      // connection stack re-reads it on the parent's rebuild.
      expect(StorageService.instance.getApiKey(), 'devkey-5c1e7a9b0d3f');
    });
  });
}

/// The dev-key probe override: resolve `$HOME/.meept/dev_key` to a fixed
/// nonexistent temp path so the gate's desktop auto-pair declines, without
/// touching the machine's real `$HOME`. Everything else falls through to
/// `super.createFile`, which is what keeps the override from recursing into
/// itself (a bare `File(path)` would).
final class _NoDevKeyOverrides extends IOOverrides {
  late final String _devKeyPath =
      '${Platform.environment['HOME'] ?? Platform.environment['USERPROFILE'] ?? ''}'
      '/.meept/dev_key';

  @override
  File createFile(String path) {
    if (path == _devKeyPath) {
      return File('${Directory.systemTemp.path}/pairing_e2e_no_such_dev_key');
    }
    return super.createFile(path);
  }
}

final _NoDevKeyOverrides _noDevKey = _NoDevKeyOverrides();

File _noDevKeyCreateFile(String path) => _noDevKey.createFile(path);
