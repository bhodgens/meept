import 'dart:async';

import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../core/client_config_parse.dart';
import '../services/sdk_client.dart';
import '../services/storage_service.dart';
import '../theme/app_palette.dart';
import '../theme/colors.dart';
import '../theme/palette_provider.dart';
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
    this.config = const <String, dynamic>{},
  });

  final bool loading;
  final String? error;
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

  SdkApiClient get _client => _ref.read(sdkClientProvider);

  Future<void> load() async {
    state = ClientConfigState(loading: true, error: null, config: state.config);
    try {
      final raw = await _client.getClientConfig();
      if (!mounted) return;
      state = ClientConfigState(config: parseClientConfig(raw));
    } catch (e) {
      if (!mounted) return;
      state = ClientConfigState(error: e.toString(), config: state.config);
    }
  }

  Future<void> setValue(String dottedKey, dynamic value) async {
    final client = _client;
    final previousConfig = state.config;
    final previousValue = readDottedClientValue(previousConfig, dottedKey);
    // Optimistic apply: the GUI shows the new value at once (switches flip,
    // background image hides, palette changes) before the round-trip ends.
    state = ClientConfigState(
      config: applyDottedClientValue(previousConfig, dottedKey, value),
    );
    _syncLiveProviders(dottedKey, value);
    try {
      await client.setClientConfig(buildClientConfigPatch(dottedKey, value));
      final raw = await client.getClientConfig();
      final parsed = parseClientConfig(raw);
      if (!mounted) return;
      state = ClientConfigState(config: parsed);
      _syncLiveProviders(dottedKey, value);
    } catch (e) {
      // Roll back the optimistic value so the GUI never shows a change the
      // daemon refused.
      if (mounted) {
        state = ClientConfigState(error: e.toString(), config: previousConfig);
        _syncLiveProviders(dottedKey, previousValue);
      }
      rethrow;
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
        final palette = AppPalette.forName(name);
        CyberpunkColors.setActive(palette);
        _ref.read(themeNameProvider.notifier).state = palette.name;
        unawaited(StorageService.instance.setUiTheme(palette.name));
      case 'chat.verbosity':
        final level = switch (value) {
          'quiet' => VerbosityLevel.quiet,
          'verbose' => VerbosityLevel.verbose,
          _ => VerbosityLevel.normal,
        };
        // The client config PATCH above already persisted the new level.
        _ref.read(verbosityProvider.notifier).setLevel(level, persist: false);
    }
  }
}

final clientConfigProvider =
    StateNotifierProvider<ClientConfigNotifier, ClientConfigState>((ref) {
      return ClientConfigNotifier(ref);
    });
