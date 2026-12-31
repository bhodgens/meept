import 'dart:async';

import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../core/client_config_parse.dart';
import '../services/sdk_client.dart';
import '../services/storage_service.dart';
import '../theme/palette_provider.dart';
import '../theme/user_tokens.dart' show mergedTokensData;
import 'providers.dart';

/// Builds a nested RFC 7396 merge-patch fragment from a dotted client key:
/// `'a.b' , 5` -> `{'a': {'b': 5}}`.
Map<String, dynamic> buildClientConfigPatch(String dottedKey, dynamic value) {
  final parts = dottedKey.split('.');
  var patch = <String, dynamic>{parts.last: value};
  for (var i = parts.length - 2; i >= 0; i--) {
    patch = <String, dynamic>{parts[i]: patch};
  }
  return patch;
}

/// Deep-copies JSON-like map/list trees so an optimistic edit never mutates
/// the previous state map held for rollback.
dynamic _deepCopyJson(dynamic value) {
  if (value is Map) {
    return <String, dynamic>{
      for (final entry in value.entries)
        entry.key.toString(): _deepCopyJson(entry.value),
    };
  }
  if (value is List) return value.map(_deepCopyJson).toList();
  return value;
}

/// Sets [dottedKey] to [value] in a copy of [base] (nested maps created when
/// missing). Used for the optimistic state update so the GUI reflects a change
/// before the daemon round-trip finishes.
Map<String, dynamic> applyDottedClientValue(
  Map<String, dynamic> base,
  String dottedKey,
  dynamic value,
) {
  final copy = _deepCopyJson(base) as Map<String, dynamic>;
  final parts = dottedKey.split('.');
  var node = copy;
  for (var i = 0; i < parts.length - 1; i++) {
    final next = node[parts[i]];
    if (next is Map<String, dynamic>) {
      node = next;
    } else {
      final child = <String, dynamic>{};
      node[parts[i]] = child;
      node = child;
    }
  }
  node[parts.last] = value;
  return copy;
}

/// Reads [dottedKey] from a raw config map; null when any segment is missing.
dynamic readDottedClientValue(Map<String, dynamic> config, String dottedKey) {
  dynamic node = config;
  for (final part in dottedKey.split('.')) {
    if (node is Map && node.containsKey(part)) {
      node = node[part];
    } else {
      return null;
    }
  }
  return node;
}

/// Shared client.json5 state (C2): the parsed file plus load/error flags and a
/// dotted-key reader.
class ClientConfigState {
  const ClientConfigState({
    this.loading = false,
    this.error,
    this.loadError,
    this.config = const <String, dynamic>{},
  });

  final bool loading;

  /// Last error from either a load or a write.
  final String? error;

  /// Error from the most recent [ClientConfigNotifier.load] attempt, or null
  /// when the last load succeeded. Kept separate from [error] so the settings
  /// surface can tell "could not load saved settings" (retry) apart from a
  /// refused write (row error, retry via the save bar).
  final String? loadError;
  final Map<String, dynamic> config;

  /// Reads a nested value by dotted key; returns null when any segment is
  /// missing or the path crosses a non-map node.
  dynamic read(String dottedKey) {
    dynamic node = config;
    for (final part in dottedKey.split('.')) {
      if (node is Map && node.containsKey(part)) {
        node = node[part];
      } else {
        return null;
      }
    }
    return node;
  }
}

/// One shared store for the client config (C2). `load` fetches and parses
/// `GET /api/v1/config/client`; `setValue` PATCHes a single dotted key as a
/// nested merge patch, re-reads, then syncs the live providers that mirror
/// the changed key.
class ClientConfigNotifier extends StateNotifier<ClientConfigState> {
  ClientConfigNotifier(this._ref) : super(const ClientConfigState());

  final Ref _ref;

  /// Latest desired value per dotted key for writes still in flight.
  ///
  /// A re-read that lands after a newer edit must not paint the older server
  /// value over the newer optimistic one, and a failed older write must not
  /// roll back a newer edit for the same key. Pending values are re-applied
  /// over every re-read until their own write completes.
  final Map<String, dynamic> _pending = <String, dynamic>{};

  /// Tail of the per-key outbound write queue so two PATCHes for the same key
  /// reach the daemon in the order they were made (an older, slower PATCH
  /// must never overwrite a newer value on disk).
  final Map<String, Future<void>> _writeTail = <String, Future<void>>{};

  SdkApiClient get _client => _ref.read(sdkClientProvider);

  Future<void> load() async {
    state = ClientConfigState(
      loading: true,
      error: null,
      loadError: null,
      config: state.config,
    );
    try {
      final raw = await _client.getClientConfig();
      if (!mounted) return;
      final parsed = parseClientConfig(raw);
      state = ClientConfigState(config: parsed);
      // D-02: a theme selected from the TUI/CLI (`meept config set
      // rendering.ui_theme …`) or another client must reach the live palette,
      // not just the settings dropdown. Sync it on every successful load (and
      // leave local storage untouched when the key is absent/empty).
      final theme = readDottedClientValue(parsed, 'rendering.ui_theme');
      if (theme is String && theme.isNotEmpty) {
        _syncLiveProviders('rendering.ui_theme', theme);
      }
    } catch (e) {
      if (!mounted) return;
      state = ClientConfigState(
        error: e.toString(),
        loadError: e.toString(),
        config: state.config,
      );
    }
  }

  Future<void> setValue(String dottedKey, dynamic value) async {
    final client = _client;
    final previousValue = readDottedClientValue(state.config, dottedKey);
    _pending[dottedKey] = value;
    // Optimistic apply: the GUI shows the new value at once (switches flip,
    // background image hides, palette changes) before the round-trip ends.
    state = ClientConfigState(
      config: applyDottedClientValue(state.config, dottedKey, value),
    );
    _syncLiveProviders(dottedKey, value);

    final previousTail = _writeTail[dottedKey];
    final done = Completer<void>();
    final mine = done.future;
    _writeTail[dottedKey] = mine;
    if (previousTail != null) {
      await previousTail;
    }
    // A newer edit for the same key superseded this one while it waited (or
    // the notifier was disposed); the newer write owns the round-trip.
    final superseded =
        !mounted ||
        !_pending.containsKey(dottedKey) ||
        _pending[dottedKey] != value;
    if (superseded) {
      if (!done.isCompleted) done.complete();
      if (identical(_writeTail[dottedKey], mine)) {
        _writeTail.remove(dottedKey);
      }
      return;
    }
    try {
      await client.setClientConfig(buildClientConfigPatch(dottedKey, value));
      final raw = await client.getClientConfig();
      final parsed = parseClientConfig(raw);
      if (!mounted) return;
      final isLatest =
          _pending.containsKey(dottedKey) && _pending[dottedKey] == value;
      if (isLatest) _pending.remove(dottedKey);
      // Re-apply edits still in flight so this re-read cannot visibly revert
      // a newer change that has not round-tripped yet.
      var merged = parsed;
      for (final entry in _pending.entries) {
        merged = applyDottedClientValue(merged, entry.key, entry.value);
      }
      state = ClientConfigState(config: merged);
      _syncLiveProviders(dottedKey, readDottedClientValue(merged, dottedKey));
    } catch (e) {
      // Roll back only this key's optimistic value (and only when nothing
      // newer is pending for it) so the GUI never shows a change the daemon
      // refused while leaving other in-flight edits intact.
      if (mounted) {
        final isLatest =
            _pending.containsKey(dottedKey) && _pending[dottedKey] == value;
        if (isLatest) {
          _pending.remove(dottedKey);
          final restored = applyDottedClientValue(
            state.config,
            dottedKey,
            previousValue,
          );
          state = ClientConfigState(error: e.toString(), config: restored);
          _syncLiveProviders(dottedKey, previousValue);
        }
      }
      rethrow;
    } finally {
      if (!done.isCompleted) done.complete();
      if (identical(_writeTail[dottedKey], mine)) {
        _writeTail.remove(dottedKey);
      }
    }
  }

  /// Mirrors a key into the live providers the running app reads. A null
  /// [value] means the key is absent, so each branch falls back to its
  /// documented default (this is what a failed write rolls back to).
  void _syncLiveProviders(String dottedKey, dynamic value) {
    switch (dottedKey) {
      case 'rendering.markdown':
        _ref
            .read(renderingPrefsProvider.notifier)
            .setMarkdown(value is bool ? value : true);
      case 'rendering.word_wrap':
        _ref
            .read(renderingPrefsProvider.notifier)
            .setWordWrap(value is bool ? value : true);
      case 'session.auto_resume':
        _ref
            .read(renderingPrefsProvider.notifier)
            .setAutoResume(value is bool ? value : true);
      case 'rendering.time_display':
        _ref
            .read(renderingPrefsProvider.notifier)
            .setUseDeviceTimeForQuota(value == 'local');
      case 'rendering.ui_theme':
        final name = value is String && value.isNotEmpty ? value : 'meept';
        // R2-06: an unknown variant (a user variant not yet merged on web, a
        // failed /api/v1/themes, or an unparseable local theme.json5) resolves
        // to the house fallback; never persist that fallback over the stored
        // preference — only persist when the name actually resolves.
        final resolves = mergedTokensData.containsKey(name);
        // One write: the observable static layer AND the provider the theme
        // watches, so no element can be left on the previous variant.
        final palette = activatePaletteName(
          name,
          setThemeName: (n) => _ref.read(themeNameProvider.notifier).state = n,
        );
        if (resolves) {
          unawaited(StorageService.instance.setUiTheme(palette.name));
        }
      case 'chat.verbosity':
        final level = switch (value) {
          'quiet' => VerbosityLevel.quiet,
          'verbose' => VerbosityLevel.verbose,
          _ => VerbosityLevel.normal,
        };
        // The client config PATCH above already persisted the new level.
        _ref.read(verbosityProvider.notifier).setLevel(level, persist: false);
      case 'tts.enabled':
        _ignoreLiveErrors(
          _ref.read(ttsProvider.notifier).setEnabled(value is bool && value),
        );
      case 'tts.voice':
        if (value is String && value.isNotEmpty) {
          _ignoreLiveErrors(_ref.read(ttsProvider.notifier).setVoice(value));
        }
      case 'tts.behavior.interrupt_on_new_msg':
      case 'tts.behavior.queue_messages':
        final config = state.config;
        final interrupt =
            readDottedClientValue(
              config,
              'tts.behavior.interrupt_on_new_msg',
            ) ==
            true;
        final queue =
            readDottedClientValue(config, 'tts.behavior.queue_messages') ==
            true;
        _ignoreLiveErrors(
          _ref
              .read(ttsProvider.notifier)
              .setBehaviorSettings(interrupt: interrupt, queue: queue),
        );
    }
  }

  /// Fire-and-forget a live-provider sync; a platform plugin failing must not
  /// surface as an unhandled error or block the config write.
  static void _ignoreLiveErrors(Future<void> future) {
    unawaited(future.then((_) {}, onError: (Object _) {}));
  }
}

final clientConfigProvider =
    StateNotifierProvider<ClientConfigNotifier, ClientConfigState>((ref) {
      return ClientConfigNotifier(ref);
    });
