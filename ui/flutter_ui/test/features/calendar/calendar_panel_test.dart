// Dedicated widget tests for CalendarPanel (#534 / TH-6).
//
// CalendarPanel previously had only a create-dialog smoke test plus the QA
// surface sweep. These tests drive the real ConsumerStatefulWidget against a
// small stub SdkApiClient and cover the event list rendering (timed + all-day),
// the empty state, the daemon-down error banner and its stale-error retry
// recovery, and the create-event flow including validation and write failure.
import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:meept_ui/features/calendar/calendar_panel.dart';
import 'package:meept_ui/providers/providers.dart';
import 'package:meept_ui/services/sdk_client.dart';
import 'package:meept_ui/widgets/error_banner.dart';

import '../../mocks/mock_websocket_service.dart';
import '../../support/hermetic_sdk_client.dart';

Map<String, dynamic> _timedEvent() => {
  'id': 'ev-1',
  'summary': 'qa review',
  'description': 'walk the uac checklist',
  'location': 'room 4',
  'start': {'dateTime': '2026-12-28T09:00:00'},
  'end': {'dateTime': '2026-12-28T10:00:00'},
};

Map<String, dynamic> _allDayEvent() => {
  'id': 'ev-2',
  'summary': 'release freeze',
  'start': {'date': '2026-12-29'},
  'end': {'date': '2026-12-30'},
};

class _CalendarSdkClient extends HermeticSdkClient {
  _CalendarSdkClient({List<Map<String, dynamic>>? events})
    : events = events ?? [_timedEvent(), _allDayEvent()],
      super(host: '127.0.0.1', port: 8081);

  List<Map<String, dynamic>> events;
  final List<Map<String, dynamic>> created = <Map<String, dynamic>>[];
  int todayCalls = 0;
  bool failToday = false;
  bool failCreate = false;

  @override
  Future<Map<String, dynamic>> getCalendarTodayRaw() async {
    todayCalls++;
    if (failToday) {
      throw SdkApiException(message: 'connection refused', statusCode: 0);
    }
    return <String, dynamic>{'events': events};
  }

  @override
  Future<void> createCalendarEvent({
    required String summary,
    required DateTime start,
    required DateTime end,
    String? description,
  }) async {
    if (failCreate) {
      throw SdkApiException(message: 'calendar write failed', statusCode: 500);
    }
    created.add(<String, dynamic>{
      'summary': summary,
      'start': start,
      'end': end,
      'description': description,
    });
  }
}

Future<void> _pumpFetches(WidgetTester tester, {int rounds = 5}) async {
  for (var i = 0; i < rounds; i++) {
    await tester.pump(const Duration(milliseconds: 30));
  }
}

Future<void> _drainSnackbars(WidgetTester tester) async {
  await tester.pump(const Duration(seconds: 5));
  await tester.pump(const Duration(milliseconds: 400));
}

Future<void> _pumpPanel(WidgetTester tester, _CalendarSdkClient client) async {
  tester.view.physicalSize = const Size(1500, 950);
  tester.view.devicePixelRatio = 1.0;
  addTearDown(tester.view.reset);

  await tester.pumpWidget(
    ProviderScope(
      overrides: [
        sdkClientProvider.overrideWith((_) => client),
        websocketProvider.overrideWith((_) => MockWebSocketService()),
      ],
      child: const MaterialApp(home: Scaffold(body: CalendarPanel())),
    ),
  );
  await _pumpFetches(tester);
}

void main() {
  testWidgets('renders timed and all-day events from the today endpoint', (
    tester,
  ) async {
    final client = _CalendarSdkClient();
    await _pumpPanel(tester, client);

    expect(client.todayCalls, 1);
    expect(find.text('calendar'), findsOneWidget);
    expect(find.text('qa review'), findsOneWidget);
    expect(find.text('09:00 - 10:00'), findsOneWidget);
    expect(find.text('walk the uac checklist'), findsOneWidget);
    // A location marks the timed row with the pin icon.
    expect(find.byIcon(Icons.location_on), findsOneWidget);
    // Midnight-to-midnight events render as 'all day', not a clock range.
    expect(find.text('release freeze'), findsOneWidget);
    expect(find.text('all day'), findsOneWidget);
    expect(find.byType(ErrorBanner), findsNothing);
  });

  testWidgets('empty day renders the empty state; refresh refetches', (
    tester,
  ) async {
    final client = _CalendarSdkClient(events: const []);
    await _pumpPanel(tester, client);

    expect(find.text('no events today'), findsOneWidget);

    client.events = [_timedEvent()];
    await tester.tap(find.byTooltip('refresh'));
    await _pumpFetches(tester);

    expect(client.todayCalls, 2);
    expect(find.text('no events today'), findsNothing);
    expect(find.text('qa review'), findsOneWidget);
  });

  testWidgets(
    'daemon-down renders the error banner; a successful retry clears the '
    'stale error',
    (tester) async {
      final client = _CalendarSdkClient()..failToday = true;
      await _pumpPanel(tester, client);

      expect(find.byType(ErrorBanner), findsOneWidget);
      expect(find.textContaining('connection refused'), findsOneWidget);

      client.failToday = false;
      await tester.tap(find.byTooltip('refresh'));
      await _pumpFetches(tester);

      expect(find.textContaining('connection refused'), findsNothing);
      expect(find.byType(ErrorBanner), findsNothing);
      expect(find.text('qa review'), findsOneWidget);
    },
  );

  testWidgets(
    'create event flow: dialog validates, writes through the SDK, pops and '
    'shows the confirmation snackbar',
    (tester) async {
      final client = _CalendarSdkClient(events: const []);
      await _pumpPanel(tester, client);

      await tester.tap(find.byTooltip('create event'));
      await tester.pumpAndSettle();
      expect(find.text('create event'), findsOneWidget);

      // Blank summary: validation feedback, dialog stays, no API call.
      await tester.tap(find.widgetWithText(ElevatedButton, 'create'));
      await tester.pumpAndSettle();
      expect(find.text('enter a summary'), findsOneWidget);
      expect(client.created, isEmpty);
      expect(find.byType(AlertDialog), findsOneWidget);

      // Typing clears the validation error.
      await tester.enterText(find.byType(TextField).first, 'qa follow-up');
      await tester.pump();
      expect(find.text('enter a summary'), findsNothing);
      await tester.enterText(find.byType(TextField).last, 'bring the uac list');

      await tester.tap(find.widgetWithText(ElevatedButton, 'create'));
      await _pumpFetches(tester, rounds: 6);
      await tester.pumpAndSettle();

      expect(client.created, hasLength(1));
      final written = client.created.single;
      expect(written['summary'], 'qa follow-up');
      expect(written['description'], 'bring the uac list');
      expect(
        (written['end'] as DateTime).isAfter(written['start'] as DateTime),
        isTrue,
        reason: 'the dialog clamps end after start',
      );
      // Dialog closed, list reloaded, confirmation shown.
      expect(find.byType(AlertDialog), findsNothing);
      expect(client.todayCalls, 2);
      expect(find.text('event created'), findsOneWidget);
      await _drainSnackbars(tester);
    },
  );

  testWidgets('create event failure keeps the dialog open and reports it', (
    tester,
  ) async {
    final client = _CalendarSdkClient(events: const [])..failCreate = true;
    await _pumpPanel(tester, client);

    await tester.tap(find.byTooltip('create event'));
    await tester.pumpAndSettle();
    await tester.enterText(find.byType(TextField).first, 'qa follow-up');
    await tester.tap(find.widgetWithText(ElevatedButton, 'create'));
    await _pumpFetches(tester, rounds: 5);

    expect(client.created, isEmpty);
    expect(find.byType(AlertDialog), findsOneWidget);
    expect(
      find.textContaining('failed to create event'),
      findsOneWidget,
      reason: 'a write failure must surface to the operator',
    );
    await _drainSnackbars(tester);
  });
}
