// D-01 (bughunt 2026-12-31): a palette change re-keys the /settings page
// subtree (PaletteLiveHost), which must not drop the settings hub back to
// section 0 or discard the selected section / pending edits.
import 'dart:async';

import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:meept_ui/features/settings/settings_hub.dart';
import 'package:meept_ui/features/settings/settings_model.dart';
import 'package:meept_ui/features/settings/settings_page.dart';
import 'package:meept_ui/features/settings/settings_surface_state.dart';
import 'package:meept_ui/providers/providers.dart' show sdkClientProvider;
import 'package:meept_ui/theme/palette_app.dart';
import 'package:meept_ui/theme/palette_provider.dart';

import '../../support/hermetic_sdk_client.dart';

List<SettingsSection> _sections() => <SettingsSection>[
  const SettingsSection(
    id: 'connection',
    icon: Icons.swap_horiz,
    label: 'connection',
    help: 'connection section',
    topics: <SettingTopic>[],
  ),
  SettingsSection(
    id: 'appearance',
    icon: Icons.palette_outlined,
    label: 'appearance',
    help: 'appearance section',
    topics: <SettingTopic>[
      SettingTopic(
        title: 'palette',
        help: 'palette topic',
        rows: <SettingRowSpec>[
          SettingRowSpec(
            key: 'test-flag',
            label: 'test flag',
            help: 'test flag row',
            kind: SettingKind.action,
            rowBuilder: (context) {
              // Builder gives the button a context BELOW SettingsRowScope,
              // like every production rowBuilder widget does.
              return Builder(
                builder: (rowContext) {
                  final binding = SettingsRowScope.maybeOf(rowContext);
                  return TextButton(
                    key: const ValueKey('edit-test-flag'),
                    onPressed: () => binding?.apply('pending'),
                    child: const Text('edit flag'),
                  );
                },
              );
            },
          ),
        ],
      ),
    ],
  ),
];

void main() {
  testWidgets('palette change keeps the selected section and pending edits', (
    tester,
  ) async {
    tester.view.physicalSize = const Size(1400, 1000);
    tester.view.devicePixelRatio = 1.0;
    addTearDown(tester.view.reset);

    final container = ProviderContainer();
    addTearDown(container.dispose);
    final binding = bindPaletteToThemeName(container);
    addTearDown(binding.close);

    await tester.pumpWidget(
      UncontrolledProviderScope(
        container: container,
        child: MaterialApp(
          home: Scaffold(
            body: PaletteLiveHost(child: SettingsHub(sections: _sections())),
          ),
        ),
      ),
    );
    await tester.pumpAndSettle();

    // Open the appearance section and make a pending edit.
    await tester.tap(find.byKey(const ValueKey('settings-section-appearance')));
    await tester.pumpAndSettle();
    await tester.tap(find.byKey(const ValueKey('edit-test-flag')));
    await tester.pumpAndSettle();
    expect(find.text('1 unsaved change'), findsOneWidget);

    // Palette swap: PaletteLiveHost re-keys the settings subtree.
    await tester.runAsync(() async {
      container.read(themeNameProvider.notifier).state = 'cyberpunk';
    });
    await tester.pumpAndSettle();

    // Still on appearance (not reset to connection) with the edit pending.
    expect(
      find.byKey(const ValueKey('settings-row-test-flag')),
      findsOneWidget,
      reason: 'palette change must not reset SettingsHub to section 0',
    );
    expect(
      find.text('1 unsaved change'),
      findsOneWidget,
      reason: 'pending edits must survive a palette change',
    );
  });

  // R2-02: a bound write in flight when the palette re-keys the hub must
  // still clear its pending edit from the persisted map once it succeeds.
  testWidgets('a write in flight across a palette remount clears its pending '
      'edit (R2-02)', (tester) async {
    tester.view.physicalSize = const Size(1400, 1000);
    tester.view.devicePixelRatio = 1.0;
    addTearDown(tester.view.reset);

    final gate = Completer<void>();
    final container = ProviderContainer();
    addTearDown(container.dispose);
    final binding = bindPaletteToThemeName(container);
    addTearDown(binding.close);

    final sections = <SettingsSection>[
      const SettingsSection(
        id: 'connection',
        icon: Icons.swap_horiz,
        label: 'connection',
        help: 'connection section',
        topics: <SettingTopic>[],
      ),
      SettingsSection(
        id: 'appearance',
        icon: Icons.palette_outlined,
        label: 'appearance',
        help: 'appearance section',
        topics: <SettingTopic>[
          SettingTopic(
            title: 'palette',
            help: 'palette topic',
            rows: <SettingRowSpec>[
              SettingRowSpec(
                key: 'demo.value',
                label: 'demo value',
                help: 'demo row',
                kind: SettingKind.action,
                rowBuilder: (context) {
                  return Builder(
                    builder: (rowContext) {
                      final rowBinding = SettingsRowScope.maybeOf(rowContext);
                      return TextButton(
                        key: const ValueKey('edit-demo-value'),
                        onPressed: () => rowBinding?.apply('pending'),
                        child: const Text('edit demo'),
                      );
                    },
                  );
                },
              ),
            ],
          ),
        ],
      ),
    ];

    await tester.pumpWidget(
      UncontrolledProviderScope(
        container: container,
        child: MaterialApp(
          home: Scaffold(
            body: PaletteLiveHost(
              child: SettingsHub(
                sections: sections,
                writeValue: (key, value) => gate.future,
              ),
            ),
          ),
        ),
      ),
    );
    await tester.pumpAndSettle();

    await tester.tap(find.byKey(const ValueKey('settings-section-appearance')));
    await tester.pumpAndSettle();
    await tester.tap(find.byKey(const ValueKey('edit-demo-value')));
    await tester.pump();
    expect(find.text('1 unsaved change'), findsOneWidget);

    // Palette swap re-keys the hub while the bound write is still in flight.
    await tester.runAsync(() async {
      container.read(themeNameProvider.notifier).state = 'cyberpunk';
    });
    await tester.pumpAndSettle();
    expect(find.text('1 unsaved change'), findsOneWidget);

    // The write resolves after the old State was disposed: the persisted
    // pending map must still drop the row.
    gate.complete();
    await tester.pumpAndSettle();
    expect(container.read(settingsHubPersistedStateProvider).edited, isEmpty);
    expect(find.text('1 unsaved change'), findsNothing);
  });

  testWidgets(
    'R2-15: live settings page counter is container-scoped and resets the '
    'persisted state on the last unmount',
    (tester) async {
      tester.view.physicalSize = const Size(1400, 1000);
      tester.view.devicePixelRatio = 1.0;
      addTearDown(tester.view.reset);

      final container = ProviderContainer(
        overrides: [
          sdkClientProvider.overrideWith((ref) => HermeticSdkClient()),
        ],
      );
      addTearDown(container.dispose);
      final state = container.read(settingsHubPersistedStateProvider);
      state.selectedIndex = 1;
      state.edited['demo.value'] = 'pending';
      expect(state.livePages, 0);

      Widget app(Key key) => UncontrolledProviderScope(
        container: container,
        child: MaterialApp(
          home: Scaffold(
            body: SettingsPage(key: key, sections: _sections()),
          ),
        ),
      );

      await tester.pumpWidget(app(const ValueKey('settings-page-1')));
      await tester.pump();
      expect(state.livePages, 1);

      // A same-frame remount (palette re-key) overlaps, so the persisted
      // selection and pending edit survive.
      await tester.pumpWidget(app(const ValueKey('settings-page-2')));
      await tester.pump();
      expect(state.livePages, 1);
      expect(state.selectedIndex, 1);
      expect(state.edited, isNotEmpty);

      // The counter is per-container: another container is unaffected.
      final other = ProviderContainer();
      addTearDown(other.dispose);
      expect(other.read(settingsHubPersistedStateProvider).livePages, 0);

      // Unmounting the last page resets on the post-frame re-check.
      await tester.pumpWidget(const SizedBox.shrink());
      await tester.pump();
      await tester.pump();
      expect(state.livePages, 0);
      expect(state.selectedIndex, 0);
      expect(state.edited, isEmpty);
      expect(state.editedTargets, isEmpty);
    },
  );
}
