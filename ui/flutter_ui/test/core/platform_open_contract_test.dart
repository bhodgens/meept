// Regression pin for the web-build symbol contract (F-ORCH-18).
//
// platform_open_helpers.dart conditionally exports platform_open_web.dart
// on web; platform_service.dart calls openhelpers.openExternal. The web
// half once defined openExternalWeb instead, breaking EVERY web build
// ("Error: Method not found: 'openExternal'"). VM tests exercise the
// native half; the web half is pinned by `flutter build web --release`.
// This test pins the shared symbol name + never-throws contract on the
// half that is testable headlessly, so a future rename of the export
// contract fails here instead of only in the web build.
import 'package:flutter/foundation.dart'
    show TargetPlatform, debugDefaultTargetPlatformOverride;
import 'package:flutter/services.dart'
    show MethodCall, MethodChannel, PlatformException;
import 'package:flutter_test/flutter_test.dart';

import 'package:meept_ui/core/platform/platform_open_helpers.dart'
    as openhelpers;

/// Native iOS opener channel (ios/Runner/AppDelegate.swift).
const MethodChannel _platformOpenChannel = MethodChannel(
  'com.meept/platform_open',
);

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();

  group('openExternal export contract (F-ORCH-18)', () {
    test('openhelpers.openExternal exists and returns a Future<bool>', () {
      // Compile-time pin: the conditional export must expose exactly
      // `openExternal` (the name platform_service.dart invokes).
      const Future<bool> Function(String) fn = openhelpers.openExternal;
      expect(fn, isNotNull);
    });

    test('openExternal never throws on an unopenable URL', () async {
      // Native half shells out to `open`/`xdg-open`; an unopenable URL
      // must degrade to a bool, never throw (deep-link path contract).
      final bool ok = await openhelpers.openExternal('');
      expect(ok, isA<bool>());
      expect(
        ok,
        isFalse,
        reason: 'blank URLs are unopenable (open "" would open cwd in Finder)',
      );
    });
  });

  group('openExternal on iOS uses com.meept/platform_open', () {
    late List<MethodCall> calls;
    late bool openResult;
    late bool shouldThrow;

    setUp(() {
      calls = <MethodCall>[];
      openResult = true;
      shouldThrow = false;
      TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger
          .setMockMethodCallHandler(_platformOpenChannel, (
            MethodCall call,
          ) async {
            calls.add(call);
            if (shouldThrow) {
              throw PlatformException(code: 'open-failed');
            }
            if (call.method == 'openExternal') return openResult;
            return null;
          });
      debugDefaultTargetPlatformOverride = TargetPlatform.iOS;
    });

    tearDown(() {
      debugDefaultTargetPlatformOverride = null;
      TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger
          .setMockMethodCallHandler(_platformOpenChannel, null);
    });

    test('openExternal is invoked with the URL and true is returned', () async {
      final bool ok = await openhelpers.openExternal('https://example.com/a');
      expect(ok, isTrue);
      expect(calls, hasLength(1));
      expect(calls.single.method, 'openExternal');
      expect(calls.single.arguments, 'https://example.com/a');
    });

    test('blank URL is refused before the channel is called', () async {
      final bool ok = await openhelpers.openExternal('   ');
      expect(ok, isFalse);
      expect(calls, isEmpty);
    });

    test('handler returning false degrades to false (never throws)', () async {
      openResult = false;
      final bool ok = await openhelpers.openExternal('https://example.com/b');
      expect(ok, isFalse);
    });

    test('handler throwing degrades to false (never throws)', () async {
      shouldThrow = true;
      final bool ok = await openhelpers.openExternal('https://example.com/c');
      expect(ok, isFalse);
    });
  });
}
