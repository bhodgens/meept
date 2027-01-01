// D-8 pin: once the activity feed has ANY rows, a later failing poll must not
// look like a healthy feed. The panel keeps its last-good rows (replacing them
// with an empty list would throw away information) and renders an explicit
// stale marker naming the failure, so "old data" is never presented as current.
//
// The pre-fix behaviour: `_error != null && _records.isEmpty` was the only
// error branch, and `_records` is only replaced on success — so after the first
// good poll that conjunct was false forever and `_error` was never shown again.

import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:meept_ui/features/activity/activity_recent_panel.dart';
import 'package:meept_ui/providers/providers.dart';

import '../../support/hermetic_sdk_client.dart';

/// Succeeds on the first call, throws on every later one.
class _FlakyActivityClient extends HermeticSdkClient {
  _FlakyActivityClient() : super(host: 'localhost', port: 8080);

  int calls = 0;

  @override
  Future<Map<String, dynamic>> getActivityRecent({int? limit = 20}) async {
    calls++;
    if (calls > 1) {
      throw Exception('daemon went away');
    }
    return {
      'records': [
        {
          'kind': 'turn',
          'at': '2026-12-20T00:00:00Z',
          'summary': 'first live event',
        },
      ],
      'dropped': 0,
      'total': 1,
    };
  }
}

Future<void> _pumpPanel(
  WidgetTester tester,
  _FlakyActivityClient client,
) async {
  await tester.pumpWidget(
    ProviderScope(
      overrides: [sdkClientProvider.overrideWithValue(client)],
      child: const MaterialApp(
        home: Scaffold(
          body: SizedBox(width: 400, child: ActivityRecentPanel()),
        ),
      ),
    ),
  );
  await tester.pump();
  // The initial fetch resolves a microtask later; flush its setState.
  await tester.pump(const Duration(milliseconds: 10));
}

void main() {
  testWidgets('a failed poll after live rows renders a stale marker', (
    tester,
  ) async {
    final client = _FlakyActivityClient();
    await _pumpPanel(tester, client);

    // First poll landed: the row is rendered and no stale/error text exists.
    expect(find.textContaining('first live event'), findsOneWidget);
    expect(find.textContaining('stale'), findsNothing);
    expect(find.textContaining('activity unavailable'), findsNothing);

    // Let the 2s (+/-15% jitter) ticker fire once; that poll throws.
    await tester.pump(const Duration(seconds: 4));
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 10));

    expect(client.calls, greaterThan(1));
    // The rows stay (last-good data) and the failure is now visible.
    expect(find.textContaining('first live event'), findsOneWidget);
    expect(
      find.textContaining('stale'),
      findsOneWidget,
      reason: 'a failed poll over existing rows must render a stale marker',
    );
    expect(find.textContaining('daemon went away'), findsOneWidget);

    // Unmount so the jittered ticker is disposed with the widget.
    await tester.pumpWidget(const SizedBox.shrink());
  });

  testWidgets('a failed FIRST poll still renders the unavailable branch', (
    tester,
  ) async {
    final client = _FlakyActivityClient();
    // Drain the first (successful) fetch before pumping the widget so the
    // panel's very first request is the failing one.
    await client.getActivityRecent();
    await _pumpPanel(tester, client);
    await tester.pump();

    expect(find.textContaining('activity unavailable'), findsOneWidget);
    expect(find.textContaining('stale'), findsNothing);

    await tester.pumpWidget(const SizedBox.shrink());
  });
}
