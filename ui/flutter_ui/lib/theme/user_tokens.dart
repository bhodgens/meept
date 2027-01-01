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
// JSON5 decision: the user file is parsed with the shared tolerant decoder
// (`lib/core/json5_ish.dart`, the same one the settings editors and the client
// config loader use), so comments, trailing commas, unquoted keys and
// single-quoted strings are accepted exactly like the Go/TUI side (`hujson`).
// Documented in docs (leaf 05).
//
// NATIVE-ONLY I/O: `dart:io` is touched only behind `kIsWeb` guards, the
// same pattern as services/daemon_cert_pinner.dart (web builds have no
// user theme file: silent no-op).
library user_tokens;

import 'dart:convert';
import 'dart:io' show Directory, File, FileSystemException, Platform, Process;

import 'package:flutter/foundation.dart' show kIsWeb, debugPrint;

import '../core/json5_ish.dart' show decodeJson5Object;
import '../core/platform/platform_target.dart' show isIosPlatform;
import 'contrast.dart';
import 'tokens_data.dart';

/// C6 variant-name rule (same regex as theme/user.go on the Go side).
final RegExp _variantNameRe = RegExp(r'^[a-z0-9][a-z0-9-]{0,31}$');

/// `#RRGGBB` — the only hex form AppPalette._hex can parse.
final RegExp _hexValueRe = RegExp(r'^#[0-9a-fA-F]{6}$');

/// The 19 frozen palette role names in `theme/tokens.json5` order
/// (contract C1). Mirrors `kTokensData['meept']`'s key order; the gate test
/// pins the two together.
const List<String> kPaletteRoles = <String>[
  'primary',
  'primaryBright',
  'primaryDark',
  'primaryGlow',
  'accent',
  'secondary',
  'success',
  'warning',
  'error',
  'info',
  'background',
  'surface',
  'surfaceAlt',
  'border',
  'textPrimary',
  'textMuted',
  'terminalGreen',
  'terminalAmber',
  'backgroundTint',
];

/// The frozen role set a user variant must define exactly.
final Set<String> _frozenRoles = kPaletteRoles.toSet();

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

  if (raw.trim().isEmpty) return; // empty file = silent no-op (C6)

  final Map<String, dynamic> decoded;
  try {
    decoded = decodeJson5Object(raw);
  } on FormatException catch (e) {
    debugPrint(
      '[theme] user theme.json5 is not valid JSON5: $e '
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

/// Merge [variants] into [mergedTokensData] with the same validation rules
/// as [loadUserTokens]: variant name regex, exactly the 19 frozen roles and
/// `#RRGGBB` hex values. Valid variants replace an existing entry of the same
/// name; invalid variants are skipped with a debugPrint. Never throws and
/// never clears the built-ins or previously merged variants (used by the web
/// registry sync, which folds `/api/v1/themes` into the registry).
void mergeUserVariants(Map<String, Map<String, String>> variants) {
  try {
    final merged = Map<String, Map<String, String>>.of(_merged);
    for (final entry in variants.entries) {
      final name = entry.key;
      if (!_variantNameRe.hasMatch(name)) {
        debugPrint(
          '[theme] daemon variant "$name" rejected: name violates '
          '^[a-z0-9][a-z0-9-]{0,31}\$ — skipped',
        );
        continue;
      }
      final roles = entry.value;
      if (roles.length != _frozenRoles.length ||
          !roles.keys.every(_frozenRoles.contains)) {
        debugPrint(
          '[theme] daemon variant "$name" skipped: role set must be '
          'exactly the ${_frozenRoles.length} frozen roles',
        );
        continue;
      }
      final hexes = <String, String>{};
      String? badRole;
      for (final role in roles.entries) {
        final value = role.value;
        if (!_hexValueRe.hasMatch(value)) {
          badRole = role.key;
          break;
        }
        hexes[role.key] = value;
      }
      if (badRole != null) {
        debugPrint(
          '[theme] daemon variant "$name" skipped: role "$badRole" is '
          'not a #RRGGBB hex',
        );
        continue;
      }
      final issues = contrastViolations(hexes);
      if (issues.isNotEmpty) {
        debugPrint(
          '[theme] daemon variant "$name" has low-contrast pairs (merged '
          'anyway per C6; contrast is advisory): '
          '${issues.map((v) => v.toString()).join(', ')}',
        );
      }
      if (kTokensData.containsKey(name)) {
        debugPrint(
          '[theme] daemon variant "$name" overrides the built-in palette '
          'of the same name',
        );
      }
      merged[name] = hexes;
    }
    _merged = merged;
  } catch (e) {
    debugPrint('[theme] mergeUserVariants failed: $e');
  }
}

/// Outcome of [saveUserThemeVariant] (contract C1).
enum PaletteSaveStatus {
  saved,
  unsupportedWeb,
  invalidName,
  invalidRoles,
  ioError,
  existingUnparseable,
}

/// Validate [roles] against the C1 rules — keys must be exactly
/// [kPaletteRoles] and every value must match `#RRGGBB`. Returns the roles in
/// [kPaletteRoles] key order, or null when the map is invalid.
Map<String, String>? _validRoleMap(Object? roles) {
  if (roles is! Map) return null;
  if (roles.length != kPaletteRoles.length) return null;
  final out = <String, String>{};
  for (final role in kPaletteRoles) {
    final value = roles[role];
    if (value is! String || !_hexValueRe.hasMatch(value)) return null;
    out[role] = value;
  }
  return out;
}

/// Valid variants already present in a `theme.json5` document, keyed in file
/// order with their roles normalized to [kPaletteRoles] order. Returns null
/// when the file text itself is not a decodable JSON5 object, so callers can
/// refuse to overwrite (and silently truncate) sibling variants. Individually
/// invalid variant entries inside a valid document are skipped.
Map<String, Map<String, String>>? _tryParseValidVariants(String raw) {
  if (raw.trim().isEmpty) return <String, Map<String, String>>{};
  final Map<String, dynamic> decoded;
  try {
    decoded = decodeJson5Object(raw);
  } on FormatException catch (e) {
    debugPrint('[theme] existing theme.json5 is not valid JSON5: $e');
    return null;
  }
  final out = <String, Map<String, String>>{};
  for (final entry in decoded.entries) {
    if (!_variantNameRe.hasMatch(entry.key)) continue;
    final roles = _validRoleMap(entry.value);
    if (roles == null) continue;
    out[entry.key] = roles;
  }
  return out;
}

/// Best-effort POSIX mode set for a directory we just created (C1: 0700).
/// Skipped on Windows and iOS: there is no chmod binary to run on iOS.
void _chmodDirBestEffort(String path, String mode) {
  if (Platform.isWindows || isIosPlatform) return;
  try {
    Process.runSync('chmod', <String>[mode, path]);
  } catch (e) {
    debugPrint('[theme] chmod $mode $path skipped: $e');
  }
}

/// Save a user palette variant into `<dir>/theme.json5` (contract C1).
///
/// Validation runs before any file IO: [name] must match the C6 variant-name
/// regex and [roles] must be exactly [kPaletteRoles] with `#RRGGBB` values.
/// Existing valid variants in the file are kept (same name replaced). The
/// write is atomic — a temp sibling is written, chmod 0600, then renamed over
/// the target — and on success the registry is reloaded so the new colours
/// are live (`resetUserTokens(); await loadUserTokens(dir);`). On web or an
/// unresolvable dir it returns [PaletteSaveStatus.unsupportedWeb] with no IO.
Future<PaletteSaveStatus> saveUserThemeVariant({
  required String name,
  required Map<String, String> roles,
  String? dir,
}) async {
  final dirPath = dir ?? defaultUserThemeDir();
  if (kIsWeb || dirPath.isEmpty) return PaletteSaveStatus.unsupportedWeb;
  if (!_variantNameRe.hasMatch(name)) return PaletteSaveStatus.invalidName;
  final validated = _validRoleMap(roles);
  if (validated == null) return PaletteSaveStatus.invalidRoles;

  final directory = Directory(dirPath);
  final target = File(directory.uri.resolve('theme.json5').toFilePath());
  final tmp = File('${target.path}.tmp');
  try {
    final existed = await directory.exists();
    try {
      await directory.create(recursive: true);
    } catch (e) {
      debugPrint('[theme] cannot create theme dir $dirPath: $e');
      return PaletteSaveStatus.ioError;
    }
    if (!existed) _chmodDirBestEffort(dirPath, '700');

    // Merge with the valid variants already on disk (same name replaced).
    // A file that cannot be decoded is never overwritten: rewriting it from
    // an empty map would silently delete every sibling user variant.
    final merged = <String, Map<String, String>>{};
    if (await target.exists()) {
      final existing = _tryParseValidVariants(await target.readAsString());
      if (existing == null) {
        debugPrint(
          '[theme] refusing to overwrite unparseable theme.json5 in $dirPath',
        );
        return PaletteSaveStatus.existingUnparseable;
      }
      merged.addAll(existing);
    }
    merged[name] = validated;

    final serialized =
        '${const JsonEncoder.withIndent('  ').convert(merged)}\n';
    await tmp.writeAsString(serialized, flush: true);
    if (!Platform.isWindows && !isIosPlatform) {
      final chmod = await Process.run('chmod', <String>['600', tmp.path]);
      if (chmod.exitCode != 0) {
        throw FileSystemException(
          'chmod 600 failed: ${chmod.stderr.toString().trim()}',
          tmp.path,
        );
      }
    }
    await tmp.rename(target.path);
  } catch (e) {
    debugPrint('[theme] saving user variant "$name" in $dirPath failed: $e');
    try {
      if (await tmp.exists()) await tmp.delete();
    } catch (_) {
      // best-effort cleanup of the temp sibling
    }
    return PaletteSaveStatus.ioError;
  }

  resetUserTokens();
  await loadUserTokens(dirPath);
  return PaletteSaveStatus.saved;
}
