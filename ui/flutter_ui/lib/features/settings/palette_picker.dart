// Colour picker popup for the palette editor dialog (contract C2).
//
// Simple HSV sliders (hue 0-359.9, saturation 0-1, value 0-1) plus a preview
// swatch and a hex field kept in sync with the sliders. No extra packages:
// plain Material Slider + a TextField. Returns the chosen `#RRGGBB` hex in
// upper case, or null when cancelled.

import 'package:flutter/material.dart';

import '../../theme/app_palette.dart';
import '../../theme/colors.dart';

final RegExp _hexRe = RegExp(r'^#?([0-9a-fA-F]{3}|[0-9a-fA-F]{6})$');
const double _hueMax = 359.9;

/// Parse a hex string into an opaque [Color], or null when malformed.
///
/// Accepts an optional leading `#` and either 3 or 6 hex digits; 3-digit
/// shorthand (`#f60`) expands to 6 digits (`#FF6600`).
Color? parseHexColor(String hex) {
  final match = _hexRe.firstMatch(hex);
  if (match == null) return null;
  final digits = match.group(1)!;
  final expanded = digits.length == 3
      ? digits.split('').map((c) => '$c$c').join()
      : digits;
  return Color(int.parse(expanded, radix: 16) | 0xFF000000);
}

/// Format a [Color] as an upper-case `#RRGGBB` string.
String formatHexColor(Color color) {
  final rgb = color.toARGB32() & 0xFFFFFF;
  return '#${rgb.toRadixString(16).padLeft(6, '0').toUpperCase()}';
}

/// Opens the colour picker popup for [role], seeded from [initialHex].
/// Resolves to the chosen `#RRGGBB` hex or null on cancel.
Future<String?> showPaletteColorPicker(
  BuildContext context, {
  required String role,
  required String initialHex,
}) {
  return showDialog<String>(
    context: context,
    builder: (_) => _PalettePickerDialog(role: role, initialHex: initialHex),
  );
}

class _PalettePickerDialog extends StatefulWidget {
  const _PalettePickerDialog({required this.role, required this.initialHex});

  final String role;
  final String initialHex;

  @override
  State<_PalettePickerDialog> createState() => _PalettePickerDialogState();
}

class _PalettePickerDialogState extends State<_PalettePickerDialog> {
  late HSVColor _hsv;
  late final TextEditingController _hexController;
  double _lastHue = 0;

  @override
  void initState() {
    super.initState();
    final seed =
        parseHexColor(widget.initialHex) ?? CyberpunkColors.active.background;
    _hsv = HSVColor.fromColor(seed);
    if (_hsv.saturation > 0) _lastHue = _hsv.hue;
    _hexController = TextEditingController(text: formatHexColor(seed));
  }

  @override
  void dispose() {
    _hexController.dispose();
    super.dispose();
  }

  void _setHsv(HSVColor next) {
    setState(() {
      _hsv = next;
      if (next.saturation > 0) _lastHue = next.hue;
      _hexController.text = formatHexColor(next.toColor());
    });
  }

  void _onHexChanged(String text) {
    final parsed = parseHexColor(text.trim());
    if (parsed == null) return;
    var next = HSVColor.fromColor(parsed);
    if (next.saturation == 0) {
      // Greys have no hue; keep the last hue the user picked so re-saturating
      // returns to it instead of snapping to 0.
      next = next.withHue(_lastHue);
    } else {
      _lastHue = next.hue;
    }
    setState(() => _hsv = next);
  }

  @override
  Widget build(BuildContext context) {
    final current = _hsv.toColor();
    final applied = parseHexColor(_hexController.text.trim());
    final hexValid = applied != null;
    final p = CyberpunkColors.active;
    return Dialog(
      backgroundColor: p.surface,
      shape: RoundedRectangleBorder(
        borderRadius: BorderRadius.circular(8),
        side: BorderSide(color: p.border),
      ),
      child: Container(
        key: ValueKey('palette-role-picker-${widget.role}'),
        width: 320,
        padding: const EdgeInsets.all(16),
        child: Column(
          mainAxisSize: MainAxisSize.min,
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            Text(
              'pick ${widget.role}',
              style: TextStyle(fontSize: 13, color: p.textPrimary),
            ),
            const SizedBox(height: 10),
            Container(
              height: 44,
              decoration: BoxDecoration(
                color: current,
                border: Border.all(color: p.border),
                borderRadius: BorderRadius.circular(4),
              ),
            ),
            const SizedBox(height: 10),
            _sliderRow('hue', 'palette-picker-hue', _hsv.hue, 0, _hueMax, (v) {
              _lastHue = v;
              _setHsv(_hsv.withHue(v));
            }, p),
            _sliderRow(
              'saturation',
              'palette-picker-sat',
              _hsv.saturation,
              0,
              1,
              (v) => _setHsv(_hsv.withSaturation(v)),
              p,
            ),
            _sliderRow(
              'value',
              'palette-picker-val',
              _hsv.value,
              0,
              1,
              (v) => _setHsv(_hsv.withValue(v)),
              p,
            ),
            const SizedBox(height: 6),
            TextField(
              controller: _hexController,
              style: TextStyle(
                fontSize: 12,
                color: p.textPrimary,
                fontFamily: 'monospace',
              ),
              decoration: const InputDecoration(
                isDense: true,
                border: OutlineInputBorder(),
                labelText: 'hex',
              ),
              onChanged: _onHexChanged,
            ),
            const SizedBox(height: 12),
            Row(
              mainAxisAlignment: MainAxisAlignment.end,
              children: [
                TextButton(
                  onPressed: () => Navigator.of(context).pop(),
                  child: const Text('cancel'),
                ),
                const SizedBox(width: 8),
                FilledButton(
                  onPressed: hexValid
                      ? () => Navigator.of(context).pop(formatHexColor(applied))
                      : null,
                  child: const Text('apply'),
                ),
              ],
            ),
          ],
        ),
      ),
    );
  }

  Widget _sliderRow(
    String label,
    String keyName,
    double value,
    double min,
    double max,
    ValueChanged<double> onChanged,
    AppPalette p,
  ) {
    return Row(
      children: [
        SizedBox(
          width: 62,
          child: Text(
            label,
            style: TextStyle(fontSize: 10, color: p.textMuted),
          ),
        ),
        Expanded(
          child: Slider(
            key: ValueKey(keyName),
            value: value.clamp(min, max),
            min: min,
            max: max,
            onChanged: onChanged,
          ),
        ),
      ],
    );
  }
}
