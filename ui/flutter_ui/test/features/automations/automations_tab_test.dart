// Dedicated widget tests for AutomationsTab (#534 / TH-6).
//
// AutomationsTab previously had e2e coverage plus three QA sweep checks. These
// tests drive the real ConsumerStatefulWidget, the real automationProvider /
// AutomationNotifier and the real automations_list widgets against a small
// stub SdkApiClient, covering mount load, filter buckets, search, empty and
// error states, and the row action menu (run now / pause / resume / delete).
import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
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
  'config': {
    'id': 'j-daily',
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

Finder _chip(String bucket) =>
    find.byKey(ValueKey('automation-filter-$bucket'));

void main() {
  testWidgets(
    'mount refresh loads jobs and the default enabled filter hides paused '
    'and ended rows; every filter chip switches the bucket',
    (tester) async {
      final client = _AutomationsSdkClient();
      await _pumpTab(tester, client);

      expect(client.listCalls, isNotEmpty, reason: 'tab refreshes on mount');
      expect(find.text('automations'), findsOneWidget);
      expect(find.text('daily standup'), findsOneWidget);
      expect(find.text('weekly digest'), findsNothing);
      expect(find.text('one shot reminder'), findsNothing);
      expect(find.textContaining('next run:'), findsOneWidget);

      await tester.tap(_chip('paused'));
      await tester.pump();
      expect(find.text('weekly digest'), findsOneWidget);
      expect(find.text('daily standup'), findsNothing);

      await tester.tap(_chip('ended'));
      await tester.pump();
      expect(find.text('one shot reminder'), findsOneWidget);
      expect(find.text('weekly digest'), findsNothing);

      await tester.tap(_chip('all'));
      await tester.pump();
      expect(find.text('daily standup'), findsOneWidget);
      expect(find.text('weekly digest'), findsOneWidget);
      expect(find.text('one shot reminder'), findsOneWidget);
    },
  );

  testWidgets(
    'search narrows the visible rows across name, prompt and tag, and an '
    'unmatched query shows the empty-filter message',
    (tester) async {
      final client = _AutomationsSdkClient();
      await _pumpTab(tester, client);
      await tester.tap(_chip('all'));
      await tester.pump();

      final search = find.byKey(const ValueKey('automation-search'));

      await tester.enterText(search, 'nomatch');
      await tester.pump();
      expect(find.text('nothing matches this filter'), findsOneWidget);

      // Tag match ('standup' is a tag on j-daily only).
      await tester.enterText(search, 'standup');
      await tester.pump();
      expect(find.text('daily standup'), findsOneWidget);
      expect(find.text('weekly digest'), findsNothing);

      // Prompt match ('post the standup summary' is j-daily's prompt).
      await tester.enterText(search, 'post the');
      await tester.pump();
      expect(find.text('daily standup'), findsOneWidget);
      expect(find.text('one shot reminder'), findsNothing);

      // Clearing restores the whole bucket.
      await tester.enterText(search, '');
      await tester.pump();
      expect(find.text('weekly digest'), findsOneWidget);
      expect(find.text('one shot reminder'), findsOneWidget);
    },
  );

  testWidgets('no jobs at all shows the creation hint', (tester) async {
    final client = _AutomationsSdkClient(jobs: const []);
    await _pumpTab(tester, client);

    expect(
      find.text('no automations yet - create one via the scheduler'),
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

      client.failList = false;
      await tester.tap(find.byTooltip('refresh'));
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

      await tester.tap(
        find.byKey(const ValueKey('automation-j-daily-actions')),
      );
      await tester.pumpAndSettle();
      await tester.tap(find.byKey(const ValueKey('automation-j-daily-run')));
      await _pumpFetches(tester);

      expect(client.ran, ['j-daily']);
      expect(
        client.listCalls.length,
        greaterThan(listsBefore),
        reason: 'run-now reloads the list after the RPC',
      );
      expect(find.textContaining('next run:'), findsOneWidget);
    },
  );

  testWidgets(
    'run-now refusal pins the server error text on the row view instead of '
    'silently no-op-ing',
    (tester) async {
      final client = _AutomationsSdkClient()
        ..runRefusal = 'delivery floor: paid model budget exhausted';
      await _pumpTab(tester, client);

      await tester.tap(
        find.byKey(const ValueKey('automation-j-daily-actions')),
      );
      await tester.pumpAndSettle();
      await tester.tap(find.byKey(const ValueKey('automation-j-daily-run')));
      await _pumpFetches(tester);

      expect(client.ran, ['j-daily']);
      expect(
        find.textContaining('delivery floor: paid model budget exhausted'),
        findsOneWidget,
      );
    },
  );

  testWidgets(
    'pause moves the row out of the enabled bucket; resume brings it back',
    (tester) async {
      final client = _AutomationsSdkClient();
      await _pumpTab(tester, client);

      await tester.tap(
        find.byKey(const ValueKey('automation-j-daily-actions')),
      );
      await tester.pumpAndSettle();
      await tester.tap(find.byKey(const ValueKey('automation-j-daily-pause')));
      await _pumpFetches(tester);

      expect(client.paused, ['j-daily']);
      // Enabled bucket is now empty (weekly is paused, ended is ended).
      expect(find.text('nothing matches this filter'), findsOneWidget);

      await tester.tap(_chip('paused'));
      await tester.pump();
      expect(find.text('daily standup'), findsOneWidget);

      // Resume from the paused bucket flips it back to enabled.
      await tester.tap(
        find.byKey(const ValueKey('automation-j-daily-actions')),
      );
      await tester.pumpAndSettle();
      await tester.tap(find.byKey(const ValueKey('automation-j-daily-resume')));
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

      await tester.tap(
        find.byKey(const ValueKey('automation-j-daily-actions')),
      );
      await tester.pumpAndSettle();
      await tester.tap(find.byKey(const ValueKey('automation-j-daily-delete')));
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

      await tester.tap(
        find.byKey(const ValueKey('automation-j-daily-actions')),
      );
      await tester.pumpAndSettle();
      await tester.tap(find.byKey(const ValueKey('automation-j-daily-delete')));
      await tester.pumpAndSettle();
      await tester.tap(find.byKey(const ValueKey('automation-delete-confirm')));
      await _pumpFetches(tester);

      expect(client.deleted, ['j-daily']);
      expect(find.text('daily standup'), findsNothing);
    },
  );
}
