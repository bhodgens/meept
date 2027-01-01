// Dedicated widget tests for CalendarPanel (#534 / TH-6).
//
// CalendarPanel previously had only a create-dialog smoke test plus the QA
// surface sweep. These tests drive the real ConsumerStatefulWidget against a
// small stub SdkApiClient and cover the event list rendering (timed + all-day),
// the empty state, the daemon-down error banner and its stale-error retry
// recovery, and the create-event flow including validation and write failure.
import 'dart:convert';
import 'dart:typed_data';

import 'package:dio/dio.dart';
import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';

import '../../support/material_finders.dart';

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

  /// When set, [getCalendarTodayRaw] throws this instead of answering: lets a
  /// test drive a specific failure kind (e.g. the switched-off feature 503).
  SdkApiException? todayError;

  @override
  Future<Map<String, dynamic>> getCalendarTodayRaw() async {
    todayCalls++;
    final error = todayError;
    if (error != null) throw error;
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

Future<void> _pumpPanel(WidgetTester tester, SdkApiClient client) async {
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
    await tester.tap(findByTooltip('refresh'));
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
      await tester.tap(findByTooltip('refresh'));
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

      await tester.tap(findByTooltip('create event'));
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

    await tester.tap(findByTooltip('create event'));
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

  // ---------------------------------------------------------------------
  // Error honesty (2026-12-29): Tools -> Calendar used to answer
  // 'daemon is busy -- try again in a moment' -- a lie. The daemon answers 503
  // 'calendar service not available' on every /api/v1/calendar/* route because
  // `calendar.enabled` is false, so the service was never initialised
  // (internal/daemon/components_boot_multagent.go gates on it;
  // internal/comm/http/api_handlers.go 503s each calendar route). That is a
  // configuration state, not a failure: no error banner, no retry that cannot
  // succeed, just say the feature is off and where to switch it on.
  // ---------------------------------------------------------------------
  testWidgets(
    'a switched-off calendar renders the not-configured state, no banner, '
    'no retry',
    (tester) async {
      final client = _CalendarSdkClient()
        ..todayError = SdkApiException(
          message: 'calendar service not available',
          statusCode: 503,
          kind: SdkApiFailureKind.serviceUnavailable,
          serverMessage: 'calendar service not available',
        );
      await _pumpPanel(tester, client);

      expect(client.todayCalls, 1);
      expect(
        find.byKey(const ValueKey('calendar-not-configured')),
        findsOneWidget,
      );
      expect(
        find.textContaining('calendar is not configured on this daemon'),
        findsOneWidget,
      );
      expect(find.textContaining('calendar.enabled = false'), findsOneWidget);
      expect(
        find.textContaining('meept.json5'),
        findsOneWidget,
        reason: 'the state points at the file that switches the feature on',
      );
      expect(find.byType(ErrorBanner), findsNothing);
      expect(find.textContaining('daemon is busy'), findsNothing);
      expect(find.textContaining('SdkApiException'), findsNothing);
      // Neither affordance could do anything but 503 again.
      expect(findByTooltip('refresh'), findsNothing);
      expect(findByTooltip('create event'), findsNothing);
      expect(find.text('no events today'), findsNothing);
    },
  );

  testWidgets(
    'a genuine 500 still renders the error banner and keeps its retry',
    (tester) async {
      final client = _CalendarSdkClient()
        ..todayError = SdkApiException(
          message: 'calendar store failed',
          statusCode: 500,
        );
      await _pumpPanel(tester, client);

      expect(find.byType(ErrorBanner), findsOneWidget);
      expect(find.textContaining('calendar store failed'), findsOneWidget);
      expect(
        find.byKey(const ValueKey('calendar-not-configured')),
        findsNothing,
      );
      expect(find.textContaining('not configured'), findsNothing);
      expect(findByTooltip('refresh'), findsOneWidget);
    },
  );

  testWidgets(
    'the real client maps the 503 body to the not-configured state end to end',
    (tester) async {
      // No fake exception and no hand-set kind: the real SdkApiClient + retry
      // interceptor parse the daemon's body, so this pins the typed marker and
      // the no-retry policy together with the panel state.
      final adapter = _CalendarOffAdapter();
      final client = SdkApiClient(host: 'localhost', port: 8081);
      client.dio.httpClientAdapter = adapter;
      addTearDown(client.dispose);

      await _pumpPanel(tester, client);

      expect(adapter.calls, 1, reason: 'a permanent 503 is not retried');
      expect(
        find.byKey(const ValueKey('calendar-not-configured')),
        findsOneWidget,
      );
      expect(find.byType(ErrorBanner), findsNothing);
      expect(find.textContaining('daemon is busy'), findsNothing);
      expect(find.textContaining('calendar.enabled = false'), findsOneWidget);
    },
  );
}

/// Answers every request the way a daemon with `calendar.enabled = false` does:
/// HTTP 503 `{"error": "calendar service not available"}`, forever.
class _CalendarOffAdapter implements HttpClientAdapter {
  int calls = 0;

  @override
  Future<ResponseBody> fetch(
    RequestOptions options,
    Stream<Uint8List>? requestStream,
    Future<void>? cancelFuture,
  ) async {
    calls++;
    return ResponseBody.fromString(
      jsonEncode({'error': 'calendar service not available'}),
      503,
      headers: {
        Headers.contentTypeHeader: [Headers.jsonContentType],
      },
    );
  }

  @override
  void close({bool force = false}) {}
}
