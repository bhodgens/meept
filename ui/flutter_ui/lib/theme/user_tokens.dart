// User theme file merge (contract C6, Dart side) — plan 20261219-theme-variants
// leaf 08. Folds `~/.meept/theme.json5` into the palette registry so both
// clients expose the same arbitrary-theme capability (R4).
//
// Merge rules are byte-identical to Go leaf 07 (master.md C6):
//   * variant name must match ^[a-z0-9][a-z0-9-]{0,31}$
//   * role set must equal the built-in frozen role set exactly (19 roles
//     incl. backgroundTint) and every value must be a #RRGGBB hex
//   * name collision with a built-in variant -> USER FILE WINS (warn logged)
//   * invalid / incomplete variant -> skipped with a warn, others survive
//   * file absent / empty / malformed -> silent no-op, built-ins only,
//     never fatal
//
// JSON5 decision (pinned by the leaf): Dart has no json5 dependency and we
// do NOT add one. The user file path accepts plain JSON with `//` line
// comments stripped by hand — the stripper is string-aware so comment
// markers inside values (e.g. a name containing "//") never corrupt the
// document. Documented in docs (leaf 05).
//
// NATIVE-ONLY I/O: `dart:io` is touched only behind `kIsWeb` guards, the
// same pattern as services/daemon_cert_pinner.dart (web builds have no
// user theme file: silent no-op).
library user_tokens;

import 'dart:convert';
import 'dart:io' show Directory, File, Platform;

import 'package:flutter/foundation.dart' show kIsWeb, debugPrint;

import 'contrast.dart';
import 'tokens_data.dart';

/// C6 variant-name rule (same regex as theme/user.go on the Go side).
final RegExp _variantNameRe = RegExp(r'^[a-z0-9][a-z0-9-]{0,31}$');

/// `#RRGGBB` — the only hex form AppPalette._hex can parse.
final RegExp _hexValueRe = RegExp(r'^#[0-9a-fA-F]{6}$');

/// The frozen role set a user variant must define exactly. Derived from the
/// built-in mirror so it tracks role-set growth (19 after leaf 01 added
/// backgroundTint) without a second hand-maintained list.
final Set<String> _frozenRoles = {
  for (final roles in kTokensData.values) ...roles.keys,
};

/// Fresh deep copy of the built-in mirror. `kTokensData` is const and is
/// never mutated; all merging happens against copies.
Map<String, Map<String, String>> _builtinCopy() => {
  for (final entry in kTokensData.entries)
    entry.key: Map<String, String>.of(entry.value),
};

/// Mutable merged snapshot: built-ins folded with the last loaded user file.
/// [AppPalette] resolves through [mergedTokensData] instead of raw
/// kTokensData so user variants join the registry at this seam.
Map<String, Map<String, String>> _merged = _builtinCopy();

/// Built-in variants merged with valid user-file variants (C6). Identical to
/// the built-in mirror when no user file has been loaded (zero-diff no-op).
Map<String, Map<String, String>> get mergedTokensData => _merged;

/// Restore the merged view to built-ins only. Used by `loadUserTokens` at
/// the start of every load and by tests for isolation; production startup
/// relies on the initial built-ins-only state until [loadUserTokens] runs.
void resetUserTokens() {
  _merged = _builtinCopy();
}

/// Directory that holds meept's per-user config files: `$MEEPT_HOME` when
/// set, else `$HOME/.meept` (internal/config/home.go parity — the same
/// resolution daemon_cert_pinner.dart uses). Returns '' when unresolvable
/// (web, or neither env var set), which [loadUserTokens] treats as absent.
String defaultUserThemeDir() {
  if (kIsWeb) return '';
  final meeptHome = Platform.environment['MEEPT_HOME'];
  if (meeptHome != null && meeptHome.isNotEmpty) return meeptHome;
  final home =
      Platform.environment['HOME'] ?? Platform.environment['USERPROFILE'];
  if (home == null || home.isEmpty) return '';
  return '$home/.meept';
}

/// Read and merge `<dir>/theme.json5` into [mergedTokensData] (C6).
///
/// [dir] is injectable so tests never touch the real ~/.meept. Never throws:
/// an absent, empty, unreadable, or malformed file leaves the registry at
/// the built-in mirror (silent no-op); invalid variants are skipped with a
/// warning while valid siblings survive.
Future<void> loadUserTokens(String dir) async {
  resetUserTokens();
  if (kIsWeb || dir.isEmpty) return; // web / unresolvable dir: silent no-op

  String raw;
  try {
    final file = File(Directory(dir).uri.resolve('theme.json5').toFilePath());
    if (!await file.exists()) return; // absent = silent no-op (C6)
    raw = await file.readAsString();
  } catch (e) {
    // Unreadable (permissions, sandbox): degrade to built-ins, never fatal.
    debugPrint(
      '[theme] user theme.json5 unreadable in $dir: $e '
      '— keeping built-ins only',
    );
    return;
  }

  final stripped = _stripLineComments(raw).trim();
  if (stripped.isEmpty) return; // empty file = silent no-op (C6)

  Object? decoded;
  try {
    decoded = jsonDecode(stripped);
  } on FormatException catch (e) {
    debugPrint(
      '[theme] user theme.json5 is not valid JSON: $e '
      '— keeping built-ins only',
    );
    return;
  }
  if (decoded is! Map<String, dynamic>) {
    debugPrint(
      '[theme] user theme.json5 must be a variant map '
      '— keeping built-ins only',
    );
    return;
  }

  final merged = _builtinCopy();
  for (final entry in decoded.entries) {
    final name = entry.key;
    if (!_variantNameRe.hasMatch(name)) {
      debugPrint(
        '[theme] user variant "$name" rejected: name violates '
        '^[a-z0-9][a-z0-9-]{0,31}\$ — skipped',
      );
      continue;
    }
    final roles = entry.value;
    if (roles is! Map<String, dynamic>) {
      debugPrint('[theme] user variant "$name" skipped: role map expected');
      continue;
    }
    // NOTE: Dart Set == is identity, not value equality — compare via
    // length + contains instead of `roles.keys.toSet() != _frozenRoles`.
    if (roles.length != _frozenRoles.length ||
        !roles.keys.every(_frozenRoles.contains)) {
      debugPrint(
        '[theme] user variant "$name" skipped: role set must be '
        'exactly the ${_frozenRoles.length} frozen roles',
      );
      continue;
    }
    final hexes = <String, String>{};
    String? badRole;
    for (final role in roles.entries) {
      final value = role.value;
      if (value is! String || !_hexValueRe.hasMatch(value)) {
        badRole = role.key;
        break;
      }
      hexes[role.key] = value;
    }
    if (badRole != null) {
      debugPrint(
        '[theme] user variant "$name" skipped: role "$badRole" is '
        'not a #RRGGBB hex',
      );
      continue;
    }
    // UX-3 (2026-12-28): contrast is validated against the same AA floors the
    // built-in gate uses (lib/theme/contrast.dart): textPrimary/textMuted/
    // error/secondary/warning/primary 4.5:1 and accent/success/info 3.0:1 on
    // background/surface/surfaceAlt. Policy: ADVISORY — a low-contrast user
    // variant is still merged (C6 keeps user-file-wins merge semantics and
    // the pinned user-theme gate), but every shortfall is logged loudly so
    // an unreadable theme.json5 entry is visible instead of silent.
    final issues = contrastViolations(hexes);
    if (issues.isNotEmpty) {
      debugPrint(
        '[theme] user variant "$name" has low-contrast pairs (merged '
        'anyway per C6; contrast is advisory): '
        '${issues.map((v) => v.toString()).join(', ')}',
      );
    }
    if (kTokensData.containsKey(name)) {
      // C6: collision with a built-in name — the user file wins, logged.
      debugPrint(
        '[theme] user variant "$name" overrides the built-in '
        'palette of the same name',
      );
    }
    merged[name] = hexes;
  }
  _merged = merged;
}

/// Remove `//` line comments outside JSON string literals. String-aware:
/// a `//` inside a quoted value (e.g. a variant name "u//rl") is data, not
/// a comment, and must survive verbatim so hex values are never corrupted.
String _stripLineComments(String src) {
  final out = StringBuffer();
  var inString = false;
  var escaped = false;
  for (var i = 0; i < src.length; i++) {
    final ch = src[i];
    if (inString) {
      out.write(ch);
      if (escaped) {
        escaped = false;
      } else if (ch == r'\') {
        escaped = true;
      } else if (ch == '"') {
        inString = false;
      }
      continue;
    }
    if (ch == '"') {
      inString = true;
      out.write(ch);
      continue;
    }
    if (ch == '/' && i + 1 < src.length && src[i + 1] == '/') {
      final nl = src.indexOf('\n', i);
      if (nl == -1) break; // comment runs to end of document
      i = nl - 1; // for-loop i++ lands on the newline itself, which is kept
      continue;
    }
    out.write(ch);
  }
  return out.toString();
}
