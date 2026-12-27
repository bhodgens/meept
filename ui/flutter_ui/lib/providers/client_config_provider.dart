import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../core/client_config_parse.dart';
import '../services/sdk_client.dart';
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
    try {
      await client.setClientConfig(buildClientConfigPatch(dottedKey, value));
      final raw = await client.getClientConfig();
      final parsed = parseClientConfig(raw);
      if (!mounted) return;
      state = ClientConfigState(config: parsed);
      _syncLiveProviders(dottedKey, value);
    } catch (e) {
      if (mounted) {
        state = ClientConfigState(error: e.toString(), config: state.config);
      }
      rethrow;
    }
  }

  /// Mirrors a persisted key into the live providers the running app reads.
  void _syncLiveProviders(String dottedKey, dynamic value) {
    switch (dottedKey) {
      case 'rendering.markdown':
        if (value is bool) {
          _ref.read(renderingPrefsProvider.notifier).setMarkdown(value);
        }
      case 'rendering.word_wrap':
        if (value is bool) {
          _ref.read(renderingPrefsProvider.notifier).setWordWrap(value);
        }
      case 'session.auto_resume':
        if (value is bool) {
          _ref.read(renderingPrefsProvider.notifier).setAutoResume(value);
        }
      case 'rendering.time_display':
        _ref
            .read(renderingPrefsProvider.notifier)
            .setUseDeviceTimeForQuota(value == 'local');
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
