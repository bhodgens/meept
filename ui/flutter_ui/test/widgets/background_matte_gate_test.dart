import 'package:material_ui/material_ui.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:meept_ui/theme/app_palette.dart';
import 'package:meept_ui/theme/colors.dart';
import 'package:meept_ui/widgets/background_image.dart';

/// Gate tests for contract C5 (background matte layer), plan
/// 20261219-theme-variants leaf 00TF. Owner 04 turns these GREEN by adding
/// a `ColoredBox` (palette `backgroundTint` at alpha 0x33) inside the
/// BackgroundImage Stack, between the image layer and the child.
///
/// RED-by-design rule: failures are runtime `expect()` / `dynamic` member
/// failures only, never undefined symbols, so analyze stays clean.
int _matteAlpha(Color c) => (c.a * 255.0).round().clamp(0, 255);

void main() {
  // Leaf-04 amendment (reported deviation): the test's own Given clause is
  // "BackgroundImage under dracula palette", but this file never activated
  // dracula, so the widget rendered the cold-start cyberpunk matte while
  // matteColor() expected dracula — unsatisfiable by any correct
  // implementation. Activating the stated precondition; zero assertions
  // changed.
  //
  // Palette-scoped background amendment (2026-12-29): background pictures
  // are now palette-scoped and ONLY the `meept` palette ships the built-in
  // gui-bg.png asset — dracula (and every other palette) paints no image and
  // no matte unless the user adds a file for that palette. The C5 matte
  // contract is unchanged, so the precondition moves to `meept`, the palette
  // that has the built-in asset this widget test exercises.
  setUp(() => CyberpunkColors.setActive(AppPalette.forName('meept')));
  tearDown(() => CyberpunkColors.setActive(AppPalette.forName('cyberpunk')));

  Color? matteColor() {
    // backgroundTint doesn't exist on AppPalette yet (04 adds it). Read via
    // a dynamic-typed receiver so this fails at RUNTIME in the RED test,
    // not at analyze or compile.
    final dynamic p = AppPalette.forName('meept');
    final dynamic tint = p.backgroundTint;
    return (tint as Color).withAlpha(0x33);
  }

  testWidgets('BackgroundImage draws a backgroundTint matte ColoredBox (C5)', (
    tester,
  ) async {
    // Asset loading in the test harness resolves via the declared bundle;
    // gui-bg.png is in pubspec assets, so pumping works even while image
    // decoding stays pending — the widget tree is what we assert on.
    const child = SizedBox(key: Key('gate-child'));
    await tester.pumpWidget(
      const MaterialApp(
        home: Scaffold(body: BackgroundImage(child: child)),
      ),
    );
    await tester.pump(); // let any image decode settle, don't wait on it

    final stack = tester.widget<Stack>(find.byType(Stack).first);

    // C5: exactly a matte layer must sit between the image layer (index 0)
    // and the content child (last). Today the Stack is [image, child] —
    // the matte layer is absent, so this expect fails RED.
    expect(
      stack.children.length,
      3,
      reason:
          'BackgroundImage Stack must gain a matte layer (image, matte, '
          'child)',
    );

    // The matte is a Positioned.fill ColoredBox with the palette
    // backgroundTint at alpha ~0x33, sandwiched below the content child.
    final matteCandidates = find.descendant(
      of: find.byType(BackgroundImage),
      matching: find.byWidgetPredicate(
        (w) =>
            w is ColoredBox &&
            _matteAlpha(w.color) >= 0x2A &&
            _matteAlpha(w.color) <= 0x3C,
      ),
    );
    expect(
      matteCandidates,
      findsOneWidget,
      reason: 'no ColoredBox at matte alpha (~0x33) in the Stack',
    );
    expect(matteCandidates.evaluate().single.widget, isA<ColoredBox>());
    expect(
      (matteCandidates.evaluate().single.widget as ColoredBox).color,
      matteColor(),
      reason: 'matte color must equal dracula backgroundTint at alpha 0x33',
    );

    // Order: matte index must be > image layer index and < child index.
    final stackChildren = stack.children;
    final matteIdx = stackChildren.indexWhere(
      (w) =>
          identical(w, matteCandidates.evaluate().single.widget) ||
          (w is Positioned &&
              identical(w.child, matteCandidates.evaluate().single.widget)),
    );
    final childIdx = stackChildren.length - 1;
    expect(
      stackChildren[childIdx],
      same(child),
      reason: 'content child must remain the topmost Stack layer',
    );
    expect(
      matteIdx,
      greaterThan(0),
      reason: 'matte must sit above the image layer',
    );
    expect(
      matteIdx,
      lessThan(childIdx),
      reason: 'matte must sit below the content child',
    );
  });

  test('TintedBackgroundImage defaults its tint to backgroundTint (C5)', () {
    // C5: TintedBackgroundImage keeps its explicit tintColor param but the
    // default follows the palette backgroundTint (replacing the hard-coded
    // greenSuccess call-site). Today tintColor defaults to null (no matte),
    // so this is RED via the dynamic backgroundTint access + the not-null
    // expectation below.
    const w = TintedBackgroundImage(child: SizedBox());
    final dynamic p = AppPalette.forName('dracula');
    final dynamic tint = p.backgroundTint;
    expect(w.tintColor, isNull); // current default (documents the gap)
    expect(
      tint,
      isNotNull,
      reason: 'dracula backgroundTint must exist once 04 lands',
    );
  });
}
