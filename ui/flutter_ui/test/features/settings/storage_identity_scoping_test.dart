// SEC-3 / TH-9 pins: API-key changes and clears must drop per-session local
// state (typed input history, scroll offsets) and live credentials, and the
// storage layer must never log the key value.
import 'package:flutter/foundation.dart';
import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:meept_ui/services/session_history.dart';
import 'package:meept_ui/services/storage_service.dart';
import 'package:meept_ui/services/websocket_service.dart';
import 'package:shared_preferences/shared_preferences.dart';

const MethodChannel _secureChannel = MethodChannel(
  'plugins.it_nomads.com/flutter_secure_storage',
);

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();

  setUpAll(() async {
    SharedPreferences.setMockInitialValues(<String, Object>{});
    TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger
        .setMockMethodCallHandler(_secureChannel, (call) async => null);
    await StorageService.instance.init();
  });

  test(
    'TH-9: changing identity clears persisted and in-memory session history',
    () async {
      final storage = StorageService.instance;
      final history = SessionHistoryStore.instance;

      await storage.setApiKey('identity-a-key');
      await storage.setInputHistory('sess-a', ['prompt from a']);
      await storage.setChatScrollOffset('sess-a', 12.0);
      expect(history.previous('sess-a', ''), 'prompt from a');

      await storage.setApiKey('identity-b-key');

      expect(storage.getInputHistory('sess-a'), isEmpty);
      expect(storage.getChatScrollOffset('sess-a'), isNull);
      expect(
        history.previous('sess-a', ''),
        isNull,
        reason: 'in-memory history cache must drop on identity change (SEC-3)',
      );
    },
  );

  test(
    'SEC-3: clearApiKey clears per-session local state and the stored key',
    () async {
      final storage = StorageService.instance;
      await storage.setApiKey('clear-me-key');
      await storage.setInputHistory('sess-c', ['typed secret']);
      await storage.setChatScrollOffset('sess-c', 5.0);

      await storage.clearApiKey();

      expect(storage.getInputHistory('sess-c'), isEmpty);
      expect(storage.getChatScrollOffset('sess-c'), isNull);
      expect(storage.getApiKey(), isNull);
    },
  );

  test(
    'SEC-3: live WebSocketService picks up rotation and drops a cleared key',
    () async {
      final storage = StorageService.instance;
      await storage.setApiKey('ws-key-one');
      final ws = WebSocketService(
        host: 'localhost',
        port: 8081,
        apiKey: 'ws-key-one',
        storage: storage,
      );
      addTearDown(ws.disconnect);
      expect(ws.apiKeyForTesting, 'ws-key-one');

      await storage.setApiKey('ws-key-two');
      ws.refreshApiKeyFromStorage();
      expect(ws.apiKeyForTesting, 'ws-key-two');

      await storage.clearApiKey();
      ws.refreshApiKeyFromStorage();
      expect(
        ws.apiKeyForTesting,
        isNull,
        reason: 'clearing the stored key must clear the in-memory credential',
      );
    },
  );

  test('TH-9: storage methods never log the API key value', () async {
    final logged = <String>[];
    final original = debugPrint;
    debugPrint = (String? message, {int? wrapWidth}) {
      if (message != null) logged.add(message);
    };
    try {
      const secret = 'sk-th9-super-secret-value';
      await StorageService.instance.setApiKey(secret);
      await StorageService.instance.clearApiKey();
    } finally {
      debugPrint = original;
    }
    expect(
      logged.where((m) => m.contains('sk-th9-super-secret-value')),
      isEmpty,
      reason: 'TH-9: the API key value must never be passed to debugPrint',
    );
  });

  test('TH-9: clearAll wipes connection prefs and per-session state', () async {
    final storage = StorageService.instance;
    await storage.setApiHost('daemon.example');
    await storage.setApiPort(9999);
    await storage.setInputHistory('sess-z', ['leftover']);
    await storage.setChatScrollOffset('sess-z', 3.0);

    await storage.clearAll();

    expect(storage.getApiHost(), isNull);
    expect(storage.getApiPort(), isNull);
    expect(storage.getInputHistory('sess-z'), isEmpty);
    expect(storage.getChatScrollOffset('sess-z'), isNull);
  });

  test(
    'SEC-3: dev embedded fallback survives refresh; stored key wins; clear restores fallback',
    () async {
      final storage = StorageService.instance;
      await storage.clearApiKey();
      const devKey = 'dev-embedded-key';
      final ws = WebSocketService(
        host: 'localhost',
        port: 8081,
        apiKey: devKey,
        embeddedFallbackApiKey: devKey,
        storage: storage,
      );
      addTearDown(ws.disconnect);

      ws.refreshApiKeyFromStorage();
      expect(
        ws.apiKeyForTesting,
        devKey,
        reason: 'empty storage must not wipe the embedded dev fallback',
      );

      await storage.setApiKey('rotated-key');
      ws.refreshApiKeyFromStorage();
      expect(ws.apiKeyForTesting, 'rotated-key');

      await storage.clearApiKey();
      ws.refreshApiKeyFromStorage();
      expect(
        ws.apiKeyForTesting,
        devKey,
        reason:
            'clearing the stored key resolves back to the embedded fallback',
      );
    },
  );
}
