// Contract C1: platform predicates (isIosPlatform / isDesktopPlatform).
//
// The getters read kIsWeb (compile-time) and defaultTargetPlatform, so the
// tests drive them with debugDefaultTargetPlatformOverride and restore it
// after every test. When run in a browser (kIsWeb true) both predicates must
// report false regardless of the override; the expectations below account
// for that so the file is web-analysis safe.
import 'dart:io';

import 'package:flutter/foundation.dart';
import 'package:flutter_test/flutter_test.dart';

import 'package:meept_ui/core/platform/platform_service.dart';
import 'package:meept_ui/core/platform/platform_target.dart';
import 'package:meept_ui/services/storage_service.dart';
import 'package:meept_ui/theme/tokens_data.dart';
import 'package:meept_ui/theme/user_tokens.dart';

void main() {
  tearDown(() {
    debugDefaultTargetPlatformOverride = null;
  });

  group('platform predicates (C1)', () {
    test('iOS override: isIosPlatform true, isDesktopPlatform false', () {
      debugDefaultTargetPlatformOverride = TargetPlatform.iOS;
      expect(isIosPlatform, kIsWeb ? isFalse : isTrue);
      expect(isDesktopPlatform, isFalse);
    });

    test('android override: both predicates false', () {
      debugDefaultTargetPlatformOverride = TargetPlatform.android;
      expect(isIosPlatform, isFalse);
      expect(isDesktopPlatform, isFalse);
    });

    test('fuchsia override: both predicates false', () {
      debugDefaultTargetPlatformOverride = TargetPlatform.fuchsia;
      expect(isIosPlatform, isFalse);
      expect(isDesktopPlatform, isFalse);
    });

    for (final platform in const <TargetPlatform>[
      TargetPlatform.macOS,
      TargetPlatform.windows,
      TargetPlatform.linux,
    ]) {
      test(
        '$platform override: isDesktopPlatform true, isIosPlatform false',
        () {
          debugDefaultTargetPlatformOverride = platform;
          expect(isDesktopPlatform, kIsWeb ? isFalse : isTrue);
          expect(isIosPlatform, isFalse);
        },
      );
    }

    test('override is restored to null after each test', () {
      // tearDown from the previous test must have cleared the override; the
      // host VM test platform is not iOS.
      expect(debugDefaultTargetPlatformOverride, isNull);
      expect(isIosPlatform, isFalse);
    });
  });

  group('iOS platform guards (C1 consumers)', () {
    test('saveUserThemeVariant skips chmod on iOS and still saves', () async {
      debugDefaultTargetPlatformOverride = TargetPlatform.iOS;
      final dir = await Directory.systemTemp.createTemp('meept_ios_theme');
      addTearDown(() async {
        resetUserTokens();
        await dir.delete(recursive: true);
      });

      final status = await saveUserThemeVariant(
        name: 'ios-theme',
        roles: Map<String, String>.of(kTokensData['meept']!),
        dir: dir.path,
      );
      expect(status, PaletteSaveStatus.saved);

      final file = File('${dir.path}/theme.json5');
      expect(await file.exists(), isTrue);
      // Without the chmod 600 shell-out the file keeps the default umask
      // mode, so it must NOT carry the explicit 0600 bits.
      final stat = await file.stat();
      expect(
        stat.mode & 0x1FF,
        isNot(0x180),
        reason: 'iOS path must not shell out to chmod',
      );
    });

    test('dev-key read short-circuits on iOS and returns null', () async {
      await initPlatformService();
      debugDefaultTargetPlatformOverride = TargetPlatform.iOS;
      expect(await StorageService.instance.tryReadDevKeyFile(), isNull);
    });
  });
}
