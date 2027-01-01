// 04-cost-usage TEST-GATE T5 (master GC6; branch contract C-D4; plan leaf
// 00T-cost-usage-tests.md, leaf 04 T3).
//
// Flutter usage surfaces:
//   - Metrics panel model-usage table gains a COST column (cost_usd +
//     cost_status provenance label: estimated / provider_reported / unpriced).
//   - Session detail dialog gains a cost/tokens section fetched from
//     GET /api/v1/usage/session/{id} (SdkApiClient.getUsageSession).
//
// RED reason: ModelUsage does not parse cost_usd/cost_status, the metrics
// panel renders no cost column, and SdkApiClient has no getUsageSession /
// the session detail dialog renders no cost/tokens section.
// GREEN path: parse cost fields from the payload, render the cost column with
// its status label, add getUsageSession + the session detail usage section.

import 'dart:async';

import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:meept_ui/features/home/widgets/session_detail_dialog.dart';
import 'package:meept_ui/features/metrics/metrics_panel.dart';
import 'package:meept_ui/models/api_models.dart';
import 'package:meept_ui/providers/providers.dart';
import 'package:meept_ui/services/websocket_service.dart';

import 'support/hermetic_sdk_client.dart';

/// Serves fixed live-metrics and session-usage payloads.
class _GateStubClient extends HermeticSdkClient {
  _GateStubClient(this._payload) : super(host: 'localhost', port: 8081);

  final Map<String, dynamic> _payload;

  @override
  Future<Map<String, dynamic>> getLiveMetrics() async {
    return {
      for (final entry in _payload.entries)
        entry.key: entry.value is List
            ? List<dynamic>.from(entry.value as List)
            : entry.value,
    };
  }

  @override
  Future<List<Map<String, dynamic>>> listTasks({
    String? sessionId,
    bool includeLineage = false,
  }) async => const [];

  @override
  Future<Map<String, dynamic>> getUsageSession(String sessionId) async => {
    'session_id': sessionId,
    'totals': {
      'calls': 4,
      'input_tokens': 1200,
      'output_tokens': 300,
      'cached_tokens': 50,
      'reasoning_tokens': 25,
      'cost_usd': 0.75,
      'estimated': 0.5,
      'provider_reported': 0.25,
      'unpriced': 0.0,
    },
    'by_model': <Map<String, dynamic>>[],
  };
}

class _GateStubWebSocket extends WebSocketService {
  _GateStubWebSocket() : super(host: 'localhost', port: 8081);

  @override
  Future<void> connect({String? path}) async {}
  @override
  void disconnect() {}
  @override
  void send(Map<String, dynamic> message) {}

  @override
  bool get isConnected => true;

  @override
  Stream<Map<String, dynamic>> subscribeToMetrics() =>
      const Stream<Map<String, dynamic>>.empty();
}

Map<String, dynamic> _livePayload() => {
  'timestamp': '2024-01-01T10:00:00Z',
  'active_agents': 1,
  'requests_per_sec': 1.0,
  'queue_depth': 0,
  'total_jobs': 2,
  'running_jobs': 0,
  'pending_jobs': 0,
  'models': [
    {
      'id': 'openai/gpt-x',
      'calls': 12,
      'tokens_in': 3400,
      'tokens_out': 900,
      'avg_latency_ms': 812.5,
      'cost_usd': 0.42,
      'cost_status': 'estimated',
    },
  ],
  'agents': [
    {'id': 'chat', 'state': 'idle', 'tasks_completed': 1, 'tasks_failed': 0},
  ],
  'totals': {'calls': 12, 'tokens_in': 3400, 'tokens_out': 900},
};

Future<void> _settle(WidgetTester tester, _GateStubClient client) async {
  await tester.pumpWidget(
    ProviderScope(
      overrides: [
        sdkClientProvider.overrideWith((_) => client),
        websocketProvider.overrideWith((_) => _GateStubWebSocket()),
      ],
      child: const MaterialApp(home: Scaffold(body: MetricsPanel())),
    ),
  );
  await tester.pump();
  await tester.pump(const Duration(milliseconds: 20));
}

Widget _sessionDialogApp(_GateStubClient client, Session session) {
  return ProviderScope(
    overrides: [sdkClientProvider.overrideWith((_) => client)],
    child: MaterialApp(
      home: Scaffold(
        body: Builder(
          builder: (context) => TextButton(
            onPressed: () =>
                unawaited(showSessionDetailDialog(context, session)),
            child: const Text('open'),
          ),
        ),
      ),
    ),
  );
}

Session _session() => Session(
  id: 'session-gate-1',
  title: 'gate session',
  createdAt: DateTime(2026, 12, 20, 10),
  lastActivity: DateTime(2026, 12, 25, 9),
);

void main() {
  group('metrics panel cost column', () {
    testWidgets('renders cost_usd and cost_status label', (tester) async {
      final client = _GateStubClient(_livePayload());
      await _settle(tester, client);

      expect(find.text('model usage'), findsOneWidget);

      // Cost column header (lowercase per UI text rule).
      expect(
        find.text('cost'),
        findsWidgets,
        reason: 'metrics panel model-usage table must carry a cost column',
      );
      // Cost value rendered from cost_usd (tolerate currency formatting).
      expect(
        find.textContaining('0.42'),
        findsWidgets,
        reason: 'metrics panel must render the row cost_usd value (0.42)',
      );
      // Provenance label next to the cost.
      expect(
        find.textContaining('estimated'),
        findsWidgets,
        reason: 'cost cell must label its provenance (estimated)',
      );
      expect(tester.takeException(), isNull);
    });
  });

  group('session detail cost/tokens section', () {
    testWidgets('shows usage totals from GET usage/session', (tester) async {
      final client = _GateStubClient(_livePayload());
      await tester.pumpWidget(_sessionDialogApp(client, _session()));
      await tester.pump();

      await tester.tap(find.text('open'));
      await tester.pumpAndSettle();

      expect(
        find.byKey(const ValueKey('session-detail-dialog')),
        findsOneWidget,
      );

      // Cost/tokens section renders the fixture totals (cost 0.75, in 1200).
      expect(
        find.textContaining('0.75'),
        findsWidgets,
        reason: 'session detail must render the session cost total (0.75)',
      );
      expect(
        find.textContaining('1200'),
        findsWidgets,
        reason: 'session detail must render the session input token total',
      );
      expect(
        find.textContaining('cost'),
        findsWidgets,
        reason: 'session detail must label the cost/tokens section',
      );
      expect(tester.takeException(), isNull);
    });
  });
}
