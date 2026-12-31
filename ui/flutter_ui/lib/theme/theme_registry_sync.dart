// Web user-theme registry sync.
//
// The desktop build reads user variants from `~/.meept/theme.json5`; the web
// build has no file system, so the daemon owns user themes (`GET/POST
// /api/v1/themes`). On web startup the shell folds what the daemon has into
// the palette registry so saved variants resolve and appear in the palette
// dropdown. Best-effort: a failure never blocks the UI.
//
// IMPORTANT (reload-loop guard 2026-12-30): [onMerged] fires ONLY when the
// merge actually changed the registry. Callers bump `paletteRevisionProvider`
// in [onMerged], and a revision bump re-inflates the palette-live subtree
// (which re-mounts the shell and would re-run this sync) — calling [onMerged]
// for an unchanged re-merge looped the web app forever.

import 'package:flutter/foundation.dart' show debugPrint;

import '../services/sdk_client.dart';
import 'user_tokens.dart';

bool _sameRegistry(
  Map<String, Map<String, String>> a,
  Map<String, Map<String, String>> b,
) {
  if (a.length != b.length) return false;
  for (final entry in a.entries) {
    final other = b[entry.key];
    if (other == null) return false;
    if (other.length != entry.value.length) return false;
    for (final role in entry.value.entries) {
      if (other[role.key] != role.value) return false;
    }
  }
  return true;
}

/// Fetch the daemon's user palette variants and merge them into
/// [mergedTokensData] via [mergeUserVariants].
///
/// Returns true when the merge changed the registry. [onMerged] runs only in
/// that case, so callers can bump `paletteRevisionProvider` and re-activate
/// the current theme name without an unchanged re-merge causing a rebuild
/// loop. Errors are swallowed with a debugPrint and [onFailed] fires so the
/// caller can clear its once-guard and retry once the daemon is reachable.
Future<bool> syncUserThemesFromDaemon(
  SdkApiClient client, {
  required void Function() onMerged,
  void Function()? onFailed,
}) async {
  try {
    final variants = await client.listUserThemes();
    if (variants.isEmpty) return false;
    final before = <String, Map<String, String>>{
      for (final entry in mergedTokensData.entries)
        entry.key: Map<String, String>.of(entry.value),
    };
    mergeUserVariants(variants);
    if (_sameRegistry(before, mergedTokensData)) return false;
    onMerged();
    return true;
  } catch (e) {
    debugPrint('[theme] daemon user theme sync failed: $e');
    onFailed?.call();
    return false;
  }
}
