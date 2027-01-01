// Connection settings QA: device storage paths (host/port persistence, api
// token keychain behavior) including the web-like failure where secure storage
// is unavailable. Kept in its own test file because StorageService is a
// process-wide singleton that these tests initialize.
import 'package:material_ui/material_ui.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:meept_ui/features/settings/settings_client_sections.dart';
import 'package:meept_ui/features/settings/settings_hub.dart';
import 'package:meept_ui/providers/providers.dart';
import 'package:meept_ui/services/storage_service.dart';
import 'package:shared_preferences/shared_preferences.dart';

import '../support/hermetic_sdk_client.dart';

class _OfflineClient extends HermeticSdkClient {
  _OfflineClient() : super(host: 'localhost', port: 8081);

  @override
  Future<String> getClientConfig() async => '{}';

  @override
  Future<void> setClientConfig(Map<String, dynamic> patch) async {}
}

const MethodChannel _secureChannel = MethodChannel(
  'plugins.it_nomads.com/flutter_secure_storage',
);

String? storedKey = 'keychain-token-1234';
bool throwOnRead = false;
bool failSecureWrites = false;

Future<void> _pumpConnectionSettings(WidgetTester tester) async {
  tester.view.physicalSize = const Size(1500, 1200);
  tester.view.devicePixelRatio = 1.0;
  addTearDown(tester.view.reset);
  await tester.pumpWidget(
    ProviderScope(
      overrides: [sdkClientProvider.overrideWithValue(_OfflineClient())],
      child: MaterialApp(
        home: Scaffold(body: SettingsHub(sections: clientSettingsSections())),
      ),
    ),
  );
  await tester.pumpAndSettle();
}

Finder _fieldIn(String rowKey) => find.descendant(
  of: find.byKey(ValueKey('settings-row-$rowKey')),
  matching: find.byType(TextField),
);

Future<void> _submitField(
  WidgetTester tester,
  String rowKey,
  String text,
) async {
  final field = _fieldIn(rowKey);
  await tester.ensureVisible(field);
  await tester.pumpAndSettle();
  await tester.enterText(field, text);
  await tester.pump();
  await tester.testTextInput.receiveAction(TextInputAction.done);
  await tester.pumpAndSettle();
}

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();

  setUpAll(() async {
    SharedPreferences.setMockInitialValues(<String, Object>{});
    TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger
        .setMockMethodCallHandler(_secureChannel, (call) async {
          switch (call.method) {
            case 'read':
              if (throwOnRead) {
                throw PlatformException(
                  code: 'unavailable',
                  message: 'secure storage unavailable',
                );
              }
              return storedKey;
            case 'write':
              if (failSecureWrites) {
                throw PlatformException(
                  code: 'unavailable',
                  message: 'secure storage unavailable',
                );
              }
              final args = Map<String, dynamic>.from(call.arguments as Map);
              storedKey = args['value'] as String?;
              return null;
            case 'delete':
              storedKey = null;
              return null;
            case 'deleteAll':
              storedKey = null;
              return null;
            case 'containsKey':
              return storedKey != null;
            case 'readAll':
              return <String, String>{
                if (storedKey != null) 'api_key': storedKey!,
              };
          }
          return null;
        });
    await StorageService.instance.init();
  });

  testWidgets('token status falls back to local storage when the keychain '
      'read fails', (tester) async {
    throwOnRead = true;
    await _pumpConnectionSettings(tester);

    expect(find.text('token configured'), findsOneWidget);
    expect(
      find.textContaining('keychain read unavailable - checked local storage'),
      findsOneWidget,
    );
    throwOnRead = false;
  });

  testWidgets('host and port persist through StorageService with validation', (
    tester,
  ) async {
    throwOnRead = false;
    await _pumpConnectionSettings(tester);

    await _submitField(tester, 'connection-host', '   ');
    expect(find.text('host is required'), findsOneWidget);

    await _submitField(tester, 'connection-host', 'example.local');
    expect(
      find.text('saved example.local - restart or reconnect to apply'),
      findsOneWidget,
    );
    expect(StorageService.instance.getApiHost(), 'example.local');

    await _submitField(tester, 'connection-port', '70000');
    expect(
      find.text('port must be a number between 1 and 65535'),
      findsOneWidget,
    );

    await _submitField(tester, 'connection-port', '9090');
    expect(
      find.text('saved port 9090 - restart or reconnect to apply'),
      findsOneWidget,
    );
    expect(StorageService.instance.getApiPort(), 9090);
  });

  testWidgets('token save failure is shown in the row note, not thrown', (
    tester,
  ) async {
    throwOnRead = false;
    failSecureWrites = true;
    await _pumpConnectionSettings(tester);

    await _submitField(tester, 'connection-token', 'valid-token-1234');
    expect(find.textContaining('could not save token:'), findsOneWidget);
    failSecureWrites = false;
  });

  testWidgets('saving a token refreshes the token status row', (tester) async {
    throwOnRead = false;
    storedKey = null;
    await StorageService.instance.clearApiKey();
    await _pumpConnectionSettings(tester);
    expect(find.text('no token configured'), findsOneWidget);

    await _submitField(tester, 'connection-token', 'brand-new-token-123');
    expect(find.text('token configured'), findsOneWidget);
    expect(find.text('saved token to the keychain'), findsOneWidget);
  });
}
