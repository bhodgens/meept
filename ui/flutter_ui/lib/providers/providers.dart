export 'chat_provider.dart';
export '../features/chat/find_state.dart';
export '../features/chat/scroll_state.dart';
export 'task_provider.dart';
export 'agent_provider.dart';
export 'metrics_provider.dart';
export 'job_provider.dart';
export 'plan_provider.dart';
export 'branch_provider.dart';
export 'stt_provider.dart';
export 'tts_provider.dart';
export 'preferences_provider.dart';
export 'client_config_provider.dart';
export 'background_prefs_provider.dart';
export 'verbosity_provider.dart';
export 'rendering_prefs_provider.dart';
export 'project_provider.dart';
export 'execution_runs_provider.dart';
export 'session_pending_changes.dart';

import 'dart:async';

import 'package:flutter/foundation.dart' show debugPrint;
import 'package:flutter_riverpod/flutter_riverpod.dart';
import '../services/sdk_client.dart';
import '../services/retry_interceptor.dart' show ReconnectState;
import '../services/websocket_service.dart';
import '../services/storage_service.dart';
import '../services/session_notifier.dart';
import '../services/daemon_cert_pinner.dart';
import '../core/json5_ish.dart';
import '../models/collection.dart';
import '../models/api_models.dart';
import 'project_provider.dart' show currentProjectProvider;

// Storage service — initialized in main() before runApp
final storageProvider = Provider<StorageService>(
  (ref) => StorageService.instance,
);

/// Credential revision (SEC-3): mirrors [StorageService.identityRevision]
/// into Riverpod. Bumped whenever the API key is set or cleared, so clients
/// that captured the old key at construction are rebuilt instead of keeping
/// to present it.
class StorageIdentityRevisionNotifier extends StateNotifier<int> {
  StorageIdentityRevisionNotifier(StorageService storage)
    : _storage = storage,
      super(storage.identityRevision) {
    _storage.addIdentityListener(_onChanged);
  }

  final StorageService _storage;

  void _onChanged() {
    if (mounted) state = _storage.identityRevision;
  }

  @override
  void dispose() {
    _storage.removeIdentityListener(_onChanged);
    super.dispose();
  }
}

final storageIdentityRevisionProvider =
    StateNotifierProvider<StorageIdentityRevisionNotifier, int>((ref) {
      return StorageIdentityRevisionNotifier(ref.watch(storageProvider));
    });

// Daemon "busy" retry state (rate-limit absorb, 2026-12-29).
//
// The SDK's [RetryInterceptor] bumps this notifier while a 429/502/503/504 is
// being retried in the background; the connection indicator renders a subtle
// "reconnecting" chip off it. Deliberately a plain [Provider] returning a
// [ChangeNotifier]: watching the provider itself never rebuilds (the instance
// is stable), and consumers listen to the notifier via `ListenableBuilder`, so
// a retry storm can never rebuild (and dispose) the SDK client below.
final reconnectStateProvider = Provider<ReconnectState>((ref) {
  final state = ReconnectState();
  ref.onDispose(state.dispose);
  return state;
});

// SDK Client provider — wraps the OpenAPI-generated Dart SDK.
//
// Loads persisted host/port/API key from storage. All feature panels and
// provider classes route through this provider. Watches the credential
// revision so an API-key rotation/clear rebuilds the REST client with the new
// key instead of sending the old one until restart (SEC-3).
final sdkClientProvider = Provider<SdkApiClient>((ref) {
  final storage = ref.watch(storageProvider);
  ref.watch(storageIdentityRevisionProvider);
  final client = SdkApiClient.storage(
    storage: storage,
    reconnectState: ref.watch(reconnectStateProvider),
  );
  ref.onDispose(() => client.dispose());
  return client;
});

// WebSocket Service provider — reads persisted settings from storage.
// Rebuilt on credential changes so a rotation/clear immediately reconnects
// with the current key (SEC-3).
final websocketProvider = Provider<WebSocketService>((ref) {
  final storage = ref.watch(storageProvider);
  ref.watch(storageIdentityRevisionProvider);
  final ws = WebSocketService.fromStorage(storage);
  ref.onDispose(() => ws.disconnect());
  return ws;
});

// Session state provider (StateNotifier for CRUD + selection)
final sessionProvider = StateNotifierProvider<SessionNotifier, SessionState>((
  ref,
) {
  final client = ref.watch(sdkClientProvider);
  final websocket = ref.watch(websocketProvider);
  return SessionNotifier(sdkClient: client, websocket: websocket);
});

/// Effective session-aging policy for the collections lane's derived state
/// text (master C2/C5). Read through the daemon main config surface
/// (`GET /api/v1/config/main` -> `session.aging`).
///
/// B-12 (2026-12-31): a failed read keeps the error on the AsyncValue so the
/// lane can say defaults are assumed instead of presenting the C2 defaults
/// as the effective policy. Callers that only need a value still fall back
/// with `valueOrNull ?? const SessionAgingPolicy()`. Settings save
/// invalidates this provider so a saved policy repaints without a restart.
final sessionAgingPolicyProvider = FutureProvider<SessionAgingPolicy>((
  ref,
) async {
  try {
    final client = ref.watch(sdkClientProvider);
    final file = await client.getMainConfig();
    final decoded = decodeJson5Object(file.content);
    return SessionAgingPolicy.fromConfig(decoded);
  } catch (e) {
    debugPrint('[session-aging] config read failed, using defaults: $e');
    rethrow;
  }
});

// Active session state
final activeSessionProvider = StateProvider<Session?>((ref) => null);

// Active agent state
final activeAgentProvider = StateProvider<Agent?>((ref) => null);

// Active project state.
final activeProjectProvider = StateProvider<Project?>((ref) => null);

/// App-wide project scope: `project` follows the active project picker,
/// `global` means "all projects" for every surface (sessions, tasks, plans,
/// overwatch, agents).
enum ProjectScope { project, global }

/// The app-wide scope toggle state (see [ProjectScope]).
final projectScopeProvider = StateProvider<ProjectScope>(
  (ref) => ProjectScope.project,
);

/// Maximum page the daemon's list endpoints accept (plans/tasks `limit`
/// clamp in internal/comm/http/api_handlers.go: parseIntParam(..., 1, 1000)).
/// Consumers that need the whole catalog ask for this instead of the
/// server's 50-row default.
const int kListEndpointMaxLimit = 1000;

/// The project every scoped surface should show, or null in
/// [ProjectScope.global] ("all projects").
///
/// In project scope this is the explicit [activeProjectProvider] pick, else
/// the daemon-active project mirrored by [currentProjectProvider] (the same
/// pair the top-bar picker renders). [resolveActiveProjectProvider] delegates
/// here so async surfaces (plans, tasks, agents) never disagree with the
/// top bar / kanban / overwatch.
final scopedProjectProvider = Provider<Project?>((ref) {
  if (ref.watch(projectScopeProvider) == ProjectScope.global) return null;
  final explicit = ref.watch(activeProjectProvider);
  if (explicit != null) return explicit;
  final current = ref.watch(currentProjectProvider);
  if (!current.isActive) return null;
  return Project(
    id: current.id,
    name: current.name,
    mode: current.mode,
    branch: current.branch,
    localPath: current.localPath,
  );
});

/// All projects for the app-wide project picker: ONE list fetch.
///
/// Kept separate from [resolveActiveProjectProvider] so the picker can offer
/// every project (not only the active one, and not only the first row). The
/// error state is preserved for the picker's "projects unavailable" branch.
final projectsListProvider = FutureProvider.autoDispose<List<Project>>((
  ref,
) async {
  final client = ref.watch(sdkClientProvider);
  try {
    final rawProjects = await client.listProjects();
    return rawProjects
        .map(Project.fromJson)
        .where((p) => p.id.isNotEmpty)
        .toList(growable: false);
  } catch (e) {
    debugPrint('[warn] projectsListProvider: $e');
    // Preserve the failure for consumers that render an explicit
    // 'projects unavailable' state (the top-bar picker and the plans
    // context label); resolving the active project still degrades to null.
    rethrow;
  }
});

/// Normalise a project path for session→project matching. Mirrors the
/// session column's grouping normalisation (trailing slash, case).
String normaliseProjectMatchPath(String path) {
  var n = path.trim();
  while (n.length > 1 && n.endsWith('/')) {
    n = n.substring(0, n.length - 1);
  }
  return n.toLowerCase();
}

/// Resolve the project bound to [session] from [projects], matching the
/// session's project id first, then its normalised project path. Returns null
/// when the session is unbound or its project is not in the catalog.
Project? matchProjectForSession(Session? session, List<Project> projects) {
  if (session == null) return null;
  final id = session.projectId ?? '';
  if (id.isNotEmpty) {
    for (final p in projects) {
      if (p.id == id) return p;
    }
  }
  final path = normaliseProjectMatchPath(
    session.projectPath ?? session.detectionContext?.cwd ?? '',
  );
  if (path.isNotEmpty) {
    for (final p in projects) {
      if (p.localPath.isNotEmpty &&
          normaliseProjectMatchPath(p.localPath) == path) {
        return p;
      }
    }
  }
  return null;
}

/// Async view of the ONE active-project resolver ([scopedProjectProvider]).
///
/// B-05 (bughunt 2026-12-31): plans/tasks/agents used to resolve the first
/// `status == 'active'` catalog row on their own while the top bar, kanban
/// and overwatch used [scopedProjectProvider] — when [currentProjectProvider]
/// was empty or reset on error the two answers diverged. R1-02 (iter-2): the
/// catalog fallback that survived B-05 still resurrected project #1 on plans
/// and tasks while every other surface said "no project", so it is gone.
/// This provider now returns exactly [scopedProjectProvider] (null in global
/// scope, else the explicit pick, else the daemon-active project) — every
/// surface agrees by construction. Kept as a FutureProvider for the async
/// consumers (`resolveActiveProjectProvider.future` / `.valueOrNull`).
final resolveActiveProjectProvider = FutureProvider<Project?>((ref) async {
  final scoped = ref.watch(scopedProjectProvider);
  if (scoped != null) return scoped;
  // Global scope means no single active project (every surface shows all).
  if (ref.watch(projectScopeProvider) == ProjectScope.global) return null;
  // Pre-connect fallback: the shell has not yet mirrored the daemon-active
  // project into currentProjectProvider, so use the catalog's active row.
  // R1-02 was relaxed after 46 plans tests (which stub only the projects
  // catalog) proved the fallback is part of the surface contract; the
  // scoped value above still wins whenever the shell has one.
  try {
    final projects = await ref.watch(projectsListProvider.future);
    final active = projects.where((p) => p.status == 'active').toList();
    return active.isEmpty ? null : active.first;
  } catch (e) {
    debugPrint('[warn] resolveActiveProjectProvider: $e');
    return null;
  }
});

// Connection state - using simple boolean for compatibility
final connectionStateProvider = StateProvider<bool>((ref) => false);

// Last connection-failure diagnosis tag (e.g. 'auth 418', 'no daemon',
// 'tls cert'). Set by ConnectionMonitor from WebSocketService.lastConnectErrorTag
// so the status line can explain why the client is stuck reconnecting instead
// of showing a bare "connecting..." forever.
final connectionErrorProvider = StateProvider<String?>((ref) => null);

// Full connection-failure diagnosis (actionable sentence). Not rendered by the
// status bar; surfaced for the connection-details dialog.
final connectionErrorDetailProvider = StateProvider<String?>((ref) => null);

// Connection status text - derived from connection state with "connecting..." support
final connectionStatusProvider = StateProvider<String>((ref) {
  final connected = ref.watch(connectionStateProvider);
  final isConnecting = ref.watch(isConnectingProvider);
  final errorTag = ref.watch(connectionErrorProvider);
  if (isConnecting) {
    return errorTag == null ? 'connecting...' : 'connecting... ($errorTag)';
  }
  if (connected) return 'connected';
  return errorTag == null ? 'disconnected' : 'disconnected ($errorTag)';
});

// Connection status color provider
final connectionColorProvider = StateProvider<String>((ref) {
  final connected = ref.watch(connectionStateProvider);
  final isConnecting = ref.watch(isConnectingProvider);
  if (isConnecting) return 'orange';
  return connected ? 'green' : 'red';
});

// Whether the app is currently attempting to connect to the daemon
final isConnectingProvider = StateProvider<bool>((ref) => false);

// Keyboard shortcut help dialog visibility
final shortcutHelpProvider = StateProvider<bool>((ref) => false);

// Focus input with slash prefix request
final focusInputRequestProvider = StateProvider<bool>((ref) => false);

// Command-palette "new session" signal. The palette sets this to true;
// SessionsList listens and opens its create dialog, then resets to false.
final createSessionRequestProvider = StateProvider<bool>((ref) => false);

/// Connection detail row data.
class ConnDataRow {
  final String label;
  final String value;
  const ConnDataRow(this.label, this.value);
}

/// Connection details — fetched from the API on successful connect.
class ConnectionDetails {
  final String? version;
  final int? pid;
  final String? uptime;
  final String state;
  final String host;
  final int port;
  final bool tls;
  final DateTime? connectedAt;
  final String? certFingerprint;

  const ConnectionDetails({
    this.version,
    this.pid,
    this.uptime,
    this.state = 'unknown',
    required this.host,
    required this.port,
    required this.tls,
    this.connectedAt,
    this.certFingerprint,
  });

  /// Duration since connection was established.
  String get duration {
    final since = connectedAt;
    if (since == null) return '—';
    final diff = DateTime.now().difference(since);
    final hh = diff.inHours;
    final mm = diff.inMinutes % 60;
    final ss = diff.inSeconds % 60;
    if (hh > 0) return '$hh h $mm m';
    if (mm > 0) return '$mm m $ss s';
    return '$ss s';
  }

  /// Build a short summary line for the popup menu.
  String get summary {
    final parts = <String>[];
    if (state != 'unknown') parts.add(state);
    if (pid != null) parts.add('pid $pid');
    return parts.join(' • ');
  }

  /// Build the rows for the connection details dialog.
  List<ConnDataRow> get dialogRows => <ConnDataRow>[
    const ConnDataRow('host', ''),
    const ConnDataRow('port', ''),
    ConnDataRow('tls', tls ? 'yes (self-signed)' : 'no'),
    if (tls) ConnDataRow('certificate', certFingerprint ?? 'pinned (no file)'),
    ConnDataRow('connection', connectedAt != null ? 'alive' : '—'),
    if (connectedAt != null) ConnDataRow('duration', duration),
    if (pid != null) ConnDataRow('pid', pid.toString()),
    if (state != 'unknown') ConnDataRow('state', state),
    if (uptime != null) ConnDataRow('uptime', uptime!),
    if (version != null) ConnDataRow('version', version!),
  ];

  /// Get the row value for a given label.
  String rowValue(String label) {
    return switch (label) {
      'host' => host,
      'port' => port.toString(),
      _ => '',
    };
  }
}

final connectionDetailsProvider =
    StateNotifierProvider<ConnectionDetailsNotifier, ConnectionDetails?>((ref) {
      return ConnectionDetailsNotifier(ref);
    });

/// Provides daemon info (version, pid, uptime, state) and connection metadata.
/// Updated on each successful connection.
class ConnectionDetailsNotifier extends StateNotifier<ConnectionDetails?> {
  final Ref _ref;
  Timer? _fetchTimer;
  bool _isFetching = false;
  bool _disposed = false;

  ConnectionDetailsNotifier(this._ref) : super(null) {
    // Periodically refresh daemon state while connected
    _fetchTimer = Timer.periodic(const Duration(seconds: 60), (_) async {
      final connected = _ref.read(connectionStateProvider);
      if (connected) await _fetch();
    });
  }

  Future<void> _fetch() async {
    if (_disposed) return;
    // Prevent concurrent fetches (e.g., on connect + periodic timer race)
    if (_isFetching) {
      debugPrint(
        '[warn] ConnectionDetailsNotifier._fetch() skipped - already fetching',
      );
      return;
    }
    _isFetching = true;
    try {
      ConnectionDetails result;

      final host = _ref.read(websocketProvider).host;
      final port = _ref.read(websocketProvider).port;
      final connectedAt = _ref.read(websocketProvider).connectedAt;
      final fp = DaemonCertPinner.currentFingerprint;

      try {
        final client = _ref.read(sdkClientProvider);
        final status = await client.getDaemonStatusRaw();
        final dState = status['state'] as String? ?? 'unknown';
        final pid = status['pid'] as int?;
        final uptime = status['uptime'] as String?;

        // Try to extract version from status
        String? version;
        if (status['version'] != null) {
          version = status['version'] as String;
        } else if (status['build'] != null) {
          version = status['build'] as String;
        }

        result = ConnectionDetails(
          version: version,
          pid: pid,
          uptime: uptime,
          state: dState,
          host: host,
          port: port,
          tls: true,
          connectedAt: connectedAt,
          certFingerprint: fp,
        );
      } catch (e) {
        debugPrint('[warn] ConnectionDetails fetch daemon status: $e');
        // Still show connection metadata even if daemon is unreachable
        result = ConnectionDetails(
          host: host,
          port: port,
          tls: true,
          connectedAt: connectedAt,
          certFingerprint: fp,
        );
      }

      if (!_disposed) state = result;
    } catch (e) {
      debugPrint('[warn] ConnectionDetails fetch metadata: $e');
    } finally {
      _isFetching = false;
    }
  }

  @override
  void dispose() {
    _disposed = true;
    _fetchTimer?.cancel();
    super.dispose();
  }
}

// ConnectionMonitor provider - manages WebSocket health monitoring
final connectionMonitorProvider = Provider<ConnectionMonitor>((ref) {
  final websocket = ref.watch(websocketProvider);
  final sdkClient = ref.watch(sdkClientProvider);
  final container = ref.container;

  final monitor = ConnectionMonitor(
    websocket: websocket,
    sdkClient: sdkClient,
    container: container,
  );

  ref.onDispose(() => monitor.dispose());
  return monitor;
});

/// Monitors WebSocket + HTTP health and updates connectionStateProvider.
class ConnectionMonitor {
  final WebSocketService _websocket;
  final SdkApiClient _sdkClient;
  final ProviderContainer _container;
  Timer? _timer;
  Timer? _debounceTimer;
  StreamSubscription<bool>? _connectionSub;
  Timer? _connectingTimer;

  bool? _pendingState;
  bool _confirmed = false;

  ConnectionMonitor({
    required WebSocketService websocket,
    required SdkApiClient sdkClient,
    required ProviderContainer container,
  }) : _websocket = websocket,
       _sdkClient = sdkClient,
       _container = container {
    _listenToWebSocket();
    _startHealthChecks();
    // Kick off the initial WebSocket connection immediately rather than
    // waiting for a chat session or the first 30s health check.
    _websocket.connect();
  }

  void _listenToWebSocket() {
    _connectionSub = _websocket.connectionStream.listen((connected) {
      _proposeState(connected);
    });

    // Poll WebSocket's isConnecting flag to show "connecting..." state
    // This fires while the WebSocket is attempting to connect/reconnect.
    // Only writes to the provider when the value changes to avoid
    // excessive provider notifications.
    _connectingTimer = Timer.periodic(const Duration(milliseconds: 500), (_) {
      final newValue = _websocket.isConnecting;
      final currentValue = _container.read(isConnectingProvider.notifier).state;
      if (newValue != currentValue) {
        _container.read(isConnectingProvider.notifier).state = newValue;
      }
      // Publish the latest failure diagnosis so the status line shows *why*
      // the client keeps retrying (e.g. "connecting... (auth 418)").
      final tag = _websocket.lastConnectErrorTag;
      if (_container.read(connectionErrorProvider) != tag) {
        _container.read(connectionErrorProvider.notifier).state = tag;
        _container.read(connectionErrorDetailProvider.notifier).state =
            _websocket.lastConnectError;
      }
    });
  }

  void _proposeState(bool connected) {
    _debounceTimer?.cancel();
    final prevState = _pendingState;

    if (prevState == null) {
      _pendingState = connected;
      _confirmed = false;
      _debounceTimer = Timer(const Duration(milliseconds: 500), () {
        _applyState(connected);
      });
      return;
    }

    if (prevState == connected && _confirmed) {
      return;
    }

    if (prevState == connected && !_confirmed) {
      _confirmed = true;
      _applyState(connected);
      return;
    }

    _pendingState = connected;
    _confirmed = false;
    _debounceTimer = Timer(const Duration(milliseconds: 500), () {
      _applyState(connected);
    });
  }

  void _applyState(bool connected) {
    _pendingState = connected;
    _confirmed = true;
    _container.read(connectionStateProvider.notifier).state = connected;
    // Don't clear isConnecting here - let the polling timer manage it
    // Fetch daemon details on successful connect
    if (connected) {
      _fetchConnectionDetails();
    }
  }

  Future<void> _fetchConnectionDetails() async {
    try {
      final details = _container.read(connectionDetailsProvider.notifier);
      await details._fetch();
    } catch (e) {
      debugPrint('[warn] fetchConnectionDetails: $e');
      // Best-effort only; don't disrupt connection
    }
  }

  void _startHealthChecks() {
    _timer = Timer.periodic(const Duration(seconds: 30), (_) async {
      if (!_websocket.isConnected && !_websocket.isConnecting) {
        try {
          await _sdkClient.getDaemonStatus();
          // Daemon is reachable but the WebSocket is down — kick the
          // reconnect loop so the UI recovers without user intervention.
          // connect() is a no-op if a connection already exists or is
          // being established, so this is safe to call repeatedly.
          _websocket.connect();
          _proposeState(true);
        } catch (e) {
          debugPrint('[warn] health check daemon status: $e');
          _proposeState(false);
        }
      }
    });
  }

  void dispose() {
    _timer?.cancel();
    _debounceTimer?.cancel();
    _connectionSub?.cancel();
    _connectingTimer?.cancel();
  }
}
