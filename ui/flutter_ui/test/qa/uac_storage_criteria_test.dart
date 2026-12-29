// UAC 2026-12-28 security criteria pin.
//
// OPEN SEC-3: changing or clearing the API key must clear per-session
// persisted state (typed input history, chat scroll offset) so a second
// identity on the same install cannot recall the previous identity's prompts.
// This test documents the desired contract; it is expected RED until the fix
// wave lands.
import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:meept_ui/services/storage_service.dart';
import 'package:shared_preferences/shared_preferences.dart';

const MethodChannel _secureChannel = MethodChannel(
  'plugins.it_nomads.com/flutter_secure_storage',
);

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();

  setUpAll(() async {
    SharedPreferences.setMockInitialValues(<String, Object>{
      'input_history_s1': <String>['secret prompt'],
      'chat_scroll_offset_s1': 42.0,
      'api_key': 'old-key',
    });
    TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger
        .setMockMethodCallHandler(_secureChannel, (call) async => null);
    await StorageService.instance.init();
  });

  test('changing the API key clears per-session input history and scroll state '
      '(OPEN SEC-3)', () async {
    expect(StorageService.instance.getInputHistory('s1'), ['secret prompt']);
    expect(StorageService.instance.getChatScrollOffset('s1'), 42.0);

    await StorageService.instance.setApiKey('new-key');

    expect(
      StorageService.instance.getInputHistory('s1'),
      isEmpty,
      reason:
          'OPEN SEC-3: setApiKey must clear input_history_* for the old '
          'identity',
    );
    expect(
      StorageService.instance.getChatScrollOffset('s1'),
      isNull,
      reason:
          'OPEN SEC-3: setApiKey must clear chat_scroll_offset_* for the old '
          'identity',
    );
  });
}
