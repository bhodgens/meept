// Dedicated widget tests for AutomationsTab (#534 / TH-6).
//
// AutomationsTab previously had e2e coverage plus three QA sweep checks. These
// tests drive the real ConsumerStatefulWidget, the real automationProvider /
// AutomationNotifier and the real automations_list widgets against a small
// stub SdkApiClient, covering mount load, filter buckets, search, empty and
// error states, and the row action menu (run now / pause / resume / delete).
//
// Retargeted for the shared-surface-kit rebuild (mockup 02-automations):
//   * ChoiceChip `automation-filter-<bucket>` -> shared strip `surface-chip-<id>`
//   * `automation-search` -> `surface-filter-search`
//   * `next run: <timestamp>` -> the row's next column (`in 4m` / `paused`)
//   * `nothing matches this filter` -> `no automations match this filter`
//     (now with the `show all` escape the mockup calls for)
//   * row menu items `automation-<id>-run|pause|resume|delete` ->
//     `surface-menu-run|pause|resume|delete` (the shared kebab's keys)
// plus three new pins: the inline toggle (+ pill count), row select retargeting
// the detail pane, and `show all` clearing chip AND search.
import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';

import '../../support/material_finders.dart';

import 'package:meept_ui/features/automations/automations_tab.dart';
import 'package:meept_ui/providers/providers.dart';
import 'package:meept_ui/services/sdk_client.dart';

import '../../mocks/mock_websocket_service.dart';
import '../../support/hermetic_sdk_client.dart';

Map<String, dynamic> _dailyJob() => {
  'id': 'j-daily',
  'name': 'daily standup',
  'type': 'agent',
  'schedule': '0 9 * * *',
  'enabled': true,
  'next_run': '2026-12-29T09:00:00-07:00',
  'last_run': '2026-12-28T09:00:00-07:00',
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

class _AutomationsSdkClient extends HermeticSdkClient {
  _AutomationsSdkClient({List<Map<String, dynamic>>? jobs})
    : jobs = jobs ?? [_dailyJob(), _pausedJob(), _endedJob()],
      super(host: '127.0.0.1', port: 8081);

  List<Map<String, dynamic>> jobs;
  final List<String> listCalls = <String>[];
  final List<String> ran = <String>[];
  final List<String> paused = <String>[];
  final List<String> resumed = <String>[];
  final List<String> deleted = <String>[];
  final List<String> created = <String>[];

  bool failList = false;
  String? runRefusal;

  void _setEnabled(String id, bool enabled) {
    jobs = jobs
        .map(
          (j) =>
              j['id'] == id ? <String, dynamic>{...j, 'enabled': enabled} : j,
        )
        .toList(growable: false);
  }

  @override
  Future<List<Map<String, dynamic>>> listSchedulerJobs() async {
    listCalls.add('listSchedulerJobs');
    if (failList) {
      throw SdkApiException(message: 'daemon unreachable', statusCode: 0);
    }
    return jobs;
  }

  @override
  Future<Map<String, dynamic>> addSchedulerJob({
    required String name,
    required String schedule,
    required String prompt,
    String type = 'agent',
    bool enabled = true,
  }) async {
    created.add('$name|$schedule|$prompt');
    jobs = [
      ...jobs,
      {
        'id': 'j-new',
        'name': name,
        'type': type,
        'schedule': schedule,
        'enabled': enabled,
        'is_running': false,
        'run_count': 0,
        'config': {
          'id': 'j-new',
          'agent_config': {'prompt': prompt},
        },
      },
    ];
    return {'id': 'j-new', 'name': name, 'schedule': schedule};
  }

  @override
  Future<Map<String, dynamic>> runSchedulerJob(String id) async {
    ran.add(id);
    if (runRefusal != null) {
      return <String, dynamic>{
        'success': false,
        'job_id': id,
        'error': runRefusal,
      };
    }
    return <String, dynamic>{'success': true, 'job_id': id};
  }

  @override
  Future<void> pauseSchedulerJob(String id) async {
    paused.add(id);
    _setEnabled(id, false);
  }

  @override
  Future<void> resumeSchedulerJob(String id) async {
    resumed.add(id);
    _setEnabled(id, true);
  }

  @override
  Future<void> deleteSchedulerJob(String id) async {
    deleted.add(id);
    jobs = jobs.where((j) => j['id'] != id).toList(growable: false);
  }

  @override
  Future<List<Map<String, dynamic>>> getSchedulerJobHistory(
    String id, {
    int limit = 50,
    String? before,
  }) async => const [];
}

Future<void> _pumpFetches(WidgetTester tester, {int rounds = 6}) async {
  for (var i = 0; i < rounds; i++) {
    await tester.pump(const Duration(milliseconds: 30));
  }
}

Future<void> _pumpTab(WidgetTester tester, _AutomationsSdkClient client) async {
  tester.view.physicalSize = const Size(1500, 1200);
  tester.view.devicePixelRatio = 1.0;
  addTearDown(tester.view.reset);

  await tester.pumpWidget(
    ProviderScope(
      overrides: [
        sdkClientProvider.overrideWith((_) => client),
        websocketProvider.overrideWith((_) => MockWebSocketService()),
      ],
      child: const MaterialApp(home: Scaffold(body: AutomationsTab())),
    ),
  );
  await _pumpFetches(tester);
}

/// A filter chip on the shared strip.
Finder _chip(String bucket) => find.byKey(ValueKey('surface-chip-$bucket'));

/// The shared strip's search field.
final Finder _search = find.byKey(const ValueKey('surface-filter-search'));

/// The value rendered inside one topbar pill (`surface-pill-value-<slug>`), or
/// null when the pill is absent — numbers are scoped to their pill because the
/// surface paints several counts at once.
String? _pillValue(WidgetTester tester, String slug) {
  final finder = find.byKey(ValueKey('surface-pill-value-$slug'));
  if (finder.evaluate().isEmpty) return null;
  return tester.widget<Text>(finder).data;
}

/// Opens a row's shared kebab (the `⋯` inside its `automation-<id>-actions`).
Future<void> _openMenu(WidgetTester tester, String id) async {
  await tester.tap(
    find.descendant(
      of: find.byKey(ValueKey('automation-$id-actions')),
      matching: find.text('⋯'),
    ),
  );
  await tester.pumpAndSettle();
}

void main() {
  testWidgets(
    'mount refresh loads jobs and the default all filter shows every rule; '
    'every chip switches the bucket',
    (tester) async {
      final client = _AutomationsSdkClient();
      await _pumpTab(tester, client);

      expect(client.listCalls, isNotEmpty, reason: 'tab refreshes on mount');
      expect(find.text('automations'), findsOneWidget);
      expect(find.text('daily standup'), findsOneWidget);
      expect(find.text('weekly digest'), findsOneWidget);
      expect(find.text('one shot reminder'), findsOneWidget);

      await tester.tap(_chip('paused'));
      await tester.pump();
      expect(find.text('weekly digest'), findsOneWidget);
      expect(find.text('daily standup'), findsNothing);

      await tester.tap(_chip('ended'));
      await tester.pump();
      expect(find.text('one shot reminder'), findsOneWidget);
      expect(find.text('weekly digest'), findsNothing);

      await tester.tap(_chip('enabled'));
      await tester.pump();
      expect(find.text('daily standup'), findsOneWidget);
      expect(find.text('weekly digest'), findsNothing);
      expect(find.text('one shot reminder'), findsNothing);

      await tester.tap(_chip('all'));
      await tester.pump();
      expect(find.text('daily standup'), findsOneWidget);
      expect(find.text('weekly digest'), findsOneWidget);
      expect(find.text('one shot reminder'), findsOneWidget);
    },
  );

  testWidgets(
    'search narrows the visible rows across name, target and schedule, and an '
    'unmatched query shows the empty-filter message with the show all escape',
    (tester) async {
      final client = _AutomationsSdkClient();
      await _pumpTab(tester, client);

      await tester.enterText(_search, 'nomatch');
      await tester.pump();
      expect(find.text('no automations match this filter'), findsOneWidget);

      // Name match.
      await tester.enterText(_search, 'standup');
      await tester.pump();
      expect(find.text('daily standup'), findsOneWidget);
      expect(find.text('weekly digest'), findsNothing);

      // Target match ('session sess-7' is j-daily's target line).
      await tester.enterText(_search, 'sess-7');
      await tester.pump();
      expect(find.text('daily standup'), findsOneWidget);
      expect(find.text('one shot reminder'), findsNothing);

      // Schedule match ('mon 08:00' is j-paused's humanised schedule).
      await tester.enterText(_search, 'mon 08:00');
      await tester.pump();
      expect(find.text('weekly digest'), findsOneWidget);
      expect(find.text('daily standup'), findsNothing);

      // Clearing restores the whole bucket.
      await tester.enterText(_search, '');
      await tester.pump();
      expect(find.text('weekly digest'), findsOneWidget);
      expect(find.text('one shot reminder'), findsOneWidget);

      // The escape is present on a filtered-empty list.
      await tester.enterText(_search, 'nomatch');
      await tester.pump();
      expect(
        find.byKey(const ValueKey('surface-empty-escape')),
        findsOneWidget,
      );
    },
  );

  testWidgets('no jobs at all shows the creation hint', (tester) async {
    final client = _AutomationsSdkClient(jobs: const []);
    await _pumpTab(tester, client);

    expect(
      find.text('no automations yet - use + new automation'),
      findsOneWidget,
    );
  });

  testWidgets(
    'daemon-down renders the explicit error; refresh recovers once the '
    'daemon answers',
    (tester) async {
      final client = _AutomationsSdkClient()..failList = true;
      await _pumpTab(tester, client);

      expect(find.textContaining('error:'), findsOneWidget);
      expect(find.textContaining('daemon unreachable'), findsOneWidget);
      // C-03: the error line is the kit's bounded surfaceErrorLine, never
      // the SdkApiException repr / HTTP suffix.
      expect(find.textContaining('SdkApiException'), findsNothing);
      expect(find.textContaining('HTTP '), findsNothing);

      client.failList = false;
      await tester.tap(findByTooltip('refresh'));
      await _pumpFetches(tester);

      expect(find.textContaining('error:'), findsNothing);
      expect(find.text('daily standup'), findsOneWidget);
    },
  );

  testWidgets(
    'row actions: run now calls the scheduler run API and reloads the list',
    (tester) async {
      final client = _AutomationsSdkClient();
      await _pumpTab(tester, client);
      final listsBefore = client.listCalls.length;

      await _openMenu(tester, 'j-daily');
      await tester.tap(find.byKey(const ValueKey('surface-menu-run')));
      await _pumpFetches(tester);

      expect(client.ran, ['j-daily']);
      expect(
        client.listCalls.length,
        greaterThan(listsBefore),
        reason: 'run-now reloads the list after the RPC',
      );
      expect(find.text('daily standup'), findsOneWidget);
    },
  );

  testWidgets(
    'run-now refusal pins the server error text on the row view instead of '
    'silently no-op-ing',
    (tester) async {
      final client = _AutomationsSdkClient()
        ..runRefusal = 'delivery floor: paid model budget exhausted';
      await _pumpTab(tester, client);

      await _openMenu(tester, 'j-daily');
      await tester.tap(find.byKey(const ValueKey('surface-menu-run')));
      await _pumpFetches(tester);

      expect(client.ran, ['j-daily']);
      expect(
        find.textContaining('delivery floor: paid model budget exhausted'),
        findsOneWidget,
      );
    },
  );

  testWidgets(
    'the inline toggle pauses the rule, moves it out of the enabled bucket and '
    'updates the pill counts',
    (tester) async {
      final client = _AutomationsSdkClient();
      await _pumpTab(tester, client);

      // enabled = j-daily only; paused = j-paused; the ended one-shot is in
      // neither count.
      expect(_pillValue(tester, 'enabled'), '1');
      expect(_pillValue(tester, 'paused'), '1');

      await tester.tap(find.byKey(const ValueKey('automation-j-daily-toggle')));
      await _pumpFetches(tester);

      expect(client.paused, ['j-daily']);
      expect(_pillValue(tester, 'enabled'), '0');
      expect(_pillValue(tester, 'paused'), '2');
      // Under `all` the row stays visible, but it now says `paused` in its
      // state column; the enabled chip no longer shows it.
      expect(
        tester
            .widget<Text>(find.byKey(const ValueKey('automation-j-daily-next')))
            .data,
        'paused',
      );
      await tester.tap(_chip('enabled'));
      await tester.pump();
      expect(find.text('daily standup'), findsNothing);
      await tester.tap(_chip('paused'));
      await tester.pump();
      expect(find.text('daily standup'), findsOneWidget);

      // Flipping it back resumes it.
      await tester.tap(find.byKey(const ValueKey('automation-j-daily-toggle')));
      await _pumpFetches(tester);
      expect(client.resumed, ['j-daily']);
      expect(_pillValue(tester, 'enabled'), '1');
    },
  );

  testWidgets('row select retargets the detail pane', (tester) async {
    final client = _AutomationsSdkClient();
    await _pumpTab(tester, client);

    // Nothing selected yet.
    expect(find.text('select an automation'), findsOneWidget);

    await tester.tap(find.byKey(const ValueKey('automation-j-daily')));
    await _pumpFetches(tester);

    expect(
      find.byKey(const ValueKey('automation-detail-j-daily')),
      findsOneWidget,
    );
    expect(
      tester
          .widget<Text>(find.byKey(const ValueKey('automation-detail-title')))
          .data,
      'daily standup',
    );
    // Rule block, from the wire only: trigger + target + permissions present,
    // `on failure` has no wire field so it reads `-`.
    expect(
      tester
          .widget<SelectableText>(
            find.byKey(const ValueKey('automation-detail-rule-trigger')),
          )
          .data,
      'daily at 09:00',
    );
    expect(
      tester
          .widget<SelectableText>(
            find.byKey(const ValueKey('automation-detail-rule-target')),
          )
          .data,
      'session sess-7',
    );
    expect(
      tester
          .widget<SelectableText>(
            find.byKey(const ValueKey('automation-detail-rule-permissions')),
          )
          .data,
      'read-only',
    );
    expect(
      tester
          .widget<SelectableText>(
            find.byKey(const ValueKey('automation-detail-rule-on failure')),
          )
          .data,
      '-',
    );

    // A second row retargets it.
    await tester.tap(find.byKey(const ValueKey('automation-j-paused')));
    await _pumpFetches(tester);
    expect(
      find.byKey(const ValueKey('automation-detail-j-daily')),
      findsNothing,
    );
    expect(
      tester
          .widget<Text>(find.byKey(const ValueKey('automation-detail-title')))
          .data,
      'weekly digest',
    );
  });

  testWidgets('the detail header never repeats the state word as "next paused" '
      '(C-14)', (tester) async {
    final client = _AutomationsSdkClient();
    await _pumpTab(tester, client);

    await tester.tap(find.byKey(const ValueKey('automation-j-paused')));
    await _pumpFetches(tester);

    expect(find.textContaining('next paused'), findsNothing);
    final header = find.byKey(const ValueKey('automation-detail-header'));
    expect(
      find.descendant(of: header, matching: find.text('paused')),
      findsOneWidget,
      reason: 'the state word appears once, in the badge',
    );
    expect(
      find.descendant(of: header, matching: find.text('mon 08:00')),
      findsOneWidget,
      reason: 'the muted header line carries the schedule only',
    );
  });

  testWidgets('show all clears both the chip filter and the search text', (
    tester,
  ) async {
    final client = _AutomationsSdkClient();
    await _pumpTab(tester, client);

    await tester.tap(_chip('paused'));
    await tester.pump();
    await tester.enterText(_search, 'nomatch');
    await tester.pump();
    expect(find.text('no automations match this filter'), findsOneWidget);

    await tester.tap(find.byKey(const ValueKey('surface-empty-escape')));
    await _pumpFetches(tester);

    // Both the chip and the field are back to their all/empty defaults...
    expect(find.text('no automations match this filter'), findsNothing);
    expect(
      tester.widget<TextField>(_search).controller?.text ?? '',
      isEmpty,
      reason: 'show all clears the search field, not just the chip',
    );
    // ...and every rule is visible again.
    expect(find.text('daily standup'), findsOneWidget);
    expect(find.text('weekly digest'), findsOneWidget);
    expect(find.text('one shot reminder'), findsOneWidget);
  });

  testWidgets(
    'pause moves the row out of the enabled bucket; resume brings it back',
    (tester) async {
      final client = _AutomationsSdkClient();
      await _pumpTab(tester, client);

      await _openMenu(tester, 'j-daily');
      await tester.tap(find.byKey(const ValueKey('surface-menu-pause')));
      await _pumpFetches(tester);

      expect(client.paused, ['j-daily']);
      await tester.tap(_chip('enabled'));
      await tester.pump();
      // Enabled bucket is now empty (weekly is paused, ended is ended).
      expect(find.text('no automations match this filter'), findsOneWidget);

      await tester.tap(_chip('paused'));
      await tester.pump();
      expect(find.text('daily standup'), findsOneWidget);

      // Resume from the paused bucket flips it back to enabled.
      await _openMenu(tester, 'j-daily');
      await tester.tap(find.byKey(const ValueKey('surface-menu-resume')));
      await _pumpFetches(tester);

      expect(client.resumed, ['j-daily']);
      expect(find.text('daily standup'), findsNothing);
      await tester.tap(_chip('enabled'));
      await tester.pump();
      expect(find.text('daily standup'), findsOneWidget);
    },
  );

  testWidgets(
    'delete asks for confirmation: cancel keeps the job, confirm deletes it',
    (tester) async {
      final client = _AutomationsSdkClient();
      await _pumpTab(tester, client);

      await _openMenu(tester, 'j-daily');
      await tester.tap(find.byKey(const ValueKey('surface-menu-delete')));
      await tester.pumpAndSettle();
      expect(find.text('delete automation'), findsOneWidget);
      expect(
        find.textContaining('delete daily standup? this cannot be undone.'),
        findsOneWidget,
      );

      await tester.tap(find.byKey(const ValueKey('automation-delete-cancel')));
      await tester.pumpAndSettle();
      expect(find.text('delete automation'), findsNothing);
      expect(client.deleted, isEmpty);
      expect(find.text('daily standup'), findsOneWidget);

      await _openMenu(tester, 'j-daily');
      await tester.tap(find.byKey(const ValueKey('surface-menu-delete')));
      await tester.pumpAndSettle();
      await tester.tap(find.byKey(const ValueKey('automation-delete-confirm')));
      await _pumpFetches(tester);

      expect(client.deleted, ['j-daily']);
      expect(find.text('daily standup'), findsNothing);
    },
  );

  testWidgets('+ new automation posts the daemon create path', (tester) async {
    final client = _AutomationsSdkClient(jobs: const []);
    await _pumpTab(tester, client);

    await tester.tap(find.byKey(const ValueKey('surface-topbar-action')));
    await tester.pumpAndSettle();
    expect(find.byKey(const ValueKey('automation-new-dialog')), findsOneWidget);

    await tester.enterText(
      find.byKey(const ValueKey('automation-new-name')),
      'nightly sweep',
    );
    await tester.enterText(
      find.byKey(const ValueKey('automation-new-schedule')),
      '@every 1h',
    );
    await tester.enterText(
      find.byKey(const ValueKey('automation-new-prompt')),
      'run the sweep',
    );
    await tester.tap(find.byKey(const ValueKey('automation-new-submit')));
    await tester.pumpAndSettle();
    await _pumpFetches(tester);

    expect(client.created, ['nightly sweep|@every 1h|run the sweep']);
    expect(find.text('nightly sweep'), findsOneWidget);
  });
}
