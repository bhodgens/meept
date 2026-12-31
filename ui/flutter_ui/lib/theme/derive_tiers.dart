/// Derived neutral tiers (master C3) — Dart mirror of `theme.DeriveTier`.
///
///   dim        = mix(textMuted, surface, 0.55)
///   ruleStrong = mix(border, surfaceAlt, 0.50)
///
/// mix(a, b, t) is per channel round(a*t + b*(1-t)) clamped 0..255, rendered
/// as upper-case #RRGGBB. Any other role, or a palette missing a source role,
/// returns null.
library;

/// The closed set of derivable neutral tiers: role -> (sourceA, sourceB, t).
const Map<String, (String, String, double)> _tierSources = {
  'dim': ('textMuted', 'surface', 0.55),
  'ruleStrong': ('border', 'surfaceAlt', 0.50),
};

final RegExp _hexRe = RegExp(r'^#[0-9A-Fa-f]{6}$');

/// Returns the derived neutral tier hex (#RRGGBB, upper-case) for [role] from
/// [roles], or null when [role] is not a derived tier, a source role is
/// missing, or a source value is not a #RRGGBB hex string.
String? deriveTier(String role, Map<String, String> roles) {
  final spec = _tierSources[role];
  if (spec == null) return null;
  final aHex = roles[spec.$1];
  final bHex = roles[spec.$2];
  if (aHex == null || bHex == null) return null;
  final a = _parseHexChannels(aHex);
  final b = _parseHexChannels(bHex);
  if (a == null || b == null) return null;
  final t = spec.$3;
  final r = _mixChannel(a[0], b[0], t);
  final g = _mixChannel(a[1], b[1], t);
  final bl = _mixChannel(a[2], b[2], t);
  return '#${_hex2(r)}${_hex2(g)}${_hex2(bl)}';
}

/// Splits a #RRGGBB string into its three 0..255 channels, or null when the
/// string is not a #RRGGBB hex value.
List<int>? _parseHexChannels(String hex) {
  if (!_hexRe.hasMatch(hex)) return null;
  final v = int.parse(hex.substring(1), radix: 16);
  return <int>[(v >> 16) & 0xFF, (v >> 8) & 0xFF, v & 0xFF];
}

/// Blends two channels at weight [t] for [a] and (1 - t) for [b], rounded
/// half away from zero and clamped to 0..255.
int _mixChannel(int a, int b, double t) =>
    (a * t + b * (1 - t)).round().clamp(0, 255).toInt();

String _hex2(int v) => v.toRadixString(16).padLeft(2, '0').toUpperCase();
