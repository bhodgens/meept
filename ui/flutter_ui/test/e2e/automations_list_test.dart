// Leaf 04/02 gate: the automations tab/list over the C5 scheduler HTTP
// surface, plus the rail registration.
//
// Two idioms, both hermetic (no live daemon):
//   (a) fake Dio adapter against the real AutomationNotifier + real widgets
//       (idiom: overwatch_option_rationale_test.dart:28);
//   (b) real router + StubDaemon for the rail-entry / route-resolve case
//       (idiom: gui_rail_test.dart's pumpShell).
//
// Colors ride the CyberpunkColors getters only (no-hex gate) and every
// rendered string is lowercase (repo UI rule).
import 'dart:convert';

import 'package:dio/dio.dart';
import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:go_router/go_router.dart';

import 'package:meept_ui/core/gui_section.dart';
import 'package:meept_ui/core/router.dart';
import 'package:meept_ui/features/automations/automations_list.dart';
import 'package:meept_ui/features/automations/automations_tab.dart';
import 'package:meept_ui/models/api_models.dart';
import 'package:meept_ui/providers/automation_provider.dart';
import 'package:meept_ui/providers/providers.dart'
    show sdkClientProvider, websocketProvider;
import 'package:meept_ui/services/sdk_client.dart';
import 'package:meept_ui/services/websocket_service.dart';

import '../support/hermetic_sdk_client.dart';

/// Rail-entry seam (same contract as gui_rail_test.dart).
Key railKey(String name) => ValueKey('rail-$name');

// ===== Fixtures (C5 ListJobsResponse items, 04/01 shape) =====

Map<String, dynamic> _dailyJob() => {
  'id': 'j-daily',
  'name': 'daily standup',
  'type': 'agent',
  'schedule': '0 9 * * *',
  'enabled': true,
  'next_run': '2026-12-25T09:00:00-07:00',
  'last_run': '2026-12-24T09:00:00-07:00',
  'run_count': 3,
  'is_running': false,
  'timing': {
    'kind': 'daily',
    'time': '09:00:00',
    'time_zone': 'America/Denver',
  },
  'target': {'kind': 'session', 'session_id': 'sess-7'},
  'config': {
    'id': 'j-daily',
    'permission': 'read-only',
    'updated_at': '2026-12-23T12:00:00Z',
    'agent_config': {'prompt': 'post the standup summary'},
    'tags': ['standup'],
  },
};

Map<String, dynamic> _pausedJob() => {
  'id': 'j-paused',
  'name': 'weekly digest',
  'type': 'agent',
  'schedule': '0 8 * * 1',
  'enabled': false,
  'run_count': 1,
  'is_running': false,
  'timing': {
    'kind': 'weekly',
    'time': '08:00:00',
    'weekdays': [1],
  },
  'config': {'id': 'j-paused'},
};

Map<String, dynamic> _endedJob() => {
  'id': 'j-ended',
  'name': 'one shot reminder',
  'type': 'reminder',
  'schedule': '',
  'enabled': false,
  'is_running': false,
  'run_count': 1,
  'one_shot_failed': true,
  'timing': {'kind': 'at', 'at': '2026-12-20T15:00:00-07:00'},
  'config': {'id': 'j-ended'},
};

/// Legacy minimal payload (pre-C5 daemon): only the original nine keys.
Map<String, dynamic> _legacyJob() => {
  'id': 'j-legacy',
  'name': 'legacy job',
  'schedule': '@every 1h',
  'enabled': true,
  'next_run': '2026-12-25T10:00:00Z',
  'last_run': '2026-12-25T09:00:00Z',
  'last_error': '',
  'run_count': 12,
  'is_running': false,
};

// ===== Fake adapter (idiom: overwatch_option_rationale_test.dart) =====

class _SchedulerAdapter implements HttpClientAdapter {
  _SchedulerAdapter({required this.jobs});

  final List<Map<String, dynamic>> jobs;
  final List<String> calls = [];

  /// When set, POST .../run answers 409 with this error text (the C4 floor
  /// refusal shape from 04/01).
  String? runRefusal;

  static final Map<String, List<String>> _jsonHeaders = {
    Headers.contentTypeHeader: [Headers.jsonContentType],
  };

  @override
  Future<ResponseBody> fetch(
    RequestOptions options,
    Stream<List<int>>? requestStream,
    Future<void>? cancelFuture,
  ) async {
    final method = options.method;
    final path = options.uri.path;
    calls.add('$method $path');

    if (method == 'GET' && path == '/api/v1/scheduler/jobs') {
      return _json(200, {'jobs': jobs, 'count': jobs.length});
    }
    final runMatch = RegExp(r'^/api/v1/scheduler/jobs/([^/]+)/run$')
        .firstMatch(path);
    if (method == 'POST' && runMatch != null) {
      final id = runMatch.group(1)!;
      if (runRefusal != null) {
        return _json(409, {
          'success': false,
          'job_id': id,
          'error': runRefusal,
        });
      }
      return _json(200, {'success': true, 'job_id': id});
    }
    final pauseMatch = RegExp(r'^/api/v1/scheduler/jobs/([^/]+)/pause$')
        .firstMatch(path);
    if (method == 'POST' && pauseMatch != null) {
      _setEnabled(pauseMatch.group(1)!, false);
      return _json(200, {'status': 'paused'});
    }
    final resumeMatch = RegExp(r'^/api/v1/scheduler/jobs/([^/]+)/resume$')
        .firstMatch(path);
    if (method == 'POST' && resumeMatch != null) {
      _setEnabled(resumeMatch.group(1)!, true);
      return _json(200, {'status': 'resumed'});
    }
    if (method == 'DELETE') {
      final deleteMatch = RegExp(r'^/api/v1/scheduler/jobs/([^/]+)$')
          .firstMatch(path);
      if (deleteMatch != null) {
        jobs.removeWhere((j) => j['id'] == deleteMatch.group(1));
        return _json(200, {'status': 'removed'});
      }
    }
    return _json(404, {'error': 'stub scheduler: unhandled $method $path'});
  }

  void _setEnabled(String id, bool enabled) {
    for (final job in jobs) {
      if (job['id'] == id) job['enabled'] = enabled;
    }
  }

  ResponseBody _json(int status, Map<String, dynamic> body) =>
      ResponseBody.fromString(jsonEncode(body), status, headers: _jsonHeaders);

  @override
  void close({bool force = false}) {}
}

SdkApiClient _clientWith(_SchedulerAdapter adapter) {
  final client = SdkApiClient(host: '127.0.0.1', port: 65432);
  client.dio.httpClientAdapter = adapter;
  return client;
}

Future<ProviderContainer> _pumpTab(
  WidgetTester tester,
  _SchedulerAdapter adapter,
) async {
  tester.view.physicalSize = const Size(1200, 1400);
  tester.view.devicePixelRatio = 1.0;
  addTearDown(tester.view.reset);
  final container = ProviderContainer(
    overrides: [sdkClientProvider.overrideWith((_) => _clientWith(adapter))],
  );
  addTearDown(container.dispose);
  await tester.runAsync(() async {
    await tester.pumpWidget(
      UncontrolledProviderScope(
        container: container,
        child: const MaterialApp(home: Scaffold(body: AutomationsTab())),
      ),
    );
    await tester.pump();
    // Drain the tab's post-frame refresh against the fake adapter in the
    // real async zone (the auto-load starts before the test can intercept
    // it), so no dio receive-timeout timer outlives the test.
    await Future<void>.delayed(const Duration(milliseconds: 100));
  });
  await tester.pump();
  return container;
}

/// Run [action] (a tap that fires a notifier mutation) and settle its
/// HTTP round trip against the fake adapter in the real async zone.
Future<void> tapAndSettle(WidgetTester tester, Finder target) async {
  await tester.runAsync(() async {
    await tester.tap(target);
    // Drive the popup close (onSelected fires when the route pops) and the
    // notifier's dio round trip, both in real time here.
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 400));
    await Future<void>.delayed(const Duration(milliseconds: 200));
  });
  await tester.pump();
  await tester.pump();
}

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();

  group('AutomationJobView model (02a)', () {
    test('c5 payload parses additive keys incl. config fallbacks', () {
      final job = AutomationJobView.fromJson(_dailyJob());
      expect(job.id, 'j-daily');
      expect(job.name, 'daily standup');
      expect(job.enabled, isTrue);
      expect(job.timingKind, 'daily');
      expect(job.nextRun, isNotNull);
      expect(job.targetKind, 'session');
      expect(job.targetSessionId, 'sess-7');
      // permission/updated_at ride through the config pass-through.
      expect(job.permission, 'read-only');
      expect(job.updatedAt, isNotNull);
      expect(job.prompt, 'post the standup summary');
      expect(job.tags, ['standup']);
    });

    test('legacy minimal payload parses with tolerant defaults', () {
      final job = AutomationJobView.fromJson(_legacyJob());
      expect(job.id, 'j-legacy');
      expect(job.timingKind, isEmpty);
      expect(job.oneShotFailed, isFalse);
      expect(job.oneShotFiredAt, isNull);
      expect(job.targetKind, isEmpty);
      expect(job.lastRunSessionId, isEmpty);
      expect(job.floorEndsAt, isNull);
      expect(job.floorSeconds, 0);
      expect(job.permission, isEmpty);
      expect(job.updatedAt, isNull);
      expect(job.tags, isEmpty);
      expect(job.prompt, isEmpty);
    });

    test('ended rule (R8): failed one-shot, fired one-shot, disabled at', () {
      final failed = AutomationJobView.fromJson(_endedJob());
      expect(failed.isEnded, isTrue);

      final fired = AutomationJobView.fromJson({
        'id': 'x',
        'name': 'fired',
        'schedule': '',
        'enabled': true,
        'timing': {'kind': 'at', 'at': '2026-12-20T15:00:00Z'},
        'config': {'one_shot_fired_at': '2026-12-20T15:00:05Z'},
      });
      expect(fired.isEnded, isTrue);

      final live = AutomationJobView.fromJson(_dailyJob());
      expect(live.isEnded, isFalse);
      expect(live.isRecurring, isTrue);
    });
  });

  group('friendly schedule label', () {
    test('daily timing -> daily at HH:mm', () {
      expect(
        friendlyScheduleLabel({
          'timing': {'kind': 'daily', 'time': '09:00:00'},
        }),
        'daily at 09:00',
      );
    });

    test('every timing -> the compact every n<unit> form', () {
      expect(
        friendlyScheduleLabel({
          'timing': {'kind': 'every', 'every': '30m0s'},
        }),
        'every 30m',
      );
      expect(
        friendlyScheduleLabel({
          'timing': {'kind': 'every', 'every': '1h0m0s'},
        }),
        'every 1h',
      );
      // Multi-part Go durations keep their non-zero parts, drop the zeros.
      expect(
        friendlyScheduleLabel({
          'timing': {'kind': 'every', 'every': '1h30m0s'},
        }),
        'every 1h30m',
      );
    });

    test('no timing -> cron: <expr> with optional tz', () {
      expect(
        friendlyScheduleLabel({'schedule': '*/5 * * * *'}),
        'cron: */5 * * * *',
      );
      expect(
        friendlyScheduleLabel({
          'schedule': '0 9 * * *',
          'timing': {'kind': '', 'time_zone': 'America/Denver'},
        }),
        'cron: 0 9 * * * (America/Denver)',
      );
    });

    test('weekly timing -> <days> HH:mm (mockup vocabulary)', () {
      expect(
        friendlyScheduleLabel({
          'timing': {
            'kind': 'weekly',
            'time': '08:00:00',
            'weekdays': [1],
          },
        }),
        'mon 08:00',
      );
      expect(
        friendlyScheduleLabel({
          'timing': {
            'kind': 'weekly',
            'time': '08:00:00',
            'weekdays': [1, 3],
          },
        }),
        'mon,wed 08:00',
      );
    });

    test('at timing -> one-shot at <local datetime>', () {
      final label = friendlyScheduleLabel({
        'timing': {'kind': 'at', 'at': '2026-12-20T15:00:00Z'},
      });
      expect(label, startsWith('one-shot at 2026-'));
    });
  });

  group('filter buckets (02c)', () {
    test('enabled/paused/ended/all partition the fixture set', () {
      final jobs = [
        AutomationJobView.fromJson(_dailyJob()),
        AutomationJobView.fromJson(_pausedJob()),
        AutomationJobView.fromJson(_endedJob()),
      ];
      expect(
        applyAutomationFilters(
          jobs,
          AutomationFilter.enabled,
          '',
        ).map((j) => j.id),
        ['j-daily'],
      );
      expect(
        applyAutomationFilters(
          jobs,
          AutomationFilter.paused,
          '',
        ).map((j) => j.id),
        ['j-paused'],
      );
      expect(
        applyAutomationFilters(
          jobs,
          AutomationFilter.ended,
          '',
        ).map((j) => j.id),
        ['j-ended'],
      );
      expect(applyAutomationFilters(jobs, AutomationFilter.all, ''), jobs);
    });

    test('search filters name, target and schedule case-insensitively', () {
      final jobs = [
        AutomationJobView.fromJson(_dailyJob()),
        AutomationJobView.fromJson(_pausedJob()),
      ];
      expect(
        applyAutomationFilters(
          jobs,
          AutomationFilter.all,
          'STANDUP',
        ).map((j) => j.id),
        ['j-daily'],
      );
      expect(
        applyAutomationFilters(
          jobs,
          AutomationFilter.all,
          'digest',
        ).map((j) => j.id),
        ['j-paused'],
      );
      // Target line (mockup search set: name / target / schedule).
      expect(
        applyAutomationFilters(
          jobs,
          AutomationFilter.all,
          'sess-7',
        ).map((j) => j.id),
        ['j-daily'],
      );
      // Humanised schedule.
      expect(
        applyAutomationFilters(
          jobs,
          AutomationFilter.all,
          'mon 08:00',
        ).map((j) => j.id),
        ['j-paused'],
      );
      expect(
        applyAutomationFilters(jobs, AutomationFilter.all, 'nope'),
        isEmpty,
      );
    });
  });

  group('tab + list widget (02c/02d/02e)', () {
    testWidgets('renders every row and its schedule under the shared topbar', (
      tester,
    ) async {
      final adapter = _SchedulerAdapter(
        jobs: [_dailyJob(), _pausedJob(), _endedJob(), _legacyJob()],
      );
      await _pumpTab(tester, adapter);

      // The shared kit's topbar + strip replaced the ad-hoc header/chips.
      expect(find.byKey(const ValueKey('surface-topbar')), findsOneWidget);
      expect(find.text('RAIL › AUTOMATIONS'), findsOneWidget);
      expect(find.byKey(const ValueKey('surface-filter')), findsOneWidget);
      expect(find.byKey(const ValueKey('automation-j-daily')), findsOneWidget);
      expect(find.text('daily at 09:00'), findsOneWidget);
      // Next run is humanised now (`in 4m` / `3d ago`), not a timestamp; the
      // paused rule says `paused` in words.
      expect(
        tester
            .widget<Text>(
              find.byKey(const ValueKey('automation-j-paused-next')),
            )
            .data,
        'paused',
      );
      expect(
        tester
            .widget<Text>(find.byKey(const ValueKey('automation-j-daily-next')))
            .data,
        matches(RegExp(r'^(in |\d+[smhd] ago)')),
      );
      // The default bucket is `all` (mockup strip), so every rule renders.
      expect(find.byKey(const ValueKey('automation-j-paused')), findsOneWidget);
      expect(find.byKey(const ValueKey('automation-j-ended')), findsOneWidget);
      // legacy job: enabled + cron schedule -> the enabled bucket via recurring.
      expect(find.byKey(const ValueKey('automation-j-legacy')), findsOneWidget);
      expect(find.text('cron: @every 1h'), findsOneWidget);
    });

    testWidgets('filter chips switch the visible rows', (tester) async {
      final adapter = _SchedulerAdapter(
        jobs: [_dailyJob(), _pausedJob(), _endedJob()],
      );
      await _pumpTab(tester, adapter);

      // Shared strip chips: `surface-chip-<id>`.
      await tester.tap(find.byKey(const ValueKey('surface-chip-paused')));
      await tester.pump();
      await tester.pump();
      expect(find.byKey(const ValueKey('automation-j-paused')), findsOneWidget);
      expect(find.byKey(const ValueKey('automation-j-daily')), findsNothing);
      expect(find.byKey(const ValueKey('automation-j-ended')), findsNothing);

      await tester.tap(find.byKey(const ValueKey('surface-chip-ended')));
      await tester.pump();
      await tester.pump();
      expect(find.byKey(const ValueKey('automation-j-ended')), findsOneWidget);
      // The ended rule spells its state in the row's next-run column (state is
      // never colour-only); the old status pill is gone.
      expect(
        tester
            .widget<Text>(find.byKey(const ValueKey('automation-j-ended-next')))
            .data,
        'ended',
      );
      expect(find.text('ended'), findsWidgets);

      await tester.tap(find.byKey(const ValueKey('surface-chip-all')));
      await tester.pump();
      await tester.pump();
      expect(find.byKey(const ValueKey('automation-j-daily')), findsOneWidget);
      expect(find.byKey(const ValueKey('automation-j-paused')), findsOneWidget);
      expect(find.byKey(const ValueKey('automation-j-ended')), findsOneWidget);
    });

    testWidgets('search field narrows rows locally', (tester) async {
      final adapter = _SchedulerAdapter(
        jobs: [_dailyJob(), _pausedJob(), _endedJob()],
      );
      await _pumpTab(tester, adapter);

      await tester.enterText(
        find.byKey(const ValueKey('surface-filter-search')),
        'digest',
      );
      await tester.pump();
      expect(find.byKey(const ValueKey('automation-j-paused')), findsOneWidget);
      expect(find.byKey(const ValueKey('automation-j-daily')), findsNothing);
    });

    testWidgets('pause from the row menu calls the client and relists', (
      tester,
    ) async {
      final adapter = _SchedulerAdapter(jobs: [_dailyJob()]);
      await _pumpTab(tester, adapter);

      await tester.tap(
        find.descendant(
          of: find.byKey(const ValueKey('automation-j-daily-actions')),
          matching: find.text('⋯'),
        ),
      );
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 400));
      await tapAndSettle(
        tester,
        find.byKey(const ValueKey('surface-menu-pause')),
      );

      expect(
        adapter.calls,
        contains('POST /api/v1/scheduler/jobs/j-daily/pause'),
      );
      // The fake flipped enabled=false; the row leaves the enabled bucket —
      // the paused filter now shows it.
      await tester.tap(find.byKey(const ValueKey('surface-chip-enabled')));
      await tester.pump();
      await tester.pump();
      expect(find.byKey(const ValueKey('automation-j-daily')), findsNothing);
      await tester.tap(find.byKey(const ValueKey('surface-chip-paused')));
      await tester.pump();
      await tester.pump();
      expect(find.byKey(const ValueKey('automation-j-daily')), findsOneWidget);
    });

    testWidgets('run-now floor refusal surfaces the error text on the row', (
      tester,
    ) async {
      final adapter = _SchedulerAdapter(jobs: [_dailyJob()]);
      adapter.runRefusal = 'delivery floor active until 2026-12-25T09:01:00Z';
      final container = await _pumpTab(tester, adapter);

      await tester.tap(
        find.descendant(
          of: find.byKey(const ValueKey('automation-j-daily-actions')),
          matching: find.text('⋯'),
        ),
      );
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 400));
      await tapAndSettle(
        tester,
        find.byKey(const ValueKey('surface-menu-run')),
      );

      // The 409 refusal text reaches the UI (lowercase rule) and is pinned
      // on the job view via the notifier (floor refusal rides this path).
      expect(
        find.textContaining('delivery floor active until'),
        findsOneWidget,
      );
      final pinned = container
          .read(automationProvider)
          .jobs
          .firstWhere((j) => j.id == 'j-daily');
      expect(
        pinned.lastActionError.toLowerCase(),
        contains('delivery floor active'),
      );
    });

    testWidgets('delete confirms first; cancel never calls the client', (
      tester,
    ) async {
      final adapter = _SchedulerAdapter(jobs: [_dailyJob()]);
      await _pumpTab(tester, adapter);

      // Open the shared kebab, then pick the destructive item: the confirm
      // dialog must be up before anything mutates (no DELETE call yet).
      await tester.tap(
        find.descendant(
          of: find.byKey(const ValueKey('automation-j-daily-actions')),
          matching: find.text('⋯'),
        ),
      );
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 400));
      await tester.tap(find.byKey(const ValueKey('surface-menu-delete')));
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 400));
      expect(find.text('delete automation'), findsOneWidget);
      await tester.tap(find.byKey(const ValueKey('automation-delete-cancel')));
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 400));
      expect(adapter.calls.where((c) => c.startsWith('DELETE ')), isEmpty);
      expect(find.byKey(const ValueKey('automation-j-daily')), findsOneWidget);

      // Second pass: confirm deletes.
      await tester.tap(
        find.descendant(
          of: find.byKey(const ValueKey('automation-j-daily-actions')),
          matching: find.text('⋯'),
        ),
      );
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 400));
      await tester.tap(find.byKey(const ValueKey('surface-menu-delete')));
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 400));
      await tapAndSettle(
        tester,
        find.byKey(const ValueKey('automation-delete-confirm')),
      );

      expect(adapter.calls, contains('DELETE /api/v1/scheduler/jobs/j-daily'));
      expect(find.byKey(const ValueKey('automation-j-daily')), findsNothing);
    });

    testWidgets('empty state is lowercase', (tester) async {
      final adapter = _SchedulerAdapter(jobs: []);
      await _pumpTab(tester, adapter);
      // The empty row appears only after the post-frame refresh round-trip
      // lands; _pumpTab's fixed 100ms wait can miss it under CI load.
      final empty = find.text('no automations yet - use + new automation');
      for (var i = 0; i < 20 && empty.evaluate().isEmpty; i++) {
        await tester.runAsync(
          () => Future<void>.delayed(const Duration(milliseconds: 50)),
        );
        await tester.pump();
      }
      expect(empty, findsOneWidget);
    });
  });

  group('client layer (02a)', () {
    test('history method unwraps the deliveries array', () async {
      final adapter = _SchedulerAdapter(jobs: []);
      final client = _clientWith(adapter);
      // The stub answers 404 for history (not registered) — the client must
      // raise, not crash, and the envelope path is exercised by 04/03's
      // detail test once the fake serves it; here pin the 404 contract.
      await expectLater(
        client.getSchedulerJobHistory('j-x'),
        throwsA(isA<SdkApiException>()),
      );
    });
  });

  group('rail registration (02b)', () {
    test('sectionFromPath resolves /automations and the maps carry it', () {
      expect(sectionFromPath('/automations'), GuiSection.automations);
      expect(kSectionRoutes[GuiSection.automations], '/automations');
      expect(kSectionLabels[GuiSection.automations], 'automations');
      expect(kSectionKeys[GuiSection.automations], 'a');
      // Appended LAST (rail-order rule).
      expect(GuiSection.values.last, GuiSection.automations);
    });

    test('buildRouter registers the /automations route', () {
      final r = buildRouter(initialLocation: '/');
      addTearDown(r.dispose);
      final paths = r.configuration.routes
          .whereType<GoRoute>()
          .map((route) => route.path)
          .toSet();
      expect(paths, contains('/automations'));
    });

    testWidgets('the real shell renders rail-automations and the tab body', (
      tester,
    ) async {
      // Offline client idiom (gui_key_dispatch_test.dart): the shell boots
      // with no sockets, so no reconnect/request timer outlives the test.
      final container = ProviderContainer(
        overrides: [
          sdkClientProvider.overrideWith((_) => _RailOfflineClient()),
          websocketProvider.overrideWith((_) => _RailOfflineWebSocket()),
        ],
      );
      addTearDown(container.dispose);
      final router = buildRouter(initialLocation: '/automations');
      addTearDown(router.dispose);

      tester.view.physicalSize = const Size(1440, 900);
      tester.view.devicePixelRatio = 1.0;
      addTearDown(tester.view.reset);

      await tester.pumpWidget(
        UncontrolledProviderScope(
          container: container,
          child: MaterialApp.router(routerConfig: router),
        ),
      );
      await tester.pump();

      expect(
        find.byKey(railKey('automations')),
        findsOneWidget,
        reason: 'rail entry key seam: rail-<enum member name>',
      );
      expect(find.byType(AutomationsTab), findsOneWidget);
    });
  });
}

/// Offline SDK: empty scheduler list + the boot calls the shell makes, so
/// the rail/route assertion runs with zero timers and zero sockets.
class _RailOfflineClient extends HermeticSdkClient {
  _RailOfflineClient() : super(host: 'localhost', port: 65531);

  @override
  Future<List<Map<String, dynamic>>> listProjects() async => [];

  @override
  Future<String> getClientConfig() async => '';

  @override
  Future<List<Map<String, dynamic>>> listSchedulerJobs() async => [];
}

/// Dead connection: the shell's reconnect listener never opens a socket and
/// never schedules a poll timer.
class _RailOfflineWebSocket extends WebSocketService {
  _RailOfflineWebSocket() : super(host: 'localhost', port: 65531);

  @override
  Future<void> connect({String? path}) async {}
  @override
  void disconnect() {}
  @override
  void send(Map<String, dynamic> message) {}

  @override
  bool get isConnected => false;
}
