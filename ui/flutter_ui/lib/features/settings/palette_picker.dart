// Colour picker popup for the palette editor dialog (contract C2).
//
// Simple HSV sliders (hue 0-359.9, saturation 0-1, value 0-1) plus a preview
// swatch and a hex field kept in sync with the sliders. No extra packages:
// plain Material Slider + a TextField. Returns the chosen `#RRGGBB` hex in
// upper case, or null when cancelled.

import 'package:material_ui/material_ui.dart';

import '../../theme/app_palette.dart';
import '../../theme/colors.dart';

final RegExp _hexRe = RegExp(r'^[0-9a-fA-F]{6}$');
final RegExp _shortHexRe = RegExp(r'^[0-9a-fA-F]{3}$');
const double _hueMax = 359.9;

/// Normalise user-typed hex input to upper-case `#RRGGBB` (D-09).
///
/// Trims whitespace, accepts an optional leading `#`, and expands a 3-digit
/// shorthand (`#fff` / `fff` -> `#FFFFFF`). Returns null when the input is
/// not a 3- or 6-digit hex colour.
String? normalizeHexInput(String input) {
  var value = input.trim();
  if (value.startsWith('#')) value = value.substring(1);
  if (_shortHexRe.hasMatch(value)) {
    value = value.split('').map((c) => '$c$c').join();
  } else if (!_hexRe.hasMatch(value)) {
    return null;
  }
  return '#${value.toUpperCase()}';
}

/// Parse a `#RRGGBB` (or tolerantly normalised) string into an opaque
/// [Color], or null when malformed.
Color? parseHexColor(String hex) {
  final normalized = normalizeHexInput(hex);
  if (normalized == null) return null;
  return Color(int.parse(normalized.substring(1), radix: 16) | 0xFF000000);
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

  bool _isGrey(Color color) {
    final rgb = color.toARGB32() & 0xFFFFFF;
    final r = (rgb >> 16) & 0xFF;
    final g = (rgb >> 8) & 0xFF;
    final b = rgb & 0xFF;
    return r == g && g == b;
  }

  void _onHexChanged(String text) {
    final parsed = parseHexColor(text);
    if (parsed == null) {
      setState(() {});
      return;
    }
    var next = HSVColor.fromColor(parsed);
    // Greys carry no hue: keep the last hue the user picked so entering a
    // grey shorthand does not snap the hue wheel back to 0 (D-09).
    if (_isGrey(parsed)) {
      next = HSVColor.fromAHSV(next.alpha, _lastHue, 0, next.value);
    } else {
      _lastHue = next.hue;
    }
    setState(() => _hsv = next);
  }

  @override
  Widget build(BuildContext context) {
    final current = _hsv.toColor();
    final normalizedHex = normalizeHexInput(_hexController.text);
    final hexValid = normalizedHex != null;
    final showInvalid = !hexValid && _hexController.text.trim().isNotEmpty;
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
              key: ValueKey('palette-picker-hex-${widget.role}'),
              controller: _hexController,
              style: TextStyle(
                fontSize: 12,
                color: p.textPrimary,
                fontFamily: 'monospace',
              ),
              decoration: InputDecoration(
                isDense: true,
                border: const OutlineInputBorder(),
                labelText: 'hex',
                hintText: '#RRGGBB (or #RGB)',
                errorText: showInvalid
                    ? 'use 3 or 6 hex digits, # optional'
                    : null,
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
                  key: ValueKey('palette-picker-apply-${widget.role}'),
                  onPressed: hexValid
                      ? () => Navigator.of(context).pop(normalizedHex)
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
