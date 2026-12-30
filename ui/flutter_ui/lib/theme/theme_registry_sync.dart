// Web user-theme registry sync.
//
// The desktop build reads user variants from `~/.meept/theme.json5`; the web
// build has no file system, so the daemon owns user themes (`GET/POST
// /api/v1/themes`). On web startup the shell folds what the daemon has into
// the palette registry so saved variants resolve and appear in the palette
// dropdown. Best-effort: a failure never blocks the UI.

import 'package:flutter/foundation.dart' show debugPrint;

import '../services/sdk_client.dart';
import 'user_tokens.dart';

/// Fetch the daemon's user palette variants and merge them into
/// [mergedTokensData] via [mergeUserVariants]. Returns true when at least one
/// variant was handed to the merge, false when the list was empty or the
/// fetch failed (errors are swallowed with a debugPrint).
///
/// [onMerged] runs after a non-empty merge so callers can bump
/// `paletteRevisionProvider` and re-activate the current theme name.
Future<bool> syncUserThemesFromDaemon(
  SdkApiClient client, {
  required void Function() onMerged,
}) async {
  try {
    final variants = await client.listUserThemes();
    if (variants.isEmpty) return false;
    mergeUserVariants(variants);
    onMerged();
    return true;
  } catch (e) {
    debugPrint('[theme] daemon user theme sync failed: $e');
    return false;
  }
}
