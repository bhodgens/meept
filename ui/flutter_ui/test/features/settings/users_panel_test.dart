import 'dart:async';

import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:meept_ui/features/settings/users_panel.dart';
import 'package:meept_ui/providers/providers.dart';
import 'package:meept_ui/services/sdk_client.dart';
import 'package:meept_ui/theme/colors.dart';

import '../../support/hermetic_sdk_client.dart';

/// Stub client for the users panel: answers the single main-config endpoint
/// it is allowed to read. [getMainConfig] is the ONLY config source the
/// panel uses, so a [mainConfigCalls] count proves the panel no longer
/// reaches for a second route.
class _StubUsersClient extends HermeticSdkClient {
  _StubUsersClient(this.content) : super(host: 'localhost', port: 8081);

  final String content;
  int mainConfigCalls = 0;
  bool fail = false;
  int failStatus = 500;

  @override
  Future<MainConfigFile> getMainConfig() async {
    mainConfigCalls++;
    if (fail) {
      throw SdkApiException(message: 'boom', statusCode: failStatus);
    }
    return MainConfigFile(
      path: '/Users/u/.meept/meept.json5',
      content: content,
      writable: true,
    );
  }
}

/// Blocking client: each getMainConfig() waits on its own completer so tests
/// can hold a load in flight and complete it out of order.
class _BlockingUsersClient extends HermeticSdkClient {
  _BlockingUsersClient() : super(host: 'localhost', port: 8081);

  int mainConfigCalls = 0;
  final List<Completer<MainConfigFile>> pending = [];

  @override
  Future<MainConfigFile> getMainConfig() {
    mainConfigCalls++;
    final completer = Completer<MainConfigFile>();
    pending.add(completer);
    return completer.future;
  }

  void complete(int index, String content) {
    pending[index].complete(
      MainConfigFile(
        path: '/Users/u/.meept/meept.json5',
        content: content,
        writable: true,
      ),
    );
  }
}

Future<void> _pump(WidgetTester tester, _StubUsersClient client) async {
  tester.view.physicalSize = const Size(1000, 800);
  tester.view.devicePixelRatio = 1.0;
  addTearDown(tester.view.reset);
  await tester.pumpWidget(
    ProviderScope(
      overrides: [sdkClientProvider.overrideWithValue(client)],
      child: const MaterialApp(
        home: Scaffold(body: SizedBox(width: 900, child: UsersPanel())),
      ),
    ),
  );
  await tester.pumpAndSettle();
}

/// A JSON5-ish main config: comments and a trailing comma are present on
/// purpose, so the panel's decode is exercised the same way it was when the
/// text arrived from the retired endpoint.
String _mainConfig({required bool enabled}) =>
    '''
{
  // daemon main config
  "log_level": "info",
  "multiuser": {
    "enabled": $enabled,
  },
}
''';

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();

  testWidgets('reads multiuser.enabled from the main config endpoint', (
    tester,
  ) async {
    final client = _StubUsersClient(_mainConfig(enabled: true));
    await _pump(tester, client);

    expect(client.mainConfigCalls, 1);
    expect(find.text('multi-user: on'), findsOneWidget);
  });

  testWidgets('reports multi-user off when enabled is false', (tester) async {
    final client = _StubUsersClient(_mainConfig(enabled: false));
    await _pump(tester, client);

    expect(find.text('multi-user: off'), findsOneWidget);
    expect(find.textContaining('multi-user is disabled'), findsOneWidget);
  });

  // D-14: instructional text uses readable palette roles (textMuted /
  // textPrimary), never legacy surfaceAlt/border aliases.
  testWidgets('users panel text uses readable palette roles', (tester) async {
    final client = _StubUsersClient(_mainConfig(enabled: false));
    await _pump(tester, client);

    final disabled = tester.widget<Text>(
      find.textContaining('multi-user is disabled'),
    );
    expect(disabled.style?.color, CyberpunkColors.active.textMuted);

    final guidance = tester.widget<Text>(find.textContaining('meept users'));
    expect(guidance.style?.color, CyberpunkColors.active.textPrimary);
  });

  testWidgets('reports unknown when the config fetch fails', (tester) async {
    final client = _StubUsersClient(_mainConfig(enabled: true))..fail = true;
    await _pump(tester, client);

    expect(find.text('multi-user: unknown'), findsOneWidget);
    expect(find.textContaining('could not load daemon config'), findsOneWidget);
    expect(find.textContaining('boom'), findsOneWidget);
  });

  testWidgets('403 config fetch names transport.http.allow_remote_config', (
    tester,
  ) async {
    final client = _StubUsersClient(_mainConfig(enabled: true))
      ..fail = true
      ..failStatus = 403;
    await _pump(tester, client);

    expect(find.text('multi-user: unknown'), findsOneWidget);
    expect(
      find.textContaining(
        'could not load daemon config to check multi-user state: '
        'remote clients need transport.http.allow_remote_config=true in '
        'meept.json5 on the daemon host, then restart the daemon',
      ),
      findsOneWidget,
    );
  });

  testWidgets('users poll is single-flight (FQ-13)', (tester) async {
    final client = _BlockingUsersClient();
    await tester.pumpWidget(
      ProviderScope(
        overrides: [sdkClientProvider.overrideWithValue(client)],
        child: const MaterialApp(
          home: Scaffold(body: SizedBox(width: 900, child: UsersPanel())),
        ),
      ),
    );
    await tester.pump();
    expect(client.mainConfigCalls, 1);

    // Two 30s ticks fire while the first request is still in flight.
    await tester.pump(const Duration(seconds: 65));
    expect(
      client.mainConfigCalls,
      1,
      reason: 'poll tick must skip while a load is in flight (FQ-13)',
    );

    client.complete(0, _mainConfig(enabled: true));
    await tester.pump();
    expect(find.text('multi-user: on'), findsOneWidget);

    // After completion the next tick is allowed again.
    await tester.pump(const Duration(seconds: 30));
    expect(client.mainConfigCalls, 2);

    client.complete(1, _mainConfig(enabled: true));
    await tester.pump();
    await tester.pumpWidget(const SizedBox.shrink());
  });

  testWidgets('a stale load completion does not overwrite a newer result '
      '(FQ-13)', (tester) async {
    final client = _BlockingUsersClient();
    final token = ValueNotifier<int>(0);
    addTearDown(token.dispose);
    await tester.pumpWidget(
      ProviderScope(
        overrides: [sdkClientProvider.overrideWithValue(client)],
        child: MaterialApp(
          home: Scaffold(
            body: ValueListenableBuilder<int>(
              valueListenable: token,
              builder: (_, t, __) =>
                  SizedBox(width: 900, child: UsersPanel(reloadToken: t)),
            ),
          ),
        ),
      ),
    );
    await tester.pump();
    expect(client.mainConfigCalls, 1);

    // Explicit reload supersedes the in-flight first load.
    token.value = 1;
    await tester.pump();
    expect(client.mainConfigCalls, 2);

    // Newer load completes first with 'on'.
    client.complete(1, _mainConfig(enabled: true));
    await tester.pump();
    expect(find.text('multi-user: on'), findsOneWidget);

    // Older stale load completes afterwards with 'off'; must be discarded.
    client.complete(0, _mainConfig(enabled: false));
    await tester.pump();
    expect(find.text('multi-user: on'), findsOneWidget);
    expect(find.text('multi-user: off'), findsNothing);

    // A stale failure must not paint over the newer success either.
    token.value = 2;
    await tester.pump();
    expect(client.mainConfigCalls, 3);
    token.value = 3;
    await tester.pump();
    expect(client.mainConfigCalls, 4);
    client.complete(3, _mainConfig(enabled: false));
    await tester.pump();
    await tester.pump();
    expect(find.text('multi-user: off'), findsOneWidget);
    client.pending[2].completeError(
      SdkApiException(message: 'stale boom', statusCode: 500),
    );
    await tester.pump();
    await tester.pump();
    expect(find.text('multi-user: off'), findsOneWidget);
    expect(find.text('multi-user: unknown'), findsNothing);

    await tester.pumpWidget(const SizedBox.shrink());
  });
}
