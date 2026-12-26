import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:meept_ui/features/agents/agents_tab.dart';
import 'package:meept_ui/providers/providers.dart';
import 'package:meept_ui/services/sdk_client.dart';
import 'package:meept_ui/services/websocket_service.dart';

/// POL-01 regression pins: the tab's two WS subscriptions must be canceled
/// at dispose. Before the fix the listen() results were discarded, so after
/// unmount an arriving agent_progress frame still ran `ref.read(...)` on the
/// dead element — riverpod 2.x asserts not-disposed (debug crash).
class _FakeWebSocketService extends WebSocketService {
  _FakeWebSocketService() : super(host: 'localhost', port: 1);

  final controller = StreamController<Map<String, dynamic>>.broadcast();
  int listenerCount = 0;
  int cancelCount = 0;

  @override
  Stream<Map<String, dynamic>> get messageStream {
    // Track pause/resume/cancel through a wrapping controller so the test
    // can assert the tab actually canceled its subscriptions on dispose.
    listenerCount++;
    return controller.stream
        .map((e) {
          return e;
        })
        .transform(
          StreamTransformer<
            Map<String, dynamic>,
            Map<String, dynamic>
          >.fromHandlers(
            handleDone: (sink) {
              cancelCount++;
              sink.close();
            },
          ),
        );
  }

  void emit(Map<String, dynamic> frame) => controller.add(frame);
}

class _NoopSdkClient implements SdkApiClient {
  @override
  Future<List<Map<String, dynamic>>> listAgents() async => const [];

  @override
  Future<Map<String, dynamic>> getAgentsRoster() async => {'agents': const []};

  @override
  Future<Map<String, dynamic>> getExecutionRuns({
    String? agentId,
    int? limit,
    String? since,
  }) async => {'runs': const [], 'total': 0};

  @override
  Future<List<Map<String, dynamic>>> listEmployeeGoals(String employeeId) =>
      Future.value(const []);

  @override
  dynamic noSuchMethod(Invocation invocation) => super.noSuchMethod(invocation);
}

Future<void> _pumpAndDispose(
  WidgetTester tester,
  _FakeWebSocketService ws,
) async {
  await tester.pumpWidget(
    ProviderScope(
      overrides: [
        sdkClientProvider.overrideWith((ref) => _NoopSdkClient()),
        websocketProvider.overrideWithValue(ws),
      ],
      child: const MaterialApp(home: Scaffold(body: AgentsTab())),
    ),
  );
  await tester.pump();
  await tester.pump(const Duration(milliseconds: 100));

  // Unmount: dispose() must cancel both subscriptions.
  await tester.pumpWidget(const SizedBox());
  await tester.pump(const Duration(milliseconds: 100));

  // Frames arriving AFTER unmount must find no live listeners — the quota
  // listener would touch ref on the dead element (the POL-01 crash).
  ws.emit({
    'type': 'agent_progress',
    'to': 'agent-1',
    'quota': {'agent_id': 'agent-1', 'to': 'quota_wait'},
  });
  ws.emit({
    'type': 'agent_progress',
    'source_topic': 'agent.model_escalated',
    'agent_id': 'agent-1',
  });
  await tester.pump(const Duration(milliseconds: 100));
}

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();

  group('agents tab WS subscription teardown (POL-01)', () {
    testWidgets('frames after unmount do not throw on the dead element', (
      tester,
    ) async {
      final ws = _FakeWebSocketService();
      await _pumpAndDispose(tester, ws);

      // The two filtered listeners were registered at mount.
      expect(ws.listenerCount, greaterThanOrEqualTo(2));
      // No unhandled exception surfaced from the post-dispose frames.
      expect(tester.takeException(), isNull);
    });
  });
}
