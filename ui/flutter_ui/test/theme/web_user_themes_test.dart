// Web user-theme registry tests: mergeUserVariants validation/merge rules and
// syncUserThemesFromDaemon (daemon list -> registry, best-effort).
import 'package:flutter_test/flutter_test.dart';
import 'package:meept_ui/services/sdk_client.dart';
import 'package:meept_ui/theme/theme_registry_sync.dart';
import 'package:meept_ui/theme/tokens_data.dart';
import 'package:meept_ui/theme/user_tokens.dart';

import '../support/hermetic_sdk_client.dart';

Map<String, String> _house() => Map<String, String>.of(kTokensData['meept']!);

/// Client whose listUserThemes throws, to pin best-effort sync.
class _ThrowingListClient extends HermeticSdkClient {
  @override
  Future<Map<String, Map<String, String>>> listUserThemes() async {
    throw SdkApiException(message: 'boom', statusCode: 500);
  }
}

void main() {
  setUp(resetUserTokens);

  group('mergeUserVariants', () {
    test('merges a valid variant and keeps the built-ins', () {
      final roles = _house();
      roles['primary'] = '#112233';

      mergeUserVariants({'custom-a': roles});

      expect(mergedTokensData['custom-a'], roles);
      expect(mergedTokensData['meept'], kTokensData['meept']);
    });

    test('replaces an existing variant of the same name', () {
      final first = _house();
      first['primary'] = '#112233';
      mergeUserVariants({'my-theme': first});
      final second = _house();
      second['primary'] = '#445566';

      mergeUserVariants({'my-theme': second});

      expect(mergedTokensData['my-theme']!['primary'], '#445566');
    });

    test('skips invalid name, wrong role count, and bad hex', () {
      final badHex = _house();
      badHex['primary'] = 'red';
      final short = _house()..remove('backgroundTint');

      mergeUserVariants({
        'Bad_Name': _house(),
        'bad-hex': badHex,
        'short-roles': short,
      });

      expect(mergedTokensData.containsKey('Bad_Name'), isFalse);
      expect(mergedTokensData.containsKey('bad-hex'), isFalse);
      expect(mergedTokensData.containsKey('short-roles'), isFalse);
      expect(mergedTokensData['meept'], kTokensData['meept']);
    });

    test('valid sibling survives next to invalid entries', () {
      final valid = _house();
      valid['primary'] = '#abcdef';

      mergeUserVariants({'Bad_Name': _house(), 'good-theme': valid});

      expect(mergedTokensData['good-theme']!['primary'], '#abcdef');
    });

    test('empty map is a no-op and never throws', () {
      expect(() => mergeUserVariants(const {}), returnsNormally);
      expect(mergedTokensData.keys, containsAll(kTokensData.keys));
    });
  });

  group('syncUserThemesFromDaemon', () {
    test('fetches, merges, and invokes onMerged', () async {
      final client = HermeticSdkClient();
      final roles = _house();
      roles['primary'] = '#0a0b0c';
      client.userThemes['web-theme'] = roles;
      var mergedCalls = 0;

      final ok = await syncUserThemesFromDaemon(
        client,
        onMerged: () => mergedCalls++,
      );

      expect(ok, isTrue);
      expect(mergedCalls, 1);
      expect(mergedTokensData['web-theme']!['primary'], '#0a0b0c');
    });

    test(
      'unchanged re-merge does not invoke onMerged (reload-loop guard)',
      () async {
        // Bug pin 2026-12-30: onMerged bumped paletteRevisionProvider, which
        // re-inflated the shell and re-ran the sync — an infinite reload loop
        // whenever the daemon had any user theme. A second sync with the same
        // variants must NOT fire onMerged.
        final client = HermeticSdkClient();
        final roles = _house();
        roles['primary'] = '#0d0e0f';
        client.userThemes['loop-theme'] = roles;
        var mergedCalls = 0;

        final first = await syncUserThemesFromDaemon(
          client,
          onMerged: () => mergedCalls++,
        );
        final second = await syncUserThemesFromDaemon(
          client,
          onMerged: () => mergedCalls++,
        );

        expect(first, isTrue);
        expect(second, isFalse);
        expect(mergedCalls, 1, reason: 'unchanged merge must not re-trigger');
      },
    );

    test('empty daemon list does not invoke onMerged', () async {
      final client = HermeticSdkClient();
      var mergedCalls = 0;
      final ok = await syncUserThemesFromDaemon(
        client,
        onMerged: () => mergedCalls++,
      );

      expect(ok, isFalse);
      expect(mergedCalls, 0);
    });

    test('swallows fetch errors and returns false', () async {
      var mergedCalls = 0;
      var failedCalls = 0;

      final ok = await syncUserThemesFromDaemon(
        _ThrowingListClient(),
        onMerged: () => mergedCalls++,
        onFailed: () => failedCalls++,
      );

      expect(ok, isFalse);
      expect(mergedCalls, 0);
      expect(failedCalls, 1, reason: 'D-03: failure must signal retry hook');
    });
  });
}
