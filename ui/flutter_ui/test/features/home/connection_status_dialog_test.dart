// Connection status window tests: the dialog shows one of three state views
// (disconnected / connecting / connected), each with the actions and data the
// owner asked for.
import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:meept_ui/features/home/widgets/connection_status.dart';
import 'package:meept_ui/providers/providers.dart';
import 'package:meept_ui/services/websocket_service.dart';

import '../../support/hermetic_sdk_client.dart';

class _FakeWs extends WebSocketService {
  _FakeWs({
    this.connected = false,
    this.connecting = false,
    this.attempts = 0,
    DateTime? lastAttemptAt,
    DateTime? nextRetryAt,
    this.errorText,
  }) : _lastAttemptAt = lastAttemptAt,
       _nextRetryAt = nextRetryAt,
       super(host: '127.0.0.1', port: 8081);

  final bool connected;
  final bool connecting;
  final int attempts;
  final DateTime? _lastAttemptAt;
  final DateTime? _nextRetryAt;
  final String? errorText;

  int retryCalls = 0;
  int pauseCalls = 0;

  @override
  bool get isConnected => connected;

  @override
  bool get isConnecting => connecting;

  @override
  String get host => '127.0.0.1';

  @override
  int get port => 8081;

  @override
  int get connectAttempts => attempts;

  @override
  DateTime? get lastAttemptAt => _lastAttemptAt;

  @override
  DateTime? get nextRetryAt => _nextRetryAt;

  @override
  String? get lastConnectError => errorText;

  @override
  String get connectionDuration => '2 m 5 s';

  @override
  DateTime? get connectedAt => connected
      ? DateTime.now().subtract(const Duration(minutes: 2, seconds: 5))
      : null;

  @override
  void retryNow() {
    retryCalls++;
  }

  @override
  void pause() {
    pauseCalls++;
  }
}

Widget _host({
  required _FakeWs ws,
  required HermeticSdkClient sdk,
  required bool connected,
  bool connecting = false,
  String? errorTag,
  String? errorDetail,
}) {
  return ProviderScope(
    overrides: [
      websocketProvider.overrideWithValue(ws),
      sdkClientProvider.overrideWithValue(sdk),
      connectionStateProvider.overrideWith((ref) => connected),
      isConnectingProvider.overrideWith((ref) => connecting),
      connectionErrorProvider.overrideWith((ref) => errorTag),
      connectionErrorDetailProvider.overrideWith((ref) => errorDetail),
    ],
    child: MaterialApp(
      home: Scaffold(
        body: Builder(
          builder: (context) => TextButton(
            key: const ValueKey('open-connection-dialog'),
            onPressed: () => showDialog(
              context: context,
              builder: (_) => const ConnectionStatusDialog(),
            ),
            child: const Text('open'),
          ),
        ),
      ),
    ),
  );
}

Future<void> _openDialog(WidgetTester tester) async {
  await tester.tap(find.byKey(const ValueKey('open-connection-dialog')));
  await tester.pump();
  await tester.pump(const Duration(milliseconds: 300));
}

Future<void> _unmount(WidgetTester tester) async {
  await tester.pumpWidget(const SizedBox());
  await tester.pump();
}

void main() {
  testWidgets('disconnected view shows attempt info and connect + close', (
    tester,
  ) async {
    final ws = _FakeWs(
      attempts: 3,
      lastAttemptAt: DateTime(2026, 12, 31, 23, 10, 5),
      errorText: 'net: no daemon listening at 127.0.0.1:8081',
    );
    await tester.pumpWidget(
      _host(
        ws: ws,
        sdk: HermeticSdkClient(),
        connected: false,
        errorTag: 'no daemon',
        errorDetail: 'net: no daemon listening at 127.0.0.1:8081',
      ),
    );
    await tester.pump();
    await _openDialog(tester);

    expect(find.byKey(const ValueKey('connection-status-dialog')), findsOne);
    expect(find.text('disconnected'), findsWidgets);
    expect(find.text('wss://127.0.0.1:8081'), findsOne);
    expect(find.byKey(const ValueKey('connection-detail-attempts')), findsOne);
    expect(find.text('3 failed'), findsOne);
    expect(find.text('no daemon'), findsOne);
    expect(
      find.textContaining('no daemon listening at 127.0.0.1:8081'),
      findsOne,
    );
    expect(find.byKey(const ValueKey('connection-connect-button')), findsOne);
    expect(find.byKey(const ValueKey('connection-close-button')), findsOne);
    expect(find.byKey(const ValueKey('connection-retry-button')), findsNothing);

    await tester.tap(find.byKey(const ValueKey('connection-connect-button')));
    expect(ws.retryCalls, 1);

    await tester.tap(find.byKey(const ValueKey('connection-close-button')));
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 300));
    expect(
      find.byKey(const ValueKey('connection-status-dialog')),
      findsNothing,
    );

    await _unmount(tester);
  });

  testWidgets('connecting view shows attempt, retry countdown and retry', (
    tester,
  ) async {
    final ws = _FakeWs(
      connecting: true,
      attempts: 2,
      lastAttemptAt: DateTime(2026, 12, 31, 23, 10, 5),
      nextRetryAt: DateTime.now().add(const Duration(seconds: 4)),
      errorText: 'auth: daemon rejected this API key (HTTP 418)',
    );
    await tester.pumpWidget(
      _host(
        ws: ws,
        sdk: HermeticSdkClient(),
        connected: false,
        connecting: true,
        errorTag: 'auth 418',
        errorDetail: 'auth: daemon rejected this API key (HTTP 418)',
      ),
    );
    await tester.pump();
    await _openDialog(tester);

    expect(find.byKey(const ValueKey('connection-connecting')), findsNothing);
    expect(find.textContaining('connecting...'), findsOne);
    expect(find.byKey(const ValueKey('connection-detail-attempt')), findsOne);
    expect(find.text('#3'), findsOne);
    expect(
      find.byKey(const ValueKey('connection-detail-next-retry')),
      findsOne,
    );
    expect(find.textContaining('in '), findsWidgets);
    expect(find.textContaining('rejected this API key (HTTP 418)'), findsOne);
    expect(find.byKey(const ValueKey('connection-retry-button')), findsOne);
    expect(
      find.byKey(const ValueKey('connection-connect-button')),
      findsNothing,
    );

    await tester.tap(find.byKey(const ValueKey('connection-retry-button')));
    expect(ws.retryCalls, 1);

    await _unmount(tester);
  });

  testWidgets('connected view shows address, duration, daemon info, mcp and '
      'disconnect', (tester) async {
    final sdk = HermeticSdkClient();
    sdk.mcpServers.addAll(<Map<String, dynamic>>[
      <String, dynamic>{
        'config': <String, dynamic>{
          'name': 'github',
          'enabled': true,
          'description': 'github mcp',
        },
        'stats': <String, dynamic>{
          'state': 'active',
          'requests': 4,
          'errors': 0,
        },
      },
      <String, dynamic>{
        'config': <String, dynamic>{'name': 'slack', 'enabled': false},
        'stats': <String, dynamic>{
          'state': 'disabled',
          'requests': 0,
          'errors': 2,
        },
      },
    ]);
    final ws = _FakeWs(connected: true);
    await tester.pumpWidget(_host(ws: ws, sdk: sdk, connected: true));
    await tester.pump();
    await _openDialog(tester);
    // The MCP list loads in a post-frame callback.
    await tester.pump(const Duration(milliseconds: 20));

    // Seed daemon service info on the details notifier (normally fetched on
    // connect by ConnectionMonitor).
    final ctx = tester.element(find.byType(ConnectionStatusDialog));
    ProviderScope.containerOf(
      ctx,
      listen: false,
    ).read(connectionDetailsProvider.notifier).state = ConnectionDetails(
      host: '127.0.0.1',
      port: 8081,
      tls: true,
      state: 'running',
      pid: 4321,
      uptime: '1 h 2 m',
      version: '1.2.3',
      connectedAt: DateTime.now().subtract(
        const Duration(minutes: 2, seconds: 5),
      ),
      certFingerprint: 'AA:BB',
    );
    await tester.pump();

    expect(find.text('connected'), findsWidgets);
    expect(find.byKey(const ValueKey('connection-detail-address')), findsOne);
    expect(find.text('wss://127.0.0.1:8081'), findsOne);
    expect(find.byKey(const ValueKey('connection-detail-duration')), findsOne);
    expect(find.text('running'), findsOne);
    expect(find.text('4321'), findsOne);
    expect(find.text('1 h 2 m'), findsOne);
    expect(find.text('1.2.3'), findsOne);
    expect(find.text('AA:BB'), findsOne);
    expect(find.byKey(const ValueKey('connection-mcp-count')), findsOne);
    expect(find.text('mcp servers: 2 (1 active)'), findsOne);
    expect(find.byKey(const ValueKey('connection-mcp-row-github')), findsOne);
    expect(find.byKey(const ValueKey('connection-mcp-row-slack')), findsOne);
    expect(
      find.byKey(const ValueKey('connection-disconnect-button')),
      findsOne,
    );
    expect(find.byKey(const ValueKey('connection-close-button')), findsOne);

    await tester.tap(
      find.byKey(const ValueKey('connection-disconnect-button')),
    );
    expect(ws.pauseCalls, 1);

    await _unmount(tester);
  });

  testWidgets('connected view shows empty mcp copy when no servers', (
    tester,
  ) async {
    final sdk = HermeticSdkClient();
    await tester.pumpWidget(
      _host(ws: _FakeWs(connected: true), sdk: sdk, connected: true),
    );
    await tester.pump();
    await _openDialog(tester);
    await tester.pump(const Duration(milliseconds: 20));

    expect(find.byKey(const ValueKey('connection-mcp-empty')), findsOne);
    expect(find.text('no mcp servers configured'), findsOne);

    await _unmount(tester);
  });
}
