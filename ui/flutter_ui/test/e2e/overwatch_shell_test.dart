// Gate T-G2 / F3 (plans/20261218-overwatch-tab/master.md): the TabContent
// router renders the Overwatch feature for HomeTab.overwatch — OW-C3 pins
// `case HomeTab.overwatch => const OverwatchTab()` living in
// lib/features/overwatch/overwatch_tab.dart.
//
// RED state (test-first gate): the import of
// package:meept_ui/features/overwatch/overwatch_tab.dart is unresolved (and
// HomeTab.overwatch undefined) today, so this file fails at COMPILE. Leaf 03
// (fe-tab-shell) creates overwatch_tab.dart + the router case + the enum
// value; this file must not be edited after that.
//
// Harness tier: mirrors the sibling test/e2e widget-pump idiom. TabContent
// is a ConsumerWidget, so it is pumped inside ProviderScope + MaterialApp.
// No stub-daemon I/O is needed: the overwatch branch renders the shell
// synchronously and the assertion is purely on the widget TYPE in the tree.
import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';

import 'package:meept_ui/core/gui_section.dart' show GuiSection;
import 'package:meept_ui/features/home/section_content.dart';
import 'package:meept_ui/features/overwatch/overwatch_tab.dart';

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();

  testWidgets('SectionContent routes GuiSection.overwatch to OverwatchTab', (
    tester,
  ) async {
    // Desktop-ish size so no layout overflow interferes with the type assert.
    tester.view.physicalSize = const Size(1200, 900);
    tester.view.devicePixelRatio = 1.0;
    addTearDown(tester.view.reset);

    await tester.pumpWidget(
      const ProviderScope(
        child: MaterialApp(home: SectionContent(section: GuiSection.overwatch)),
      ),
    );
    await tester.pump();

    expect(find.byType(OverwatchTab), findsOneWidget);
  });
}
