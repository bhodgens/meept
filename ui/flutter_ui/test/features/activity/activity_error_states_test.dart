import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:meept_ui/features/activity/activity_drift_panel.dart';
import 'package:meept_ui/features/activity/activity_findings_panel.dart';
import 'package:meept_ui/features/activity/activity_list.dart';
import 'package:meept_ui/features/activity/activity_recent_panel.dart';
import 'package:meept_ui/services/sdk_client.dart';
import 'package:meept_ui/providers/providers.dart';
import '../../support/hermetic_sdk_client.dart';

/// ERR-01/02/03 + POL-04 + WDG-02 regression pins.
///
/// Failing client: throws on every activity fetch, stub-subclassed per the
/// repo convention (MockSdkApiClient shape from the existing panel tests).
class _FailingSdkClient extends HermeticSdkClient {
  _FailingSdkClient() : super(host: 'localhost', port: 8080);

  @override
  Future<Map<String, dynamic>> getActivityOverview() async =>
      throw SdkApiException(message: 'daemon down', statusCode: 503);

  @override
  Future<Map<String, dynamic>> getActivityFindings({
    String? employeeId,
    String? since,
    String? severity,
    bool? resolved,
    int? limit,
    int? offset,
  }) async => throw SdkApiException(message: 'daemon down', statusCode: 503);

  @override
  Future<Map<String, dynamic>> getActivityRecent({int? limit}) async =>
      throw SdkApiException(message: 'daemon down', statusCode: 503);

  @override
  Future<Map<String, dynamic>> getActivity({
    String? since,
    String? until,
    String? sort,
    String? taskId,
    String? planId,
    String? agentId,
    List<String>? kinds,
    int? limit,
    int? offset,
  }) async => throw SdkApiException(message: 'daemon down', statusCode: 503);
}

/// Recovering client for the WDG-02 stale-banner pin: first load fails,
/// the retry succeeds.
class _RecoveringSdkClient extends HermeticSdkClient {
  _RecoveringSdkClient() : super(host: 'localhost', port: 8080);

  bool failedOnce = false;

  @override
  Future<Map<String, dynamic>> getActivity({
    String? since,
    String? until,
    String? sort,
    String? taskId,
    String? planId,
    String? agentId,
    List<String>? kinds,
    int? limit,
    int? offset,
  }) async {
    if (!failedOnce) {
      failedOnce = true;
      throw SdkApiException(message: 'first load failed', statusCode: 503);
    }
    return {
      'records': [
        {
          'kind': 'task_step',
          'at': DateTime.parse('2026-12-25T10:00:00Z').toIso8601String(),
          'agent_id': 'agent-1',
          'summary': 'recovered',
        },
      ],
      'dropped': 0,
      'total': 1,
    };
  }
}

Widget _host(Widget child) => MaterialApp(
  home: ProviderScope(
    overrides: [sdkClientProvider.overrideWith((ref) => _FailingSdkClient())],
    child: Scaffold(body: child),
  ),
);

void main() {
  group('activity panel error states (ERR-01/02/03)', () {
    testWidgets('drift panel renders the error instead of "no agent data"', (
      tester,
    ) async {
      await tester.pumpWidget(_host(const ActivityDriftPanel()));
      await tester.pumpAndSettle();

      expect(
        find.text('error: SdkApiException: daemon down (HTTP 503)'),
        findsOneWidget,
      );
      expect(find.text('no agent data'), findsNothing);
    });

    testWidgets('findings panel renders the error instead of "no findings"', (
      tester,
    ) async {
      await tester.pumpWidget(_host(const ActivityFindingsPanel()));
      await tester.pumpAndSettle();

      expect(
        find.text('error: SdkApiException: daemon down (HTTP 503)'),
        findsOneWidget,
      );
      expect(find.text('no findings'), findsNothing);
    });

    testWidgets('recent panel renders the poll error instead of a quiet feed', (
      tester,
    ) async {
      await tester.pumpWidget(_host(const ActivityRecentPanel()));
      // Two poll ticks to prove the error survives repeated failures.
      await tester.pump(const Duration(seconds: 3));
      await tester.pumpAndSettle();

      expect(find.textContaining('activity unavailable'), findsOneWidget);
      expect(find.textContaining('daemon down'), findsOneWidget);
      expect(find.text('no recent events'), findsNothing);
    });
  });

  group('activity recent panel lifecycle (POL-04)', () {
    testWidgets('unmount during an in-flight poll does not setState after '
        'dispose', (tester) async {
      final client = _SlowRecentClient();
      await tester.pumpWidget(
        MaterialApp(
          home: ProviderScope(
            overrides: [sdkClientProvider.overrideWith((ref) => client)],
            child: const Scaffold(body: ActivityRecentPanel()),
          ),
        ),
      );
      // Let the first poll start, then unmount before the reply lands.
      await tester.pump(const Duration(milliseconds: 50));
      await tester.pumpWidget(const SizedBox());
      // Reply lands now: without the mounted check this is a
      // setState-after-dispose exception.
      await tester.pump(const Duration(milliseconds: 200));
      await tester.pumpAndSettle();

      expect(tester.takeException(), isNull);
    });
  });

  group('ActivityState.copyWith error contract (WDG-02)', () {
    test('explicit null clears a stale error; omitted preserves it', () {
      const failed = ActivityState(error: 'boom');

      // Omitted -> preserved (unchanged legacy behavior).
      expect(failed.copyWith(isLoading: true).error, 'boom');
      // Explicit null -> cleared (was impossible before the sentinel).
      expect(failed.copyWith(isLoading: true, error: null).error, isNull);
      // Value -> set.
      expect(failed.copyWith(error: 'other').error, 'other');
    });

    testWidgets('a successful reload clears the stale error banner', (
      tester,
    ) async {
      final client = _RecoveringSdkClient();
      await tester.pumpWidget(
        MaterialApp(
          home: ProviderScope(
            overrides: [sdkClientProvider.overrideWith((ref) => client)],
            child: const Scaffold(body: ActivityList()),
          ),
        ),
      );
      await tester.pumpAndSettle();
      // First (failing) load shows the error branch.
      expect(find.textContaining('error:'), findsOneWidget);

      // Retry via the on-screen button; the second load succeeds.
      await tester.tap(find.text('retry'));
      await tester.pumpAndSettle();

      expect(find.textContaining('error:'), findsNothing);
      expect(find.textContaining('recovered'), findsOneWidget);
    });
  });
}

/// POL-04 seam: a recent fetch that lands AFTER the panel unmounted.
class _SlowRecentClient extends HermeticSdkClient {
  _SlowRecentClient() : super(host: 'localhost', port: 8080);

  final _completer = Completer<Map<String, dynamic>>();

  @override
  Future<Map<String, dynamic>> getActivityRecent({int? limit}) {
    Future<void>.delayed(const Duration(milliseconds: 100), () {
      _completer.complete({
        'records': [
          {
            'kind': 'task_step',
            'at': DateTime.parse('2026-12-25T10:00:00Z').toIso8601String(),
            'agent_id': 'agent-1',
            'summary': 'late reply',
          },
        ],
        'dropped': 0,
        'total': 1,
      });
    });
    return _completer.future;
  }
}
