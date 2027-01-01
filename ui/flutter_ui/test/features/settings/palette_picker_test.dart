// R10 (00T gate, plan 20261231-rail-shell-theme-parity, master.md C8):
// colour picker hex parsing and hue preservation.
//
// Pins:
//   - T4: parseHexColor('FF6600'), ('#ff6600') and ('#f60') all return
//     Color(0xFFFF6600); malformed input still returns null.
//   - formatHexColor round-trips upper-case 6-digit `#RRGGBB`.
//   - Through the picker widget: a grey hex edit does not reset the hue, and
//     re-saturating returns the preserved hue; the hue slider stays below 360.
//
// RED until leaf 04-picker-hex-input changes palette_picker.dart.

import 'package:material_ui/material_ui.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:meept_ui/features/settings/palette_picker.dart';

Future<void> _openPicker(
  WidgetTester tester, {
  String role = 'primary',
  String initialHex = '#FF6600',
}) async {
  await tester.pumpWidget(
    MaterialApp(
      home: Scaffold(
        body: Builder(
          builder: (context) => Center(
            child: ElevatedButton(
              key: const ValueKey('open-picker'),
              onPressed: () => showPaletteColorPicker(
                context,
                role: role,
                initialHex: initialHex,
              ),
              child: const Text('open'),
            ),
          ),
        ),
      ),
    ),
  );
  await tester.pumpAndSettle();
  await tester.tap(find.byKey(const ValueKey('open-picker')));
  await tester.pumpAndSettle();
}

Slider _slider(WidgetTester tester, String key) =>
    tester.widget<Slider>(find.byKey(ValueKey(key)));

void main() {
  // T4: optional '#' and 3- or 6-digit hex.
  test('parseHexColor accepts FF6600, #ff6600 and #f60', () {
    expect(parseHexColor('FF6600'), const Color(0xFFFF6600));
    expect(parseHexColor('#ff6600'), const Color(0xFFFF6600));
    expect(parseHexColor('#f60'), const Color(0xFFFF6600));
  });

  test('parseHexColor rejects malformed input', () {
    expect(parseHexColor('zzzzzz'), isNull);
    expect(parseHexColor('#12345'), isNull);
    expect(parseHexColor(''), isNull);
  });

  test('formatHexColor round-trips upper-case 6 digits', () {
    expect(formatHexColor(const Color(0xFFFF6600)), '#FF6600');
    expect(formatHexColor(const Color(0xFF0A0B0C)), '#0A0B0C');
    for (final hex in ['#FF6600', '#00FFAA', '#0E0E10', '#000000', '#FFFFFF']) {
      final color = parseHexColor(hex);
      expect(color, isNotNull, reason: 'parseHexColor("$hex")');
      final formatted = formatHexColor(color!);
      expect(formatted, hex);
      expect(formatted, matches(RegExp(r'^#[0-9A-F]{6}$')));
    }
  });

  testWidgets('a grey hex edit keeps the picker hue', (tester) async {
    await _openPicker(tester);

    // Drive the hue slider to 200.
    _slider(tester, 'palette-picker-hue').onChanged!(200);
    await tester.pump();
    expect(_slider(tester, 'palette-picker-hue').value, closeTo(200, 0.5));

    // Enter a neutral grey: hue is undefined for greys, so the picker must
    // keep the previous hue (200) instead of resetting it to 0.
    final field = find.byType(TextField);
    expect(field, findsOneWidget);
    await tester.enterText(field, '#808080');
    await tester.pump();

    expect(
      _slider(tester, 'palette-picker-hue').value,
      closeTo(200, 0.5),
      reason: 'a grey hex edit must not reset the preserved hue to 0',
    );

    // Re-saturating returns the preserved hue.
    _slider(tester, 'palette-picker-sat').onChanged!(1.0);
    await tester.pump();
    final hexText = tester
        .widget<TextField>(find.byType(TextField))
        .controller!
        .text;
    final parsed = parseHexColor(hexText);
    expect(
      parsed,
      isNotNull,
      reason:
          'picker hex field must hold valid hex after re-saturating, got '
          '"$hexText"',
    );
    expect(
      HSVColor.fromColor(parsed!).hue,
      closeTo(200, 5),
      reason: 're-saturating must return hue 200, got "$hexText"',
    );
  });

  testWidgets('hue slider range stays below 360', (tester) async {
    await _openPicker(tester);
    final hue = _slider(tester, 'palette-picker-hue');
    expect(hue.max, lessThan(360));
    expect(hue.max, greaterThanOrEqualTo(359));
  });
}
