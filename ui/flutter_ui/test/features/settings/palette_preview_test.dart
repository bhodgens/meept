// R10 (00T gate, plan 20261231-rail-shell-theme-parity, master.md C8):
// palette editor preview becomes the real 02 rail-split shell.
//
// Pins:
//   - T3a: kPreviewElementRoles ids equal the 02 rail-split region set named
//     by leaf 03-gui-paint/03-picker-preview-real-shell.md (bg, brand,
//     topbar-*, rail-*, session-*, mainhead, composer, composer-accent,
//     send-bright, secondary-badge, drawer-tab-active, change-card,
//     status-chip-info, status-terminal).
//   - T3b: the union of mapped roles equals exactly the 19 frozen roles.
//   - T3c: PalettePreview renders every element id and tapping each id calls
//     onSelect with one of that element's mapped roles.
//   - T3d: tapping an element with several roles twice selects its first then
//     second role (exercised through showPaletteEditorDialog, which is
//     testable headless — see palette_editor_dialog_test.dart).
//
// RED until leaf 03 rewrites palette_preview.dart and kPreviewElementRoles.

import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:meept_ui/features/settings/palette_editor_dialog.dart';
import 'package:meept_ui/features/settings/palette_preview.dart';
import 'package:meept_ui/theme/user_tokens.dart';

/// The 02 rail-split region set (leaf 03 interface contract).
const Set<String> _railSplitRegionIds = {
  'bg',
  'brand',
  'topbar-crumb',
  'topbar-search',
  'topbar-conn',
  'rail-active',
  'rail-item',
  'rail-rule',
  'session-header',
  'session-row',
  'session-row-selected',
  'session-dot-run',
  'session-dot-err',
  'mainhead',
  'composer',
  'composer-accent',
  'send-bright',
  'secondary-badge',
  'drawer-tab-active',
  'change-card',
  'status-chip-info',
  'status-terminal',
};

/// Local colour map passed to PalettePreview: every frozen role gets a
/// distinct opaque colour so the preview never hits its fallback.
final Map<String, Color> _localColors = {
  for (var i = 0; i < kPaletteRoles.length; i++)
    kPaletteRoles[i]: Color(0xFF101010 + i * 0x010101),
};

/// Taps a preview element by its `palette-preview-<id>` key. Container
/// elements (e.g. `bg`) nest child detectors, so for a keyed GestureDetector
/// or InkWell the tap handler is invoked directly; leaf elements fall back to
/// a real hit-test tap.
Future<void> _tapPreviewElement(WidgetTester tester, String id) async {
  final finder = find.byKey(ValueKey('palette-preview-$id'));
  expect(finder, findsOneWidget, reason: 'preview element "$id" is missing');
  final widget = tester.widget(finder);
  if (widget is GestureDetector && widget.onTap != null) {
    widget.onTap!();
  } else if (widget is InkWell && widget.onTap != null) {
    widget.onTap!();
  } else {
    await tester.tap(finder, warnIfMissed: false);
  }
  await tester.pump();
}

Future<void> _pumpPreview(
  WidgetTester tester,
  List<String> calls, {
  String? selectedRole,
}) async {
  tester.view.physicalSize = const Size(1200, 900);
  tester.view.devicePixelRatio = 1.0;
  addTearDown(tester.view.reset);

  await tester.pumpWidget(
    MaterialApp(
      home: Scaffold(
        body: PalettePreview(
          colors: _localColors,
          onSelect: calls.add,
          selectedRole: selectedRole,
        ),
      ),
    ),
  );
  await tester.pumpAndSettle();
}

Future<void> _openPaletteEditor(WidgetTester tester) async {
  tester.view.physicalSize = const Size(1400, 1200);
  tester.view.devicePixelRatio = 1.0;
  addTearDown(tester.view.reset);

  await tester.pumpWidget(
    ProviderScope(
      child: MaterialApp(
        home: Scaffold(
          body: Builder(
            builder: (context) => Center(
              child: ElevatedButton(
                key: const ValueKey('open-palette-editor'),
                onPressed: () => showPaletteEditorDialog(
                  context,
                  baseVariantName: 'meept',
                  useDaemonThemes: false,
                ),
                child: const Text('open'),
              ),
            ),
          ),
        ),
      ),
    ),
  );
  await tester.pumpAndSettle();
  await tester.tap(find.byKey(const ValueKey('open-palette-editor')));
  await tester.pumpAndSettle();
}

void main() {
  setUp(resetUserTokens);

  // T3a: the element id set is the 02 rail-split region set, not the old
  // miniature set.
  test('kPreviewElementRoles ids equal the 02 rail-split region set', () {
    expect(
      kPreviewElementRoles.keys.toSet(),
      _railSplitRegionIds,
      reason: 'preview element ids must be the 02 rail-split region names',
    );
    expect(kPreviewElementRoles.length, _railSplitRegionIds.length);
  });

  // T3b: every one of the 19 frozen roles is reachable, and no role outside
  // the frozen set is mapped.
  test('mapped roles union equals exactly the 19 frozen roles', () {
    final covered = <String>{};
    for (final entry in kPreviewElementRoles.entries) {
      expect(
        entry.value,
        isNotEmpty,
        reason: 'preview element "${entry.key}" maps no role',
      );
      covered.addAll(entry.value);
    }
    expect(kPaletteRoles, hasLength(19));
    expect(
      covered,
      kPaletteRoles.toSet(),
      reason: 'the preview must reach exactly the 19 frozen palette roles',
    );
    expect(covered, hasLength(19));
  });

  // T3c: the preview renders every element id and each tap reports one of the
  // element's mapped roles.
  testWidgets(
    'preview renders every element id and each tap reports its role',
    (tester) async {
      final calls = <String>[];
      await _pumpPreview(tester, calls);

      for (final id in _railSplitRegionIds) {
        final roles = kPreviewElementRoles[id];
        expect(
          roles,
          isNotNull,
          reason: 'kPreviewElementRoles has no entry for "$id"',
        );
        expect(roles, isNotEmpty, reason: '"$id" maps no role');

        final before = calls.length;
        await _tapPreviewElement(tester, id);
        expect(
          calls.length,
          before + 1,
          reason: 'tapping "$id" must call onSelect',
        );
        expect(
          roles,
          contains(calls.last),
          reason: 'tapping "$id" selected "${calls.last}", not one of $roles',
        );
      }
    },
  );

  // T3d: an element with several roles cycles: first tap selects the first
  // mapped role, second tap the second.
  testWidgets(
    'tapping session-row-selected twice cycles surfaceAlt then primary',
    (tester) async {
      expect(
        kPreviewElementRoles['session-row-selected'],
        ['surfaceAlt', 'primary'],
        reason: 'session-row-selected must map [surfaceAlt, primary]',
      );
      await _openPaletteEditor(tester);

      final target = find.byKey(
        const ValueKey('palette-preview-session-row-selected'),
      );
      expect(target, findsOneWidget);
      await tester.ensureVisible(target);
      await tester.pumpAndSettle();

      await tester.tap(target);
      await tester.pumpAndSettle();
      expect(
        find.descendant(
          of: find.byKey(const ValueKey('palette-role-selected')),
          matching: find.byKey(const ValueKey('palette-role-surfaceAlt')),
        ),
        findsOneWidget,
        reason: 'first tap on session-row-selected must select surfaceAlt',
      );

      await tester.tap(target);
      await tester.pumpAndSettle();
      expect(
        find.descendant(
          of: find.byKey(const ValueKey('palette-role-selected')),
          matching: find.byKey(const ValueKey('palette-role-primary')),
        ),
        findsOneWidget,
        reason: 'second tap on session-row-selected must select primary',
      );
    },
  );
}
