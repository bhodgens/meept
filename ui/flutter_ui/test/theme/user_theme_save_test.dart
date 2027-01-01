// Gate tests for contract C1 (theme runtime save API), plan
// 20261230-palette-editor leaf 00T.
//
// Pins the symbols that do not exist yet on purpose:
//   * kPaletteRoles (19 role names, tokens.json5 order)
//   * PaletteSaveStatus (saved, unsupportedWeb, invalidName, invalidRoles,
//     ioError)
//   * saveUserThemeVariant({required String name,
//     required Map<String, String> roles, String? dir})
//   * paletteRevisionProvider (StateProvider<int>; paletteProvider watches it
//     so a same-name colour edit republishes)
//
// RED today: undefined symbols (saveUserThemeVariant, PaletteSaveStatus,
// kPaletteRoles, paletteRevisionProvider). Leaf 01 turns these GREEN.
//
// Tests inject a temp dir everywhere; the real ~/.meept is never touched.
import 'dart:convert';
import 'dart:io';

import 'package:material_ui/material_ui.dart' show Color;
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:meept_ui/theme/app_palette.dart';
import 'package:meept_ui/theme/palette_provider.dart';
import 'package:meept_ui/theme/tokens_data.dart';
import 'package:meept_ui/theme/user_tokens.dart';

/// tokens.json5 role order (frozen, 19 roles).
const List<String> _tokensFileOrder = <String>[
  'primary',
  'primaryBright',
  'primaryDark',
  'primaryGlow',
  'accent',
  'secondary',
  'success',
  'warning',
  'error',
  'info',
  'background',
  'surface',
  'surfaceAlt',
  'border',
  'textPrimary',
  'textMuted',
  'terminalGreen',
  'terminalAmber',
  'backgroundTint',
];

/// Copy of the house variant's 19-role map (no hard-coded legacy hexes).
Map<String, String> _houseRoles() =>
    Map<String, String>.of(kTokensData['meept']!);

/// Plain JSON with `//` line comments (and blank lines) removed — the same
/// shape `loadUserTokens` accepts.
Map<String, dynamic> _decodeThemeFile(String raw) {
  final lines = raw
      .split('\n')
      .where((l) => !l.trimLeft().startsWith('//'))
      .join('\n')
      .trim();
  return jsonDecode(lines) as Map<String, dynamic>;
}

void main() {
  group('C1 theme runtime surface', () {
    test('kPaletteRoles is the 19 frozen role names in tokens.json5 order', () {
      expect(kPaletteRoles, _tokensFileOrder);
      expect(kPaletteRoles.length, 19);
      // The order tracks the built-in mirror's key order.
      expect(kPaletteRoles, kTokensData['meept']!.keys.toList());
    });

    test('PaletteSaveStatus has the exact C1 members', () {
      expect(PaletteSaveStatus.values, const <PaletteSaveStatus>[
        PaletteSaveStatus.saved,
        PaletteSaveStatus.unsupportedWeb,
        PaletteSaveStatus.invalidName,
        PaletteSaveStatus.invalidRoles,
        PaletteSaveStatus.ioError,
        PaletteSaveStatus.existingUnparseable,
      ]);
    });

    test('paletteRevisionProvider exists as a StateProvider<int>', () {
      final container = ProviderContainer();
      addTearDown(container.dispose);
      expect(container.read(paletteRevisionProvider), 0);
      container.read(paletteRevisionProvider.notifier).state++;
      expect(container.read(paletteRevisionProvider), 1);
    });
  });

  group('T1 save writes a valid variant file and merges existing variants', () {
    late Directory tempDir;

    setUp(() async {
      tempDir = await Directory.systemTemp.createTemp('user_theme_save_t1');
      final existing = Map<String, String>.of(_houseRoles())
        ..['primary'] = '#123456';
      await File('${tempDir.path}/theme.json5').writeAsString(
        jsonEncode(<String, Map<String, String>>{'custom-a': existing}),
      );
    });

    tearDown(() async {
      resetUserTokens();
      await tempDir.delete(recursive: true);
    });

    test('saved status, both variants parse, merged tokens contain it, '
        'file mode 0600', () async {
      final roles = _houseRoles()..['primary'] = '#112233';

      final status = await saveUserThemeVariant(
        name: 'my-theme',
        roles: roles,
        dir: tempDir.path,
      );
      expect(status, PaletteSaveStatus.saved);

      // File holds both the pre-existing variant and the new one.
      final file = File('${tempDir.path}/theme.json5');
      expect(await file.exists(), isTrue);
      final decoded = _decodeThemeFile(await file.readAsString());
      expect(decoded.keys, containsAll(<String>['custom-a', 'my-theme']));
      expect(decoded['custom-a'], isA<Map<String, dynamic>>());
      expect(
        (decoded['custom-a'] as Map<String, dynamic>)['primary'],
        '#123456',
        reason: 'existing user variant must survive the merge',
      );
      expect(
        Map<String, String>.from(decoded['my-theme'] as Map),
        roles,
        reason: 'saved variant must carry the full 19-role map verbatim',
      );

      // Success reloads the merged registry.
      expect(mergedTokensData.containsKey('custom-a'), isTrue);
      expect(mergedTokensData['my-theme'], roles);

      // Atomic writer mode: 0600 (owner read/write only), POSIX bits.
      final stat = await file.stat();
      expect(
        stat.mode & 0x1FF,
        0x180,
        reason: 'theme.json5 must be written with mode 0600',
      );
    });
  });

  group(
    'T2 validation cases reject invalid input without touching the file',
    () {
      late Directory tempDir;
      late File file;
      late String before;

      setUp(() async {
        tempDir = await Directory.systemTemp.createTemp('user_theme_save_t2');
        file = File('${tempDir.path}/theme.json5');
        await file.writeAsString(
          jsonEncode(<String, Map<String, String>>{'custom-a': _houseRoles()}),
        );
        before = await file.readAsString();
      });

      tearDown(() async {
        resetUserTokens();
        await tempDir.delete(recursive: true);
      });

      test(
        'bad name returns invalidName and leaves the file unchanged',
        () async {
          final status = await saveUserThemeVariant(
            name: 'Bad Name',
            roles: _houseRoles(),
            dir: tempDir.path,
          );
          expect(status, PaletteSaveStatus.invalidName);
          expect(await file.readAsString(), before);
        },
      );

      test(
        'missing role returns invalidRoles and leaves the file unchanged',
        () async {
          final roles = _houseRoles()..remove('border');
          final status = await saveUserThemeVariant(
            name: 'my-theme',
            roles: roles,
            dir: tempDir.path,
          );
          expect(status, PaletteSaveStatus.invalidRoles);
          expect(await file.readAsString(), before);
        },
      );

      test(
        'bad hex returns invalidRoles and leaves the file unchanged',
        () async {
          final roles = _houseRoles()..['accent'] = 'ZZZZZZ';
          final status = await saveUserThemeVariant(
            name: 'my-theme',
            roles: roles,
            dir: tempDir.path,
          );
          expect(status, PaletteSaveStatus.invalidRoles);
          expect(await file.readAsString(), before);
        },
      );
    },
  );

  group('T3 revision bump republishes paletteProvider', () {
    late Directory tempDir;

    setUp(() async {
      tempDir = await Directory.systemTemp.createTemp('user_theme_save_t3');
    });

    tearDown(() async {
      resetUserTokens();
      await tempDir.delete(recursive: true);
    });

    test('same-name colour edit + bump emits the new colour', () async {
      final container = ProviderContainer();
      addTearDown(container.dispose);
      final seen = <AppPalette>[];
      final sub = container.listen<AppPalette>(
        paletteProvider,
        (_, next) => seen.add(next),
      );
      addTearDown(sub.close);

      final roles = _houseRoles()..['primary'] = '#FF6600';
      expect(
        await saveUserThemeVariant(
          name: 'my-theme',
          roles: roles,
          dir: tempDir.path,
        ),
        PaletteSaveStatus.saved,
      );
      container.read(themeNameProvider.notifier).state = 'my-theme';
      expect(container.read(paletteProvider).primary, const Color(0xFFFF6600));

      // Same name, different primary, then bump the revision.
      final edited = _houseRoles()..['primary'] = '#00FF00';
      expect(
        await saveUserThemeVariant(
          name: 'my-theme',
          roles: edited,
          dir: tempDir.path,
        ),
        PaletteSaveStatus.saved,
      );
      container.read(paletteRevisionProvider.notifier).state++;
      expect(
        container.read(paletteProvider).primary,
        const Color(0xFF00FF00),
        reason: 'bumping paletteRevisionProvider must republish the palette',
      );
      expect(seen.last.primary, const Color(0xFF00FF00));
    });
  });

  // D-04 (bughunt 2026-12-31): the desktop loader uses the shared tolerant
  // JSON5 decoder (comments, trailing commas, unquoted keys), and a save
  // never truncates sibling variants when the existing file cannot be parsed.
  group('D-04 JSON5 tolerance and no-truncation save', () {
    late Directory tempDir;

    setUp(() async {
      tempDir = await Directory.systemTemp.createTemp('user_theme_d04');
    });

    tearDown(() async {
      resetUserTokens();
      await tempDir.delete(recursive: true);
    });

    String json5Doc(String name, Map<String, String> roles) {
      final body = roles.entries
          .map(
            (e) => '    ${e.key}: \'${e.value}\',',
          ) // unquoted key + trailing comma
          .join('\n');
      return '''{
  // hand-written JSON5 variant
  "$name": {
$body
  },
}
''';
    }

    test('loadUserTokens accepts JSON5 trailing commas and comments', () async {
      final roles = _houseRoles()..['primary'] = '#112233';
      await File(
        '${tempDir.path}/theme.json5',
      ).writeAsString(json5Doc('json5-theme', roles));

      await loadUserTokens(tempDir.path);

      expect(mergedTokensData.containsKey('json5-theme'), isTrue);
      expect(mergedTokensData['json5-theme']!['primary'], '#112233');
    });

    test(
      'save keeps sibling variants in a JSON5 file with trailing commas',
      () async {
        final existing = _houseRoles()..['primary'] = '#123456';
        await File(
          '${tempDir.path}/theme.json5',
        ).writeAsString(json5Doc('custom-a', existing));

        final roles = _houseRoles()..['primary'] = '#445566';
        final status = await saveUserThemeVariant(
          name: 'my-theme',
          roles: roles,
          dir: tempDir.path,
        );

        expect(status, PaletteSaveStatus.saved);
        final decoded = _decodeThemeFile(
          await File('${tempDir.path}/theme.json5').readAsString(),
        );
        expect(decoded.keys, containsAll(<String>['custom-a', 'my-theme']));
        expect(
          (decoded['custom-a'] as Map<String, dynamic>)['primary'],
          '#123456',
        );
      },
    );

    test('save refuses to overwrite an unparseable file', () async {
      final file = File('${tempDir.path}/theme.json5');
      await file.writeAsString('{ not valid json5');
      final before = await file.readAsString();

      final status = await saveUserThemeVariant(
        name: 'my-theme',
        roles: _houseRoles(),
        dir: tempDir.path,
      );

      expect(status, PaletteSaveStatus.existingUnparseable);
      expect(await file.readAsString(), before);
    });
  });
}
