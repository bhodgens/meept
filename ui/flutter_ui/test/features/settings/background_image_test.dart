// F4 (00T): background image setting (show switch + image selector).
//
// Gate tests for plan 20261226-settings-tools-command-hub, master Test Gate
// F4 and contract C6:
//   - BackgroundPrefs / backgroundPrefsProvider (defaults show=true file='',
//     explicit values parse, invalid file falls back to the built-in),
//   - BackgroundImage honours show=false (child only) and show=true (bundled
//     asset),
//   - the palette topic gains "show background image" (Switch) and
//     "background image" (DropdownButton) rows,
//   - the select is disabled while the show switch is off,
//   - choosing "choose image file..." reveals the "image path" row,
//   - the show switch PATCHes the bool rendering.background_image and the
//     store PATCHes the string rendering.background_image_file,
//   - pickBackgroundImage rejects a non png/jpg/webp path.
//
// RED until leaf 03 creates background_prefs_provider.dart and
// background_picker.dart and adds the palette rows.

import 'dart:convert';

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:meept_ui/core/client_config_parse.dart';
import 'package:meept_ui/features/settings/background_picker.dart';
import 'package:meept_ui/features/settings/settings_client_sections.dart';
import 'package:meept_ui/features/settings/settings_hub.dart';
import 'package:meept_ui/features/settings/settings_row.dart';
import 'package:meept_ui/providers/background_prefs_provider.dart';
import 'package:meept_ui/providers/client_config_provider.dart';
import 'package:meept_ui/providers/providers.dart';
import 'package:meept_ui/services/sdk_client.dart';
import 'package:meept_ui/widgets/background_image.dart';

/// Stub client (same pattern as client_prefs_editor_test.dart): serves the
/// client config text, records every PATCH and applies it so a re-read sees
/// the write.
class _StubConfigClient extends SdkApiClient {
  _StubConfigClient(this.configText) : super(host: 'localhost', port: 8081);

  String configText;
  final List<Map<String, dynamic>> patches = [];

  @override
  Future<String> getClientConfig() async => configText;

  @override
  Future<void> setClientConfig(Map<String, dynamic> patch) async {
    patches.add(patch);
    final cfg = parseClientConfig(configText);
    _deepMerge(cfg, patch);
    configText = const JsonEncoder.withIndent('  ').convert(cfg);
  }

  void _deepMerge(Map<String, dynamic> base, Map<String, dynamic> patch) {
    for (final e in patch.entries) {
      if (e.value is Map<String, dynamic> &&
          base[e.key] is Map<String, dynamic>) {
        _deepMerge(
          base[e.key] as Map<String, dynamic>,
          e.value as Map<String, dynamic>,
        );
      } else {
        base[e.key] = e.value;
      }
    }
  }
}

String _configWithBackground({bool? show, String? file}) {
  final rendering = <String, dynamic>{'markdown': true};
  if (show != null) rendering['background_image'] = show;
  if (file != null) rendering['background_image_file'] = file;
  return const JsonEncoder.withIndent('  ').convert({
    'rendering': rendering,
    'chat': {'verbosity': 'normal'},
  });
}

ProviderContainer _containerWith(_StubConfigClient client) {
  final container = ProviderContainer(
    overrides: [sdkClientProvider.overrideWithValue(client)],
  );
  addTearDown(container.dispose);
  return container;
}

Future<ProviderContainer> _pumpPalette(
  WidgetTester tester,
  String configText,
) async {
  tester.view.physicalSize = const Size(1500, 1400);
  tester.view.devicePixelRatio = 1.0;
  addTearDown(tester.view.reset);

  final client = _StubConfigClient(configText);
  final container = _containerWith(client);
  await container.read(clientConfigProvider.notifier).load();

  await tester.pumpWidget(
    UncontrolledProviderScope(
      container: container,
      child: MaterialApp(
        home: Scaffold(body: SettingsHub(sections: clientSettingsSections())),
      ),
    ),
  );
  await tester.pumpAndSettle();

  // appearance is the default section, but select it deterministically.
  final appearance = find.text('appearance');
  expect(appearance, findsWidgets, reason: 'appearance section is missing');
  await tester.tap(appearance.first);
  await tester.pumpAndSettle();
  return container;
}

Finder _rowFor(String label) {
  final row = find.ancestor(
    of: find.text(label),
    matching: find.byType(SettingsRow),
  );
  expect(row, findsOneWidget, reason: 'no SettingsRow renders "$label"');
  return row;
}

Finder _backgroundSelect() => find.descendant(
  of: _rowFor('background image'),
  matching: find.byType(DropdownButton<String>),
);

Finder _backgroundSwitch() => find.descendant(
  of: _rowFor('show background image'),
  matching: find.byType(Switch),
);

DropdownButton<String> _dropdownWidget(WidgetTester tester, Finder finder) =>
    tester.widget<DropdownButton<String>>(finder);

void main() {
  testWidgets('prefs default to show=true and the built-in image', (
    tester,
  ) async {
    final client = _StubConfigClient(_configWithBackground());
    final container = _containerWith(client);
    await container.read(clientConfigProvider.notifier).load();

    final prefs = container.read(backgroundPrefsProvider);
    expect(prefs.show, isTrue);
    expect(prefs.file, '');
  });

  testWidgets('prefs parse explicit background values', (tester) async {
    final client = _StubConfigClient(
      _configWithBackground(show: false, file: 'sunset.png'),
    );
    final container = _containerWith(client);
    await container.read(clientConfigProvider.notifier).load();

    final prefs = container.read(backgroundPrefsProvider);
    expect(prefs.show, isFalse);
    expect(prefs.file, 'sunset.png');
  });

  testWidgets('an invalid background file falls back to the built-in', (
    tester,
  ) async {
    for (final bad in ['notes.txt', '../escape.png']) {
      final client = _StubConfigClient(
        _configWithBackground(show: true, file: bad),
      );
      final container = _containerWith(client);
      await container.read(clientConfigProvider.notifier).load();

      expect(
        container.read(backgroundPrefsProvider).file,
        '',
        reason:
            '"$bad" is not a png/jpg/webp file name in ~/.meept/backgrounds',
      );
    }
  });

  testWidgets('BackgroundImage returns only its child when show is false', (
    tester,
  ) async {
    await tester.pumpWidget(
      ProviderScope(
        overrides: [
          backgroundPrefsProvider.overrideWithValue(
            BackgroundPrefs(show: false, file: ''),
          ),
        ],
        child: MaterialApp(
          home: Scaffold(body: BackgroundImage(child: Text('content marker'))),
        ),
      ),
    );
    await tester.pump();

    expect(find.text('content marker'), findsOneWidget);
    expect(
      find.byType(Image),
      findsNothing,
      reason: 'show=false must not paint any background Image',
    );
  });

  testWidgets('BackgroundImage paints the bundled asset when show is true '
      'and file is empty', (tester) async {
    await tester.pumpWidget(
      ProviderScope(
        overrides: [
          backgroundPrefsProvider.overrideWithValue(
            BackgroundPrefs(show: true, file: ''),
          ),
        ],
        child: MaterialApp(
          home: Scaffold(body: BackgroundImage(child: Text('content marker'))),
        ),
      ),
    );
    await tester.pump();

    expect(find.text('content marker'), findsOneWidget);
    final images = find.byType(Image);
    expect(images, findsOneWidget);
    final provider = tester.widget<Image>(images).image;
    expect(provider, isA<AssetImage>());
    expect(
      (provider as AssetImage).assetName,
      'assets/images/gui-bg.png',
      reason: 'file "" paints the bundled gui-bg.png asset',
    );
  });

  testWidgets('palette topic shows the show switch and image select', (
    tester,
  ) async {
    await _pumpPalette(tester, _configWithBackground(show: true, file: ''));

    expect(find.text('show background image'), findsOneWidget);
    expect(find.text('background image'), findsOneWidget);
    expect(_backgroundSwitch(), findsOneWidget);
    expect(_backgroundSelect(), findsOneWidget);

    // The select offers the built-in image and choose image file....
    final dd = _dropdownWidget(tester, _backgroundSelect());
    expect(dd.value, 'gui-bg (built in)');
    await tester.tap(_backgroundSelect());
    await tester.pumpAndSettle();
    expect(find.text('choose image file...'), findsWidgets);
  });

  testWidgets('the image select is disabled while the show switch is off', (
    tester,
  ) async {
    await _pumpPalette(tester, _configWithBackground(show: false, file: ''));

    expect(tester.widget<Switch>(_backgroundSwitch()).value, isFalse);
    expect(
      _dropdownWidget(tester, _backgroundSelect()).onChanged,
      isNull,
      reason: 'background image select must be disabled while show is off',
    );
  });

  testWidgets('choosing choose image file... reveals the image path row', (
    tester,
  ) async {
    await _pumpPalette(tester, _configWithBackground(show: true, file: ''));

    // No image path row while the built-in image is selected.
    expect(find.text('image path'), findsNothing);

    await tester.tap(_backgroundSelect());
    await tester.pumpAndSettle();
    await tester.tap(find.text('choose image file...').last);
    await tester.pumpAndSettle();

    expect(find.text('image path'), findsOneWidget);
    final pathRow = _rowFor('image path');
    expect(
      find.descendant(of: pathRow, matching: find.byType(TextField)),
      findsOneWidget,
      reason: 'the revealed image path row carries a text field',
    );
  });

  testWidgets('toggling the show switch PATCHes the bool rendering.'
      'background_image', (tester) async {
    final configText = _configWithBackground(show: true, file: '');
    final client = _StubConfigClient(configText);
    final container = _containerWith(client);
    await container.read(clientConfigProvider.notifier).load();

    tester.view.physicalSize = const Size(1500, 1400);
    tester.view.devicePixelRatio = 1.0;
    addTearDown(tester.view.reset);
    await tester.pumpWidget(
      UncontrolledProviderScope(
        container: container,
        child: MaterialApp(
          home: Scaffold(body: SettingsHub(sections: clientSettingsSections())),
        ),
      ),
    );
    await tester.pumpAndSettle();
    await tester.tap(find.text('appearance').first);
    await tester.pumpAndSettle();

    await tester.tap(_backgroundSwitch());
    await tester.pumpAndSettle();

    expect(client.patches, hasLength(1));
    expect(client.patches.single, {
      'rendering': {'background_image': false},
    });
    expect(client.patches.single['rendering']['background_image'], isA<bool>());
    // The live provider hides the background immediately (leaf 03 T5).
    expect(container.read(backgroundPrefsProvider).show, isFalse);
  });

  testWidgets('the config store PATCHes the string rendering.'
      'background_image_file and the prefs follow', (tester) async {
    final client = _StubConfigClient(
      _configWithBackground(show: true, file: ''),
    );
    final container = _containerWith(client);
    await container.read(clientConfigProvider.notifier).load();

    await container
        .read(clientConfigProvider.notifier)
        .setValue('rendering.background_image_file', 'sunset.png');

    expect(client.patches, hasLength(1));
    expect(client.patches.single, {
      'rendering': {'background_image_file': 'sunset.png'},
    });
    expect(
      client.patches.single['rendering']['background_image_file'],
      isA<String>(),
    );
    expect(container.read(backgroundPrefsProvider).file, 'sunset.png');
  });

  testWidgets('pickBackgroundImage rejects a non png/jpg/webp path', (
    tester,
  ) async {
    String? returned = 'sentinel';
    await tester.pumpWidget(
      MaterialApp(
        home: Builder(
          builder: (context) => Scaffold(
            body: Center(
              child: ElevatedButton(
                onPressed: () async {
                  returned = await pickBackgroundImage(context);
                },
                child: const Text('open picker'),
              ),
            ),
          ),
        ),
      ),
    );

    await tester.tap(find.text('open picker'));
    await tester.pumpAndSettle();

    // The picker is a dialog with a path field.
    final dialog = find.byType(AlertDialog);
    expect(dialog, findsOneWidget);
    final field = find.descendant(of: dialog, matching: find.byType(TextField));
    expect(field, findsWidgets);
    await tester.enterText(field.first, '/tmp/not-an-image.txt');

    // Confirm: the last dialog action button is the primary one.
    final buttons = find.descendant(
      of: dialog,
      matching: find.byWidgetPredicate((w) => w is ButtonStyleButton),
    );
    expect(buttons, findsWidgets);
    await tester.tap(buttons.last);
    await tester.pumpAndSettle();

    if (returned == 'sentinel') {
      // Rejected in place: the dialog stays open to show the error.
      expect(
        find.byType(AlertDialog),
        findsOneWidget,
        reason: 'an invalid extension must be rejected with a visible error',
      );
    } else {
      expect(
        returned,
        isNull,
        reason:
            'a non png/jpg/webp path must never be returned as a stored name',
      );
    }
  });

  test('the backgrounds folder name is pinned to backgrounds', () {
    expect(kBackgroundsDirName, 'backgrounds');
  });
}
